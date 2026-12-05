//go:build windows

package main

import (
	"errors"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// instanceMutexRelease releases the single-instance mutex; set once
// by ensureSingleInstance for the lifetime of a first instance. (The
// OS also releases it on process death, so a crashed first instance
// never blocks a later launch.)
var instanceMutexRelease func()

// ensureSingleInstance acquires the per-folder instance mutex. It
// returns true when this process is a second instance: the ROM
// argument (if any) has been forwarded to the first instance, its
// window has been brought forward, and the caller should exit.
// It returns false when this process is the first instance (the
// mutex is held for the process lifetime) or when the guard could
// not be established (an error is logged and startup continues
// normally instead of blocking the app).
func ensureSingleInstance(exeDir, romPath string) bool {
	name := instanceMutexName(exeDir)
	release, alreadyRunning, err := acquireInstanceMutex(name)
	if err != nil {
		logf("single instance: mutex %s: %v (continuing without guard)", name, err)
		return false
	}
	if alreadyRunning {
		if !forwardToFirstInstance(exeDir, romPath) {
			// The first instance is alive (it holds the mutex)
			// but its window could not be found — it is most
			// likely still starting up. Start normally instead
			// of exiting with nothing done; the save lock
			// remains as the backstop for the same-save case.
			logf("single instance: first instance window not found, starting normally")
			return false
		}
		return true
	}
	instanceMutexRelease = release
	return false
}

// acquireInstanceMutex creates (or opens) the named mutex for this
// folder. When another process already holds it, alreadyRunning is
// true. The returned release func closes our handle; the OS releases
// the mutex when the last handle closes (including on process
// death), so a crashed first instance never blocks a later launch.
func acquireInstanceMutex(name string) (release func(), alreadyRunning bool, err error) {
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, false, err
	}
	h, err := windows.CreateMutex(nil, false, p)
	if err != nil {
		if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			// CreateMutex still returns a usable handle to the
			// existing mutex; close it — we only needed to test
			// for existence.
			windows.CloseHandle(h)
			return nil, true, nil
		}
		return nil, false, err
	}
	return func() { windows.CloseHandle(h) }, false, nil
}

// findFirstInstanceWindow returns the main window of the MusashiGB
// process running from exeDir, or 0 when there is none. It
// enumerates top-level windows, keeps those of our window class, and
// checks the owning process's exe folder so a different folder's
// instance is never mistaken for ours.
func findFirstInstanceWindow(exeDir string) windows.HWND {
	var found windows.HWND
	cb := syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		if found != 0 {
			return 0 // stop
		}
		var cls [64]uint16
		n, _ := windows.GetClassName(windows.HWND(hwnd), &cls[0], int32(len(cls)))
		if n == 0 || windows.UTF16ToString(cls[:n]) != mainWindowClass {
			return 1 // continue
		}
		var pid uint32
		windows.GetWindowThreadProcessId(windows.HWND(hwnd), &pid)
		if pid == 0 || pid == uint32(syscall.Getpid()) {
			return 1
		}
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
		if err != nil {
			return 1
		}
		defer windows.CloseHandle(h)
		var buf [1024]uint16
		size := uint32(len(buf))
		if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil {
			return 1
		}
		exe := windows.UTF16ToString(buf[:size])
		if strings.EqualFold(filepath.Dir(exe), exeDir) {
			found = windows.HWND(hwnd)
			return 0 // stop
		}
		return 1 // continue
	})
	_ = windows.EnumWindows(cb, nil)
	return found
}

// sendROMPath delivers a ROM path to the first instance with
// WM_COPYDATA. SendMessageTimeout bounds the wait: if the first
// instance is hung, the second instance still exits instead of
// hanging forever. The path is made absolute first, because the
// first instance may run with a different working directory.
func sendROMPath(hwnd windows.HWND, romPath string) {
	abs, err := filepath.Abs(romPath)
	if err == nil {
		romPath = abs
	}
	u16 := windows.StringToUTF16(romPath) // null-terminated
	cds := copyDataStruct{
		dwData: singleInstanceCopyDataID,
		cbData: uint32(len(u16) * 2),
		lpData: unsafe.Pointer(&u16[0]),
	}
	var result uintptr
	_, _, _ = pSendMessageTimeoutW.Call(uintptr(hwnd), uintptr(WM_COPYDATA), 0,
		uintptr(unsafe.Pointer(&cds)), uintptr(0x0002), uintptr(10000), // SMTO_ABORTIFHUNG, 10 s
		uintptr(unsafe.Pointer(&result)))
}

// forwardToFirstInstance hands this launch over to the already
// running instance from the same folder: it sends the ROM path (if
// any) with WM_COPYDATA, restores the window if minimized, and
// brings it to the foreground. It retries briefly because the first
// instance may still be starting up (mutex held, window not yet
// created). It returns false when no first-instance window could be
// found; the caller then starts normally (the save lock remains as
// the backstop for the same-save case).
func forwardToFirstInstance(exeDir, romPath string) bool {
	var hwnd windows.HWND
	for i := 0; i < 10; i++ {
		hwnd = findFirstInstanceWindow(exeDir)
		if hwnd != 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if hwnd == 0 {
		return false
	}
	if romPath != "" {
		sendROMPath(hwnd, romPath)
	}
	// Restore if minimized, then bring forward. This process is the
	// foreground process at launch (double-click / drag-drop), so
	// SetForegroundWindow is allowed to succeed here; the receiver
	// also tries it on WM_COPYDATA as a best effort.
	if iconic, _, _ := pIsIconic.Call(uintptr(hwnd)); iconic != 0 {
		pShowWindow.Call(uintptr(hwnd), uintptr(9)) // SW_RESTORE
	}
	pSetForegroundWindow.Call(uintptr(hwnd))
	return true
}
