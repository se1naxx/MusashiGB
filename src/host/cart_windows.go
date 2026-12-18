//go:build windows

package main

import (
	"fmt"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
	"unsafe"
)

// Cartridge extensions (cart API v1, 0.8.1) — Windows side.
//
// The host loads plugins/cart_*.dll at startup, asks each one its API
// version, and hands a matching extension's table to the core
// (emu_cart_attach) before emu_load_rom. The DS4 accelerometer (or an
// XInput right stick) is read once per emulated frame and handed to the
// core with emu_cart_input. The pure registry/attach/conversion logic
// is in cart.go and tilt.go (no build tag); this file is the Windows
// part: DLL loading, device reading, and the per-frame tick.

// loadCartExts loads every plugins/cart_*.dll at startup. A DLL is
// skipped (and logged) when it cannot be opened, when it does not
// export the three cart functions, or when its cart_api_version() is
// not emuCartAPIVersion. A skipped DLL never stops the host: the
// emulator runs exactly as without it.
func loadCartExts(dir string) ([]*cartExt, []string) {
	// dllFilesInDir, not filepath.Glob: Go's Glob is case-sensitive
	// even on Windows, so Glob("cart_*.dll") misses CART_X.dll (0.8.5).
	files := dllFilesInDir(dir, "cart_")
	var out []*cartExt
	var errs []string
	for _, f := range files {
		ext, err := loadCartExtDLL(f)
		if err != nil {
			errs = append(errs, filepath.Base(f)+": "+err.Error())
			continue
		}
		out = append(out, ext)
	}
	return out, errs
}

// loadCartExtDLL opens one cartridge extension DLL and reads its
// version and function table.
func loadCartExtDLL(path string) (*cartExt, error) {
	// Network imports are refused before the DLL is loaded at all:
	// a DLL that talks to the network must never run inside the
	// host (pluginimport.go). A file debug/pe cannot read is left
	// to the normal load path below, which reports it.
	if lib, err := dllNetworkImport(path); err == nil && lib != "" {
		return nil, fmt.Errorf("uses network DLL %s", lib)
	}
	dll, err := syscall.LoadDLL(path)
	if err != nil {
		return nil, err
	}
	fail := func(format string, args ...interface{}) (*cartExt, error) {
		dll.Release()
		return nil, fmt.Errorf(format, args...)
	}
	verProc, err := dll.FindProc("cart_api_version")
	if err != nil {
		return fail("no cart_api_version")
	}
	handlesProc, err := dll.FindProc("cart_handles")
	if err != nil {
		return fail("no cart_handles")
	}
	apiProc, err := dll.FindProc("cart_api")
	if err != nil {
		return fail("no cart_api")
	}
	ver, _, _ := verProc.Call()
	if uint32(ver) != emuCartAPIVersion {
		return fail("API v%d (core is v%d)", uint32(ver), emuCartAPIVersion)
	}
	api, _, _ := apiProc.Call()
	if api == 0 {
		return fail("cart_api() returned NULL")
	}
	ext := &cartExt{
		name:    filepath.Base(path),
		path:    path,
		version: uint32(ver),
		api:     api,
		handles: func(t byte) bool {
			r, _, _ := handlesProc.Call(uintptr(t))
			return r != 0
		},
	}
	// Optional cart_handles_rom (GB Memory): absent in older DLLs,
	// which then simply never claim a ROM.
	if romProc, err := dll.FindProc("cart_handles_rom"); err == nil {
		ext.handlesROM = func(hdr []byte, romSize uint32) bool {
			if len(hdr) == 0 {
				return false
			}
			r, _, _ := romProc.Call(uintptr(unsafe.Pointer(&hdr[0])), uintptr(romSize))
			return r != 0
		}
	}
	return ext, nil
}

// cartExtTypes returns the cartridge types (header $0147 values) an
// extension handles, by probing cart_handles for every type. Called
// only when the plugin info screen is opened, not at startup — the
// probe is 256 DLL calls, cheap for a menu click but pointless on
// every start.
func cartExtTypes(e *cartExt) []byte {
	if e == nil || e.handles == nil {
		return nil
	}
	var out []byte
	for t := 0; t < 256; t++ {
		if e.handles(byte(t)) {
			out = append(out, byte(t))
		}
	}
	return out
}

// detachCartExt removes any attached table from a core (NULL detaches).
// It is called after the save is written, so the extension's own
// sram_save still runs on close.
func detachCartExt(core *Plugin) {
	if core == nil {
		return
	}
	cartDetach(core)
}

