//go:build windows

package main

import "testing"

func TestJoyPOVBits(t *testing.T) {
	cases := []struct {
		pov                   int
		up, right, down, left bool
	}{
		{65535, false, false, false, false}, // not pressed
		{0, true, false, false, false},      // up
		{9000, false, true, false, false},   // right
		{18000, false, false, true, false},  // down
		{27000, false, false, false, true},  // left
		{4500, true, true, false, false},    // up-right (diagonal)
		{13500, false, true, true, false},   // right-down
		{22500, false, false, true, true},   // down-left
		{31500, true, false, false, true},   // left-up
	}
	for _, c := range cases {
		up, right, down, left := joyPOVBits(c.pov)
		if up != c.up || right != c.right || down != c.down || left != c.left {
			t.Errorf("joyPOVBits(%d) = (%v,%v,%v,%v), want (%v,%v,%v,%v)",
				c.pov, up, right, down, left, c.up, c.right, c.down, c.left)
		}
	}
}

func TestJoyPOVDirection(t *testing.T) {
	cases := []struct {
		pov int
		dir int
	}{
		{65535, -1}, // not pressed
		{0, 0},      // up
		{4500, 1},   // 45 deg: nearest is right (boundary: <4500 is up)
		{9000, 1},   // right
		{13500, 2},  // 135 deg: nearest is down
		{18000, 2},  // down
		{22500, 3},  // 225 deg: nearest is left
		{27000, 3},  // left
		{31500, 0},  // 315 deg: nearest is up
		{35900, 0},  // almost up
	}
	for _, c := range cases {
		if got := joyPOVDirection(c.pov); got != c.dir {
			t.Errorf("joyPOVDirection(%d) = %d, want %d", c.pov, got, c.dir)
		}
	}
}

func TestPadMapApply(t *testing.T) {
	// Default map: Right=POV right, Left=POV left, Up=POV up,
	// Down=POV down, A=button 1, B=button 0, Select=button 2,
	// Start=button 3. Axes centred (32768, 32768) unless noted.
	m := defaultPadMap()
	// POV right only -> Right bit (bit 0).
	if got := padMapApply(m, 0, 9000, 32768, 32768); got != btnRight {
		t.Errorf("padMapApply(default, 0, 9000, centred) = %08b, want %08b", got, btnRight)
	}
	// Button 0 only -> B bit (bit 5).
	if got := padMapApply(m, 1<<0, 65535, 32768, 32768); got != btnB {
		t.Errorf("padMapApply(default, 1, 65535, centred) = %08b, want %08b", got, btnB)
	}
	// Button 1 + POV up -> A (bit 4) + Up (bit 2).
	if got := padMapApply(m, 1<<1, 0, 32768, 32768); got != btnA|btnUp {
		t.Errorf("padMapApply(default, 2, 0, centred) = %08b, want %08b", got, btnA|btnUp)
	}
	// Nothing pressed -> 0.
	if got := padMapApply(m, 0, 65535, 32768, 32768); got != 0 {
		t.Errorf("padMapApply(default, 0, 65535, centred) = %08b, want 0", got)
	}
	// Unassigned sources never fire, even with everything pressed.
	// (Axes centred, so the always-on axis path stays quiet too.)
	m2 := [8]int{-1, -1, -1, -1, -1, -1, -1, -1}
	if got := padMapApply(m2, 0xFFFFFFFF, 0, 32768, 32768); got != 0 {
		t.Errorf("padMapApply(unassigned, all, 0, centred) = %08b, want 0", got)
	}
	// X/Y axes also drive the D-pad on top of the mapping
	// (D-pads reported as axes, e.g. Saturn-style pads).
	// X right only -> Right bit.
	if got := padMapApply(m, 0, 65535, 65535, 32768); got != btnRight {
		t.Errorf("padMapApply(default, 0, centred, x=65535) = %08b, want %08b", got, btnRight)
	}
	// Y up only -> Up bit.
	if got := padMapApply(m, 0, 65535, 32768, 0); got != btnUp {
		t.Errorf("padMapApply(default, 0, centred, y=0) = %08b, want %08b", got, btnUp)
	}
	// X left + Y down -> Left + Down bits.
	if got := padMapApply(m, 0, 65535, 0, 65535); got != btnLeft|btnDown {
		t.Errorf("padMapApply(default, 0, centred, x=0 y=65535) = %08b, want %08b", got, btnLeft|btnDown)
	}
	// Small deflection inside the dead zone -> nothing.
	if got := padMapApply(m, 0, 65535, 32768+8000, 32768-8000); got != 0 {
		t.Errorf("padMapApply(default, 0, centred, small deflect) = %08b, want 0", got)
	}
	// An axis source in the mapping fires like a POV source:
	// Up mapped to Y-axis up (202) fires when Y goes up.
	m3 := defaultPadMap()
	m3[2] = padSrcAxisUp
	if got := padMapApply(m3, 0, 65535, 32768, 0); got != btnUp {
		t.Errorf("padMapApply(axis-up map, y=0) = %08b, want %08b", got, btnUp)
	}
	if got := padMapApply(m3, 0, 65535, 32768, 32768); got != 0 {
		t.Errorf("padMapApply(axis-up map, centred) = %08b, want 0", got)
	}
}

