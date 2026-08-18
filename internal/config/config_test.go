package config

import (
	"strings"
	"testing"
)

func TestDefaultIsValid(t *testing.T) {
	c := Default()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestValidateRejectsNegative(t *testing.T) {
	c := Default()
	c.MaxSegmentSize = -1
	if err := c.Validate(); err == nil {
		t.Fatal("expected error")
	}
}

func TestSaveAndLoad(t *testing.T) {
	dir := t.TempDir()
	c := Default()
	c.CacheSize = 999
	if err := c.Save(dir); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.CacheSize != 999 {
		t.Fatalf("expected 999, got %d", loaded.CacheSize)
	}
}

func TestLoadMissing(t *testing.T) {
	c, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if c.CacheSize != Default().CacheSize {
		t.Fatal("expected default")
	}
}

func TestReadFromInvalid(t *testing.T) {
	_, err := ReadFrom(strings.NewReader(`{"bloom_fp_rate": 5.0}`))
	if err == nil {
		t.Fatal("expected error for invalid fp rate")
	}
}
