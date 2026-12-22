package main

import (
	"os"
	"path/filepath"
	"testing"
)

// Per-device DirectInput button mappings (0.8.7) survive a
// save/load round-trip through config.ini, including a device name
// containing a comma.
func TestPadMapConfigRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.ini")
	c := defaultConfig()
	c.PadMaps["dinput:BGCFC801"] = [8]int{101, 103, 100, 102, 1, 0, 2, 3}
	c.PadMaps["dinput:USB Gamepad, 8 buttons"] = [8]int{-1, -1, -1, -1, 4, 5, 6, 7}
	// Axis D-pad (fix5): a Saturn-style pad reports the D-pad as
	// X/Y axes, so its directions are 200-203. These must survive a
	// save/load round-trip too — the loader used to reject them.
	c.PadMaps["dinput:SaturnPad"] = [8]int{201, 200, 202, 203, 4, 2, 8, 9}
	// XInput / DS4 mappings (fix37): the new source ranges
	// (300-331 XInput, 400-413 DS4) must survive a round-trip too,
	// including an identity containing '#' (the loader strips
	// comments on " # " only).
	c.PadMaps["xinput#0"] = [8]int{303, 302, 300, 301, 313, 312, 305, 304}
	c.PadMaps["xinput:\\\\?\\hid#vid_045e&pid_02ff"] = [8]int{320, 321, 322, 323, 330, 331, 324, 325}
	c.PadMaps["ds4:\\\\?\\hid#vid_054c&pid_05c4"] = [8]int{102, 103, 100, 101, 401, 402, 408, 409}
	c.PadMaps["ds4#0"] = [8]int{400, 401, 402, 403, 404, 405, 406, 407}
	saveConfig(path, c)
	loaded := loadConfig(path)
	for id, want := range c.PadMaps {
		got, ok := loaded.PadMaps[id]
		if !ok {
			t.Errorf("loadConfig lost padmap %q", id)
			continue
		}
		if got != want {
			t.Errorf("loadConfig padmap %q = %v, want %v", id, got, want)
		}
	}
}

// Malformed padmap lines are ignored; a later line for the same
// device replaces the earlier one.
func TestPadMapConfigMalformed(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.ini")
	content := "padmap=dinput:Good,101,103,100,102,1,0,2,3\n" +
		"padmap=dinput:Bad,1,2,3\n" + // too few values
		"padmap=dinput:Bad2,0,0,0,0,0,0,0,999\n" + // out of range
		"padmap=dinput:Bad3,0,0,0,0,0,0,0,204\n" + // axis range ends at 203 (fix5)
		"padmap=dinput:Good,0,1,2,3,4,5,6,7\n" // replaces the first Good line
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	loaded := loadConfig(path)
	if got, ok := loaded.PadMaps["dinput:Good"]; !ok || got != [8]int{0, 1, 2, 3, 4, 5, 6, 7} {
		t.Errorf("loadConfig padmap dinput:Good = %v (ok=%v), want {0 1 2 3 4 5 6 7}", got, ok)
	}
	if _, ok := loaded.PadMaps["dinput:Bad"]; ok {
		t.Errorf("loadConfig kept malformed padmap dinput:Bad")
	}
	if _, ok := loaded.PadMaps["dinput:Bad2"]; ok {
		t.Errorf("loadConfig kept out-of-range padmap dinput:Bad2")
	}
	if _, ok := loaded.PadMaps["dinput:Bad3"]; ok {
		t.Errorf("loadConfig kept out-of-range padmap dinput:Bad3")
	}
}

// Controller device identities (fix10) survive a save/load
// round-trip through config.ini. saveConfig writes them with a
// trailing " # comment", and loadConfig used to split the value on
// a bare '#', which cut "dinput#0" down to "dinput" — parsePadID
// rejects that, so the assignment was lost on every load (リコ's
// config 2026-12-08: pad1= empty, pad1name= set). The comment is
// now stripped on " # " (space-hash-space), the separator
// saveConfig actually writes.
func TestPadIDConfigRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.ini")
	c := defaultConfig()
	c.Pad1, c.Pad1Name = "dinput#0", "Microsoft PC ジョイスティック ドライバー"
	c.Pad2, c.Pad2Name = "dinput#2", "Microsoft PC ジョイスティック ドライバー"
	saveConfig(path, c)
	loaded := loadConfig(path)
	if loaded.Pad1 != "dinput#0" {
		t.Errorf("loadConfig Pad1 = %q, want dinput#0", loaded.Pad1)
	}
	if loaded.Pad2 != "dinput#2" {
		t.Errorf("loadConfig Pad2 = %q, want dinput#2", loaded.Pad2)
	}
	if loaded.Pad1Name != "Microsoft PC ジョイスティック ドライバー" {
		t.Errorf("loadConfig Pad1Name = %q, want Microsoft PC ジョイスティック ドライバー", loaded.Pad1Name)
	}
	// XInput index identity, and a display name with a
	// duplicate-name suffix ("Foo #2") whose '#' has no space
	// after it, so the comment stripper must leave it alone.
	c = defaultConfig()
	c.Pad1, c.Pad1Name = "xinput#1", "DualShock 4 #2"
	saveConfig(path, c)
	loaded = loadConfig(path)
	if loaded.Pad1 != "xinput#1" {
		t.Errorf("loadConfig Pad1 = %q, want xinput#1", loaded.Pad1)
	}
	if loaded.Pad1Name != "DualShock 4 #2" {
		t.Errorf("loadConfig Pad1Name = %q, want DualShock 4 #2", loaded.Pad1Name)
	}
}

