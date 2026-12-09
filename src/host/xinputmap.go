// XInput state mapping (fix37: XInput button remapping).
//
// This file has no build tag: the state decoding and the mapping
// apply/detect logic are pure, so the Linux test run exercises them
// too (the Windows-only part — calling XInputGetState — is
// xinputReadRaw in xinput.go).
//
// xinputState mirrors XINPUT_STATE exactly (16 bytes): DWORD
// dwPacketNumber, WORD wButtons, BYTE bLeftTrigger, BYTE
// bRightTrigger, SHORT sThumbLX/LY/RX/RY. wButtons bits are the
// standard XINPUT_GAMEPAD values (0x0001 DPadUp, 0x0002 DPadDown,
// 0x0004 DPadLeft, 0x0008 DPadRight, 0x0010 Start, 0x0020 Back,
// 0x0040 LeftThumb, 0x0080 RightThumb, 0x0100 LB, 0x0200 RB,
// 0x1000 A, 0x2000 B, 0x4000 X, 0x8000 Y; bits 0x0400/0x0800 are
// unused).
//
// The Game Boy button bits returned here mirror main.go's btn*
// constants (btnRight = 1<<0, btnLeft = 1<<1, btnUp = 1<<2,
// btnDown = 1<<3, btnA = 1<<4, btnB = 1<<5, btnSelect = 1<<6,
// btnStart = 1<<7), the same pattern as ps4parse.go's ps4Bit*
// constants, so the mapped bits are identical to the other input
// paths' output.

package main

// xinputBit* mirror main.go's button bits.
const (
	xinputBitRight  = 1 << 0
	xinputBitLeft   = 1 << 1
	xinputBitUp     = 1 << 2
	xinputBitDown   = 1 << 3
	xinputBitA      = 1 << 4
	xinputBitB      = 1 << 5
	xinputBitSelect = 1 << 6
	xinputBitStart  = 1 << 7
)

// xinputState is one XInputGetState result (XINPUT_STATE layout).
type xinputState struct {
	Packet  uint32
	Buttons uint16
	LT, RT  uint8
	LX, LY  int16
	RX, RY  int16
}

// xinputStickThreshold is the thumbstick deflection that counts as a
// direction press. Same value as the legacy readPad (16000 on a
// +/-32768 stick) and as joyAxisThreshold for DirectInput axes.
const xinputStickThreshold = 16000

// xinputTriggerThreshold is the analogue trigger deflection that
// counts as pressed. Same value as the legacy readPad fast-forward
// threshold (RT > 128) and as ps4R2FF for the DS4.
const xinputTriggerThreshold = 128

// xinputStickBits converts thumbstick positions to the four D-pad
// direction bits. The stick rests at 0; positive Y is up, positive
// X is right (XInput convention, same as the legacy readPad).
func xinputStickBits(x, y int16) (up, right, down, left bool) {
	up = y > xinputStickThreshold
	down = y < -xinputStickThreshold
	left = x < -xinputStickThreshold
	right = x > xinputStickThreshold
	return up, right, down, left
}

// xinputLegacyKeys converts an XInput state to Game Boy button bits
// with the pre-fix37 fixed mapping (readPad, unchanged): the D-pad
// or the left stick drives directions, B/Y act as A, A/X act as B,
// Start = Start, Back = Select, RT = fast-forward (second return).
func xinputLegacyKeys(st xinputState) (uint32, bool) {
	b := st.Buttons
	var k uint32
	if b&0x1 != 0 || st.LY > 16000 {
		k |= xinputBitUp
	}
	if b&0x2 != 0 || st.LY < -16000 {
		k |= xinputBitDown
	}
	if b&0x4 != 0 || st.LX < -16000 {
		k |= xinputBitLeft
	}
	if b&0x8 != 0 || st.LX > 16000 {
		k |= xinputBitRight
	}
	if b&0x2000 != 0 || b&0x8000 != 0 { // B / Y
		k |= xinputBitA
	}
	if b&0x1000 != 0 || b&0x4000 != 0 { // A / X
		k |= xinputBitB
	}
	if b&0x10 != 0 {
		k |= xinputBitStart
	}
	if b&0x20 != 0 {
		k |= xinputBitSelect
	}
	return k, st.RT > xinputTriggerThreshold
}

