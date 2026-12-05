//go:build windows

package main

// ROM dumper window (UI Phase 7).
//
// A small MODELESS window — the host is single-threaded, so a modal
// dialog would stop the main loop and the dump's progress updates
// with it (the same trap as the old modal volume dialog).
//
// Placement (作者's instruction): the window sits at the BOTTOM-RIGHT
// of the main window, so the progress bar is at the bottom-right of
// the screen. The bar grows 0% -> 100% while dumping; at 100% the
// dump is complete and the ROM is loaded straight away (dumpTick).
//
// The dump itself runs in a goroutine (see dumper.go); this file only
// builds the window and refreshes its controls from dumpTick().

import (
	"fmt"
	"path/filepath"
	"syscall"
	"unsafe"
)

const (
	idDumpCombo      = 1001
	idDumpRefreshBtn = 1002
	idDumpStartBtn   = 1003
	idDumpCancelBtn  = 1004
	idDumpCloseBtn   = 1005
	idDumpSaveBtn    = 1006 // セーブデータの吸い出し (v0.7.3.1)
	idDumpRestoreBtn = 1007 // セーブデータの書き戻し (v0.7.11)
)

var dumpWinClassRegistered bool

func registerDumpClass() {
	if dumpWinClassRegistered {
		return
	}
	hinst, _, _ := pGetModuleHandleW.Call(0)
	icon, _, _ := pLoadIconW.Call(0, 32512)
	cursor, _, _ := pLoadCursorW.Call(0, 32512)
	brush, _, _ := pGetStockObject.Call(16) // COLOR_BTNFACE+1
	wc := WNDCLASSEXW{
		CbSize:        uint32(unsafe.Sizeof(WNDCLASSEXW{})),
		Style:         3,
		LpfnWndProc:   syscall.NewCallback(dumpWndProc),
		HInstance:     hinst,
		HIcon:         icon,
		HCursor:       cursor,
		HbrBackground: brush,
		LpszClassName: u16("MusashiGBDumpWindow"),
		HIconSm:       icon,
	}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	dumpWinClassRegistered = true
}

// openDumpWindow shows the modeless dump window (or brings it to
// front), anchored at the bottom-right of the main window. It shows
// the built-in dumper (app.dumpPlugin == nil).
func openDumpWindow() {
	openDumpWindowFor(nil)
}

// openDumpPluginWindow shows the modeless dump window for a dumper
// plugin (app.dumpPlugin == p). The window is the same one as the
// built-in dump window, but the buttons follow the plugin's caps and
// the port field is hidden when the plugin needs no port.
func openDumpPluginWindow(p *dumperPlugin) {
	openDumpWindowFor(p)
}

