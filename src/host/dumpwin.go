//go:build windows

package main

// ROM dumper window (UI Phase 7), plugin-only since 0.8.5.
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
//
// Layout (0.8.5): the controls used to have fixed pixel sizes
// (client 416x228, label 70, buttons 78/86/72/62/78). On Rico's
// machine the UI font is wider than the design-time font, so the
// "COM port:" label lost its tail and four of the five buttons lost
// their first/last characters. The layout is now computed from the
// display DPI and the measured text widths (GetTextExtentPoint32W
// with the very font the controls render in) — see
// dumpwin_layout.go. Fixed values alone would clip again on a wider
// font or at 125%/150% display scaling.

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
	idDumpFlashBtn   = 1008 // GB メモリに書く（Muppi W1、2026-12-18）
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

// openDumpPluginWindow shows the modeless dump window for a dumper
// plugin (app.dumpPlugin == p). The buttons follow the plugin's caps
// and the port field is hidden when the plugin needs no port.
func openDumpPluginWindow(p *dumperPlugin) {
	openDumpWindowFor(p)
}

// dumpWinFont is the dump window's UI font (9 pt "Meiryo UI", the
// main window's font family, scaled to the display DPI). Created once
// and shared by all the window's controls, so the font the text is
// measured with is the font it is drawn with.
var dumpWinFont uintptr

// dumpWindowDPI returns the display DPI of the main window. The
// process is system-DPI-aware (main.go SetProcessDPIAware), so window
// coordinates are physical pixels at the system DPI; 96 is 100%.
// GetDeviceCaps(LOGPIXELSX) on the main window's DC reports that DPI
// (125% -> 120, 150% -> 144).
func dumpWindowDPI() int {
	hdc, _, _ := pGetDC.Call(app.hwnd)
	if hdc == 0 {
		return 96
	}
	defer pReleaseDC.Call(app.hwnd, hdc)
	dpi, _, _ := pGetDeviceCaps.Call(hdc, LOGPIXELSX)
	if dpi <= 0 {
		return 96
	}
	return int(dpi)
}

// dumpWindowFont returns the dump window's UI font: 9 pt, scaled to
// the display DPI (9 pt at 96 DPI is 12 px tall, at 144 DPI 18 px).
func dumpWindowFont(dpi int) uintptr {
	if dumpWinFont != 0 {
		return dumpWinFont
	}
	h := -(9*dpi + 36) / 72
	f, _, _ := pCreateFontW.Call(uintptr(uint32(int32(h))), 0, 0, 0, FW_NORMAL,
		0, 0, 0, SHIFTJIS_CHARSET, 0, 0, 4, 0,
		uintptr(unsafe.Pointer(u16("Meiryo UI"))))
	if f == 0 {
		return 0
	}
	dumpWinFont = f
	return f
}

// dumpTextWidth measures one string's width in physical pixels with
// the given font selected into hdc.
func dumpTextWidth(hdc uintptr, s string) int {
	t := syscall.StringToUTF16(s)
	var sz SIZE
	ok, _, _ := pGetTextExtentPoint32W.Call(hdc, uintptr(unsafe.Pointer(&t[0])),
		uintptr(len(t)-1), uintptr(unsafe.Pointer(&sz)))
	if ok == 0 {
		return 0
	}
	return int(sz.CX)
}

