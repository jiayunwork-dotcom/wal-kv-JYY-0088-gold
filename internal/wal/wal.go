// Package wal implements an append-only, checksummed record log split across
// size-limited segment files.
//
// A log lives in one directory. Writers append opaque payloads through Append,
// which frames each payload as
//
//	[crc32 uint32][length uint32][payload]
//
// and rotates to a fresh segment file once the active segment would grow past
// the configured maximum. Readers stream every record back in write order with
// NewReader or ReadAll, recomputing the checksum of each payload; a mismatch or
// a file that ends mid-record is reported as an error, never as a panic and
// never as a silently short result.
//
// The package stores bytes and has no opinion about what a payload means. The
// engine package layers key/value mutations on top of it.
package wal

import (
	"os"
	"sync"
)

// defaultMaxSegmentSize is the segment rotation threshold used when Options
// leaves MaxSegmentSize at zero.
const defaultMaxSegmentSize int64 = 4 << 20

// Options configures a log at Open time.
type Options struct {
	// MaxSegmentSize is the soft upper bound, in bytes, for a single segment
	// file. Before appending, the writer rotates when the active segment is
	// non-empty and the new record would push it past this bound. A record
	// larger than the bound still gets written, alone, into its own segment, so
	// no payload is ever rejected merely for being big.
	//
	// Zero or negative selects defaultMaxSegmentSize.
	MaxSegmentSize int64
}

// WAL is a write handle on an append-only log directory. It is safe for
// concurrent use; every mutating method holds an internal mutex.
type WAL struct {
	dir    string
	maxSeg int64

	mu         sync.Mutex
	active     *os.File
	activeIdx  int
	activeSize int64
	total      int64
	closed     bool
}

// Open prepares dir for appending, creating it if necessary.
//
// An existing log is reopened rather than replaced: the newest segment becomes
// the active one and new records are appended to its end, so a reopened log
// keeps every record written before the previous Close. The returned logical
// offset space continues from the total byte count already on disk.
func Open(dir string, opts Options) (*WAL, error) {
	if dir == "" {
		return nil, ErrEmptyDir
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}

	maxSeg := opts.MaxSegmentSize
	if maxSeg <= 0 {
		maxSeg = defaultMaxSegmentSize
	}

	w := &WAL{dir: dir, maxSeg: maxSeg}
	if err := w.openActive(); err != nil {
		return nil, err
	}
	return w, nil
}

// openActive points the writer at the newest segment in the directory, creating
// segment one when the directory is empty.
func (w *WAL) openActive() error {
	total, err := segmentBytes(w.dir)
	if err != nil {
		return err
	}
	idx, err := highestSegment(w.dir)
	if err != nil {
		return err
	}

	f, err := os.OpenFile(segmentPath(w.dir, idx), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}

	w.active = f
	w.activeIdx = idx
	w.activeSize = info.Size()
	w.total = total
	return nil
}

// Append frames payload and writes it to the end of the log.
//
// It returns the logical offset of the record: the number of log bytes that
// existed before it, counting every segment. Offsets are therefore strictly
// increasing across rotations and can be compared to reason about write order.
//
// A nil or empty payload is legal and round-trips as a zero-length record.
func (w *WAL) Append(payload []byte) (int64, error) {
	if len(payload) > maxRecordBytes {
		return 0, ErrPayloadTooLarge
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed {
		return 0, ErrClosed
	}

	rec := encodeRecord(payload)
	if w.activeSize > 0 && w.activeSize+recordSize(len(payload)) > w.maxSeg {
		if err := w.rotateLocked(); err != nil {
			return 0, err
		}
	}

	offset := w.total
	n, err := w.active.Write(rec)
	w.activeSize += int64(n)
	w.total += int64(n)
	if err != nil {
		return 0, err
	}
	return offset, nil
}

// rotateLocked flushes and closes the active segment, then opens the next one.
// The caller must hold w.mu.
func (w *WAL) rotateLocked() error {
	if err := w.active.Sync(); err != nil {
		w.active.Close()
		return err
	}
	if err := w.active.Close(); err != nil {
		return err
	}

	next := w.activeIdx + 1
	f, err := os.OpenFile(segmentPath(w.dir, next), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	w.active = f
	w.activeIdx = next
	w.activeSize = 0
	return nil
}

// Rotate closes the active segment and starts a new one immediately, regardless
// of how full the current segment is.
func (w *WAL) Rotate() error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed {
		return ErrClosed
	}
	return w.rotateLocked()
}

// Sync forces the active segment's buffered bytes to stable storage.
func (w *WAL) Sync() error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed {
		return ErrClosed
	}
	return w.active.Sync()
}

// Truncate discards every record in the log and restarts from an empty segment
// one. It is the second half of a compaction: a caller persists the derived
// state elsewhere first, then drops the log entries that state already covers.
func (w *WAL) Truncate() error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed {
		return ErrClosed
	}

	if w.active != nil {
		if err := w.active.Close(); err != nil {
			return err
		}
		w.active = nil
	}

	paths, err := segmentFiles(w.dir)
	if err != nil {
		return err
	}
	for _, path := range paths {
		if err := os.Remove(path); err != nil {
			return err
		}
	}

	f, err := os.OpenFile(segmentPath(w.dir, firstSegment), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	w.active = f
	w.activeIdx = firstSegment
	w.activeSize = 0
	w.total = 0
	return nil
}

// Close syncs and releases the active segment. Closing twice is not an error.
func (w *WAL) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed {
		return nil
	}
	w.closed = true

	if w.active == nil {
		return nil
	}
	syncErr := w.active.Sync()
	closeErr := w.active.Close()
	w.active = nil

	if syncErr != nil {
		return syncErr
	}
	return closeErr
}

// Dir reports the directory backing the log.
func (w *WAL) Dir() string {
	return w.dir
}

// MaxSegmentSize reports the effective rotation threshold in bytes.
func (w *WAL) MaxSegmentSize() int64 {
	return w.maxSeg
}

// Size reports the total number of log bytes written across all segments, which
// is also the logical offset the next Append will return.
func (w *WAL) Size() int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.total
}

// ActiveSegment reports the index of the segment currently being appended to.
func (w *WAL) ActiveSegment() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.activeIdx
}

// SegmentCount counts the segment files present on disk, including the active
// one even when it is still empty.
func (w *WAL) SegmentCount() (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	paths, err := segmentFiles(w.dir)
	if err != nil {
		return 0, err
	}
	return len(paths), nil
}