func TestJoyAxisBits(t *testing.T) {
	cases := []struct {
		x, y                  int
		up, right, down, left bool
	}{
		{32768, 32768, false, false, false, false},               // centred
		{32768, 0, true, false, false, false},                    // up
		{65535, 32768, false, true, false, false},                // right
		{32768, 65535, false, false, true, false},                // down
		{0, 32768, false, false, false, true},                    // left
		{65535, 0, true, true, false, false},                     // up-right (diagonal)
		{0, 65535, false, false, true, true},                     // down-left (diagonal)
		{32768 + 8000, 32768 - 8000, false, false, false, false}, // inside dead zone
		{32768 + 16001, 32768, false, true, false, false},        // just past threshold
		{32768, 32768 - 16001, true, false, false, false},        // just past threshold
	}
	for _, c := range cases {
		up, right, down, left := joyAxisBits(c.x, c.y)
		if up != c.up || right != c.right || down != c.down || left != c.left {
			t.Errorf("joyAxisBits(%d, %d) = (%v,%v,%v,%v), want (%v,%v,%v,%v)",
				c.x, c.y, up, right, down, left, c.up, c.right, c.down, c.left)
		}
	}
}

func TestPadMapForSet(t *testing.T) {
	old := app.cfg
	defer func() { app.cfg = old }()
	app.cfg.PadMaps = nil
	// No stored map -> default.
	if got := padMapFor("dinput:TestPad"); got != defaultPadMap() {
		t.Errorf("padMapFor(unknown) = %v, want default %v", got, defaultPadMap())
	}
	// Store a custom map and read it back.
	custom := [8]int{0, 1, 2, 3, 4, 5, 6, 7}
	padMapSet("dinput:TestPad", custom)
	if got := padMapFor("dinput:TestPad"); got != custom {
		t.Errorf("padMapFor(stored) = %v, want %v", got, custom)
	}
}

// TestPadMapForDeviceFallback guards fix5: a mapping stored under a
// dinput#<n> identity must still be found when the WinMM joystick ID
// changed next session, through the product-name identity. The exact
// identity wins while the ID is stable.
func TestPadMapForDeviceFallback(t *testing.T) {
	old := app.cfg
	defer func() { app.cfg = old }()
	app.cfg.PadMaps = make(map[string][8]int)
	name := "Microsoft PC ジョイスティック ドライバー"
	nameKey := padIDForDirectInput(name)
	custom := [8]int{201, 200, 202, 203, 4, 2, 8, 9} // リコ's Saturn pad map
	other := [8]int{0, 1, 2, 3, 4, 5, 6, 7}

	// Only the name key stored: an index identity with a changed ID
	// still finds it by name.
	app.cfg.PadMaps[nameKey] = custom
	if got := padMapForDevice("dinput#2", name); got != custom {
		t.Errorf("padMapForDevice(dinput#2, name) = %v, want name-keyed %v", got, custom)
	}
	// Exact identity wins over the name key.
	app.cfg.PadMaps["dinput#2"] = other
	if got := padMapForDevice("dinput#2", name); got != other {
		t.Errorf("padMapForDevice(dinput#2, name) = %v, want exact %v", got, other)
	}
	// A different device with the same name but no exact entry falls
	// back to the name key.
	if got := padMapForDevice("dinput#0", name); got != custom {
		t.Errorf("padMapForDevice(dinput#0, name) = %v, want name-keyed %v", got, custom)
	}
	// No entry under either key -> default.
	if got := padMapForDevice("dinput#1", "Some Other Pad"); got != defaultPadMap() {
		t.Errorf("padMapForDevice(unknown) = %v, want default %v", got, defaultPadMap())
	}
}