// ------------------------------------------------------------------ tilt

// tiltSourceKind identifies where a frame's tilt comes from.
const (
	tiltSourceNone = iota
	tiltSourceDS4
	tiltSourceXInput
)

// tiltSource is one frame's raw tilt input for a player.
type tiltSource struct {
	kind   int
	accel  [3]int  // DS4 raw accelerometer (kind == tiltSourceDS4)
	touch  bool    // DS4 touchpad held (kind == tiltSourceDS4)
	gx, gy float64 // pre-gain milli-g (kind == tiltSourceXInput)
}

// tiltDS4Source builds a tilt source from one DS4's latest report.
func tiltDS4Source(path string) (tiltSource, bool) {
	ax, ay, az, touch, ok := ps4AccelForPath(path)
	if !ok {
		return tiltSource{}, false
	}
	return tiltSource{kind: tiltSourceDS4, accel: [3]int{ax, ay, az}, touch: touch}, true
}

// tiltAnyDS4Source builds a tilt source from the first adopted DS4 with
// a fresh report (the single-play fallback when no device is assigned).
// A DS4 whose reports carry no accelerometer data (Bluetooth) is
// skipped, so the XInput fallback can take over instead of tilt
// silently reading zero.
func tiltAnyDS4Source() (tiltSource, bool) {
	for i := range ps4mgr.devs {
		d := &ps4mgr.devs[i]
		if d.hDevice == 0 || !d.hasState {
			continue
		}
		if time.Since(d.lastSeen) > ps4StaleAfter {
			continue
		}
		if !d.state.hasAccel {
			continue
		}
		return tiltSource{kind: tiltSourceDS4, accel: [3]int{d.state.ax, d.state.ay, d.state.az}, touch: d.state.touch}, true
	}
	return tiltSource{}, false
}

// xinputRightStick returns the right stick (RX, RY) of an XInput pad.
func xinputRightStick(index int) (rx, ry int16, ok bool) {
	if app.xinput == nil || index < 0 || index > 3 {
		return 0, 0, false
	}
	var st struct {
		Packet  uint32
		Buttons uint16
		LT, RT  uint8
		LX, LY  int16
		RX, RY  int16
	}
	r, _, _ := app.xinput.Call(uintptr(index), uintptr(unsafe.Pointer(&st)))
	if r != 0 {
		return 0, 0, false
	}
	return st.RX, st.RY, true
}

// tiltXInputSource builds a tilt source from an XInput pad's right
// stick. The stick's own dead zone (the standard 8689) is applied
// first, so a resting stick never drifts the tilt.
func tiltXInputSource(index int) (tiltSource, bool) {
	rx, ry, ok := xinputRightStick(index)
	if !ok {
		return tiltSource{}, false
	}
	const xinputRightDeadzone = 8689
	if rx >= -xinputRightDeadzone && rx <= xinputRightDeadzone {
		rx = 0
	}
	if ry >= -xinputRightDeadzone && ry <= xinputRightDeadzone {
		ry = 0
	}
	gx, gy := tiltXInputMilliG(rx, ry)
	return tiltSource{kind: tiltSourceXInput, gx: gx, gy: gy}, true
}

// tiltSourceFor resolves a player's tilt source for this frame: the
// device assigned to that player (DS4 accel, else XInput right stick),
// falling back to any adopted DS4 / the configured XInput pad when the
// player has no device assigned (single play only; in link play an
// unassigned player gets no tilt, so one player's device is never
// borrowed by the other).
func tiltSourceFor(player int) tiltSource {
	cfg := app.cfg.Tilt
	if padCache == nil {
		padRefreshDevices(true)
	}
	id := app.cfg.Pad1
	if player == 2 {
		id = app.cfg.Pad2
	}
	if id != "" {
		if d, ok := padDeviceByID(id); ok {
			switch d.kind {
			case padDS4:
				if cfg.UseDS4 {
					if src, ok := tiltDS4Source(d.path); ok {
						return src
					}
				}
			case padXInput:
				if cfg.UseXInput {
					if src, ok := tiltXInputSource(d.index); ok {
						return src
					}
				}
			}
		} else if kind, arg, ok := parsePadID(id); ok && kind == "xinput-index" {
			// Index-fallback identity (no device path): the pad cache
			// has no entry, so resolve the index directly.
			if cfg.UseXInput {
				if n, err := strconv.Atoi(arg); err == nil {
					if src, ok := tiltXInputSource(n); ok {
						return src
					}
				}
			}
		}
		// Assigned device, but not usable for tilt right now.
		return tiltSource{kind: tiltSourceNone}
	}
	// No device assigned: in link play an unassigned player gets no
	// tilt. In single play, fall back to any adopted DS4, else the
	// configured XInput pad.
	if app.p2 != nil {
		return tiltSource{kind: tiltSourceNone}
	}
	if cfg.UseDS4 {
		if src, ok := tiltAnyDS4Source(); ok {
			return src
		}
	}
	if cfg.UseXInput {
		if src, ok := tiltXInputSource(cfg.XInputPad); ok {
			return src
		}
	}
	return tiltSource{kind: tiltSourceNone}
}

