// Tests for the save-file lock (savelock.go).
// Run on Linux: cd src/host && go test -run TestSaveLock -v .
// (The lock is an open handle: share mode 0 on Windows via
// CreateFile, flock on other platforms. Only the tag-free files are
// compiled here, so the flock implementation is exercised; the
// Windows implementation is compile-checked with
// GOOS=windows go test -c.)
package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestOpenExclusive checks the OS primitive: the 1st open succeeds,
// a 2nd open (same process) fails, and after closing the 1st a 3rd
// open succeeds. The .lock file itself is never deleted.
func TestOpenExclusive(t *testing.T) {
	dir := t.TempDir()
	sav := filepath.Join(dir, "game.sav")
	h1, err := openExclusive(saveLockPath(sav))
	if err != nil {
		t.Fatalf("1st openExclusive: %v", err)
	}
	if _, err := openExclusive(saveLockPath(sav)); !errors.Is(err, errSaveLockBusy) {
		t.Fatalf("2nd openExclusive: got %v, want errSaveLockBusy", err)
	}
	if _, err := os.Stat(saveLockPath(sav)); err != nil {
		t.Fatalf(".lock file missing after failed 2nd open: %v", err)
	}
	if err := closeExclusive(h1); err != nil {
		t.Fatalf("closeExclusive: %v", err)
	}
	h3, err := openExclusive(saveLockPath(sav))
	if err != nil {
		t.Fatalf("3rd openExclusive: %v", err)
	}
	if err := closeExclusive(h3); err != nil {
		t.Fatalf("closeExclusive: %v", err)
	}
	if _, err := os.Stat(saveLockPath(sav)); err != nil {
		t.Fatalf(".lock file missing after release (it must never be deleted): %v", err)
	}
}

// TestAcquireSaveLockRefcount checks that a second acquire from the
// same process returns the same lock (reference counted, so a save
// dump running while the game is open does not deadlock on its own
// lock), and that the OS lock is only released when the last
// reference is dropped.
func TestAcquireSaveLockRefcount(t *testing.T) {
	dir := t.TempDir()
	sav := filepath.Join(dir, "game.sav")
	l1, err := acquireSaveLock(sav)
	if err != nil {
		t.Fatalf("1st acquireSaveLock: %v", err)
	}
	l2, err := acquireSaveLock(sav)
	if err != nil {
		t.Fatalf("2nd acquireSaveLock (same process): %v", err)
	}
	if l1 != l2 {
		t.Fatalf("same-process re-acquire returned a different lock")
	}
	// Releasing once must not free the OS lock.
	l1.Release()
	if _, err := openExclusive(saveLockPath(sav)); !errors.Is(err, errSaveLockBusy) {
		t.Fatalf("after 1st Release, openExclusive should still fail: %v", err)
	}
	// Releasing the last reference frees it.
	l2.Release()
	h, err := openExclusive(saveLockPath(sav))
	if err != nil {
		t.Fatalf("after last Release, openExclusive: %v", err)
	}
	closeExclusive(h)
	// A different save is an independent lock.
	other := filepath.Join(dir, "other.sav")
	lo, err := acquireSaveLock(other)
	if err != nil {
		t.Fatalf("acquire other save: %v", err)
	}
	lo.Release()
	// Release on nil / extra Release calls are no-ops.
	var nilLock *saveLock
	nilLock.Release()
	l1.Release()
}

// TestSaveLockCrossProcess spawns a child process holding the lock:
// this process must fail to acquire it while the child holds it, and
// must succeed after the child is killed (the OS releases the dead
// process's handle, even though the .lock file stays on disk).
func TestSaveLockCrossProcess(t *testing.T) {
	dir := t.TempDir()
	sav := filepath.Join(dir, "game.sav")
	ready := filepath.Join(dir, "ready")
	cmd := exec.Command(os.Args[0], "-test.run=TestSaveLockHolderChild", "-test.v")
	cmd.Env = append(os.Environ(),
		"MUSASHIGB_SAVELOCK_HOLDER_SAV="+sav,
		"MUSASHIGB_SAVELOCK_HOLDER_READY="+ready)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Start(); err != nil {
		t.Fatalf("start holder child: %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if time.Now().After(deadline) {
			cmd.Process.Kill()
			t.Fatalf("holder child did not become ready: %s", out.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := acquireSaveLock(sav); !errors.Is(err, errSaveLockBusy) {
		t.Fatalf("acquire while held by another process: got %v, want errSaveLockBusy", err)
	}
	cmd.Process.Kill()
	cmd.Wait() // ignore error: killed by signal
	l, err := acquireSaveLock(sav)
	if err != nil {
		t.Fatalf("acquire after holder killed: %v", err)
	}
	l.Release()
	if _, err := os.Stat(saveLockPath(sav)); err != nil {
		t.Fatalf(".lock file missing after re-acquire: %v", err)
	}
}

// TestSaveLockHolderChild is the child-process entry point for
// TestSaveLockCrossProcess (not a real test): it acquires the lock on
// the save named by the environment, signals readiness, then holds
// the lock until killed.
func TestSaveLockHolderChild(t *testing.T) {
	sav := os.Getenv("MUSASHIGB_SAVELOCK_HOLDER_SAV")
	ready := os.Getenv("MUSASHIGB_SAVELOCK_HOLDER_READY")
	if sav == "" || ready == "" {
		t.Skip("not a holder child")
	}
	l, err := acquireSaveLock(sav)
	if err != nil {
		t.Fatalf("holder: acquireSaveLock: %v", err)
	}
	defer l.Release()
	if err := os.WriteFile(ready, []byte("ok"), 0644); err != nil {
		t.Fatalf("holder: write ready: %v", err)
	}
	// Hold the lock until the parent kills this process. (Do NOT
	// use select{} here: with no other goroutine running, Go's
	// deadlock detector kills the child as soon as it blocks, which
	// releases the flock and makes the parent's acquire succeed.
	// A long sleep keeps a timer pending, so the child stays alive.)
	time.Sleep(time.Hour)
}
