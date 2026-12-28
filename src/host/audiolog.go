//go:build windows

package main

import (
	"fmt"
	"strings"
)

// UI Phase 6: live audio log (diagnostic). A modeless window, like the
// live debugger (Phase 4) and the volume slider (Phase 2). The game
// keeps running while the window is open; the main loop calls
// audioLogRefresh() once per iteration.
//
// OBSERVE ONLY: the log never writes to the core and never changes the
// APU state machine or the audio output path (pop_reduction, HPF,
// sample accumulator are untouched). All data comes from read-only
// paths:
//   - NR registers ($FF10-$FF26, $FF30-$FF3F) are polled once per
//     refresh through emu_debug_read (the same read-only path the
//     debugger uses). A register whose read-back value changed since
//     the previous refresh is appended to the scrolling log with the
//     host frame number.
//   - Channel frequency / current envelope volume / length counter
//     come from the read-only emu_debug_apu export (Phase 4's
//     emu_debug_regs pattern): the frequency is internal channel
//     state (g.ch[].freq), set at trigger time from the values the
//     game wrote to NR13/NR14, and it cannot be derived from the
//     read-back values alone (NR13/NR23/NR33 read $FF, NR14/NR24/
//     NR34/NR44 read their frequency-high bits as 1, per AMASK).
//
// Known limits of the polling log (documented, not hidden): trigger
// writes (NRx4 bit 7) and writes to write-only bits do not change
// the read-back values, so they do not appear as log lines; their
// effects (NR52 channel-on bits, the channel frequency) appear in
// the state view instead. The frame number counts the frames run
// while the window is open (approximate during fast-forward, when up
// to 4 frames run per main-loop iteration).

const alogMaxLines = 500

const (
	alogIDState = 100 + iota
	alogIDList
	alogIDClear
	alogIDClose
)

// alogNRAddrs is the polled register set: NR10-NR26 ($FF10-$FF26) and
// wave RAM ($FF30-$FF3F).
var alogNRAddrs []uint16

func init() {
	for a := uint16(0xFF10); a <= 0xFF26; a++ {
		alogNRAddrs = append(alogNRAddrs, a)
	}
	for a := uint16(0xFF30); a <= 0xFF3F; a++ {
		alogNRAddrs = append(alogNRAddrs, a)
	}
}

type audioLog struct {
	hwnd, state, list  uintptr
	btnClear, btnClose uintptr
	font               uintptr
	snap               []byte
	seeded             bool
	frame              uint64
	stateText          string
}

var alog audioLog

var alogWinClassRegistered bool

func audioLogWindow() uintptr { return alog.hwnd }

// alogReadNR reads one NR register (or wave RAM byte) through the
// core's read-only debug path. 0xFF when no ROM is loaded.
func alogReadNR(a uint16) byte {
	if app.core == nil {
		return 0xFF
	}
	return app.core.DebugRead(a)
}

// alogChan returns one channel's snapshot from the read-only
// emu_debug_apu export: freq bits 0-10, on bit 11, envelope volume
// bits 12-15, length bits 16-24, DAC bit 25, CH3 volume code
// bits 26-27. 0 when no ROM is loaded or the export is missing.
func alogChan(ch int) uint64 {
	if app.core == nil {
		return 0
	}
	return app.core.DebugAPU(ch)
}

func alogFreqHz(freq int) int {
	if freq < 0 || freq > 2047 {
		return 0
	}
	return 131072 / (2048 - freq)
}

func alogMakeCtl(cls, text string, style uint32, x, y, w, h, id int) uintptr {
	return makeCtlFont(alog.hwnd, cls, u16(text), uintptr(WS_CHILD|WS_VISIBLE|style), x, y, w, h, id, alog.font)
}

