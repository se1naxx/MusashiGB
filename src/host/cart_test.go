// Tests for the cartridge extension host (cart API v1, 0.8.1).
//
// Pure logic only (cart.go, tilt.go, config tilt keys): no Windows API,
// so these run on any OS. The real DLL loading is Windows-only and is
// exercised by the fake-core / fake-loader paths below, not by loading
// an actual DLL.

package main

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// fakeCartCore is a core for cartAttach/cartDetach tests.
type fakeCartCore struct {
	has        map[string]bool
	apiVersion uint32
	attachRet  uintptr
	builtin    map[byte]bool // cartridge types the fake core handles itself
	calls      []fakeCartCall
}

type fakeCartCall struct {
	name string
	args []uintptr
}

func (f *fakeCartCore) Has(name string) bool { return f.has[name] }
func (f *fakeCartCore) Call(name string, args ...uintptr) uintptr {
	f.calls = append(f.calls, fakeCartCall{name, args})
	switch name {
	case "emu_cart_api_version":
		return uintptr(f.apiVersion)
	case "emu_cart_attach", "emu_cart_attach_claimed":
		return f.attachRet
	case "emu_cart_builtin":
		if len(args) > 0 && f.builtin[byte(args[0])] {
			return 1
		}
		return 0
	}
	return 0
}

func fakeExt(version uint32, api uintptr, types ...byte) *cartExt {
	return &cartExt{
		name:    "cart_fake.dll",
		version: version,
		api:     api,
		handles: func(t byte) bool {
			for _, x := range types {
				if x == t {
					return true
				}
			}
			return false
		},
	}
}

func TestCartExtFor(t *testing.T) {
	a := fakeExt(1, 0x1000, 0x22)
	b := fakeExt(1, 0x2000, 0x22, 0x23)
	exts := []*cartExt{a, b}
	if got := cartExtFor(exts, 0x22); got != a {
		t.Fatalf("0x22: got %v, want first (a)", got)
	}
	if got := cartExtFor(exts, 0x23); got != b {
		t.Fatalf("0x23: got %v, want b", got)
	}
	if got := cartExtFor(exts, 0x24); got != nil {
		t.Fatalf("0x24: got %v, want nil", got)
	}
	// nil entries and nil handles are skipped.
	if got := cartExtFor([]*cartExt{nil, {handles: nil}, a}, 0x22); got != a {
		t.Fatalf("nil entries: got %v, want a", got)
	}
	if got := cartExtFor(nil, 0x22); got != nil {
		t.Fatalf("empty registry: got %v, want nil", got)
	}
}

func TestCartTypeOf(t *testing.T) {
	data := make([]byte, 0x200)
	data[0x147] = 0x22
	ty, ok := cartTypeOf(data)
	if !ok || ty != 0x22 {
		t.Fatalf("got (%02X, %v), want (22, true)", ty, ok)
	}
	if _, ok := cartTypeOf(make([]byte, 0x147)); ok {
		t.Fatalf("short ROM: want ok=false")
	}
	if _, ok := cartTypeOf(nil); ok {
		t.Fatalf("nil ROM: want ok=false")
	}
}

func TestCartAttach(t *testing.T) {
	ext := fakeExt(1, 0x1000, 0x22)
	core := &fakeCartCore{
		has:        map[string]bool{"emu_cart_attach": true, "emu_cart_api_version": true},
		apiVersion: 1,
		attachRet:  1,
	}
	ok, why := cartAttach(core, ext)
	if !ok {
		t.Fatalf("attach: got (%v, %q), want ok", ok, why)
	}
	// The table pointer is passed through.
	if len(core.calls) == 0 || core.calls[len(core.calls)-1].name != "emu_cart_attach" ||
		core.calls[len(core.calls)-1].args[0] != 0x1000 {
		t.Fatalf("attach call: %+v", core.calls)
	}

	// Core without the cart API: nothing attaches.
	old := &fakeCartCore{has: map[string]bool{}}
	if ok, _ := cartAttach(old, ext); ok {
		t.Fatalf("old core: attach must fail")
	}

	// Version mismatch: the core is v2, the extension is v1.
	v2 := &fakeCartCore{
		has:        map[string]bool{"emu_cart_attach": true, "emu_cart_api_version": true},
		apiVersion: 2,
		attachRet:  1,
	}
	if ok, why := cartAttach(v2, ext); ok || why != "version mismatch" {
		t.Fatalf("version mismatch: got (%v, %q)", ok, why)
	}

	// Core refuses the table.
	refused := &fakeCartCore{
		has:        map[string]bool{"emu_cart_attach": true, "emu_cart_api_version": true},
		apiVersion: 1,
		attachRet:  0,
	}
	if ok, why := cartAttach(refused, ext); ok || why != "core refused the table" {
		t.Fatalf("refused: got (%v, %q)", ok, why)
	}

	// Nil core / nil extension.
	if ok, _ := cartAttach(nil, ext); ok {
		t.Fatalf("nil core: attach must fail")
	}
	if ok, _ := cartAttach(core, nil); ok {
		t.Fatalf("nil ext: attach must fail")
	}
}

