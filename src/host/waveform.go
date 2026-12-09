//go:build windows

package main

import (
	"fmt"
	"syscall"
	"unsafe"
)

// APU waveform display, Stage 1 (2026-12-09): the mix output waveform
// (what is actually playing) in a modeless window like the audio log.
// リコ's decisions (2026-12-09 18:04 JST): Stage 1+2 both, Stage 1
// first; independent window like the audio log; initial time axis
// 100ms; fixed lane colours: mix white, background black, lane names
// always shown.
//
// OBSERVE ONLY. The window never calls emu_audio_read: that export
// is destructive (it consumes the core's audio ring), and calling it
// from here would steal samples from the sound the user hears.
// Instead, emulateFrame / emulateLinked copy the chunk they just
// took (and queued to waveOut) into the host-side ring, only while
// this window is open. The audio output path is untouched, and the
// sample stream is identical whether this window is open or not
// (verified by TestWaveRingPushDoesNotModifyInput plus the copy-only
// call sites).
//
// Threading: the producer (wavePush) and the consumer (waveRefresh /
// WM_PAINT) both run on the main/UI thread, so the ring needs no
// lock. Stage 2's core ring is different (apuTick vs host drain) and
// must be a fixed-capacity SPSC ring; see the design doc.
//
// Stage 2 (per-channel lanes CH1-CH4) is not built yet. This file is
// shaped for it: the lane table, the colour constants and the state
// text already cover the four channels, and the ring stays host-side
// so Stage 2's core ring can be added without touching Stage 1.

const (
	waveIDState = 100 + iota
	waveIDWave
	waveIDSpan
	waveIDStop
	waveIDClose
)

const (
	waveColorBG    = 0x000000 // background: black (リコ)
	waveColorMix   = 0xFFFFFF // mix lanes: white (リコ)
	waveColorCH1   = 0x0000FF // CH1: red (Stage 2; リコ)
	waveColorCH2   = 0x00FF00 // CH2: green (Stage 2; リコ)
	waveColorCH3   = 0xFF0000 // CH3: blue (Stage 2; リコ)
	waveColorCH4   = 0x00FFFF // CH4: yellow (Stage 2; リコ)
	waveColorZero  = 0x808080 // zero line: grey
	waveColorLabel = 0xFFFFFF // lane names: white
)

// waveLane is one displayed lane. Stage 1 has the two mix lanes;
// Stage 2 adds CH1-CH4 (colours already fixed by リコ).
type waveLane struct {
	name  string
	color uint32
	ch    int // 0 = mix L, 1 = mix R; Stage 2 uses 0-3 for CH1-CH4
}

var waveLanes = []waveLane{
	{"ミックス L", waveColorMix, 0},
	{"ミックス R", waveColorMix, 1},
}

type waveWin struct {
	hwnd, wave, state, combo uintptr
	btnStop, btnClose        uintptr
	font                     uintptr
	ring                     *waveRing
	spanIdx                  int  // index into waveSpans (default 2 = 100ms)
	frozen                   bool // Stop button: freeze the display
	frozenData               []int16
	stateText                string
	penWhite, penGray        uintptr
	memDC, memBmp            uintptr
	memW, memH               int
}

var wave waveWin
var waveOn bool // menu checkmark state; true while the window is open
var waveWinClassRegistered, waveAreaClassRegistered bool

func waveWindow() uintptr { return wave.hwnd }

// waveSet turns the waveform window on (opens it) or off (closes
// it). Called from the ROMデバッグ menu. Default is OFF; the state
// is not saved to config.ini (a debug display is session-only,
// like the PPU trace).
func waveSet(on bool) {
	if on == waveOn {
		return
	}
	if on {
		if app.core == nil {
			showOSD(L("波形表示: ROM を開いてください"))
			return
		}
		openWaveform()
		if wave.hwnd == 0 {
			return
		}
		waveOn = true
		logf("waveform window opened")
	} else {
		if wave.hwnd != 0 {
			pDestroyWindow.Call(wave.hwnd)
		}
		waveOn = false
		logf("waveform window closed")
	}
	refreshMenuChecks()
}

