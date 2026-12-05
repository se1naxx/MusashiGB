//go:build windows

package main

import (
	"errors"

	"golang.org/x/sys/windows"
)

// lockHandle is the OS handle held for the lock's lifetime.
type lockHandle = windows.Handle

// openExclusive opens path with no sharing (dwShareMode=0): any other
// open — even from the same process — fails with a sharing violation
// while this handle is open. The file is created if missing; its
// contents are meaningless (it is only a name to lock on) and it is
// never deleted.
func openExclusive(path string) (lockHandle, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			return 0, errSaveLockBusy
		}
		return 0, err
	}
	return h, nil
}

// closeExclusive releases the lock (closing the handle is enough;
// the .lock file stays on disk for reuse).
func closeExclusive(h lockHandle) error {
	return windows.CloseHandle(h)
}
