package wal

import "errors"

// Sentinel errors returned by the package. Callers can match them with
// errors.Is; the reader in particular wraps low-level failures so that a caller
// can distinguish "clean end of log" (io.EOF) from "the bytes on disk do not
// describe a valid record" (ErrCorruptRecord / ErrShortRead).
var (
	// ErrClosed is returned when Append, Sync or Truncate is called on a WAL
	// that has already been closed, or when a reader is used after Close.
	ErrClosed = errors.New("wal: log is closed")

	// ErrCorruptRecord is returned by the reader when a record's stored CRC32
	// does not match the CRC32 recomputed from its payload, or when a framed
	// length is impossibly large. It signals bit rot or a partially overwritten
	// record rather than a clean end of stream.
	ErrCorruptRecord = errors.New("wal: corrupt record")

	// ErrShortRead is returned by the reader when the file ends in the middle of
	// a record header or payload. It indicates a torn write (for example a crash
	// between reserving space and flushing the bytes).
	ErrShortRead = errors.New("wal: truncated record")

	// ErrEmptyDir is returned by Open when the directory path is empty.
	ErrEmptyDir = errors.New("wal: empty directory path")

	// ErrPayloadTooLarge is returned by Append when a single payload exceeds the
	// maximum record size the package is willing to frame.
	ErrPayloadTooLarge = errors.New("wal: payload exceeds maximum record size")
)
