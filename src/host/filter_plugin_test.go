package main

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func fakeFilterPlugin() *filterPlugin {
	return &filterPlugin{
		name: "filter_lcd.dll", dispName: "液晶", dispVersion: "1.0",
		caps:     filterCapHistory | filterCapNoGhost,
		systems:  (1 << filterSysDMG) | (1 << filterSysCGB),
		scales:   0x1FC,
		variants: []string{"自動", "初代", "ポケット", "カラー", "にじみなし"},
	}
}

func TestFilterChooseScale(t *testing.T) {
	cases := []struct {
		scales uint32
		k      int
		want   int
		ok     bool
	}{
		{0x1FC, 4, 4, true}, // LCD: 2..8, exact
		{0x1FC, 2, 2, true}, // smallest
		{0x1FC, 8, 8, true}, // largest
		{0x1FC, 1, 2, true}, // below range: nearest larger
		{0x1FC, 9, 8, true}, // above range: clamped to 8, then exact
		{0x04, 4, 2, true},  // only 2x: nearest smaller
		{0x04, 3, 2, true},  // only 2x: nearest smaller
		{0x100, 4, 8, true}, // only 8x: nearest larger
		{0x00, 4, 0, false}, // no scales at all
		{0x10, 4, 4, true},  // only 4x
		{0x10, 5, 4, true},  // only 4x, k=5 -> smaller
		{0x10, 3, 4, true},  // only 4x, k=3 -> larger
	}
	for _, c := range cases {
		got, ok := filterChooseScale(c.scales, c.k)
		if got != c.want || ok != c.ok {
			t.Errorf("filterChooseScale(0x%X, %d) = (%d, %v), want (%d, %v)", c.scales, c.k, got, ok, c.want, c.ok)
		}
	}
}

func TestFilterScaleK(t *testing.T) {
	cases := []struct {
		destH, srcH, want int
	}{
		{576, 144, 4},  // exact
		{288, 144, 2},  // exact
		{600, 144, 5},  // not exact: 4 + 1
		{144, 144, 2},  // minimum 2
		{2000, 144, 8}, // clamped to 8
		{100, 144, 2},  // below 1x: minimum 2
	}
	for _, c := range cases {
		if got := filterScaleK(c.destH, c.srcH); got != c.want {
			t.Errorf("filterScaleK(%d, %d) = %d, want %d", c.destH, c.srcH, got, c.want)
		}
	}
}

func TestFilterParseConfig(t *testing.T) {
	cases := []struct {
		v         string
		builtin   int
		pluginSel string
		ok        bool
	}{
		{"0", 0, "", true},
		{"2", 2, "", true},
		{"4", 4, "", true},
		{"5", 0, "", false},  // out of range
		{"-1", 0, "", false}, // out of range
		{"x", 0, "", false},
		{"", 0, "", false},
		{"plugin:filter_lcd:0", FilterNearest, "filter_lcd:0", true},
		{"plugin:filter_lcd:4", FilterNearest, "filter_lcd:4", true},
		{"plugin:filter_lcd", FilterNearest, "filter_lcd", true}, // variant defaults to 0
		{"plugin:", 0, "", false},
		{"plugin:filter_lcd:x", 0, "", false},
		{"plugin:filter_lcd:-1", 0, "", false},
	}
	for _, c := range cases {
		b, p, ok := filterParseConfig(c.v)
		if b != c.builtin || p != c.pluginSel || ok != c.ok {
			t.Errorf("filterParseConfig(%q) = (%d, %q, %v), want (%d, %q, %v)", c.v, b, p, ok, c.builtin, c.pluginSel, c.ok)
		}
	}
}

func TestFilterFormatConfigRoundTrip(t *testing.T) {
	for _, v := range []string{"0", "2", "4", "plugin:filter_lcd:0", "plugin:filter_lcd:4"} {
		b, p, ok := filterParseConfig(v)
		if !ok {
			t.Fatalf("filterParseConfig(%q) not ok", v)
		}
		if got := filterFormatConfig(b, p); got != v {
			t.Errorf("round-trip %q -> %q", v, got)
		}
	}
	if got := filterFormatConfig(2, ""); got != "2" {
		t.Errorf("filterFormatConfig(2, \"\") = %q, want \"2\"", got)
	}
}

