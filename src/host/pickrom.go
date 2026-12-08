//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"unsafe"
)

// ROM picker (UI Phase 2) — retired in 0.8.7 fix33.
//
// The picker used to list the .gb/.gbc files in roms/ (plus loose
// ROMs next to the exe) in a modeless GUI list window, following
// gb-from-scratch's pick_rom() rules. The sidebar (romsidebar.go)
// lists the same ROMs now, so the File menu entry is gone and
// showRomPicker has no callers; the window code stays here for now
// as unreachable (a later cleanup can remove it with the pickWin
// fields and the pump's IsDialogMessage branch).
//
// collectROMs is still used: the sidebar rebuilds its list from it.
//   - 0 ROMs: show the window with a hint telling where to put ROMs.
//   - 1 ROM: load it automatically, no window.
//   - many ROMs: show the list; double-click (or Enter / 開く button) loads.
// Closing the window without picking leaves the app with no ROM loaded.
//
// 0.8.7 fix16: the picker no longer auto-opens at startup (it used
// to when the sidebar was hidden). At startup the sidebar lists the
// ROMs instead; a single ROM still auto-loads from main().
//
// The window is modeless (like the volume slider): the main loop keeps
// running, so the game can start from the picker without any modal loop.

const romPickMax = 256

type romEntry struct {
	path  string
	label string
}

var pickWinClassRegistered bool

// collectROMs scans roms/ first, then loose ROMs next to the exe.
// Labels are bare filenames (0.8.7 fix16), except when the same
// filename exists in both places, where the roms/ entry keeps its
// "roms/" prefix so the two can be told apart. Sorted with
// romSortLess (0.8.7 fix33): digits, then letters, then Japanese.
func collectROMs() []romEntry {
	var list []romEntry
	add := func(dir, prefix string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if len(list) >= romPickMax {
				return
			}
			if e.IsDir() {
				continue
			}
			ext := strings.ToLower(filepath.Ext(e.Name()))
			if ext != ".gb" && ext != ".gbc" {
				continue
			}
			full := filepath.Join(dir, e.Name())
			if st, err := os.Stat(full); err != nil || !st.Mode().IsRegular() {
				continue
			}
			list = append(list, romEntry{path: full, label: prefix + e.Name()})
		}
	}
	add(filepath.Join(app.exeDir, "roms"), "roms/")
	add(app.exeDir, "")
	// 0.8.7 fix16: show bare filenames in the list ("DKC_2001.gbc",
	// not "roms/DKC_2001.gbc"). The "roms/" prefix is kept only
	// when the same filename exists in both places, so the two can
	// still be told apart. Opening always uses the full path.
	seen := map[string]int{}
	for _, e := range list {
		seen[strings.ToLower(filepath.Base(e.path))]++
	}
	for i, e := range list {
		if seen[strings.ToLower(filepath.Base(e.path))] == 1 {
			list[i].label = filepath.Base(e.path)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		return romSortLess(list[i].label, list[j].label)
	})
	return list
}

// ensurePutRomsHere creates roms/PUT_ROMS_HERE.txt if it is missing
// (the file is also shipped with the tree; this only covers a deleted one).
func ensurePutRomsHere() {
	p := filepath.Join(app.exeDir, "roms", "PUT_ROMS_HERE.txt")
	if _, err := os.Stat(p); err == nil {
		return
	}
	os.WriteFile(p, []byte("Put your own dumped ROMs (.gb / .gbc / .zip) in this folder.\n"), 0644)
}

func registerPickClass() {
	if pickWinClassRegistered {
		return
	}
	hinst, _, _ := pGetModuleHandleW.Call(0)
	icon, _, _ := pLoadIconW.Call(0, 32512)
	cursor, _, _ := pLoadCursorW.Call(0, 32512)
	brush, _, _ := pGetStockObject.Call(16) // COLOR_BTNFACE+1: standard dialog background
	wc := WNDCLASSEXW{
		CbSize:        uint32(unsafe.Sizeof(WNDCLASSEXW{})),
		Style:         3,
		LpfnWndProc:   syscall.NewCallback(pickWndProc),
		HInstance:     hinst,
		HIcon:         icon,
		HCursor:       cursor,
		HbrBackground: brush,
		LpszClassName: u16("MusashiGBPickWindow"),
		HIconSm:       icon,
	}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	pickWinClassRegistered = true
}

