package memtable

import (
	"fmt"
	"testing"
)

func TestPutAndGet(t *testing.T) {
	tbl := New()
	isNew := tbl.Put("hello", []byte("world"))
	if !isNew {
		t.Fatal("expected new key")
	}
	v, ok := tbl.Get("hello")
	if !ok || string(v) != "world" {
		t.Fatalf("get: %q %v", v, ok)
	}
}

func TestOverwrite(t *testing.T) {
	tbl := New()
	tbl.Put("k", []byte("v1"))
	isNew := tbl.Put("k", []byte("v2"))
	if isNew {
		t.Fatal("expected overwrite, not new")
	}
	v, _ := tbl.Get("k")
	if string(v) != "v2" {
		t.Fatalf("expected v2, got %s", v)
	}
}

func TestDelete(t *testing.T) {
	tbl := New()
	tbl.Put("x", []byte("y"))
	ok := tbl.Delete("x")
	if !ok {
		t.Fatal("expected true from delete")
	}
	if tbl.Contains("x") {
		t.Fatal("key should be deleted")
	}
	if tbl.Delete("x") {
		t.Fatal("double delete should return false")
	}
}

func TestRange(t *testing.T) {
	tbl := New()
	for i := 0; i < 10; i++ {
		tbl.Put(fmt.Sprintf("key_%02d", i), []byte("v"))
	}
	got := tbl.Range("key_03", "key_07")
	if len(got) != 4 {
		t.Fatalf("expected 4, got %d", len(got))
	}
}

func TestPrefix(t *testing.T) {
	tbl := New()
	tbl.Put("user:1", []byte("a"))
	tbl.Put("user:2", []byte("b"))
	tbl.Put("order:1", []byte("c"))

	got := tbl.Prefix("user:")
	if len(got) != 2 {
		t.Fatalf("expected 2, got %d", len(got))
	}
}

func TestSortedOrder(t *testing.T) {
	tbl := New()
	tbl.Put("banana", []byte{})
	tbl.Put("apple", []byte{})
	tbl.Put("cherry", []byte{})

	keys := tbl.Keys()
	if keys[0] != "apple" || keys[1] != "banana" || keys[2] != "cherry" {
		t.Fatalf("not sorted: %v", keys)
	}
}

func TestByteSize(t *testing.T) {
	tbl := New()
	tbl.Put("abc", []byte("12345"))
	if tbl.ByteSize() != 8 {
		t.Fatalf("expected 8, got %d", tbl.ByteSize())
	}
	tbl.Delete("abc")
	if tbl.ByteSize() != 0 {
		t.Fatalf("expected 0 after delete, got %d", tbl.ByteSize())
	}
}

func TestClear(t *testing.T) {
	tbl := New()
	for i := 0; i < 50; i++ {
		tbl.Put(fmt.Sprintf("k%d", i), []byte("v"))
	}
	tbl.Clear()
	if tbl.Len() != 0 {
		t.Fatal("expected empty after clear")
	}
}

func TestTopN(t *testing.T) {
	tbl := New()
	for i := 0; i < 20; i++ {
		tbl.Put(fmt.Sprintf("k_%02d", i), []byte("v"))
	}
	top := tbl.TopN(5)
	if len(top) != 5 {
		t.Fatalf("expected 5, got %d", len(top))
	}
	if top[0].Key != "k_00" {
		t.Fatalf("first key should be k_00, got %s", top[0].Key)
	}
}
