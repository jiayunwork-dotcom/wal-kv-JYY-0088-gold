// Package snapshot persists a whole key/value map to a single file and reads it
// back with integrity checking.
//
// The file format is deliberately simple and self-describing enough to reject
// garbage:
//
//	[magic "SNP1" 4 bytes][gob-encoded body ...][crc32 uint32 big endian]
//
// The trailing checksum covers the magic and the body, so any single-bit change
// anywhere in the file is detected. Read returns an error for a wrong magic, a
// file too short to hold a header and checksum, a checksum mismatch, or a body
// that gob cannot decode. It never panics and never returns a partially
// populated map alongside a nil error.
//
// Write is atomic with respect to readers: the bytes go to a sibling temporary
// file which is synced, closed and only then renamed over the destination. A
// crash mid-write therefore leaves either the previous snapshot or no snapshot,
// never a half-written one.
package snapshot

import (
	"bytes"
	"encoding/binary"
	"encoding/gob"
	"errors"
	"fmt"
	"hash/crc32"
	"os"
)

// Sentinel errors reported by Read. Callers match them with errors.Is.
var (
	// ErrCorruptSnapshot means the file's trailing checksum did not match its
	// contents, or the body could not be decoded. Such a file carries no usable
	// state and Read declines to return one.
	ErrCorruptSnapshot = errors.New("snapshot: corrupt file")

	// ErrBadMagic means the file does not start with the expected magic bytes,
	// so it is not a snapshot at all.
	ErrBadMagic = errors.New("snapshot: bad magic header")

	// ErrShortFile means the file is smaller than the fixed magic plus checksum
	// overhead and cannot possibly contain a body.
	ErrShortFile = errors.New("snapshot: file too short")

	// ErrEmptyPath is returned when Write or Read is given an empty path.
	ErrEmptyPath = errors.New("snapshot: empty path")
)

// File layout constants.
const (
	// checksumSize is the width of the trailing CRC32 field.
	checksumSize = 4
	// tempSuffix is appended to the destination path to build the staging file.
	tempSuffix = ".tmp"
	// filePerm is the mode used for newly created snapshot files.
	filePerm = 0o644
)

// magic identifies a snapshot file and pins the format version.
var magic = [4]byte{'S', 'N', 'P', '1'}

// overhead is the number of framing bytes that surround the encoded body.
const overhead = len(magic) + checksumSize

// body is the gob-encoded portion of a snapshot file. Keeping the map inside a
// named struct leaves room for additional fields without changing the framing.
type body struct {
	Data map[string][]byte
}

// Encode frames data into the exact byte sequence a snapshot file contains.
// It is exported so that callers can checksum or ship a snapshot without going
// through the filesystem.
func Encode(data map[string][]byte) ([]byte, error) {
	var buf bytes.Buffer
	buf.Write(magic[:])

	if err := gob.NewEncoder(&buf).Encode(body{Data: data}); err != nil {
		return nil, fmt.Errorf("snapshot: encode: %w", err)
	}

	var tail [checksumSize]byte
	binary.BigEndian.PutUint32(tail[:], crc32.ChecksumIEEE(buf.Bytes()))
	buf.Write(tail[:])

	return buf.Bytes(), nil
}

// Decode parses the byte sequence produced by Encode.
//
// The checksum is verified before gob is given anything to decode, so a damaged
// file is rejected by the cheap check rather than by whatever the decoder
// happens to make of the bytes. The returned map is always non-nil on success.
func Decode(raw []byte) (map[string][]byte, error) {
	if len(raw) < overhead {
		return nil, ErrShortFile
	}
	if !bytes.Equal(raw[:len(magic)], magic[:]) {
		return nil, ErrBadMagic
	}

	checked := raw[:len(raw)-checksumSize]
	want := binary.BigEndian.Uint32(raw[len(raw)-checksumSize:])
	if got := crc32.ChecksumIEEE(checked); got != want {
		return nil, fmt.Errorf("%w: checksum %08x, want %08x", ErrCorruptSnapshot, got, want)
	}

	var decoded body
	if err := gob.NewDecoder(bytes.NewReader(checked[len(magic):])).Decode(&decoded); err != nil {
		return nil, fmt.Errorf("%w: decode: %v", ErrCorruptSnapshot, err)
	}

	if decoded.Data == nil {
		decoded.Data = make(map[string][]byte)
	}
	return decoded.Data, nil
}

// Write persists data to path, replacing any existing snapshot atomically.
//
// A nil map is legal and produces a valid snapshot of an empty store. On any
// failure the staging file is removed so no debris is left behind.
func Write(path string, data map[string][]byte) error {
	if path == "" {
		return ErrEmptyPath
	}

	raw, err := Encode(data)
	if err != nil {
		return err
	}

	tmp := path + tempSuffix
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, filePerm)
	if err != nil {
		return err
	}

	if _, err := f.Write(raw); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}

	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// Read loads the snapshot stored at path.
//
// A missing file surfaces as the underlying *os.PathError, which callers can
// test with os.IsNotExist, so "no snapshot yet" stays distinguishable from
// "snapshot is damaged".
func Read(path string) (map[string][]byte, error) {
	if path == "" {
		return nil, ErrEmptyPath
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	data, err := Decode(raw)
	if err != nil {
		return nil, fmt.Errorf("snapshot %s: %w", path, err)
	}
	return data, nil
}

// Exists reports whether path holds a regular file. It does not validate the
// contents; Read does that.
func Exists(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return info.Mode().IsRegular()
}

// Size reports the on-disk byte size of the snapshot at path.
func Size(path string) (int64, error) {
	if path == "" {
		return 0, ErrEmptyPath
	}
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

// Clone returns a deep copy of data, so that a snapshot taken from a live map is
// unaffected by later mutations of that map's values.
func Clone(data map[string][]byte) map[string][]byte {
	out := make(map[string][]byte, len(data))
	for k, v := range data {
		buf := make([]byte, len(v))
		copy(buf, v)
		out[k] = buf
	}
	return out
}
