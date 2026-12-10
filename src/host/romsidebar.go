//go:build windows

package main

import (
	"fmt"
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
//
// 0.8.7 fix33: paging and sorting. The list shows one page at a
// time; the bottom row has ← → buttons and a "1 / 5" label to flip
// pages (PageUp/PageDown keys work too when the list has focus).
// ROMs sort digits, then letters (case-insensitive), then Japanese
// (romSortLess in romsort.go). The selection is remembered by path
// across pages and rebuilds.
//
// The list is only rebuilt (re-scanned and re-sorted) while no game
// is running or while paused: rebuilding mid-game could disturb the
// game, so a rebuild asked for while a game runs is deferred
// (romSidePend) and flushed by the main loop's stopped/paused path.
// Flipping pages only repaints the listbox and never touches the
// game, so it works while a game runs.

const (
	romSidebarW = 220 // sidebar width in pixels

	idRomSideListCtl     = 1101
	idRomSideCollapseCtl = 1102
	idRomSideExpandCtl   = 1103
	idRomSidePrevCtl     = 1104
	idRomSideNextCtl     = 1105
	idRomSidePageCtl     = 1106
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
	// fix33: the pager row at the bottom of the sidebar: ← button,
	// centered "1 / 5" label, → button. Positions are set by
	// layoutRomSidebar; the list is shortened to make room.
	app.romSidePrev = mk("BUTTON", "←", WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_PUSHBUTTON,
		2, 100, 28, 24, idRomSidePrevCtl)
	app.romSidePage = mk("STATIC", "", WS_CHILD|WS_VISIBLE|SS_CENTER,
		32, 100, 156, 24, idRomSidePageCtl)
	app.romSideNext = mk("BUTTON", "→", WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_PUSHBUTTON,
		190, 100, 28, 24, idRomSideNextCtl)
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
	show(app.romSidePrev, vis)
	show(app.romSidePage, vis)
	show(app.romSideNext, vis)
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
	// fix33: the list fills the sidebar between the collapse row
	// (28 px) and the pager row (28 px); the pager sits at the
	// bottom. The page size follows the list height, so a taller
	// window shows more ROMs per page.
	h := ch - 28 - 28
	if h < 0 {
		h = 0
	}
	pSetWindowPos.Call(app.romSideList, 0, 0, 28, uintptr(romSidebarW), uintptr(h),
		SWP_NOZORDER|SWP_NOACTIVATE)
	py := ch - 26
	if py < 28 {
		py = 28
	}
	pSetWindowPos.Call(app.romSidePrev, 0, 2, uintptr(py), 28, 24,
		SWP_NOZORDER|SWP_NOACTIVATE)
	pSetWindowPos.Call(app.romSidePage, 0, 32, uintptr(py+4), 156, 16,
		SWP_NOZORDER|SWP_NOACTIVATE)
	pSetWindowPos.Call(app.romSideNext, 0, 190, uintptr(py), 28, 24,
		SWP_NOZORDER|SWP_NOACTIVATE)
	oldSize := app.romSideSize
	app.romSideSize = romSidePageSizeFromList(h)
	if oldSize != app.romSideSize {
		romSidebarShowPage()
	} else {
		romSidebarUpdatePager()
	}
}

// romSidePageSizeFromList computes the items per page from the
// listbox height: how many item rows fit. Pure except for the
// LB_GETITEMHEIGHT query; falls back to 20 when the listbox does
// not exist yet (romSidebarCreate calls refresh before layout).
func romSidePageSizeFromList(listH int) int {
	itemH := 0
	if app.romSideList != 0 {
		itemH = int(sendMsg(app.romSideList, LB_GETITEMHEIGHT, 0, 0))
	}
	if itemH <= 0 {
		itemH = 16
	}
	size := listH / itemH
	if size < 1 {
		size = 1
	}
	return size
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
//
// fix33: the rebuild (re-scan and re-sort) runs only while no game
// is running or while paused. A rebuild asked for while a game runs
// only sets romSidePend and returns; the main loop's stopped/paused
// path flushes it (romSidebarFlushPending). Flipping pages never
// rebuilds anything, so it stays safe while a game runs.
func romSidebarRefresh() {
	if app.romSideList == 0 {
		return
	}
	entries := collectROMs()
	if romSidebarPathsEqual(entries) {
		return
	}
	if romSidebarDeferRebuild(app.core != nil, app.paused) {
		app.romSidePend = true
		return
	}
	app.romSidePend = false
	// Keep the selection (by path) across the rebuild.
	selPath := romSidebarSelectedPath()
	sendMsg(app.romSideList, LB_RESETCONTENT, 0, 0)
	app.romSidePaths = nil
	app.romSideLabels = nil
	for _, e := range entries {
		app.romSidePaths = append(app.romSidePaths, e.path)
		app.romSideLabels = append(app.romSideLabels, e.label)
	}
	// Prefer the previously selected ROM when it is still in the
	// list; else the loaded ROM.
	found := false
	for _, p := range app.romSidePaths {
		if sameROMPath(p, selPath) {
			found = true
			break
		}
	}
	if !found {
		selPath = app.romPath
	}
	app.romSideSel = selPath
	romSidebarJumpToPath(selPath)
	romSidebarShowPage()
}

// romSidebarFlushPending runs a refresh deferred while a game was
// running. Called from the main loop's stopped/paused path, where a
// rebuild cannot disturb a game.
func romSidebarFlushPending() {
	if !app.romSidePend {
		return
	}
	app.romSidePend = false
	romSidebarRefresh()
}

// romSidebarShowPage renders the current page into the listbox from
// the full list (no re-scan, no re-sort — display only, so it is
// safe while a game runs). The remembered selection is restored when
// it is on this page, and the pager row is updated.
func romSidebarShowPage() {
	if app.romSideList == 0 {
		return
	}
	if app.romSideSize < 1 {
		app.romSideSize = 20
	}
	pages := romSidePageCount(len(app.romSidePaths), app.romSideSize)
	if app.romSideCur >= pages {
		app.romSideCur = pages - 1
	}
	if app.romSideCur < 0 {
		app.romSideCur = 0
	}
	start, end := romSidePageRange(app.romSideCur, app.romSideSize, len(app.romSidePaths))
	sendMsg(app.romSideList, LB_RESETCONTENT, 0, 0)
	for i := start; i < end; i++ {
		sendMsg(app.romSideList, LB_ADDSTRING, 0, uintptr(unsafe.Pointer(u16(app.romSideLabels[i]))))
	}
	if app.romSideSel != "" {
		for i := start; i < end; i++ {
			if sameROMPath(app.romSidePaths[i], app.romSideSel) {
				sendMsg(app.romSideList, LB_SETCURSEL, uintptr(i-start), 0)
				break
			}
		}
	}
	romSidebarUpdatePager()
}

// romSidebarUpdatePager refreshes the pager row: the "1 / 5" label
// and the arrow buttons (disabled at the first/last page).
func romSidebarUpdatePager() {
	if app.romSidePage == 0 {
		return
	}
	pages := romSidePageCount(len(app.romSidePaths), app.romSideSize)
	setText(app.romSidePage, fmt.Sprintf("%d / %d", app.romSideCur+1, pages))
	pEnableWindow.Call(app.romSidePrev, boolToUintptr(app.romSideCur > 0))
	pEnableWindow.Call(app.romSideNext, boolToUintptr(app.romSideCur < pages-1))
}

// romSidebarSetPage moves to the given page (0-based, clamped) and
// repaints the list. Display only — safe while a game runs.
func romSidebarSetPage(p int) {
	pages := romSidePageCount(len(app.romSidePaths), app.romSideSize)
	if p < 0 {
		p = 0
	}
	if p > pages-1 {
		p = pages - 1
	}
	app.romSideCur = p
	romSidebarShowPage()
}

// romSidebarPagePrev moves to the previous page (no-op on page 1).
func romSidebarPagePrev() { romSidebarSetPage(app.romSideCur - 1) }

// romSidebarPageNext moves to the next page (no-op on the last page).
func romSidebarPageNext() { romSidebarSetPage(app.romSideCur + 1) }

// romSidebarJumpToPath moves to the page containing the given ROM
// path (no-op when the path is not in the list).
func romSidebarJumpToPath(path string) {
	if path == "" {
		return
	}
	for i, p := range app.romSidePaths {
		if sameROMPath(p, path) {
			if app.romSideSize < 1 {
				app.romSideSize = 20
			}
			app.romSideCur = i / app.romSideSize
			return
		}
	}
}

// romSidebarSelectedPath returns the path of the currently selected
// list entry, or "" if none is selected. fix33: the listbox shows
// one page, so the listbox index is offset by the page start; when
// nothing on this page is selected (the selection is on another
// page), the remembered selection is returned instead.
func romSidebarSelectedPath() string {
	if app.romSideList != 0 {
		sel := int(sendMsg(app.romSideList, LB_GETCURSEL, 0, 0))
		if sel >= 0 {
			idx := app.romSideCur*app.romSideSize + sel
			if idx >= 0 && idx < len(app.romSidePaths) {
				return app.romSidePaths[idx]
			}
		}
	}
	return app.romSideSel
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
// fix33: after loading, only the displayed page is updated (the
// loaded ROM is selected and its page shown). No full rebuild — a
// rebuild while the new game runs would be deferred anyway.
func romSidebarLoadSelected() {
	path := romSidebarSelectedPath()
	if path == "" {
		return
	}
	loadROM(path)
	// Highlight the loaded ROM (loadROM does not touch the list).
	app.romSideSel = path
	romSidebarJumpToPath(path)
	romSidebarShowPage()
}

// romSidebarShowAndFocus shows the sidebar (if hidden) and moves the
// keyboard focus to the ROM list, so arrow keys + Enter pick a ROM
// right away. fix34: File > "ROMを開く..." shows the sidebar instead
// of the file dialog — the list is the ROM picker now.
func romSidebarShowAndFocus() {
	if !romSidebarVisible() {
		romSidebarSetVisible(true)
	}
	if app.romSideList != 0 {
		pSetFocus.Call(app.romSideList)
	}
}

// romSidebarToggleOpen toggles the sidebar for File > "ROMを開く..."
// and Ctrl+O (fix35): hidden → show and focus the list (fix34);
// shown → hide, so pressing Ctrl+O again closes it. fix36: when
// hiding, the focus goes back to the main window if it was on the
// sidebar — hiding the focused listbox would leave the focus
// nowhere, and the next Ctrl+O has to land for sure (リコ:
// 10 回連続で押して 10 回ともトグルすること). When the focus was
// elsewhere (e.g. in the debugger) it is left alone.
func romSidebarToggleOpen() {
	if romSidebarVisible() {
		focus, _, _ := pGetFocus.Call()
		wasSide := focus != 0 && romSideFocus(focus)
		romSidebarSetVisible(false)
		if wasSide && app.hwnd != 0 {
			pSetFocus.Call(app.hwnd)
		}
		return
	}
	romSidebarShowAndFocus()
}

// romSideFocus reports whether the keyboard focus is on one of the
// sidebar's own controls (fix36). Keys pressed there never reach the
// main wndProc — the child window's procedure swallows them — so the
// message pump intercepts the keys the sidebar owns (Enter,
// PageUp/PageDown, Ctrl+O) and the game keys while a game runs
// (fix40, romSideGameKeyForward) before dispatching. The pager
// buttons count too: after clicking ← / → the focus sits on the
// button, and Ctrl+O there must still toggle the sidebar.

// romSidebarFocusToMain moves the keyboard focus from a sidebar
// control back to the main window (0.8.7.5a fix40). Loading a ROM
// from the list left the focus on the listbox, so the game keys kept
// driving the list instead of the game — リコ's report (2026-12-08):
// clicking the game screen did not help either; only deactivating
// the window and clicking back did. A no-op unless the focus is on
// the sidebar, so loading from the file dialog, drag-and-drop, or
// the command line is unaffected.
func romSidebarFocusToMain() {
	if app.hwnd == 0 {
		return
	}
	if focus, _, _ := pGetFocus.Call(); romSideFocus(focus) {
		pSetFocus.Call(app.hwnd)
	}
}
func romSideFocus(h uintptr) bool {
	switch h {
	case app.romSideList, app.romSidePrev, app.romSideNext, app.romSideCollapse, app.romSideExpand:
		return true
	}
	return false
}

// fix35: one background color for the sidebar list and its pager row.
//
// The listbox paints with COLOR_WINDOW, but the pager row (← → buttons
// and the "1 / 5" label) used the parent window's background, which is
// never painted (WM_ERASEBKGND is a no-op and draw() skips the pager
// strip), so a stale blue selection highlight showed through at the
// arrows. One brush, made from GetSysColor(COLOR_WINDOW) — the list's
// own background color — is returned for the list and for the pager
// controls alike, so the two stay the same color by construction: if
// the list's background color ever changes, the pager follows it.
// No per-frame repaint: the color is set here, once, through the
// standard WM_CTLCOLOR* mechanism.
var romSideBgBrush uintptr
var romSideBgColor uint32

func romSideBg() (uintptr, uint32) {
	if romSideBgBrush == 0 {
		c, _, _ := pGetSysColor.Call(COLOR_WINDOW)
		romSideBgColor = uint32(c)
		b, _, _ := pCreateSolidBrush.Call(c)
		romSideBgBrush = b
	}
	return romSideBgBrush, romSideBgColor
}

// romSidebarCtlColor answers WM_CTLCOLOR* for the sidebar controls.
// It returns the shared list-background brush and true when the
// message is one of ours; false lets wndProc fall through to
// DefWindowProc.
func romSidebarCtlColor(msg uint32, wp, lp uintptr) (uintptr, bool) {
	switch msg {
	case WM_CTLCOLORLISTBOX:
		if lp == app.romSideList {
			b, _ := romSideBg()
			return b, true
		}
	case WM_CTLCOLORSTATIC:
		if lp == app.romSidePage {
			b, c := romSideBg()
			pSetBkColor.Call(wp, uintptr(c))
			return b, true
		}
	case WM_CTLCOLORBTN:
		if lp == app.romSidePrev || lp == app.romSideNext {
			b, _ := romSideBg()
			return b, true
		}
	}
	return 0, false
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
	if lp == app.romSideList && hiword(wp) == LBN_SELCHANGE {
		// Remember the selection by path so it survives page flips
		// and rebuilds.
		app.romSideSel = romSidebarSelectedPath()
		return true
	}
	if (lp == app.romSideCollapse || lp == app.romSideExpand) && hiword(wp) == BN_CLICKED {
		romSidebarToggle()
		return true
	}
	// fix33: pager arrows. Display only — safe while a game runs.
	if lp == app.romSidePrev && hiword(wp) == BN_CLICKED {
		romSidebarPagePrev()
		return true
	}
	if lp == app.romSideNext && hiword(wp) == BN_CLICKED {
		romSidebarPageNext()
		return true
	}
	return false
}
