// DS4 (DualShock 4) HID input-report parsing and Game Boy mapping.
//
// Pure logic, no Windows API: this file has no build tag so the parser can
// be exercised on any OS with a standalone harness (copy this file plus a
// test main into a scratch dir and run it with the local Go toolchain).
// The button bit values mirror main.go's btn* constants (btnRight = 1<<iota
// ...), so the mapped bits are identical to the XInput path's output.
//
// Report layout (confirmed against psdevwiki DS4-USB and the Linux
// hid-sony driver):
//   USB:       report ID 0x01, 64 bytes, data from byte 1.
//   Bluetooth: report ID 0x11, 78 bytes, data from byte 3 (the BT header
//              is 2 bytes longer; hid-sony uses data_offset = 2).
//   Data (offsets relative to the data start):
//     +0 LX, +1 LY, +2 RX, +3 RY (0..255, centre 128)
//     +4 D-pad hat in the low nibble (0=N, 1=NE, 2=E, 3=SE, 4=S, 5=SW,
//        6=W, 7=NW, 8=neutral) and Square/Cross/Circle/Triangle in bits
//        4..7 (Square 0x10, Cross 0x20, Circle 0x40, Triangle 0x80)
//     +5 L1 0x01, R1 0x02, L2 0x04, R2 0x08, Share 0x10, Options 0x20,
//        L3 0x40, R3 0x80
//     +6 PS 0x01, touchpad 0x02
//     +7 L2 analogue, +8 R2 analogue (0..255)

package main

// ps4Bit* mirror main.go's button bits (btnRight = 1<<iota, ...).
const (
	ps4BitRight  = 1 << 0
	ps4BitLeft   = 1 << 1
	ps4BitUp     = 1 << 2
	ps4BitDown   = 1 << 3
	ps4BitA      = 1 << 4
	ps4BitB      = 1 << 5
	ps4BitSelect = 1 << 6
	ps4BitStart  = 1 << 7
)

// ps4DeadZone is the left-stick dead zone in DS4 HID units (0..255,
// centre 128). gb-from-scratch uses INPUT_DEADZONE=12000 on the evdev
// scale (-32768..32767); 12000/32768 of the 127-step half range is ~46.
const ps4DeadZone = 46

// ps4R2FF is the R2 analogue threshold for fast-forward. evdev used
// ABS_RZ > 0x4000 (about half travel); XInput uses RT > 128.
const ps4R2FF = 128

// ps4State is one decoded DS4 input report.
type ps4State struct {
	lx, ly                          int // left stick, 0..255, centre 128
	rx, ry                          int // right stick (kept for completeness; the mapping ignores it)
	hat                             int // 0..7 = N..NW clockwise, 8 = neutral
	square, cross, circle, triangle bool
	l1, r1, l2, r2                  bool
	share, options                  bool
	l3, r3, ps                      bool
	l2an, r2an                      int  // analogue triggers, 0..255
	ax, ay, az                      int  // accelerometer, raw int16 (8192 ~= 1g)
	hasAccel                        bool // true when this report carried accelerometer bytes (USB 0x01 always does; a short Bluetooth 0x11 report does not)
	touch                           bool // touchpad click
}

// parseDS4Report decodes one DS4 HID input report. ok is false for any
// report that is not a DS4 USB (0x01) or Bluetooth (0x11) input report.
func parseDS4Report(data []byte) (ps4State, bool) {
	var s ps4State
	if len(data) < 10 {
		return s, false
	}
	var base int
	switch data[0] {
	case 0x01:
		base = 1
	case 0x11:
		base = 3
	default:
		return s, false
	}
	if len(data) < base+9 {
		return s, false
	}
	s.lx = int(data[base+0])
	s.ly = int(data[base+1])
	s.rx = int(data[base+2])
	s.ry = int(data[base+3])
	b1 := data[base+4]
	b2 := data[base+5]
	s.hat = int(b1 & 0x0F)
	s.square = b1&0x10 != 0
	s.cross = b1&0x20 != 0
	s.circle = b1&0x40 != 0
	s.triangle = b1&0x80 != 0
	s.l1 = b2&0x01 != 0
	s.r1 = b2&0x02 != 0
	s.l2 = b2&0x04 != 0
	s.r2 = b2&0x08 != 0
	s.share = b2&0x10 != 0
	s.options = b2&0x20 != 0
	s.l3 = b2&0x40 != 0
	s.r3 = b2&0x80 != 0
	if len(data) > base+6 {
		s.ps = data[base+6]&0x01 != 0
		s.touch = data[base+6]&0x02 != 0
	}
	if len(data) > base+8 {
		s.l2an = int(data[base+7])
		s.r2an = int(data[base+8])
	}
	// Accelerometer (int16 LE at data offsets +18/+20/+22, i.e. report
	// bytes 19-24; 8192 ~= 1g) and the touchpad click (byte +6 bit
	// 0x02). The offsets are relative to the data start (base), so
	// they hold for USB (base 1) and Bluetooth (base 3). The tilt
	// input for cartridge extensions (cart API v1) reads these from
	// the same report the buttons already use.
	if len(data) >= base+24 {
		s.ax = int(int16(uint16(data[base+18]) | uint16(data[base+19])<<8))
		s.ay = int(int16(uint16(data[base+20]) | uint16(data[base+21])<<8))
		s.az = int(int16(uint16(data[base+22]) | uint16(data[base+23])<<8))
		s.hasAccel = true
	}
	return s, true
}

