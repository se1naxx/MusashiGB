//go:build !windows

package main

import (
	"errors"
	"os"
	"syscall"
)

// lockHandle is the open file held for the lock's lifetime.
type lockHandle = *os.File

// openExclusive opens path and takes an exclusive non-blocking flock:
// any other open+flock — even from the same process — fails while
// this file is open. The file is created if missing; its contents are
// meaningless and it is never deleted. This mirrors the Windows
// share-mode-0 behaviour closely enough for the lock logic (and its
// tests) to be exercised on non-Windows builds.
func openExclusive(path string) (lockHandle, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errSaveLockBusy
		}
		return nil, err
	}
	return f, nil
}

// closeExclusive releases the lock (closing the file is enough;
// the .lock file stays on disk for reuse).
func closeExclusive(h lockHandle) error {
	return h.Close()
}
