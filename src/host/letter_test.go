package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func newDesk() *letterDesk { return &letterDesk{closing: make(chan struct{})} }

func TestLetterDesk(t *testing.T) {
	d := newDesk()
	never := func([]byte) int32 { t.Error("must not be delivered"); return 0 }

	if c := d.send([]byte("short"), time.Second); c != letterFormat {
		t.Error("format:", c)
	}
	// Nobody takes it: cancelled, and never delivered afterwards.
	if c := d.send(irTestLetter(), 5*time.Millisecond); c != letterTimeout {
		t.Error("timeout:", c)
	}
	d.tick(never)

	// Taken by the main loop. A second call meanwhile is refused, and
	// the time limit no longer counts.
	got := make(chan int32, 1)
	go func() { got <- d.send(irTestLetter(), 200*time.Millisecond) }()
	for d.pending.Load() == nil {
		time.Sleep(time.Millisecond)
	}
	if c := d.send(irTestLetter(), time.Second); c != letterBusy {
		t.Error("second call:", c)
	}
	d.tick(func(b []byte) int32 {
		if len(b) != irLetterSize {
			t.Error("size", len(b))
		}
		time.Sleep(300 * time.Millisecond)
		return letterNotWaiting
	})
	if c := <-got; c != letterNotWaiting {
		t.Error("answer:", c)
	}

	// Host exit: the waiting call returns at once, new ones are refused.
	go func() { got <- d.send(irTestLetter(), time.Minute) }()
	for d.pending.Load() == nil {
		time.Sleep(time.Millisecond)
	}
	d.close()
	d.close()
	if c := <-got; c != letterBusy {
		t.Error("closing:", c)
	}
	d.tick(never)
	if c := d.send(irTestLetter(), time.Minute); c != letterBusy {
		t.Error("closed:", c)
	}
}

func TestLetterBackupKeepsOld(t *testing.T) {
	sav := filepath.Join(t.TempDir(), "saves", "GAME.sav")
	now := time.Date(2026, 12, 23, 18, 50, 0, 0, time.UTC)
	seen := map[string]bool{}
	for i := byte(1); i <= 3; i++ {
		p, err := letterWriteBackup(sav, []byte{i}, now)
		if err != nil || seen[p] {
			t.Fatal(p, err)
		}
		seen[p] = true
		if b, _ := os.ReadFile(p); len(b) != 1 || b[0] != i {
			t.Error(p, b)
		}
	}
	if len(seen) != 3 {
		t.Error("an older backup was replaced")
	}
}
