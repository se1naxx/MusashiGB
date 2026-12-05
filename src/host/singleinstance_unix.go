//go:build !windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// acquireInstanceMutex mirrors the Windows named-mutex behaviour with
// a flock on a file, so the acquire/release semantics (and their
// tests) can be exercised on non-Windows builds. The file lives in
// the OS temp dir and is never deleted. (The app itself is
// Windows-only; this file exists for the tests.)
func acquireInstanceMutex(name string) (release func(), alreadyRunning bool, err error) {
	path := filepath.Join(os.TempDir(), name+".lock")
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0644)
	if err != nil {
		return nil, false, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, true, nil
		}
		return nil, false, err
	}
	return func() { f.Close() }, false, nil
}

// forwardToFirstInstance has no window to forward to on non-Windows
// builds; it always reports that there is nothing to forward to.
func forwardToFirstInstance(exeDir, romPath string) bool {
	return false
}
