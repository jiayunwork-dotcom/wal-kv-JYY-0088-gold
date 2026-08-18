package engine

import (
	"sort"
)

// Iterator provides sorted sequential access to all live key-value pairs.
type Iterator struct {
	eng  *Engine
	keys []string
	pos  int
}

// Iter returns an iterator over all live keys in sorted order.
func (e *Engine) Iter() *Iterator {
	e.mu.RLock()
	keys := make([]string, 0, len(e.data))
	for k := range e.data {
		keys = append(keys, k)
	}
	e.mu.RUnlock()
	sort.Strings(keys)
	return &Iterator{eng: e, keys: keys}
}

// Valid reports whether the iterator points to a valid entry.
func (it *Iterator) Valid() bool {
	return it.pos < len(it.keys)
}

// Next advances to the next key.
func (it *Iterator) Next() {
	it.pos++
}

// Key returns the current key.
func (it *Iterator) Key() string {
	if !it.Valid() {
		return ""
	}
	return it.keys[it.pos]
}

// Value returns the current value.
func (it *Iterator) Value() []byte {
	if !it.Valid() {
		return nil
	}
	it.eng.mu.RLock()
	v := it.eng.data[it.keys[it.pos]]
	it.eng.mu.RUnlock()
	out := make([]byte, len(v))
	copy(out, v)
	return out
}

// Rewind resets to the beginning.
func (it *Iterator) Rewind() {
	it.pos = 0
}

// Seek positions at the first key >= target.
func (it *Iterator) Seek(target string) {
	it.pos = sort.SearchStrings(it.keys, target)
}

// Count returns total keys the iterator covers.
func (it *Iterator) Count() int {
	return len(it.keys)
}

// Prefix returns an iterator that only visits keys with the given prefix.
func (e *Engine) Prefix(prefix string) *Iterator {
	e.mu.RLock()
	var keys []string
	for k := range e.data {
		if len(k) >= len(prefix) && k[:len(prefix)] == prefix {
			keys = append(keys, k)
		}
	}
	e.mu.RUnlock()
	sort.Strings(keys)
	return &Iterator{eng: e, keys: keys}
}
