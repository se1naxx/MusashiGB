// Tilt input for cartridge extensions (cart API v1, 0.8.1).
//
// The host reads the DualShock 4 accelerometer (or an XInput right
// stick as a substitute), converts it to milli-g, and hands it to the
// core with emu_cart_input(EMU_CART_INPUT_TILT, x, y) once per emulated
// frame. The conversion (neutral, gain, dead zone, smoothing) and the
// calibration math follow tests/ds4_tilt_handoff.md: the calibration
// dialog (tiltwin.go) only collects the readings, and this file decides
// the values.
//
// This file is pure logic (no Windows API) so the conversion and the
// calibration math are exercised on any OS. The device reading lives in
// cart_windows.go (DS4 via ps4.go, XInput via xinputRightStick).

package main

import "math"

// TiltConfig is the DS4 tilt calibration, stored in config.ini under
// [tilt]. AxisX/AxisY pick which DS4 accelerometer axis drives
// left/right (0-2) and front/back (0-2); Invert flips that axis's sign.
// Gain is a percent (100 = as measured); Deadzone is in milli-g;
// Smoothing is a percent (0 = raw, higher = slower). XInputPad is the
// XInput user index used as the tilt fallback (0-3); UseDS4/UseXInput
// switch each source on or off.
type TiltConfig struct {
	AxisX, AxisY      int
	InvertX, InvertY  bool
	Gain              int
	Deadzone          int
	Smoothing         int
	XInputPad         int
	UseDS4, UseXInput bool
}

func defaultTiltConfig() TiltConfig {
	// InvertX is true by default: the DS4's raw X acceleration
	// falls when the right side goes down, so without the flip a
	// right tilt reads as a left tilt (verified on real hardware,
	// 2026-12-05; calibration also finds invert_x=1). A config file
	// value overrides this.
	return TiltConfig{AxisX: 0, AxisY: 2, InvertX: true, Gain: 100, Deadzone: 25, Smoothing: 30, XInputPad: 0, UseDS4: true, UseXInput: true}
}

// tiltAbs is abs for ints.
func tiltAbs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// tiltClampAxis keeps a DS4 accelerometer axis in range (0-2); a
// corrupt config value falls back to a valid axis instead of indexing
// out of range.
func tiltClampAxis(a int) int {
	if a < 0 {
		return 0
	}
	if a > 2 {
		return 2
	}
	return a
}

// tiltDS4MilliG converts one DS4 accelerometer reading to milli-g on
// each tilt axis: subtract the level (neutral) reading, scale
// 8192 = 1g, and apply the calibrated sign. raw and neutral are the 3
// raw int16 accelerometer values; the axes and signs come from cfg.
func tiltDS4MilliG(raw, neutral [3]int, cfg TiltConfig) (gx, gy float64) {
	sx := 1.0
	if cfg.InvertX {
		sx = -1
	}
	sy := 1.0
	if cfg.InvertY {
		sy = -1
	}
	ax := tiltClampAxis(cfg.AxisX)
	ay := tiltClampAxis(cfg.AxisY)
	gx = sx * float64(raw[ax]-neutral[ax]) / 8192 * 1000
	gy = sy * float64(raw[ay]-neutral[ay]) / 8192 * 1000
	return gx, gy
}

// tiltXInputMilliG converts an XInput right stick to milli-g: full
// deflection is 1g (1000 milli-g). +x is right, +y is up (top away).
func tiltXInputMilliG(rx, ry int16) (gx, gy float64) {
	gx = float64(rx) * 1000 / 32768
	gy = float64(ry) * 1000 / 32768
	return gx, gy
}

// tiltState is the per-player smoothing state, kept across frames.
type tiltState struct {
	fx, fy    float64 // smoothed milli-g
	neutral   [3]int  // DS4 level reading, captured on open/reset/touchpad
	neutralOK bool    // neutral has been captured from a live report
}

