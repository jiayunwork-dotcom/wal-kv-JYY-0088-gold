// Package cache implements a simple LRU read cache for wal-kv to reduce
// repeated memtable lookups for hot keys.
package cache

import (
	"container/list"
	"sync"
)

type item struct {
	key   string
	value []byte
}

// LRU is a fixed-size LRU cache.
type LRU struct {
	mu       sync.Mutex
	cap      int
	ll       *list.List
	items    map[string]*list.Element
	hits     int64
	misses   int64
}

// New creates an LRU with the given capacity.
func New(capacity int) *LRU {
	return &LRU{
		cap:   capacity,
		ll:    list.New(),
		items: make(map[string]*list.Element, capacity),
	}
}

// Get returns the cached value and true on hit.
func (c *LRU) Get(key string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cap <= 0 {
		c.misses++
		return nil, false
	}
	elem, ok := c.items[key]
	if !ok {
		c.misses++
		return nil, false
	}
	c.ll.MoveToFront(elem)
	c.hits++
	v := elem.Value.(*item).value
	out := make([]byte, len(v))
	copy(out, v)
	return out, true
}

// Put inserts or updates a value.
func (c *LRU) Put(key string, value []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cap <= 0 {
		return
	}
	if elem, ok := c.items[key]; ok {
		c.ll.MoveToFront(elem)
		elem.Value.(*item).value = dup(value)
		return
	}
	if c.ll.Len() >= c.cap {
		back := c.ll.Back()
		if back != nil {
			c.ll.Remove(back)
			delete(c.items, back.Value.(*item).key)
		}
	}
	elem := c.ll.PushFront(&item{key: key, value: dup(value)})
	c.items[key] = elem
}

// Delete removes a key.
func (c *LRU) Delete(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	elem, ok := c.items[key]
	if !ok {
		return
	}
	c.ll.Remove(elem)
	delete(c.items, key)
}

// Len returns the current number of entries.
func (c *LRU) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ll.Len()
}

// Clear removes all entries.
func (c *LRU) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ll.Init()
	c.items = make(map[string]*list.Element, c.cap)
}

// Stats returns hit and miss counts.
func (c *LRU) Stats() (hits, misses int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.hits, c.misses
}

func dup(b []byte) []byte {
	if b == nil {
		return nil
	}
	out := make([]byte, len(b))
	copy(out, b)
	return out
}
