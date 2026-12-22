//go:build windows

package main

import (
	"fmt"
)

// Volume slider (UI Phase 2).
//
// The old 20%-step radio submenu (100/80/60/40/20) is replaced by a single
// modeless window with a trackbar (0-100%, 10% ticks). It must stay
// MODELESS: the host is single-threaded, and a modal dialog would stop the
// main loop, starve the audio producer and make the "live" preview silent
// (the same M2 trap gb-from-scratch hit with its modal volume dialog).
// Because the window is modeless, the game keeps running while the user
// drags the slider, and the volume applies live (app.cfg.Volume is read
// every frame by emulateFrame).
//
// The mute checkbox is kept in sync with app.muted (M key / menu mute).
// Closing the window keeps the volume setting (it is saved to config.ini
// on normal exit, like every other setting).

var volWinClassRegistered bool

// openVolumeWindow shows the modeless volume window (or brings it to front).
func openVolumeWindow() {
	ensureDialogClass(&volWinClassRegistered, "MusashiGBVolWindow", volWndProc)
	if app.volWin != 0 {
		bringToFront(app.volWin)
		return
	}
	// comctl32 trackbar class (msctls_trackbar32)
	initBarControls()

	hwnd := createDialog(app.hwnd, "MusashiGBVolWindow", L("音量"), WS_CAPTION|WS_SYSMENU|WS_MINIMIZEBOX, 300, 130)
	if hwnd == 0 {
		return
	}
	app.volWin = hwnd
	// "音量: NN%" label
	app.volLabel = makeCtl(hwnd, "STATIC", u16(""), WS_CHILD|WS_VISIBLE, 14, 12, 200, 20, 0)
	// horizontal trackbar, 0..100, ticks every 10
	app.volTrack = makeCtl(hwnd, "msctls_trackbar32", nil, WS_CHILD|WS_VISIBLE|WS_TABSTOP|TBS_HORZ|TBS_AUTOTICKS, 12, 38, 276, 32, 0)
	sendMsg(app.volTrack, TBM_SETRANGE, 1, uintptr(0|(100<<16)))
	sendMsg(app.volTrack, TBM_SETTICFREQ, 10, 0)
	sendMsg(app.volTrack, TBM_SETPAGESIZE, 0, 10)
	sendMsg(app.volTrack, TBM_SETLINESIZE, 0, 10)
	// mute checkbox
	app.volMute = makeCtl(hwnd, "BUTTON", u16(L("ミュート (M)")), WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_AUTOCHECKBOX, 14, 82, 120, 20, 0)
	// close button
	makeCtl(hwnd, "BUTTON", u16(L("閉じる")), WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_DEFPUSHBUTTON, 208, 80, 80, 24, IDOK)
	syncVolWindow(true)
}

// snapVol rounds a trackbar position to 10% steps (the tick marks).
func snapVol(pos int) int {
	return clampInt(((pos+5)/10)*10, 0, 100)
}

// applyVolumeFromSlider applies a (snapped) slider value live: the game
// keeps running and the next pushed audio chunk uses the new volume.
func applyVolumeFromSlider(v int) {
	v = clampInt(v, 0, 100)
	app.cfg.Volume = v
	app.muted = false // choosing a volume unmutes, like the old radio menu
	setText(app.volLabel, fmt.Sprintf(L("音量: %d%%"), v))
	if app.volMute != 0 {
		sendMsg(app.volMute, BM_SETCHECK, BST_UNCHECKED, 0)
	}
	showOSD(fmt.Sprintf(L("音量 %d%%"), v))
}

// syncVolWindow refreshes the label / checkbox / trackbar from the current
// settings. setPos moves the thumb; pass false while the user is dragging
// so the thumb does not fight the drag.
func syncVolWindow(setPos bool) {
	if app.volWin == 0 {
		return
	}
	setText(app.volLabel, fmt.Sprintf(L("音量: %d%%"), app.cfg.Volume))
	if app.volMute != 0 {
		chk := uintptr(BST_UNCHECKED)
		if app.muted {
			chk = BST_CHECKED
		}
		sendMsg(app.volMute, BM_SETCHECK, chk, 0)
	}
	if setPos && app.volTrack != 0 {
		sendMsg(app.volTrack, TBM_SETPOS, 1, uintptr(app.cfg.Volume))
	}
}

func volWndProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	defer logPanic("volume window")
	switch msg {
	case WM_HSCROLL:
		if lp == app.volTrack {
			pos := int(sendMsg(app.volTrack, TBM_GETPOS, 0, 0))
			v := snapVol(pos)
			applyVolumeFromSlider(v)
			// on release / keyboard / page steps, snap the thumb to the tick.
			if code := loword(wp); code != TB_THUMBTRACK {
				sendMsg(app.volTrack, TBM_SETPOS, 1, uintptr(v))
			}
			return 0
		}
	case WM_COMMAND:
		id := loword(wp)
		code := hiword(wp)
		if lp == app.volMute && code == BN_CLICKED {
			checked := sendMsg(app.volMute, BM_GETCHECK, 0, 0) == BST_CHECKED
			app.muted = checked
			if app.muted {
				showOSD(L("ミュート"))
			} else {
				showOSD(L("ミュート解除"))
			}
			refreshMenuChecks()
			return 0
		}
		if id == IDOK {
			pDestroyWindow.Call(hwnd)
			return 0
		}
	case WM_CLOSE:
		pDestroyWindow.Call(hwnd)
		return 0
	case WM_DESTROY:
		if hwnd == app.volWin {
			app.volWin = 0
			app.volTrack = 0
			app.volLabel = 0
			app.volMute = 0
		}
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, uintptr(msg), wp, lp)
	return r
}
