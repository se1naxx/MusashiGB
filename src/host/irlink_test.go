package main

import (
	"fmt"
	"testing"
)

// irFakeCore answers the infrared exports and writes down the rest.
type irFakeCore struct {
	has  map[string]bool
	cgb  uintptr // emu_cgb_ir_out answer
	cart uintptr // emu_ir_out answer
	log  string
}

func newIRFake(cgb, cart uintptr) *irFakeCore {
	return &irFakeCore{
		has: map[string]bool{
			"emu_cgb_ir_out": true, "emu_cgb_ir_in": true,
			"emu_ir_out": true, "emu_ir_in": true,
		},
		cgb: cgb, cart: cart,
	}
}

func (c *irFakeCore) Has(name string) bool { return c.has[name] }

func (c *irFakeCore) Call(name string, args ...uintptr) uintptr {
	switch name {
	case "emu_cgb_ir_out":
		return c.cgb
	case "emu_ir_out":
		return c.cart
	case "emu_cgb_ir_in":
		if args[0] == ^uintptr(0) {
			c.log += "cgbIn-1 "
		} else {
			c.log += fmt.Sprintf("cgbIn%d ", args[0])
		}
	case "emu_ir_in":
		c.log += fmt.Sprintf("cartIn%d ", args[0])
	default:
		c.log += name + " "
	}
	return 0
}

// Each side sees the partner's light on both ports, not its own.
func TestIRExchange(t *testing.T) {
	a, b := newIRFake(1, 0), newIRFake(0, 1)
	irExchange(a, b)
	if a.log != "cgbIn0 cartIn1 " || b.log != "cgbIn1 cartIn0 " {
		t.Fatalf("a %q b %q", a.log, b.log)
	}
}

// An older core without the exports is left alone, port by port:
// the console port still couples when only the cartridge one is
// missing, and nothing is called when both are missing.
func TestIRExchangeOlderCore(t *testing.T) {
	a, b := newIRFake(1, 1), newIRFake(0, 0)
	delete(b.has, "emu_ir_out")
	irExchange(a, b)
	if a.log != "cgbIn0 " || b.log != "cgbIn1 " {
		t.Fatalf("a %q b %q", a.log, b.log)
	}
	a, b = newIRFake(1, 1), &irFakeCore{has: map[string]bool{}}
	irExchange(a, b)
	if a.log != "" || b.log != "" {
		t.Fatalf("a %q b %q", a.log, b.log)
	}
}

// Ending link play releases the console port back to the blink
// and darkens the cartridge port; a nil core is fine.
func TestIRRelease(t *testing.T) {
	a := newIRFake(1, 1)
	irRelease(a)
	if a.log != "cgbIn-1 cartIn0 " {
		t.Fatalf("%q", a.log)
	}
	irRelease(nil)
}
