// Package index implements a secondary index layer for wal-kv. It allows
// building in-memory indexes on arbitrary key prefixes or patterns for
// efficient lookups without scanning the entire keyspace.
package index

import (
	"sort"
	"strings"
	"sync"
)

// SecondaryIndex maintains a mapping from index key -> set of primary keys.
type SecondaryIndex struct {
	mu      sync.RWMutex
	name    string
	entries map[string]map[string]struct{}
}

// New creates a named secondary index.
func New(name string) *SecondaryIndex {
	return &SecondaryIndex{
		name:    name,
		entries: make(map[string]map[string]struct{}),
	}
}

// Name returns the index name.
func (idx *SecondaryIndex) Name() string { return idx.name }

// Add associates primaryKey with indexKey.
func (idx *SecondaryIndex) Add(indexKey, primaryKey string) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	m, ok := idx.entries[indexKey]
	if !ok {
		m = make(map[string]struct{})
		idx.entries[indexKey] = m
	}
	m[primaryKey] = struct{}{}
}

// Remove disassociates primaryKey from indexKey.
func (idx *SecondaryIndex) Remove(indexKey, primaryKey string) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	m, ok := idx.entries[indexKey]
	if !ok {
		return
	}
	delete(m, primaryKey)
	if len(m) == 0 {
		delete(idx.entries, indexKey)
	}
}

// RemovePrimary removes a primary key from all index entries.
func (idx *SecondaryIndex) RemovePrimary(primaryKey string) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	for ik, m := range idx.entries {
		delete(m, primaryKey)
		if len(m) == 0 {
			delete(idx.entries, ik)
		}
	}
}

// Lookup returns all primary keys associated with indexKey, sorted.
func (idx *SecondaryIndex) Lookup(indexKey string) []string {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	m, ok := idx.entries[indexKey]
	if !ok {
		return nil
	}
	out := make([]string, 0, len(m))
	for pk := range m {
		out = append(out, pk)
	}
	sort.Strings(out)
	return out
}

// LookupPrefix returns all primary keys whose index key starts with prefix.
func (idx *SecondaryIndex) LookupPrefix(prefix string) []string {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	seen := make(map[string]struct{})
	for ik, m := range idx.entries {
		if strings.HasPrefix(ik, prefix) {
			for pk := range m {
				seen[pk] = struct{}{}
			}
		}
	}
	out := make([]string, 0, len(seen))
	for pk := range seen {
		out = append(out, pk)
	}
	sort.Strings(out)
	return out
}

// IndexKeys returns all distinct index keys, sorted.
func (idx *SecondaryIndex) IndexKeys() []string {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	out := make([]string, 0, len(idx.entries))
	for ik := range idx.entries {
		out = append(out, ik)
	}
	sort.Strings(out)
	return out
}

// Len returns the number of distinct index keys.
func (idx *SecondaryIndex) Len() int {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	return len(idx.entries)
}

// TotalAssociations returns the total number of (indexKey, primaryKey) pairs.
func (idx *SecondaryIndex) TotalAssociations() int {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	count := 0
	for _, m := range idx.entries {
		count += len(m)
	}
	return count
}

// Clear removes all entries.
func (idx *SecondaryIndex) Clear() {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	idx.entries = make(map[string]map[string]struct{})
}

// Has reports whether indexKey has any associated primary keys.
func (idx *SecondaryIndex) Has(indexKey string) bool {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	m, ok := idx.entries[indexKey]
	return ok && len(m) > 0
}