// dumpMeasureTexts measures the dump window's texts with the window
// font and returns the layout inputs: the "COM port:" label width,
// the five button widths (ROM, save, restore, Cancel, Close), the
// Refresh width, the font height (GetTextMetricsW TmHeight), and the
// widest combo-box item (the longest dumpDisplay() of the listed
// ports, 0 when no ports are listed). The strings are the current
// language's texts (L()), so the longest string in either language
// sizes its control: JP "セーブ書き戻し" and "COM ポート:", EN
// "Restore save" and "COM port:".
func dumpMeasureTexts(font uintptr, ports []dumpPortInfo) (labelW int, btnW [5]int, refreshW, fontH, comboW int) {
	hdc, _, _ := pGetDC.Call(app.hwnd)
	if hdc == 0 {
		return 0, btnW, 0, 0, 0
	}
	defer pReleaseDC.Call(app.hwnd, hdc)
	var old uintptr
	if font != 0 {
		old, _, _ = pSelectObject.Call(hdc, font)
		defer pSelectObject.Call(hdc, old)
	}
	labelW = dumpTextWidth(hdc, L("COM ポート:"))
	btnTexts := [5]string{L("ROM吸い出し"), L("セーブ吸い出し"), L("セーブ書き戻し"), L("キャンセル"), L("閉じる")}
	for i, s := range btnTexts {
		btnW[i] = dumpTextWidth(hdc, s)
	}
	// Slot 2 is shared by restore and "GB メモリに書く" (only one shows).
	if w := dumpTextWidth(hdc, L("GB メモリに書く")); w > btnW[2] {
		btnW[2] = w
	}
	refreshW = dumpTextWidth(hdc, L("更新"))
	for _, p := range ports {
		if w := dumpTextWidth(hdc, p.dumpDisplay()); w > comboW {
			comboW = w
		}
	}
	var tm TEXTMETRIC
	if _, _, _ = pGetTextMetricsW.Call(hdc, uintptr(unsafe.Pointer(&tm))); tm.TmHeight > 0 {
		fontH = int(tm.TmHeight)
	}
	return labelW, btnW, refreshW, fontH, comboW
}

// dumpMakeCtl creates one child control of the dump window at the
// given layout rectangle and sets the window font on it (like
// alogMakeCtl / dbgMakeCtl).
func dumpMakeCtl(cls, text string, style uint32, r dumpWinRect, id int) uintptr {
	hinst, _, _ := pGetModuleHandleW.Call(0)
	c, _, _ := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16(cls))),
		uintptr(unsafe.Pointer(u16(text))), uintptr(WS_CHILD|WS_VISIBLE|style),
		uintptr(r.X), uintptr(r.Y), uintptr(r.W), uintptr(r.H), app.dumpWin, uintptr(id), hinst, 0)
	if c != 0 && dumpWinFont != 0 {
		sendMsg(c, WM_SETFONT, dumpWinFont, 1)
	}
	return c
}