// openDumpWindowFor is the shared opener: plugin == nil is the
// built-in dumper, otherwise the plugin's window.
func openDumpWindowFor(plugin *dumperPlugin) {
	app.dumpPlugin = plugin
	registerDumpClass()
	if app.dumpWin != 0 {
		dumpApplyPluginMode()
		pShowWindow.Call(app.dumpWin, SW_SHOW)
		pSetForegroundWindow.Call(app.dumpWin)
		return
	}
	icc := INITCOMMONCONTROLSEX{DwSize: uint32(unsafe.Sizeof(INITCOMMONCONTROLSEX{})), DwICC: ICC_BAR_CLASSES}
	pInitCommonControlsEx.Call(uintptr(unsafe.Pointer(&icc)))

	hinst, _, _ := pGetModuleHandleW.Call(0)
	// client area 416x228; adjust for caption + borders.
	r := RECT{0, 0, 416, 228}
	pAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(&r)), WS_CAPTION|WS_SYSMENU|WS_MINIMIZEBOX, 0, 0)
	w, h := int(r.Right-r.Left), int(r.Bottom-r.Top)
	// bottom-right of the main window, 12 px margin, clamped into
	// the monitor work area so the window is never off-screen.
	var mr RECT
	pGetWindowRect.Call(app.hwnd, uintptr(unsafe.Pointer(&mr)))
	x := int(mr.Right) - w - 12
	y := int(mr.Bottom) - h - 12
	mon, _, _ := pMonitorFromWindow.Call(app.hwnd, MONITOR_DEFAULTTONEAREST)
	mi := MONITORINFO{CbSize: uint32(unsafe.Sizeof(MONITORINFO{}))}
	pGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi)))
	wa := mi.RcWork
	if x < int(wa.Left) {
		x = int(wa.Left)
	}
	if y < int(wa.Top) {
		y = int(wa.Top)
	}
	if x+w > int(wa.Right) {
		x = int(wa.Right) - w
	}
	if y+h > int(wa.Bottom) {
		y = int(wa.Bottom) - h
	}
	title := L("ROM吸い出し — MusashiGB")
	if plugin != nil {
		title = plugin.dispName + L("（プラグイン）") + " — MusashiGB"
	}
	hwnd, _, _ := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("MusashiGBDumpWindow"))),
		uintptr(unsafe.Pointer(u16(title))),
		WS_CAPTION|WS_SYSMENU|WS_MINIMIZEBOX|WS_VISIBLE, uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		app.hwnd, 0, hinst, 0)
	if hwnd == 0 {
		return
	}
	app.dumpWin = hwnd
	app.dumpLogShown = 0
	// COM port label + combo + refresh button. The combo is editable
	// (CBS_DROPDOWN, not DROPDOWNLIST) so a plugin's port can be
	// typed in by hand — the fake plugin's mode selector ("fake:ok")
	// is a port name, not a COM port. dumpSelectedPort falls back to
	// the typed text when nothing is selected.
	app.dumpPortLabel, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("STATIC"))),
		uintptr(unsafe.Pointer(u16(L("COM ポート:")))), WS_CHILD|WS_VISIBLE, 12, 14, 70, 20, hwnd, 0, hinst, 0)
	app.dumpCombo, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("COMBOBOX"))),
		0, WS_CHILD|WS_VISIBLE|WS_TABSTOP|WS_VSCROLL|CBS_DROPDOWN, 86, 12, 170, 200, hwnd, uintptr(idDumpCombo), hinst, 0)
	app.dumpRefreshBtn, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("BUTTON"))),
		uintptr(unsafe.Pointer(u16(L("更新")))), WS_CHILD|WS_VISIBLE|WS_TABSTOP,
		264, 11, 64, 24, hwnd, uintptr(idDumpRefreshBtn), hinst, 0)
	// status line
	app.dumpStatus, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("STATIC"))),
		uintptr(unsafe.Pointer(u16(L("待機中")))), WS_CHILD|WS_VISIBLE, 12, 44, 392, 20, hwnd, 0, hinst, 0)
	// progress bar: 0..1000 (per-mille), smooth
	app.dumpBar, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("msctls_progress32"))),
		0, WS_CHILD|WS_VISIBLE|PBS_SMOOTH, 12, 68, 392, 22, hwnd, 0, hinst, 0)
	sendMsg(app.dumpBar, PBM_SETRANGE32, 0, 1000)
	sendMsg(app.dumpBar, PBM_SETPOS, 0, 0)
	// log label + read-only log view
	_, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("STATIC"))),
		uintptr(unsafe.Pointer(u16(L("ログ:")))), WS_CHILD|WS_VISIBLE, 12, 96, 392, 16, hwnd, 0, hinst, 0)
	app.dumpLog, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("EDIT"))),
		0, WS_CHILD|WS_VISIBLE|WS_BORDER|WS_VSCROLL|ES_MULTILINE|ES_AUTOVSCROLL|ES_READONLY,
		12, 114, 392, 66, hwnd, 0, hinst, 0)
	// start / save / restore / cancel / close buttons
	app.dumpStartBtn, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("BUTTON"))),
		uintptr(unsafe.Pointer(u16(L("ROM吸い出し")))), WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_DEFPUSHBUTTON,
		12, 192, 78, 26, hwnd, uintptr(idDumpStartBtn), hinst, 0)
	app.dumpSaveBtn, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("BUTTON"))),
		uintptr(unsafe.Pointer(u16(L("セーブ吸い出し")))), WS_CHILD|WS_VISIBLE|WS_TABSTOP,
		94, 192, 86, 26, hwnd, uintptr(idDumpSaveBtn), hinst, 0)
	app.dumpRestoreBtn, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("BUTTON"))),
		uintptr(unsafe.Pointer(u16(L("セーブ書き戻し")))), WS_CHILD|WS_VISIBLE|WS_TABSTOP,
		184, 192, 72, 26, hwnd, uintptr(idDumpRestoreBtn), hinst, 0)
	app.dumpCancelBtn, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("BUTTON"))),
		uintptr(unsafe.Pointer(u16(L("キャンセル")))), WS_CHILD|WS_VISIBLE|WS_TABSTOP,
		260, 192, 62, 26, hwnd, uintptr(idDumpCancelBtn), hinst, 0)
	_, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("BUTTON"))),
		uintptr(unsafe.Pointer(u16(L("閉じる")))), WS_CHILD|WS_VISIBLE|WS_TABSTOP,
		326, 192, 78, 26, hwnd, uintptr(idDumpCloseBtn), hinst, 0)
	dumpRefreshPorts()
	dumpApplyPluginMode()
	dumpRefreshWindow(dumpSess.snapshot())
}

