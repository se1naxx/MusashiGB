//go:build windows

package main

import (
	"os"
	"path/filepath"
	"testing"
)

// 0.8.7 fix16: the ROM list shows bare filenames; the "roms/"
// prefix is kept only when the same filename exists in both
// places, so the two can still be told apart.
func TestCollectROMsBareLabels(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "roms"), 0755); err != nil {
		t.Fatal(err)
	}
	mk := func(p string) {
		if err := os.WriteFile(p, []byte("x"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	mk(filepath.Join(dir, "roms", "AAA.gbc"))
	mk(filepath.Join(dir, "roms", "DUP.gbc"))
	mk(filepath.Join(dir, "DUP.gbc"))
	mk(filepath.Join(dir, "BBB.gb"))
	old := app.exeDir
	app.exeDir = dir
	defer func() { app.exeDir = old }()
	got := collectROMs()
	want := map[string]string{
		filepath.Join(dir, "roms", "AAA.gbc"): "AAA.gbc",
		filepath.Join(dir, "roms", "DUP.gbc"): "roms/DUP.gbc",
		filepath.Join(dir, "DUP.gbc"):         "DUP.gbc",
		filepath.Join(dir, "BBB.gb"):          "BBB.gb",
	}
	if len(got) != len(want) {
		t.Fatalf("got %d entries: %v", len(got), got)
	}
	for _, e := range got {
		w, ok := want[e.path]
		if !ok {
			t.Errorf("unexpected entry %q", e.path)
			continue
		}
		if e.label != w {
			t.Errorf("%s: label = %q, want %q", e.path, e.label, w)
		}
	}
}
