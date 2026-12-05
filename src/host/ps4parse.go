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
