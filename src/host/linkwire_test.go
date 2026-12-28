package main

import (
	"fmt"
	"testing"
)

// wireCore answers emu_run_slice with a list and writes down the rest.
type wireCore struct {
	slices []uintptr
	peek   uintptr
	log    string
}

func (c *wireCore) Call(name string, args ...uintptr) uintptr {
	switch name {
	case "emu_run_slice":
		c.log += fmt.Sprint("run", args[0], " ")
		v := c.slices[0]
		c.slices = c.slices[1:]
		return v
	case "emu_link_peek":
		return c.peek
	case "emu_link_set_in":
		c.log += fmt.Sprintf("in%02X ", args[0])
	case "emu_link_receive":
		c.log += fmt.Sprintf("rx%02X ", args[0])
	}
	return 0
}

// After a load the byte is answered before the core goes on by one step.
func TestLinkResume(t *testing.T) {
	a, b := &wireCore{slices: []uintptr{0x5A01}}, &wireCore{slices: []uintptr{0}, peek: 0x1C3}
	w := linkWire{-1, -1}
	w.resume(a, b)
	if a.log != "run0 inC3 " || b.log != "run0 " || w != (linkWire{0x5A, -1}) {
		t.Fatalf("%q %q %v", a.log, b.log, w)
	}
	w.exchange(a, b, 0x5A02, 0) // finished: 2P gets the byte, once
	w.exchange(a, b, 0x5A02, 0)
	if b.log != "run0 rx5A " || w.pend1 != -1 {
		t.Fatalf("%q %v", b.log, w)
	}
}

// The other way round, and a partner that does not wait.
func TestLinkResume2P(t *testing.T) {
	a, b := &wireCore{slices: []uintptr{0}, peek: 0x0C3}, &wireCore{slices: []uintptr{0x7701}}
	w := linkWire{-1, -1}
	w.resume(a, b)
	if b.log != "run0 inFF " || w != (linkWire{-1, 0x77}) {
		t.Fatalf("%q %v", b.log, w)
	}
}

// Nothing was on its way (or an older core, which answers 0): no change.
func TestLinkResumeQuiet(t *testing.T) {
	a, b := &wireCore{slices: []uintptr{0}}, &wireCore{slices: []uintptr{0}}
	w := linkWire{-1, -1}
	w.resume(a, b)
	if a.log != "run0 " || b.log != "run0 " || w != (linkWire{-1, -1}) {
		t.Fatalf("%q %q %v", a.log, b.log, w)
	}
}
