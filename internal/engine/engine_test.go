package engine_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"wal-kv/internal/engine"
	"wal-kv/internal/snapshot"
	"wal-kv/internal/wal"
)

// openStore opens a store in dir and registers a cleanup that closes it.
func openStore(t *testing.T, dir string, opts ...engine.Option) *engine.Engine {
	t.Helper()

	store, err := engine.Open(dir, opts...)
	if err != nil {
		t.Fatalf("open %s: %v", dir, err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

// putAll writes every pair and fails the test on the first error.
func putAll(t *testing.T, store *engine.Engine, pairs map[string]string) {
	t.Helper()

	for key, value := range pairs {
		if err := store.Put([]byte(key), []byte(value)); err != nil {
			t.Fatalf("put %q: %v", key, err)
		}
	}
}

// mustGet reads key and fails the test when it is absent or has another value.
func mustGet(t *testing.T, store *engine.Engine, key, want string) {
	t.Helper()

	got, ok := store.Get([]byte(key))
	if !ok {
		t.Fatalf("key %q is absent, want value %q", key, want)
	}
	if !bytes.Equal(got, []byte(want)) {
		t.Fatalf("key %q = %q, want %q", key, got, want)
	}
}

// mustAbsent fails the test when key is present.
func mustAbsent(t *testing.T, store *engine.Engine, key string) {
	t.Helper()

	if value, ok := store.Get([]byte(key)); ok {
		t.Fatalf("key %q is present with value %q, want absent", key, value)
	}
}

func TestEnginePutGet(t *testing.T) {
	store := openStore(t, t.TempDir())

	putAll(t, store, map[string]string{
		"alpha": "1",
		"beta":  "2",
		"gamma": "3",
	})

	mustGet(t, store, "alpha", "1")
	mustGet(t, store, "beta", "2")
	mustGet(t, store, "gamma", "3")
	mustAbsent(t, store, "delta")

	if !store.Has([]byte("alpha")) {
		t.Error("Has reports false for a stored key")
	}
	if store.Has([]byte("delta")) {
		t.Error("Has reports true for a missing key")
	}
	if got := store.Len(); got != 3 {
		t.Errorf("Len = %d, want 3", got)
	}

	if err := store.Put([]byte("alpha"), []byte("overwritten")); err != nil {
		t.Fatalf("overwrite: %v", err)
	}
	mustGet(t, store, "alpha", "overwritten")
	if got := store.Len(); got != 3 {
		t.Errorf("Len after overwrite = %d, want 3", got)
	}

	if err := store.Put([]byte("empty-value"), nil); err != nil {
		t.Fatalf("put empty value: %v", err)
	}
	value, ok := store.Get([]byte("empty-value"))
	if !ok {
		t.Fatal("key with an empty value is absent")
	}
	if len(value) != 0 {
		t.Errorf("empty value = %q, want zero length", value)
	}

	if err := store.Put(nil, []byte("x")); !errors.Is(err, engine.ErrEmptyKey) {
		t.Errorf("put with nil key = %v, want ErrEmptyKey", err)
	}
	if err := store.Put([]byte(""), []byte("x")); !errors.Is(err, engine.ErrEmptyKey) {
		t.Errorf("put with empty key = %v, want ErrEmptyKey", err)
	}
}

func TestEngineGetReturnsCopy(t *testing.T) {
	store := openStore(t, t.TempDir())

	source := []byte("original")
	if err := store.Put([]byte("key"), source); err != nil {
		t.Fatalf("put: %v", err)
	}

	source[0] = 'X'
	mustGet(t, store, "key", "original")

	first, ok := store.Get([]byte("key"))
	if !ok {
		t.Fatal("key is absent")
	}
	first[0] = 'Y'
	mustGet(t, store, "key", "original")
}

func TestEngineDelete(t *testing.T) {
	store := openStore(t, t.TempDir())

	putAll(t, store, map[string]string{
		"keep":   "yes",
		"remove": "no",
	})

	if err := store.Delete([]byte("remove")); err != nil {
		t.Fatalf("delete: %v", err)
	}
	mustAbsent(t, store, "remove")
	mustGet(t, store, "keep", "yes")
	if got := store.Len(); got != 1 {
		t.Errorf("Len after delete = %d, want 1", got)
	}

	if err := store.Delete([]byte("never-existed")); err != nil {
		t.Fatalf("delete of an absent key: %v", err)
	}
	if err := store.Delete([]byte("remove")); err != nil {
		t.Fatalf("repeated delete: %v", err)
	}
	if got := store.Len(); got != 1 {
		t.Errorf("Len after redundant deletes = %d, want 1", got)
	}

	if err := store.Delete(nil); !errors.Is(err, engine.ErrEmptyKey) {
		t.Errorf("delete with nil key = %v, want ErrEmptyKey", err)
	}

	if err := store.Put([]byte("remove"), []byte("back")); err != nil {
		t.Fatalf("reinsert: %v", err)
	}
	mustGet(t, store, "remove", "back")
}

func TestEngineRecoverReplaysWAL(t *testing.T) {
	dir := t.TempDir()

	first, err := engine.Open(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	const total = 20
	for i := 0; i < total; i++ {
		key := []byte(fmt.Sprintf("key%02d", i))
		value := []byte(fmt.Sprintf("val%02d", i))
		if err := first.Put(key, value); err != nil {
			t.Fatalf("put %d: %v", i, err)
		}
	}
	if err := first.Delete([]byte("key05")); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := first.Put([]byte("key07"), []byte("updated")); err != nil {
		t.Fatalf("overwrite: %v", err)
	}

	stats := first.Stats()
	if stats.WALRecords != total+2 {
		t.Fatalf("wal records = %d, want %d", stats.WALRecords, total+2)
	}
	if stats.HasSnapshot {
		t.Fatal("a snapshot exists before any compaction")
	}
	if err := first.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	snapPath := filepath.Join(dir, engine.SnapshotName)
	if snapshot.Exists(snapPath) {
		t.Fatalf("snapshot file %s exists without a compaction", snapPath)
	}
	walRecords, err := wal.CountRecords(filepath.Join(dir, engine.WALDirName))
	if err != nil {
		t.Fatalf("count wal records: %v", err)
	}
	if walRecords != total+2 {
		t.Fatalf("records on disk = %d, want %d", walRecords, total+2)
	}

	second := openStore(t, dir)

	if got := second.Stats().WALRecords; got != total+2 {
		t.Errorf("replayed records = %d, want %d", got, total+2)
	}
	if got := second.Len(); got != total-1 {
		t.Errorf("Len after replay = %d, want %d", got, total-1)
	}
	mustAbsent(t, second, "key05")
	mustGet(t, second, "key07", "updated")
	mustGet(t, second, "key00", "val00")
	mustGet(t, second, "key19", "val19")

	for i := 0; i < total; i++ {
		key := fmt.Sprintf("key%02d", i)
		switch key {
		case "key05":
			mustAbsent(t, second, key)
		case "key07":
			mustGet(t, second, key, "updated")
		default:
			mustGet(t, second, key, fmt.Sprintf("val%02d", i))
		}
	}
}

func TestEngineRecoverAcrossRotatedSegments(t *testing.T) {
	dir := t.TempDir()

	first, err := engine.Open(dir, engine.WithMaxSegmentSize(128))
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	const total = 60
	for i := 0; i < total; i++ {
		key := []byte(fmt.Sprintf("k%04d", i))
		value := []byte(fmt.Sprintf("payload-value-%04d", i))
		if err := first.Put(key, value); err != nil {
			t.Fatalf("put %d: %v", i, err)
		}
	}

	stats := first.Stats()
	if stats.Segments < 2 {
		t.Fatalf("segment count = %d, want at least 2", stats.Segments)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	second := openStore(t, dir, engine.WithMaxSegmentSize(128))
	if got := second.Len(); got != total {
		t.Fatalf("Len after replay = %d, want %d", got, total)
	}
	for i := 0; i < total; i++ {
		mustGet(t, second, fmt.Sprintf("k%04d", i), fmt.Sprintf("payload-value-%04d", i))
	}
}

func TestEngineCompactReducesReplay(t *testing.T) {
	dir := t.TempDir()

	first, err := engine.Open(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	const total = 30
	for i := 0; i < total; i++ {
		if err := first.Put([]byte(fmt.Sprintf("k%03d", i)), []byte("v")); err != nil {
			t.Fatalf("put %d: %v", i, err)
		}
	}

	before := first.Stats()
	if before.WALRecords != total {
		t.Fatalf("wal records before compact = %d, want %d", before.WALRecords, total)
	}
	if before.WALBytes == 0 {
		t.Fatal("wal is empty before compact")
	}

	if err := first.Compact(); err != nil {
		t.Fatalf("compact: %v", err)
	}

	after := first.Stats()
	if after.WALRecords != 0 {
		t.Fatalf("wal records after compact = %d, want 0", after.WALRecords)
	}
	if after.WALBytes != 0 {
		t.Errorf("wal bytes after compact = %d, want 0", after.WALBytes)
	}
	if after.Keys != total {
		t.Errorf("keys after compact = %d, want %d", after.Keys, total)
	}
	if !after.HasSnapshot {
		t.Error("no snapshot exists after compact")
	}
	if after.Segments != 1 {
		t.Errorf("segments after compact = %d, want 1", after.Segments)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	onDisk, err := wal.CountRecords(filepath.Join(dir, engine.WALDirName))
	if err != nil {
		t.Fatalf("count wal records: %v", err)
	}
	if onDisk != 0 {
		t.Fatalf("wal records on disk after compact = %d, want 0", onDisk)
	}
	restored, err := snapshot.Read(filepath.Join(dir, engine.SnapshotName))
	if err != nil {
		t.Fatalf("read snapshot: %v", err)
	}
	if len(restored) != total {
		t.Fatalf("snapshot holds %d keys, want %d", len(restored), total)
	}

	second := openStore(t, dir)
	if got := second.Len(); got != total {
		t.Fatalf("Len after reopen = %d, want %d", got, total)
	}
	if got := second.Stats().WALRecords; got != 0 {
		t.Fatalf("replayed records after compact = %d, want 0", got)
	}
	mustGet(t, second, "k000", "v")
	mustGet(t, second, "k015", "v")
	mustGet(t, second, "k029", "v")
}

func TestEngineRecoverAfterCompact(t *testing.T) {
	dir := t.TempDir()

	first, err := engine.Open(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	const total = 10
	for i := 0; i < total; i++ {
		if err := first.Put([]byte(fmt.Sprintf("k%d", i)), []byte("old")); err != nil {
			t.Fatalf("put %d: %v", i, err)
		}
	}
	if err := first.Compact(); err != nil {
		t.Fatalf("compact: %v", err)
	}

	if err := first.Put([]byte("k3"), []byte("new")); err != nil {
		t.Fatalf("post-compact put: %v", err)
	}
	if err := first.Delete([]byte("k7")); err != nil {
		t.Fatalf("post-compact delete: %v", err)
	}
	if err := first.Put([]byte("k99"), []byte("added")); err != nil {
		t.Fatalf("post-compact insert: %v", err)
	}

	if got := first.Stats().WALRecords; got != 3 {
		t.Fatalf("post-compact wal records = %d, want 3", got)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	second := openStore(t, dir)

	if got := second.Stats().WALRecords; got != 3 {
		t.Errorf("replayed post-compact records = %d, want 3", got)
	}
	if got := second.Len(); got != total {
		t.Errorf("Len = %d, want %d", got, total)
	}
	mustGet(t, second, "k3", "new")
	mustGet(t, second, "k0", "old")
	mustGet(t, second, "k99", "added")
	mustAbsent(t, second, "k7")

	if err := second.Compact(); err != nil {
		t.Fatalf("second compact: %v", err)
	}
	if got := second.Stats().WALRecords; got != 0 {
		t.Errorf("wal records after second compact = %d, want 0", got)
	}

	third := openStore(t, dir)
	if got := third.Len(); got != total {
		t.Errorf("Len after second reopen = %d, want %d", got, total)
	}
	mustGet(t, third, "k3", "new")
	mustAbsent(t, third, "k7")
}

func TestEngineIterate(t *testing.T) {
	store := openStore(t, t.TempDir())

	putAll(t, store, map[string]string{
		"banana": "yellow",
		"apple":  "green",
		"cherry": "red",
		"date":   "brown",
		"Apple":  "capitalised",
	})

	var keys []string
	var values []string
	if err := store.Iterate(func(key, value []byte) error {
		keys = append(keys, string(key))
		values = append(values, string(value))
		return nil
	}); err != nil {
		t.Fatalf("iterate: %v", err)
	}

	wantKeys := []string{"Apple", "apple", "banana", "cherry", "date"}
	if !reflect.DeepEqual(keys, wantKeys) {
		t.Fatalf("iteration order = %v, want %v", keys, wantKeys)
	}
	wantValues := []string{"capitalised", "green", "yellow", "red", "brown"}
	if !reflect.DeepEqual(values, wantValues) {
		t.Errorf("values = %v, want %v", values, wantValues)
	}
	if !reflect.DeepEqual(store.Keys(), wantKeys) {
		t.Errorf("Keys = %v, want %v", store.Keys(), wantKeys)
	}

	if err := store.Delete([]byte("banana")); err != nil {
		t.Fatalf("delete: %v", err)
	}
	keys = nil
	if err := store.Iterate(func(key, value []byte) error {
		keys = append(keys, string(key))
		return nil
	}); err != nil {
		t.Fatalf("iterate after delete: %v", err)
	}
	if !reflect.DeepEqual(keys, []string{"Apple", "apple", "cherry", "date"}) {
		t.Errorf("order after delete = %v", keys)
	}

	if err := store.Iterate(nil); err == nil {
		t.Error("Iterate with a nil function returned nil error")
	}
}

func TestEngineIterateStopsOnError(t *testing.T) {
	store := openStore(t, t.TempDir())

	putAll(t, store, map[string]string{
		"a": "1",
		"b": "2",
		"c": "3",
		"d": "4",
	})

	sentinel := errors.New("stop here")
	var visited []string
	err := store.Iterate(func(key, value []byte) error {
		visited = append(visited, string(key))
		if string(key) == "b" {
			return sentinel
		}
		return nil
	})

	if !errors.Is(err, sentinel) {
		t.Fatalf("iterate error = %v, want the sentinel", err)
	}
	if !reflect.DeepEqual(visited, []string{"a", "b"}) {
		t.Errorf("visited = %v, want [a b]", visited)
	}

	empty := openStore(t, t.TempDir())
	calls := 0
	if err := empty.Iterate(func(key, value []byte) error {
		calls++
		return nil
	}); err != nil {
		t.Fatalf("iterate on empty store: %v", err)
	}
	if calls != 0 {
		t.Errorf("callback ran %d times on an empty store, want 0", calls)
	}
}

func TestEngineCorruptSnapshotIsReported(t *testing.T) {
	dir := t.TempDir()

	first, err := engine.Open(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	putAll(t, first, map[string]string{"a": "1", "b": "2"})
	if err := first.Compact(); err != nil {
		t.Fatalf("compact: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	snapPath := filepath.Join(dir, engine.SnapshotName)
	raw, err := os.ReadFile(snapPath)
	if err != nil {
		t.Fatalf("read snapshot: %v", err)
	}
	raw[len(raw)/2] ^= 0xFF
	if err := os.WriteFile(snapPath, raw, 0o644); err != nil {
		t.Fatalf("write snapshot: %v", err)
	}

	store, err := engine.Open(dir)
	if err == nil {
		store.Close()
		t.Fatal("open with a corrupt snapshot returned nil error")
	}
	if !errors.Is(err, snapshot.ErrCorruptSnapshot) {
		t.Fatalf("error = %v, want ErrCorruptSnapshot", err)
	}
}

func TestEngineCorruptWALIsReported(t *testing.T) {
	dir := t.TempDir()

	first, err := engine.Open(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	putAll(t, first, map[string]string{
		"one":   "first-value",
		"two":   "second-value",
		"three": "third-value",
	})
	if err := first.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	walDir := filepath.Join(dir, engine.WALDirName)
	entries, err := os.ReadDir(walDir)
	if err != nil {
		t.Fatalf("read wal dir: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("wal directory holds no segments")
	}

	segment := filepath.Join(walDir, entries[0].Name())
	raw, err := os.ReadFile(segment)
	if err != nil {
		t.Fatalf("read segment: %v", err)
	}
	raw[len(raw)-2] ^= 0xFF
	if err := os.WriteFile(segment, raw, 0o644); err != nil {
		t.Fatalf("write segment: %v", err)
	}

	store, err := engine.Open(dir)
	if err == nil {
		store.Close()
		t.Fatal("open with a corrupt wal returned nil error")
	}
	if !errors.Is(err, wal.ErrCorruptRecord) {
		t.Fatalf("error = %v, want ErrCorruptRecord", err)
	}
}

func TestEngineClosedStoreRejectsMutations(t *testing.T) {
	dir := t.TempDir()

	store, err := engine.Open(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := store.Put([]byte("k"), []byte("v")); err != nil {
		t.Fatalf("put: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}

	if err := store.Put([]byte("k2"), []byte("v2")); !errors.Is(err, engine.ErrClosed) {
		t.Errorf("put after close = %v, want ErrClosed", err)
	}
	if err := store.Delete([]byte("k")); !errors.Is(err, engine.ErrClosed) {
		t.Errorf("delete after close = %v, want ErrClosed", err)
	}
	if err := store.Compact(); !errors.Is(err, engine.ErrClosed) {
		t.Errorf("compact after close = %v, want ErrClosed", err)
	}
	if err := store.Sync(); !errors.Is(err, engine.ErrClosed) {
		t.Errorf("sync after close = %v, want ErrClosed", err)
	}

	mustGet(t, store, "k", "v")

	if _, err := engine.Open(""); !errors.Is(err, engine.ErrEmptyDir) {
		t.Errorf("open with empty dir = %v, want ErrEmptyDir", err)
	}
}

func TestEngineLayoutAndAccessors(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)

	if got := store.Dir(); got != dir {
		t.Errorf("Dir = %q, want %q", got, dir)
	}
	if want := filepath.Join(dir, engine.SnapshotName); store.SnapshotPath() != want {
		t.Errorf("SnapshotPath = %q, want %q", store.SnapshotPath(), want)
	}
	if want := filepath.Join(dir, engine.WALDirName); store.WALDir() != want {
		t.Errorf("WALDir = %q, want %q", store.WALDir(), want)
	}

	info, err := os.Stat(store.WALDir())
	if err != nil {
		t.Fatalf("stat wal dir: %v", err)
	}
	if !info.IsDir() {
		t.Errorf("%s is not a directory", store.WALDir())
	}

	if err := store.Put([]byte("k"), []byte("v")); err != nil {
		t.Fatalf("put: %v", err)
	}
	if err := store.Sync(); err != nil {
		t.Fatalf("sync: %v", err)
	}

	stats := store.Stats()
	if stats.Keys != 1 {
		t.Errorf("stats.Keys = %d, want 1", stats.Keys)
	}
	if stats.Segments != 1 {
		t.Errorf("stats.Segments = %d, want 1", stats.Segments)
	}
	if stats.WALBytes <= 0 {
		t.Errorf("stats.WALBytes = %d, want positive", stats.WALBytes)
	}
	if stats.HasSnapshot {
		t.Error("stats.HasSnapshot is true before any compaction")
	}
}

func TestEngineRejectsForeignWALPayload(t *testing.T) {
	dir := t.TempDir()
	walDir := filepath.Join(dir, engine.WALDirName)

	if err := os.MkdirAll(walDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	log, err := wal.Open(walDir, wal.Options{})
	if err != nil {
		t.Fatalf("open wal: %v", err)
	}
	if _, err := log.Append([]byte("not a mutation")); err != nil {
		t.Fatalf("append: %v", err)
	}
	if err := log.Close(); err != nil {
		t.Fatalf("close wal: %v", err)
	}

	store, err := engine.Open(dir)
	if err == nil {
		store.Close()
		t.Fatal("open with a foreign wal payload returned nil error")
	}
	if !errors.Is(err, engine.ErrBadRecord) {
		t.Fatalf("error = %v, want ErrBadRecord", err)
	}
}

func TestEngineBinaryKeysAndValues(t *testing.T) {
	dir := t.TempDir()

	first, err := engine.Open(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	pairs := []struct {
		key   []byte
		value []byte
	}{
		{key: []byte{0x00, 0x01, 0x02}, value: []byte{0xFF, 0xFE}},
		{key: []byte{0xFF}, value: []byte{}},
		{key: []byte("with\ttab\nand newline"), value: []byte("ok")},
		{key: bytes.Repeat([]byte{0x7F}, 300), value: bytes.Repeat([]byte{0x01}, 700)},
	}

	for i, pair := range pairs {
		if err := first.Put(pair.key, pair.value); err != nil {
			t.Fatalf("put %d: %v", i, err)
		}
	}
	if err := first.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	second := openStore(t, dir)
	if got := second.Len(); got != len(pairs) {
		t.Fatalf("Len after replay = %d, want %d", got, len(pairs))
	}
	for i, pair := range pairs {
		got, ok := second.Get(pair.key)
		if !ok {
			t.Errorf("pair %d: key absent after replay", i)
			continue
		}
		if !bytes.Equal(got, pair.value) {
			t.Errorf("pair %d: value = %x, want %x", i, got, pair.value)
		}
	}
}