// openDumpWindowFor is the plugin window's opener.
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
	// Layout from the display DPI and the measured text widths (see
	// the file header): at 96 DPI with the design font this is the
	// 416x242 design (the 228 px of the pre-0.8.5 window plus 14 px
	// for the status line's second row); on a wider font or at
	// 125%/150% scaling the window and the controls grow to fit
	// the text.
	// The port list is enumerated first, so the combo box can be
	// sized from its longest item (dumpRefreshPorts re-enumerates
	// when it populates the combo below).
	dpi := dumpWindowDPI()
	font := dumpWindowFont(dpi)
	ports := dumpListPorts()
	labelW, btnW, refreshW, fontH, comboW := dumpMeasureTexts(font, ports)
	lay := dumpCalcWindowLayout(dpi, fontH, labelW, btnW, refreshW, comboW)
	r := RECT{0, 0, int32(lay.ClientW), int32(lay.ClientH)}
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
	title := plugin.dispName + L("（プラグイン）") + " — MusashiGB"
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
	app.dumpPortLabel = dumpMakeCtl("STATIC", L("COM ポート:"), 0, lay.Label, 0)
	app.dumpCombo = dumpMakeCtl("COMBOBOX", "", WS_TABSTOP|WS_VSCROLL|CBS_DROPDOWN, lay.Combo, idDumpCombo)
	app.dumpRefreshBtn = dumpMakeCtl("BUTTON", L("更新"), WS_TABSTOP, lay.Refresh, idDumpRefreshBtn)
	// status line
	app.dumpStatus = dumpMakeCtl("STATIC", L("待機中"), 0, lay.Status, 0)
	// progress bar: 0..1000 (per-mille), smooth
	app.dumpBar = dumpMakeCtl("msctls_progress32", "", PBS_SMOOTH, lay.Bar, 0)
	sendMsg(app.dumpBar, PBM_SETRANGE32, 0, 1000)
	sendMsg(app.dumpBar, PBM_SETPOS, 0, 0)
	// The controls already show "待機中" / 0, so the refresh cache
	// starts there — the first dumpRefreshWindow call skips the
	// (redundant) writes.
	app.dumpStatusText = L("待機中")
	app.dumpBarPos = 0
	// log label + read-only log view
	dumpMakeCtl("STATIC", L("ログ:"), 0, lay.LogLabel, 0)
	app.dumpLog = dumpMakeCtl("EDIT", "", WS_BORDER|WS_VSCROLL|ES_MULTILINE|ES_AUTOVSCROLL|ES_READONLY, lay.Log, 0)
	// start / save / restore / cancel / close buttons
	app.dumpStartBtn = dumpMakeCtl("BUTTON", L("ROM吸い出し"), WS_TABSTOP|BS_DEFPUSHBUTTON, lay.Buttons[0], idDumpStartBtn)
	app.dumpSaveBtn = dumpMakeCtl("BUTTON", L("セーブ吸い出し"), WS_TABSTOP, lay.Buttons[1], idDumpSaveBtn)
	app.dumpRestoreBtn = dumpMakeCtl("BUTTON", L("セーブ書き戻し"), WS_TABSTOP, lay.Buttons[2], idDumpRestoreBtn)
	app.dumpFlashBtn = dumpMakeCtl("BUTTON", L("GB メモリに書く"), WS_TABSTOP, lay.Buttons[2], idDumpFlashBtn)
	app.dumpCancelBtn = dumpMakeCtl("BUTTON", L("キャンセル"), WS_TABSTOP, lay.Buttons[3], idDumpCancelBtn)
	dumpMakeCtl("BUTTON", L("閉じる"), WS_TABSTOP, lay.Buttons[4], idDumpCloseBtn)
	dumpRefreshPorts()
	dumpApplyPluginMode()
	dumpRefreshWindow(dumpSess.snapshot())
	// Foreground on first creation too, matching the re-show path
	// above; without this the window can open behind Explorer.
	pShowWindow.Call(app.dumpWin, SW_SHOW)
	pSetForegroundWindow.Call(app.dumpWin)
}

