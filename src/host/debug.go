//go:build windows

package main

// Debugger SDK groundwork (UI Phase 3): read-only core exports for the GUI
// live debugger (Phase 4). All of these only read core state; none of them
// steps the CPU or touches the timing path. Each one is optional: a plugin
// without the export simply reports "unavailable" (0 / 0xFF / "").
//
// NOTE (verified 2026-12-02 with a probe program): in this core
// emu_debug_read already returns the raw backing-array contents even in
// PPU mode 3, because it calls busRead directly and never goes through
// rd()'s blocked()/dmaConflict() gating. DebugReadRaw exists anyway as
// the guaranteed contract for the memory view: it reads the backing
// arrays through a dedicated function that can never gain bus behaviour,
// so the memory view keeps working even if busRead changes later.

// DebugPC returns the core's current program counter (0 if unavailable).
func (p *Plugin) DebugPC() uint16 {
	if p == nil || !p.Has("emu_debug_pc") {
		return 0
	}
	return uint16(p.Call("emu_debug_pc"))
}

// DebugRead reads one byte through the core's bus mapping
// (emu_debug_read). Prefer DebugReadRaw for the memory view.
func (p *Plugin) DebugRead(addr uint16) byte {
	if p == nil || !p.Has("emu_debug_read") {
		return 0xFF
	}
	return byte(p.Call("emu_debug_read", uintptr(addr)))
}

// DebugReadRaw reads one byte straight from the core's backing arrays
// (VRAM/OAM/WRAM/HRAM/cart RAM/ROM), with no bus blocking: VRAM and OAM
// return their real contents even in PPU mode 3. This is what the
// memory view uses.
func (p *Plugin) DebugReadRaw(addr uint16) byte {
	if p == nil || !p.Has("emu_debug_read_raw") {
		return 0xFF
	}
	return byte(p.Call("emu_debug_read_raw", uintptr(addr)))
}

// SerialLog returns the core's serial-output log so far ("" if unavailable).
func (p *Plugin) SerialLog() string {
	if p == nil || !p.Has("emu_serial_log") {
		return ""
	}
	return cstr(p.Call("emu_serial_log"))
}

// DebugRegs returns the core's registers packed as AF | BC<<16 | DE<<32 |
// HL<<48 (each pair low byte first: A | F<<8, B | C<<8, D | E<<8, H | L<<8).
// 0 if unavailable. Used by the register view of the GUI debugger.
func (p *Plugin) DebugRegs() uint64 {
	if p == nil || !p.Has("emu_debug_regs") {
		return 0
	}
	return uint64(p.Call("emu_debug_regs"))
}

// DebugSP returns the core's stack pointer (0 if unavailable).
func (p *Plugin) DebugSP() uint16 {
	if p == nil || !p.Has("emu_debug_sp") {
		return 0
	}
	return uint16(p.Call("emu_debug_sp"))
}

// DebugCPU returns the core's CPU state bits: bit0 = IME, bit1 = halted
// (0 if unavailable).
func (p *Plugin) DebugCPU() int {
	if p == nil || !p.Has("emu_debug_cpu") {
		return 0
	}
	return int(p.Call("emu_debug_cpu"))
}

// DebugAPU returns one APU channel's internal state packed into a
// uint64 (emu_debug_apu, UI Phase 6): freq bits 0-10, on bit 11,
// current envelope volume bits 12-15, length counter bits 16-24,
// DAC on bit 25, CH3 volume code bits 26-27. 0 if unavailable.
// Read-only: the channel frequency cannot be derived from the NR
// register read-back values (NR13/NR23/NR33 read $FF, NR14/NR24/
// NR34/NR44 read their frequency-high bits as 1), so the log reads
// the internal g.ch[].freq through this export instead.
func (p *Plugin) DebugAPU(ch int) uint64 {
	if p == nil || !p.Has("emu_debug_apu") {
		return 0
	}
	return uint64(p.Call("emu_debug_apu", uintptr(ch)))
}

// DebugStop returns the core's latched stop from the most recent run
// call (emu_debug_stop, UI Phase 8): 0 = no stop, else
// (reason | addr<<8) where reason 1 = breakpoint (PC at addr, the
// instruction has not run yet), 2 = watchpoint read, 3 = watchpoint
// write (the access already completed). The core clears the latch at
// the start of each run call, so this only reports stops from the
// most recent frame/slice/step.
func (p *Plugin) DebugStop() int {
	if p == nil || !p.Has("emu_debug_stop") {
		return 0
	}
	return int(p.Call("emu_debug_stop"))
}

// DebugBPSet arms a core breakpoint at addr (max 16). Returns false
// when the table is full or the export is missing. Setting an
// already-set breakpoint is a no-op that returns true.
func (p *Plugin) DebugBPSet(addr uint16) bool {
	if p == nil || !p.Has("emu_debug_bp_set") {
		return false
	}
	return p.Call("emu_debug_bp_set", uintptr(addr)) != 0
}

// DebugBPClear removes a core breakpoint. Returns false when the
// address was not set or the export is missing.
func (p *Plugin) DebugBPClear(addr uint16) bool {
	if p == nil || !p.Has("emu_debug_bp_clear") {
		return false
	}
	return p.Call("emu_debug_bp_clear", uintptr(addr)) != 0
}

// DebugWPSet arms a core watchpoint at addr (max 8). kind bit0 =
// read, bit1 = write (0 means both). Setting an already-set
// watchpoint updates its kind. Returns false when the table is full
// or the export is missing. I/O registers ($FF00-$FF7F) are valid
// addresses; the UI offers a per-watchpoint enable/disable toggle
// for noisy ones.
func (p *Plugin) DebugWPSet(addr uint16, kind int) bool {
	if p == nil || !p.Has("emu_debug_wp_set") {
		return false
	}
	return p.Call("emu_debug_wp_set", uintptr(addr), uintptr(kind)) != 0
}

// DebugWPClear removes a core watchpoint. Returns false when the
// address was not set or the export is missing.
func (p *Plugin) DebugWPClear(addr uint16) bool {
	if p == nil || !p.Has("emu_debug_wp_clear") {
		return false
	}
	return p.Call("emu_debug_wp_clear", uintptr(addr)) != 0
}

// DebugStep executes exactly one instruction, bypassing the
// breakpoint check at the entry PC (emu_debug_step, UI Phase 8):
// continuing from a breakpoint first steps past it, or the same BP
// re-triggers without moving. Returns the stop after the step in the
// same packed format as DebugStop (0 = clean).
func (p *Plugin) DebugStep() int {
	if p == nil || !p.Has("emu_debug_step") {
		return 0
	}
	return int(p.Call("emu_debug_step"))
}
