//go:build windows

package main

import (
	"fmt"
	"path/filepath"
	"syscall"
	"unsafe"
)

// Tilt calibration (cart API v1, 0.8.1).
//
// A modeless dialog that walks the three calibration steps from
// tests/ds4_tilt_handoff.md: level, tilt the right side down, tilt the
// top away. It must stay MODELESS (like the volume window): the game
// keeps running while the user tilts the controller, and the live
// accelerometer readout is updated by tiltCalibFrameTick. While
// calibration is open, tiltUpdate returns level (0, 0) so the game
// does not react to the tilting. The values are saved to config.ini
// ([tilt]) on completion; cancelling discards them.
//
// The touchpad long-press (~1 s) also opens / cancels this dialog
// (tiltTouchTick in cart_windows.go); the menu item is the
// always-available way to open it.

// tiltCalibState is the in-progress calibration.
type tiltCalibState struct {
	active  bool
	step    int // 1 = level, 2 = right tilt, 3 = top away
	neutral [3]int
	axisX   int
	invertX bool
	gain    int
	axisY   int
	invertY bool
	msgHold int // frames to keep a "tilt more" message in the readout
}

var tiltCalib tiltCalibState

var tiltCalibClassRegistered bool

func registerTiltCalibClass() {
	if tiltCalibClassRegistered {
		return
	}
	hinst, _, _ := pGetModuleHandleW.Call(0)
	icon, _, _ := pLoadIconW.Call(0, 32512)
	cursor, _, _ := pLoadCursorW.Call(0, 32512)
	brush, _, _ := pGetStockObject.Call(16) // COLOR_BTNFACE+1: standard dialog background
	wc := WNDCLASSEXW{
		CbSize:        uint32(unsafe.Sizeof(WNDCLASSEXW{})),
		Style:         3,
		LpfnWndProc:   syscall.NewCallback(tiltCalibWndProc),
		HInstance:     hinst,
		HIcon:         icon,
		HCursor:       cursor,
		HbrBackground: brush,
		LpszClassName: u16("MusashiGB TiltCalibWindow"),
		HIconSm:       icon,
	}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	tiltCalibClassRegistered = true
}

// tiltCalibOpen shows the modeless calibration window (or brings it to
// front when it is already open).
func tiltCalibOpen() {
	registerTiltCalibClass()
	if app.tiltWin != 0 {
		pShowWindow.Call(app.tiltWin, SW_SHOW)
		pSetForegroundWindow.Call(app.tiltWin)
		return
	}
	hinst, _, _ := pGetModuleHandleW.Call(0)
	// client area 320x140; adjust for caption + borders.
	r := RECT{0, 0, 320, 140}
	pAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(&r)), WS_CAPTION|WS_SYSMENU|WS_MINIMIZEBOX, 0, 0)
	w, h := int(r.Right-r.Left), int(r.Bottom-r.Top)
	// centre on the main window.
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
	hwnd, _, _ := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("MusashiGB TiltCalibWindow"))),
		uintptr(unsafe.Pointer(u16(L("傾きの校正")))),
		WS_CAPTION|WS_SYSMENU|WS_MINIMIZEBOX|WS_VISIBLE, uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		app.hwnd, 0, hinst, 0)
	if hwnd == 0 {
		return
	}
	app.tiltWin = hwnd
	logf("tilt calibration opened")
	// step instruction
	app.tiltStepLabel, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("STATIC"))),
		uintptr(unsafe.Pointer(u16(L("1/3 水平：水平に置いて「次へ」")))), WS_CHILD|WS_VISIBLE, 14, 12, 292, 20, hwnd, 0, hinst, 0)
	// live accelerometer readout
	app.tiltReadLabel, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("STATIC"))), uintptr(unsafe.Pointer(u16(""))), WS_CHILD|WS_VISIBLE, 14, 44, 292, 20, hwnd, 0, hinst, 0)
	// "Next" (default button: Enter advances) and "Cancel" (Esc).
	_, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("BUTTON"))),
		uintptr(unsafe.Pointer(u16(L("次へ")))), WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_DEFPUSHBUTTON,
		150, 100, 80, 24, hwnd, uintptr(IDOK), hinst, 0)
	_, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("BUTTON"))),
		uintptr(unsafe.Pointer(u16(L("中止")))), WS_CHILD|WS_VISIBLE|WS_TABSTOP,
		240, 100, 80, 24, hwnd, uintptr(IDCANCEL), hinst, 0)
	tiltCalib = tiltCalibState{active: true, step: 1}
	app.tiltReadTick = 0
}