// fix17: the default palette follows the ROM's CGB flag ($0143):
// DMG-only -> オリジナル, CGB-compatible -> ポケット, CGB-only
// and anything else -> no change.
func TestAutoPaletteForROM(t *testing.T) {
	mk := func(flag byte) []byte {
		d := make([]byte, 0x200)
		d[0x143] = flag
		return d
	}
	cases := []struct {
		flag byte
		want int
		ok   bool
	}{
		{0x00, palOriginal, true},
		{0x80, palPocket, true},
		{0xC0, 0, false}, // CGB-only: DMG palette unused, no change
		{0x01, 0, false}, // invalid flag: keep current palette
		{0x40, 0, false},
	}
	for _, c := range cases {
		got, ok := autoPaletteForROM(mk(c.flag))
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("autoPaletteForROM($%02X) = (%d, %v), want (%d, %v)",
				c.flag, got, ok, c.want, c.ok)
		}
	}
	if got, ok := autoPaletteForROM(make([]byte, 0x100)); ok || got != 0 {
		t.Errorf("autoPaletteForROM(short data) = (%d, %v), want (0, false)", got, ok)
	}
	// The named indices must match the menu order.
	if palettes[palOriginal].Name != "オリジナル（初代の黄緑）" {
		t.Errorf("palOriginal = %q", palettes[palOriginal].Name)
	}
	if palettes[palPocket].Name != "ポケット" {
		t.Errorf("palPocket = %q", palettes[palPocket].Name)
	}
	if palettes[palGreen].Name != "グリーン（BGB風）" {
		t.Errorf("palGreen = %q", palettes[palGreen].Name)
	}
}

// SGB frame source (fix25, 0.8.7.2) survives a save/load round-trip
// through config.ini; out-of-range values fall back to the default
// (game's border, 0).
func TestSGBBorderConfigRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.ini")
	c := defaultConfig()
	if c.SGBBorder != 0 {
		t.Errorf("default SGBBorder = %d, want 0", c.SGBBorder)
	}
	c.SGBBorder = 1
	saveConfig(path, c)
	if loaded := loadConfig(path); loaded.SGBBorder != 1 {
		t.Errorf("loadConfig SGBBorder = %d, want 1", loaded.SGBBorder)
	}
	// Out of range: falls back to 0.
	if err := os.WriteFile(path, []byte("sgbborder=7\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if loaded := loadConfig(path); loaded.SGBBorder != 0 {
		t.Errorf("loadConfig sgbborder=7 = %d, want 0", loaded.SGBBorder)
	}
}

// Empty string settings are written with their comment
// ("dumpport= # remembered ..."). The loader trims the value first,
// so it used to read the comment text itself as the value, and the
// text grew on every save. Empty, already-duplicated, plain, and
// commented values must all load correctly.
func TestEmptyValueCommentConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.ini")
	content := "dumpport= # remembered COM port for the ROM dumper\n" +
		"dumpsystem=# target system for ROM dumps # target system for ROM dumps\n" +
		"pad1name= # remembered display name for 1P's controller\n" +
		"pad2name=Foo #2 # remembered display name for 2P's controller\n"
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	loaded := loadConfig(path)
	if loaded.DumpPort != "" {
		t.Errorf("DumpPort = %q, want empty", loaded.DumpPort)
	}
	if loaded.DumpSystem != "" {
		t.Errorf("DumpSystem = %q, want empty", loaded.DumpSystem)
	}
	if loaded.Pad1Name != "" {
		t.Errorf("Pad1Name = %q, want empty", loaded.Pad1Name)
	}
	if loaded.Pad2Name != "Foo #2" {
		t.Errorf("Pad2Name = %q, want %q", loaded.Pad2Name, "Foo #2")
	}
	// A plain value with its comment, and a save/load round-trip of
	// the empty value, must both stay stable.
	content = "dumpport=COM5 # remembered COM port for the ROM dumper\n" +
		"dumpsystem=gb # target system for ROM dumps\n"
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	loaded = loadConfig(path)
	if loaded.DumpPort != "COM5" || loaded.DumpSystem != "gb" {
		t.Errorf("DumpPort/DumpSystem = %q/%q, want COM5/gb", loaded.DumpPort, loaded.DumpSystem)
	}
	saveConfig(path, defaultConfig())
	loaded = loadConfig(path)
	if loaded.DumpPort != "" || loaded.DumpSystem != "" || loaded.Pad1Name != "" {
		t.Errorf("round-trip empty values = %q/%q/%q, want all empty",
			loaded.DumpPort, loaded.DumpSystem, loaded.Pad1Name)
	}
}
