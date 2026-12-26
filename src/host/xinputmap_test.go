package main

import "testing"

// The XInput legacy mapping (xinputLegacyKeys) must match the old
// readPad exactly: D-pad or left stick drives directions, B/Y act
// as A, A/X act as B, Start = Start, Back = Select, RT =
// fast-forward.
func TestXInputLegacyKeys(t *testing.T) {
	if k, ff := xinputLegacyKeys(xinputState{Buttons: 0x0001}, false); k != xinputBitUp || ff {
		t.Errorf("legacy DPadUp = %08b,%v, want up,false", k, ff)
	}
	if k, _ := xinputLegacyKeys(xinputState{Buttons: 0x0008}, false); k != xinputBitRight {
		t.Errorf("legacy DPadRight = %08b, want right", k)
	}
	if k, _ := xinputLegacyKeys(xinputState{Buttons: 0x2000}, false); k != xinputBitA {
		t.Errorf("legacy B = %08b, want A", k)
	}
	if k, _ := xinputLegacyKeys(xinputState{Buttons: 0x8000}, false); k != xinputBitA {
		t.Errorf("legacy Y = %08b, want A", k)
	}
	if k, _ := xinputLegacyKeys(xinputState{Buttons: 0x1000}, false); k != xinputBitB {
		t.Errorf("legacy A = %08b, want B", k)
	}
	if k, _ := xinputLegacyKeys(xinputState{Buttons: 0x4000}, false); k != xinputBitB {
		t.Errorf("legacy X = %08b, want B", k)
	}
	if k, _ := xinputLegacyKeys(xinputState{Buttons: 0x0010}, false); k != xinputBitStart {
		t.Errorf("legacy Start = %08b, want start", k)
	}
	if k, _ := xinputLegacyKeys(xinputState{Buttons: 0x0020}, false); k != xinputBitSelect {
		t.Errorf("legacy Back = %08b, want select", k)
	}
	if k, _ := xinputLegacyKeys(xinputState{LY: 20000}, false); k != xinputBitUp {
		t.Errorf("legacy LY+ = %08b, want up", k)
	}
	if k, _ := xinputLegacyKeys(xinputState{LX: -20000}, false); k != xinputBitLeft {
		t.Errorf("legacy LX- = %08b, want left", k)
	}
	if _, ff := xinputLegacyKeys(xinputState{RT: 200}, false); !ff {
		t.Errorf("legacy RT 200: ff = false, want true")
	}
	if _, ff := xinputLegacyKeys(xinputState{RT: 100}, false); ff {
		t.Errorf("legacy RT 100: ff = true, want false")
	}
}

// The default XInput map drives the functions from the D-pad and
// the face buttons, and the left stick still drives directions on
// top of the mapping (the fallback, as in padMapApply).
func TestXInputMapApply(t *testing.T) {
	m := defaultXInputMap()
	if k, ff := xinputMapApply(m, xinputState{Buttons: 0x0008}); k != xinputBitRight || ff {
		t.Errorf("map DPadRight = %08b,%v, want right,false", k, ff)
	}
	if k, _ := xinputMapApply(m, xinputState{Buttons: 0x1000}); k != xinputBitB {
		t.Errorf("map A button = %08b, want B", k)
	}
	if k, _ := xinputMapApply(m, xinputState{Buttons: 0x2000}); k != xinputBitA {
		t.Errorf("map B button = %08b, want A", k)
	}
	if k, _ := xinputMapApply(m, xinputState{LY: 20000}); k != xinputBitUp {
		t.Errorf("map LY+ = %08b, want up (stick fallback)", k)
	}
	// A remapped A: X button (bit 14) drives A.
	m2 := m
	m2[4] = padSrcXInputBase + 14
	if k, _ := xinputMapApply(m2, xinputState{Buttons: 0x4000}); k != xinputBitA {
		t.Errorf("remapped A (X button) = %08b, want A", k)
	}
	if k, _ := xinputMapApply(m2, xinputState{Buttons: 0x2000}); k != 0 {
		t.Errorf("remapped A, B button pressed = %08b, want 0", k)
	}
	// Right stick right drives Right when mapped, and RT is
	// fast-forward regardless of the mapping.
	m3 := m
	m3[0] = padSrcXStickRRight
	if k, _ := xinputMapApply(m3, xinputState{RX: 20000}); k != xinputBitRight {
		t.Errorf("remapped Right (right stick) = %08b, want right", k)
	}
	if _, ff := xinputMapApply(m, xinputState{RT: 200}); !ff {
		t.Errorf("map RT 200: ff = false, want true")
	}
	// Unassigned everywhere reads as nothing, even with all inputs.
	empty := [8]int{-1, -1, -1, -1, -1, -1, -1, -1}
	if k, _ := xinputMapApply(empty, xinputState{Buttons: 0xFFFF, LT: 255, RT: 0, LX: 0, LY: 0, RX: 0, RY: 0}); k != 0 {
		t.Errorf("map unassigned, all buttons = %08b, want 0", k)
	}
}

// The remap capture detects a newly pressed button / stick /
// trigger, and ignores a button that was already held.
func TestXInputDetectNewPress(t *testing.T) {
	zero := xinputState{}
	if src, found := xinputDetectNewPress(xinputState{Buttons: 0x1000}, zero); !found || src != padSrcXInputBase+12 {
		t.Errorf("detect A press = (%d,%v), want (312,true)", src, found)
	}
	if _, found := xinputDetectNewPress(xinputState{Buttons: 0x1000}, xinputState{Buttons: 0x1000}); found {
		t.Errorf("detect held A: found = true, want false")
	}
	if src, found := xinputDetectNewPress(xinputState{LY: 20000}, zero); !found || src != padSrcXStickLUp {
		t.Errorf("detect left stick up = (%d,%v), want (322,true)", src, found)
	}
	if src, found := xinputDetectNewPress(xinputState{RX: -20000}, zero); !found || src != padSrcXStickRLeft {
		t.Errorf("detect right stick left = (%d,%v), want (324,true)", src, found)
	}
	if src, found := xinputDetectNewPress(xinputState{LT: 200}, zero); !found || src != padSrcXLT {
		t.Errorf("detect LT = (%d,%v), want (330,true)", src, found)
	}
	if src, found := xinputDetectNewPress(xinputState{RT: 200}, zero); !found || src != padSrcXRT {
		t.Errorf("detect RT = (%d,%v), want (331,true)", src, found)
	}
	if _, found := xinputDetectNewPress(xinputState{LY: 1000}, zero); found {
		t.Errorf("detect small stick deflection: found = true, want false")
	}
}

// In an SGB game X and Y are no Game Boy buttons; everything else stays.
func TestXInputLegacySFC(t *testing.T) {
	for bit := uint16(1); bit != 0; bit <<= 1 {
		plain, _ := xinputLegacyKeys(xinputState{Buttons: bit}, false)
		sfc, _ := xinputLegacyKeys(xinputState{Buttons: bit}, true)
		want := plain
		if bit == 0x4000 || bit == 0x8000 {
			want = 0
		}
		if sfc != want {
			t.Errorf("button %#x: %#x, want %#x", bit, sfc, want)
		}
	}
}
