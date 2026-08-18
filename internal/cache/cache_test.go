package cache

import (
	"testing"
)

func TestPutGet(t *testing.T) {
	c := New(10)
	c.Put("k", []byte("v"))
	v, ok := c.Get("k")
	if !ok || string(v) != "v" {
		t.Fatal("expected hit")
	}
}

func TestMiss(t *testing.T) {
	c := New(10)
	_, ok := c.Get("x")
	if ok {
		t.Fatal("expected miss")
	}
}

func TestEviction(t *testing.T) {
	c := New(2)
	c.Put("a", []byte("1"))
	c.Put("b", []byte("2"))
	c.Put("c", []byte("3")) // evicts a
	if _, ok := c.Get("a"); ok {
		t.Fatal("a should be evicted")
	}
}

func TestDelete(t *testing.T) {
	c := New(10)
	c.Put("x", []byte("y"))
	c.Delete("x")
	if _, ok := c.Get("x"); ok {
		t.Fatal("x should be deleted")
	}
}

func TestStats(t *testing.T) {
	c := New(10)
	c.Put("k", []byte("v"))
	c.Get("k")       // hit
	c.Get("missing") // miss
	hits, misses := c.Stats()
	if hits != 1 || misses != 1 {
		t.Fatalf("hits=%d misses=%d", hits, misses)
	}
}