func TestCartDetach(t *testing.T) {
	core := &fakeCartCore{
		has:       map[string]bool{"emu_cart_attach": true},
		attachRet: 1,
	}
	cartDetach(core)
	if len(core.calls) != 1 || core.calls[0].name != "emu_cart_attach" || core.calls[0].args[0] != 0 {
		t.Fatalf("detach must call emu_cart_attach(0): %+v", core.calls)
	}
	// Detach is a no-op on a core without the API (and on nil).
	cartDetach(&fakeCartCore{has: map[string]bool{}})
	cartDetach(nil)
}

func TestTiltDS4MilliG(t *testing.T) {
	cfg := defaultTiltConfig()
	// Level: raw == neutral reads 0.
	if gx, gy := tiltDS4MilliG([3]int{0, 0, 8192}, [3]int{0, 0, 8192}, cfg); gx != 0 || gy != 0 {
		t.Fatalf("level: got (%v, %v), want (0, 0)", gx, gy)
	}
	// Default is InvertX=true: axis 0 moved by 1g reads -1000
	// milli-g on x (the DS4's raw X falls when the right side goes
	// down, so the flip makes a right tilt read as +x).
	if gx, gy := tiltDS4MilliG([3]int{8192, 0, 8192}, [3]int{0, 0, 8192}, cfg); gx != -1000 || gy != 0 {
		t.Fatalf("axis 0 +1g: got (%v, %v), want (-1000, 0)", gx, gy)
	}
	// Axis 2 (front/back) moved by 0.5g: +500 milli-g on y.
	if gx, gy := tiltDS4MilliG([3]int{0, 0, 8192 + 4096}, [3]int{0, 0, 8192}, cfg); gx != 0 || gy != 500 {
		t.Fatalf("axis 2 +0.5g: got (%v, %v), want (0, 500)", gx, gy)
	}
	// Turning the inversion off flips the sign back.
	cfg.InvertX = false
	if gx, _ := tiltDS4MilliG([3]int{8192, 0, 8192}, [3]int{0, 0, 8192}, cfg); gx != 1000 {
		t.Fatalf("non-inverted x: got %v, want 1000", gx)
	}
	// Axis selection follows the config.
	cfg.AxisX, cfg.AxisY = 1, 0
	if gx, gy := tiltDS4MilliG([3]int{4096, 8192, 0}, [3]int{0, 0, 0}, cfg); gx != 1000 || gy != 500 {
		t.Fatalf("axes (1, 0): got (%v, %v), want (1000, 500)", gx, gy)
	}
}

func TestTiltXInputMilliG(t *testing.T) {
	if gx, gy := tiltXInputMilliG(32767, 0); gx < 999 || gx > 1000 || gy != 0 {
		t.Fatalf("full right: got (%v, %v), want (~1000, 0)", gx, gy)
	}
	if gx, gy := tiltXInputMilliG(0, -16384); gx != 0 || gy != -500 {
		t.Fatalf("half down: got (%v, %v), want (0, -500)", gx, gy)
	}
	if gx, gy := tiltXInputMilliG(0, 0); gx != 0 || gy != 0 {
		t.Fatalf("centred: got (%v, %v), want (0, 0)", gx, gy)
	}
}

func TestTiltDeadzone(t *testing.T) {
	if got := tiltDeadzone(10, 25); got != 0 {
		t.Fatalf("inside: got %v, want 0", got)
	}
	if got := tiltDeadzone(-25, 25); got != 0 {
		t.Fatalf("at the edge: got %v, want 0", got)
	}
	if got := tiltDeadzone(100, 25); got != 75 {
		t.Fatalf("outside +: got %v, want 75", got)
	}
	if got := tiltDeadzone(-100, 25); got != -75 {
		t.Fatalf("outside -: got %v, want -75", got)
	}
}

