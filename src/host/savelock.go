// Save-file lock: one exclusive lock per save file, held as an open
// handle from ROM open to ROM close (and for the whole of a save
// dump / restore). Two MusashiGB processes can never write the same
// .sav at once.
//
// The lock is the open handle, not the file's existence: on Windows
// the file is opened with share mode 0 (CreateFile, dwShareMode=0),
// on other platforms with flock. When a process dies, the OS closes
// its handles and releases the lock, so a stale .lock file left on
// disk never blocks a later launch. The .lock file itself is never
// deleted: deleting it could race with another process that still
// has the old file open (it would open the old, deleted file while a
// new file is created).
//
// A second acquire from the same process returns the same lock
// (reference counted): a save dump runs while the game is open, so
// it must not deadlock on its own game's lock.
package main

import (
	"errors"
	"sync"
)

// errSaveLockBusy is returned by acquireSaveLock when another process
// already holds the lock for the save file.
var errSaveLockBusy = errors.New("save is in use by another MusashiGB")

// saveLock is one exclusive lock on one save file.
type saveLock struct {
	h    lockHandle
	path string // the .lock file path
	refs int    // same-process re-acquires
}

var (
	saveLocksMu sync.Mutex
	saveLocks   = map[string]*saveLock{}
)

// saveLockPath returns the lock-file path for a save file.
func saveLockPath(savPath string) string { return savPath + ".lock" }

// acquireSaveLock acquires the exclusive lock for savPath. A second
// acquire from the same process returns the same lock (reference
// counted) so a save dump running while the game is open does not
// deadlock on its own lock; the OS lock is only released when the
// last reference is released. Returns errSaveLockBusy when another
// process holds the lock, or the underlying error when the lock file
// cannot be opened at all.
func acquireSaveLock(savPath string) (*saveLock, error) {
	p := saveLockPath(savPath)
	saveLocksMu.Lock()
	defer saveLocksMu.Unlock()
	if l, ok := saveLocks[p]; ok {
		l.refs++
		return l, nil
	}
	h, err := openExclusive(p)
	if err != nil {
		return nil, err
	}
	l := &saveLock{h: h, path: p, refs: 1}
	saveLocks[p] = l
	return l, nil
}

// Release drops one reference; the OS lock is released when the last
// reference is dropped. It is safe to call on a nil lock or to call
// more than once (extra calls are no-ops).
func (l *saveLock) Release() {
	if l == nil {
		return
	}
	saveLocksMu.Lock()
	defer saveLocksMu.Unlock()
	if l.refs <= 0 {
		return
	}
	l.refs--
	if l.refs > 0 {
		return
	}
	delete(saveLocks, l.path)
	closeExclusive(l.h)
}
