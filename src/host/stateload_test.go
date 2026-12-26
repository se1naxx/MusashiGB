package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// saveGame: a state is the whole game, "x" + the save. "bad" is refused.
type saveGame struct {
	now     string
	snapErr error
	sramErr error
	noSave  bool
	loads   int
}

func (g *saveGame) side(sav, state string) stateSide {
	return stateSide{
		state: []byte(state), sav: sav,
		snap: func() ([]byte, error) { return []byte(g.now), g.snapErr },
		load: func(b []byte) bool {
			g.loads++
			if string(b) == "bad" {
				return false
			}
			g.now = string(b)
			return true
		},
		sram: func() ([]byte, error) {
			if g.noSave {
				return nil, nil
			}
			return []byte(g.now[1:]), g.sramErr
		},
	}
}

func bakOf(t *testing.T, sav string) string {
	t.Helper()
	b, err := os.ReadFile(sav + ".bak")
	if errors.Is(err, os.ErrNotExist) {
		return "-"
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestLoadStatesBoth(t *testing.T) {
	d := t.TempDir()
	s1, s2 := filepath.Join(d, "a.sav"), filepath.Join(d, "b.sav")
	clear(loadedSRAM)
	a, b := &saveGame{now: "xnew1"}, &saveGame{now: "xnew2"}
	load := func(st1, st2 string) (int, error) { return loadStates([]stateSide{a.side(s1, st1), b.side(s2, st2)}) }

	if i, err := load("xold1", "xold2"); err != nil {
		t.Fatal(i, err)
	}
	if a.now != "xold1" || b.now != "xold2" || bakOf(t, s1) != "new1" || bakOf(t, s2) != "new2" {
		t.Fatalf("%q %q, backups %q %q", a.now, b.now, bakOf(t, s1), bakOf(t, s2))
	}
	// The same state again: the backups of the first time stay.
	load("xold1", "xold2")
	if bakOf(t, s1) != "new1" || bakOf(t, s2) != "new2" {
		t.Fatalf("the second load took the backups: %q %q", bakOf(t, s1), bakOf(t, s2))
	}
	// Played on, and 2P only: the new save is backed up, 1P's stays.
	b.now = "xnew3"
	load("xold1", "xold2")
	if bakOf(t, s1) != "new1" || bakOf(t, s2) != "new3" {
		t.Fatalf("backups %q %q", bakOf(t, s1), bakOf(t, s2))
	}
}

func TestLoadStatesOneRefused(t *testing.T) {
	d := t.TempDir()
	s1, s2 := filepath.Join(d, "a.sav"), filepath.Join(d, "b.sav")
	for _, c := range []struct {
		st1, st2 string
		side     int
	}{{"bad", "xold2", 0}, {"xold1", "bad", 1}} {
		clear(loadedSRAM)
		a, b := &saveGame{now: "xnew1"}, &saveGame{now: "xnew2"}
		i, err := loadStates([]stateSide{a.side(s1, c.st1), b.side(s2, c.st2)})
		if !errors.Is(err, errStateRefused) || i != c.side {
			t.Errorf("%q %q: side %d, %v", c.st1, c.st2, i, err)
		}
		if a.now != "xnew1" || b.now != "xnew2" {
			t.Errorf("%q %q: the games moved: %q %q", c.st1, c.st2, a.now, b.now)
		}
		if len(loadedSRAM) != 0 {
			t.Error("a refused load counts as loaded")
		}
	}
}

func TestLoadStatesNoBackupNoLoad(t *testing.T) {
	clear(loadedSRAM)
	d := t.TempDir()
	good, gone := filepath.Join(d, "a.sav"), filepath.Join(d, "none", "b.sav")
	a, b := &saveGame{now: "xnew1"}, &saveGame{now: "xnew2"}
	i, err := loadStates([]stateSide{a.side(good, "xold1"), b.side(gone, "xold2")})
	if !errors.Is(err, errStateBackup) || i != 1 || a.loads+b.loads != 0 {
		t.Fatalf("side %d, %v, %d loads", i, err, a.loads+b.loads)
	}
	b.sramErr = errors.New("no")
	if i, err = loadStates([]stateSide{a.side(good, "xold1"), b.side(good, "xold2")}); !errors.Is(err, errStateBackup) || i != 1 || a.loads+b.loads != 0 {
		t.Fatalf("side %d, %v", i, err)
	}
	a.snapErr = errors.New("no")
	if _, err = loadStates([]stateSide{a.side(good, "xold1")}); !errors.Is(err, errStateSnap) || a.loads != 0 {
		t.Fatal(err)
	}
	// A cartridge without a save needs no backup.
	c := &saveGame{now: "x", noSave: true}
	if _, err = loadStates([]stateSide{c.side(gone, "xold")}); err != nil || c.now != "xold" {
		t.Fatal(err, c.now)
	}
}

func TestWriteStates(t *testing.T) {
	p := filepath.Join(t.TempDir(), "g.st1")
	read := func(name string) string { b, _ := os.ReadFile(name); return string(b) }
	if err := writeStates(p, []byte("a1"), []byte("a2")); err != nil || read(p) != "a1" || read(p+".2p") != "a2" {
		t.Fatal(err, read(p), read(p+".2p"))
	}
	// Alone: the old 2P half goes aside, it is not lost.
	if err := writeStates(p, []byte("b1"), nil); err != nil || read(p) != "b1" || read(p+".2p") != "" || read(p+".2p.old") != "a2" {
		t.Fatal(err, read(p), read(p+".2p"), read(p+".2p.old"))
	}
	if err := writeStates(p, []byte("c1"), nil); err != nil || read(p+".2p.old") != "a2" {
		t.Fatal(err)
	}
	// 1P's half cannot be written: the pair on the disk stays as it was.
	q := filepath.Join(t.TempDir(), "g.st2")
	os.MkdirAll(filepath.Join(q, "x"), 0755)
	os.WriteFile(q+".2p", []byte("old2"), 0644)
	if err := writeStates(q, []byte("d1"), []byte("d2")); err == nil || read(q+".2p") != "old2" {
		t.Fatal(err, read(q+".2p"))
	}
	if !bytes.Equal([]byte(read(q+".2p.new")), nil) {
		t.Fatal(".new stays")
	}
}

// 1P took its state, 2P did not, and 1P does not go back: say so.
func TestLoadStatesRollbackRefused(t *testing.T) {
	d := t.TempDir()
	clear(loadedSRAM)
	a, b := &saveGame{now: "bad"}, &saveGame{now: "xnew2"} // its own state is refused
	n := 0
	s := a.side(filepath.Join(d, "a.sav"), "xold1")
	s.loaded = func() { n++ }
	i, err := loadStates([]stateSide{s, b.side(filepath.Join(d, "b.sav"), "bad")})
	if !errors.Is(err, errStateRollback) || i != 0 || n != 1 {
		t.Fatalf("side %d, %v, told %d times", i, err, n)
	}
}
