//go:build windows

package main

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"unsafe"
)

// copyTestFilterDLL copies the real LCD filter DLL into dir under
// the given name (the load is case-insensitive, 0.8.5).
func copyTestFilterDLL(t *testing.T, dir, name string) {
	t.Helper()
	b, err := os.ReadFile("testdata/filter/filter_lcd.dll")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), b, 0644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadFilterPluginsLCD(t *testing.T) {
	dir := t.TempDir()
	copyTestFilterDLL(t, dir, "filter_lcd.dll")
	plugins, errs := loadFilterPlugins(dir)
	if len(errs) != 0 {
		t.Fatalf("loadFilterPlugins errs = %v", errs)
	}
	if len(plugins) != 1 {
		t.Fatalf("loadFilterPlugins = %d plugins, want 1", len(plugins))
	}
	p := plugins[0]
	if p.dispName != "液晶" || p.dispVersion != "1.0" {
		t.Errorf("info = %q %q, want 液晶 1.0", p.dispName, p.dispVersion)
	}
	if p.caps != filterCapHistory|filterCapNoGhost {
		t.Errorf("caps = 0x%X, want HISTORY|NO_GHOST (0x03)", p.caps)
	}
	if p.systems != (1<<filterSysDMG)|(1<<filterSysCGB) {
		t.Errorf("systems = 0x%X, want DMG|CGB (0x06)", p.systems)
	}
	if p.scales != 0x1FC {
		t.Errorf("scales = 0x%X, want 0x1FC (2..8)", p.scales)
	}
	want := []string{"自動", "初代", "ポケット", "カラー", "にじみなし"}
	if len(p.variants) != len(want) {
		t.Fatalf("variants = %v, want %v", p.variants, want)
	}
	for i, v := range want {
		if p.variants[i] != v {
			t.Errorf("variant %d = %q, want %q", i, p.variants[i], v)
		}
	}
	// Menu: five items, "液晶：自動" etc.
	items := filterMenuItems(plugins)
	if len(items) != 5 || items[0].label != "液晶：自動" || items[4].label != "液晶：にじみなし" {
		t.Errorf("menu items = %v", items)
	}
}

func TestLoadFilterPluginsUppercaseName(t *testing.T) {
	dir := t.TempDir()
	copyTestFilterDLL(t, dir, "FILTER_LCD2.DLL")
	plugins, errs := loadFilterPlugins(dir)
	if len(errs) != 0 {
		t.Fatalf("loadFilterPlugins errs = %v", errs)
	}
	if len(plugins) != 1 {
		t.Fatalf("uppercase FILTER_LCD2.DLL: %d plugins, want 1", len(plugins))
	}
}

