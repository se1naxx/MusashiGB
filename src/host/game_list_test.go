package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func headerROM(mark byte) []byte {
	b := make([]byte, 0x8000)
	for i := 0; i < gameHeaderSize; i++ {
		b[gameHeaderAt+i] = mark
	}
	return b
}

func TestGameList(t *testing.T) {
	dir := t.TempDir()
	put := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	a, b := put("a.gb", headerROM(1)), put("b.gbc", headerROM(2))
	short := put("short.gb", []byte("x"))
	zp := filepath.Join(dir, "run.zip")
	f, _ := os.Create(zp)
	z := zip.NewWriter(f)
	w, _ := z.Create("readme.txt")
	w.Write(make([]byte, 0x200))
	w, _ = z.Create("game.gbc")
	w.Write(headerROM(3))
	z.Close()
	f.Close()

	var d gameDesk
	d.setRunning(zp) // not in the user's list, but running
	paths := func() []string { return []string{a, b, short, filepath.Join(dir, "gone.gb")} }
	ask := func(max int) ([]gameHeader, bool) {
		for i := 0; ; i++ {
			out, first, more := d.list(max, paths)
			if !more {
				return out, first
			}
			if i > 1000 {
				t.Fatal("never ready")
			}
			time.Sleep(time.Millisecond)
		}
	}
	out, first := ask(10)
	if len(out) != 3 || !first || out[0][0] != 3 || out[1][0] != 1 || out[2][0] != 2 {
		t.Fatalf("got %d, first %v", len(out), first)
	}
	// The running game stays even when there is little room.
	if out, first = ask(1); len(out) != 1 || !first || out[0][0] != 3 {
		t.Error("max 1:", len(out), first)
	}
	// A running game that is in the list is not listed twice.
	d.setRunning(b)
	if out, first = ask(10); len(out) != 2 || !first || out[0][0] != 2 || out[1][0] != 1 {
		t.Error("running b:", len(out), first)
	}
	// A changed file is read again.
	os.WriteFile(a, append(headerROM(9), 0), 0644)
	d.last = time.Time{}
	if out, _ = ask(10); len(out) != 2 || out[1][0] != 9 {
		t.Error("changed file not read")
	}
	d.setRunning("")
	if _, first = ask(10); first {
		t.Error("nothing runs")
	}
}