func TestTiltSample(t *testing.T) {
	// No smoothing: the output is the input after gain and dead zone.
	cfg := defaultTiltConfig()
	cfg.Smoothing = 0
	cfg.Deadzone = 0
	s := &tiltState{}
	if x, y := tiltSample(s, 500, -250, cfg); x != 500 || y != -250 {
		t.Fatalf("raw: got (%d, %d), want (500, -250)", x, y)
	}
	// Gain 200 doubles the reading.
	cfg.Gain = 200
	s = &tiltState{}
	if x, _ := tiltSample(s, 500, 0, cfg); x != 1000 {
		t.Fatalf("gain 200: got %d, want 1000", x)
	}
	// Full smoothing freezes the output at its start (0).
	cfg = defaultTiltConfig()
	cfg.Smoothing = 100
	s = &tiltState{}
	if x, y := tiltSample(s, 500, 500, cfg); x != 0 || y != 0 {
		t.Fatalf("smoothing 100: got (%d, %d), want (0, 0)", x, y)
	}
	// Smoothing 30 moves 70% toward the reading each frame
	// (dead zone off here, so the reading is the raw 1000).
	cfg.Smoothing = 30
	cfg.Deadzone = 0
	s = &tiltState{}
	if x, _ := tiltSample(s, 1000, 0, cfg); x != 700 {
		t.Fatalf("smoothing 30, frame 1: got %d, want 700", x)
	}
	if x, _ := tiltSample(s, 1000, 0, cfg); x != 910 {
		t.Fatalf("smoothing 30, frame 2: got %d, want 910", x)
	}
	// Dead zone is applied before smoothing.
	cfg = defaultTiltConfig()
	cfg.Smoothing = 0
	s = &tiltState{}
	if x, _ := tiltSample(s, 10, 0, cfg); x != 0 {
		t.Fatalf("dead zone: got %d, want 0", x)
	}
}

// The DS4 lying level reads gravity on its Y axis (axis 1, about 8192;
// seen on real hardware in the calibration window, 2026-12-05). Tilting
// right moves X (axis 0, negative on the DS4), tilting the top away
// moves Z (axis 2).
var ds4Level = [3]int{0, 8192, 0}

func TestTiltCalibRight(t *testing.T) {
	// Right tilt: X falls by 1g. Axis 0, inverted, gain 60 (this tilt reads 0.6g).
	axis, invert, gain, ok := tiltCalibRight(ds4Level, [3]int{-8192, 0, 0})
	if !ok || axis != 0 || !invert || gain != 60 {
		t.Fatalf("right 1g: got (axis=%d invert=%v gain=%d ok=%v), want (0, true, 60, true)", axis, invert, gain, ok)
	}
	// The other sign: not inverted.
	axis, invert, gain, ok = tiltCalibRight(ds4Level, [3]int{8192, 0, 0})
	if !ok || axis != 0 || invert || gain != 60 {
		t.Fatalf("right +1g: got (axis=%d invert=%v gain=%d ok=%v), want (0, false, 60, true)", axis, invert, gain, ok)
	}
	// A 0.5g tilt: gain 120.
	axis, _, gain, ok = tiltCalibRight(ds4Level, [3]int{-4096, 7094, 0})
	if !ok || axis != 0 || gain != 120 {
		t.Fatalf("right 0.5g: got (axis=%d gain=%d ok=%v), want (0, 120, true)", axis, gain, ok)
	}
	// Too small a tilt: not trusted.
	if _, _, _, ok := tiltCalibRight(ds4Level, [3]int{100, 8192, 0}); ok {
		t.Fatalf("tiny tilt: want ok=false")
	}
}

func TestTiltCalibAway(t *testing.T) {
	// Top away by 30 degrees: Z moves by 0.5g, Y only a little. Axis 2.
	axis, invert, ok := tiltCalibAway(ds4Level, [3]int{0, 7094, 4096}, 0)
	if !ok || axis != 2 || invert {
		t.Fatalf("away 30deg: got (axis=%d invert=%v ok=%v), want (2, false, true)", axis, invert, ok)
	}
	// The other sign: inverted.
	axis, invert, ok = tiltCalibAway(ds4Level, [3]int{0, 7094, -4096}, 0)
	if !ok || axis != 2 || !invert {
		t.Fatalf("away -30deg: got (axis=%d invert=%v ok=%v), want (2, true, true)", axis, invert, ok)
	}
	// Too small: not trusted.
	if _, _, ok := tiltCalibAway(ds4Level, [3]int{0, 8192, 50}, 0); ok {
		t.Fatalf("tiny tilt: want ok=false")
	}
}