// openAudioLog shows the modeless audio log window (or brings it to
// front when it is already open). The menu item is only enabled
// while a ROM is loaded.
func openAudioLog() {
	if app.core == nil {
		return
	}
	ensureDialogClass(&alogWinClassRegistered, "MusashiGBAudioLogWindow", audioLogWndProc)
	if alog.hwnd != 0 {
		bringToFront(alog.hwnd)
		return
	}
	// Fixed-width font for the state view and the log list.
	alog.font = monoFont()
	// Client 620x480: state view on top, log list in the middle,
	// Clear / Close buttons at the bottom.
	hwnd := createDialog(app.hwnd, "MusashiGBAudioLogWindow", L("音声ログ — MusashiGB"), WS_CAPTION|WS_SYSMENU|WS_MINIMIZEBOX, 620, 480)
	if hwnd == 0 {
		return
	}
	alog.hwnd = hwnd
	alog.stateText = ""

	alogMakeCtl("STATIC", L("現在の状態:"), SS_LEFT, 8, 8, 120, 24, 0)
	alog.state = alogMakeCtl("EDIT", "", ES_MULTILINE|ES_READONLY|WS_BORDER|ES_AUTOVSCROLL,
		8, 28, 604, 110, alogIDState)
	alogMakeCtl("STATIC", L("NRレジスタ書き込みログ（ポーリングによる変化検出）:"), SS_LEFT, 8, 146, 604, 24, 0)
	alog.list = alogMakeCtl("LISTBOX", "", LBS_NOTIFY|WS_VSCROLL|WS_BORDER,
		8, 166, 604, 250, alogIDList)
	alog.btnClear = alogMakeCtl("BUTTON", L("クリア(&L)"), BS_PUSHBUTTON,
		8, 428, 100, 28, alogIDClear)
	alog.btnClose = alogMakeCtl("BUTTON", L("閉じる(&C)"), BS_PUSHBUTTON,
		512, 428, 100, 28, alogIDClose)
	audioLogRefreshForce()
}

// alogCleanup frees the window state on WM_DESTROY. Modeless: no
// PostQuitMessage (that would quit the app). The NR snapshot is kept
// so reopening does not log a burst of false changes.
func alogCleanup() {
	if alog.font != 0 {
		pDeleteObject.Call(alog.font)
	}
	snap := alog.snap
	seeded := alog.seeded
	frame := alog.frame
	alog = audioLog{snap: snap, seeded: seeded, frame: frame}
}

