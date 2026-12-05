// Single-instance guard: at most one MusashiGB per folder.
//
// The guard is a named Windows mutex whose name is derived from the
// exe's folder (FNV-1a hash, so different folders get different
// mutexes and can run side by side). The first instance holds the
// mutex for its whole lifetime; a second instance finds the first
// one's window, forwards its ROM argument (if any) with WM_COPYDATA,
// brings the window forward, and exits without creating a window.
//
// The save lock (savelock.go) is a different mechanism and stays:
// it guards one .sav against two processes, while this guard stops
// the second process from starting at all. Both are kept.
package main

import (
	"fmt"
	"hash/fnv"
	"path/filepath"
	"strings"
	"unicode/utf16"
	"unsafe"
)

// singleInstanceCopyDataID identifies a WM_COPYDATA message from a
// second MusashiGB instance carrying a ROM path to open ("MSGB").
const singleInstanceCopyDataID = 0x4D534742

// instanceMutexName derives the named-mutex name for an exe folder.
// Same folder -> same name (case-insensitive on Windows);
// different folders -> different names.
func instanceMutexName(exeDir string) string {
	abs, err := filepath.Abs(exeDir)
	if err != nil {
		abs = exeDir
	}
	abs = strings.ToLower(filepath.Clean(abs))
	h := fnv.New64a()
	_, _ = h.Write([]byte(abs))
	return fmt.Sprintf("MusashiGB-%016x", h.Sum64())
}

// copyDataStruct is the Windows COPYDATASTRUCT layout (WM_COPYDATA).
type copyDataStruct struct {
	dwData uintptr
	cbData uint32
	lpData unsafe.Pointer
}

// parseInstanceCopyData extracts the ROM path from a WM_COPYDATA
// lParam sent by a second instance. It returns ("", false) when the
// message is not ours or the payload is unusable.
func parseInstanceCopyData(lp uintptr) (string, bool) {
	if lp == 0 {
		return "", false
	}
	cds := (*copyDataStruct)(unsafe.Pointer(lp))
	if cds.dwData != singleInstanceCopyDataID || cds.lpData == nil {
		return "", false
	}
	n := int(cds.cbData) / 2
	if n <= 0 || n > 8192 {
		return "", false
	}
	// The payload is valid only while SendMessage is running, which
	// is exactly this call, so reading it here is safe.
	buf := unsafe.Slice((*uint16)(cds.lpData), n)
	end := 0
	for end < n && buf[end] != 0 {
		end++
	}
	return string(utf16.Decode(buf[:end])), true
}
