package batch

import (
	"testing"
)

func TestPutAndLen(t *testing.T) {
	b := New()
	_ = b.Put([]byte("k1"), []byte("v1"))
	_ = b.Put([]byte("k2"), []byte("v2"))
	if b.Len() != 2 {
		t.Fatalf("expected 2, got %d", b.Len())
	}
}

func TestSealPreventsOps(t *testing.T) {
	b := New()
	b.Seal()
	if err := b.Put([]byte("x"), []byte("y")); err != ErrSealed {
		t.Fatalf("expected ErrSealed, got %v", err)
	}
	if err := b.Delete([]byte("x")); err != ErrSealed {
		t.Fatalf("expected ErrSealed, got %v", err)
	}
}

func TestEncodeDecode(t *testing.T) {
	b := New()
	_ = b.Put([]byte("hello"), []byte("world"))
	_ = b.Delete([]byte("gone"))

	data := b.Encode()
	b2, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	if b2.Len() != 2 {
		t.Fatalf("expected 2 ops, got %d", b2.Len())
	}
	ops := b2.Ops()
	if ops[0].Kind != KindPut || string(ops[0].Key) != "hello" {
		t.Fatal("first op mismatch")
	}
	if ops[1].Kind != KindDelete || string(ops[1].Key) != "gone" {
		t.Fatal("second op mismatch")
	}
}

func TestDecodeCorrupt(t *testing.T) {
	b := New()
	_ = b.Put([]byte("k"), []byte("v"))
	data := b.Encode()
	// Flip a byte.
	data[5] ^= 0xFF
	_, err := Decode(data)
	if err == nil {
		t.Fatal("expected error on corrupt data")
	}
}

func TestReset(t *testing.T) {
	b := New()
	_ = b.Put([]byte("k"), []byte("v"))
	b.Seal()
	b.Reset()
	if b.IsSealed() {
		t.Fatal("should be unsealed after reset")
	}
	if b.Len() != 0 {
		t.Fatal("should be empty after reset")
	}
}