// The gravity axis of the level reading is found only when one axis clearly carries it.
func TestTiltGravityAxis(t *testing.T) {
	if g := tiltGravityAxis(ds4Level); g != 1 {
		t.Fatalf("level DS4: got %d, want 1", g)
	}
	if g := tiltGravityAxis([3]int{363, 7990, 1386}); g != 1 { // Rico's DS4, 2026-12-05
		t.Fatalf("real DS4 level: got %d, want 1", g)
	}
	if g := tiltGravityAxis([3]int{0, -8192, 0}); g != 1 { // upside down still counts
		t.Fatalf("upside down: got %d, want 1", g)
	}
	if g := tiltGravityAxis([3]int{0, 5792, 5792}); g != -1 { // held at 45 degrees: no clear axis
		t.Fatalf("45 degrees: got %d, want -1", g)
	}
}

// A very large tilt (past 90 degrees) moves the gravity axis more than the
// real tilt axis; the gravity axis must still never be chosen.
func TestTiltCalibIgnoresGravityAxis(t *testing.T) {
	// Top away by about 105 degrees: Y 8192 -> -2120 (moved 10312), Z 0 -> 7913.
	axis, invert, ok := tiltCalibAway(ds4Level, [3]int{0, -2120, 7913}, 0)
	if !ok || axis != 2 || invert {
		t.Fatalf("away 105deg: got (axis=%d invert=%v ok=%v), want (2, false, true)", axis, invert, ok)
	}
	// Right by about 100 degrees: X 0 -> -8067, Y 8192 -> -1422 (moved 9614).
	axis, invert, _, ok = tiltCalibRight(ds4Level, [3]int{-8067, -1422, 0})
	if !ok || axis != 0 || !invert {
		t.Fatalf("right 100deg: got (axis=%d invert=%v ok=%v), want (0, true, true)", axis, invert, ok)
	}
	// Held at 45 degrees (no clear gravity axis): the largest move still decides.
	axis, _, ok = tiltCalibAway([3]int{0, 5792, 5792}, [3]int{0, 2120, 7913}, 0)
	if !ok || axis != 1 {
		t.Fatalf("45deg pose: got (axis=%d ok=%v), want axis 1 (largest move)", axis, ok)
	}
}

func TestTiltConfigRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.ini")
	c := defaultConfig()
	c.Tilt.AxisX, c.Tilt.AxisY = 2, 1
	c.Tilt.InvertX = true
	c.Tilt.Gain = 150
	c.Tilt.Deadzone = 40
	c.Tilt.Smoothing = 50
	c.Tilt.XInputPad = 2
	c.Tilt.UseDS4 = false
	saveConfig(path, c)
	got := loadConfig(path)
	if got.Tilt != c.Tilt {
		t.Fatalf("round trip: got %+v, want %+v", got.Tilt, c.Tilt)
	}
	// The [tilt] header survives a reload (it is skipped, the keys parse).
	b, _ := os.ReadFile(path)
	found := false
	for _, line := range splitLines(string(b)) {
		if line == "[tilt]" {
			found = true
		}
	}
	if !found {
		t.Fatalf("saved config has no [tilt] header:\n%s", b)
	}
	// Defaults when no tilt keys are present.
	got = loadConfig(filepath.Join(dir, "missing.ini"))
	if got.Tilt != defaultTiltConfig() {
		t.Fatalf("defaults: got %+v, want %+v", got.Tilt, defaultTiltConfig())
	}
	// Out-of-range values fall back to the defaults.
	bad := "[tilt]\ntilt_axis_x=5\ntilt_gain=9999\ntilt_smoothing=150\ntilt_xinput_pad=9\n"
	badPath := filepath.Join(dir, "bad.ini")
	if err := os.WriteFile(badPath, []byte(bad), 0644); err != nil {
		t.Fatal(err)
	}
	got = loadConfig(badPath)
	d := defaultTiltConfig()
	if got.Tilt.AxisX != d.AxisX || got.Tilt.Gain != d.Gain || got.Tilt.Smoothing != d.Smoothing || got.Tilt.XInputPad != d.XInputPad {
		t.Fatalf("out of range: got %+v, want defaults %+v", got.Tilt, d)
	}
}

