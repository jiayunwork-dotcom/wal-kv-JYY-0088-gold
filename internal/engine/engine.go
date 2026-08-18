// Package engine implements an embeddable key/value store backed by a
// write-ahead log and periodic snapshots.
//
// A store is one directory:
//
//	mydb/
//	  snapshot.snap   full map plus checksum, rewritten by Compact
//	  wal/            append-only mutation log, rotated by size
//
// All live values are held in an in-memory map, so reads never touch the disk.
// Every mutation is first appended to the WAL and only then applied to the map;
// that ordering is what makes recovery possible, because a mutation that is
// visible in memory is by construction already durable.
//
// Open reconstructs the state by loading the latest snapshot and then replaying
// the WAL on top of it. Compact folds the current map into a new snapshot and
// truncates the WAL, which bounds how much work the next Open has to do.
package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"wal-kv/internal/snapshot"
	"wal-kv/internal/wal"
)

// On-disk names inside a store directory.
const (
	// SnapshotName is the snapshot file created inside the store directory.
	SnapshotName = "snapshot.snap"
	// WALDirName is the subdirectory holding the log segments.
	WALDirName = "wal"
	// dirPerm is the mode used for directories the engine creates.
	dirPerm = 0o755
)

// Sentinel errors returned by the engine.
var (
	// ErrClosed is returned by any mutating method called after Close.
	ErrClosed = errors.New("engine: store is closed")

	// ErrEmptyKey is returned when a nil or zero-length key is supplied. Keys
	// must be non-empty because the log encoding uses key length to delimit the
	// value, and an empty key cannot be distinguished from a malformed record.
	ErrEmptyKey = errors.New("engine: key must not be empty")

	// ErrEmptyDir is returned by Open when the store path is empty.
	ErrEmptyDir = errors.New("engine: empty store directory")
)

// Options configures a store at Open time.
type Options struct {
	// MaxSegmentSize is the WAL segment rotation threshold in bytes. Zero
	// selects the wal package default.
	MaxSegmentSize int64
}

// Option mutates Options; pass any number of them to Open.
type Option func(*Options)

// WithMaxSegmentSize sets the WAL segment rotation threshold in bytes. Values at
// or below zero are ignored, leaving the default in place.
func WithMaxSegmentSize(n int64) Option {
	return func(o *Options) {
		if n > 0 {
			o.MaxSegmentSize = n
		}
	}
}

// Stats is an observable summary of the store's current shape.
type Stats struct {
	// Keys is the number of live keys in memory.
	Keys int
	// WALRecords is the number of mutation records currently in the WAL: the
	// count replayed at Open plus everything appended since, reset to zero by
	// Compact. It is exactly the work the next Open will have to redo.
	WALRecords int
	// Segments is the number of WAL segment files on disk.
	Segments int
	// WALBytes is the total size of the WAL in bytes.
	WALBytes int64
	// HasSnapshot reports whether a snapshot file is present.
	HasSnapshot bool
}

// Engine is an open store. It is safe for concurrent use: reads take a shared
// lock and mutations an exclusive one.
type Engine struct {
	dir      string
	snapPath string
	walDir   string

	mu       sync.RWMutex
	data     map[string][]byte
	log      *wal.WAL
	walCount int
	closed   bool
}

// Open loads the store rooted at dir, creating the directory layout when it does
// not exist yet.
//
// Recovery order matters and is fixed: the snapshot supplies the baseline, then
// every WAL record is applied in append order on top of it. Because the WAL is
// truncated only after a snapshot has been renamed into place, replaying it over
// the snapshot can duplicate work but can never lose or reorder a mutation.
//
// A damaged snapshot or WAL is reported as an error; the caller decides what to
// do about it. Nothing is repaired or discarded silently.
func Open(dir string, opts ...Option) (*Engine, error) {
	if dir == "" {
		return nil, ErrEmptyDir
	}

	var cfg Options
	for _, apply := range opts {
		apply(&cfg)
	}

	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return nil, err
	}
	walDir := filepath.Join(dir, WALDirName)
	if err := os.MkdirAll(walDir, dirPerm); err != nil {
		return nil, err
	}

	e := &Engine{
		dir:      dir,
		snapPath: filepath.Join(dir, SnapshotName),
		walDir:   walDir,
		data:     make(map[string][]byte),
	}

	if err := e.loadSnapshot(); err != nil {
		return nil, err
	}

	replayed, err := e.replayWAL()
	if err != nil {
		return nil, err
	}
	e.walCount = replayed

	log, err := wal.Open(walDir, wal.Options{MaxSegmentSize: cfg.MaxSegmentSize})
	if err != nil {
		return nil, err
	}
	e.log = log
	return e, nil
}

// loadSnapshot seeds the in-memory map from the snapshot file when one exists.
// A missing snapshot is normal for a fresh store and leaves the map empty.
func (e *Engine) loadSnapshot() error {
	if !snapshot.Exists(e.snapPath) {
		return nil
	}
	data, err := snapshot.Read(e.snapPath)
	if err != nil {
		return fmt.Errorf("engine: load snapshot: %w", err)
	}
	e.data = data
	return nil
}

// replayWAL applies every record in the log directory to the in-memory map and
// returns how many records were applied.
func (e *Engine) replayWAL() (int, error) {
	records, err := wal.ReadAll(e.walDir)
	if err != nil {
		return 0, fmt.Errorf("engine: replay wal: %w", err)
	}

	applied := 0
	for i, payload := range records {
		m, err := decodeMutation(payload)
		if err != nil {
			return applied, fmt.Errorf("engine: replay wal record %d: %w", i, err)
		}
		e.apply(m)
		applied++
	}
	return applied, nil
}

