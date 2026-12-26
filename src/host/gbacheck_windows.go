//go:build windows

package main

import (
	"strings"
	"time"
	"unsafe"
)

// GBA-cartridge safety confirmation (0.8.7, Chibi dumper).
//
// The Chibi dumper (GBxCart RW v1.3, MusashiRipper MR_CHIBI) is
// normally 3.3 V and switches to 5 V only when MusashiGB selects
// GB. A GBA cartridge is 3.3 V, so 5 V can damage it, and the
// GBxCart RW has a shared slot that accepts both GB and GBA
// cartridges. Before every GB/GBC dump the host therefore asks
// whether the inserted cartridge is NOT a GBA cartridge.
//
// The dialog is a small custom MODAL window (static text, a "don't
// show again" checkbox, Yes/No buttons) with its own message loop,
// like MessageBoxW: the main loop — and the emulation — pause while
// it is up, exactly as for the existing msgBoxYesNo confirmations
// (save restore, open dumped ROM). No dump is running yet when it
// appears, so nothing starves. It cannot be a MessageBoxW: that has
// no checkbox. It cannot be a TaskDialog: the host has no comctl32
// v6 manifest (app.rc holds only the icon), so TaskDialogIndirect
// is not available. A modeless window was also considered, but the
// dump start would then turn asynchronous (stash the request, resume
// from the button handler) — a modal dialog keeps the funnel in
// dumpStartPluginKind a single straight-line check.
//
// The decision (GB/GBC? suppressed this session?) lives in
// dumper_plugin.go so it stays testable on Linux; this file is only
// the Windows dialog.

// gbaMsgJP is the confirmation text (i18n key): the question, then
// why it is asked. L() localises it.
const gbaMsgJP = "GBA のカートリッジではありませんか？\nゲームボーイを選ぶと吸い出し機が 5 V になります。\nGBA のカートリッジに 5 V がかかると壊れるおそれがあります。"

const idGBACheckBox = 3101 // "don't show again" checkbox

// gbaDlg is the modal dialog's state (written by the wndproc, read
// by the modal loop). Only one GBA dialog can be open at a time (it
// is modal and the gate is synchronous), so package-level state is
// safe.
var gbaDlg struct {
	hwnd  uintptr
	check uintptr
	done  bool
	yes   bool
	dont  bool
}

var gbaCheckClassRegistered bool

// gbaConfirmDump is the GBA-cartridge safety gate: before a dump of
// the given system starts, it asks whether the inserted cartridge
// is NOT a GBA cartridge. It returns false when the dump must not
// start (the user answered No, or the dialog could not be shown).
// Non-GB systems and a suppressed (session-only "don't show again")
// check proceed without asking.
func gbaConfirmDump(system string) bool {
	if !gbaConfirmNeeded(system) {
		return true
	}
	owner := app.dumpWin
	if owner == 0 {
		owner = app.hwnd
	}
	yes, dont := gbaConfirmDialog(owner)
	if yes && dont {
		// Session only: gbaCheckSuppressed is in-memory and never
		// saved to config.ini, so the dialog shows again after
		// MusashiGB restarts.
		gbaCheckSuppressed = true
	}
	return yes
}