// TestAttachCartExtForROM checks the attach-or-detach-on-every-open
// rule (Claude's caution 1): a ROM open always settles the attachment,
// so a DLL attached for one type is never left attached for another
// non-built-in type.
func TestAttachCartExtForROM(t *testing.T) {
	ext := fakeExt(1, 0x1000, 0x22)
	rom := func(ty byte) []byte {
		data := make([]byte, 0x200)
		data[0x147] = ty
		return data
	}
	newCore := func(attachRet uintptr) *fakeCartCore {
		return &fakeCartCore{
			has:        map[string]bool{"emu_cart_attach": true, "emu_cart_api_version": true, "emu_cart_builtin": true},
			apiVersion: 1,
			attachRet:  attachRet,
			builtin:    map[byte]bool{0x01: true, 0x19: true}, // MBC1 / MBC5 built in
		}
	}
	// lastAttach returns the argument of the most recent
	// emu_cart_attach call, or false when there was none.
	lastAttach := func(c *fakeCartCore) (uintptr, bool) {
		for i := len(c.calls) - 1; i >= 0; i-- {
			if c.calls[i].name == "emu_cart_attach" && len(c.calls[i].args) > 0 {
				return c.calls[i].args[0], true
			}
		}
		return 0, false
	}

	// Extension type (0x22): the table is attached.
	core := newCore(1)
	got, note := attachCartExtForROM(core, []*cartExt{ext}, rom(0x22))
	if got != ext {
		t.Fatalf("0x22: got %v, want the extension", got)
	}
	if arg, ok := lastAttach(core); !ok || arg != 0x1000 {
		t.Fatalf("0x22: last attach arg got (%#x, %v), want (0x1000, true)", arg, ok)
	}
	if note == "" {
		t.Fatalf("0x22: want a log note, got empty")
	}

	// Built-in type (0x01): nothing attaches, and the previous table
	// is detached (emu_cart_attach(0)).
	core = newCore(1)
	got, _ = attachCartExtForROM(core, []*cartExt{ext}, rom(0x01))
	if got != nil {
		t.Fatalf("built-in 0x01: got %v, want nil", got)
	}
	if arg, ok := lastAttach(core); !ok || arg != 0 {
		t.Fatalf("built-in 0x01: last attach arg got (%#x, %v), want (0, true)", arg, ok)
	}

	// Non-built-in type no extension handles (0xFC, Pocket Camera):
	// nothing attaches, and the previous table is detached.
	core = newCore(1)
	got, _ = attachCartExtForROM(core, []*cartExt{ext}, rom(0xFC))
	if got != nil {
		t.Fatalf("0xFC: got %v, want nil", got)
	}
	if arg, ok := lastAttach(core); !ok || arg != 0 {
		t.Fatalf("0xFC: last attach arg got (%#x, %v), want (0, true)", arg, ok)
	}

	// Extension type, but the core refuses the table: nothing stays
	// attached — the refused attach is followed by a detach.
	core = newCore(0)
	got, note = attachCartExtForROM(core, []*cartExt{ext}, rom(0x22))
	if got != nil {
		t.Fatalf("refused: got %v, want nil", got)
	}
	if arg, ok := lastAttach(core); !ok || arg != 0 {
		t.Fatalf("refused: last attach arg got (%#x, %v), want (0, true)", arg, ok)
	}
	if note == "" {
		t.Fatalf("refused: want a log note, got empty")
	}

	// No header type (short ROM): detaches and returns nil.
	core = newCore(1)
	got, _ = attachCartExtForROM(core, []*cartExt{ext}, make([]byte, 0x100))
	if got != nil {
		t.Fatalf("short ROM: got %v, want nil", got)
	}
	if arg, ok := lastAttach(core); !ok || arg != 0 {
		t.Fatalf("short ROM: last attach arg got (%#x, %v), want (0, true)", arg, ok)
	}

	// Nil core: nothing happens, no crash.
	if got, _ := attachCartExtForROM(nil, []*cartExt{ext}, rom(0x22)); got != nil {
		t.Fatalf("nil core: got %v, want nil", got)
	}
}