// ps4Bits converts a parsed DS4 state to Game Boy button bits.
// Mapping (gb-from-scratch): Cross=A, Circle=B, Triangle=Turbo A,
// Square=Turbo B, Share=Select, Options=Start, D-pad/left stick=D-pad,
// R2=fast-forward. Turbo is 3 frames on / 3 frames off; a held steady
// A/B wins over turbo. turboTick is incremented once per poll (ps4Tick
// in ps4.go). The second return value reports R2 fast-forward.
func ps4Bits(s ps4State, turboTick uint32) (uint32, bool) {
	var k uint32
	turboOn := turboTick%6 < 3
	if s.cross || (s.triangle && turboOn) {
		k |= ps4BitA
	}
	if s.circle || (s.square && turboOn) {
		k |= ps4BitB
	}
	if s.share {
		k |= ps4BitSelect
	}
	if s.options {
		k |= ps4BitStart
	}
	// D-pad hat: 0=N, 1=NE, 2=E, 3=SE, 4=S, 5=SW, 6=W, 7=NW, 8=neutral.
	switch s.hat {
	case 0:
		k |= ps4BitUp
	case 1:
		k |= ps4BitUp | ps4BitRight
	case 2:
		k |= ps4BitRight
	case 3:
		k |= ps4BitDown | ps4BitRight
	case 4:
		k |= ps4BitDown
	case 5:
		k |= ps4BitDown | ps4BitLeft
	case 6:
		k |= ps4BitLeft
	case 7:
		k |= ps4BitUp | ps4BitLeft
	}
	// Left stick (dead zone ps4DeadZone around centre 128).
	if s.lx < 128-ps4DeadZone {
		k |= ps4BitLeft
	} else if s.lx > 128+ps4DeadZone {
		k |= ps4BitRight
	}
	if s.ly < 128-ps4DeadZone {
		k |= ps4BitUp
	} else if s.ly > 128+ps4DeadZone {
		k |= ps4BitDown
	}
	ff := s.r2 || s.r2an > ps4R2FF
	return k, ff
}

// --- per-device button remapping (fix37) ----------------------------
//
// A DualShock 4 with a stored mapping reads through ps4MapApply
// instead of ps4Bits. Sources are the fix37 codes in padmap.go:
// 100..103 = hat direction, 200..203 = left stick, 400..413 = face
// / shoulder / system buttons. The accelerometer (tilt) is NOT a
// source: MBC7 + DS4 gyro is blocked in Muse's mainline, and tilt
// is not a button. The left stick also drives the four direction
// bits on top of the mapping (the same idea as the DirectInput axis
// fallback in padMapApply, and as ps4Bits where the stick always
// drives directions). R2 fast-forward stays live regardless of the
// mapping (as in ps4Bits).

// ps4HatBits converts a D-pad hat value to the four direction bits.
// Diagonals set both directions (hat 1 = NE sets up and right);
// 8 (neutral) sets none.
func ps4HatBits(hat int) (up, right, down, left bool) {
	switch hat {
	case 0:
		return true, false, false, false
	case 1:
		return true, true, false, false
	case 2:
		return false, true, false, false
	case 3:
		return false, true, true, false
	case 4:
		return false, false, true, false
	case 5:
		return false, false, true, true
	case 6:
		return false, false, false, true
	case 7:
		return true, false, false, true
	}
	return false, false, false, false
}

// ps4StickBits converts left-stick positions to the four D-pad
// direction bits (dead zone ps4DeadZone around centre 128).
func ps4StickBits(lx, ly int) (up, right, down, left bool) {
	left = lx < 128-ps4DeadZone
	right = lx > 128+ps4DeadZone
	up = ly < 128-ps4DeadZone
	down = ly > 128+ps4DeadZone
	return up, right, down, left
}

