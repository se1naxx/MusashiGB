//go:build windows

package main

import (
	"path/filepath"
	"strings"
	"unsafe"
)

// ROM sidebar (0.8.7 fix14).
//
// YouTube-style left sidebar: the main window's left side lists the
// ROMs from roms/ (the same list the "ROM を選ぶ" dialog shows), so a
// game can be started without opening a separate window. Single
// click selects, double-click (or Enter) opens. The « button at the
// top-left collapses it; » in the same spot (and 表示 > ROMリスト)
// brings it back. When hidden the game area widens to fill the
// window. Visibility is remembered in config.ini (romsidebar=).
//
// The list is a LISTBOX child window of the main window. The main
// window has WS_CLIPCHILDREN so draw()'s full-client painting never
// covers it, and draw() offsets the game area by the sidebar width.

const (
	romSidebarW = 220 // sidebar width in pixels

	idRomSideListCtl     = 1101
	idRomSideCollapseCtl = 1102
	idRomSideExpandCtl   = 1103
)

// romSidebarVisible reports whether the sidebar is shown.
func romSidebarVisible() bool { return app.cfg.RomSidebar }

// romSidebarOffset is the game area's left edge: the sidebar width
// when visible, 0 when hidden.
func romSidebarOffset() int {
	if romSidebarVisible() {
		return romSidebarW
	}
	return 0
}

// romSidebarCreate builds the sidebar controls. Called once from
// createWindow, after the main window exists.
func romSidebarCreate() {
	hinst, _, _ := pGetModuleHandleW.Call(0)
	mk := func(cls, text string, style uintptr, x, y, w, h, id int) uintptr {
		hwnd, _, _ := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16(cls))),
			uintptr(unsafe.Pointer(u16(text))), style,
			uintptr(x), uintptr(y), uintptr(w), uintptr(h),
			app.hwnd, uintptr(id), hinst, 0)
		return hwnd
	}
	// The collapse button floats at the top-left (YouTube's hamburger
	// spot); the list fills the rest of the sidebar below it.
	app.romSideCollapse = mk("BUTTON", "«", WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_PUSHBUTTON,
		2, 2, 28, 24, idRomSideCollapseCtl)
	app.romSideList = mk("LISTBOX", "",
		WS_CHILD|WS_VISIBLE|WS_BORDER|WS_VSCROLL|WS_TABSTOP|LBS_NOTIFY,
		0, 28, romSidebarW, 100, idRomSideListCtl)
	// The expand button lives in the same spot; hidden while the
	// sidebar is shown. It floats over the game area's top-left
	// corner when the sidebar is hidden.
	app.romSideExpand = mk("BUTTON", "»", WS_CHILD|WS_TABSTOP|BS_PUSHBUTTON,
		2, 2, 28, 24, idRomSideExpandCtl)
	romSidebarRefresh()
	layoutRomSidebar()
}

// layoutRomSidebar positions the sidebar controls for the current
// client size and visibility. Called from WM_SIZE, from createWindow
// and from the toggle; a no-op before the controls exist.
// romSideExpandVisible is the » button rule (0.8.7 fix15): show it
// only while the sidebar is hidden AND no ROM is loaded. Pure, so
// it is unit-tested.
func romSideExpandVisible(sidebarVisible, coreLoaded bool) bool {
	return !sidebarVisible && !coreLoaded
}

func layoutRomSidebar() {
	if app.romSideList == 0 || app.hwnd == 0 {
		return
	}
	_, ch := clientSize()
	vis := romSidebarVisible()
	show := func(h uintptr, v bool) {
		cmd := uintptr(SW_HIDE)
		if v {
			cmd = uintptr(SW_SHOW)
		}
		pShowWindow.Call(h, cmd)
	}
	show(app.romSideList, vis)
	show(app.romSideCollapse, vis)
	// 0.8.7 fix15: the expand button only shows while no ROM is
	// loaded. Once a game is running it would sit on top of the
	// game screen (the parent draws the game under it, and the
	// button is a child window, so it stays visible). The sidebar
	// is re-shown from View > ROMリスト. layoutRomSidebar is called
	// from loadROM/closeROM as well as WM_SIZE, so the button state
	// follows the ROM, not just the window size.
	show(app.romSideExpand, romSideExpandVisible(vis, app.core != nil))
	if !vis {
		return
	}
	h := ch - 28
	if h < 0 {
		h = 0
	}
	pSetWindowPos.Call(app.romSideList, 0, 0, 28, uintptr(romSidebarW), uintptr(h),
		SWP_NOZORDER|SWP_NOACTIVATE)
}

