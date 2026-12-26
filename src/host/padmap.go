// Per-device pad button mappings (fix37: XInput and DS4 too).
//
// This file has no build tag: the source-code constants and the
// per-kind default mappings are pure data, so the Linux test run
// exercises them too (the Windows-only parts — labels, device
// lookup, capture — live in dinput.go / padselect.go).
//
// A pad mapping assigns each of the 8 Game Boy functions (bit index
// 0 = Right, 1 = Left, 2 = Up, 3 = Down, 4 = A, 5 = B, 6 = Select,
// 7 = Start — the same order as Config.Keys) a source code. The
// meaning of a code depends on the device kind (the mapping is
// stored per device identity, and the read path dispatches on the
// kind, so codes never collide across kinds in practice):
//
//	-1        unassigned (the function has no input)
//	0..31     DirectInput button index (bit in dwButtons)
//	100..103  D-pad direction, all kinds (100 = up, 101 = right,
//	          102 = down, 103 = left): DirectInput POV, DS4 hat.
//	          XInput's D-pad is part of wButtons, so it uses
//	          300..303 instead.
//	200..203  left-stick direction (200 = X- left, 201 = X+ right,
//	          202 = Y- up, 203 = Y+ down): DirectInput X/Y axes,
//	          XInput / DS4 left stick. The label differs per kind
//	          ("X軸 左" vs "左スティック 左", see padSrcLabelKind).
//	300..315  XInput wButtons bit index (300 = DPadUp, 301 = DPadDown,
//	          302 = DPadLeft, 303 = DPadRight, 304 = Start,
//	          305 = Back, 306 = LeftThumb, 307 = RightThumb,
//	          308 = LB, 309 = RB, 312 = A, 313 = B, 314 = X,
//	          315 = Y; bits 10-11 are unused by XInput)
//	320..323  XInput left stick (same order as 200..203)
//	324..327  XInput right stick (same order as 200..203)
//	330       XInput LT (analogue > 128)
//	331       XInput RT (analogue > 128)
//	400..413  DS4 button (400 = Square, 401 = Cross, 402 = Circle,
//	          403 = Triangle, 404 = L1, 405 = R1, 406 = L2, 407 = R2,
//	          408 = Share, 409 = Options, 410 = L3, 411 = R3,
//	          412 = PS, 413 = touchpad click). The DS4 hat uses
//	          100..103 and the left stick 200..203 (above).
//
// The mapping is stored per device identity (xinput:<path> /
// xinput#<n> / ds4:<path> / dinput:<name> / dinput#<n>) in config.ini
// (padmap= lines, see config.go). A device with no stored mapping
// reads through its legacy fixed mapping (readPad / ps4Bits), so a
// user who never opens the remap UI sees no behaviour change at
// all; the per-kind defaults below are only the base the dialog
// shows (and saves from) once the user remaps anything.

package main

// padKind is which input API a device belongs to. Moved here from
// padselect.go (fix37) so the untagged mapping logic can switch on
// it; padselect.go still owns padDevice and the dialog.
type padKind int

const (
	padXInput padKind = iota
	padDS4
	padDirectInput // DirectInput (WinMM) joystick, 0.8.7
)

const (
	padSrcUnassigned = -1
	padSrcPOVUp      = 100
	padSrcPOVRight   = 101
	padSrcPOVDown    = 102
	padSrcPOVLeft    = 103
	// Axis / left-stick directions (200-203): X/Y axes reported as
	// a D-pad (Saturn-style pads report the D-pad as axes, not POV),
	// XInput / DS4 left stick.
	padSrcAxisLeft  = 200
	padSrcAxisRight = 201
	padSrcAxisUp    = 202
	padSrcAxisDown  = 203
	// XInput sources (fix37).
	padSrcXInputBase   = 300 // 300..315: wButtons bit index
	padSrcXStickLLeft  = 320
	padSrcXStickLRight = 321
	padSrcXStickLUp    = 322
	padSrcXStickLDown  = 323
	padSrcXStickRLeft  = 324
	padSrcXStickRRight = 325
	padSrcXStickRUp    = 326
	padSrcXStickRDown  = 327
	padSrcXLT          = 330
	padSrcXRT          = 331
	// DS4 button sources (fix37). The hat uses 100..103 and the
	// left stick 200..203 (above).
	padSrcDS4Square   = 400
	padSrcDS4Cross    = 401
	padSrcDS4Circle   = 402
	padSrcDS4Triangle = 403
	padSrcDS4L1       = 404
	padSrcDS4R1       = 405
	padSrcDS4L2       = 406
	padSrcDS4R2       = 407
	padSrcDS4Share    = 408
	padSrcDS4Options  = 409
	padSrcDS4L3       = 410
	padSrcDS4R3       = 411
	padSrcDS4PS       = 412
	padSrcDS4Touch    = 413
)

// padPressSrc is one candidate source for the remap wizard's
// "press a button to assign it" detection: a source code with its
// current and previous active state. The DirectInput (dinput.go)
// and DS4 (ps4parse.go) detectors build these in their own
// priority order; firstNewPress picks the first newly active one,
// which is the whole shared rule.
type padPressSrc struct {
	src    int
	active bool
	was    bool
}

func firstNewPress(srcs []padPressSrc) (int, bool) {
	for _, s := range srcs {
		if s.active && !s.was {
			return s.src, true
		}
	}
	return 0, false
}

// dirBits packs four direction states into Game Boy button bits
// (Right = bit 0, Left = bit 1, Up = bit 2, Down = bit 3; the
// ps4Bit*/xinputBit* constants are these same values).
func dirBits(up, right, down, left bool) uint32 {
	var k uint32
	if right {
		k |= 1 << 0
	}
	if left {
		k |= 1 << 1
	}
	if up {
		k |= 1 << 2
	}
	if down {
		k |= 1 << 3
	}
	return k
}