// xinputMapSourceActive reports whether one mapping source is active
// in the current XInput state. Sources are the fix37 codes in
// padmap.go: 300..315 = wButtons bit, 320..323 = left stick,
// 324..327 = right stick, 330 = LT, 331 = RT.
func xinputMapSourceActive(src int, st xinputState) bool {
	switch {
	case src >= padSrcXInputBase && src <= padSrcXInputBase+15:
		return st.Buttons&(1<<uint(src-padSrcXInputBase)) != 0
	case src >= padSrcXStickLLeft && src <= padSrcXStickLDown:
		up, right, down, left := xinputStickBits(st.LX, st.LY)
		switch src {
		case padSrcXStickLLeft:
			return left
		case padSrcXStickLRight:
			return right
		case padSrcXStickLUp:
			return up
		case padSrcXStickLDown:
			return down
		}
	case src >= padSrcXStickRLeft && src <= padSrcXStickRDown:
		up, right, down, left := xinputStickBits(st.RX, st.RY)
		switch src {
		case padSrcXStickRLeft:
			return left
		case padSrcXStickRRight:
			return right
		case padSrcXStickRUp:
			return up
		case padSrcXStickRDown:
			return down
		}
	case src == padSrcXLT:
		return st.LT > xinputTriggerThreshold
	case src == padSrcXRT:
		return st.RT > xinputTriggerThreshold
	}
	return false
}

// xinputMapApply converts an XInput state to Game Boy button bits
// using the given mapping. The left stick also drives the four
// direction bits on top of the mapping (the same idea as the
// DirectInput axis fallback in padMapApply, and as the legacy
// readPad where the stick always drives directions). The second
// return reports RT fast-forward, which stays live regardless of
// the mapping (as in the legacy readPad).
func xinputMapApply(m [8]int, st xinputState) (uint32, bool) {
	var k uint32
	for i, src := range m {
		if xinputMapSourceActive(src, st) {
			k |= 1 << uint(i)
		}
	}
	if up, right, down, left := xinputStickBits(st.LX, st.LY); up || right || down || left {
		if up {
			k |= xinputBitUp
		}
		if right {
			k |= xinputBitRight
		}
		if down {
			k |= xinputBitDown
		}
		if left {
			k |= xinputBitLeft
		}
	}
	return k, st.RT > xinputTriggerThreshold
}

// xinputDetectNewPress finds a source that became active since the
// previous state, for the remap wizard's "press a button to assign
// it" step. wButtons bits are checked first (in bit order), then
// the left stick, then the right stick, then the triggers. found is
// false when nothing new was pressed.
func xinputDetectNewPress(cur, prev xinputState) (src int, found bool) {
	for i := 0; i < 16; i++ {
		if cur.Buttons&(1<<uint(i)) != 0 && prev.Buttons&(1<<uint(i)) == 0 {
			return padSrcXInputBase + i, true
		}
	}
	dirs := []struct {
		src    int
		active bool
		was    bool
	}{
		{padSrcXStickLLeft, false, false},
		{padSrcXStickLRight, false, false},
		{padSrcXStickLUp, false, false},
		{padSrcXStickLDown, false, false},
	}
	up, right, down, left := xinputStickBits(cur.LX, cur.LY)
	pUp, pRight, pDown, pLeft := xinputStickBits(prev.LX, prev.LY)
	dirs[0].active, dirs[0].was = left, pLeft
	dirs[1].active, dirs[1].was = right, pRight
	dirs[2].active, dirs[2].was = up, pUp
	dirs[3].active, dirs[3].was = down, pDown
	for _, d := range dirs {
		if d.active && !d.was {
			return d.src, true
		}
	}
	up, right, down, left = xinputStickBits(cur.RX, cur.RY)
	pUp, pRight, pDown, pLeft = xinputStickBits(prev.RX, prev.RY)
	rdirs := []struct {
		src    int
		active bool
		was    bool
	}{
		{padSrcXStickRLeft, left, pLeft},
		{padSrcXStickRRight, right, pRight},
		{padSrcXStickRUp, up, pUp},
		{padSrcXStickRDown, down, pDown},
	}
	for _, d := range rdirs {
		if d.active && !d.was {
			return d.src, true
		}
	}
	if cur.LT > xinputTriggerThreshold && prev.LT <= xinputTriggerThreshold {
		return padSrcXLT, true
	}
	if cur.RT > xinputTriggerThreshold && prev.RT <= xinputTriggerThreshold {
		return padSrcXRT, true
	}
	return 0, false
}