// wavePush copies one audio chunk into the waveform ring. Called
// from emulateFrame / emulateLinked right after app.audio.Push,
// only while the window is open. It only reads samples: the slice
// is the same one just queued to waveOut, and modifying it would
// change the sound. When the window is closed this is a no-op
// (zero cost).
func wavePush(samples []int16) {
	if !waveOn || len(samples) == 0 || wave.ring == nil {
		return
	}
	wave.ring.push(samples)
}

// waveInvalidate discards the history on a ROM / state load, so the
// old game's waveform does not linger into the new game. Called at
// the same sites as audioLogInvalidate.
func waveInvalidate() {
	if wave.ring != nil {
		wave.ring.clear()
	}
	wave.frozenData = nil
	if wave.frozen {
		wave.frozen = false
		if wave.btnStop != 0 {
			setText(wave.btnStop, L("停止(&S)"))
		}
	}
}

func registerWaveformClass() {
	if waveWinClassRegistered {
		return
	}
	hinst, _, _ := pGetModuleHandleW.Call(0)
	icon, _, _ := pLoadIconW.Call(0, 32512)
	cursor, _, _ := pLoadCursorW.Call(0, 32512)
	brush, _, _ := pGetStockObject.Call(16) // COLOR_BTNFACE+1
	wc := WNDCLASSEXW{
		CbSize:        uint32(unsafe.Sizeof(WNDCLASSEXW{})),
		Style:         3,
		LpfnWndProc:   syscall.NewCallback(waveWndProc),
		HInstance:     hinst,
		HIcon:         icon,
		HCursor:       cursor,
		HbrBackground: brush,
		LpszClassName: u16("MusashiGBWaveformWindow"),
		HIconSm:       icon,
	}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	waveWinClassRegistered = true
}

func registerWaveAreaClass() {
	if waveAreaClassRegistered {
		return
	}
	hinst, _, _ := pGetModuleHandleW.Call(0)
	cursor, _, _ := pLoadCursorW.Call(0, 32512)
	wc := WNDCLASSEXW{
		CbSize:        uint32(unsafe.Sizeof(WNDCLASSEXW{})),
		Style:         3,
		LpfnWndProc:   syscall.NewCallback(waveAreaWndProc),
		HInstance:     hinst,
		HCursor:       cursor,
		HbrBackground: 0, // painted black by hand; no stock brush
		LpszClassName: u16("MusashiGBWaveformArea"),
	}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	waveAreaClassRegistered = true
}

func waveMakeCtl(cls, text string, style uint32, x, y, w, h, id int) uintptr {
	hinst, _, _ := pGetModuleHandleW.Call(0)
	c, _, _ := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16(cls))),
		uintptr(unsafe.Pointer(u16(text))), uintptr(WS_CHILD|WS_VISIBLE|style),
		uintptr(x), uintptr(y), uintptr(w), uintptr(h), wave.hwnd, uintptr(id), hinst, 0)
	if c != 0 && wave.font != 0 {
		sendMsg(c, WM_SETFONT, wave.font, 1)
	}
	return c
}