// tiltSample applies gain, dead zone and smoothing to one frame's
// milli-g reading and returns the rounded output. s is updated in place.
func tiltSample(s *tiltState, gx, gy float64, cfg TiltConfig) (int, int) {
	gain := cfg.Gain
	if gain < 1 {
		gain = 1
	}
	if gain > 1000 {
		gain = 1000
	}
	gx *= float64(gain) / 100
	gy *= float64(gain) / 100
	gx = tiltDeadzone(gx, cfg.Deadzone)
	gy = tiltDeadzone(gy, cfg.Deadzone)
	k := 1 - float64(cfg.Smoothing)/100
	if k < 0 {
		k = 0
	}
	if k > 1 {
		k = 1
	}
	s.fx += (gx - s.fx) * k
	s.fy += (gy - s.fy) * k
	return int(math.Round(s.fx)), int(math.Round(s.fy))
}

// tiltDeadzone returns 0 when |g| is within the dead zone, otherwise
// shifts g toward 0 by the dead zone.
func tiltDeadzone(g float64, deadzone int) float64 {
	dz := float64(deadzone)
	if dz <= 0 {
		return g
	}
	if g >= -dz && g <= dz {
		return 0
	}
	if g > 0 {
		return g - dz
	}
	return g + dz
}

// tiltCalibMin is the smallest tilt (raw accelerometer units, ~0.18g)
// a calibration capture trusts. Below it the user is asked to tilt more.
const tiltCalibMin = 1500

// tiltGravityMin is how much of the level reading (raw units, 0.8g) one
// axis must carry to count as the gravity axis (held within about 35
// degrees of level; at 45 degrees no axis does).
const tiltGravityMin = 6554

// tiltGravityAxis returns the axis that carries gravity in the level
// (neutral) reading, or -1 when no axis clearly does (the controller was
// held at an angle). Tilting moves the gravity axis only as cos(angle):
// barely near level, and the same way for both directions, so it must
// never be picked as a tilt axis.
func tiltGravityAxis(neutral [3]int) int {
	best := -1
	for i := 0; i < 3; i++ {
		if tiltAbs(neutral[i]) >= tiltGravityMin && (best < 0 || tiltAbs(neutral[i]) > tiltAbs(neutral[best])) {
			best = i
		}
	}
	return best
}

// tiltCalibLargest returns the axis (other than the excluded ones) whose
// reading moved most from neutral, and that movement.
func tiltCalibLargest(neutral, tilted [3]int, exclude ...int) (axis, d int) {
	best := -1
	for i := 0; i < 3; i++ {
		skip := false
		for _, e := range exclude {
			if i == e {
				skip = true
			}
		}
		if skip {
			continue
		}
		dd := tilted[i] - neutral[i]
		if tiltAbs(dd) > best {
			best = tiltAbs(dd)
			axis, d = i, dd
		}
	}
	return axis, d
}

// tiltCalibRight works out the left/right axis, its sign and the gain
// from a right-tilt capture: the axis that moved most from neutral (never
// the gravity axis of the level reading), its
// sign (tilting right must read positive), and the gain that makes this
// tilt read 0.6g (600 milli-g). ok is false when the tilt is too small
// to trust.
func tiltCalibRight(neutral, tilted [3]int) (axis int, invert bool, gain int, ok bool) {
	axis, d := tiltCalibLargest(neutral, tilted, tiltGravityAxis(neutral))
	if tiltAbs(d) < tiltCalibMin {
		return 0, false, 0, false
	}
	invert = d < 0
	gain = 491520 / tiltAbs(d)
	if gain < 10 {
		gain = 10
	}
	if gain > 500 {
		gain = 500
	}
	return axis, invert, gain, true
}

// tiltCalibAway works out the front/back axis and its sign from a
// top-away capture, ignoring the axis already used for left/right and the
// gravity axis of the level reading.
// Tilting the top away must read positive.
func tiltCalibAway(neutral, tilted [3]int, excludeAxis int) (axis int, invert bool, ok bool) {
	axis, d := tiltCalibLargest(neutral, tilted, excludeAxis, tiltGravityAxis(neutral))
	if tiltAbs(d) < tiltCalibMin {
		return 0, false, false
	}
	return axis, d < 0, true
}
