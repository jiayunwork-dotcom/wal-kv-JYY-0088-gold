package snapshot_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"wal-kv/internal/snapshot"
)

// snapPath returns a fresh snapshot path inside a per-test temporary directory.
func snapPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "state.snap")
}

// sortedKeys returns the keys of m in ascending order.
func sortedKeys(m map[string][]byte) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func TestSnapshotWriteRead(t *testing.T) {
	path := snapPath(t)

	want := map[string][]byte{
		"one":            []byte("1"),
		"two":            []byte("2"),
		"three":          []byte("value-three"),
		"empty-value":    {},
		"binary":         {0x00, 0x01, 0xFE, 0xFF, 0x0A},
		"large":          bytes.Repeat([]byte("x"), 8192),
		"key with space": []byte("ok"),
	}

	if err := snapshot.Write(path, want); err != nil {
		t.Fatalf("write: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Size() == 0 {
		t.Fatal("snapshot file is empty")
	}
	if !snapshot.Exists(path) {
		t.Fatal("Exists reports false for a written snapshot")
	}

	size, err := snapshot.Size(path)
	if err != nil {
		t.Fatalf("size: %v", err)
	}
	if size != info.Size() {
		t.Errorf("Size = %d, want %d", size, info.Size())
	}

	got, err := snapshot.Read(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(got) != len(want) {
		t.Fatalf("key count = %d, want %d", len(got), len(want))
	}
	if gk, wk := sortedKeys(got), sortedKeys(want); len(gk) == len(wk) {
		for i := range gk {
			if gk[i] != wk[i] {
				t.Errorf("key %d = %q, want %q", i, gk[i], wk[i])
			}
		}
	}
	for key, value := range want {
		if !bytes.Equal(got[key], value) {
			t.Errorf("key %q = %q, want %q", key, got[key], value)
		}
	}

	if tmp := path + ".tmp"; snapshot.Exists(tmp) {
		t.Errorf("staging file %s was left behind", tmp)
	}
}

func TestSnapshotCorruptReturnsError(t *testing.T) {
	path := snapPath(t)

	if err := snapshot.Write(path, map[string][]byte{"key": []byte("value")}); err != nil {
		t.Fatalf("write: %v", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read raw: %v", err)
	}
	if len(raw) < 12 {
		t.Fatalf("snapshot is only %d bytes, too small to corrupt meaningfully", len(raw))
	}

	corrupted := make([]byte, len(raw))
	copy(corrupted, raw)
	corrupted[len(corrupted)/2] ^= 0xFF
	if err := os.WriteFile(path, corrupted, 0o644); err != nil {
		t.Fatalf("write corrupted: %v", err)
	}

	got, err := snapshot.Read(path)
	if err == nil {
		t.Fatal("read of a corrupted snapshot returned nil error")
	}
	if !errors.Is(err, snapshot.ErrCorruptSnapshot) {
		t.Fatalf("error = %v, want ErrCorruptSnapshot", err)
	}
	if got != nil {
		t.Errorf("map = %v, want nil alongside the error", got)
	}

	if _, err := snapshot.Decode(corrupted); !errors.Is(err, snapshot.ErrCorruptSnapshot) {
		t.Errorf("Decode error = %v, want ErrCorruptSnapshot", err)
	}
}

func TestSnapshotTrailingChecksumCorruptionDetected(t *testing.T) {
	path := snapPath(t)

	if err := snapshot.Write(path, map[string][]byte{"a": []byte("1"), "b": []byte("2")}); err != nil {
		t.Fatalf("write: %v", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read raw: %v", err)
	}
	raw[len(raw)-1] ^= 0x01
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatalf("write corrupted: %v", err)
	}

	if _, err := snapshot.Read(path); !errors.Is(err, snapshot.ErrCorruptSnapshot) {
		t.Fatalf("error = %v, want ErrCorruptSnapshot", err)
	}
}

func TestSnapshotBadMagicReturnsError(t *testing.T) {
	path := snapPath(t)

	junk := []byte("this file is definitely not a snapshot payload")
	if err := os.WriteFile(path, junk, 0o644); err != nil {
		t.Fatalf("write junk: %v", err)
	}

	if _, err := snapshot.Read(path); !errors.Is(err, snapshot.ErrBadMagic) {
		t.Fatalf("error = %v, want ErrBadMagic", err)
	}

	if err := snapshot.Write(path, map[string][]byte{"k": []byte("v")}); err != nil {
		t.Fatalf("write: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read raw: %v", err)
	}
	raw[0] = 'X'
	if _, err := snapshot.Decode(raw); !errors.Is(err, snapshot.ErrBadMagic) {
		t.Fatalf("Decode error = %v, want ErrBadMagic", err)
	}
}

func TestSnapshotShortFileReturnsError(t *testing.T) {
	path := snapPath(t)

	for _, size := range []int{0, 1, 4, 7} {
		if err := os.WriteFile(path, bytes.Repeat([]byte("S"), size), 0o644); err != nil {
			t.Fatalf("write %d bytes: %v", size, err)
		}
		if _, err := snapshot.Read(path); !errors.Is(err, snapshot.ErrShortFile) {
			t.Errorf("%d byte file: error = %v, want ErrShortFile", size, err)
		}
	}

	if _, err := snapshot.Decode(nil); !errors.Is(err, snapshot.ErrShortFile) {
		t.Errorf("Decode(nil) error = %v, want ErrShortFile", err)
	}
}

func TestSnapshotEmptyAndNilMapRoundTrip(t *testing.T) {
	dir := t.TempDir()

	cases := []struct {
		name string
		data map[string][]byte
	}{
		{name: "empty", data: map[string][]byte{}},
		{name: "nil", data: nil},
	}

	for _, tc := range cases {
		path := filepath.Join(dir, tc.name+".snap")
		if err := snapshot.Write(path, tc.data); err != nil {
			t.Fatalf("%s: write: %v", tc.name, err)
		}
		got, err := snapshot.Read(path)
		if err != nil {
			t.Fatalf("%s: read: %v", tc.name, err)
		}
		if got == nil {
			t.Fatalf("%s: read returned a nil map", tc.name)
		}
		if len(got) != 0 {
			t.Errorf("%s: key count = %d, want 0", tc.name, len(got))
		}
	}
}

func TestSnapshotWriteReplacesPreviousFile(t *testing.T) {
	path := snapPath(t)

	first := map[string][]byte{"gen": []byte("one"), "stale": []byte("drop-me")}
	if err := snapshot.Write(path, first); err != nil {
		t.Fatalf("first write: %v", err)
	}

	second := map[string][]byte{"gen": []byte("two")}
	if err := snapshot.Write(path, second); err != nil {
		t.Fatalf("second write: %v", err)
	}

	got, err := snapshot.Read(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("key count = %d, want 1", len(got))
	}
	if !bytes.Equal(got["gen"], []byte("two")) {
		t.Errorf("gen = %q, want %q", got["gen"], "two")
	}
	if _, ok := got["stale"]; ok {
		t.Error("key from the previous snapshot is still present")
	}
}

func TestSnapshotCloneIsIndependent(t *testing.T) {
	original := map[string][]byte{
		"a": []byte("aaa"),
		"b": []byte("bbb"),
	}

	clone := snapshot.Clone(original)
	if len(clone) != len(original) {
		t.Fatalf("clone size = %d, want %d", len(clone), len(original))
	}

	original["a"][0] = 'z'
	original["c"] = []byte("ccc")

	if !bytes.Equal(clone["a"], []byte("aaa")) {
		t.Errorf("clone value changed with the source: got %q, want %q", clone["a"], "aaa")
	}
	if _, ok := clone["c"]; ok {
		t.Error("clone gained a key added to the source afterwards")
	}
}

func TestSnapshotEncodeDecodeRoundTrip(t *testing.T) {
	data := map[string][]byte{}
	for i := 0; i < 64; i++ {
		data[fmt.Sprintf("key-%03d", i)] = []byte(fmt.Sprintf("value-%03d", i))
	}

	raw, err := snapshot.Encode(data)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if len(raw) < 8 {
		t.Fatalf("encoded length = %d, want at least 8", len(raw))
	}

	got, err := snapshot.Decode(raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(got) != len(data) {
		t.Fatalf("key count = %d, want %d", len(got), len(data))
	}
	for key, value := range data {
		if !bytes.Equal(got[key], value) {
			t.Errorf("key %q = %q, want %q", key, got[key], value)
		}
	}
}

func TestSnapshotEmptyPathAndMissingFile(t *testing.T) {
	if err := snapshot.Write("", map[string][]byte{}); !errors.Is(err, snapshot.ErrEmptyPath) {
		t.Errorf("Write with empty path = %v, want ErrEmptyPath", err)
	}
	if _, err := snapshot.Read(""); !errors.Is(err, snapshot.ErrEmptyPath) {
		t.Errorf("Read with empty path = %v, want ErrEmptyPath", err)
	}
	if _, err := snapshot.Size(""); !errors.Is(err, snapshot.ErrEmptyPath) {
		t.Errorf("Size with empty path = %v, want ErrEmptyPath", err)
	}
	if snapshot.Exists("") {
		t.Error("Exists reports true for an empty path")
	}

	missing := filepath.Join(t.TempDir(), "absent.snap")
	if snapshot.Exists(missing) {
		t.Error("Exists reports true for a missing file")
	}
	_, err := snapshot.Read(missing)
	if err == nil {
		t.Fatal("read of a missing file returned nil error")
	}
	if !os.IsNotExist(err) {
		t.Errorf("error = %v, want a not-exist error", err)
	}
	if errors.Is(err, snapshot.ErrCorruptSnapshot) {
		t.Error("a missing file was reported as corruption")
	}
}