// dumpApplyPluginMode shows or hides the dump window's controls for
// the current plugin. A plugin's buttons follow its caps +
// DUMPER_HAS (dumperPluginButtons); the port field is hidden when the
// plugin needs no port (no DUMPER_CAP_PORT). A short-table plugin (no
// dumpClock / restoreSave) shows only the buttons its functions
// support — a cap without its function never shows a dead button.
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
	// GB メモリに書く (Muppi W1) shares the restore slot: shown only
	// when the plugin writes flash and has no restore button there.
	show(app.dumpFlashBtn, p != nil && p.hasFlash() && !restore)
	// The window title follows the plugin (the window is reused
	// across plugins, so re-set it on every open). A nil plugin
	// (defensive: openDumpWindowFor always sets one) falls back to
	// the generic title.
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
	if app.dumpBar != 0 && pos != app.dumpBarPos {
		app.dumpBarPos = pos
		sendMsg(app.dumpBar, PBM_SETPOS, uintptr(pos), 0)
	}
	// status line
	var status string
	switch {
	case snap.done && snap.err == nil && snap.kind == dumpKindSave:
		status = fmt.Sprintf(L("完了：セーブデータを保存しました（%d バイト）"), snap.received)
	case snap.done && snap.kind == dumpKindMuppi:
		status = L("ムッピーの頼みごとが終わりました（結果はムッピーの窓に出ます）")
	case snap.done && snap.err == nil && snap.kind == dumpKindFlashPrep:
		status = L("書き込みの準備ができました（控えを保存しました）")
	case snap.done && snap.err == nil && snap.kind == dumpKindFlashWrite:
		status = L("完了：GB メモリに書いて、読み戻しで確かめました")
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
	if app.dumpStatus != 0 && status != app.dumpStatusText {
		app.dumpStatusText = status
		setText(app.dumpStatus, status)
	}
	// log: append only the lines not shown yet
	for i := app.dumpLogShown; i < len(snap.logs); i++ {
		dumpAppendLog(snap.logs[i])
	}
	app.dumpLogShown = len(snap.logs)
	// buttons: Start/Save/Cancel swap with the running state. A
	// button is enabled only when the plugin has that capability
	// (caps + function); the port-length condition applies only when
	// the plugin needs a port at all.
	running := snap.running
	portOK := true
	if p := app.dumpPlugin; p != nil && p.hasPort() {
		portOK = dumpSelectedPort() != ""
	}
	if app.dumpStartBtn != 0 {
		dumpEnable(app.dumpStartBtn, !running && portOK)
	}
	// Save dump / restore are Game Boy only (they read/write a GB
	// cartridge's SRAM and clock): they are enabled only when the
	// selected dump system is gb or gbc (dumpSystemIsGB, 0.8.7).
	// The ROM button stays enabled for any system — the plugin
	// itself refuses a wrong-machine cartridge with E_UNSUPPORTED.
	gbOK := dumpSystemIsGB()
	if app.dumpSaveBtn != 0 {
		dumpEnable(app.dumpSaveBtn, !running && portOK && gbOK)
	}
	if app.dumpRestoreBtn != 0 {
		dumpEnable(app.dumpRestoreBtn, !running && portOK && gbOK)
	}
	if app.dumpFlashBtn != 0 {
		dumpEnable(app.dumpFlashBtn, !running && portOK && gbOK)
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

// dumpPluginPort returns the port to open the plugin with. The port
// is only required when the plugin asks for one (DUMPER_CAP_PORT);
// otherwise open gets "" and the dump starts with no port. When a
// port is required but none is available it shows the error and
// returns ok=false. It also remembers the chosen port in the config.
func dumpPluginPort(hwnd uintptr, p *dumperPlugin, title string) (string, bool) {
	if p == nil {
		return "", false
	}
	if !p.hasPort() {
		return "", true
	}
	port := dumpSelectedPort()
	if port == "" {
		msgBox(hwnd, L("COM ポートが見つかりません。吸い出し機を接続して「更新」を押してください。"), title, MB_ICONERROR)
		return "", false
	}
	app.cfg.DumpPort = port
	saveConfig(filepath.Join(app.exeDir, "config.ini"), app.cfg)
	return port, true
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
			port, ok := dumpPluginPort(hwnd, app.dumpPlugin, L("ROM吸い出し"))
			if !ok {
				return 0
			}
			dumpPluginBeginROM(app.dumpPlugin, port)
			return 0
		case idDumpSaveBtn:
			port, ok := dumpPluginPort(hwnd, app.dumpPlugin, L("セーブデータの吸い出し"))
			if !ok {
				return 0
			}
			dumpPluginBeginSave(app.dumpPlugin, port)
			return 0
		case idDumpRestoreBtn:
			port, ok := dumpPluginPort(hwnd, app.dumpPlugin, L("セーブデータの書き戻し"))
			if !ok {
				return 0
			}
			dumpPluginBeginRestore(app.dumpPlugin, port)
			return 0
		case idDumpFlashBtn:
			port, ok := dumpPluginPort(hwnd, app.dumpPlugin, L("GB メモリに書く"))
			if !ok {
				return 0
			}
			muppiBeginPrepare(app.dumpPlugin, port)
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
			app.dumpFlashBtn = 0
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
