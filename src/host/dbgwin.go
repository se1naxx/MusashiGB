//go:build windows

package main

import (
	"fmt"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// GUI live debugger (UI Phase 4): a modeless window, like the volume
// slider and ROM picker.
//
// The game keeps running while the window is open; the main loop calls
// dbgRefresh() once per iteration, which updates the live display (PC,
// registers, disassembly, memory view). The emulation is only frozen
// when the game is paused (menu 一時停止, or the debugger's own
// 一時停止/再開 button, which shares the same app.paused state).
// Step / Frame / Run first pause the game, then step the frozen
// state; the game stays paused afterwards so the user can keep
// stepping.
//
// Breakpoints and watchpoints are core-side (UI Phase 8): the host
// syncs its BP/WP lists into the core's tables (dbgSyncCore), the
// core checks them inside step()/rd()/wr(), and the stop reason comes
// back through DebugStop(). A breakpoint stops BEFORE the instruction
// at its address; a watchpoint stops AFTER the instruction that
// read/wrote its address. The 64-T-cycle slice-polling path
// (emulateFrameDbg) was retired in Phase 8: the core is the single
// path now, so there is no "which path stopped it" ambiguity.
// Resuming from a breakpoint first steps one instruction past it
// (emu_debug_step, gb-from-scratch dbg_continue semantics), or the
// same BP would re-trigger without moving.
//
// The memory view reads through DebugReadRaw() (the dedicated raw
// backing-array contract from Phase 3), so VRAM/OAM show their real
// contents even in PPU mode 3. While paused, the "before" snapshot is
// frozen and bytes that differ from it are drawn red; while live the
// snapshot tracks the visible rows, so nothing is ever stale-red.

const dbgLines = 16
const dbgMaxBP = 16
const dbgMaxWP = 8

const (
	dbgIDList = 100 + iota
	dbgIDRegs
	dbgIDAddr
	dbgIDJump
	dbgIDStep
	dbgIDFrame
	dbgIDRun
	dbgIDBP
	dbgIDClose
	dbgIDPause
	dbgIDMemList
	dbgIDMemRegion
	dbgIDWPKIND
	dbgIDWP
	dbgIDWPToggle
	dbgIDWPClearAll
	dbgIDBPList
	dbgIDBPDel
	dbgIDBPClearAll
)

// dbgWP is one host-side watchpoint entry. kind bit0 = read, bit1 =
// write. enabled=false keeps the entry (and its kind) in the list
// but removes it from the core, so it never fires -- the UI-side
// toggle 作者 asked for, so a noisy I/O register (LY, STAT, ...) can
// be silenced without losing the entry.
type dbgWP struct {
	addr    uint16
	kind    int
	enabled bool
}

type dbgRegion struct {
	name string
	base uint16
	len  uint16
}

var dbgRegions = [4]dbgRegion{
	{"WRAM  C000-DFFF", 0xC000, 0x2000},
	{"VRAM  8000-9FFF", 0x8000, 0x2000},
	{"OAM   FE00-FE9F", 0xFE00, 0x00A0},
	{"HRAM  FF80-FFFE", 0xFF80, 0x007F},
}

type debugger struct {
	hwnd, list, regs, addrBox                                     uintptr
	btnStep, btnFrame, btnRun, btnBP, btnPause, btnClose, btnJump uintptr
	wpKind, btnWP, btnWPToggle, btnWPClearAll, wpStatus           uintptr
	memList, memRegion                                            uintptr
	bpList, btnBPDel, btnBPClearAll                               uintptr
	font                                                          uintptr

	view     uint16
	viewAddr [dbgLines]uint16
	bps      []uint16
	wps      []dbgWP

	// Last core stop: 0 = none, 1 = breakpoint, 2 = watchpoint read,
	// 3 = watchpoint write; stopAddr is the stop address.
	stopReason     int
	stopAddr       uint16
	shownPCLine    int
	shownBPCount   int
	pauseBtnPaused bool
	// fix7: resume tracking for the instant re-stop hint. Set when
	// the game resumes while the debugger is open; a core stop on
	// the very next frame logs a hint that a still-armed BP/WP is
	// the reason (a per-frame watchpoint looks exactly like
	// "resume does nothing").
	lastResumeFrame uint64
	resumeArmed     bool
	linkDisabled    bool
	regsText        string
	bpListText      string
	wpStatusText    string

	// Memory view: a custom child window that paints its own hex rows
	// in WM_PAINT (owner-drawing a listbox would need a uintptr ->
	// *DRAWITEMSTRUCT conversion, which go vet flags). Scroll position
	// and selection live in the debugger struct.
	memTop int
	memSel int

	memRegionIdx int
	memBase      uint16
	memLen       uint16
	memSnap      []byte
}

// The single live debugger window (zero value = closed). Breakpoints
// survive close/reopen (and ROM reloads, like gb-from-scratch).
var dbg debugger

var dbgWinClassRegistered bool

func boolToUintptr(b bool) uintptr {
	if b {
		return 1
	}
	return 0
}

func dbgWindow() uintptr { return dbg.hwnd }

// dbgCore helpers: all nil-safe, so the window never crashes when no
// ROM is loaded.
func dbgPC() uint16 {
	if app.core == nil {
		return 0
	}
	return app.core.DebugPC()
}

func dbgReadCode(a uint16) byte {
	if app.core == nil {
		return 0xFF
	}
	return app.core.DebugRead(a)
}

func dbgReadMem(a uint16) byte {
	if app.core == nil {
		return 0xFF
	}
	return app.core.DebugReadRaw(a)
}

// dbgSyncCore pushes the host's BP/WP lists into the core's tables
// (UI Phase 8). The core tables are only populated while the
// debugger window is open and link play is off; otherwise they are
// left empty, so a stop in the core cannot fire while the debugger
// is closed, and cannot desync the two linked cores during link
// play. Called after every BP/WP change, on window open/close, and
// on link start/stop. The core tables are a mirror of the host
// lists (the host is the only writer), so clearing every address the
// host knows about guarantees the core tables are empty -- except
// for addresses that were just removed from a list: the removal
// paths (dbgToggleBP/dbgToggleWP) clear the removed address from
// the core explicitly BEFORE dropping it from the host list, because
// once it leaves the list this sync can no longer see it. (Before
// that fix, removing a breakpoint left it armed in the core's
// static tables -- emu_reset never wipes them -- so every resume
// instantly re-paused on the "removed" breakpoint and P/R looked
// dead. See tests/debugger_resume_fix.md.)
func dbgSyncCore() {
	if app.core == nil {
		return
	}
	for _, b := range dbg.bps {
		app.core.DebugBPClear(b)
	}
	for _, w := range dbg.wps {
		app.core.DebugWPClear(w.addr)
	}
	if dbg.hwnd == 0 || app.p2 != nil {
		return
	}
	for _, b := range dbg.bps {
		app.core.DebugBPSet(b)
	}
	for _, w := range dbg.wps {
		if w.enabled {
			app.core.DebugWPSet(w.addr, w.kind)
		}
	}
}

// dbgStepPastBP executes one instruction past a breakpoint the PC is
// sitting on (if any), so Run/Frame can proceed without immediately
// re-triggering the same breakpoint. This mirrors gb-from-scratch's
// dbg_continue: continuing from a breakpoint first steps past it.
// A watchpoint stop needs no step-past (the faulting instruction
// already executed), but stepping past is still correct when the PC
// happens to sit on a BP as well.
// Returns the stop reported by the step (0 = clean): if the stepped
// instruction hits a watchpoint (or another breakpoint), the caller
// must record it and stay paused instead of resuming.
func dbgStepPastBP() int {
	if app.core == nil || !dbgIsBP(dbgPC()) {
		return 0
	}
	return app.core.DebugStep()
}

func dbgIsBP(pc uint16) bool {
	for _, b := range dbg.bps {
		if b == pc {
			return true
		}
	}
	return false
}

// dbgClearStop clears the recorded stop reason.
func dbgClearStop() {
	dbg.stopReason = 0
	dbg.stopAddr = 0
}

// dbgOnStop records a core BP/WP stop. stop packs
// (reason | addr<<8): 1 = breakpoint, 2 = watchpoint read,
// 3 = watchpoint write. The stop is also written to the log, one
// line with the reason and address, so a later read of the log
// shows why the game stopped. A watchpoint stop logs one richer
// line: the value at the address, the PC, the LY, and the frame,
// so a PPU investigation (e.g. which line a SCX/SCY write landed
// on) can be done from the log alone.
func dbgOnStop(stop int) {
	dbg.stopReason = stop & 0xFF
	dbg.stopAddr = uint16(stop >> 8)
	dbg.view = dbgPC()
	switch dbg.stopReason {
	case 1:
		logf("%s%s $%04X", L("停止: "), L("ブレークポイント"), dbg.stopAddr)
	case 2, 3:
		// The access already completed, so the value at the
		// address is the value that was read/written (for
		// $FF42/$FF43 the delayed DMG landing has finished by
		// the time the instruction ends). LY is read at the
		// same moment: the line the access landed on.
		var val byte
		var ly int
		if app.core != nil {
			val = app.core.DebugRead(dbg.stopAddr)
			ly = int(app.core.DebugRead(0xFF44))
		}
		logf("%s", dbgWPLogLine(dbg.stopReason, dbg.stopAddr, val, dbgPC(), ly, app.totalFrame))
	}
	// fix7: if the game stopped on the very next frame after a
	// resume, say so in the log. A still-armed per-frame
	// watchpoint (e.g. $FF42, written every VBlank) re-stops at
	// once, which looks exactly like "resume does nothing" --
	// the 2026-12-08 report. The hint fires once per resume.
	if dbgInstantRestop(app.totalFrame) {
		logf("%s", L("再開直後に停止しました。ウォッチポイント／ブレークポイントがまだ有効です"))
	}
}

// dbgInstantRestop reports whether a core stop happened on the very
// next frame after a resume (fix7): the resume was armed by
// setPaused(false) while the debugger was open, and the stop landed
// within one frame of it. Consumes the armed state, so the hint
// fires once per resume. Pure except for the dbg globals, so it is
// unit-testable.
func dbgInstantRestop(frame uint64) bool {
	if !dbg.resumeArmed {
		return false
	}
	dbg.resumeArmed = false
	return frame-dbg.lastResumeFrame <= 1
}

// dbgWPLogLine builds the one-line log text for a watchpoint stop:
// address, read/write, the value at the address, PC, LY, and frame.
func dbgWPLogLine(reason int, addr uint16, val byte, pc uint16, ly int, frame uint64) string {
	kind := L("読み取り")
	if reason == 3 {
		kind = L("書き込み")
	}
	return fmt.Sprintf("%s%s $%04X %s %s $%02X PC $%04X LY %d frame %d",
		L("停止: "), L("ウォッチポイント"), addr, kind, L("値"), val, pc, ly, frame)
}

func registerDbgClass() {
	if dbgWinClassRegistered {
		return
	}
	hinst, _, _ := pGetModuleHandleW.Call(0)
	icon, _, _ := pLoadIconW.Call(0, 32512)
	cursor, _, _ := pLoadCursorW.Call(0, 32512)
	brush, _, _ := pGetStockObject.Call(16) // COLOR_BTNFACE+1
	wc := WNDCLASSEXW{
		CbSize:        uint32(unsafe.Sizeof(WNDCLASSEXW{})),
		Style:         3,
		LpfnWndProc:   syscall.NewCallback(dbgWndProc),
		HInstance:     hinst,
		HIcon:         icon,
		HCursor:       cursor,
		HbrBackground: brush,
		LpszClassName: u16("MusashiGBDbgWindow"),
		HIconSm:       icon,
	}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	// Memory view: a plain custom window (own WM_PAINT + scrollbar).
	winBrush, _, _ := pGetSysColor.Call(COLOR_WINDOW)
	winBg, _, _ := pCreateSolidBrush.Call(winBrush)
	mwc := WNDCLASSEXW{
		CbSize:        uint32(unsafe.Sizeof(WNDCLASSEXW{})),
		Style:         3,
		LpfnWndProc:   syscall.NewCallback(dbgMemWndProc),
		HInstance:     hinst,
		HIcon:         0,
		HCursor:       cursor,
		HbrBackground: winBg,
		LpszClassName: u16("MusashiGBDbgMemView"),
		HIconSm:       0,
	}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&mwc)))
	dbgWinClassRegistered = true
}

