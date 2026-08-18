package wal

import (
	"encoding/binary"
	"hash/crc32"
	"io"
)

// Record framing constants.
//
// Every record on disk is laid out as:
//
//	[crc32 uint32 big endian][length uint32 big endian][payload ... length bytes]
//
// The checksum covers the payload only, which keeps the framing symmetric: a
// reader can validate a payload as soon as it has been read, without having to
// buffer the header bytes for a second pass.
const (
	// crcSize is the width of the leading checksum field.
	crcSize = 4
	// lenSize is the width of the payload length field.
	lenSize = 4
	// headerSize is the total fixed-width prefix in front of every payload.
	headerSize = crcSize + lenSize
	// maxRecordBytes caps the payload length the package will frame or accept.
	// A corrupted length field can otherwise ask the reader to allocate an
	// arbitrary amount of memory, so the reader treats anything above this cap
	// as corruption instead of trying to honour it.
	maxRecordBytes = 64 << 20
)

// checksum returns the CRC32 (IEEE polynomial) of payload. It is the value
// stored in the record header and the value recomputed on read.
func checksum(payload []byte) uint32 {
	return crc32.ChecksumIEEE(payload)
}

// recordSize reports how many bytes on disk a payload of n bytes occupies once
// framed. Callers use it to decide whether a record still fits in the active
// segment before any bytes are written.
func recordSize(n int) int64 {
	return int64(headerSize + n)
}

// encodeRecord frames payload into a single contiguous buffer ready to be
// written to a segment file. Framing the whole record before writing keeps the
// write to one syscall, so a record is either fully appended or the tail of the
// segment is a detectable short read.
func encodeRecord(payload []byte) []byte {
	buf := make([]byte, headerSize+len(payload))
	binary.BigEndian.PutUint32(buf[0:crcSize], checksum(payload))
	binary.BigEndian.PutUint32(buf[crcSize:headerSize], uint32(len(payload)))
	copy(buf[headerSize:], payload)
	return buf
}

// decodeHeader splits a fixed-width header into its checksum and payload length.
func decodeHeader(hdr []byte) (crc uint32, length uint32) {
	crc = binary.BigEndian.Uint32(hdr[0:crcSize])
	length = binary.BigEndian.Uint32(hdr[crcSize:headerSize])
	return crc, length
}

// readRecord reads exactly one framed record from r and returns its payload.
//
// The three terminal conditions are distinct on purpose:
//
//   - io.EOF: r was positioned exactly at a record boundary and there is nothing
//     left. This is a clean end of segment.
//   - ErrShortRead: the stream ended part way through a header or payload.
//   - ErrCorruptRecord: a full record was read but its CRC32 disagrees with the
//     payload, or the framed length is beyond maxRecordBytes.
func readRecord(r io.Reader) ([]byte, error) {
	hdr := make([]byte, headerSize)
	if _, err := io.ReadFull(r, hdr); err != nil {
		switch err {
		case io.EOF:
			return nil, io.EOF
		case io.ErrUnexpectedEOF:
			return nil, ErrShortRead
		default:
			return nil, err
		}
	}

	crc, length := decodeHeader(hdr)
	if int64(length) > maxRecordBytes {
		return nil, ErrCorruptRecord
	}

	payload := make([]byte, length)
	if length > 0 {
		if _, err := io.ReadFull(r, payload); err != nil {
			switch err {
			case io.EOF, io.ErrUnexpectedEOF:
				return nil, ErrShortRead
			default:
				return nil, err
			}
		}
	}

	if checksum(payload) != crc {
		return nil, ErrCorruptRecord
	}
	return payload, nil
}