func TestFilterMenuItems(t *testing.T) {
	p := fakeFilterPlugin()
	items := filterMenuItems([]*filterPlugin{p})
	want := []string{"液晶：自動", "液晶：初代", "液晶：ポケット", "液晶：カラー", "液晶：にじみなし"}
	if len(items) != len(want) {
		t.Fatalf("filterMenuItems = %d items, want %d", len(items), len(want))
	}
	for i, w := range want {
		if items[i].label != w {
			t.Errorf("item %d label = %q, want %q", i, items[i].label, w)
		}
		if items[i].plugin != p || items[i].variant != i {
			t.Errorf("item %d = plugin %v variant %d, want lcd variant %d", i, items[i].plugin, items[i].variant, i)
		}
	}
	if got := filterMenuItems(nil); len(got) != 0 {
		t.Errorf("filterMenuItems(nil) = %d items, want 0", len(got))
	}
	// A plugin with no variants is one variant (the name alone).
	one := &filterPlugin{name: "filter_x.dll", dispName: "X", variants: []string{""}}
	items = filterMenuItems([]*filterPlugin{one})
	if len(items) != 1 || items[0].label != "X" {
		t.Errorf("no-variant plugin menu = %v, want [X]", items)
	}
}

func TestFilterResolveChoice(t *testing.T) {
	p := fakeFilterPlugin()
	plugins := []*filterPlugin{p}
	// Plugin present: the plugin variant wins.
	c := filterResolveChoice(FilterNearest, "filter_lcd:3", plugins)
	if c.plugin != p || c.variant != 3 || c.builtin != -1 {
		t.Errorf("resolve plugin: got %+v", c)
	}
	// Plugin missing: fall back to the built-in index, config untouched.
	c = filterResolveChoice(2, "filter_lcd:0", nil)
	if c.plugin != nil || c.builtin != 2 {
		t.Errorf("resolve missing plugin: got %+v, want builtin 2", c)
	}
	// Variant out of range: fall back too.
	c = filterResolveChoice(1, "filter_lcd:9", plugins)
	if c.plugin != nil || c.builtin != 1 {
		t.Errorf("resolve bad variant: got %+v, want builtin 1", c)
	}
	// No plugin selection: built-in.
	c = filterResolveChoice(4, "", plugins)
	if c.plugin != nil || c.builtin != 4 {
		t.Errorf("resolve builtin: got %+v", c)
	}
	// Name match is case-insensitive and ignores the .dll suffix.
	c = filterResolveChoice(FilterNearest, "FILTER_LCD:1", plugins)
	if c.plugin != p || c.variant != 1 {
		t.Errorf("resolve case-insensitive: got %+v", c)
	}
}

func TestFilterLabel(t *testing.T) {
	if got := filterLabel(filterChoice{builtin: 0}); got != filterNames[0] {
		t.Errorf("builtin label = %q", got)
	}
	p := fakeFilterPlugin()
	if got := filterLabel(filterChoice{builtin: -1, plugin: p, variant: 0}); got != "液晶：自動" {
		t.Errorf("plugin label = %q, want 液晶：自動", got)
	}
}

func TestFilterSystemFor(t *testing.T) {
	if got := filterSystemFor(160, 144, false); got != filterSysDMG {
		t.Errorf("DMG frame = %d", got)
	}
	if got := filterSystemFor(160, 144, true); got != filterSysCGB {
		t.Errorf("CGB frame = %d", got)
	}
	if got := filterSystemFor(256, 224, true); got != filterSysSGB {
		t.Errorf("SGB frame = %d", got)
	}
	if got := filterSystemFor(256, 224, false); got != filterSysSGB {
		t.Errorf("SGB frame (mono) = %d", got)
	}
}

func TestFilterSupportsSystem(t *testing.T) {
	p := fakeFilterPlugin()
	if !filterSupportsSystem(p, filterSysDMG) || !filterSupportsSystem(p, filterSysCGB) {
		t.Errorf("LCD must support DMG and CGB")
	}
	if filterSupportsSystem(p, filterSysSGB) {
		t.Errorf("LCD must not support SGB")
	}
	if filterSupportsSystem(nil, filterSysDMG) {
		t.Errorf("nil plugin must support nothing")
	}
	if filterSupportsSystem(p, 0) || filterSupportsSystem(p, 4) {
		t.Errorf("out-of-range system must not match")
	}
}

