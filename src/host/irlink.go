package main

// Infrared coupling for link play: while two consoles run side by
// side, each one sees the other's light, the way two real consoles
// facing each other do. Both ports are coupled the same way: the
// CGB console port ($FF56, emu_cgb_ir_*) and the cartridge port
// (HuC1/HuC3, emu_ir_*). Only the partner's light is passed, as-is:
// nothing is generated, decoded or replayed here, so a conversation
// is whatever the two games themselves say to each other.
//
// The exchange runs once per lockstep slice (linkSlice T-cycles),
// before the slice runs, so a light change is seen by the partner
// at most one slice later. A core without the exports (an older
// plugin) is left exactly as before: no calls are made to it.

// irCore is the part of a core that the coupling needs.
type irCore interface {
	Call(name string, args ...uintptr) uintptr
	Has(name string) bool
}

// irPorts pairs the out/in exports of the two infrared ports.
var irPorts = [][2]string{
	{"emu_cgb_ir_out", "emu_cgb_ir_in"}, // CGB console port ($FF56)
	{"emu_ir_out", "emu_ir_in"},         // cartridge port (HuC1/HuC3)
}

// irExchange shows each core the partner's current light. Both
// lights are read before either is shown, so neither side is a
// slice ahead of the other.
func irExchange(c1, c2 irCore) {
	for _, port := range irPorts {
		out, in := port[0], port[1]
		if !c1.Has(out) || !c1.Has(in) || !c2.Has(out) || !c2.Has(in) {
			continue
		}
		l1 := c1.Call(out)
		l2 := c2.Call(out)
		c1.Call(in, l2)
		c2.Call(in, l1)
	}
}

// irRelease stops showing partner light to a core that stays
// running after link play ends: the console port goes back to the
// emu_set_ir blink (a negative light) and the cartridge port goes
// dark. Without this the last partner light would stay lit.
func irRelease(c irCore) {
	if c == nil {
		return
	}
	if c.Has("emu_cgb_ir_in") {
		c.Call("emu_cgb_ir_in", ^uintptr(0)) // -1: back to the blink
	}
	if c.Has("emu_ir_in") {
		c.Call("emu_ir_in", 0)
	}
}