func TestLoadFilterPluginsNetworkImportRefused(t *testing.T) {
	dir := t.TempDir()
	// A filter DLL that statically links ws2_32 must be refused
	// before it is loaded (pluginimport.go).
	b, err := os.ReadFile(writeTestPE(t, []string{"ws2_32.dll"}))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "filter_net.dll"), b, 0644); err != nil {
		t.Fatal(err)
	}
	plugins, errs := loadFilterPlugins(dir)
	if len(plugins) != 0 {
		t.Fatalf("network filter DLL loaded: %d plugins, want 0", len(plugins))
	}
	if len(errs) != 1 {
		t.Fatalf("errs = %v, want 1 refusal", errs)
	}
	if !contains(errs[0], "ws2_32") {
		t.Errorf("refusal reason = %q, want it to name ws2_32", errs[0])
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// whiteImage returns a 160x144 image filled with c.
func whiteImage(c uint32) *Image {
	img := &Image{}
	ensure(img, 160, 144)
	for i := range img.Pix {
		img.Pix[i] = c
	}
	return img
}

// dstPixel reads one output pixel of a k=4 draw (640 wide).
func dstPixel(dst *Image, x, y int) uint32 {
	return dst.Pix[y*dst.W+x]
}

func TestFilterDrawLCD(t *testing.T) {
	dir := t.TempDir()
	copyTestFilterDLL(t, dir, "filter_lcd.dll")
	plugins, errs := loadFilterPlugins(dir)
	if len(errs) != 0 || len(plugins) != 1 {
		t.Fatalf("load: plugins=%d errs=%v", len(plugins), errs)
	}
	p := plugins[0]
	var sess filterSess
	work := &Image{}

	// Frame 1: white. Grid edges darken (150/256); the centre of a
	// block stays white.
	src := whiteImage(0xFFFFFF)
	img, smooth := filterDraw(&sess, filterChoice{builtin: -1, plugin: p, variant: 0}, nil, src, work, 576, 0)
	if img != work {
		t.Fatalf("filterDraw did not return the work buffer")
	}
	if smooth {
		t.Errorf("LCD must not request HALFTONE (no SMOOTH cap)")
	}
	if img.W != 640 || img.H != 576 {
		t.Fatalf("output size = %dx%d, want 640x576", img.W, img.H)
	}
	if got := dstPixel(img, 5, 5); got != 0xFFFFFF {
		t.Errorf("block centre (5,5) = 0x%06X, want white", got)
	}
	if got := dstPixel(img, 7, 5); got != 0x959595 {
		t.Errorf("grid edge (7,5) = 0x%06X, want 0x959595", got)
	}

	// Frame 2: black. The ghost mixes toward white (128/256):
	// 0 + (255-0)*128/256 = 127 per channel.
	src = whiteImage(0x000000)
	img, _ = filterDraw(&sess, filterChoice{builtin: -1, plugin: p, variant: 0}, nil, src, work, 576, 1)
	if got := dstPixel(img, 5, 5); got != 0x7F7F7F {
		t.Errorf("ghost centre (5,5) = 0x%06X, want 0x7F7F7F", got)
	}
	if got := dstPixel(img, 7, 5); got != 0x4A4A4A {
		t.Errorf("ghost grid edge (7,5) = 0x%06X, want 0x4A4A4A", got)
	}

	// Reset: the history is forgotten, so the next black frame is
	// black (no ghost from the white frame).
	sess.filterSessReset()
	img, _ = filterDraw(&sess, filterChoice{builtin: -1, plugin: p, variant: 0}, nil, src, work, 576, 2)
	if got := dstPixel(img, 5, 5); got != 0x000000 {
		t.Errorf("after reset centre (5,5) = 0x%06X, want black", got)
	}
}

func TestFilterDrawNoGhostVariant(t *testing.T) {
	dir := t.TempDir()
	copyTestFilterDLL(t, dir, "filter_lcd.dll")
	plugins, _ := loadFilterPlugins(dir)
	p := plugins[0]
	var sess filterSess
	work := &Image{}
	choice := filterChoice{builtin: -1, plugin: p, variant: 4} // にじみなし
	filterDraw(&sess, choice, nil, whiteImage(0xFFFFFF), work, 576, 0)
	img, _ := filterDraw(&sess, choice, nil, whiteImage(0x000000), work, 576, 1)
	if got := dstPixel(img, 5, 5); got != 0x000000 {
		t.Errorf("no-ghost variant centre = 0x%06X, want black (no ghost)", got)
	}
}

func TestFilterDrawSGBFallsBack(t *testing.T) {
	dir := t.TempDir()
	copyTestFilterDLL(t, dir, "filter_lcd.dll")
	plugins, _ := loadFilterPlugins(dir)
	p := plugins[0]
	var sess filterSess
	work := &Image{}
	src := &Image{}
	ensure(src, 256, 224)
	for i := range src.Pix {
		src.Pix[i] = 0x112233
	}
	// The LCD plugin has no SGB support: the screen draws plain.
	img, _ := filterDraw(&sess, filterChoice{builtin: -1, plugin: p, variant: 0}, nil, src, work, 896, 0)
	if img != src {
		t.Errorf("SGB must fall back to built-in none (return src), got %dx%d", img.W, img.H)
	}
	if sess.caller != nil {
		t.Errorf("SGB must not open a session")
	}
}

func TestFilterDrawOpenFailureFallsBack(t *testing.T) {
	dir := t.TempDir()
	copyTestFilterDLL(t, dir, "filter_lcd.dll")
	plugins, _ := loadFilterPlugins(dir)
	p := plugins[0]
	var sess filterSess
	work := &Image{}
	src := whiteImage(0xFFFFFF)
	// Variant 5 does not exist: open fails (E_PARAM).
	img, _ := filterDraw(&sess, filterChoice{builtin: -1, plugin: p, variant: 5}, nil, src, work, 576, 0)
	if img != src {
		t.Errorf("open failure must fall back to built-in none")
	}
	if !sess.failed {
		t.Errorf("failed flag must be set after open failure")
	}
	// Same choice again: no retry, still plain.
	img, _ = filterDraw(&sess, filterChoice{builtin: -1, plugin: p, variant: 5}, nil, src, work, 576, 1)
	if img != src {
		t.Errorf("failed session must stay on none")
	}
	// Another variant: a fresh session opens and draws.
	img, _ = filterDraw(&sess, filterChoice{builtin: -1, plugin: p, variant: 0}, nil, src, work, 576, 2)
	if img != work {
		t.Errorf("new variant must open a fresh session")
	}
	if sess.failed {
		t.Errorf("failed flag must clear on a new key")
	}
}

// TestFilterCallerBatteryLevelAbsent: a plugin without batteryLevel
// (an old 40-byte FilterApi table, like filter_battery.dll 1.2, or
// a NULL pointer) reports full (1000): no battery effect, and the
// host never calls a missing function pointer.
func TestFilterCallerBatteryLevelAbsent(t *testing.T) {
	c := &filterWindowsCaller{}
	if got := c.batteryLevel(12345); got != 1000 {
		t.Errorf("batteryLevel with no function = %d, want 1000", got)
	}
	if got := c.batteryLevel(0); got != 1000 {
		t.Errorf("batteryLevel with no session = %d, want 1000", got)
	}
}

// TestFilterCallerBatteryLevelShortTable: a 40-byte FilterApi table
// (Real Battery 1.2, no batteryLevel) must not crash the first
// frame. The 8 bytes past the table read as garbage — that DLL gave
// -1 — and the old code stored the garbage as fnBatteryLevel, which
// the == 0 guard cannot catch, so SyscallN jumped to -1
// (0xc0000005 at 0xffffffffffffffff). newFilterWindowsCaller must
// leave fnBatteryLevel 0 for a short table, so batteryLevel()
// reports full (1000).
func TestFilterCallerBatteryLevelShortTable(t *testing.T) {
	// Fake 40-byte table, with 0xFF bytes past its end (the garbage
	// Real Battery 1.2's memory gave for the missing pointer).
	var raw [48]byte
	binary.LittleEndian.PutUint32(raw[4:8], 40) // structSize
	for _, off := range []int{8, 16, 24, 32} {
		binary.LittleEndian.PutUint64(raw[off:off+8], 0x1000)
	}
	for i := 40; i < 48; i++ {
		raw[i] = 0xFF
	}
	p := &filterPlugin{
		funcs: filterFuncsPresent(40),
		api:   uintptr(unsafe.Pointer(&raw[0])),
	}
	c := newFilterWindowsCaller(p)
	if c.fnBatteryLevel != 0 {
		t.Fatalf("fnBatteryLevel = %#x, want 0 (short table must not yield a pointer)", c.fnBatteryLevel)
	}
	if got := c.batteryLevel(12345); got != 1000 {
		t.Errorf("batteryLevel = %d, want 1000", got)
	}
}

// TestAppNoteBatteryLevel: the level/prev/click bookkeeping in
// filterDraw's update path. The click fires exactly once, on the
// first transition to 0; later 0s do not replay it. app.audio is
// nil here, so the click is counted but not played.
func TestAppNoteBatteryLevel(t *testing.T) {
	// Save and restore the globals this touches.
	oldLevel, oldPrev, oldClicks := app.batteryLevel, app.batteryLevelPrev, app.batteryClicks
	oldAudio := app.audio
	defer func() {
		app.batteryLevel, app.batteryLevelPrev, app.batteryClicks = oldLevel, oldPrev, oldClicks
		app.audio = oldAudio
	}()
	app.audio = nil
	app.batteryLevel, app.batteryLevelPrev, app.batteryClicks = 1000, 1000, 0

	appNoteBatteryLevel(500)
	if app.batteryLevel != 500 || app.batteryLevelPrev != 500 || app.batteryClicks != 0 {
		t.Errorf("after 500: level=%d prev=%d clicks=%d, want 500 500 0",
			app.batteryLevel, app.batteryLevelPrev, app.batteryClicks)
	}
	appNoteBatteryLevel(0)
	if app.batteryLevel != 0 || app.batteryLevelPrev != 0 || app.batteryClicks != 1 {
		t.Errorf("after 0: level=%d prev=%d clicks=%d, want 0 0 1",
			app.batteryLevel, app.batteryLevelPrev, app.batteryClicks)
	}
	// Still dead: no second click.
	appNoteBatteryLevel(0)
	if app.batteryClicks != 1 {
		t.Errorf("after second 0: clicks=%d, want 1", app.batteryClicks)
	}
	// Back to full (filter switched): no click, and the state is
	// ready for a fresh fade.
	appNoteBatteryLevel(1000)
	if app.batteryLevel != 1000 || app.batteryLevelPrev != 1000 || app.batteryClicks != 1 {
		t.Errorf("after 1000: level=%d prev=%d clicks=%d, want 1000 1000 1",
			app.batteryLevel, app.batteryLevelPrev, app.batteryClicks)
	}
	// Out of range: clamped to full, no click.
	appNoteBatteryLevel(5000)
	if app.batteryLevel != 1000 {
		t.Errorf("after 5000: level=%d, want 1000 (clamped)", app.batteryLevel)
	}
}
