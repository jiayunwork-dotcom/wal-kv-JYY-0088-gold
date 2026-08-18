package wal_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"wal-kv/internal/wal"
)

// segmentPaths lists the log segment files inside dir in ascending order.
func segmentPaths(t *testing.T, dir string) []string {
	t.Helper()

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir %s: %v", dir, err)
	}

	var names []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if filepath.Ext(entry.Name()) == ".wal" {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)

	paths := make([]string, len(names))
	for i, name := range names {
		paths[i] = filepath.Join(dir, name)
	}
	return paths
}

// appendAll writes every payload and fails the test on the first error.
func appendAll(t *testing.T, w *wal.WAL, payloads [][]byte) []int64 {
	t.Helper()

	offsets := make([]int64, 0, len(payloads))
	for i, payload := range payloads {
		offset, err := w.Append(payload)
		if err != nil {
			t.Fatalf("append record %d: %v", i, err)
		}
		offsets = append(offsets, offset)
	}
	return offsets
}

func TestWALAppendRead(t *testing.T) {
	dir := t.TempDir()

	w, err := wal.Open(dir, wal.Options{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	payloads := [][]byte{
		[]byte("alpha"),
		[]byte("beta"),
		{},
		[]byte("payload with spaces and \x00 a null byte"),
		bytes.Repeat([]byte("z"), 4096),
	}
	offsets := appendAll(t, w, payloads)

	if err := w.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	for i := 1; i < len(offsets); i++ {
		if offsets[i] <= offsets[i-1] {
			t.Errorf("offset %d = %d, want greater than previous %d", i, offsets[i], offsets[i-1])
		}
	}
	if offsets[0] != 0 {
		t.Errorf("first offset = %d, want 0", offsets[0])
	}

	got, err := wal.ReadAll(dir)
	if err != nil {
		t.Fatalf("read all: %v", err)
	}
	if len(got) != len(payloads) {
		t.Fatalf("record count = %d, want %d", len(got), len(payloads))
	}
	for i := range payloads {
		if !bytes.Equal(got[i], payloads[i]) {
			t.Errorf("record %d = %q, want %q", i, got[i], payloads[i])
		}
	}

	if err := wal.Verify(dir); err != nil {
		t.Errorf("verify: %v", err)
	}
}

func TestWALChecksumDetectsCorruption(t *testing.T) {
	dir := t.TempDir()

	w, err := wal.Open(dir, wal.Options{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	appendAll(t, w, [][]byte{
		[]byte("first-record-payload"),
		[]byte("second-record-payload"),
		[]byte("third-record-payload"),
	})
	if err := w.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	if err := wal.Verify(dir); err != nil {
		t.Fatalf("verify before corruption: %v", err)
	}

	segments := segmentPaths(t, dir)
	if len(segments) != 1 {
		t.Fatalf("segment count = %d, want 1", len(segments))
	}

	raw, err := os.ReadFile(segments[0])
	if err != nil {
		t.Fatalf("read segment: %v", err)
	}
	raw[len(raw)-4] ^= 0xFF
	if err := os.WriteFile(segments[0], raw, 0o644); err != nil {
		t.Fatalf("write segment: %v", err)
	}

	if _, err := wal.ReadAll(dir); !errors.Is(err, wal.ErrCorruptRecord) {
		t.Fatalf("read all error = %v, want ErrCorruptRecord", err)
	}
	if err := wal.Verify(dir); !errors.Is(err, wal.ErrCorruptRecord) {
		t.Fatalf("verify error = %v, want ErrCorruptRecord", err)
	}

	intact, err := wal.CountRecords(dir)
	if !errors.Is(err, wal.ErrCorruptRecord) {
		t.Fatalf("count error = %v, want ErrCorruptRecord", err)
	}
	if intact != 2 {
		t.Errorf("intact prefix = %d records, want 2", intact)
	}
}

func TestWALTruncatedTailDetected(t *testing.T) {
	dir := t.TempDir()

	w, err := wal.Open(dir, wal.Options{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	appendAll(t, w, [][]byte{
		[]byte("complete-record"),
		[]byte("record-that-will-lose-its-tail"),
	})
	if err := w.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	segments := segmentPaths(t, dir)
	raw, err := os.ReadFile(segments[0])
	if err != nil {
		t.Fatalf("read segment: %v", err)
	}
	if err := os.WriteFile(segments[0], raw[:len(raw)-5], 0o644); err != nil {
		t.Fatalf("write segment: %v", err)
	}

	records, err := wal.ReadAll(dir)
	if !errors.Is(err, wal.ErrShortRead) {
		t.Fatalf("read all error = %v, want ErrShortRead", err)
	}
	if len(records) != 1 {
		t.Fatalf("recovered prefix = %d records, want 1", len(records))
	}
	if !bytes.Equal(records[0], []byte("complete-record")) {
		t.Errorf("recovered record = %q, want %q", records[0], "complete-record")
	}
}

func TestWALSegmentRotation(t *testing.T) {
	dir := t.TempDir()

	// Each framed record is 8 header bytes plus a 20 byte payload, so a 64 byte
	// segment holds two records before rotating.
	w, err := wal.Open(dir, wal.Options{MaxSegmentSize: 64})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if got := w.MaxSegmentSize(); got != 64 {
		t.Fatalf("max segment size = %d, want 64", got)
	}

	const total = 12
	payloads := make([][]byte, 0, total)
	for i := 0; i < total; i++ {
		payloads = append(payloads, []byte(fmt.Sprintf("payload-number-%05d", i)))
	}
	for i, payload := range payloads {
		if len(payload) != 20 {
			t.Fatalf("payload %d has length %d, want 20", i, len(payload))
		}
	}
	appendAll(t, w, payloads)

	segments, err := w.SegmentCount()
	if err != nil {
		t.Fatalf("segment count: %v", err)
	}
	if segments != 6 {
		t.Fatalf("segment count = %d, want 6", segments)
	}
	if got := w.ActiveSegment(); got != 6 {
		t.Errorf("active segment = %d, want 6", got)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	onDisk := segmentPaths(t, dir)
	if len(onDisk) != 6 {
		t.Fatalf("segment files on disk = %d, want 6", len(onDisk))
	}
	for _, path := range onDisk {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat %s: %v", path, err)
		}
		if info.Size() > 64 {
			t.Errorf("segment %s is %d bytes, want at most 64", filepath.Base(path), info.Size())
		}
	}

	got, err := wal.ReadAll(dir)
	if err != nil {
		t.Fatalf("read all: %v", err)
	}
	if len(got) != total {
		t.Fatalf("records across segments = %d, want %d", len(got), total)
	}
	for i := range payloads {
		if !bytes.Equal(got[i], payloads[i]) {
			t.Errorf("record %d = %q, want %q", i, got[i], payloads[i])
		}
	}
}

func TestWALOversizedRecordGetsOwnSegment(t *testing.T) {
	dir := t.TempDir()

	w, err := wal.Open(dir, wal.Options{MaxSegmentSize: 32})
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	big := bytes.Repeat([]byte("b"), 500)
	appendAll(t, w, [][]byte{[]byte("small"), big, []byte("also-small")})
	if err := w.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	got, err := wal.ReadAll(dir)
	if err != nil {
		t.Fatalf("read all: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("record count = %d, want 3", len(got))
	}
	if !bytes.Equal(got[1], big) {
		t.Errorf("oversized record round-trip mismatch: got %d bytes, want %d", len(got[1]), len(big))
	}
}

func TestWALReopenAppendsAfterExistingSegments(t *testing.T) {
	dir := t.TempDir()

	first, err := wal.Open(dir, wal.Options{MaxSegmentSize: 48})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	appendAll(t, first, [][]byte{[]byte("one"), []byte("two"), []byte("three")})
	sizeBefore := first.Size()
	if err := first.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	second, err := wal.Open(dir, wal.Options{MaxSegmentSize: 48})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if got := second.Size(); got != sizeBefore {
		t.Fatalf("size after reopen = %d, want %d", got, sizeBefore)
	}

	offset, err := second.Append([]byte("four"))
	if err != nil {
		t.Fatalf("append after reopen: %v", err)
	}
	if offset != sizeBefore {
		t.Errorf("offset after reopen = %d, want %d", offset, sizeBefore)
	}
	if err := second.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	got, err := wal.ReadAll(dir)
	if err != nil {
		t.Fatalf("read all: %v", err)
	}
	want := []string{"one", "two", "three", "four"}
	if len(got) != len(want) {
		t.Fatalf("record count = %d, want %d", len(got), len(want))
	}
	for i, w := range want {
		if string(got[i]) != w {
			t.Errorf("record %d = %q, want %q", i, got[i], w)
		}
	}
}

func TestWALTruncateEmptiesLog(t *testing.T) {
	dir := t.TempDir()

	w, err := wal.Open(dir, wal.Options{MaxSegmentSize: 40})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	appendAll(t, w, [][]byte{
		[]byte("aaaaaaaaaa"),
		[]byte("bbbbbbbbbb"),
		[]byte("cccccccccc"),
		[]byte("dddddddddd"),
	})

	if err := w.Truncate(); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	if got := w.Size(); got != 0 {
		t.Errorf("size after truncate = %d, want 0", got)
	}
	if got := w.ActiveSegment(); got != 1 {
		t.Errorf("active segment after truncate = %d, want 1", got)
	}

	count, err := wal.CountRecords(dir)
	if err != nil {
		t.Fatalf("count records: %v", err)
	}
	if count != 0 {
		t.Fatalf("records after truncate = %d, want 0", count)
	}

	if _, err := w.Append([]byte("after-truncate")); err != nil {
		t.Fatalf("append after truncate: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	got, err := wal.ReadAll(dir)
	if err != nil {
		t.Fatalf("read all: %v", err)
	}
	if len(got) != 1 || string(got[0]) != "after-truncate" {
		t.Fatalf("records after truncate and append = %q, want [after-truncate]", got)
	}
}

func TestWALClosedLogRejectsWrites(t *testing.T) {
	dir := t.TempDir()

	w, err := wal.Open(dir, wal.Options{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := w.Append([]byte("before-close")); err != nil {
		t.Fatalf("append: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}

	if _, err := w.Append([]byte("after-close")); !errors.Is(err, wal.ErrClosed) {
		t.Errorf("append after close = %v, want ErrClosed", err)
	}
	if err := w.Sync(); !errors.Is(err, wal.ErrClosed) {
		t.Errorf("sync after close = %v, want ErrClosed", err)
	}
	if err := w.Truncate(); !errors.Is(err, wal.ErrClosed) {
		t.Errorf("truncate after close = %v, want ErrClosed", err)
	}

	if _, err := wal.Open("", wal.Options{}); !errors.Is(err, wal.ErrEmptyDir) {
		t.Errorf("open with empty dir = %v, want ErrEmptyDir", err)
	}
}

func TestWALEmptyDirectoryReadsNothing(t *testing.T) {
	dir := t.TempDir()

	records, err := wal.ReadAll(dir)
	if err != nil {
		t.Fatalf("read all on empty dir: %v", err)
	}
	if len(records) != 0 {
		t.Fatalf("records = %d, want 0", len(records))
	}

	reader, err := wal.NewReader(dir)
	if err != nil {
		t.Fatalf("new reader: %v", err)
	}
	if got := reader.SegmentCount(); got != 0 {
		t.Errorf("segment count = %d, want 0", got)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("close reader: %v", err)
	}
	if _, err := reader.Next(); !errors.Is(err, wal.ErrClosed) {
		t.Errorf("next after close = %v, want ErrClosed", err)
	}

	missing := filepath.Join(dir, "not-created-yet")
	records, err = wal.ReadAll(missing)
	if err != nil {
		t.Fatalf("read all on missing dir: %v", err)
	}
	if len(records) != 0 {
		t.Fatalf("records from missing dir = %d, want 0", len(records))
	}
}
