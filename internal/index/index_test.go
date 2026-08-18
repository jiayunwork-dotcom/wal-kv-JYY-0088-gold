package index

import (
	"testing"
)

func TestAddAndLookup(t *testing.T) {
	idx := New("category")
	idx.Add("sports", "doc1")
	idx.Add("sports", "doc2")
	idx.Add("music", "doc3")

	got := idx.Lookup("sports")
	if len(got) != 2 {
		t.Fatalf("expected 2, got %d", len(got))
	}
}

func TestRemove(t *testing.T) {
	idx := New("tags")
	idx.Add("go", "pkg1")
	idx.Add("go", "pkg2")
	idx.Remove("go", "pkg1")

	got := idx.Lookup("go")
	if len(got) != 1 || got[0] != "pkg2" {
		t.Fatalf("unexpected: %v", got)
	}
}

func TestRemovePrimary(t *testing.T) {
	idx := New("test")
	idx.Add("a", "p1")
	idx.Add("b", "p1")
	idx.Add("a", "p2")

	idx.RemovePrimary("p1")
	if idx.Has("b") {
		t.Fatal("b should be empty after removing p1")
	}
	got := idx.Lookup("a")
	if len(got) != 1 || got[0] != "p2" {
		t.Fatalf("unexpected: %v", got)
	}
}

func TestLookupPrefix(t *testing.T) {
	idx := New("path")
	idx.Add("user:active", "u1")
	idx.Add("user:inactive", "u2")
	idx.Add("order:pending", "o1")

	got := idx.LookupPrefix("user:")
	if len(got) != 2 {
		t.Fatalf("expected 2, got %d", len(got))
	}
}

func TestClear(t *testing.T) {
	idx := New("test")
	idx.Add("k", "v")
	idx.Clear()
	if idx.Len() != 0 {
		t.Fatal("expected empty after clear")
	}
}

func TestTotalAssociations(t *testing.T) {
	idx := New("test")
	idx.Add("a", "1")
	idx.Add("a", "2")
	idx.Add("b", "3")
	if idx.TotalAssociations() != 3 {
		t.Fatalf("expected 3, got %d", idx.TotalAssociations())
	}
}