// TestPollPadNoROM guards fix4: the remap capture is driven by
// pollPad(), which used to run only on the emulated-frame path. With
// no ROM loaded (or while paused) the main loop never reached it, so
// a button press was never detected and the capture hung at
// "押下待機中...". pollPad must therefore be safe to call with no
// core loaded, and an armed capture must survive polling when
// nothing new is pressed.
func TestPollPadNoROM(t *testing.T) {
	oldCfg := app.cfg
	oldPadKeys := app.padKeys
	oldCore := app.core
	oldBindIdx, oldBindJoyID := app.padBindIdx, app.padBindJoyID
	oldPrevButtons, oldPrevPOV, oldPrevX, oldPrevY := app.padBindPrevButtons, app.padBindPrevPOV, app.padBindPrevX, app.padBindPrevY
	defer func() {
		app.cfg = oldCfg
		app.padKeys = oldPadKeys
		app.core = oldCore
		app.padBindIdx, app.padBindJoyID = oldBindIdx, oldBindJoyID
		app.padBindPrevButtons, app.padBindPrevPOV, app.padBindPrevX, app.padBindPrevY = oldPrevButtons, oldPrevPOV, oldPrevX, oldPrevY
	}()

	// No ROM loaded, no device assigned: polling must not panic
	// and must read 0.
	app.core = nil
	app.cfg.Pad1, app.cfg.Pad2 = "", ""
	app.padBindIdx = -1
	pollPad()
	if app.padKeys != 0 {
		t.Errorf("pollPad with no ROM and no device: padKeys = %d, want 0", app.padKeys)
	}

	// Armed capture on a device that never answers: polling must
	// not complete or cancel the capture. JoyID 99 is outside the
	// WinMM range (0-15), so joyGetPosEx always fails and
	// joyDetectNewPress always reports "nothing new", on any
	// machine, with no device needed.
	app.padBindIdx = btnUp
	app.padBindJoyID = 99
	app.padBindPrevButtons = 0
	app.padBindPrevPOV = 65535 // centred
	app.padBindPrevX, app.padBindPrevY = 32768, 32768
	pollPad()
	if app.padBindIdx != btnUp {
		t.Errorf("pollPad with armed capture and no device: padBindIdx = %d, want %d (capture must stay armed)", app.padBindIdx, btnUp)
	}
	if app.padBindPrevPOV != 65535 || app.padBindPrevX != 32768 || app.padBindPrevY != 32768 {
		t.Errorf("pollPad with no device: prev state = (%d,%d,%d), want (65535,32768,32768)", app.padBindPrevPOV, app.padBindPrevX, app.padBindPrevY)
	}
}

