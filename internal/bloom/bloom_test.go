package bloom

import (
	"fmt"
	"testing"
)

func TestAddAndMayContain(t *testing.T) {
	f := New(100, 0.01)
	f.Add([]byte("hello"))
	if !f.MayContain([]byte("hello")) {
		t.Fatal("expected true")
	}
}

func TestMissing(t *testing.T) {
	f := New(100, 0.01)
	f.Add([]byte("exists"))
	fp := 0
	for i := 0; i < 1000; i++ {
		if f.MayContain([]byte(fmt.Sprintf("miss_%d", i))) {
			fp++
		}
	}
	if fp > 50 {
		t.Fatalf("too many FP: %d", fp)
	}
}

func TestReset(t *testing.T) {
	f := New(100, 0.01)
	f.Add([]byte("k"))
	f.Reset()
	if f.MayContain([]byte("k")) {
		t.Fatal("should not contain after reset")
	}
}