func dbgMakeCtl(cls, text string, style uint32, x, y, w, h, id int) uintptr {
	hinst, _, _ := pGetModuleHandleW.Call(0)
	c, _, _ := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16(cls))),
		uintptr(unsafe.Pointer(u16(text))), uintptr(WS_CHILD|WS_VISIBLE|style),
		uintptr(x), uintptr(y), uintptr(w), uintptr(h), dbg.hwnd, uintptr(id), hinst, 0)
	if c != 0 && dbg.font != 0 {
		sendMsg(c, WM_SETFONT, dbg.font, 1)
	}
	return c
}

// openDebugger shows the modeless debugger window (or brings it to
// front when it is already open). The menu item is only enabled while
// a ROM is loaded.
func openDebugger() {
	if app.core == nil {
		return
	}
	registerDbgClass()
	if dbg.hwnd != 0 {
		pShowWindow.Call(dbg.hwnd, SW_SHOW)
		pSetForegroundWindow.Call(dbg.hwnd)
		return
	}
	// Fixed-width font for the disassembly / hex columns.
	dbg.font, _, _ = pCreateFontW.Call(uintptr(uint32(0xFFFFFFF0)), 0, 0, 0, FW_NORMAL,
		0, 0, 0, SHIFTJIS_CHARSET, 0, 0, 0, FIXED_PITCH|FF_MODERN,
		uintptr(unsafe.Pointer(u16("MS Gothic"))))
	hinst, _, _ := pGetModuleHandleW.Call(0)
	// Client 700x684: disassembly + registers on top, memory view
	// (region dropdown + hex list) in the middle, the breakpoint
	// list row, two watchpoint rows, then the buttons at the
	// bottom.
	r := RECT{0, 0, 700, 684}
	pAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(&r)), WS_CAPTION|WS_SYSMENU|WS_MINIMIZEBOX, 0, 0)
	w, h := int(r.Right-r.Left), int(r.Bottom-r.Top)
	// Centre on the main window.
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
	hwnd, _, _ := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16("MusashiGBDbgWindow"))),
		uintptr(unsafe.Pointer(u16(L("ROMデバッグ — MusashiGB")))),
		WS_CAPTION|WS_SYSMENU|WS_MINIMIZEBOX|WS_VISIBLE, uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		app.hwnd, 0, hinst, 0)
	if hwnd == 0 {
		return
	}
	dbg.hwnd = hwnd
	dbg.view = dbgPC()
	dbg.memSel = -1
	dbg.shownPCLine = -1
	dbg.shownBPCount = -1
	dbg.regsText = ""
	dbgClearStop()

	dbg.list = dbgMakeCtl("LISTBOX", "", LBS_NOTIFY|WS_VSCROLL|WS_BORDER,
		8, 8, 380, 260, dbgIDList)
	dbg.regs = dbgMakeCtl("EDIT", "", ES_MULTILINE|ES_READONLY|WS_BORDER|ES_AUTOVSCROLL,
		396, 8, 296, 260, dbgIDRegs)
	dbgMakeCtl("STATIC", L("メモリ:"), SS_LEFT, 8, 276, 56, 24, 0)
	dbg.memRegion = dbgMakeCtl("COMBOBOX", "", CBS_DROPDOWNLIST|WS_VSCROLL|WS_BORDER,
		68, 276, 150, 120, dbgIDMemRegion)
	for _, rg := range dbgRegions {
		sendMsg(dbg.memRegion, CB_ADDSTRING, 0, uintptr(unsafe.Pointer(u16(rg.name))))
	}
	dbgMakeCtl("STATIC", L("赤＝一時停止前から変わったバイト"), SS_LEFT, 226, 276, 466, 24, 0)
	dbg.memList = dbgMakeCtl("MusashiGBDbgMemView", "",
		WS_VSCROLL|WS_BORDER,
		8, 304, 684, 220, dbgIDMemList)
	// Breakpoint list (improvement 4): shows the current BPs so the
	// toggle button is no longer the only state, with per-entry
	// delete (button, or double-click a line) and clear-all.
	dbgMakeCtl("STATIC", L("BP一覧:"), SS_LEFT, 8, 530, 56, 24, 0)
	dbg.bpList = dbgMakeCtl("LISTBOX", "", LBS_NOTIFY|WS_VSCROLL|WS_BORDER,
		64, 530, 412, 48, dbgIDBPList)
	dbg.btnBPDel = dbgMakeCtl("BUTTON", L("削除(&D)"), BS_PUSHBUTTON,
		484, 530, 80, 24, dbgIDBPDel)
	dbg.btnBPClearAll = dbgMakeCtl("BUTTON", L("BP全部消す(&A)"), BS_PUSHBUTTON,
		572, 530, 120, 24, dbgIDBPClearAll)
	// Watchpoint area (0.8.7 fix12): two rows, packed side by
	// side and filling the width, so there is no empty gap on the
	// right (fix11's three rows left each row half empty). Widths
	// fit the English labels too: the read/write combo shows
	// "read/write" and "Clear all WPs (&U)" fits its button.
	// (0.8.7 fix13): the ウォッチポイント button was 152 wide for
	// a 147px Japanese label, leaving only 2-3px margins while its
	// neighbours have 6px or more, so the text looked cramped and
	// off-centre. It is now 164 wide (about 8px margins each side);
	// the 12px came from the address box (110 -> 98, still ample
	// for a 4-hex-digit address) and the row was re-packed with the
	// same 8px gaps. Height/y are unchanged: the text sits 1px
	// above the frame centre on every row-1 button alike (standard
	// Win32 font rendering, measured on the screenshot), so moving
	// only this button would misalign its frame instead.
	// Row 1: address + jump + kind + add + clear-all. Row 2:
	// enable/disable + the current WP list (full width).
	// The address box is shared with ジャンプ (dbgJump's parsing
	// is reused for WP input).
	dbg.addrBox = dbgMakeCtl("EDIT", "", ES_AUTOHSCROLL|WS_BORDER,
		8, 584, 98, 24, dbgIDAddr)
	dbg.btnJump = dbgMakeCtl("BUTTON", L("ジャンプ(&J)"), BS_PUSHBUTTON,
		114, 584, 96, 24, dbgIDJump)
	dbg.wpKind = dbgMakeCtl("COMBOBOX", "", CBS_DROPDOWNLIST|WS_VSCROLL|WS_BORDER,
		218, 584, 128, 100, dbgIDWPKIND)
	for _, k := range []string{L("読み取り"), L("書き込み"), L("読み書き")} {
		sendMsg(dbg.wpKind, CB_ADDSTRING, 0, uintptr(unsafe.Pointer(u16(k))))
	}
	sendMsg(dbg.wpKind, CB_SETCURSEL, 2, 0) // default: read+write
	dbg.btnWP = dbgMakeCtl("BUTTON", L("ウォッチポイント(&W)"), BS_PUSHBUTTON,
		354, 584, 164, 24, dbgIDWP)
	dbg.btnWPClearAll = dbgMakeCtl("BUTTON", L("WP全部消す(&U)"), BS_PUSHBUTTON,
		526, 584, 166, 24, dbgIDWPClearAll)
	dbg.btnWPToggle = dbgMakeCtl("BUTTON", L("WP有効/無効(&T)"), BS_PUSHBUTTON,
		8, 616, 116, 24, dbgIDWPToggle)
	dbg.wpStatus = dbgMakeCtl("STATIC", "", SS_LEFT,
		132, 620, 560, 16, 0)
	dbg.btnStep = dbgMakeCtl("BUTTON", L("ステップ(&S)"), BS_PUSHBUTTON,
		8, 648, 100, 28, dbgIDStep)
	dbg.btnFrame = dbgMakeCtl("BUTTON", L("フレーム(&F)"), BS_PUSHBUTTON,
		116, 648, 100, 28, dbgIDFrame)
	dbg.btnRun = dbgMakeCtl("BUTTON", L("実行(&R)"), BS_PUSHBUTTON,
		224, 648, 100, 28, dbgIDRun)
	dbg.btnBP = dbgMakeCtl("BUTTON", L("ブレークポイント(&B)"), BS_PUSHBUTTON,
		332, 648, 152, 28, dbgIDBP)
	dbg.btnPause = dbgMakeCtl("BUTTON", L("一時停止(&P)"), BS_PUSHBUTTON,
		492, 648, 96, 28, dbgIDPause)
	dbg.btnClose = dbgMakeCtl("BUTTON", L("閉じる(&C)"), BS_PUSHBUTTON,
		596, 648, 96, 28, dbgIDClose)
	// Show the current PC in the address box as a hint.
	setText(dbg.addrBox, fmt.Sprintf("%04X", dbgPC()))
	dbgSetMemRegion(dbg.memRegionIdx)
	dbgSyncCore() // arm the core tables from the surviving BP/WP lists
	dbgRefreshForce()
	dbgUpdatePauseBtn()
}