// TestResolvePadDevices guards fix9/fix10: the last used controller
// is remembered (pad1=/pad1name= in config.ini) and auto-selected on
// the next launch. A WinMM joystick ID is transient, so when the
// stored dinput#<n> identity is gone, the remembered display name
// is tried next — the same idea as the fix5 button-mapping
// fallback. The other player's device is never stolen. fix10: an
// empty identity with a name set is also resolved by name.
func TestResolvePadDevices(t *testing.T) {
	saturn := "Microsoft PC ジョイスティック ドライバー"
	devs := []padDevice{
		{kind: padDirectInput, index: 0, connected: true, id: "dinput#0", name: saturn, detail: "DirectInput #0"},
		{kind: padDirectInput, index: 2, connected: true, id: "dinput#2", name: saturn, detail: "DirectInput #2"},
		{kind: padDirectInput, index: 1, connected: true, id: "dinput#1", name: "USB Gamepad", detail: "DirectInput #1"},
	}
	// Stored dinput#2 is gone from the list (only #0 and the USB
	// pad are listed here): the Saturn pad is found by name as
	// dinput#0.
	gone := []padDevice{devs[0], devs[2]}
	cfg := defaultConfig()
	cfg.Pad1, cfg.Pad1Name = "dinput#2", saturn
	if !resolvePadDevices(&cfg, gone) {
		t.Errorf("resolvePadDevices with changed id: changed = false, want true")
	}
	if cfg.Pad1 != "dinput#0" || cfg.Pad1Name != saturn {
		t.Errorf("resolvePadDevices with changed id: Pad1 = %q (%q), want dinput#0 (%q)", cfg.Pad1, cfg.Pad1Name, saturn)
	}
	// Exact identity present: unchanged.
	cfg = defaultConfig()
	cfg.Pad1, cfg.Pad1Name = "dinput#0", saturn
	if resolvePadDevices(&cfg, devs) {
		t.Errorf("resolvePadDevices with exact id: changed = true, want false")
	}
	if cfg.Pad1 != "dinput#0" {
		t.Errorf("resolvePadDevices with exact id: Pad1 = %q, want dinput#0", cfg.Pad1)
	}
	// Empty identity, name only (fix10, リコ's config 2026-12-08:
	// pad1= empty, pad1name= set): the device is found by name
	// and assigned, so the controller is remembered.
	cfg = defaultConfig()
	cfg.Pad1, cfg.Pad1Name = "", saturn
	if !resolvePadDevices(&cfg, devs) {
		t.Errorf("resolvePadDevices with empty id: changed = false, want true")
	}
	if cfg.Pad1 != "dinput#0" || cfg.Pad1Name != saturn {
		t.Errorf("resolvePadDevices with empty id: Pad1 = %q (%q), want dinput#0 (%q)", cfg.Pad1, cfg.Pad1Name, saturn)
	}
	// Both players with empty ids and the same name (リコ's config):
	// each gets a different device, never the same one.
	cfg = defaultConfig()
	cfg.Pad1, cfg.Pad1Name = "", saturn
	cfg.Pad2, cfg.Pad2Name = "", saturn
	if !resolvePadDevices(&cfg, devs) {
		t.Errorf("resolvePadDevices with both ids empty: changed = false, want true")
	}
	if cfg.Pad1 != "dinput#0" || cfg.Pad2 != "dinput#2" {
		t.Errorf("resolvePadDevices with both ids empty: Pad1 = %q, Pad2 = %q, want dinput#0 and dinput#2", cfg.Pad1, cfg.Pad2)
	}
	// Device gone entirely: the stored identity is kept (shown as
	// "name（未接続）") and the player falls back to the keyboard.
	cfg = defaultConfig()
	cfg.Pad1, cfg.Pad1Name = "dinput#5", "Gone Pad"
	if resolvePadDevices(&cfg, devs) {
		t.Errorf("resolvePadDevices with missing device: changed = true, want false")
	}
	if cfg.Pad1 != "dinput#5" || cfg.Pad1Name != "Gone Pad" {
		t.Errorf("resolvePadDevices with missing device: Pad1 = %q (%q), want dinput#5 (Gone Pad)", cfg.Pad1, cfg.Pad1Name)
	}
	// The other player's device is never stolen: 1P's stored id is
	// gone, but the only name match is 2P's device.
	cfg = defaultConfig()
	cfg.Pad1, cfg.Pad1Name = "dinput#2", saturn
	cfg.Pad2, cfg.Pad2Name = "dinput#0", saturn
	if resolvePadDevices(&cfg, devs) {
		t.Errorf("resolvePadDevices stealing 2P: changed = true, want false")
	}
	if cfg.Pad1 != "dinput#2" {
		t.Errorf("resolvePadDevices stealing 2P: Pad1 = %q, want dinput#2 (unchanged)", cfg.Pad1)
	}
	// Duplicate-name suffix: a remembered "Foo #2" still matches a
	// device listed as "Foo".
	cfg = defaultConfig()
	cfg.Pad1, cfg.Pad1Name = "dinput#9", "Foo #2"
	foo := []padDevice{{kind: padDirectInput, index: 3, connected: true, id: "dinput#3", name: "Foo", detail: "DirectInput #3"}}
	if !resolvePadDevices(&cfg, foo) || cfg.Pad1 != "dinput#3" {
		t.Errorf("resolvePadDevices with suffix: Pad1 = %q, want dinput#3", cfg.Pad1)
	}
}