func audioLogWndProc(hwnd, msg, wp, lp uintptr) uintptr {
	defer logPanic("audio log window")
	switch msg {
	case WM_COMMAND:
		switch loword(wp) {
		case alogIDClear:
			if alog.list != 0 {
				sendMsg(alog.list, LB_RESETCONTENT, 0, 0)
			}
			return 0
		case alogIDClose:
			pDestroyWindow.Call(hwnd)
			return 0
		}
	case WM_CLOSE:
		pDestroyWindow.Call(hwnd)
		return 0
	case WM_DESTROY:
		alogCleanup()
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

// alogStateText builds the state view: NR52 (power + CH1-4 on/off),
// per-channel frequency / volume / length, NR50/NR51.
func alogStateText() string {
	nr52 := alogReadNR(0xFF26)
	nr50 := alogReadNR(0xFF24)
	nr51 := alogReadNR(0xFF25)
	onOff := func(bit uint) string {
		if nr52&(1<<bit) != 0 {
			return "ON "
		}
		return "OFF"
	}
	power := "OFF"
	if nr52&0x80 != 0 {
		power = "ON "
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, L("NR52 %02X  電源 %s   CH1 %s  CH2 %s  CH3 %s  CH4 %s\r\n"),
		nr52, power, onOff(0), onOff(1), onOff(2), onOff(3))
	for ch := 0; ch < 4; ch++ {
		snap := alogChan(ch)
		freq := int(snap & 0x7FF)
		length := int((snap >> 16) & 0x1FF)
		vol := int((snap >> 12) & 0xF)
		if ch < 3 {
			hz := alogFreqHz(freq)
			if ch == 2 {
				// CH3 volume is the NR32 volume code (0=OFF, 1=100%, 2=50%, 3=25%).
				vc := int((snap >> 26) & 3)
				volStr := []string{"OFF ", "100%", " 50%", " 25%"}[vc]
				fmt.Fprintf(&sb, L("CH%d  %5dHz  音量 %s  長さ %3d\r\n"), ch+1, hz, volStr, length)
			} else {
				fmt.Fprintf(&sb, L("CH%d  %5dHz  音量 %2d  長さ %3d\r\n"), ch+1, hz, vol, length)
			}
		} else {
			// CH4 is noise: show the NR43 value and the LFSR width bit.
			nr43 := alogReadNR(0xFF22)
			width := "15bit"
			if nr43&0x08 != 0 {
				width = "7bit "
			}
			fmt.Fprintf(&sb, L("CH4  NR43 %02X %s  音量 %2d  長さ %3d\r\n"), nr43, width, vol, length)
		}
	}
	fmt.Fprintf(&sb, "NR50 %02X  NR51 %02X", nr50, nr51)
	return sb.String()
}

// alogPoll reads all polled NR registers into dst.
func alogPoll(dst []byte) {
	for i, a := range alogNRAddrs {
		dst[i] = alogReadNR(a)
	}
}

// alogAddLine appends one log line, dropping the oldest line when
// the list is full, and scrolls to the bottom.
func alogAddLine(line string) {
	if alog.list == 0 {
		return
	}
	n := int(sendMsg(alog.list, LB_GETCOUNT, 0, 0))
	if n >= alogMaxLines {
		sendMsg(alog.list, LB_DELETESTRING, 0, 0)
		n--
	}
	addString(alog.list, LB_ADDSTRING, line)
	sendMsg(alog.list, LB_SETTOPINDEX, uintptr(n), 0)
}

// nrDiffLines formats the NR register changes between snap and
// cur. Pure: the snapshot state itself is NOT shared between the
// audio log window keeps its own snapshot (dedup trial 2026-12-21).
func nrDiffLines(snap, cur []byte, frame uint64) []string {
	var lines []string
	for i, a := range alogNRAddrs {
		if cur[i] != snap[i] {
			lines = append(lines, fmt.Sprintf("F%d %04X %02X->%02X", frame, a, snap[i], cur[i]))
		}
	}
	return lines
}

// audioLogRefresh updates the live display (called once per main-loop
// iteration while the window is open). frames is how many frames ran
// since the last call: the loop also turns while it waits for the
// audio, and those turns are not frames. On the first refresh after
// opening (or after a ROM/state change) the snapshot is seeded and
// no log lines are produced, so reopening never shows a burst of
// false changes.
func audioLogRefresh(frames int) {
	if alog.hwnd == 0 || app.core == nil {
		return
	}
	alog.frame += uint64(frames)
	cur := make([]byte, len(alogNRAddrs))
	alogPoll(cur)
	if !alog.seeded || len(alog.snap) != len(cur) {
		alog.snap = cur
		alog.seeded = true
	} else {
		for _, line := range nrDiffLines(alog.snap, cur, alog.frame) {
			alogAddLine(line)
		}
		copy(alog.snap, cur)
	}
	text := alogStateText()
	if text != alog.stateText {
		alog.stateText = text
		if alog.state != 0 {
			setText(alog.state, text)
		}
	}
}

func audioLogRefreshForce() {
	if alog.hwnd == 0 {
		return
	}
	alog.stateText = ""
	audioLogRefresh(0)
}

// audioLogInvalidate re-seeds the NR snapshot after a ROM load,
// state load, or reset, so a changed game is not shown as a burst
// of false changes (the debugger's dbgInvalidateMem equivalent).
func audioLogInvalidate() {
	alog.seeded = false
}