// openWaveform shows the modeless waveform window (or brings it to
// front when it is already open). The menu item is only enabled
// while a ROM is loaded.
func openWaveform() {
	if app.core == nil {
		return
	}
	registerWaveformClass()
	registerWaveAreaClass()
	if wave.hwnd != 0 {
		pShowWindow.Call(wave.hwnd, SW_SHOW)
		pSetForegroundWindow.Call(wave.hwnd)
		return
	}
	if wave.ring == nil {
		wave.ring = newWaveRing(waveRingCapFrames)
	}
	wave.spanIdx = 2 // 100ms (リコ)
	wave.frozen = false
	wave.frozenData = nil
	wave.font, _, _ = pCreateFontW.Call(uintptr(uint32(0xFFFFFFF0)), 0, 0, 0, FW_NORMAL,
		0, 0, 0, SHIFTJIS_CHARSET, 0, 0, 0, FIXED_PITCH|FF_MODERN,
		uintptr(unsafe.Pointer(u16("MS Gothic"))))
	wave.penWhite, _, _ = pCreatePen.Call(PS_SOLID, 1, waveColorMix)
	wave.penGray, _, _ = pCreatePen.Call(PS_SOLID, 1, waveColorZero)
	hinst, _, _ := pGetModuleHandleW.Call(0)
	// Client 640x420: state view on top, wave area in the middle,
	// time-axis combo + Stop / Close buttons at the bottom.
	r := RECT{0, 0, 640, 420}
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
	hwnd, _, _ := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("MusashiGBWaveformWindow"))),
		uintptr(unsafe.Pointer(u16(L("波形表示 — MusashiGB")))),
		WS_CAPTION|WS_SYSMENU|WS_MINIMIZEBOX|WS_VISIBLE, uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		app.hwnd, 0, hinst, 0)
	if hwnd == 0 {
		return
	}
	wave.hwnd = hwnd
	wave.stateText = ""

	wave.state = waveMakeCtl("EDIT", "", ES_MULTILINE|ES_READONLY|WS_BORDER|ES_AUTOVSCROLL,
		8, 8, 624, 40, waveIDState)
	wave.wave = waveMakeCtl("MusashiGBWaveformArea", "", WS_BORDER,
		8, 56, 624, 304, waveIDWave)
	waveMakeCtl("STATIC", L("時間軸:"), SS_LEFT, 8, 366, 56, 24, 0)
	wave.combo = waveMakeCtl("COMBOBOX", "", CBS_DROPDOWNLIST|WS_VSCROLL,
		68, 362, 90, 24, waveIDSpan)
	for _, s := range waveSpans {
		sendMsg(wave.combo, CB_ADDSTRING, 0, uintptr(unsafe.Pointer(u16(s.label))))
	}
	sendMsg(wave.combo, CB_SETCURSEL, uintptr(wave.spanIdx), 0)
	wave.btnStop = waveMakeCtl("BUTTON", L("停止(&S)"), BS_PUSHBUTTON,
		176, 360, 100, 28, waveIDStop)
	wave.btnClose = waveMakeCtl("BUTTON", L("閉じる(&C)"), BS_PUSHBUTTON,
		532, 360, 100, 28, waveIDClose)
	waveRefreshForce()
}

// waveCleanup frees the window state on WM_DESTROY. Modeless: no
// PostQuitMessage. The ring is kept so reopening resumes the
// scrolling history instead of starting empty.
func waveCleanup() {
	// Delete the memory DC first: the bitmap and the font are
	// selected into it, and DeleteObject fails on a selected
	// object. Deleting the DC deselects them.
	if wave.memDC != 0 {
		pDeleteDC.Call(wave.memDC)
	}
	if wave.memBmp != 0 {
		pDeleteObject.Call(wave.memBmp)
	}
	if wave.font != 0 {
		pDeleteObject.Call(wave.font)
	}
	if wave.penWhite != 0 {
		pDeleteObject.Call(wave.penWhite)
	}
	if wave.penGray != 0 {
		pDeleteObject.Call(wave.penGray)
	}
	ring := wave.ring
	wave = waveWin{ring: ring, spanIdx: 2}
	waveOn = false
	refreshMenuChecks()
}