// dumpApplyPluginMode shows or hides the dump window's controls for
// the current mode (built-in or one plugin). A plugin's buttons
// follow its caps + DUMPER_HAS (dumperPluginButtons); the port field
// is hidden when the plugin needs no port (no DUMPER_CAP_PORT). A
// short-table plugin (no dumpClock / restoreSave) shows only the
// buttons its functions support — a cap without its function never
// shows a dead button.
func dumpApplyPluginMode() {
	if app.dumpWin == 0 {
		return
	}
	p := app.dumpPlugin
	show := func(hwnd uintptr, on bool) {
		if hwnd == 0 {
			return
		}
		cmd := uintptr(SW_HIDE)
		if on {
			cmd = SW_SHOW
		}
		pShowWindow.Call(hwnd, cmd)
	}
	rom, save, restore, port := dumperPluginButtons(p)
	show(app.dumpPortLabel, port)
	show(app.dumpCombo, port)
	show(app.dumpRefreshBtn, port)
	show(app.dumpStartBtn, rom)
	show(app.dumpSaveBtn, save)
	show(app.dumpRestoreBtn, restore)
	// The window title follows the mode (the window is reused across
	// modes, so re-set it on every open).
	title := L("ROM吸い出し — MusashiGB")
	if p != nil {
		title = p.dispName + L("（プラグイン）") + " — MusashiGB"
	}
	pSetWindowTextW.Call(app.dumpWin, uintptr(unsafe.Pointer(u16(title))))
}