func TestFilterSystemsText(t *testing.T) {
	if got := filterSystemsText((1 << filterSysDMG) | (1 << filterSysCGB)); got != "DMG, CGB" {
		t.Errorf("systems text = %q", got)
	}
	if got := filterSystemsText(1 << filterSysSGB); got != "SGB" {
		t.Errorf("systems text = %q", got)
	}
	if got := filterSystemsText(0); got != "" {
		t.Errorf("systems text = %q, want empty", got)
	}
}

func TestFilterNoGhostActive(t *testing.T) {
	p := fakeFilterPlugin()
	c := filterChoice{builtin: -1, plugin: p, variant: 0}
	if !filterNoGhostActive(c, filterSysDMG) {
		t.Errorf("LCD on DMG must stop host ghosting")
	}
	if !filterNoGhostActive(c, filterSysCGB) {
		t.Errorf("LCD on CGB must stop host ghosting")
	}
	// The plugin cannot run on SGB, so it must not stop ghosting
	// there (the menu greys it out; this is the safety net).
	if filterNoGhostActive(c, filterSysSGB) {
		t.Errorf("LCD on SGB must not stop host ghosting")
	}
	// Built-in filters never stop host ghosting.
	if filterNoGhostActive(filterChoice{builtin: FilterLCD}, filterSysDMG) {
		t.Errorf("built-in LCD must not stop host ghosting")
	}
	// A plugin without the NO_GHOST cap does not stop it either.
	plain := fakeFilterPlugin()
	plain.caps = filterCapHistory
	if filterNoGhostActive(filterChoice{builtin: -1, plugin: plain, variant: 0}, filterSysDMG) {
		t.Errorf("plugin without NO_GHOST must not stop host ghosting")
	}
}

// ------------------------------------------------------------------
// Network-import check (pluginimport.go, debug/pe)
//
// writeTestPE builds a minimal PE32 file with the given import DLL
// names. debug/pe's ImportedSymbols only lists a DLL when its thunk
// table names at least one function, so each descriptor gets an
// import name table (one entry, "F") as well as its Name string.

