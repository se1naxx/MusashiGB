//go:build windows

package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"time"
	"unsafe"
)

// PPU register write trace (0.8.7, fix8): records LCDC/STAT/SCY/SCX/
// WY/WX writes to logs/ppu_trace.log WITHOUT stopping execution.
// A watchpoint stops the game on every hit, and a warp-transition
// glitch in DQM Terry happens in one instant a human cannot catch by
// hand, so the trace runs in the background while the game plays
// normally: the user turns it on, plays to the warp, and sends the
// log. The ordinary VBlank SCY writes are all identical
// ($80 at PC $160A, LY 147), so a warp write at a visible line
// stands out in the log.
//
// The trace lives in the core (gb.c: a ring buffer filled in
// ioWrite, drained here once per frame). The file is separate from
// the main log so only it needs to be sent. Default is OFF.
// Link play (emulateLinked) does not drain: the 1P core's ring just
// overwrites old entries there, which is harmless.

var (
	ppuTraceOn          bool
	ppuTraceFile        *os.File
	ppuTraceW           *bufio.Writer
	ppuTraceBuf         [1024]uint64
	ppuTraceDroppedSeen uint64
)

// ppuTraceAvailable reports whether the loaded core has the trace
// exports (a gb.dll built before fix8 does not).
func ppuTraceAvailable() bool {
	return app.core != nil && app.core.Has("emu_ppu_trace_enable") &&
		app.core.Has("emu_ppu_trace_drain") && app.core.Has("emu_ppu_trace_dropped")
}

// ppuTraceSet turns the trace on (opens logs/ppu_trace.log, truncated)
// or off (flushes and closes the file). It also refreshes the menu
// checkmark. Safe to call when no ROM is loaded: turning it on then
// just reports that a ROM is needed.
func ppuTraceSet(on bool) {
	if on == ppuTraceOn {
		return
	}
	if on {
		if app.core == nil {
			showOSD(L("PPUトレース: ROM を開いてください"))
			return
		}
		if !ppuTraceAvailable() {
			showOSD(L("PPUトレース: この gb.dll は対応していません"))
			return
		}
		dir := filepath.Join(app.exeDir, "logs")
		os.MkdirAll(dir, 0755)
		f, err := os.Create(filepath.Join(dir, "ppu_trace.log"))
		if err != nil {
			logf("PPU trace: cannot create ppu_trace.log: %v", err)
			showOSD(L("PPUトレース: ログが開けません"))
			return
		}
		ppuTraceFile = f
		ppuTraceW = bufio.NewWriter(f)
		fmt.Fprintf(ppuTraceW, "# MusashiGB PPU trace %s\r\n", time.Now().Format("2006-01-02 15:04:05"))
		if app.romTitle != "" {
			fmt.Fprintf(ppuTraceW, "# ROM %s\r\n", app.romTitle)
		}
		fmt.Fprintf(ppuTraceW, "# frame $ADDR <= $VV PC $PPPP LY LLL\r\n")
		ppuTraceDroppedSeen = uint64(app.core.Call("emu_ppu_trace_dropped"))
		app.core.Call("emu_ppu_trace_enable", 1)
		ppuTraceOn = true
		logf("PPU trace started -> logs/ppu_trace.log")
		showOSD(L("PPUトレース: オン"))
	} else {
		if app.core != nil && app.core.Has("emu_ppu_trace_enable") {
			app.core.Call("emu_ppu_trace_enable", 0)
		}
		if ppuTraceW != nil {
			ppuTraceW.Flush()
		}
		if ppuTraceFile != nil {
			ppuTraceFile.Close()
		}
		ppuTraceW = nil
		ppuTraceFile = nil
		ppuTraceOn = false
		logf("PPU trace stopped")
		showOSD(L("PPUトレース: オフ"))
	}
	refreshMenuChecks()
}

// ppuTraceDrain copies the core's ring into logs/ppu_trace.log.
// Called once per emulated frame from emulateFrame while the trace
// is on. The enable flag is re-asserted first: loading another ROM
// replaces the core, whose flag starts off, and the trace should
// keep running across the reload instead of silently stopping.
func ppuTraceDrain() {
	if !ppuTraceOn || app.core == nil || ppuTraceW == nil {
		return
	}
	app.core.Call("emu_ppu_trace_enable", 1)
	n := int(app.core.Call("emu_ppu_trace_drain", uintptr(unsafe.Pointer(&ppuTraceBuf[0])), uintptr(len(ppuTraceBuf))))
	for i := 0; i < n; i++ {
		e := ppuTraceBuf[i]
		addr := uint16(e & 0xFFFF)
		val := byte((e >> 16) & 0xFF)
		pc := uint16((e >> 24) & 0xFFFF)
		ly := int((e >> 40) & 0xFF)
		fmt.Fprintf(ppuTraceW, "frame %d $%04X <= $%02X PC $%04X LY %d\r\n", app.totalFrame, addr, val, pc, ly)
	}
	if dropped := uint64(app.core.Call("emu_ppu_trace_dropped")); dropped != ppuTraceDroppedSeen {
		fmt.Fprintf(ppuTraceW, "; %d entries lost (ring full)\r\n", dropped-ppuTraceDroppedSeen)
		ppuTraceDroppedSeen = dropped
	}
	ppuTraceW.Flush()
}

// ppuTraceShutdown stops the trace at exit so the file is flushed
// and closed. Called from main() before closeLog().
func ppuTraceShutdown() {
	if ppuTraceOn {
		ppuTraceSet(false)
	}
}