// gbaConfirmDialog shows the modal confirmation and returns the
// user's answer and whether "don't show again" was checked. A
// failure to show the dialog fails safe (no, do not dump).
func gbaConfirmDialog(owner uintptr) (yes, dontShow bool) {
	ensureDialogClass(&gbaCheckClassRegistered, "MusashiGBGBACheckWindow", gbaCheckWndProc)
	dpi := dumpWindowDPI()
	font := dumpWindowFont(dpi)
	lines, checkW, yesW, noW, fontH := gbaMeasureTexts(font)
	lay := gbaCalcLayout(dpi, fontH, lines, checkW, yesW, noW)
	// Modal: disable the owner windows while the dialog is up (like
	// MessageBoxW), so no other app window can be used meanwhile.
	// gbaCloseDialog enables them again; the defers are for the ways
	// out that do not go through it.
	if app.dumpWin != 0 {
		pEnableWindow.Call(app.dumpWin, 0)
		defer pEnableWindow.Call(app.dumpWin, 1)
	}
	pEnableWindow.Call(app.hwnd, 0)
	defer pEnableWindow.Call(app.hwnd, 1)
	gbaDlg = struct {
		hwnd  uintptr
		check uintptr
		done  bool
		yes   bool
		dont  bool
	}{}
	hwnd := createDialog(owner, "MusashiGBGBACheckWindow", L("吸い出しの確認"), WS_CAPTION|WS_SYSMENU, lay.ClientW, lay.ClientH)
	if hwnd == 0 {
		return false, false
	}
	gbaDlg.hwnd = hwnd
	// Message (3 lines), "don't show again" checkbox, Yes (default)
	// / No buttons. Enter = Yes, Esc = No (IsDialogMessage).
	makeCtlFont(hwnd, "STATIC", u16(L(gbaMsgJP)), WS_CHILD|WS_VISIBLE, lay.Msg.X, lay.Msg.Y, lay.Msg.W, lay.Msg.H, 0, font)
	gbaDlg.check = makeCtlFont(hwnd, "BUTTON", u16(L("今後表示しない")), uintptr(WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_AUTOCHECKBOX), lay.Check.X, lay.Check.Y, lay.Check.W, lay.Check.H, idGBACheckBox, font)
	makeCtlFont(hwnd, "BUTTON", u16(L("はい")), uintptr(WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_DEFPUSHBUTTON), lay.Yes.X, lay.Yes.Y, lay.Yes.W, lay.Yes.H, IDOK, font)
	makeCtlFont(hwnd, "BUTTON", u16(L("いいえ")), uintptr(WS_CHILD|WS_VISIBLE|WS_TABSTOP), lay.No.X, lay.No.Y, lay.No.W, lay.No.H, IDCANCEL, font)
	pSetForegroundWindow.Call(hwnd)
	// Modal message loop: pump messages (like run() does) until the
	// dialog sets its result. The main loop — and the emulation —
	// pause while the dialog is up, exactly as for the existing
	// msgBoxYesNo confirmations.
	var m MSG
	for !gbaDlg.done {
		r, _, _ := pPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, PM_REMOVE)
		if r == 0 {
			if gbaDlg.hwnd == 0 {
				// Destroyed without a result (owner gone): cancel.
				gbaDlg.done = true
				gbaDlg.yes = false
				gbaDlg.dont = false
				break
			}
			time.Sleep(5 * time.Millisecond)
			continue
		}
		if m.Message == WM_QUIT {
			// Re-post so run() still sees it and the app quits.
			pPostQuitMessage.Call(0)
			gbaDlg.done = true
			gbaDlg.yes = false
			gbaDlg.dont = false
			break
		}
		// Tab navigation, Enter = default button, Esc = cancel.
		if v, _, _ := pIsDialogMessageW.Call(gbaDlg.hwnd, uintptr(unsafe.Pointer(&m))); v != 0 {
			continue
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	return gbaDlg.yes, gbaDlg.dont
}

// gbaMeasureTexts measures the dialog's texts with the window font:
// the message lines, the checkbox label, and the two buttons, plus
// the font height. Widths are physical pixels at the current DPI.
func gbaMeasureTexts(font uintptr) (lines [3]int, checkW, yesW, noW, fontH int) {
	if !withMeasureDC(font, func(hdc uintptr) {
		for i, s := range strings.Split(L(gbaMsgJP), "\n") {
			if i >= len(lines) {
				break
			}
			lines[i] = dumpTextWidth(hdc, s)
		}
		checkW = dumpTextWidth(hdc, L("今後表示しない"))
		yesW = dumpTextWidth(hdc, L("はい"))
		noW = dumpTextWidth(hdc, L("いいえ"))
		fontH = measureFontH(hdc)
	}) {
		return lines, checkW, yesW, noW, 0
	}
	return lines, checkW, yesW, noW, fontH
}

// gbaLayout is the dialog's control layout in client coordinates.
type gbaLayout struct {
	ClientW, ClientH int
	Msg              dumpWinRect
	Check            dumpWinRect
	Yes, No          dumpWinRect
}

// gbaCalcLayout computes the dialog layout from the measured text
// widths (96-DPI design values, scaled by dpi/96 like the dump
// window): the message never clips, the buttons fit their labels,
// and the window is only as wide as its widest line needs.
func gbaCalcLayout(dpi, fontH int, lines [3]int, checkW, yesW, noW int) gbaLayout {
	if dpi <= 0 {
		dpi = 96
	}
	sc := func(v int) int { return (v*dpi + 48) / 96 }
	m := sc(14)
	g := sc(10)
	msgW := 0
	for _, w := range lines {
		if w > msgW {
			msgW = w
		}
	}
	lineH := fontH + sc(4)
	if lineH < sc(20) {
		lineH = sc(20)
	}
	msgH := 3 * lineH
	checkH := fontH + sc(8)
	if checkH < sc(22) {
		checkH = sc(22)
	}
	btnH := fontH + sc(12)
	if btnH < sc(26) {
		btnH = sc(26)
	}
	btnW := sc(80)
	if w := yesW + sc(24); w > btnW {
		btnW = w
	}
	if w := noW + sc(24); w > btnW {
		btnW = w
	}
	checkFullW := checkW + sc(24) // checkbox square + gap
	btnsW := 2*btnW + sc(8)
	clientW := msgW
	if checkFullW > clientW {
		clientW = checkFullW
	}
	if btnsW > clientW {
		clientW = btnsW
	}
	clientW += 2 * m
	var lay gbaLayout
	lay.ClientW = clientW
	lay.Msg = dumpWinRect{X: m, Y: m, W: clientW - 2*m, H: msgH}
	lay.Check = dumpWinRect{X: m, Y: m + msgH + g, W: checkFullW, H: checkH}
	btnY := m + msgH + g + checkH + sc(12)
	lay.No = dumpWinRect{X: clientW - m - btnW, Y: btnY, W: btnW, H: btnH}
	lay.Yes = dumpWinRect{X: lay.No.X - sc(8) - btnW, Y: btnY, W: btnW, H: btnH}
	lay.ClientH = btnY + btnH + m
	return lay
}

// gbaCloseDialog enables the owner windows BEFORE the dialog goes
// away. If they are still disabled at that moment, Windows cannot
// activate them and brings another program's window to the front:
// MusashiGB went behind it just as the dump started.
func gbaCloseDialog(hwnd uintptr) {
	pEnableWindow.Call(app.hwnd, 1)
	if app.dumpWin != 0 {
		pEnableWindow.Call(app.dumpWin, 1)
	}
	pDestroyWindow.Call(hwnd)
}

func gbaCheckWndProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	defer logPanic("GBA check dialog")
	switch msg {
	case WM_COMMAND:
		id := loword(wp)
		if id == IDOK {
			// Yes: proceed. "Don't show again" applies only with
			// a Yes (a No cancels the dump; nothing was confirmed).
			gbaDlg.yes = true
			gbaDlg.dont = sendMsg(gbaDlg.check, BM_GETCHECK, 0, 0) == BST_CHECKED
			gbaDlg.done = true
			gbaCloseDialog(hwnd)
			return 0
		}
		if id == IDCANCEL {
			gbaDlg.yes = false
			gbaDlg.dont = false
			gbaDlg.done = true
			gbaCloseDialog(hwnd)
			return 0
		}
	case WM_CLOSE:
		// The X button cancels, like Esc (safe default: no dump).
		gbaDlg.yes = false
		gbaDlg.dont = false
		gbaDlg.done = true
		gbaCloseDialog(hwnd)
		return 0
	case WM_DESTROY:
		if hwnd == gbaDlg.hwnd {
			gbaDlg.hwnd = 0
			gbaDlg.check = 0
			if !gbaDlg.done {
				// Destroyed without a result (owner gone): cancel.
				gbaDlg.done = true
				gbaDlg.yes = false
				gbaDlg.dont = false
			}
		}
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, uintptr(msg), wp, lp)
	return r
}
