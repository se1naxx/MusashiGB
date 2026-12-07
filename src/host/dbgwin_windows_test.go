//go:build windows

package main

import (
	"strings"
	"testing"
)

func TestDbgWPLogLineWrite(t *testing.T) {
	line := dbgWPLogLine(3, 0xFF42, 0x12, 0x3456, 91, 12345)
	for _, want := range []string{"$FF42", "書き込み", "$12", "PC $3456", "LY 91", "frame 12345"} {
		if !strings.Contains(line, want) {
			t.Errorf("dbgWPLogLine(3, ...) = %q, missing %q", line, want)
		}
	}
}

func TestDbgWPLogLineRead(t *testing.T) {
	line := dbgWPLogLine(2, 0xFF43, 0x00, 0x0100, 0, 1)
	for _, want := range []string{"$FF43", "読み取り", "$00", "PC $0100", "LY 0", "frame 1"} {
		if !strings.Contains(line, want) {
			t.Errorf("dbgWPLogLine(2, ...) = %q, missing %q", line, want)
		}
	}
}

// fix7 tests: T-key fallback (toggle the watchpoint that just fired
// when the address box holds no watchpoint address) and the instant
// re-stop hint. The global dbg is saved/restored around each test.
func TestDbgWPToToggleBoxMatch(t *testing.T) {
	old := dbg
	defer func() { dbg = old }()
	dbg.wps = []dbgWP{{addr: 0xFF42, kind: 3, enabled: true}}
	dbg.stopReason = 0
	if i := dbgWPToToggle(0xFF42, true); i != 0 {
		t.Errorf("dbgWPToToggle(FF42) = %d, want 0", i)
	}
}

func TestDbgWPToToggleFallbackToFired(t *testing.T) {
	old := dbg
	defer func() { dbg = old }()
	dbg.wps = []dbgWP{{addr: 0xFF42, kind: 3, enabled: true}}
	dbg.stopReason = 3
	dbg.stopAddr = 0xFF42
	// Address box holds FF44 (no watchpoint there): fall back to
	// the watchpoint that just fired.
	if i := dbgWPToToggle(0xFF44, true); i != 0 {
		t.Errorf("dbgWPToToggle(FF44, fired FF42) = %d, want 0", i)
	}
}

func TestDbgWPToToggleNone(t *testing.T) {
	old := dbg
	defer func() { dbg = old }()
	dbg.wps = []dbgWP{{addr: 0xFF42, kind: 3, enabled: true}}
	dbg.stopReason = 0
	if i := dbgWPToToggle(0xFF44, true); i != -1 {
		t.Errorf("dbgWPToToggle(FF44, no stop) = %d, want -1", i)
	}
	// Invalid box content and no stop: also nothing.
	if i := dbgWPToToggle(0, false); i != -1 {
		t.Errorf("dbgWPToToggle(invalid, no stop) = %d, want -1", i)
	}
}

func TestDbgInstantRestop(t *testing.T) {
	old := dbg
	defer func() { dbg = old }()
	dbg.lastResumeFrame = 100
	dbg.resumeArmed = true
	if !dbgInstantRestop(101) {
		t.Errorf("dbgInstantRestop(101) after resume at 100 = false, want true")
	}
	// Consumed: a second call must not fire again.
	if dbgInstantRestop(101) {
		t.Errorf("dbgInstantRestop second call = true, want false (one-shot)")
	}
	dbg.lastResumeFrame = 100
	dbg.resumeArmed = true
	if dbgInstantRestop(200) {
		t.Errorf("dbgInstantRestop(200) after resume at 100 = true, want false")
	}
	dbg.resumeArmed = false
	if dbgInstantRestop(101) {
		t.Errorf("dbgInstantRestop without arming = true, want false")
	}
}

func TestDbgButtonName(t *testing.T) {
	if got := dbgButtonName(dbgIDStep); got != "ステップ" {
		t.Errorf("dbgButtonName(dbgIDStep) = %q, want ステップ", got)
	}
	if got := dbgButtonName(dbgIDWPClearAll); got != "WP全部消す" {
		t.Errorf("dbgButtonName(dbgIDWPClearAll) = %q, want WP全部消す", got)
	}
	if got := dbgButtonName(9999); got != "" {
		t.Errorf("dbgButtonName(9999) = %q, want empty", got)
	}
}

func TestDbgKeyShortcutNoWindow(t *testing.T) {
	old := dbg
	defer func() { dbg = old }()
	dbg.hwnd = 0
	msg := MSG{Message: WM_KEYDOWN, WParam: 'S'}
	if dbgKeyShortcut(&msg) {
		t.Errorf("dbgKeyShortcut with no debugger window = true, want false")
	}
	// Wrong message type: rejected before any window call (the
	// fake handle below must never be dereferenced).
	dbg.hwnd = 12345
	msg.Message = WM_KEYUP
	if dbgKeyShortcut(&msg) {
		t.Errorf("dbgKeyShortcut with WM_KEYUP = true, want false")
	}
}
