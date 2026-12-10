package main

import "testing"

// The per-kind default mappings (fix37): XInput uses the D-pad and
// B = A / A = B, DS4 uses the hat and Cross = A / Circle = B.
func TestPadMapDefaults(t *testing.T) {
	wantX := [8]int{303, 302, 300, 301, 313, 312, 305, 304}
	if got := defaultXInputMap(); got != wantX {
		t.Errorf("defaultXInputMap = %v, want %v", got, wantX)
	}
	wantDS4 := [8]int{101, 103, 100, 102, 401, 402, 408, 409}
	if got := defaultDS4Map(); got != wantDS4 {
		t.Errorf("defaultDS4Map = %v, want %v", got, wantDS4)
	}
	if got := padMapDefaultForID("xinput#1"); got != wantX {
		t.Errorf("padMapDefaultForID(xinput#1) = %v, want %v", got, wantX)
	}
	if got := padMapDefaultForID("xinput:\\\\?\\hid#vid_045e"); got != wantX {
		t.Errorf("padMapDefaultForID(xinput:...) = %v, want %v", got, wantX)
	}
	if got := padMapDefaultForID("ds4:\\\\?\\hid#vid_054c"); got != wantDS4 {
		t.Errorf("padMapDefaultForID(ds4:...) = %v, want %v", got, wantDS4)
	}
	if got := padMapDefaultForID("dinput:Pad"); got != defaultPadMap() {
		t.Errorf("padMapDefaultForID(dinput:Pad) = %v, want DirectInput default", got)
	}
	if got := padMapDefaultForID(""); got != defaultPadMap() {
		t.Errorf("padMapDefaultForID(\"\") = %v, want DirectInput default", got)
	}
}

// padSrcValid accepts the fix37 source ranges and still rejects
// values outside every range.
func TestPadSrcValidFix37(t *testing.T) {
	for _, src := range []int{300, 303, 315, 320, 327, 330, 331, 400, 413} {
		if !padSrcValid(src) {
			t.Errorf("padSrcValid(%d) = false, want true", src)
		}
	}
	for _, src := range []int{32, 99, 104, 199, 204, 299, 316, 328, 332, 399, 414, 500} {
		if padSrcValid(src) {
			t.Errorf("padSrcValid(%d) = true, want false", src)
		}
	}
}
