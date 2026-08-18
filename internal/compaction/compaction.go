// Package compaction implements the log compaction strategy for wal-kv. It
// decides when to trigger a compaction based on configurable thresholds (WAL
// segment count, total WAL size, or time since last compaction) and
// orchestrates the compaction process.
package compaction

import (
	"errors"
	"sync"
	"time"
)

// ErrAlreadyRunning is returned when a compaction is requested while one is
// already in progress.
var ErrAlreadyRunning = errors.New("compaction: already running")

// Policy configures when auto-compaction triggers.
type Policy struct {
	// MaxSegments triggers compaction once this many WAL segments exist.
	MaxSegments int
	// MaxWALBytes triggers compaction once WAL size exceeds this.
	MaxWALBytes int64
	// MaxInterval triggers compaction if this duration has elapsed since the
	// last compaction.
	MaxInterval time.Duration
}

// DefaultPolicy returns conservative defaults.
func DefaultPolicy() Policy {
	return Policy{
		MaxSegments: 10,
		MaxWALBytes: 64 << 20, // 64 MB
		MaxInterval: 30 * time.Minute,
	}
}

// State tracks compaction metrics.
type State struct {
	mu              sync.Mutex
	lastCompactedAt time.Time
	running         bool
	totalRuns       int
	totalBytesFreed int64
}

// NewState creates a fresh compaction state.
func NewState() *State {
	return &State{
		lastCompactedAt: time.Now(),
	}
}

// ShouldCompact evaluates whether compaction should trigger based on the
// current WAL metrics and the configured policy.
func (s *State) ShouldCompact(policy Policy, segments int, walBytes int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return false
	}
	if policy.MaxSegments > 0 && segments >= policy.MaxSegments {
		return true
	}
	if policy.MaxWALBytes > 0 && walBytes >= policy.MaxWALBytes {
		return true
	}
	if policy.MaxInterval > 0 && time.Since(s.lastCompactedAt) >= policy.MaxInterval {
		return true
	}
	return false
}

// MarkStart marks a compaction as started. Returns ErrAlreadyRunning if one is
// in progress.
func (s *State) MarkStart() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return ErrAlreadyRunning
	}
	s.running = true
	return nil
}

// MarkDone marks a compaction as finished and records metrics.
func (s *State) MarkDone(bytesFreed int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running = false
	s.lastCompactedAt = time.Now()
	s.totalRuns++
	s.totalBytesFreed += bytesFreed
}

// IsRunning reports whether a compaction is currently in progress.
func (s *State) IsRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

// TotalRuns returns how many compactions have completed.
func (s *State) TotalRuns() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.totalRuns
}

// TotalBytesFreed returns cumulative bytes reclaimed.
func (s *State) TotalBytesFreed() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.totalBytesFreed
}

// LastCompactedAt returns the timestamp of the most recent compaction.
func (s *State) LastCompactedAt() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastCompactedAt
}

// Reset clears all state.
func (s *State) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running = false
	s.totalRuns = 0
	s.totalBytesFreed = 0
	s.lastCompactedAt = time.Now()
}
