// Package memtable implements a sorted in-memory key/value table used as the
// primary read/write layer in the wal-kv engine. It wraps a skip-list for
// ordered iteration and range scans, with O(log n) insert and lookup.
package memtable

import (
	"math/rand"
	"sort"
	"sync"
)

const maxLevel = 16

// entry stores a key-value pair in the skip list.
type entry struct {
	key   string
	value []byte
	next  [maxLevel]*entry
}

// Table is a concurrent-safe sorted in-memory table.
type Table struct {
	mu       sync.RWMutex
	head     *entry
	level    int
	size     int
	byteSize int64
	rng      *rand.Rand
}

// New creates an empty memtable.
func New() *Table {
	return &Table{
		head:  &entry{},
		level: 1,
		rng:   rand.New(rand.NewSource(42)),
	}
}

// Put inserts or updates a key-value pair. Returns true if the key was new.
func (t *Table) Put(key string, value []byte) bool {
	t.mu.Lock()
	defer t.mu.Unlock()

	update := make([]*entry, maxLevel)
	cur := t.head
	for i := t.level - 1; i >= 0; i-- {
		for cur.next[i] != nil && cur.next[i].key < key {
			cur = cur.next[i]
		}
		update[i] = cur
	}

	// Check if key exists.
	if cur.next[0] != nil && cur.next[0].key == key {
		old := cur.next[0]
		t.byteSize -= int64(len(old.value))
		old.value = copyBytes(value)
		t.byteSize += int64(len(value))
		return false
	}

	// Insert new node.
	lvl := t.randomLevel()
	if lvl > t.level {
		for i := t.level; i < lvl; i++ {
			update[i] = t.head
		}
		t.level = lvl
	}

	node := &entry{key: key, value: copyBytes(value)}
	for i := 0; i < lvl; i++ {
		node.next[i] = update[i].next[i]
		update[i].next[i] = node
	}
	t.size++
	t.byteSize += int64(len(key) + len(value))
	return true
}

// Get retrieves the value for a key. Returns nil, false if not found.
func (t *Table) Get(key string) ([]byte, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	cur := t.head
	for i := t.level - 1; i >= 0; i-- {
		for cur.next[i] != nil && cur.next[i].key < key {
			cur = cur.next[i]
		}
	}
	if cur.next[0] != nil && cur.next[0].key == key {
		return copyBytes(cur.next[0].value), true
	}
	return nil, false
}

// Delete removes a key. Returns true if the key existed.
func (t *Table) Delete(key string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()

	update := make([]*entry, maxLevel)
	cur := t.head
	for i := t.level - 1; i >= 0; i-- {
		for cur.next[i] != nil && cur.next[i].key < key {
			cur = cur.next[i]
		}
		update[i] = cur
	}

	target := cur.next[0]
	if target == nil || target.key != key {
		return false
	}

	for i := 0; i < t.level; i++ {
		if update[i].next[i] != target {
			break
		}
		update[i].next[i] = target.next[i]
	}

	// Reduce level if needed.
	for t.level > 1 && t.head.next[t.level-1] == nil {
		t.level--
	}
	t.size--
	t.byteSize -= int64(len(target.key) + len(target.value))
	return true
}

// Len returns the number of entries.
func (t *Table) Len() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.size
}

// ByteSize returns the approximate byte size of all keys and values.
func (t *Table) ByteSize() int64 {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.byteSize
}

// Keys returns all keys in sorted order.
func (t *Table) Keys() []string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make([]string, 0, t.size)
	cur := t.head.next[0]
	for cur != nil {
		out = append(out, cur.key)
		cur = cur.next[0]
	}
	return out
}

// Range returns all key/value pairs where start <= key < end.
func (t *Table) Range(start, end string) []KV {
	t.mu.RLock()
	defer t.mu.RUnlock()

	var out []KV
	cur := t.head
	for i := t.level - 1; i >= 0; i-- {
		for cur.next[i] != nil && cur.next[i].key < start {
			cur = cur.next[i]
		}
	}
	cur = cur.next[0]
	for cur != nil && cur.key < end {
		out = append(out, KV{Key: cur.key, Value: copyBytes(cur.value)})
		cur = cur.next[0]
	}
	return out
}

// Prefix returns all entries whose key starts with the given prefix.
func (t *Table) Prefix(prefix string) []KV {
	t.mu.RLock()
	defer t.mu.RUnlock()

	var out []KV
	cur := t.head
	for i := t.level - 1; i >= 0; i-- {
		for cur.next[i] != nil && cur.next[i].key < prefix {
			cur = cur.next[i]
		}
	}
	cur = cur.next[0]
	for cur != nil && len(cur.key) >= len(prefix) && cur.key[:len(prefix)] == prefix {
		out = append(out, KV{Key: cur.key, Value: copyBytes(cur.value)})
		cur = cur.next[0]
	}
	return out
}

// All returns all entries in sorted order.
func (t *Table) All() []KV {
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make([]KV, 0, t.size)
	cur := t.head.next[0]
	for cur != nil {
		out = append(out, KV{Key: cur.key, Value: copyBytes(cur.value)})
		cur = cur.next[0]
	}
	return out
}

// Clear removes all entries.
func (t *Table) Clear() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.head = &entry{}
	t.level = 1
	t.size = 0
	t.byteSize = 0
}

// Merge applies all entries from other into t. Existing keys are overwritten.
func (t *Table) Merge(other *Table) {
	for _, kv := range other.All() {
		t.Put(kv.Key, kv.Value)
	}
}

// TopN returns the first n keys in sorted order.
func (t *Table) TopN(n int) []KV {
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make([]KV, 0, n)
	cur := t.head.next[0]
	for cur != nil && len(out) < n {
		out = append(out, KV{Key: cur.key, Value: copyBytes(cur.value)})
		cur = cur.next[0]
	}
	return out
}

// Contains reports whether key exists in the table.
func (t *Table) Contains(key string) bool {
	_, ok := t.Get(key)
	return ok
}

// KV is a key-value pair.
type KV struct {
	Key   string
	Value []byte
}

// SortByKey sorts a slice of KV by key.
func SortByKey(kvs []KV) {
	sort.Slice(kvs, func(i, j int) bool {
		return kvs[i].Key < kvs[j].Key
	})
}

func (t *Table) randomLevel() int {
	lvl := 1
	for lvl < maxLevel && t.rng.Float64() < 0.5 {
		lvl++
	}
	return lvl
}

func copyBytes(b []byte) []byte {
	if b == nil {
		return nil
	}
	c := make([]byte, len(b))
	copy(c, b)
	return c
}