// dbgCleanup frees the window state on WM_DESTROY. Modeless: no
// PostQuitMessage (that would quit the app). Breakpoints and
// watchpoints survive (their host lists are kept); the core tables
// are cleared by the sync below, since the window is closed.
func dbgCleanup() {
	if dbg.font != 0 {
		pDeleteObject.Call(dbg.font)
	}
	bps := dbg.bps
	wps := dbg.wps
	region := dbg.memRegionIdx
	dbg = debugger{bps: bps, wps: wps, memRegionIdx: region, shownPCLine: -1, shownBPCount: -1}
	dbgSyncCore() // dbg.hwnd == 0 now: clears the core tables
}

func dbgWndProc(hwnd, msg, wp, lp uintptr) uintptr {
	defer logPanic("debugger window")
	switch msg {
	case WM_COMMAND:
		id := loword(wp)
		code := hiword(wp)
		if id == dbgIDList && code == LBN_DBLCLK {
			dbgToggleBPAtSelection()
			return 0
		}
		if id == dbgIDBPList && code == LBN_DBLCLK {
			dbgDeleteSelectedBP()
			return 0
		}
		if id == dbgIDMemRegion && code == CBN_SELCHANGE {
			sel := int(sendMsg(dbg.memRegion, CB_GETCURSEL, 0, 0))
			dbgSetMemRegion(sel)
			return 0
		}
		// fix7: log button presses (one line per click). If a future
		// report says "the debugger is frozen", the log shows
		// whether clicks reach the window at all.
		if code == BN_CLICKED {
			if name := dbgButtonName(int(id)); name != "" {
				logf("デバッグ: %s", name)
			}
		}
		switch id {
		case dbgIDStep:
			dbgDoStep()
			return 0
		case dbgIDFrame:
			dbgDoFrame()
			return 0
		case dbgIDRun:
			dbgDoRun()
			return 0
		case dbgIDBP:
			dbgToggleBPAtSelection()
			return 0
		case dbgIDBPDel:
			dbgDeleteSelectedBP()
			return 0
		case dbgIDBPClearAll:
			dbgClearAllBP()
			return 0
		case dbgIDWP:
			dbgToggleWP()
			return 0
		case dbgIDWPToggle:
			dbgToggleWPEnabled()
			return 0
		case dbgIDWPClearAll:
			dbgClearAllWP()
			return 0
		case dbgIDJump:
			dbgJump()
			return 0
		case dbgIDPause:
			dbgDoPauseToggle()
			return 0
		case dbgIDClose:
			pDestroyWindow.Call(hwnd)
			return 0
		}
	case WM_CLOSE:
		pDestroyWindow.Call(hwnd)
		return 0
	case WM_DESTROY:
		dbgCleanup()
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

// ------------------------------------------------------------------
// Live refresh (called once per main-loop iteration while the window
// is open). Cheap: the register text is rebuilt only when it changes,
// and the disassembly list is rebuilt only when the PC leaves the
// shown lines, moves to another shown line, or the breakpoint count
// changes.
// ------------------------------------------------------------------

// dbgRegsText builds the register view (gb-from-scratch print_regs
// format: PC/SP, A/F with ZNHC flags, BC/DE/HL, IME/HALT, PPU
// registers (LY/SCX/SCY/LCDC/STAT), BP list, and the stop reason).
// dbgWPText is the one-line "WP: ..." summary (e.g. "WP: FF42: rw"
// or "WP: なし"), shared by the registers pane and the watchpoint
// status line under the WP buttons (0.8.7).
func dbgWPText() string {
	if len(dbg.wps) == 0 {
		return "WP: " + L("なし")
	}
	var sb strings.Builder
	sb.WriteString("WP: ")
	for i, w := range dbg.wps {
		if i > 0 {
			sb.WriteString(" ")
		}
		kind := "rw"
		if w.kind == 1 {
			kind = "r"
		} else if w.kind == 2 {
			kind = "w"
		}
		if w.enabled {
			fmt.Fprintf(&sb, "%04X:%s", w.addr, kind)
		} else {
			// Disabled watchpoint: kept in the list (and in the
			// core it is removed), marked with ×.
			fmt.Fprintf(&sb, "%04X:%s×", w.addr, kind)
		}
	}
	return sb.String()
}

func dbgRegsText() string {
	var regs uint64
	var sp uint16
	var cpu int
	var ly, scx, scy, lcdc, stat byte
	if app.core != nil {
		regs = app.core.DebugRegs()
		sp = app.core.DebugSP()
		cpu = app.core.DebugCPU()
		// PPU registers, live-read through the bus mapping
		// (emu_debug_read): LY $FF44, SCX $FF43, SCY $FF42,
		// LCDC $FF40, STAT $FF41. The memory view cannot show
		// the I/O range ($FF00-$FF7F), so LY lives here.
		ly = app.core.DebugRead(0xFF44)
		scx = app.core.DebugRead(0xFF43)
		scy = app.core.DebugRead(0xFF42)
		lcdc = app.core.DebugRead(0xFF40)
		stat = app.core.DebugRead(0xFF41)
	}
	a := byte(regs)
	f := byte(regs >> 8)
	b := byte(regs >> 16)
	c := byte(regs >> 24)
	d := byte(regs >> 32)
	e := byte(regs >> 40)
	h := byte(regs >> 48)
	l := byte(regs >> 56)
	flag := func(bit uint, ch byte) byte {
		if f&(1<<bit) != 0 {
			return ch
		}
		return '-'
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "PC %04X  SP %04X\r\n", dbgPC(), sp)
	fmt.Fprintf(&sb, "A %02X  F %02X (%c%c%c%c)\r\n", a, f, flag(7, 'Z'), flag(6, 'N'), flag(5, 'H'), flag(4, 'C'))
	fmt.Fprintf(&sb, "B %02X  C %02X\r\n", b, c)
	fmt.Fprintf(&sb, "D %02X  E %02X\r\n", d, e)
	fmt.Fprintf(&sb, "H %02X  L %02X\r\n", h, l)
	fmt.Fprintf(&sb, "IME %d  HALT %d\r\n", cpu&1, (cpu>>1)&1)
	if app.core != nil {
		fmt.Fprintf(&sb, "LY %03d  SCX %02X  SCY %02X  LCDC %02X  STAT %02X\r\n", ly, scx, scy, lcdc, stat)
	}
	if len(dbg.bps) == 0 {
		sb.WriteString("BP: " + L("なし") + "\r\n")
	} else {
		sb.WriteString("BP: ")
		for i, bp := range dbg.bps {
			if i > 0 {
				sb.WriteString(" ")
			}
			fmt.Fprintf(&sb, "%04X", bp)
		}
		sb.WriteString("\r\n")
	}
	sb.WriteString(dbgWPText() + "\r\n")
	switch dbg.stopReason {
	case 1:
		fmt.Fprintf(&sb, "%s%s $%04X\r\n", L("停止: "), L("ブレークポイント"), dbg.stopAddr)
	case 2:
		fmt.Fprintf(&sb, "%s%s $%04X %s\r\n", L("停止: "), L("ウォッチポイント"), dbg.stopAddr, L("読み取り"))
	case 3:
		fmt.Fprintf(&sb, "%s%s $%04X %s\r\n", L("停止: "), L("ウォッチポイント"), dbg.stopAddr, L("書き込み"))
	}
	return sb.String()
}

// dbgRebuildList rebuilds the 16-line disassembly list from dbg.view.
// '>' marks the PC line, 'B' marks a breakpoint.
func dbgRebuildList() {
	if dbg.hwnd == 0 || dbg.list == 0 {
		return
	}
	sendMsg(dbg.list, LB_RESETCONTENT, 0, 0)
	pc := dbgPC()
	addr := dbg.view
	for i := 0; i < dbgLines; i++ {
		text, length := dbgDisasm(dbgReadCode, addr)
		if length < 1 {
			length = 1
		}
		bytes := ""
		for j := 0; j < length && j < 3; j++ {
			bytes += fmt.Sprintf("%02X ", dbgReadCode(addr+uint16(j)))
		}
		mark := ' '
		if addr == pc {
			mark = '>'
		}
		bp := ' '
		if dbgIsBP(addr) {
			bp = 'B'
		}
		line := fmt.Sprintf("%c%c %04X: %-8s %s", mark, bp, addr, bytes, text)
		sendMsg(dbg.list, LB_ADDSTRING, 0, uintptr(unsafe.Pointer(u16(line))))
		dbg.viewAddr[i] = addr
		addr += uint16(length)
	}
}

func dbgUpdatePauseBtn() {
	if dbg.hwnd == 0 || dbg.btnPause == 0 {
		return
	}
	paused := app.paused
	if paused != dbg.pauseBtnPaused {
		dbg.pauseBtnPaused = paused
		if paused {
			setText(dbg.btnPause, L("再開(&P)"))
		} else {
			setText(dbg.btnPause, L("一時停止(&P)"))
		}
	}
}

// dbgRefresh updates the live display (called once per main-loop
// iteration). While the game runs, the PC line is followed: when the
// PC leaves the shown lines the list is re-centred on it.
func dbgRefresh() {
	if dbg.hwnd == 0 || app.core == nil {
		return
	}
	text := dbgRegsText()
	if text != dbg.regsText {
		dbg.regsText = text
		setText(dbg.regs, text)
	}
	pc := dbgPC()
	pcLine := -1
	for i := 0; i < dbgLines; i++ {
		if dbg.viewAddr[i] == pc {
			pcLine = i
			break
		}
	}
	if pcLine < 0 {
		// Live follow: re-centre on the PC.
		dbg.view = pc
		dbgRebuildList()
		pcLine = 0
	} else if pcLine != dbg.shownPCLine || len(dbg.bps) != dbg.shownBPCount {
		dbgRebuildList()
	}
	dbg.shownPCLine = pcLine
	dbg.shownBPCount = len(dbg.bps)
	dbgRefreshBPList()
	if txt := dbgWPText(); txt != dbg.wpStatusText {
		dbg.wpStatusText = txt
		if dbg.wpStatus != 0 {
			setText(dbg.wpStatus, txt)
		}
	}
	// Step/Frame are meaningless during link play (slicing one of two
	// linked cores would desync it); disable them there.
	if link := app.p2 != nil; link != dbg.linkDisabled {
		dbg.linkDisabled = link
		pEnableWindow.Call(dbg.btnStep, boolToUintptr(!link))
		pEnableWindow.Call(dbg.btnFrame, boolToUintptr(!link))
	}
	dbgRefreshMem()
	dbgUpdatePauseBtn()
}

func dbgRefreshForce() {
	if dbg.hwnd == 0 {
		return
	}
	dbg.regsText = ""
	dbg.wpStatusText = ""
	dbg.shownPCLine = -2
	dbgRefresh()
}

// ------------------------------------------------------------------
// Step / Frame / Run
// ------------------------------------------------------------------

// dbgEnsurePaused pauses the game (the same state as menu 一時停止),
// the same way gb-from-scratch's ensure_paused does.
func dbgEnsurePaused() {
	setPaused(true)
}

// dbgDoStep: pause first, then run exactly one instruction through
// the core (emu_debug_step). The core bypasses the breakpoint check
// at the entry PC, so stepping from a breakpoint executes it instead
// of re-triggering it; a stop on the resulting PC (or a watchpoint
// hit during the instruction) is reported. The game stays paused.
func dbgDoStep() {
	if app.core == nil || app.p2 != nil {
		return
	}
	dbgEnsurePaused()
	dbgClearStop()
	if stop := app.core.DebugStep(); stop != 0 {
		dbgOnStop(stop)
	}
	dbg.view = dbgPC()
	dbgRefreshForce()
}

// dbgDoFrame: pause first, then run one frame through the core
// (emu_run_frame). A breakpoint we are sitting on is stepped past
// first, so the frame can actually run. A core stop inside the
// frame (BP/WP) is recorded. Then read the audio for that frame,
// capture the frame, and draw it, so the debugger's screen and
// sound keep matching the stepped state.
func dbgDoFrame() {
	if app.core == nil || app.p2 != nil {
		return
	}
	dbgEnsurePaused()
	dbgClearStop()
	p := app.core
	p.Call("emu_set_input", uintptr(app.keys|app.padKeys))
	p.Call("emu_set_time", uintptr(time.Now().Unix()))
	if stop := dbgStepPastBP(); stop != 0 {
		dbgOnStop(stop)
		dbg.view = dbgPC()
		dbgRefreshForce()
		return
	}
	p.Call("emu_run_frame")
	app.totalFrame++ // "リアル電池" counter: one emulated frame
	if stop := p.DebugStop(); stop != 0 {
		dbgOnStop(stop)
	}
	n := int(p.Call("emu_audio_read", uintptr(unsafe.Pointer(&app.audioBuf[0])), 8192))
	if n > 0 {
		vol := app.cfg.Volume
		if app.muted {
			vol = 0
		}
		// Real Battery: fade the BGM with the screen (see
		// main.go: the level is read in filterDraw, one frame
		// behind).
		vol = batteryVolume(vol, app.batteryLevel)
		app.audio.Push(app.audioBuf[:n*2], vol)
	}
	captureFrame()
	draw()
	dbg.view = dbgPC()
	dbgRefreshForce()
}

// dbgDoRun: resume live execution. A breakpoint we are sitting on is
// stepped past first, or the core would stop on it again before the
// first frame runs. If the step itself hits a watchpoint (or another
// breakpoint), stay paused at that stop instead of resuming. Stops
// during the run are handled by the core path in emulateFrame (the
// main loop is the pacer, so there is no separate run loop and no
// pacing drift).
func dbgDoRun() {
	if app.core == nil {
		return
	}
	dbgClearStop()
	if stop := dbgStepPastBP(); stop != 0 {
		dbgOnStop(stop)
		dbgRefreshForce()
		return
	}
	setPaused(false)
}

// dbgDoPauseToggle is the 一時停止/再開 button: pause, or resume
// (stepping past a breakpoint first, as dbgDoRun does, or the core
// stops on it again before the first frame runs). If the step itself
// hits a watchpoint, stay paused at that stop.
func dbgDoPauseToggle() {
	if app.paused {
		dbgClearStop()
		if stop := dbgStepPastBP(); stop != 0 {
			dbgOnStop(stop)
			dbgRefreshForce()
			dbgUpdatePauseBtn()
			return
		}
	}
	setPaused(!app.paused)
	dbgUpdatePauseBtn()
}

// dbgButtonName returns the log label for a debugger button id
// ("" for anything that is not a button).
func dbgButtonName(id int) string {
	switch id {
	case dbgIDStep:
		return "ステップ"
	case dbgIDFrame:
		return "フレーム"
	case dbgIDRun:
		return "実行"
	case dbgIDBP:
		return "ブレークポイント"
	case dbgIDBPDel:
		return "削除"
	case dbgIDBPClearAll:
		return "BP全部消す"
	case dbgIDWP:
		return "ウォッチポイント"
	case dbgIDWPToggle:
		return "WP有効/無効"
	case dbgIDWPClearAll:
		return "WP全部消す"
	case dbgIDJump:
		return "ジャンプ"
	case dbgIDPause:
		return "一時停止/再開"
	case dbgIDClose:
		return "閉じる"
	}
	return ""
}

// dbgKeyShortcut handles a plain letter key for the debugger (fix7).
// The debugger buttons show (&S) etc. mnemonics, but a plain letter
// key never reaches a dialog button -- only Alt+letter or a mouse
// click does -- so pressing S/W/T/A/R/P looked like a frozen
// debugger (the 2026-12-08 report: W/S did nothing). When the
// debugger window (or one of its controls) has focus, map the plain
// mnemonic keys to the buttons. Returns true when the key was
// handled. The address box and the comboboxes are excluded: the same
// letters are hex digits there (FF42 etc.). Key repeats are ignored
// (one press = one action); Alt/Ctrl combinations are left to
// IsDialogMessage and the main window, and keys pressed while the
// main window has focus are not intercepted at all (game input
// keeps working).
func dbgKeyShortcut(msg *MSG) bool {
	if dbg.hwnd == 0 || msg.Message != WM_KEYDOWN {
		return false
	}
	if ctrlDown() || altDown() {
		return false
	}
	if msg.LParam&0x40000000 != 0 { // key repeat: ignore
		return false
	}
	focus, _, _ := pGetFocus.Call()
	if focus == 0 {
		return false
	}
	if focus == dbg.addrBox || focus == dbg.memRegion || focus == dbg.wpKind {
		return false
	}
	if focus != dbg.hwnd {
		if r, _, _ := pIsChild.Call(dbg.hwnd, focus); r == 0 {
			return false
		}
	}
	var name string
	switch msg.WParam {
	case 'S':
		name = "ステップ"
		dbgDoStep()
	case 'F':
		name = "フレーム"
		dbgDoFrame()
	case 'R':
		name = "実行"
		dbgDoRun()
	case 'B':
		name = "ブレークポイント"
		dbgToggleBPAtSelection()
	case 'P':
		name = "一時停止/再開"
		dbgDoPauseToggle()
	case 'C':
		name = "閉じる"
		pDestroyWindow.Call(dbg.hwnd)
	case 'J':
		name = "ジャンプ"
		dbgJump()
	case 'W':
		name = "ウォッチポイント"
		dbgToggleWP()
	case 'T':
		name = "WP有効/無効"
		dbgToggleWPEnabled()
	case 'D':
		name = "削除"
		dbgDeleteSelectedBP()
	case 'A':
		name = "BP全部消す"
		dbgClearAllBP()
	case 'U':
		name = "WP全部消す"
		dbgClearAllWP()
	default:
		return false
	}
	logf("デバッグ: %s (キー)", name)
	return true
}

// ------------------------------------------------------------------
// Breakpoints
// ------------------------------------------------------------------

// dbgBPSignature is the breakpoint list as one string, used to
// skip rebuilding the BP listbox when nothing changed.
func dbgBPSignature() string {
	var sb strings.Builder
	for i, b := range dbg.bps {
		if i > 0 {
			sb.WriteString(" ")
		}
		fmt.Fprintf(&sb, "%04X", b)
	}
	return sb.String()
}

// dbgRefreshBPList rebuilds the breakpoint listbox when the list
// changed (called from dbgRefresh, so every add/remove/toggle and
// every clear-all is reflected without a separate refresh call).
func dbgRefreshBPList() {
	if dbg.hwnd == 0 || dbg.bpList == 0 {
		return
	}
	sig := dbgBPSignature()
	if sig == dbg.bpListText {
		return
	}
	dbg.bpListText = sig
	sendMsg(dbg.bpList, LB_RESETCONTENT, 0, 0)
	for _, b := range dbg.bps {
		sendMsg(dbg.bpList, LB_ADDSTRING, 0, uintptr(unsafe.Pointer(u16(fmt.Sprintf("%04X", b)))))
	}
}

// dbgDeleteSelectedBP removes the breakpoint selected in the BP
// listbox (削除 button, or double-click on a line). The address is
// still in dbg.bps, so dbgToggleBP removes it -- and clears the
// core entry first, like every other removal path.
func dbgDeleteSelectedBP() {
	if dbg.bpList == 0 {
		return
	}
	sel := int(sendMsg(dbg.bpList, LB_GETCURSEL, 0, 0))
	if sel < 0 || sel >= len(dbg.bps) {
		return
	}
	dbgToggleBP(dbg.bps[sel])
}

// dbgClearAllBP removes every breakpoint (BP全部消す button). Each
// core entry is cleared explicitly BEFORE the host list is dropped:
// dbgSyncCore only clears addresses still in the list, so dropping
// the list first would leave every breakpoint armed in the core's
// static tables (the same trap as the resume bug -- see
// tests/debugger_resume_fix.md).
func dbgClearAllBP() {
	if len(dbg.bps) == 0 {
		return
	}
	if app.core != nil {
		for _, b := range dbg.bps {
			app.core.DebugBPClear(b)
		}
	}
	dbg.bps = nil
	dbgSyncCore()
	dbgRefreshForce()
}

// dbgToggleBP adds a breakpoint at addr, or removes it if one
// already exists there.
func dbgToggleBP(addr uint16) {
	for i, b := range dbg.bps {
		if b == addr {
			// Clear the core entry BEFORE dropping the address from
			// the host list: dbgSyncCore only clears addresses still
			// in the lists, so clearing after the removal would
			// leave the breakpoint armed in the core forever (the
			// core tables are static and emu_reset never wipes
			// them), and every resume would instantly re-pause.
			app.core.DebugBPClear(addr)
			dbg.bps = append(dbg.bps[:i], dbg.bps[i+1:]...)
			dbgSyncCore()
			dbgRefreshForce()
			return
		}
	}
	if len(dbg.bps) >= dbgMaxBP {
		showOSD(L("ブレークポイントが多すぎます（最大16）"))
		return
	}
	dbg.bps = append(dbg.bps, addr)
	dbgSyncCore()
	dbgRefreshForce()
}

// dbgToggleBPAtSelection toggles a breakpoint at the selected
// disassembly line, or at the current PC when nothing is selected.
func dbgToggleBPAtSelection() {
	sel := int(sendMsg(dbg.list, LB_GETCURSEL, 0, 0))
	addr := dbgPC()
	if sel >= 0 && sel < dbgLines {
		addr = dbg.viewAddr[sel]
	}
	dbgToggleBP(addr)
}

// ------------------------------------------------------------------
// Watchpoints (UI Phase 8)
// ------------------------------------------------------------------

// dbgWPKind returns the selected watchpoint kind from the combobox:
// 1 = read, 2 = write, 3 = read+write (default).
func dbgWPKind() int {
	if dbg.wpKind == 0 {
		return 3
	}
	switch int(sendMsg(dbg.wpKind, CB_GETCURSEL, 0, 0)) {
	case 0:
		return 1
	case 1:
		return 2
	default:
		return 3
	}
}

// dbgToggleWP adds a watchpoint at the address in the address box
// (kind from the combobox), or removes it if one already exists
// there. The address parsing is shared with dbgJump.
func dbgToggleWP() {
	addr, ok := dbgParseAddrBox()
	if !ok {
		return
	}
	for i, w := range dbg.wps {
		if w.addr == addr {
			// Same as dbgToggleBP: clear the core entry before
			// dropping the address from the host list, or the
			// watchpoint stays armed in the core and keeps firing.
			app.core.DebugWPClear(addr)
			dbg.wps = append(dbg.wps[:i], dbg.wps[i+1:]...)
			dbgSyncCore()
			dbgRefreshForce()
			return
		}
	}
	if len(dbg.wps) >= dbgMaxWP {
		showOSD(L("ウォッチポイントが多すぎます（最大8）"))
		return
	}
	dbg.wps = append(dbg.wps, dbgWP{addr: addr, kind: dbgWPKind(), enabled: true})
	dbgSyncCore()
	dbgRefreshForce()
}

// dbgWPToToggle picks the watchpoint the T key toggles (fix7):
// the one at the address-box address when the box matches a
// watchpoint, else the watchpoint that most recently stopped the
// game (the one shown in "停止: ウォッチポイント $...."). Returns
// the index into dbg.wps, or -1 when there is nothing to toggle.
// Pure except for the dbg globals, so it is unit-testable.
func dbgWPToToggle(boxAddr uint16, boxOK bool) int {
	if boxOK {
		for i, w := range dbg.wps {
			if w.addr == boxAddr {
				return i
			}
		}
	}
	if dbg.stopReason == 2 || dbg.stopReason == 3 {
		for i, w := range dbg.wps {
			if w.addr == dbg.stopAddr {
				return i
			}
		}
	}
	return -1
}

// dbgToggleWPEnabled flips the enabled flag of a watchpoint. A
// disabled watchpoint stays in the list (and keeps its kind) but
// is removed from the core, so it never fires -- the UI-side toggle
// 作者 asked for, so a noisy I/O register (LY, STAT, ...) can be
// silenced without losing the entry. It toggles the watchpoint at
// the address in the address box; when the box holds no watchpoint
// address it falls back to the watchpoint that most recently
// stopped the game (fix7 -- before this, T silently did nothing
// when the box held another address, e.g. FF44/160A after a $FF42
// stop, so the WP stayed armed, fired every frame, and every resume
// instantly re-stopped). Nothing to toggle: an OSD says so.
func dbgToggleWPEnabled() {
	i := dbgWPToToggle(dbgParseAddrBox())
	if i < 0 {
		showOSD(L("ウォッチポイントがありません"))
		return
	}
	dbg.wps[i].enabled = !dbg.wps[i].enabled
	dbgSyncCore()
	dbgRefreshForce()
}

// dbgClearAllWP removes every watchpoint (WP全部消す button). Each
// core entry is cleared explicitly BEFORE the host list is dropped:
// dbgSyncCore only clears addresses still in the list, so dropping
// the list first would leave every watchpoint armed in the core's
// static tables (the same trap as dbgClearAllBP -- see
// tests/debugger_resume_fix.md).
func dbgClearAllWP() {
	if len(dbg.wps) == 0 {
		return
	}
	if app.core != nil {
		for _, w := range dbg.wps {
			app.core.DebugWPClear(w.addr)
		}
	}
	dbg.wps = nil
	dbgSyncCore()
	dbgRefreshForce()
}

// ------------------------------------------------------------------
// Address jump
// ------------------------------------------------------------------

func getEditText(hwnd uintptr) string {
	var buf [64]uint16
	n := sendMsg(hwnd, WM_GETTEXT, uintptr(len(buf)), uintptr(unsafe.Pointer(&buf[0])))
	if n <= 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

// dbgParseAddrBox parses the address in the address box. Accepts
// "$0150", "0x0150" or plain hex. Input with no hex digit or with
// trailing junk returns false (never $0000 on invalid input, the
// gb-from-scratch n1 fix). Shared by dbgJump and the watchpoint
// entry (UI Phase 8).
func dbgParseAddrBox() (uint16, bool) {
	text := strings.TrimSpace(getEditText(dbg.addrBox))
	p := strings.TrimPrefix(text, "$")
	if len(p) >= 2 && (p[:2] == "0x" || p[:2] == "0X") {
		p = p[2:]
	}
	if p == "" {
		return 0, false
	}
	var v uint64
	for i := 0; i < len(p); i++ {
		c := p[i]
		var d uint64
		switch {
		case c >= '0' && c <= '9':
			d = uint64(c - '0')
		case c >= 'a' && c <= 'f':
			d = uint64(c-'a') + 10
		case c >= 'A' && c <= 'F':
			d = uint64(c-'A') + 10
		default:
			return 0, false // trailing junk: ignore
		}
		v = v*16 + d
		if v > 0xFFFF {
			return 0, false
		}
	}
	return uint16(v), true
}

// dbgJump jumps the disassembly view to the address in the address
// box.
func dbgJump() {
	v, ok := dbgParseAddrBox()
	if !ok {
		return
	}
	dbg.view = v
	dbgClearStop()
	dbgRefreshForce()
}

// ------------------------------------------------------------------
// Memory view (owner-draw hex listbox)
// ------------------------------------------------------------------

// dbgSetMemRegion switches the shown region and re-seeds the snapshot
// from the current bytes (so switching regions never shows a burst of
// false "changed" bytes).
func dbgSetMemRegion(idx int) {
	if idx < 0 || idx >= len(dbgRegions) {
		idx = 0
	}
	dbg.memRegionIdx = idx
	dbg.memBase = dbgRegions[idx].base
	dbg.memLen = dbgRegions[idx].len
	dbg.memTop = 0
	dbg.memSel = -1
	dbgSnapFull()
	if dbg.memList != 0 {
		dbgUpdateMemScroll()
		pInvalidateRect.Call(dbg.memList, 0, 0)
	}
	if dbg.memRegion != 0 {
		sendMsg(dbg.memRegion, CB_SETCURSEL, uintptr(idx), 0)
	}
}

// dbgSnapFull captures the whole current region into the snapshot.
func dbgSnapFull() {
	if app.core == nil {
		return
	}
	if dbg.memSnap == nil || len(dbg.memSnap) != int(dbg.memLen) {
		dbg.memSnap = make([]byte, dbg.memLen)
	}
	for i := 0; i < int(dbg.memLen); i++ {
		dbg.memSnap[i] = dbgReadMem(dbg.memBase + uint16(i))
	}
}

// dbgSnapVisibleRows refreshes the snapshot for the rows currently
// visible in the memory view. While live, this runs every refresh, so
// the snapshot always tracks the current bytes and nothing is ever red.
func dbgSnapVisibleRows() {
	if dbg.memList == 0 || app.core == nil {
		return
	}
	top := dbg.memTop
	vis := dbgMemVisibleRows()
	lines := dbgMemLines()
	if top+vis > lines {
		vis = lines - top
	}
	if vis <= 0 {
		return
	}
	if dbg.memSnap == nil {
		dbg.memSnap = make([]byte, dbg.memLen)
	}
	for r := 0; r < vis; r++ {
		off := (top + r) * 16
		for i := 0; i < 16 && off+i < int(dbg.memLen); i++ {
			dbg.memSnap[off+i] = dbgReadMem(dbg.memBase + uint16(off+i))
		}
	}
}

// dbgRefreshMem repaints the memory view. While paused the snapshot is
// frozen (dbgSnapFull was taken on pause entry), so differing bytes
// are drawn red by dbgDrawMemLine.
func dbgRefreshMem() {
	if dbg.hwnd == 0 || dbg.memList == 0 {
		return
	}
	if !app.paused {
		dbgSnapVisibleRows()
	}
	pInvalidateRect.Call(dbg.memList, 0, 0)
}

// dbgOnPause freezes the memory snapshot (called from setPaused).
// Called once per pause, so the cost (up to 8KB of DLL reads) is only
// paid on the user action, not per frame. A manual pause (menu/P
// button, no core stop) is also logged one line, so the log shows
// why the game stopped. A core BP/WP stop is NOT logged here:
// dbgOnStop already logged it (main.go calls dbgOnStop before
// setPaused), and stopReason != 0 tells the two apart.
func dbgOnPause() {
	if dbg.hwnd == 0 {
		return
	}
	if dbg.stopReason == 0 {
		logf("%s", L("一時停止"))
	}
	dbgSnapFull()
	if dbg.memList != 0 {
		pInvalidateRect.Call(dbg.memList, 0, 0)
	}
}

// dbgInvalidateMem re-seeds the memory snapshot after a ROM load,
// state load, or reset, so a changed game is not shown as a burst of
// false "changed" (red) bytes while paused (the gb-from-scratch m3
// fix).
func dbgInvalidateMem() {
	if dbg.hwnd == 0 || app.core == nil {
		return
	}
	dbgSnapFull()
	if dbg.memList != 0 {
		pInvalidateRect.Call(dbg.memList, 0, 0)
	}
}

// ------------------------------------------------------------------
// Memory view window (custom child window: WM_PAINT + scrollbar)
// ------------------------------------------------------------------

// dbgMemLines returns the number of 16-byte rows in the current region.
func dbgMemLines() int { return (int(dbg.memLen) + 15) / 16 }

// dbgMemVisibleRows returns how many rows fit in the view's client area.
func dbgMemVisibleRows() int {
	if dbg.memList == 0 {
		return 0
	}
	var rc RECT
	pGetClientRect.Call(dbg.memList, uintptr(unsafe.Pointer(&rc)))
	vis := int(rc.Bottom-rc.Top) / 20
	if vis < 1 {
		vis = 1
	}
	return vis
}

// dbgUpdateMemScroll syncs the view's scrollbar with the region size
// and the current scroll position.
func dbgUpdateMemScroll() {
	if dbg.memList == 0 {
		return
	}
	lines := dbgMemLines()
	vis := dbgMemVisibleRows()
	if dbg.memTop > lines-vis {
		dbg.memTop = lines - vis
	}
	if dbg.memTop < 0 {
		dbg.memTop = 0
	}
	si := SCROLLINFO{
		CbSize: uint32(unsafe.Sizeof(SCROLLINFO{})),
		FMask:  SIF_RANGE | SIF_PAGE | SIF_POS,
		NMin:   0,
		NMax:   int32(lines - 1),
		NPage:  uint32(vis),
		NPos:   int32(dbg.memTop),
	}
	pSetScrollInfo.Call(dbg.memList, SB_VERT, uintptr(unsafe.Pointer(&si)), 1)
}

// dbgMemScrollTo moves the view to the given top row (clamped) and
// repaints when it changed.
func dbgMemScrollTo(top int) {
	lines := dbgMemLines()
	vis := dbgMemVisibleRows()
	maxTop := lines - vis
	if maxTop < 0 {
		maxTop = 0
	}
	if top < 0 {
		top = 0
	}
	if top > maxTop {
		top = maxTop
	}
	if top != dbg.memTop {
		dbg.memTop = top
		dbgUpdateMemScroll()
		pInvalidateRect.Call(dbg.memList, 0, 0)
	}
}

func dbgMemWndProc(hwnd, msg, wp, lp uintptr) uintptr {
	defer logPanic("debugger memory view")
	switch msg {
	case WM_PAINT:
		var ps PAINTSTRUCT
		hdc, _, _ := pBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		dbgPaintMem(hdc)
		pEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		return 0
	case WM_ERASEBKGND:
		return 1
	case WM_SIZE:
		dbgUpdateMemScroll()
	case WM_VSCROLL:
		switch loword(wp) {
		case SB_LINEUP:
			dbgMemScrollTo(dbg.memTop - 1)
		case SB_LINEDOWN:
			dbgMemScrollTo(dbg.memTop + 1)
		case SB_PAGEUP:
			dbgMemScrollTo(dbg.memTop - dbgMemVisibleRows())
		case SB_PAGEDOWN:
			dbgMemScrollTo(dbg.memTop + dbgMemVisibleRows())
		case SB_TOP:
			dbgMemScrollTo(0)
		case SB_BOTTOM:
			dbgMemScrollTo(dbgMemLines())
		case SB_THUMBTRACK, SB_THUMBPOSITION:
			si := SCROLLINFO{CbSize: uint32(unsafe.Sizeof(SCROLLINFO{})), FMask: SIF_TRACKPOS}
			pGetScrollInfo.Call(hwnd, SB_VERT, uintptr(unsafe.Pointer(&si)))
			dbgMemScrollTo(int(si.NTrackPos))
		}
		return 0
	case WM_MOUSEWHEEL:
		// One wheel notch (120) scrolls 3 lines.
		dbgMemScrollTo(dbg.memTop - int(int16(hiword(wp)))/40)
		return 0
	case WM_LBUTTONDOWN:
		y := int(int16(hiword(lp)))
		sel := dbg.memTop + y/20
		if sel >= 0 && sel < dbgMemLines() {
			dbg.memSel = sel
			pInvalidateRect.Call(hwnd, 0, 0)
		}
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

// dbgPaintMem paints the visible hex rows of the memory view:
// "C000: 00 01 ... 0F  |................|"
// A byte that differs from the frozen snapshot while paused is drawn
// in red (yellow when the line is selected); everything else uses the
// normal window/highlight colours.
func dbgPaintMem(hdc uintptr) {
	if dbg.font != 0 {
		pSelectObject.Call(hdc, dbg.font)
	}
	var sz SIZE
	pGetTextExtentPoint32W.Call(hdc, uintptr(unsafe.Pointer(u16("0"))), 1, uintptr(unsafe.Pointer(&sz)))
	cw := int(sz.CX)
	if cw <= 0 {
		cw = 8
	}
	var tm TEXTMETRIC
	pGetTextMetricsW.Call(hdc, uintptr(unsafe.Pointer(&tm)))
	var rc RECT
	pGetClientRect.Call(dbg.memList, uintptr(unsafe.Pointer(&rc)))
	vis := int(rc.Bottom-rc.Top)/20 + 1
	lines := dbgMemLines()
	paused := app.paused
	for r := 0; r < vis; r++ {
		line := dbg.memTop + r
		if line >= lines {
			break
		}
		off0 := line * 16
		addr := dbg.memBase + uint16(off0)
		top := r * 20
		var bg uintptr
		if line == dbg.memSel {
			bg, _, _ = pGetSysColor.Call(COLOR_HIGHLIGHT)
		} else {
			bg, _, _ = pGetSysColor.Call(COLOR_WINDOW)
		}
		brush, _, _ := pCreateSolidBrush.Call(bg)
		rr := RECT{0, int32(top), rc.Right, int32(top + 20)}
		pFillRect.Call(hdc, uintptr(unsafe.Pointer(&rr)), brush)
		pDeleteObject.Call(brush)
		var fgNorm uintptr
		if line == dbg.memSel {
			fgNorm, _, _ = pGetSysColor.Call(COLOR_HIGHLIGHTTEXT)
		} else {
			fgNorm, _, _ = pGetSysColor.Call(COLOR_WINDOWTEXT)
		}
		var fgChg uintptr
		if line == dbg.memSel {
			fgChg = 0x0000FFFF // yellow on the highlight background
		} else {
			fgChg = 0x000000C8 // dark red
		}
		pSetBkMode.Call(hdc, TRANSPARENT)
		y := top + (20-int(tm.TmHeight))/2
		if y < top {
			y = top
		}
		drawAt := func(x int, s string, changed bool) {
			if changed {
				pSetTextColor.Call(hdc, fgChg)
			} else {
				pSetTextColor.Call(hdc, fgNorm)
			}
			t := syscall.StringToUTF16(s)
			pTextOutW.Call(hdc, uintptr(x), uintptr(y), uintptr(unsafe.Pointer(&t[0])), uintptr(len(t)-1))
		}
		drawAt(0, fmt.Sprintf("%04X:", addr), false)
		for i := 0; i < 16; i++ {
			off := off0 + i
			if off >= int(dbg.memLen) {
				break
			}
			v := dbgReadMem(dbg.memBase + uint16(off))
			changed := paused && dbg.memSnap != nil && off < len(dbg.memSnap) && v != dbg.memSnap[off]
			col := 6 + i*3
			if i >= 8 {
				col++
			}
			drawAt(col*cw, fmt.Sprintf("%02X", v), changed)
		}
		for i := 0; i < 16; i++ {
			off := off0 + i
			if off >= int(dbg.memLen) {
				break
			}
			v := dbgReadMem(dbg.memBase + uint16(off))
			changed := paused && dbg.memSnap != nil && off < len(dbg.memSnap) && v != dbg.memSnap[off]
			ch := byte('.')
			if v >= 0x20 && v < 0x7F {
				ch = v
			}
			drawAt((57+i)*cw, string([]byte{ch}), changed)
		}
	}
}