// tiltStateFor returns the per-player tilt state (1P or 2P).
func tiltStateFor(player int) *tiltState {
	if player == 2 {
		return &app.tilt2
	}
	return &app.tilt1
}

// tiltActive reports whether an extension cartridge is open for a
// player (so tilt input is meaningful for them).
func tiltActive(player int) bool {
	if player == 2 {
		return app.p2 != nil && app.p2.cartExt != nil
	}
	return app.cartExt != nil
}

// tiltReset re-takes the level (neutral) reading for a player, from the
// current DS4 report when one is available. Called on ROM open and on
// reset, and on a short touchpad press. When no report is available the
// neutral is left unset, so the next frame auto-captures it.
func tiltReset(player int) {
	st := tiltStateFor(player)
	st.fx, st.fy = 0, 0
	if !tiltActive(player) {
		st.neutralOK = false
		return
	}
	src := tiltSourceFor(player)
	if src.kind == tiltSourceDS4 {
		st.neutral = src.accel
		st.neutralOK = true
	} else {
		st.neutralOK = false
	}
}

// tiltUpdate computes one player's tilt for this frame, in milli-g. It
// reads the player's device, converts to milli-g, and applies gain,
// dead zone and smoothing. While calibration is open it returns level
// (0, 0); with no source it also returns level and clears the smoothing
// state so a stale tilt cannot linger.
func tiltUpdate(player int) (int, int) {
	st := tiltStateFor(player)
	src := tiltSourceFor(player)
	if player == 1 {
		tiltTouchTick(src.touch && src.kind == tiltSourceDS4)
	}
	if tiltCalib.active {
		return 0, 0
	}
	switch src.kind {
	case tiltSourceDS4:
		if !st.neutralOK {
			// First fresh report: capture the level now.
			st.neutral = src.accel
			st.neutralOK = true
			st.fx, st.fy = 0, 0
			return 0, 0
		}
		gx, gy := tiltDS4MilliG(src.accel, st.neutral, app.cfg.Tilt)
		return tiltSample(st, gx, gy, app.cfg.Tilt)
	case tiltSourceXInput:
		return tiltSample(st, src.gx, src.gy, app.cfg.Tilt)
	default:
		st.fx, st.fy = 0, 0
		return 0, 0
	}
}

// tiltTick sends the current tilt to the core(s) once per emulated
// frame. It is a no-op when no extension cartridge is open.
func tiltTick() {
	if app.core == nil {
		return
	}
	if app.cartExt != nil && app.core.Has("emu_cart_input") {
		x, y := tiltUpdate(1)
		app.core.Call("emu_cart_input", emuCartInputTilt, uintptr(int32(x)), uintptr(int32(y)))
	}
	if app.p2 != nil && app.p2.cartExt != nil && app.p2.core.Has("emu_cart_input") {
		x, y := tiltUpdate(2)
		app.p2.core.Call("emu_cart_input", emuCartInputTilt, uintptr(int32(x)), uintptr(int32(y)))
	}
	tiltCalibFrameTick()
}

// tiltTouchTick tracks the 1P DS4 touchpad for calibration control: a
// short press re-takes the level (neutral); a ~1 s hold toggles
// calibration. A press shorter than 3 frames is ignored as a glitch.
func tiltTouchTick(held bool) {
	if !held {
		if app.tiltTouchFrames >= 3 && !app.tiltTouchLong && !tiltCalib.active {
			tiltReset(1)
		}
		app.tiltTouchFrames = 0
		app.tiltTouchStart = time.Time{}
		app.tiltTouchLong = false
		return
	}
	if app.tiltTouchStart.IsZero() {
		app.tiltTouchStart = time.Now()
	}
	app.tiltTouchFrames++
	if !app.tiltTouchLong && time.Since(app.tiltTouchStart) >= time.Second {
		app.tiltTouchLong = true
		if tiltCalib.active {
			tiltCalibCancel()
		} else {
			tiltCalibOpen()
		}
	}
}
