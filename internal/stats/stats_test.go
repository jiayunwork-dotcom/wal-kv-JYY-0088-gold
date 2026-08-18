package stats

import (
	"testing"
	"time"
)

func TestMetricsTake(t *testing.T) {
	m := &Metrics{}
	m.Puts.Add(5)
	m.Gets.Add(10)
	snap := m.Take()
	if snap.Puts != 5 || snap.Gets != 10 {
		t.Fatalf("unexpected: %+v", snap)
	}
}

func TestMetricsReset(t *testing.T) {
	m := &Metrics{}
	m.Puts.Add(100)
	m.Reset()
	if m.Puts.Load() != 0 {
		t.Fatal("expected 0 after reset")
	}
}

func TestHitRate(t *testing.T) {
	m := &Metrics{}
	m.Gets.Add(100)
	m.Misses.Add(25)
	rate := m.HitRate()
	if rate < 0.74 || rate > 0.76 {
		t.Fatalf("expected ~0.75, got %f", rate)
	}
}

func TestLatencyTracker(t *testing.T) {
	lt := NewLatencyTracker(5)
	lt.Record(10 * time.Millisecond)
	lt.Record(20 * time.Millisecond)
	lt.Record(30 * time.Millisecond)

	if lt.Count() != 3 {
		t.Fatalf("expected 3 samples, got %d", lt.Count())
	}
	if lt.Min() != 10*time.Millisecond {
		t.Fatalf("min=%v", lt.Min())
	}
	if lt.Max() != 30*time.Millisecond {
		t.Fatalf("max=%v", lt.Max())
	}
	avg := lt.Avg()
	if avg != 20*time.Millisecond {
		t.Fatalf("avg=%v", avg)
	}
}

func TestLatencyTrackerOverflow(t *testing.T) {
	lt := NewLatencyTracker(3)
	lt.Record(1 * time.Millisecond)
	lt.Record(2 * time.Millisecond)
	lt.Record(3 * time.Millisecond)
	lt.Record(4 * time.Millisecond) // should evict 1ms

	if lt.Count() != 3 {
		t.Fatalf("expected 3, got %d", lt.Count())
	}
	if lt.Min() != 2*time.Millisecond {
		t.Fatalf("expected min 2ms, got %v", lt.Min())
	}
}