// dumpPortText returns the combo box's current text (what the user
// typed or the selected item's display text).
func dumpPortText() string {
	if app.dumpCombo == 0 {
		return ""
	}
	buf := make([]uint16, 256)
	n := sendMsg(app.dumpCombo, WM_GETTEXT, uintptr(len(buf)), uintptr(unsafe.Pointer(&buf[0])))
	if n <= 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

// dumpResolvePort maps combo text to a port name: a display name (or
// a bare COM name) of a listed port resolves to that port's Name;
// anything else (a fake plugin's mode, e.g. "fake:ok") passes through
// unchanged.
func dumpResolvePort(text string) string {
	for _, p := range app.dumpPorts {
		if text == p.dumpDisplay() || text == p.Name {
			return p.Name
		}
	}
	return text
}

// dumpRefreshPorts repopulates the COM-port combo box. Pre-selects
// the CH340 port when found, else the remembered config port, else
// the first port.
func dumpRefreshPorts() {
	if app.dumpCombo == 0 {
		return
	}
	app.dumpPorts = dumpListPorts()
	sendMsg(app.dumpCombo, CB_RESETCONTENT, 0, 0)
	for _, p := range app.dumpPorts {
		sendMsg(app.dumpCombo, CB_ADDSTRING, 0, uintptr(unsafe.Pointer(u16(p.dumpDisplay()))))
	}
	sel := -1
	for i, p := range app.dumpPorts {
		if p.CH340 {
			sel = i
			break
		}
	}
	if sel < 0 {
		for i, p := range app.dumpPorts {
			if p.Name == app.cfg.DumpPort {
				sel = i
				break
			}
		}
	}
	if sel < 0 && len(app.dumpPorts) > 0 {
		sel = 0
	}
	if sel >= 0 {
		sendMsg(app.dumpCombo, CB_SETCURSEL, uintptr(sel), 0)
	}
}

// dumpSelectedPort returns the COM port name of the current combo
// selection. When nothing is selected (the user typed a port name
// into the editable combo — a fake plugin's mode, e.g. "fake:ok"),
// it falls back to the typed text, resolved against the port list.
func dumpSelectedPort() string {
	if app.dumpCombo == 0 {
		return ""
	}
	sel := int(sendMsg(app.dumpCombo, CB_GETCURSEL, 0, 0))
	if sel >= 0 && sel < len(app.dumpPorts) {
		return app.dumpPorts[sel].Name
	}
	return dumpResolvePort(dumpPortText())
}

// dumpAppendLog appends one line to the read-only log view.
func dumpAppendLog(line string) {
	if app.dumpLog == 0 {
		return
	}
	sendMsg(app.dumpLog, EM_SETSEL, ^uintptr(0), ^uintptr(0))
	sendMsg(app.dumpLog, EM_REPLACESEL, 0, uintptr(unsafe.Pointer(u16(line+"\r\n"))))
	sendMsg(app.dumpLog, EM_SCROLLCARET, 0, 0)
}

// dumpRefreshWindow updates the progress bar, status line, log and
// button states from a session snapshot. Called from dumpTick() on
// the main thread.
func dumpRefreshWindow(snap dumpSnapshot) {
	if app.dumpWin == 0 {
		return
	}
	// progress bar: 0..1000 per-mille; 1000 exactly when COMPLETE.
	pos := 0
	if snap.total > 0 && snap.received > 0 {
		pos = snap.received * 1000 / snap.total
		if pos > 1000 {
			pos = 1000
		}
	}
	if snap.done && snap.err == nil {
		pos = 1000
	}
	if app.dumpBar != 0 {
		sendMsg(app.dumpBar, PBM_SETPOS, uintptr(pos), 0)
	}
	// status line
	var status string
	switch {
	case snap.done && snap.err == nil && snap.kind == dumpKindSave:
		status = fmt.Sprintf(L("完了：セーブデータを保存しました（%d バイト）"), snap.received)
	case snap.done && snap.err == nil && snap.kind == dumpKindRestore:
		status = fmt.Sprintf(L("完了：セーブデータを書き戻しました（%d バイト、確認済み）"), snap.received)
	case snap.done && snap.err == nil:
		status = fmt.Sprintf(L("完了：%s を保存しました"), snap.title)
	case snap.done && snap.err != nil:
		if isDumpCancelled(snap.err) {
			status = L("吸い出しを中止しました")
		} else {
			status = snap.err.Error()
		}
	case snap.running:
		if snap.total > 0 {
			status = fmt.Sprintf(L("吸い出し中… %d / %d バイト (%d%%)"),
				snap.received, snap.total, snap.received*100/snap.total)
		} else {
			status = fmt.Sprintf(L("吸い出し中… %d バイト"), snap.received)
		}
	default:
		status = L("待機中")
	}
	if app.dumpStatus != 0 {
		setText(app.dumpStatus, status)
	}
	// log: append only the lines not shown yet
	for i := app.dumpLogShown; i < len(snap.logs); i++ {
		dumpAppendLog(snap.logs[i])
	}
	app.dumpLogShown = len(snap.logs)
	// buttons: Start/Save/Cancel swap with the running state. In
	// plugin mode a button is enabled only when the plugin has that
	// capability (caps + function); the port-length condition applies
	// only when the plugin needs a port at all.
	running := snap.running
	portOK := true
	if p := app.dumpPlugin; p != nil && p.hasPort() {
		portOK = dumpSelectedPort() != ""
	} else if app.dumpPlugin == nil {
		portOK = len(app.dumpPorts) > 0
	}
	if app.dumpStartBtn != 0 {
		dumpEnable(app.dumpStartBtn, !running && portOK)
	}
	if app.dumpSaveBtn != 0 {
		dumpEnable(app.dumpSaveBtn, !running && portOK)
	}
	if app.dumpRestoreBtn != 0 {
		dumpEnable(app.dumpRestoreBtn, !running && portOK)
	}
	if app.dumpCancelBtn != 0 {
		dumpEnable(app.dumpCancelBtn, running)
	}
	if app.dumpCombo != 0 {
		dumpEnable(app.dumpCombo, !running)
	}
	if app.dumpRefreshBtn != 0 {
		dumpEnable(app.dumpRefreshBtn, !running)
	}
}

// dumpEnable enables (true) or disables (false) a control.
func dumpEnable(hwnd uintptr, en bool) {
	v := uintptr(0)
	if en {
		v = 1
	}
	pEnableWindow.Call(hwnd, v)
}

// isDumpCancelled reports whether err is the user-cancel sentinel.
func isDumpCancelled(err error) bool {
	return err != nil && err == errDumpCancelled
}

func dumpWndProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	defer logPanic("dump window")
	switch msg {
	case WM_COMMAND:
		id := loword(wp)
		code := hiword(wp)
		switch id {
		case idDumpCombo:
			if code == CBN_SELCHANGE {
				if port := dumpSelectedPort(); port != "" {
					app.cfg.DumpPort = port
					saveConfig(filepath.Join(app.exeDir, "config.ini"), app.cfg)
				}
			}
			return 0
		case idDumpRefreshBtn:
			dumpRefreshPorts()
			return 0
		case idDumpStartBtn:
			// Plugin mode: the port is only required when the plugin
			// asks for one (DUMPER_CAP_PORT); otherwise open gets
			// NULL and the dump starts with no port.
			if p := app.dumpPlugin; p != nil {
				port := ""
				if p.hasPort() {
					port = dumpSelectedPort()
					if port == "" {
						msgBox(hwnd, L("COM ポートが見つかりません。吸い出し機を接続して「更新」を押してください。"), L("ROM吸い出し"), MB_ICONERROR)
						return 0
					}
					app.cfg.DumpPort = port
					saveConfig(filepath.Join(app.exeDir, "config.ini"), app.cfg)
				}
				dumpPluginBeginROM(p, port)
				return 0
			}
			port := dumpSelectedPort()
			if port == "" {
				msgBox(hwnd, L("COM ポートが見つかりません。吸い出し機を接続して「更新」を押してください。"), L("ROM吸い出し"), MB_ICONERROR)
				return 0
			}
			app.cfg.DumpPort = port
			saveConfig(filepath.Join(app.exeDir, "config.ini"), app.cfg)
			dumpStart(port)
			return 0
		case idDumpSaveBtn:
			if p := app.dumpPlugin; p != nil {
				port := ""
				if p.hasPort() {
					port = dumpSelectedPort()
					if port == "" {
						msgBox(hwnd, L("COM ポートが見つかりません。吸い出し機を接続して「更新」を押してください。"), L("セーブデータの吸い出し"), MB_ICONERROR)
						return 0
					}
					app.cfg.DumpPort = port
					saveConfig(filepath.Join(app.exeDir, "config.ini"), app.cfg)
				}
				dumpPluginBeginSave(p, port)
				return 0
			}
			port := dumpSelectedPort()
			if port == "" {
				msgBox(hwnd, L("COM ポートが見つかりません。吸い出し機を接続して「更新」を押してください。"), L("セーブデータの吸い出し"), MB_ICONERROR)
				return 0
			}
			app.cfg.DumpPort = port
			saveConfig(filepath.Join(app.exeDir, "config.ini"), app.cfg)
			dumpBeginSave(port)
			return 0
		case idDumpRestoreBtn:
			if p := app.dumpPlugin; p != nil {
				port := ""
				if p.hasPort() {
					port = dumpSelectedPort()
					if port == "" {
						msgBox(hwnd, L("COM ポートが見つかりません。吸い出し機を接続して「更新」を押してください。"), L("セーブデータの書き戻し"), MB_ICONERROR)
						return 0
					}
					app.cfg.DumpPort = port
					saveConfig(filepath.Join(app.exeDir, "config.ini"), app.cfg)
				}
				dumpPluginBeginRestore(p, port)
				return 0
			}
			port := dumpSelectedPort()
			if port == "" {
				msgBox(hwnd, L("COM ポートが見つかりません。吸い出し機を接続して「更新」を押してください。"), L("セーブデータの書き戻し"), MB_ICONERROR)
				return 0
			}
			app.cfg.DumpPort = port
			saveConfig(filepath.Join(app.exeDir, "config.ini"), app.cfg)
			dumpBeginRestore(port)
			return 0
		case idDumpCancelBtn:
			dumpCancel()
			return 0
		case idDumpCloseBtn:
			pDestroyWindow.Call(hwnd)
			return 0
		}
	case WM_CLOSE:
		// Closing mid-dump cancels it (the session ends silently).
		if dumpSess.snapshot().running {
			dumpCancel()
		}
		pDestroyWindow.Call(hwnd)
		return 0
	case WM_DESTROY:
		if hwnd == app.dumpWin {
			app.dumpWin = 0
			app.dumpCombo = 0
			app.dumpPortLabel = 0
			app.dumpStatus = 0
			app.dumpBar = 0
			app.dumpLog = 0
			app.dumpStartBtn = 0
			app.dumpSaveBtn = 0
			app.dumpRestoreBtn = 0
			app.dumpCancelBtn = 0
			app.dumpRefreshBtn = 0
			app.dumpPorts = nil
			app.dumpLogShown = 0
			app.dumpPlugin = nil
		}
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, uintptr(msg), wp, lp)
	return r
}
