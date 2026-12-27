package main

import (
	"fmt"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// The meter window lives on its own OS thread. The main thread is stuck
// inside LoadLibrary while a DLL is read, so a window made there could
// not move. The window is made (hidden) before the first DLL is opened:
// making one can itself load system DLLs, which would wait for ours.

var (
	pMeterGetMessageW  = user32.NewProc("GetMessageW")
	pMeterPostMessageW = user32.NewProc("PostMessageW")
	pMeterMetrics      = user32.NewProc("GetSystemMetrics")
	pMeterDrawTextW    = user32.NewProc("DrawTextW")
	pMeterDrawIconEx   = user32.NewProc("DrawIconEx")
	pMeterLoadImageW   = user32.NewProc("LoadImageW")
	pMeterCompatDC     = gdi32.NewProc("CreateCompatibleDC")
	pMeterCompatBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	pMeterBitBlt       = gdi32.NewProc("BitBlt")
	pMeterDeleteDC     = gdi32.NewProc("DeleteDC")
)

const (
	meterClass   = "MusashiGBStartupMeter"
	meterW       = 400 // at 96 dpi
	meterH       = 164
	meterMsgQuit = 0x8001 // WM_APP + 1
)

type startupMeter struct {
	mu        sync.Mutex
	total     int
	started   int // files begun, the current one included
	file      string
	stepBegan time.Time

	began  time.Time
	hwnd   uintptr
	ready  chan struct{}
	closed chan struct{}

	// meter thread only
	shown                bool
	dpi                  int
	icon                 uintptr
	big, mid, small      uintptr
	bg, cell, fill, line uintptr
}

// meterNow is the running meter, nil before and after the plugin scan.
// Set and cleared on the main thread; the window procedure reads the
// pointer it was started with (meterPaint).
var meterNow *startupMeter
var meterPaint *startupMeter

// startupMeterBegin starts the meter for the files in dir. No files, or
// no window, means no meter: the start goes on as before.
func startupMeterBegin(dir string) {
	n := len(dllFilesInDir(dir, ""))
	if n == 0 {
		return
	}
	m := &startupMeter{total: n, began: time.Now(), ready: make(chan struct{}), closed: make(chan struct{})}
	meterPaint = m
	go m.thread()
	select {
	case <-m.ready:
	case <-time.After(time.Second):
	}
	meterNow = m
}

// startupMeterStep tells the meter that this file is opened next.
func startupMeterStep(path string) {
	m := meterNow
	if m == nil {
		return
	}
	m.mu.Lock()
	m.started++
	m.file = path
	m.stepBegan = time.Now()
	m.mu.Unlock()
}

// startupMeterEnd closes the meter. Called once the main window is up.
func startupMeterEnd() {
	m := meterNow
	if m == nil {
		return
	}
	meterNow = nil
	select {
	case <-m.ready:
	case <-time.After(time.Second):
		return
	}
	if m.hwnd != 0 {
		pMeterPostMessageW.Call(m.hwnd, meterMsgQuit, 0, 0)
	}
	select {
	case <-m.closed:
	case <-time.After(time.Second):
	}
	logf("startup: %d plugin files, %d ms", m.total, time.Since(m.began).Milliseconds())
}

func (m *startupMeter) px(v int) int { return v * m.dpi / 96 }

func (m *startupMeter) thread() {
	runtime.LockOSThread() // never unlocked: the thread ends with the window
	defer close(m.closed)
	defer logPanic("startup meter")
	hinst, _, _ := pGetModuleHandleW.Call(0)
	hdc, _, _ := pGetDC.Call(0)
	d, _, _ := pGetDeviceCaps.Call(hdc, LOGPIXELSX)
	pReleaseDC.Call(0, hdc)
	if m.dpi = int(d); m.dpi < 96 {
		m.dpi = 96
	}
	registerClass(meterClass, syscall.NewCallback(meterProc), 0, 0)
	m.icon, _, _ = pMeterLoadImageW.Call(hinst, 1, 1, uintptr(m.px(56)), uintptr(m.px(56)), 0)
	font := func(size, weight int) uintptr {
		f, _, _ := pCreateFontW.Call(uintptr(uint32(int32(-m.px(size)))), 0, 0, 0, uintptr(weight), 0, 0, 0, 128, 0, 0, 5, 0,
			uintptr(unsafe.Pointer(u16("Meiryo UI"))))
		return f
	}
	m.big, m.mid, m.small = font(17, 700), font(14, 400), font(12, 400)
	brush := func(c uintptr) uintptr { b, _, _ := pCreateSolidBrush.Call(c); return b }
	m.bg, m.cell, m.fill, m.line = brush(0xFFFFFF), brush(0xE2E2E2), brush(0x1775BA), brush(0x9A9A9A) // BGR
	defer func() {
		for _, o := range []uintptr{m.big, m.mid, m.small, m.bg, m.cell, m.fill, m.line} {
			pDeleteObject.Call(o)
		}
	}()
	sw, _, _ := pMeterMetrics.Call(0)
	sh, _, _ := pMeterMetrics.Call(1)
	w, h := m.px(meterW), m.px(meterH)
	// TOPMOST | TOOLWINDOW | NOACTIVATE: seen, never takes the keyboard
	m.hwnd, _, _ = pCreateWindowExW.Call(0x08000088, uintptr(unsafe.Pointer(u16(meterClass))),
		uintptr(unsafe.Pointer(u16(appName))), WS_POPUP,
		uintptr((int(sw)-w)/2), uintptr((int(sh)-h)/2), uintptr(w), uintptr(h), 0, 0, hinst, 0)
	close(m.ready)
	if m.hwnd == 0 {
		return
	}
	pSetTimer.Call(m.hwnd, 1, 33, 0)
	var msg MSG
	for {
		r, _, _ := pMeterGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

func meterProc(hwnd, msg, wp, lp uintptr) uintptr {
	m := meterPaint
	switch msg {
	case 0x0014: // WM_ERASEBKGND: everything is painted in WM_PAINT
		return 1
	case 0x0010: // WM_CLOSE (Alt+F4): it closes by itself
		return 0
	case 0x0113: // WM_TIMER
		if !m.shown && time.Since(m.began) >= startupMeterDelay {
			m.shown = true
			pShowWindow.Call(hwnd, 8) // SW_SHOWNA
		}
		if m.shown {
			pInvalidateRect.Call(hwnd, 0, 0)
		}
		return 0
	case meterMsgQuit:
		pKillTimer.Call(hwnd, 1)
		pDestroyWindow.Call(hwnd)
		return 0
	case 0x0002: // WM_DESTROY
		pPostQuitMessage.Call(0)
		return 0
	case 0x000F: // WM_PAINT
		var ps PAINTSTRUCT
		hdc, _, _ := pBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		w, h := m.px(meterW), m.px(meterH)
		mem, _, _ := pMeterCompatDC.Call(hdc)
		bmp, _, _ := pMeterCompatBitmap.Call(hdc, uintptr(w), uintptr(h))
		old, _, _ := pSelectObject.Call(mem, bmp)
		m.draw(mem, w, h)
		pMeterBitBlt.Call(hdc, 0, 0, uintptr(w), uintptr(h), mem, 0, 0, 0x00CC0020)
		pSelectObject.Call(mem, old)
		pDeleteObject.Call(bmp)
		pMeterDeleteDC.Call(mem)
		pEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

func (m *startupMeter) draw(dc uintptr, w, h int) {
	m.mu.Lock()
	started, total, file, began := m.started, m.total, m.file, m.stepBegan
	m.mu.Unlock()
	rect := func(x, y, r, b int, br uintptr) {
		rc := RECT{int32(x), int32(y), int32(r), int32(b)}
		pFillRect.Call(dc, uintptr(unsafe.Pointer(&rc)), br)
	}
	text := func(s string, x, y, r, b int, font, color, flags uintptr) {
		pSelectObject.Call(dc, font)
		pSetTextColor.Call(dc, color)
		rc := RECT{int32(x), int32(y), int32(r), int32(b)}
		pMeterDrawTextW.Call(dc, uintptr(unsafe.Pointer(u16(s))), ^uintptr(0), uintptr(unsafe.Pointer(&rc)), flags|0x800) // DT_NOPREFIX
	}
	p := m.px
	rect(0, 0, w, h, m.line)
	rect(1, 1, w-1, h-1, m.bg)
	pSetBkMode.Call(dc, 1)
	pMeterDrawIconEx.Call(dc, uintptr(p(16)), uintptr(p(14)), m.icon, uintptr(p(56)), uintptr(p(56)), 0, 0, 3)
	const black, gray = 0x222222, 0x5E5E5E
	text(L("ムサシ、したく中…"), p(86), p(18), w-p(14), p(42), m.big, black, 0x20)
	if started > total {
		started = total
	}
	if started > 0 {
		text(fmt.Sprintf(L("プラグイン %d / %d"), started, total), p(86), p(44), w-p(14), p(66), m.mid, gray, 0x20)
	}

	cells, full := startupMeterCells(started-1, total)
	x0, x1, gap := p(16), w-p(16), p(4)
	for i := 0; i < cells; i++ {
		a := x0 + (x1-x0+gap)*i/cells
		b := x0 + (x1-x0+gap)*(i+1)/cells - gap
		br := m.cell
		if i < full {
			br = m.fill
		}
		rect(a, p(80), b, p(90), br)
		if i == full { // the one being read: a piece keeps moving through it
			l := (b - a) * 35 / 100
			at := a - l + (b-a+l)*int(time.Since(m.began).Milliseconds()%1100)/1100
			rect(max(a, at), p(80), min(b, at+l), p(90), m.fill)
		}
	}
	if file == "" {
		return
	}
	text(L(startupMeterKind(file))+"  "+filepath.Base(file), x0, p(98), x1, p(118), m.mid, black, 0x8020) // DT_END_ELLIPSIS
	if time.Since(began) >= startupMeterSlow {
		text(L("初めて使うファイルは、数秒かかることがあります。\nそのままお待ちください。"), x0, p(120), x1, h-p(4), m.small, gray, 0x10)
	}
}