// apply folds a single mutation into the in-memory map. Callers must hold the
// write lock, or be inside Open before the store is published.
func (e *Engine) apply(m mutation) {
	switch m.op {
	case opPut:
		e.data[string(m.key)] = m.value
	case opDelete:
		delete(e.data, string(m.key))
	}
}

// Put stores value under key, overwriting any previous value.
//
// The mutation reaches the WAL before the in-memory map, so a crash between the
// two leaves a log record that replay will apply, not a lost write. The value is
// copied, so the caller may reuse or modify its buffer afterwards.
func (e *Engine) Put(key, value []byte) error {
	if len(key) == 0 {
		return ErrEmptyKey
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	if e.closed {
		return ErrClosed
	}

	stored := make([]byte, len(value))
	copy(stored, value)

	if _, err := e.log.Append(encodeMutation(mutation{op: opPut, key: key, value: stored})); err != nil {
		return fmt.Errorf("engine: put %q: %w", key, err)
	}

	e.data[string(key)] = stored
	e.walCount++
	return nil
}

// Get returns a copy of the value stored under key and whether it was present.
// The copy keeps a caller from mutating the store through the returned slice.
func (e *Engine) Get(key []byte) ([]byte, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()

	stored, ok := e.data[string(key)]
	if !ok {
		return nil, false
	}

	out := make([]byte, len(stored))
	copy(out, stored)
	return out, true
}

// Has reports whether key is present without copying its value.
func (e *Engine) Has(key []byte) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()

	_, ok := e.data[string(key)]
	return ok
}

// Delete removes key from the store.
//
// Deleting an absent key is not an error: the operation is idempotent and still
// records a tombstone, so replaying the log reproduces the same final state
// regardless of the order in which a caller's puts and deletes interleave.
func (e *Engine) Delete(key []byte) error {
	if len(key) == 0 {
		return ErrEmptyKey
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	if e.closed {
		return ErrClosed
	}

	if _, err := e.log.Append(encodeMutation(mutation{op: opDelete, key: key})); err != nil {
		return fmt.Errorf("engine: delete %q: %w", key, err)
	}

	delete(e.data, string(key))
	e.walCount++
	return nil
}

// Iterate calls fn once per key in ascending byte order of the key.
//
// The keys and values handed to fn are copies. Returning a non-nil error from fn
// stops the walk immediately and Iterate returns that error unchanged, which
// lets a caller use it as an early exit.
func (e *Engine) Iterate(fn func(key, value []byte) error) error {
	if fn == nil {
		return errors.New("engine: nil iteration function")
	}

	e.mu.RLock()
	defer e.mu.RUnlock()

	for _, k := range e.sortedKeysLocked() {
		stored := e.data[k]
		value := make([]byte, len(stored))
		copy(value, stored)
		if err := fn([]byte(k), value); err != nil {
			return err
		}
	}
	return nil
}

// Keys returns every key in ascending byte order.
func (e *Engine) Keys() []string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.sortedKeysLocked()
}

// sortedKeysLocked collects and sorts the key set. Callers must hold at least
// the read lock.
func (e *Engine) sortedKeysLocked() []string {
	keys := make([]string, 0, len(e.data))
	for k := range e.data {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Compact writes the current state to a fresh snapshot and truncates the WAL.
//
// The snapshot is persisted first and the log is dropped only once the snapshot
// file has been renamed into place. If the snapshot write fails the log is left
// untouched, so the store remains recoverable from whatever it had before.
func (e *Engine) Compact() error {
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.closed {
		return ErrClosed
	}

	if err := snapshot.Write(e.snapPath, snapshot.Clone(e.data)); err != nil {
		return fmt.Errorf("engine: compact: %w", err)
	}
	if err := e.log.Truncate(); err != nil {
		return fmt.Errorf("engine: compact: truncate wal: %w", err)
	}

	e.walCount = 0
	return nil
}

// Sync flushes the active WAL segment to stable storage.
func (e *Engine) Sync() error {
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.closed {
		return ErrClosed
	}
	return e.log.Sync()
}

// Len reports the number of live keys.
func (e *Engine) Len() int {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return len(e.data)
}

// Stats reports the current shape of the store, including how many WAL records
// a subsequent Open would have to replay.
func (e *Engine) Stats() Stats {
	e.mu.RLock()
	defer e.mu.RUnlock()

	st := Stats{
		Keys:        len(e.data),
		WALRecords:  e.walCount,
		HasSnapshot: snapshot.Exists(e.snapPath),
	}
	if e.log != nil {
		if segments, err := e.log.SegmentCount(); err == nil {
			st.Segments = segments
		}
		st.WALBytes = e.log.Size()
	}
	return st
}

// Dir reports the store's root directory.
func (e *Engine) Dir() string {
	return e.dir
}

// SnapshotPath reports the path of the store's snapshot file, which may not
// exist until the first Compact.
func (e *Engine) SnapshotPath() string {
	return e.snapPath
}

// WALDir reports the directory holding the store's log segments.
func (e *Engine) WALDir() string {
	return e.walDir
}

// Close flushes and releases the WAL. Closing twice is not an error, and a
// closed store rejects further mutations with ErrClosed while still answering
// reads from the map it already holds.
func (e *Engine) Close() error {
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.closed {
		return nil
	}
	e.closed = true

	if e.log == nil {
		return nil
	}
	err := e.log.Close()
	e.log = nil
	return err
}