// showRomPicker implements the File menu ROM picker.
// Returns true when a ROM was loaded (or the picker window is showing).
func showRomPicker() {
	ensurePutRomsHere()
	if app.pickWin != 0 {
		// already open: rebuild the list (roms/ may have changed).
		pDestroyWindow.Call(app.pickWin)
	}
	entries := collectROMs()
	if len(entries) == 1 {
		loadROM(entries[0].path)
		return
	}
	registerPickClass()
	hinst, _, _ := pGetModuleHandleW.Call(0)
	r := RECT{0, 0, 360, 300}
	pAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(&r)), WS_CAPTION|WS_SYSMENU|WS_MINIMIZEBOX, 0, 0)
	w, h := int(r.Right-r.Left), int(r.Bottom-r.Top)
	var mr RECT
	pGetWindowRect.Call(app.hwnd, uintptr(unsafe.Pointer(&mr)))
	x := int(mr.Left) + (int(mr.Right-mr.Left)-w)/2
	y := int(mr.Top) + (int(mr.Bottom-mr.Top)-h)/2
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	hwnd, _, _ := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("MusashiGBPickWindow"))),
		uintptr(unsafe.Pointer(u16(L("ROM を選ぶ")))),
		WS_CAPTION|WS_SYSMENU|WS_MINIMIZEBOX|WS_VISIBLE, uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		app.hwnd, 0, hinst, 0)
	if hwnd == 0 {
		return
	}
	app.pickWin = hwnd
	app.pickPaths = nil
	app.pickHint, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("STATIC"))),
		uintptr(unsafe.Pointer(u16(""))), WS_CHILD|WS_VISIBLE, 12, 10, 336, 16, hwnd, 0, hinst, 0)
	app.pickList, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("LISTBOX"))),
		0, WS_CHILD|WS_VISIBLE|WS_BORDER|WS_VSCROLL|WS_TABSTOP|LBS_NOTIFY,
		12, 32, 336, 198, hwnd, 0, hinst, 0)
	app.pickOK, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("BUTTON"))),
		uintptr(unsafe.Pointer(u16(L("開く")))), WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_DEFPUSHBUTTON,
		188, 242, 72, 24, hwnd, uintptr(IDOK), hinst, 0)
	_, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("BUTTON"))),
		uintptr(unsafe.Pointer(u16(L("キャンセル")))), WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_PUSHBUTTON,
		268, 242, 72, 24, hwnd, uintptr(IDCANCEL), hinst, 0)
	if len(entries) == 0 {
		setText(app.pickHint, L("ROM が見つかりません。roms/ フォルダに .gb/.gbc を入れてください"))
		pEnableWindow.Call(app.pickOK, 0)
	} else {
		setText(app.pickHint, fmt.Sprintf(L("ROM が %d 件あります。選んでください（ダブルクリックで開く）"), len(entries)))
		for _, e := range entries {
			sendMsg(app.pickList, LB_ADDSTRING, 0, uintptr(unsafe.Pointer(u16(e.label))))
			app.pickPaths = append(app.pickPaths, e.path)
		}
		sendMsg(app.pickList, LB_SETCURSEL, 0, 0)
	}
}

// pickLoadSelected loads the currently selected list entry (if any).
// On success the picker window closes; on failure it stays open.
func pickLoadSelected() {
	if app.pickWin == 0 || app.pickList == 0 {
		return
	}
	sel := int(sendMsg(app.pickList, LB_GETCURSEL, 0, 0))
	if sel < 0 || sel >= len(app.pickPaths) {
		return
	}
	path := app.pickPaths[sel]
	loadROM(path)
	if app.core != nil && app.romPath == path {
		pDestroyWindow.Call(app.pickWin)
	}
}

func pickWndProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	defer logPanic("rom picker window")
	switch msg {
	case WM_COMMAND:
		id := loword(wp)
		code := hiword(wp)
		if lp == app.pickList && code == LBN_DBLCLK {
			pickLoadSelected()
			return 0
		}
		if id == IDOK {
			pickLoadSelected()
			return 0
		}
		if id == IDCANCEL {
			pDestroyWindow.Call(hwnd)
			return 0
		}
	case WM_CLOSE:
		pDestroyWindow.Call(hwnd)
		return 0
	case WM_DESTROY:
		if hwnd == app.pickWin {
			app.pickWin = 0
			app.pickList = 0
			app.pickHint = 0
			app.pickOK = 0
			app.pickPaths = nil
		}
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, uintptr(msg), wp, lp)
	return r
}