// TestAttachCartExtForROMSwitchExt checks that opening ROMs of two
// different extension types on the same core switches the attached
// extension (リコ's 2-plugin check, 2026-12-05): the right table is
// attached for each type, and a built-in type detaches whatever was
// attached.
func TestAttachCartExtForROMSwitchExt(t *testing.T) {
	extA := fakeExt(1, 0x1000, 0x22) // MBC7
	extB := fakeExt(1, 0x2000, 0xEE) // template cart
	exts := []*cartExt{extA, extB}
	rom := func(ty byte) []byte {
		data := make([]byte, 0x200)
		data[0x147] = ty
		return data
	}
	core := &fakeCartCore{
		has:        map[string]bool{"emu_cart_attach": true, "emu_cart_api_version": true, "emu_cart_builtin": true},
		apiVersion: 1,
		attachRet:  1,
		builtin:    map[byte]bool{0x01: true, 0x19: true}, // MBC1 / MBC5 built in
	}
	lastAttach := func(c *fakeCartCore) (uintptr, bool) {
		for i := len(c.calls) - 1; i >= 0; i-- {
			if c.calls[i].name == "emu_cart_attach" && len(c.calls[i].args) > 0 {
				return c.calls[i].args[0], true
			}
		}
		return 0, false
	}

	// $22 ROM: extA attaches.
	if got, _ := attachCartExtForROM(core, exts, rom(0x22)); got != extA {
		t.Fatalf("$22: got %v, want extA", got)
	}
	if arg, ok := lastAttach(core); !ok || arg != 0x1000 {
		t.Fatalf("$22: last attach got (%#x, %v), want (0x1000, true)", arg, ok)
	}

	// $EE ROM on the same core: extB attaches (replaces extA).
	if got, _ := attachCartExtForROM(core, exts, rom(0xEE)); got != extB {
		t.Fatalf("$EE: got %v, want extB", got)
	}
	if arg, ok := lastAttach(core); !ok || arg != 0x2000 {
		t.Fatalf("$EE: last attach got (%#x, %v), want (0x2000, true)", arg, ok)
	}

	// $22 ROM again: extA attaches back.
	if got, _ := attachCartExtForROM(core, exts, rom(0x22)); got != extA {
		t.Fatalf("$22 again: got %v, want extA", got)
	}
	if arg, ok := lastAttach(core); !ok || arg != 0x1000 {
		t.Fatalf("$22 again: last attach got (%#x, %v), want (0x1000, true)", arg, ok)
	}

	// Built-in type: detaches (attach 0).
	if got, _ := attachCartExtForROM(core, exts, rom(0x01)); got != nil {
		t.Fatalf("built-in $01: got %v, want nil", got)
	}
	if arg, ok := lastAttach(core); !ok || arg != 0 {
		t.Fatalf("built-in $01: last attach got (%#x, %v), want (0, true)", arg, ok)
	}

	// $EE ROM after the detach: extB attaches again.
	if got, _ := attachCartExtForROM(core, exts, rom(0xEE)); got != extB {
		t.Fatalf("$EE after detach: got %v, want extB", got)
	}
	if arg, ok := lastAttach(core); !ok || arg != 0x2000 {
		t.Fatalf("$EE after detach: last attach got (%#x, %v), want (0x2000, true)", arg, ok)
	}
}

// testStateSize is the state file size (sizeof(GB) in src/core/gb.c).
const testStateSize = 274904

// fakeState builds a state file buffer with the given g.mbc.
func fakeState(mbc int32) []byte {
	b := make([]byte, testStateSize)
	binary.LittleEndian.PutUint32(b[0:4], stateMagic)
	binary.LittleEndian.PutUint32(b[stateMBCOffset:], uint32(mbc))
	return b
}

// TestStateMBC checks reading g.mbc out of a state file (Claude's
// caution 2: a state saved with an extension has g.mbc == 7).
func TestStateMBC(t *testing.T) {
	if got, ok := stateMBC(fakeState(7), testStateSize); !ok || got != 7 {
		t.Fatalf("mbc 7: got (%d, %v), want (7, true)", got, ok)
	}
	if got, ok := stateMBC(fakeState(1), testStateSize); !ok || got != 1 {
		t.Fatalf("mbc 1: got (%d, %v), want (1, true)", got, ok)
	}
	if got, ok := stateMBC(fakeState(0), testStateSize); !ok || got != 0 {
		t.Fatalf("mbc 0: got (%d, %v), want (0, true)", got, ok)
	}
	// Negative values survive the int32 round trip.
	if got, ok := stateMBC(fakeState(-1), testStateSize); !ok || got != -1 {
		t.Fatalf("mbc -1: got (%d, %v), want (-1, true)", got, ok)
	}
	// Wrong magic: not a state.
	bad := fakeState(7)
	bad[0] = 0
	if _, ok := stateMBC(bad, testStateSize); ok {
		t.Fatalf("wrong magic: want ok=false")
	}
	// Wrong size: too short, and a size that does not match the buffer.
	if _, ok := stateMBC(fakeState(7)[:1000], testStateSize); ok {
		t.Fatalf("short buffer: want ok=false")
	}
	if _, ok := stateMBC(fakeState(7), testStateSize+1); ok {
		t.Fatalf("size mismatch: want ok=false")
	}
	if _, ok := stateMBC(fakeState(7), 0); ok {
		t.Fatalf("size 0: want ok=false")
	}
	if _, ok := stateMBC(nil, testStateSize); ok {
		t.Fatalf("nil buffer: want ok=false")
	}
	// Older formats the core converts: g.mbc is readable at the same
	// offset, so the extension guard still applies to them.
	for _, oldSize := range []int{274840, 274888} {
		old := make([]byte, oldSize)
		binary.LittleEndian.PutUint32(old[0:4], stateMagic)
		binary.LittleEndian.PutUint32(old[stateMBCOffset:], 7)
		if got, ok := stateMBC(old, testStateSize); !ok || got != 7 {
			t.Fatalf("old size %d: got (%d, %v), want (7, true)", oldSize, got, ok)
		}
		if !isOldStateSize(oldSize) {
			t.Fatalf("isOldStateSize(%d) = false, want true", oldSize)
		}
	}
	if isOldStateSize(testStateSize) || isOldStateSize(12345) {
		t.Fatalf("isOldStateSize must be false for current/unknown sizes")
	}
}

