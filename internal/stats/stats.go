// Package stats collects runtime metrics for the wal-kv engine: operation
// counts, latencies, and WAL/snapshot sizes.
package stats

import (
	"encoding/json"
	"sync/atomic"
	"time"
)

// Metrics holds atomic counters for engine operations.
type Metrics struct {
	Puts       atomic.Int64
	Gets       atomic.Int64
	Deletes    atomic.Int64
	Compacts   atomic.Int64
	BytesWrite atomic.Int64
	BytesRead  atomic.Int64
	Misses     atomic.Int64
	Errors     atomic.Int64
}

// Snapshot captures current metric values.
type Snapshot struct {
	Puts       int64     `json:"puts"`
	Gets       int64     `json:"gets"`
	Deletes    int64     `json:"deletes"`
	Compacts   int64     `json:"compacts"`
	BytesWrite int64     `json:"bytes_write"`
	BytesRead  int64     `json:"bytes_read"`
	Misses     int64     `json:"misses"`
	Errors     int64     `json:"errors"`
	TakenAt    time.Time `json:"taken_at"`
}

// Take returns a point-in-time snapshot of all metrics.
func (m *Metrics) Take() Snapshot {
	return Snapshot{
		Puts:       m.Puts.Load(),
		Gets:       m.Gets.Load(),
		Deletes:    m.Deletes.Load(),
		Compacts:   m.Compacts.Load(),
		BytesWrite: m.BytesWrite.Load(),
		BytesRead:  m.BytesRead.Load(),
		Misses:     m.Misses.Load(),
		Errors:     m.Errors.Load(),
		TakenAt:    time.Now(),
	}
}

// Reset zeroes all counters.
func (m *Metrics) Reset() {
	m.Puts.Store(0)
	m.Gets.Store(0)
	m.Deletes.Store(0)
	m.Compacts.Store(0)
	m.BytesWrite.Store(0)
	m.BytesRead.Store(0)
	m.Misses.Store(0)
	m.Errors.Store(0)
}

// JSON returns the metrics as formatted JSON.
func (m *Metrics) JSON() ([]byte, error) {
	snap := m.Take()
	return json.MarshalIndent(snap, "", "  ")
}

// HitRate returns the cache hit ratio (gets - misses) / gets.
func (m *Metrics) HitRate() float64 {
	gets := m.Gets.Load()
	if gets == 0 {
		return 0
	}
	misses := m.Misses.Load()
	return float64(gets-misses) / float64(gets)
}

// LatencyTracker records operation latencies.
type LatencyTracker struct {
	samples []time.Duration
	maxLen  int
}

// NewLatencyTracker creates a tracker that keeps the last maxLen samples.
func NewLatencyTracker(maxLen int) *LatencyTracker {
	if maxLen <= 0 {
		maxLen = 1000
	}
	return &LatencyTracker{
		samples: make([]time.Duration, 0, maxLen),
		maxLen:  maxLen,
	}
}

// Record adds a latency sample.
func (lt *LatencyTracker) Record(d time.Duration) {
	if len(lt.samples) >= lt.maxLen {
		copy(lt.samples, lt.samples[1:])
		lt.samples = lt.samples[:len(lt.samples)-1]
	}
	lt.samples = append(lt.samples, d)
}

// Avg returns the average latency of recorded samples.
func (lt *LatencyTracker) Avg() time.Duration {
	if len(lt.samples) == 0 {
		return 0
	}
	var total time.Duration
	for _, s := range lt.samples {
		total += s
	}
	return total / time.Duration(len(lt.samples))
}

// Count returns the number of samples recorded.
func (lt *LatencyTracker) Count() int {
	return len(lt.samples)
}

// Max returns the maximum recorded latency.
func (lt *LatencyTracker) Max() time.Duration {
	var max time.Duration
	for _, s := range lt.samples {
		if s > max {
			max = s
		}
	}
	return max
}

// Min returns the minimum recorded latency.
func (lt *LatencyTracker) Min() time.Duration {
	if len(lt.samples) == 0 {
		return 0
	}
	min := lt.samples[0]
	for _, s := range lt.samples[1:] {
		if s < min {
			min = s
		}
	}
	return min
}

// Reset clears all samples.
func (lt *LatencyTracker) Reset() {
	lt.samples = lt.samples[:0]
}
