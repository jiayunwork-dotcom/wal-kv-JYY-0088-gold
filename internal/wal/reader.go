package wal

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// readBufferSize is the buffered-reader window used per segment.
const readBufferSize = 64 << 10

// Reader streams the records of a log directory in write order.
//
// A Reader walks the segments in ascending index order and, inside each segment,
// records in the order they were appended. Every payload is checksum-verified
// before it is handed back, so a caller that drains a Reader without seeing an
// error has observed exactly the byte sequences that were appended.
//
// A Reader is not safe for concurrent use.
type Reader struct {
	segments []string
	idx      int
	file     *os.File
	buf      *bufio.Reader
	closed   bool
	records  int
}

// NewReader opens dir for streaming. It does not open any segment file until the
// first call to Next, and a directory with no segments simply yields io.EOF
// straight away.
func NewReader(dir string) (*Reader, error) {
	if dir == "" {
		return nil, ErrEmptyDir
	}
	segments, err := segmentFiles(dir)
	if err != nil {
		return nil, err
	}
	return &Reader{segments: segments, idx: -1}, nil
}

// Next returns the next record's payload.
//
// It reports io.EOF once every segment has been drained. A checksum mismatch
// yields an error wrapping ErrCorruptRecord, and a file that stops mid-record
// yields one wrapping ErrShortRead; both name the offending segment so the
// caller can point at a file. The returned slice is freshly allocated and owned
// by the caller.
func (r *Reader) Next() ([]byte, error) {
	if r.closed {
		return nil, ErrClosed
	}

	for {
		if r.buf == nil {
			if r.idx+1 >= len(r.segments) {
				return nil, io.EOF
			}
			r.idx++
			f, err := os.Open(r.segments[r.idx])
			if err != nil {
				return nil, err
			}
			r.file = f
			r.buf = bufio.NewReaderSize(f, readBufferSize)
		}

		payload, err := readRecord(r.buf)
		if err == io.EOF {
			// Clean end of this segment; continue with the next one.
			if cerr := r.closeCurrent(); cerr != nil {
				return nil, cerr
			}
			continue
		}
		if err != nil {
			name := filepath.Base(r.segments[r.idx])
			return nil, fmt.Errorf("wal: segment %s record %d: %w", name, r.records, err)
		}

		r.records++
		return payload, nil
	}
}

// closeCurrent releases the segment file the reader is positioned in.
func (r *Reader) closeCurrent() error {
	if r.file == nil {
		r.buf = nil
		return nil
	}
	err := r.file.Close()
	r.file = nil
	r.buf = nil
	return err
}

// Close releases any open segment file. Closing twice is not an error.
func (r *Reader) Close() error {
	if r.closed {
		return nil
	}
	r.closed = true
	return r.closeCurrent()
}

// Count reports how many records have been returned so far.
func (r *Reader) Count() int {
	return r.records
}

// SegmentCount reports how many segment files this reader will visit.
func (r *Reader) SegmentCount() int {
	return len(r.segments)
}

// ReadAll drains dir and returns every payload in write order.
//
// It stops at the first corrupt or truncated record and returns that error
// together with the payloads recovered up to that point, so a caller may choose
// between rejecting the log outright and salvaging its intact prefix.
func ReadAll(dir string) ([][]byte, error) {
	reader, err := NewReader(dir)
	if err != nil {
		return nil, err
	}
	defer reader.Close()

	var out [][]byte
	for {
		payload, err := reader.Next()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return out, err
		}
		out = append(out, payload)
	}
}

// CountRecords reports how many intact records dir holds. Like ReadAll it stops
// at the first damaged record and returns the count of the intact prefix along
// with the error.
func CountRecords(dir string) (int, error) {
	reader, err := NewReader(dir)
	if err != nil {
		return 0, err
	}
	defer reader.Close()

	for {
		_, err := reader.Next()
		if err == io.EOF {
			return reader.Count(), nil
		}
		if err != nil {
			return reader.Count(), err
		}
	}
}

// Verify walks dir and reports the first framing problem it finds, or nil when
// every record in every segment checksums correctly.
func Verify(dir string) error {
	_, err := CountRecords(dir)
	return err
}
