package main

import "testing"

// A neutral DS4 state: hat 8, sticks centred.
func neutralDS4() ps4State {
	return ps4State{hat: 8, lx: 128, ly: 128, rx: 128, ry: 128}
}

// The default DS4 map drives the functions from the hat and the
// face buttons, and the left stick still drives directions on top
// of the mapping (the fallback, as in ps4Bits).
func TestPS4MapApply(t *testing.T) {
	m := defaultDS4Map()
	if k, ff := ps4MapApply(m, ps4State{hat: 2, lx: 128, ly: 128}); k != ps4BitRight || ff {
		t.Errorf("map hat E = %08b,%v, want right,false", k, ff)
	}
	if k, _ := ps4MapApply(m, ps4State{hat: 8, cross: true, lx: 128, ly: 128}); k != ps4BitA {
		t.Errorf("map Cross = %08b, want A", k)
	}
	if k, _ := ps4MapApply(m, ps4State{hat: 8, circle: true, lx: 128, ly: 128}); k != ps4BitB {
		t.Errorf("map Circle = %08b, want B", k)
	}
	if k, _ := ps4MapApply(m, ps4State{hat: 8, share: true, lx: 128, ly: 128}); k != ps4BitSelect {
		t.Errorf("map Share = %08b, want select", k)
	}
	if k, _ := ps4MapApply(m, ps4State{hat: 8, options: true, lx: 128, ly: 128}); k != ps4BitStart {
		t.Errorf("map Options = %08b, want start", k)
	}
	if k, _ := ps4MapApply(m, ps4State{hat: 8, lx: 128, ly: 0}); k != ps4BitUp {
		t.Errorf("map stick up = %08b, want up (stick fallback)", k)
	}
	// Diagonal hat sets both directions.
	if k, _ := ps4MapApply(m, ps4State{hat: 1, lx: 128, ly: 128}); k != ps4BitUp|ps4BitRight {
		t.Errorf("map hat NE = %08b, want up|right", k)
	}
	// A remapped A: Triangle drives A, Cross no longer does.
	m2 := m
	m2[4] = padSrcDS4Triangle
	if k, _ := ps4MapApply(m2, ps4State{hat: 8, triangle: true, lx: 128, ly: 128}); k != ps4BitA {
		t.Errorf("remapped A (Triangle) = %08b, want A", k)
	}
	if k, _ := ps4MapApply(m2, ps4State{hat: 8, cross: true, lx: 128, ly: 128}); k != 0 {
		t.Errorf("remapped A, Cross pressed = %08b, want 0", k)
	}
	// R2 is fast-forward regardless of the mapping.
	if _, ff := ps4MapApply(m, ps4State{hat: 8, r2: true, lx: 128, ly: 128}); !ff {
		t.Errorf("map R2: ff = false, want true")
	}
	// Unassigned everywhere reads as nothing.
	empty := [8]int{-1, -1, -1, -1, -1, -1, -1, -1}
	s := neutralDS4()
	s.square, s.cross, s.circle, s.triangle = true, true, true, true
	if k, _ := ps4MapApply(empty, s); k != 0 {
		t.Errorf("map unassigned, all buttons = %08b, want 0", k)
	}
}

// The remap capture detects a newly pressed hat direction, button,
// or stick direction, and ignores a button that was already held.
// The accelerometer is not a source: tilting the pad must not
// assign anything.
func TestPS4DetectNewPress(t *testing.T) {
	prev := neutralDS4()
	cur := neutralDS4()
	cur.hat = 0
	if src, found := ps4DetectNewPress(cur, prev); !found || src != padSrcPOVUp {
		t.Errorf("detect hat N = (%d,%v), want (100,true)", src, found)
	}
	cur = neutralDS4()
	cur.cross = true
	if src, found := ps4DetectNewPress(cur, prev); !found || src != padSrcDS4Cross {
		t.Errorf("detect Cross = (%d,%v), want (401,true)", src, found)
	}
	cur = neutralDS4()
	cur.touch = true
	if src, found := ps4DetectNewPress(cur, prev); !found || src != padSrcDS4Touch {
		t.Errorf("detect touchpad = (%d,%v), want (413,true)", src, found)
	}
	cur = neutralDS4()
	cur.ly = 0
	if src, found := ps4DetectNewPress(cur, prev); !found || src != padSrcAxisUp {
		t.Errorf("detect stick up = (%d,%v), want (202,true)", src, found)
	}
	held := neutralDS4()
	held.cross = true
	if _, found := ps4DetectNewPress(held, held); found {
		t.Errorf("detect held Cross: found = true, want false")
	}
	tilted := neutralDS4()
	tilted.ax, tilted.ay, tilted.az = 8192, 0, 0
	tilted.hasAccel = true
	if _, found := ps4DetectNewPress(tilted, prev); found {
		t.Errorf("detect tilt: found = true, want false (gyro is not a button source)")
	}
}

// Hat diagonals set both directions; neutral sets none.
func TestPS4HatBits(t *testing.T) {
	if up, right, down, left := ps4HatBits(5); !down || !left || up || right {
		t.Errorf("hat SW = (%v,%v,%v,%v), want down+left", up, right, down, left)
	}
	if up, right, down, left := ps4HatBits(8); up || right || down || left {
		t.Errorf("hat neutral = (%v,%v,%v,%v), want none", up, right, down, left)
	}
}

// Triangle and Square were turbo A / B until 2026-12-26; they are X and Y
// of a Super Famicom controller now and must not press A or B.
func TestDS4NoTurbo(t *testing.T) {
	if k, _ := ps4Bits(ps4State{triangle: true, square: true, hat: 8, lx: 128, ly: 128}); k != 0 {
		t.Fatalf("triangle and square press %02X", k)
	}
	if k, _ := ps4Bits(ps4State{cross: true, circle: true, hat: 8, lx: 128, ly: 128}); k != ps4BitA|ps4BitB {
		t.Fatalf("cross and circle press %02X", k)
	}
}