func writeTestPE(t *testing.T, imports []string) string {
	t.Helper()
	// File layout: DOS header (0x80) + PE header + one .idata section
	// (file offset 0x200, RVA 0x1000).
	const fileSize = 0x400
	b := make([]byte, fileSize)
	b[0], b[1] = 'M', 'Z'
	binary.LittleEndian.PutUint32(b[0x3C:], 0x80)
	copy(b[0x80:], []byte{'P', 'E', 0, 0})
	// COFF header at 0x84: Machine 0x14c, 1 section, opt header 224.
	coff := 0x84
	binary.LittleEndian.PutUint16(b[coff:], 0x14c)
	binary.LittleEndian.PutUint16(b[coff+2:], 1)
	binary.LittleEndian.PutUint16(b[coff+16:], 224)
	// Optional header PE32 at 0x98: Magic 0x10B, NumberOfRvaAndSizes 16,
	// import directory (entry 1) RVA 0x1000 size 0x100.
	opt := 0x98
	binary.LittleEndian.PutUint16(b[opt:], 0x10B)
	binary.LittleEndian.PutUint32(b[opt+92:], 16)
	binary.LittleEndian.PutUint32(b[opt+96+8:], 0x1000)
	binary.LittleEndian.PutUint32(b[opt+96+12:], 0x100)
	// Section header at 0x98+224: .idata, RVA 0x1000, raw 0x200, size 0x200.
	sec := opt + 224
	copy(b[sec:], []byte(".idata\x00\x00"))
	binary.LittleEndian.PutUint32(b[sec+8:], 0x100)
	binary.LittleEndian.PutUint32(b[sec+12:], 0x1000)
	binary.LittleEndian.PutUint32(b[sec+16:], 0x200)
	binary.LittleEndian.PutUint32(b[sec+20:], 0x200)
	rva := func(off int) uint32 { return uint32(0x1000 + (off - 0x200)) }
	// Import descriptors at file offset 0x200, then one import name
	// table (8 bytes: [hint/name RVA, 0]) and one hint/name ("F")
	// per import, then the DLL name strings.
	n := len(imports)
	desc := 0x200
	ints := desc + (n+1)*20
	hints := ints + n*8
	names := hints + n*4
	for i, name := range imports {
		binary.LittleEndian.PutUint32(b[desc+i*20:], rva(ints+i*8))    // OriginalFirstThunk
		binary.LittleEndian.PutUint32(b[desc+i*20+12:], rva(names))    // Name
		binary.LittleEndian.PutUint32(b[desc+i*20+16:], rva(ints+i*8)) // FirstThunk
		binary.LittleEndian.PutUint32(b[ints+i*8:], rva(hints+i*4))    // INT[0] = hint/name
		binary.LittleEndian.PutUint16(b[hints+i*4:], 0)                // hint
		b[hints+i*4+2] = 'F'                                           // name "F"
		copy(b[names:], name)
		names += len(name) + 1
	}
	path := filepath.Join(t.TempDir(), "test.dll")
	if err := os.WriteFile(path, b, 0644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDllNetworkImport(t *testing.T) {
	// Crafted PEs.
	if got, err := dllNetworkImport(writeTestPE(t, []string{"WS2_32.dll"})); err != nil || got != "WS2_32.dll" {
		t.Errorf("ws2_32 import: got (%q, %v), want (WS2_32.dll, nil)", got, err)
	}
	if got, err := dllNetworkImport(writeTestPE(t, []string{"wininet.dll"})); err != nil || got != "wininet.dll" {
		t.Errorf("wininet import: got (%q, %v)", got, err)
	}
	if got, err := dllNetworkImport(writeTestPE(t, []string{"KERNEL32.dll"})); err != nil || got != "" {
		t.Errorf("kernel32 import: got (%q, %v), want (\"\", nil)", got, err)
	}
	if got, err := dllNetworkImport(writeTestPE(t, nil)); err != nil || got != "" {
		t.Errorf("no imports: got (%q, %v), want (\"\", nil)", got, err)
	}
	// Not a PE file: an error, not a refusal.
	bad := filepath.Join(t.TempDir(), "junk.dll")
	os.WriteFile(bad, []byte("this is not a DLL"), 0644)
	if got, err := dllNetworkImport(bad); err == nil || got != "" {
		t.Errorf("junk file: got (%q, %v), want (\"\", error)", got, err)
	}
	// Real DLLs in the tree.
	for _, rel := range []string{
		"testdata/filter/filter_lcd.dll",           // no imports at all
		"testdata/dumper/dumper_fake.dll",          // kernel32 only
		"testdata/dumper/dumper_cheapdumperjp.dll", // kernel32 only
	} {
		if got, err := dllNetworkImport(rel); err != nil || got != "" {
			t.Errorf("%s: got (%q, %v), want (\"\", nil)", rel, got, err)
		}
	}
	// The network list itself: every entry must match with and
	// without the ".dll" suffix (dllNetworkImport compares both).
	for _, lib := range []string{"ws2_32.dll", "WSOCK32.DLL", "WinHttp"} {
		p := writeTestPE(t, []string{lib})
		if got, err := dllNetworkImport(p); err != nil || got == "" {
			t.Errorf("%s: got (%q, %v), want a match", lib, got, err)
		}
	}
	// A name that merely contains a network name is not a match.
	if got, err := dllNetworkImport(writeTestPE(t, []string{"myws2_32.dll"})); err != nil || got != "" {
		t.Errorf("myws2_32.dll: got (%q, %v), want (\"\", nil)", got, err)
	}
}

func TestFilterFuncsPresent(t *testing.T) {
	cases := []struct {
		size uint32
		want [5]bool // open/close/apply/reset/batteryLevel
	}{
		{0, [5]bool{false, false, false, false, false}},
		{8, [5]bool{false, false, false, false, false}}, // not even open
		{16, [5]bool{true, false, false, false, false}}, // open only
		{32, [5]bool{true, true, true, false, false}},   // through apply
		{39, [5]bool{true, true, true, false, false}},   // just short of reset
		{40, [5]bool{true, true, true, true, false}},    // the original v1 table: no batteryLevel (filter_battery.dll 1.2)
		{47, [5]bool{true, true, true, true, false}},    // just short of batteryLevel
		{48, [5]bool{true, true, true, true, true}},     // full table with batteryLevel
		{100, [5]bool{true, true, true, true, true}},    // longer (future) table
	}
	for _, c := range cases {
		if got := filterFuncsPresent(c.size); got != c.want {
			t.Errorf("filterFuncsPresent(%d) = %v, want %v", c.size, got, c.want)
		}
	}
}
