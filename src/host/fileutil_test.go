package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadSave(t *testing.T) {
	d := t.TempDir()
	if b, err := readSave(filepath.Join(d, "none.sav")); b != nil || err != nil {
		t.Fatalf("no save is a new game: %v, %v", b, err)
	}
	p := filepath.Join(d, "a.sav")
	os.WriteFile(p, []byte("abc"), 0o644)
	if b, err := readSave(p); string(b) != "abc" || err != nil {
		t.Fatalf("%q, %v", b, err)
	}
	// There, but not readable: must not look like a new game.
	if _, err := readSave(d); err == nil {
		t.Fatal("an unreadable save was taken for no save")
	}
}

func TestWriteFileAtomicFailure(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "a.sav")
	if err := writeFileAtomic(p, []byte("old")); err != nil {
		t.Fatal(err)
	}
	os.Mkdir(p+".tmp", 0o755) // the write cannot happen
	if err := writeFileAtomic(p, []byte("new")); err == nil {
		t.Fatal("no error")
	}
	if b, _ := os.ReadFile(p); string(b) != "old" {
		t.Fatalf("the old save was lost: %q", b)
	}
}