// romSidebarPathsEqual reports whether the collected ROM list matches
// the list currently shown, so a refresh can skip rebuilding (keeps
// the selection and scroll position when nothing changed).
func romSidebarPathsEqual(list []romEntry) bool {
	if len(list) != len(app.romSidePaths) {
		return false
	}
	for i, e := range list {
		if e.path != app.romSidePaths[i] {
			return false
		}
	}
	return true
}

// romSidebarRefresh rebuilds the list from roms/ (same source as the
// "ROM を選ぶ" dialog). Called when the sidebar is shown and when the
// main window is activated, so a ROM added or removed while the app
// runs appears without reopening anything. The selection is kept by
// path when the ROM is still there; otherwise the currently loaded
// ROM is selected when it is in the list.
func romSidebarRefresh() {
	if app.romSideList == 0 {
		return
	}
	entries := collectROMs()
	if romSidebarPathsEqual(entries) {
		return
	}
	// Keep the selection (and scroll) across the rebuild.
	sel := int(sendMsg(app.romSideList, LB_GETCURSEL, 0, 0))
	selPath := ""
	if sel >= 0 && sel < len(app.romSidePaths) {
		selPath = app.romSidePaths[sel]
	}
	top := int(sendMsg(app.romSideList, LB_GETTOPINDEX, 0, 0))
	sendMsg(app.romSideList, LB_RESETCONTENT, 0, 0)
	app.romSidePaths = nil
	for _, e := range entries {
		sendMsg(app.romSideList, LB_ADDSTRING, 0, uintptr(unsafe.Pointer(u16(e.label))))
		app.romSidePaths = append(app.romSidePaths, e.path)
	}
	// Prefer the previously selected ROM; else the loaded ROM.
	pick := -1
	for i, p := range app.romSidePaths {
		if p == selPath {
			pick = i
			break
		}
	}
	if pick < 0 && app.romPath != "" {
		for i, p := range app.romSidePaths {
			if p == app.romPath {
				pick = i
				break
			}
		}
	}
	if pick >= 0 {
		sendMsg(app.romSideList, LB_SETCURSEL, uintptr(pick), 0)
	}
	if top > 0 {
		sendMsg(app.romSideList, LB_SETTOPINDEX, uintptr(top), 0)
	}
}

// romSidebarSelectedPath returns the path of the currently selected
// list entry, or "" if none is selected.
func romSidebarSelectedPath() string {
	if app.romSideList == 0 {
		return ""
	}
	sel := int(sendMsg(app.romSideList, LB_GETCURSEL, 0, 0))
	if sel < 0 || sel >= len(app.romSidePaths) {
		return ""
	}
	return app.romSidePaths[sel]
}

// sameROMPath reports whether two ROM paths name the same file.
// Windows paths are case-insensitive and may differ in separator
// form (a ROM opened from the file dialog vs. the sidebar scan), so
// both sides are cleaned and compared case-insensitively.
func sameROMPath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	norm := func(p string) string {
		return strings.ToLower(filepath.Clean(filepath.FromSlash(p)))
	}
	return norm(a) == norm(b)
}

// romSidebarLoadSelected loads the currently selected list entry (if
// any). Used by double-click and by Enter in the message pump.
func romSidebarLoadSelected() {
	path := romSidebarSelectedPath()
	if path == "" {
		return
	}
	loadROM(path)
	// Highlight the loaded ROM (loadROM does not touch the list).
	romSidebarRefresh()
}

// romSidebarSetVisible shows or hides the sidebar, remembers the
// choice in config.ini, and resizes the window so the game keeps its
// exact scale (the sidebar width is added in setWindowScale).
func romSidebarSetVisible(v bool) {
	if app.cfg.RomSidebar == v {
		layoutRomSidebar()
		return
	}
	app.cfg.RomSidebar = v
	saveConfig(filepath.Join(app.exeDir, "config.ini"), app.cfg)
	layoutRomSidebar()
	if v {
		romSidebarRefresh()
	}
	if app.fullscreen {
		pInvalidateRect.Call(app.hwnd, 0, 1)
		return
	}
	setWindowScale(app.cfg.Scale)
}

// romSidebarToggle flips the sidebar visibility.
func romSidebarToggle() { romSidebarSetVisible(!romSidebarVisible()) }

// romSidebarWndCommand handles WM_COMMAND notifications from the
// sidebar controls. Returns true when the message was one of ours.
func romSidebarWndCommand(wp, lp uintptr) bool {
	if lp == app.romSideList && hiword(wp) == LBN_DBLCLK {
		romSidebarLoadSelected()
		return true
	}
	if (lp == app.romSideCollapse || lp == app.romSideExpand) && hiword(wp) == BN_CLICKED {
		romSidebarToggle()
		return true
	}
	return false
}
