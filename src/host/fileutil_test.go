package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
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

func TestKeepSaveCopy(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "Game.v1.sav")
	now := time.Date(2026, 12, 26, 21, 25, 30, 0, time.UTC)
	a, err := keepSaveCopy(p, []byte("one"), now)
	if err != nil || filepath.Base(a) != "Game.v1.short-20261226-212530.sav" {
		t.Fatalf("%s, %v", a, err)
	}
	b, err := keepSaveCopy(p, []byte("two"), now)
	if err != nil || b == a {
		t.Fatalf("%s, %v", b, err)
	}
	if x, _ := os.ReadFile(a); string(x) != "one" {
		t.Fatalf("the first copy was written over: %q", x)
	}
	if x, _ := os.ReadFile(b); string(x) != "two" {
		t.Fatalf("%q", x)
	}
	if _, err := keepSaveCopy(filepath.Join(d, "none", "a.sav"), []byte("x"), now); err == nil {
		t.Fatal("no copy, but no error")
	}
}

func TestSaveIsShort(t *testing.T) {
	for _, c := range []struct {
		b    []byte
		need int
		want bool
	}{
		{nil, 8192, false}, {[]byte{}, 8192, true}, {make([]byte, 8191), 8192, true},
		{make([]byte, 8192), 8192, false}, {make([]byte, 8240), 8192, false},
		{make([]byte, 10), 0, false}, {[]byte{}, 0, false},
	} {
		if got := saveIsShort(c.b, c.need); got != c.want {
			t.Errorf("%d of %d: %v", len(c.b), c.need, got)
		}
	}
	if saveSizeText(32768, "B") != "32 KB" || saveSizeText(512, "B") != "512 B" || saveSizeText(12345, "B") != "12345 B" {
		t.Error("size text")
	}
}
