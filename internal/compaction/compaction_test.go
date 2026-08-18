package compaction

import (
	"testing"
	"time"
)

func TestShouldCompactBySegments(t *testing.T) {
	s := NewState()
	p := Policy{MaxSegments: 5}
	if s.ShouldCompact(p, 3, 0) {
		t.Fatal("should not compact with 3 segments")
	}
	if !s.ShouldCompact(p, 5, 0) {
		t.Fatal("should compact with 5 segments")
	}
}

func TestShouldCompactByBytes(t *testing.T) {
	s := NewState()
	p := Policy{MaxWALBytes: 1000}
	if s.ShouldCompact(p, 0, 500) {
		t.Fatal("should not compact at 500 bytes")
	}
	if !s.ShouldCompact(p, 0, 1000) {
		t.Fatal("should compact at 1000 bytes")
	}
}

func TestShouldCompactByInterval(t *testing.T) {
	s := NewState()
	s.mu.Lock()
	s.lastCompactedAt = time.Now().Add(-2 * time.Hour)
	s.mu.Unlock()

	p := Policy{MaxInterval: time.Hour}
	if !s.ShouldCompact(p, 0, 0) {
		t.Fatal("should compact after interval exceeded")
	}
}

func TestMarkStartAndDone(t *testing.T) {
	s := NewState()
	if err := s.MarkStart(); err != nil {
		t.Fatal(err)
	}
	if !s.IsRunning() {
		t.Fatal("expected running")
	}
	if err := s.MarkStart(); err != ErrAlreadyRunning {
		t.Fatalf("expected ErrAlreadyRunning, got %v", err)
	}
	s.MarkDone(500)
	if s.IsRunning() {
		t.Fatal("should not be running after done")
	}
	if s.TotalRuns() != 1 {
		t.Fatalf("expected 1 run, got %d", s.TotalRuns())
	}
	if s.TotalBytesFreed() != 500 {
		t.Fatalf("expected 500 freed, got %d", s.TotalBytesFreed())
	}
}

func TestNotCompactWhileRunning(t *testing.T) {
	s := NewState()
	_ = s.MarkStart()
	p := Policy{MaxSegments: 1}
	if s.ShouldCompact(p, 100, 0) {
		t.Fatal("should not compact while running")
	}
}

func TestReset(t *testing.T) {
	s := NewState()
	_ = s.MarkStart()
	s.MarkDone(100)
	s.Reset()
	if s.TotalRuns() != 0 {
		t.Fatal("expected 0 runs after reset")
	}
}