// ps4MapSourceActive reports whether one mapping source is active in
// the current DS4 state.
func ps4MapSourceActive(src int, s ps4State) bool {
	switch {
	case src >= padSrcPOVUp && src <= padSrcPOVLeft:
		up, right, down, left := ps4HatBits(s.hat)
		switch src {
		case padSrcPOVUp:
			return up
		case padSrcPOVRight:
			return right
		case padSrcPOVDown:
			return down
		case padSrcPOVLeft:
			return left
		}
	case src >= padSrcAxisLeft && src <= padSrcAxisDown:
		up, right, down, left := ps4StickBits(s.lx, s.ly)
		switch src {
		case padSrcAxisLeft:
			return left
		case padSrcAxisRight:
			return right
		case padSrcAxisUp:
			return up
		case padSrcAxisDown:
			return down
		}
	case src >= padSrcDS4Square && src <= padSrcDS4Touch:
		switch src {
		case padSrcDS4Square:
			return s.square
		case padSrcDS4Cross:
			return s.cross
		case padSrcDS4Circle:
			return s.circle
		case padSrcDS4Triangle:
			return s.triangle
		case padSrcDS4L1:
			return s.l1
		case padSrcDS4R1:
			return s.r1
		case padSrcDS4L2:
			return s.l2
		case padSrcDS4R2:
			return s.r2
		case padSrcDS4Share:
			return s.share
		case padSrcDS4Options:
			return s.options
		case padSrcDS4L3:
			return s.l3
		case padSrcDS4R3:
			return s.r3
		case padSrcDS4PS:
			return s.ps
		case padSrcDS4Touch:
			return s.touch
		}
	}
	return false
}

// ps4MapApply converts a parsed DS4 state to Game Boy button bits
// using the given mapping. The second return reports R2
// fast-forward (as in ps4Bits).
func ps4MapApply(m [8]int, s ps4State) (uint32, bool) {
	var k uint32
	for i, src := range m {
		if ps4MapSourceActive(src, s) {
			k |= 1 << uint(i)
		}
	}
	if up, right, down, left := ps4StickBits(s.lx, s.ly); up || right || down || left {
		if up {
			k |= ps4BitUp
		}
		if right {
			k |= ps4BitRight
		}
		if down {
			k |= ps4BitDown
		}
		if left {
			k |= ps4BitLeft
		}
	}
	return k, s.r2 || s.r2an > ps4R2FF
}

// ps4DetectNewPress finds a source that became active since the
// previous state, for the remap wizard's "press a button to assign
// it" step. Hat directions are checked first (in up/right/down/left
// order), then buttons (in the 400..413 canonical order), then the
// left stick. found is false when nothing new was pressed. The
// accelerometer is ignored: tilt is not a button source.
func ps4DetectNewPress(cur, prev ps4State) (src int, found bool) {
	up, right, down, left := ps4HatBits(cur.hat)
	pUp, pRight, pDown, pLeft := ps4HatBits(prev.hat)
	dirs := []struct {
		src    int
		active bool
		was    bool
	}{
		{padSrcPOVUp, up, pUp},
		{padSrcPOVRight, right, pRight},
		{padSrcPOVDown, down, pDown},
		{padSrcPOVLeft, left, pLeft},
	}
	for _, d := range dirs {
		if d.active && !d.was {
			return d.src, true
		}
	}
	buttons := []struct {
		src    int
		active bool
		was    bool
	}{
		{padSrcDS4Square, cur.square, prev.square},
		{padSrcDS4Cross, cur.cross, prev.cross},
		{padSrcDS4Circle, cur.circle, prev.circle},
		{padSrcDS4Triangle, cur.triangle, prev.triangle},
		{padSrcDS4L1, cur.l1, prev.l1},
		{padSrcDS4R1, cur.r1, prev.r1},
		{padSrcDS4L2, cur.l2, prev.l2},
		{padSrcDS4R2, cur.r2, prev.r2},
		{padSrcDS4Share, cur.share, prev.share},
		{padSrcDS4Options, cur.options, prev.options},
		{padSrcDS4L3, cur.l3, prev.l3},
		{padSrcDS4R3, cur.r3, prev.r3},
		{padSrcDS4PS, cur.ps, prev.ps},
		{padSrcDS4Touch, cur.touch, prev.touch},
	}
	for _, b := range buttons {
		if b.active && !b.was {
			return b.src, true
		}
	}
	aUp, aRight, aDown, aLeft := ps4StickBits(cur.lx, cur.ly)
	pAUp, pARight, pADown, pALeft := ps4StickBits(prev.lx, prev.ly)
	axisDirs := []struct {
		src    int
		active bool
		was    bool
	}{
		{padSrcAxisUp, aUp, pAUp},
		{padSrcAxisRight, aRight, pARight},
		{padSrcAxisDown, aDown, pADown},
		{padSrcAxisLeft, aLeft, pALeft},
	}
	for _, d := range axisDirs {
		if d.active && !d.was {
			return d.src, true
		}
	}
	return 0, false
}