func waveWndProc(hwnd, msg, wp, lp uintptr) uintptr {
	defer logPanic("waveform window")
	switch msg {
	case WM_COMMAND:
		switch loword(wp) {
		case waveIDStop:
			waveToggleFreeze()
			return 0
		case waveIDClose:
			pDestroyWindow.Call(hwnd)
			return 0
		case waveIDSpan:
			if hiword(wp) == CBN_SELCHANGE {
				sel := int(sendMsg(wave.combo, CB_GETCURSEL, 0, 0))
				if sel >= 0 && sel < len(waveSpans) && sel != wave.spanIdx {
					wave.spanIdx = sel
					// A new time axis unfreezes: the frozen snapshot
					// was taken for the old span.
					if wave.frozen {
						wave.frozen = false
						wave.frozenData = nil
						setText(wave.btnStop, L("停止(&S)"))
					}
					if wave.wave != 0 {
						pInvalidateRect.Call(wave.wave, 0, 0)
					}
				}
				return 0
			}
		}
	case WM_CLOSE:
		pDestroyWindow.Call(hwnd)
		return 0
	case WM_DESTROY:
		waveCleanup()
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

func waveAreaWndProc(hwnd, msg, wp, lp uintptr) uintptr {
	defer logPanic("waveform area")
	switch msg {
	case WM_PAINT:
		var ps PAINTSTRUCT
		hdc, _, _ := pBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		wavePaint(hdc)
		pEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		return 0
	case WM_ERASEBKGND:
		return 1 // painted black by hand; no flicker fill
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

// waveToggleFreeze freezes the display on the current waveform (the
// game keeps running; only the display stops scrolling) or resumes
// it. Freezing snapshots the current span so the picture stays even
// if the ring keeps filling behind it.
func waveToggleFreeze() {
	if wave.frozen {
		wave.frozen = false
		wave.frozenData = nil
		setText(wave.btnStop, L("停止(&S)"))
		return
	}
	wave.frozen = true
	if wave.ring != nil {
		wave.frozenData = wave.ring.latest(waveSpanFrames(waveSpans[wave.spanIdx].ms))
	}
	setText(wave.btnStop, L("再開(&S)"))
}

// waveStateText builds the two-line state view: per-channel
// frequency / volume / length from the read-only emu_debug_apu
// export (the audio log's alogChan), then the time axis and the
// dropped-sample count. Channel OFF is shown explicitly: a silent
// channel must be visible as silent, not as a flat line.
func waveStateText() string {
	var sb string
	nr52 := alogReadNR(0xFF26)
	for ch := 0; ch < 4; ch++ {
		if ch > 0 {
			sb += "  "
		}
		if nr52&(1<<uint(ch)) == 0 {
			sb += fmt.Sprintf("CH%d OFF", ch+1)
			continue
		}
		snap := alogChan(ch)
		freq := int(snap & 0x7FF)
		length := int((snap >> 16) & 0x1FF)
		vol := int((snap >> 12) & 0xF)
		if ch == 2 {
			vc := int((snap >> 26) & 3)
			volStr := []string{"OFF ", "100%", " 50%", " 25%"}[vc]
			sb += fmt.Sprintf("CH%d %5dHz 音量%s 長さ%3d", ch+1, alogFreqHz(freq), volStr, length)
		} else if ch == 3 {
			nr43 := alogReadNR(0xFF22)
			width := "15bit"
			if nr43&0x08 != 0 {
				width = "7bit "
			}
			sb += fmt.Sprintf("CH4 NR43 %02X %s 音量%2d 長さ%3d", nr43, width, vol, length)
		} else {
			sb += fmt.Sprintf("CH%d %5dHz 音量%2d 長さ%3d", ch+1, alogFreqHz(freq), vol, length)
		}
	}
	dropped := uint64(0)
	if wave.ring != nil {
		dropped = wave.ring.droppedCount()
	}
	sb += fmt.Sprintf("\r\n時間軸 %s  破棄 %d サンプル", waveSpans[wave.spanIdx].label, dropped)
	return sb
}

// wavePaint draws the wave area into hdc with a double buffer
// (memory DC + BitBlt) so the 60fps refresh does not flicker.
// Newest samples are at the right; the picture scrolls right to
// left. Each column shows the min/max of its samples, so a square
// wave's corners survive decimation.
func wavePaint(hdc uintptr) {
	if wave.wave == 0 {
		return
	}
	var rc RECT
	pGetClientRect.Call(wave.wave, uintptr(unsafe.Pointer(&rc)))
	w, h := int(rc.Right-rc.Left), int(rc.Bottom-rc.Top)
	if w <= 0 || h <= 0 {
		return
	}
	// Double buffer, recreated when the area size changes.
	// Delete the DC first: the bitmap and the font are selected
	// into it, and DeleteObject fails on a selected object.
	if wave.memDC == 0 || wave.memBmp == 0 || wave.memW != w || wave.memH != h {
		if wave.memDC != 0 {
			pDeleteDC.Call(wave.memDC)
			wave.memDC = 0
		}
		if wave.memBmp != 0 {
			pDeleteObject.Call(wave.memBmp)
			wave.memBmp = 0
		}
		dc, _, _ := pCreateCompatibleDC.Call(hdc)
		if dc == 0 {
			return
		}
		bmp, _, _ := pCreateCompatibleBitmap.Call(hdc, uintptr(w), uintptr(h))
		if bmp == 0 {
			pDeleteDC.Call(dc)
			return
		}
		pSelectObject.Call(dc, bmp)
		wave.memDC, wave.memBmp, wave.memW, wave.memH = dc, bmp, w, h
	}
	mdc := wave.memDC
	pPatBlt.Call(mdc, 0, 0, uintptr(w), uintptr(h), BLACKNESS)

	span := waveSpanFrames(waveSpans[wave.spanIdx].ms)
	var frames []int16
	if wave.frozen {
		frames = wave.frozenData
	} else if wave.ring != nil {
		frames = wave.ring.latest(span)
	}
	laneH := h / len(waveLanes)
	oldPen, _, _ := pSelectObject.Call(mdc, wave.penGray)
	for i := range waveLanes {
		mid := int32(i*laneH + laneH/2)
		pMoveToEx.Call(mdc, 0, uintptr(mid), 0)
		pLineTo.Call(mdc, uintptr(w), uintptr(mid))
	}
	pSelectObject.Call(mdc, wave.penWhite)
	// Lane names, always shown (colour alone must not be the only
	// cue — リコ). Drawn before the waveform so the trace can pass
	// under the text.
	pSetBkMode.Call(mdc, TRANSPARENT)
	pSetTextColor.Call(mdc, waveColorLabel)
	if wave.font != 0 {
		pSelectObject.Call(mdc, wave.font)
	}
	for i, lane := range waveLanes {
		pTextOutW.Call(mdc, 4, uintptr(i*laneH+4), uintptr(unsafe.Pointer(u16(lane.name))), uintptr(len([]rune(lane.name))))
		cols := waveDecimate(frames, lane.ch, w)
		half := float64(laneH/2 - 6)
		mid := float64(i*laneH + laneH/2)
		for x, c := range cols {
			yMax := int32(mid - float64(c.max)/32768*half)
			yMin := int32(mid - float64(c.min)/32768*half)
			if yMax == yMin {
				// A flat column is one pixel: draw a 1px dash.
				pMoveToEx.Call(mdc, uintptr(x), uintptr(yMax), 0)
				pLineTo.Call(mdc, uintptr(x+1), uintptr(yMax))
			} else {
				pMoveToEx.Call(mdc, uintptr(x), uintptr(yMin), 0)
				pLineTo.Call(mdc, uintptr(x), uintptr(yMax))
			}
		}
	}
	pSelectObject.Call(mdc, oldPen)
	pBitBlt.Call(hdc, 0, 0, uintptr(w), uintptr(h), mdc, 0, 0, SRCCOPY)
}

// waveRefresh updates the live display (called once per main-loop
// iteration while the window is open, next to audioLogRefresh).
// While paused no new samples arrive, so the picture naturally
// stops; the state text still refreshes.
func waveRefresh() {
	if wave.hwnd == 0 {
		return
	}
	text := waveStateText()
	if text != wave.stateText {
		wave.stateText = text
		if wave.state != 0 {
			setText(wave.state, text)
		}
	}
	if !wave.frozen && wave.wave != 0 {
		pInvalidateRect.Call(wave.wave, 0, 0)
	}
}

func waveRefreshForce() {
	if wave.hwnd == 0 {
		return
	}
	wave.stateText = ""
	waveRefresh()
}

// waveShutdown closes the window at exit so the menu checkmark and
// GDI objects are released. Called from main() next to
// ppuTraceShutdown().
func waveShutdown() {
	if waveOn {
		waveSet(false)
	}
}