// tiltCalibAccel returns the current DS4 accelerometer reading: 1P's
// assigned device first, else any adopted DS4. Calibration is a 1P
// activity, so it never borrows the other player's device in link play.
func tiltCalibAccel() ([3]int, bool) {
	if src := tiltSourceFor(1); src.kind == tiltSourceDS4 {
		return src.accel, true
	}
	if src, ok := tiltAnyDS4Source(); ok {
		return src.accel, true
	}
	return [3]int{}, false
}

// tiltCalibNext advances one calibration step, capturing the current
// accelerometer reading. A tilt too small to trust stays on the same
// step with a "tilt more" message.
func tiltCalibNext() {
	if !tiltCalib.active || app.tiltWin == 0 {
		return
	}
	accel, ok := tiltCalibAccel()
	if !ok {
		if ps4NoAccelDS4() {
			setText(app.tiltReadLabel, L("USB で接続してください"))
		} else {
			setText(app.tiltReadLabel, L("DualShock 4 が見つかりません"))
		}
		tiltCalib.msgHold = 60
		return
	}
	switch tiltCalib.step {
	case 1:
		// Level: capture the neutral.
		tiltCalib.neutral = accel
		tiltCalib.step = 2
		setText(app.tiltStepLabel, L("2/3 右傾き：右側を下にして「次へ」"))
	case 2:
		axis, invert, gain, ok := tiltCalibRight(tiltCalib.neutral, accel)
		if !ok {
			setText(app.tiltReadLabel, L("もう少し大きく傾けてください"))
			tiltCalib.msgHold = 60
			return
		}
		tiltCalib.axisX, tiltCalib.invertX, tiltCalib.gain = axis, invert, gain
		tiltCalib.step = 3
		setText(app.tiltStepLabel, L("3/3 上を奥へ：上側を奥にして「次へ」"))
	case 3:
		axis, invert, ok := tiltCalibAway(tiltCalib.neutral, accel, tiltCalib.axisX)
		if !ok {
			setText(app.tiltReadLabel, L("もう少し大きく傾けてください"))
			tiltCalib.msgHold = 60
			return
		}
		tiltCalib.axisY, tiltCalib.invertY = axis, invert
		// Apply and save.
		cfg := &app.cfg.Tilt
		cfg.AxisX, cfg.InvertX, cfg.Gain = tiltCalib.axisX, tiltCalib.invertX, tiltCalib.gain
		cfg.AxisY, cfg.InvertY = tiltCalib.axisY, tiltCalib.invertY
		saveConfig(filepath.Join(app.exeDir, "config.ini"), app.cfg)
		// The new level applies immediately to 1P (the calibrated
		// controller). 2P keeps its own neutral; the neutral is the
		// raw level vector, so the new axis mapping does not
		// invalidate it.
		app.tilt1.neutral = tiltCalib.neutral
		app.tilt1.neutralOK = true
		app.tilt1.fx, app.tilt1.fy = 0, 0
		showOSD(L("傾きの校正が完了しました"))
		tiltCalib.active = false
		pDestroyWindow.Call(app.tiltWin)
	}
}

// tiltCalibCancel discards the calibration and closes the window.
func tiltCalibCancel() {
	if app.tiltWin == 0 {
		return
	}
	tiltCalib.active = false
	showOSD(L("傾きの校正を中止しました"))
	pDestroyWindow.Call(app.tiltWin)
}

// tiltCalibFrameTick updates the calibration window's live readout,
// throttled to about every 6 calls. A "tilt more" message holds for
// about a second before the live values resume.
func tiltCalibFrameTick() {
	if !tiltCalib.active || app.tiltWin == 0 || app.tiltReadLabel == 0 {
		return
	}
	if tiltCalib.msgHold > 0 {
		tiltCalib.msgHold--
		return
	}
	app.tiltReadTick++
	if app.tiltReadTick%6 != 0 {
		return
	}
	accel, ok := tiltCalibAccel()
	if !ok {
		if ps4NoAccelDS4() {
			setText(app.tiltReadLabel, L("USB で接続してください"))
		} else {
			setText(app.tiltReadLabel, L("DualShock 4 が見つかりません"))
		}
		return
	}
	setText(app.tiltReadLabel, fmt.Sprintf("X: %d  Y: %d  Z: %d", accel[0], accel[1], accel[2]))
}

func tiltCalibWndProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	defer logPanic("tilt calibration window")
	switch msg {
	case WM_COMMAND:
		id := loword(wp)
		if id == IDOK {
			tiltCalibNext()
			return 0
		}
		if id == IDCANCEL {
			tiltCalibCancel()
			return 0
		}
	case WM_CLOSE:
		tiltCalibCancel()
		return 0
	case WM_DESTROY:
		if hwnd == app.tiltWin {
			logf("tilt calibration closed")
			app.tiltWin = 0
			app.tiltStepLabel = 0
			app.tiltReadLabel = 0
			tiltCalib.active = false
		}
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, uintptr(msg), wp, lp)
	return r
}