// padMapBits is the shared mapping application for all three pad
// kinds: each mapped source that is active sets its function bit,
// and the stick/axis directions drive the direction bits on top of
// the mapping. The fast-forward rule stays with each caller.
func padMapBits(m [8]int, active func(src int) bool, up, right, down, left bool) uint32 {
	var k uint32
	for i, src := range m {
		if active(src) {
			k |= 1 << uint(i)
		}
	}
	return k | dirBits(up, right, down, left)
}

// dirSrcActive reports one direction source's state. dirs is in
// source-code order starting at base: POV/hat codes run
// up/right/down/left, axis/stick codes run left/right/up/down, so
// each caller lists its four states in its own code order.
func dirSrcActive(src, base int, dirs [4]bool) bool {
	if src < base || src > base+3 {
		return false
	}
	return dirs[src-base]
}

// defaultPadMap is the mapping used when a DirectInput device has no
// stored remap: POV for the D-pad, button 0 = B, button 1 = A,
// button 2 = Select, button 3 = Start. It is a guess (layouts differ
// per model); the remap UI exists to fix it per device.
func defaultPadMap() [8]int {
	return [8]int{
		padSrcPOVRight, // Right
		padSrcPOVLeft,  // Left
		padSrcPOVUp,    // Up
		padSrcPOVDown,  // Down
		1,              // A
		0,              // B
		2,              // Select
		3,              // Start
	}
}

// defaultXInputMap is the mapping the dialog shows for an XInput
// device with no stored remap (fix37): the D-pad for directions,
// B = A, A = B (the same positional choice as the legacy fixed
// mapping in readPad), Back = Select, Start = Start. The legacy
// mapping also lets Y act as A and X as B, and the left stick drive
// directions; those stay live until the user remaps anything, at
// which point the stored map (based on this default) takes over —
// see padKeysForPlayer.
func defaultXInputMap() [8]int {
	return [8]int{
		padSrcXInputBase + 3,  // Right: DPadRight
		padSrcXInputBase + 2,  // Left: DPadLeft
		padSrcXInputBase + 0,  // Up: DPadUp
		padSrcXInputBase + 1,  // Down: DPadDown
		padSrcXInputBase + 13, // A: B button
		padSrcXInputBase + 12, // B: A button
		padSrcXInputBase + 5,  // Select: Back
		padSrcXInputBase + 4,  // Start: Start
	}
}

// defaultDS4Map is the mapping the dialog shows for a DualShock 4
// with no stored remap (fix37): the hat for directions,
// Cross = A, Circle = B, Share = Select, Options = Start — the
// primary (non-turbo) part of the legacy fixed mapping in ps4Bits.
// The legacy mapping also lets Triangle act as turbo A, Square as
// turbo B, and the left stick drive directions; those stay live
// until the user remaps anything, at which point the stored map
// (based on this default) takes over — see padKeysForPlayer.
func defaultDS4Map() [8]int {
	return [8]int{
		padSrcPOVRight,   // Right: hat right
		padSrcPOVLeft,    // Left: hat left
		padSrcPOVUp,      // Up: hat up
		padSrcPOVDown,    // Down: hat down
		padSrcDS4Cross,   // A: Cross
		padSrcDS4Circle,  // B: Circle
		padSrcDS4Share,   // Select: Share
		padSrcDS4Options, // Start: Options
	}
}

// padMapDefaultForID returns the default mapping for a device
// identity (the kind comes from parsePadID, so an unknown or empty
// identity falls back to the DirectInput default).
func padMapDefaultForID(id string) [8]int {
	kind, _, ok := parsePadID(id)
	if !ok {
		return defaultPadMap()
	}
	switch kind {
	case "xinput", "xinput-index":
		return defaultXInputMap()
	case "ds4":
		return defaultDS4Map()
	default:
		return defaultPadMap()
	}
}

// L/R/X/Y defaults: index 0 = L, 1 = R, 2 = X, 3 = Y. These are
// buttons of a Super Famicom controller, not Game Boy functions, and
// are used on SGB / SGB2 only. The read path uses the stored PadMapsX entry when the
// device has one, else this default; the dialog shows this default
// as the base for editing (same pattern as the 8-button maps).
func defaultPadMapX() [4]int {
	// DirectInput: buttons 4-7 (the shoulder/face buttons past
	// A/B/Select/Start on most pads). A guess like the 8-button
	// default; the remap UI exists to fix it per device.
	return [4]int{4, 5, 6, 7}
}

func defaultXInputMapX() [4]int {
	return [4]int{
		padSrcXInputBase + 8,  // L: LB
		padSrcXInputBase + 9,  // R: RB
		padSrcXInputBase + 14, // X: X button
		padSrcXInputBase + 15, // Y: Y button
	}
}

func defaultDS4MapX() [4]int {
	// Triangle and square are the turbo A / B of an unmapped DS4, so X
	// and Y start empty.
	return [4]int{padSrcDS4L1, padSrcDS4R1, -1, -1}
}

// padMapXDefaultForID returns the default L/R/X/Y mapping for a
// device identity (same kind dispatch as padMapDefaultForID).
func padMapXDefaultForID(id string) [4]int {
	kind, _, ok := parsePadID(id)
	if !ok {
		return defaultPadMapX()
	}
	switch kind {
	case "xinput", "xinput-index":
		return defaultXInputMapX()
	case "ds4":
		return defaultDS4MapX()
	default:
		return defaultPadMapX()
	}
}

// Bits of the Game Boy buttons (emu_set_input).
const (
	btnRight = 1 << iota
	btnLeft
	btnUp
	btnDown
	btnA
	btnB
	btnSelect
	btnStart
)
