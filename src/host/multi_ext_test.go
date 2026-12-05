package main

// Several cartridge extensions loaded at once (Rico's request, 2026-12-05).

import "testing"

// refuseCore is a fake core that refuses specific tables.
type refuseCore struct {
	fakeCartCore
	refuse map[uintptr]bool
}

func (f *refuseCore) Call(name string, args ...uintptr) uintptr {
	if name == "emu_cart_attach" && len(args) > 0 && f.refuse[args[0]] {
		f.calls = append(f.calls, fakeCartCall{name, args})
		return 0
	}
	return f.fakeCartCore.Call(name, args...)
}

func lastAttachArg(calls []fakeCartCall) uintptr {
	for i := len(calls) - 1; i >= 0; i-- {
		if calls[i].name == "emu_cart_attach" {
			return calls[i].args[0]
		}
	}
	return 0xDEAD
}

func romOf(t byte) []byte { d := make([]byte, 0x200); d[0x147] = t; return d }

func newMultiCore() *fakeCartCore {
	return &fakeCartCore{
		has:        map[string]bool{"emu_cart_attach": true, "emu_cart_api_version": true, "emu_cart_builtin": true},
		apiVersion: 1, attachRet: 1,
		builtin: map[byte]bool{0x01: true, 0x19: true},
	}
}

// Two extensions for different types: each ROM open attaches the right one, and a
// built-in or unhandled type detaches, in any order of opens.
func TestTwoExtensionsSwitching(t *testing.T) {
	mbc7 := fakeExt(1, 0x7000, 0x22)
	mbc7.name = "cart_mbc7.dll"
	tpl := fakeExt(1, 0xEE00, 0xEE)
	tpl.name = "cart_template.dll"
	exts := []*cartExt{mbc7, tpl}
	core := newMultiCore()
	seq := []struct {
		ty   byte
		want *cartExt
		arg  uintptr
	}{
		{0x22, mbc7, 0x7000}, {0xEE, tpl, 0xEE00}, {0x22, mbc7, 0x7000},
		{0x01, nil, 0}, {0xEE, tpl, 0xEE00}, {0xFC, nil, 0}, {0xEE, tpl, 0xEE00}, {0x19, nil, 0},
	}
	for i, s := range seq {
		got, _ := attachCartExtForROM(core, exts, romOf(s.ty))
		if got != s.want || lastAttachArg(core.calls) != s.arg {
			t.Fatalf("open %d (type $%02X): got %v / attach %#x, want %v / %#x", i, s.ty, got, lastAttachArg(core.calls), s.want, s.arg)
		}
	}
}

// Two extensions claiming the same type: the first in load order (file name order) wins.
func TestDuplicateTypeFirstWins(t *testing.T) {
	a := fakeExt(1, 0xA000, 0x22)
	b := fakeExt(1, 0xB000, 0x22)
	core := newMultiCore()
	if got, _ := attachCartExtForROM(core, []*cartExt{a, b}, romOf(0x22)); got != a || lastAttachArg(core.calls) != 0xA000 {
		t.Fatalf("duplicate: got %v attach %#x, want the first", got, lastAttachArg(core.calls))
	}
}

// An extension claiming a built-in type is never attached for it.
func TestExtensionCannotOverrideBuiltin(t *testing.T) {
	greedy := fakeExt(1, 0x6000, 0x01, 0x22)
	core := newMultiCore()
	if got, _ := attachCartExtForROM(core, []*cartExt{greedy}, romOf(0x01)); got != nil || lastAttachArg(core.calls) != 0 {
		t.Fatalf("built-in 0x01: got %v attach %#x, want nil / detach", got, lastAttachArg(core.calls))
	}
	if got, _ := attachCartExtForROM(core, []*cartExt{greedy}, romOf(0x22)); got != greedy {
		t.Fatalf("its own non-built-in type must still attach")
	}
}

// A refused extension leaves nothing attached and does not affect the other extension.
func TestRefusedExtensionDoesNotAffectOthers(t *testing.T) {
	bad := fakeExt(1, 0xBAD0, 0xEE)
	good := fakeExt(1, 0x7000, 0x22)
	core := &refuseCore{fakeCartCore: *newMultiCore(), refuse: map[uintptr]bool{0xBAD0: true}}
	exts := []*cartExt{bad, good}
	if got, _ := attachCartExtForROM(core, exts, romOf(0xEE)); got != nil || lastAttachArg(core.calls) != 0 {
		t.Fatalf("refused: got %v attach %#x", got, lastAttachArg(core.calls))
	}
	if got, _ := attachCartExtForROM(core, exts, romOf(0x22)); got != good || lastAttachArg(core.calls) != 0x7000 {
		t.Fatalf("other extension after a refusal: got %v attach %#x", got, lastAttachArg(core.calls))
	}
}
