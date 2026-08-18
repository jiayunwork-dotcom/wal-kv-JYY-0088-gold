// Package bloom implements a Bloom filter for fast negative lookups in wal-kv.
// Before scanning the memtable or WAL for a key, the engine can check the
// bloom filter to avoid unnecessary work for keys that were never written.
package bloom

import (
	"hash/fnv"
	"math"
	"sync"
)

// Filter is a concurrent-safe Bloom filter.
type Filter struct {
	mu   sync.RWMutex
	bits []uint64
	m    uint64
	k    uint64
	n    uint64
}

// New creates a filter sized for expectedN items at fpRate false-positive rate.
func New(expectedN int, fpRate float64) *Filter {
	if expectedN <= 0 {
		expectedN = 1
	}
	if fpRate <= 0 || fpRate >= 1 {
		fpRate = 0.01
	}
	m := uint64(math.Ceil(-float64(expectedN) * math.Log(fpRate) / (math.Ln2 * math.Ln2)))
	if m == 0 {
		m = 1
	}
	k := uint64(math.Round(float64(m) / float64(expectedN) * math.Ln2))
	if k == 0 {
		k = 1
	}
	words := (m + 63) / 64
	return &Filter{bits: make([]uint64, words), m: m, k: k}
}

// Add inserts key into the filter.
func (f *Filter) Add(key []byte) {
	h1, h2 := hashes(key)
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := uint64(0); i < f.k; i++ {
		pos := (h1 + i*h2) % f.m
		f.bits[pos/64] |= 1 << (pos % 64)
	}
	f.n++
}

// MayContain returns false if the key is definitely not in the set.
func (f *Filter) MayContain(key []byte) bool {
	h1, h2 := hashes(key)
	f.mu.RLock()
	defer f.mu.RUnlock()
	for i := uint64(0); i < f.k; i++ {
		pos := (h1 + i*h2) % f.m
		if f.bits[pos/64]&(1<<(pos%64)) == 0 {
			return false
		}
	}
	return true
}

// Count returns items added.
func (f *Filter) Count() uint64 {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.n
}

// Reset clears the filter.
func (f *Filter) Reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.bits {
		f.bits[i] = 0
	}
	f.n = 0
}

// FillRatio returns the fraction of set bits.
func (f *Filter) FillRatio() float64 {
	f.mu.RLock()
	defer f.mu.RUnlock()
	var set uint64
	for _, w := range f.bits {
		set += popcount64(w)
	}
	return float64(set) / float64(f.m)
}

func hashes(key []byte) (uint64, uint64) {
	h1 := fnv.New64a()
	_, _ = h1.Write(key)
	v1 := h1.Sum64()
	h2 := fnv.New64()
	_, _ = h2.Write(key)
	v2 := h2.Sum64()
	if v2 == 0 {
		v2 = 1
	}
	return v1, v2
}

func popcount64(x uint64) uint64 {
	x = x - ((x >> 1) & 0x5555555555555555)
	x = (x & 0x3333333333333333) + ((x >> 2) & 0x3333333333333333)
	x = (x + (x >> 4)) & 0x0f0f0f0f0f0f0f0f
	return (x * 0x0101010101010101) >> 56
}
