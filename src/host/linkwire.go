package main

// linkWire is what is on its way between the two games; -1: nothing.
type linkWire struct {
	pend1 int // byte player 1 is sending
	pend2 int // byte player 2 is sending
}

// exchange passes the bytes between the two cores. f1 and f2 are what
// emu_run_slice returned: bit 0 started, bit 1 finished, bits 8-15 the byte.
func (p *linkWire) exchange(c1, c2 linkCore, f1, f2 int) {
	// Completion-time re-check: a transfer already in progress (started in an
	// earlier slice; pend >= 0) is re-sampled every slice. The partner may have
	// armed (SC=$80) after the transfer started; adopting its SB now updates
	// linkIn before the core latches the received byte at completion, widening
	// the master's tolerance from ~0T to about one transfer time (STD ~4096T,
	// FAST ~2048T). A check at done-time alone would be too late: the core
	// already latched g.sb = linkIn when the serial timer expired, and the ROM
	// reads SB (~20-50T later) before the host sees linkDone (~65-128T later).
	// Only update linkIn when the partner IS waiting; never overwrite a
	// previously caught byte with 0xFF when the partner is not waiting.
	// Skipped in the start slice (pend is still -1; the start handling below
	// already peeks) and in the completion slice (f&2 set; already latched).
	if p.pend1 >= 0 && f1&2 == 0 {
		pk := int(c2.Call("emu_link_peek"))
		if pk&0x100 != 0 {
			c1.Call("emu_link_set_in", uintptr(pk&0xFF))
		}
	}
	if p.pend2 >= 0 && f2&2 == 0 {
		pk := int(c1.Call("emu_link_peek"))
		if pk&0x100 != 0 {
			c2.Call("emu_link_set_in", uintptr(pk&0xFF))
		}
	}
	if f1&1 != 0 { // P1 started a transfer: it receives P2's byte if P2 is waiting
		pk := int(c2.Call("emu_link_peek"))
		in := 0xFF
		if pk&0x100 != 0 {
			in = pk & 0xFF
		}
		c1.Call("emu_link_set_in", uintptr(in))
		p.pend1 = (f1 >> 8) & 0xFF
	}
	if f2&1 != 0 {
		pk := int(c1.Call("emu_link_peek"))
		in := 0xFF
		if pk&0x100 != 0 {
			in = pk & 0xFF
		}
		c2.Call("emu_link_set_in", uintptr(in))
		p.pend2 = (f2 >> 8) & 0xFF
	}
	if f1&2 != 0 && p.pend1 >= 0 {
		c2.Call("emu_link_receive", uintptr(p.pend1))
		p.pend1 = -1
	}
	if f2&2 != 0 && p.pend2 >= 0 {
		c1.Call("emu_link_receive", uintptr(p.pend2))
		p.pend2 = -1
	}
}

// resume says again what a loaded state was in the middle of. The core
// repeats "started" for a transfer that was running when the state was
// saved. It must have the partner's byte before it goes on by even one
// step: a fast transfer can end within one slice. So both are asked with
// a slice of 0, which only reads the notes (an older core answers 0).
func (p *linkWire) resume(c1, c2 linkCore) {
	p.exchange(c1, c2, int(c1.Call("emu_run_slice", 0)), int(c2.Call("emu_run_slice", 0)))
}

// linkCore is the part of a core that exchange needs.
type linkCore interface {
	Call(name string, args ...uintptr) uintptr
}