func splitLines(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

// TestPS4AccelParse checks that the accelerometer (report bytes 19-24)
// and the touchpad bit are decoded from a synthetic DS4 USB report.
func TestPS4AccelParse(t *testing.T) {
	rep := make([]byte, 64)
	rep[0] = 0x01
	rep[1], rep[2], rep[3], rep[4] = 128, 128, 128, 128
	rep[5] = 0x08 // hat neutral
	rep[7] = 0x02 // touchpad pressed
	// accel X = 8192 (0x2000), Y = -4096 (0xF000), Z = 100 (0x0064)
	rep[19], rep[20] = 0x00, 0x20
	rep[21], rep[22] = 0x00, 0xF0
	rep[23], rep[24] = 0x64, 0x00
	s, ok := parseDS4Report(rep)
	if !ok {
		t.Fatalf("parse failed")
	}
	if s.ax != 8192 || s.ay != -4096 || s.az != 100 {
		t.Fatalf("accel: got (%d, %d, %d), want (8192, -4096, 100)", s.ax, s.ay, s.az)
	}
	if !s.touch {
		t.Fatalf("touch: got false, want true")
	}
	if !s.hasAccel {
		t.Fatalf("hasAccel: got false, want true")
	}
	// A report too short for the accelerometer leaves it at 0.
	short := make([]byte, 20)
	short[0] = 0x01
	short[5] = 0x08
	s, ok = parseDS4Report(short)
	if !ok {
		t.Fatalf("short parse failed")
	}
	if s.ax != 0 || s.ay != 0 || s.az != 0 {
		t.Fatalf("short report accel: got (%d, %d, %d), want (0, 0, 0)", s.ax, s.ay, s.az)
	}
	if s.hasAccel {
		t.Fatalf("short report hasAccel: got true, want false")
	}
	// A Bluetooth report (ID 0x11, data from byte 3) parses the same
	// fields at the shifted offsets.
	bt := make([]byte, 78)
	bt[0] = 0x11
	bt[3+1], bt[3+2], bt[3+3], bt[3+4] = 128, 128, 128, 128
	bt[3+5] = 0x08
	bt[3+18], bt[3+19] = 0x00, 0x20
	bt[3+20], bt[3+21] = 0x00, 0xF0
	bt[3+22], bt[3+23] = 0x64, 0x00
	s, ok = parseDS4Report(bt)
	if !ok {
		t.Fatalf("bluetooth parse failed")
	}
	if s.ax != 8192 || s.ay != -4096 || s.az != 100 {
		t.Fatalf("bluetooth accel: got (%d, %d, %d), want (8192, -4096, 100)", s.ax, s.ay, s.az)
	}
	if !s.hasAccel {
		t.Fatalf("bluetooth hasAccel: got false, want true")
	}
	// A short Bluetooth report (no accelerometer bytes) still parses
	// the buttons, but hasAccel is false: the tilt source must not
	// treat it as "acceleration 0" (Claude's Bluetooth finding).
	btShort := make([]byte, 20)
	btShort[0] = 0x11
	btShort[3+4] = 0x08 // hat neutral (b1 is at base+4)
	s, ok = parseDS4Report(btShort)
	if !ok {
		t.Fatalf("short bluetooth parse failed")
	}
	if s.hat != 8 {
		t.Fatalf("short bluetooth hat: got %d, want 8", s.hat)
	}
	if s.hasAccel {
		t.Fatalf("short bluetooth hasAccel: got true, want false")
	}
}

// An MMM01 whole-cart dump: the start header is the first game's
// (MBC1), the menu header in the last 32 KB says MMM01. cartTypeOf
// returns the menu's type so cart_mmm01 is attached.
func TestCartTypeOfMMM01(t *testing.T) {
	const size = 1024 * 1024
	rom := make([]byte, size)
	copy(rom[0x104:], gbNintendoLogo[:])
	rom[0x147] = 0x01
	rom[0x14D] = gbHeaderChecksum(rom)
	menu := size - 32*1024
	copy(rom[menu+0x104:], gbNintendoLogo[:])
	copy(rom[menu+0x134:], []byte("MOMOCOL2"))
	rom[menu+0x147] = 0x0D
	rom[menu+0x148] = 0x05
	rom[menu+0x14D] = gbHeaderChecksum(rom[menu:])
	if ty, ok := cartTypeOf(rom); !ok || ty != 0x0D {
		t.Fatalf("MMM01 dump: type = %02X,%v want 0D", ty, ok)
	}
	rom[menu+0x14D] ^= 1 // bad checksum: not trusted
	if ty, ok := cartTypeOf(rom); !ok || ty != 0x01 {
		t.Fatalf("bad menu checksum: type = %02X,%v want 01", ty, ok)
	}
}

// TestAttachCartExtClaimed: an extension claiming the ROM through
// cart_handles_rom (GB Memory, menu header $19 = built-in MBC5)
// attaches through emu_cart_attach_claimed, beating the built-in
// check; a core without that export refuses the claim and detaches.
func TestAttachCartExtClaimed(t *testing.T) {
	ext := fakeExt(1, 0x3000) // handles no type by number
	ext.name = "cart_gbmem.dll"
	ext.handlesROM = func(hdr []byte, romSize uint32) bool {
		return romSize == 0x100000 && len(hdr) == 0x50 && hdr[0x47] == 0x19
	}
	rom := make([]byte, 0x100000)
	rom[0x147] = 0x19
	core := &fakeCartCore{
		has:        map[string]bool{"emu_cart_attach": true, "emu_cart_attach_claimed": true, "emu_cart_api_version": true, "emu_cart_builtin": true},
		apiVersion: 1,
		attachRet:  1,
		builtin:    map[byte]bool{0x19: true},
	}
	got, note := attachCartExtForROM(core, []*cartExt{ext}, rom)
	if got != ext || note == "" {
		t.Fatalf("claimed ROM: got %v note %q", got, note)
	}
	last := core.calls[len(core.calls)-1]
	if last.name != "emu_cart_attach_claimed" || last.args[0] != 0x3000 {
		t.Fatalf("claimed attach call: %+v", last)
	}
	// Old core without emu_cart_attach_claimed: refuse + detach.
	core2 := &fakeCartCore{
		has:        map[string]bool{"emu_cart_attach": true, "emu_cart_api_version": true, "emu_cart_builtin": true},
		apiVersion: 1,
		attachRet:  1,
		builtin:    map[byte]bool{0x19: true},
	}
	got, note = attachCartExtForROM(core2, []*cartExt{ext}, rom)
	if got != nil || note == "" {
		t.Fatalf("old core claim: got %v note %q", got, note)
	}
	last = core2.calls[len(core2.calls)-1]
	if last.name != "emu_cart_attach" || last.args[0] != 0 {
		t.Fatalf("old core must detach: %+v", last)
	}
	// A plain MBC5 ROM the extension does not claim: built-in wins.
	rom2 := make([]byte, 0x8000)
	rom2[0x147] = 0x19
	if got, _ := attachCartExtForROM(core, []*cartExt{ext}, rom2); got != nil {
		t.Fatalf("unclaimed MBC5: got %v, want nil", got)
	}
}

// TestApplyCartMapFile: a 256-byte <ROM name>.map beside the ROM is
// handed to emu_cart_set_map; a wrong-size file is ignored with a
// note; no file is silent.
func TestApplyCartMapFile(t *testing.T) {
	dir := t.TempDir()
	romPath := filepath.Join(dir, "gbmem-20261218-230000.gb")
	core := &fakeCartCore{has: map[string]bool{"emu_cart_set_map": true}}
	if note := applyCartMapFile(core, romPath); note != "" || len(core.calls) != 0 {
		t.Fatalf("no map file: note %q calls %v", note, core.calls)
	}
	mapPath := filepath.Join(dir, "gbmem-20261218-230000.map")
	if err := os.WriteFile(mapPath, make([]byte, 128), 0o644); err != nil {
		t.Fatal(err)
	}
	if note := applyCartMapFile(core, romPath); note == "" || len(core.calls) != 0 {
		t.Fatalf("128-byte map must be ignored: note %q calls %v", note, core.calls)
	}
	if err := os.WriteFile(mapPath, make([]byte, 256), 0o644); err != nil {
		t.Fatal(err)
	}
	if note := applyCartMapFile(core, romPath); note == "" || len(core.calls) != 1 {
		t.Fatalf("256-byte map: note %q calls %v", note, core.calls)
	}
	if c := core.calls[0]; c.name != "emu_cart_set_map" || c.args[1] != 256 {
		t.Fatalf("set_map call: %+v", c)
	}
}
