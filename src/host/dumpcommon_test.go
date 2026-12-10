// Tests for the shared GB ROM dumper helpers (dumpcommon.go).
// Run on Linux: cd src/host && go test -run TestGB -v .
// (The Windows-only files are excluded by build tags, so only the
// tag-free files are compiled here.)
//
// 0.8.5: the built-in dumper's session/packet tests lived here too
// (dumpproto_test.go). They were deleted with the built-in dumper;
// only the shared-helper tests remain. The plugin path is covered
// by dumper_plugin_test.go (Linux) and dumper_plugin_windows_test.go
// (Windows, fake DLLs).

package main

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func makeTestROM(title string, cgb bool) []byte {
	rom := make([]byte, 32*1024)
	copy(rom[0x104:], gbNintendoLogo[:])
	if cgb {
		copy(rom[0x134:], []byte(title))
		rom[0x143] = 0x80
	} else {
		copy(rom[0x134:], []byte(title))
	}
	rom[0x147] = 0x00 // ROM ONLY
	rom[0x148] = 0x00 // 32 KB
	rom[0x149] = 0x00 // no RAM
	rom[0x14D] = gbHeaderChecksum(rom)
	return rom
}
func TestGBSRAMSize(t *testing.T) {
	// header builds a 0x150-byte header with the given cart type and
	// RAM size code, then fixes the header checksum (irrelevant here,
	// but keeps the header well-formed).
	header := func(cartType, ramCode byte) []byte {
		h := make([]byte, 0x150)
		copy(h[0x104:], gbNintendoLogo[:])
		h[0x147] = cartType
		h[0x149] = ramCode
		h[0x14D] = gbHeaderChecksum(h)
		return h
	}
	cases := []struct {
		typ, code byte
		want      int
		ok        bool
	}{
		{0x00, 0, 0, true},        // ROM ONLY, no RAM
		{0x03, 0, 0, true},        // MBC1+RAM+BATTERY, $0149==0 -> no save
		{0x03, 1, 0x800, true},    // $0149==1 -> 2 KB
		{0x03, 2, 0x2000, true},   // $0149==2 -> 8 KB
		{0x03, 3, 0x8000, true},   // $0149==3 -> 32 KB
		{0x03, 4, 0x20000, true},  // $0149==4 -> 128 KB
		{0x03, 5, 0x10000, true},  // $0149==5 -> 64 KB
		{0x03, 6, 0, false},       // unknown RAM size code
		{0x05, 0, 512, true},      // MBC2, $0149==0 -> 512
		{0x05, 1, 512, true},      // MBC2, $0149==1 -> 512 (not 0x800)
		{0x06, 1, 512, true},      // MBC2+BATTERY -> 512
		{0x08, 0, 0x2000, true},   // ROM+RAM, $0149==0 -> 8 KB
		{0x09, 0, 0x2000, true},   // ROM+RAM+BATTERY, $0149==0 -> 8 KB
		{0x09, 2, 0x2000, true},   // ROM+RAM+BATTERY, $0149==2 -> 8 KB
		{0x13, 3, 0x8000, true},   // MBC3+RAM+BATTERY (Pokemon Crystal class)
		{0x20, 3, 0x108000, true}, // MBC6: 32 KB SRAM + 1 MB flash streamed
		{0x20, 0, 0x108000, true}, // MBC6 regardless of $0149
		{0x22, 0, 512, true},      // MBC7 EEPROM: 512 fallback (PROGRESS may say 256)
		{0x22, 2, 512, true},      // MBC7 regardless of $0149
		{0xFD, 0, 32, true},       // TAMA5: 32-byte internal RAM, $0149==0
		{0xFD, 1, 32, true},       // TAMA5 regardless of $0149
	}
	for _, c := range cases {
		got, ok := gbSRAMSize(header(c.typ, c.code))
		if got != c.want || ok != c.ok {
			t.Errorf("gbSRAMSize(type=%02X code=%d) = %d,%v want %d,%v",
				c.typ, c.code, got, ok, c.want, c.ok)
		}
	}
	if _, ok := gbSRAMSize(make([]byte, 0x100)); ok {
		t.Error("short header reports a size")
	}
}

func TestValidateGBHeader(t *testing.T) {
	rom := makeTestROM("TESTGAME", false)
	if err := validateGBHeader(rom); err != nil {
		t.Fatalf("valid ROM rejected: %v", err)
	}
	// too small
	if err := validateGBHeader(rom[:0x100]); err == nil {
		t.Fatal("short ROM accepted")
	}
	// bad logo
	bad := makeTestROM("TESTGAME", false)
	bad[0x104] ^= 0xFF
	if err := validateGBHeader(bad); err == nil {
		t.Fatal("bad logo accepted")
	}
	// bad header checksum
	bad = makeTestROM("TESTGAME", false)
	bad[0x134] ^= 0x01 // change title byte without fixing checksum
	if err := validateGBHeader(bad); err == nil {
		t.Fatal("bad header checksum accepted")
	}
	// bad ROM size code
	bad = makeTestROM("TESTGAME", false)
	bad[0x148] = 0x09
	bad[0x14D] = gbHeaderChecksum(bad)
	if err := validateGBHeader(bad); err == nil {
		t.Fatal("bad ROM size code accepted")
	}
	// all-FF dump (no cartridge): logo fails first
	ff := bytes.Repeat([]byte{0xFF}, 32*1024)
	if err := validateGBHeader(ff); err == nil {
		t.Fatal("all-FF dump accepted")
	}
}

func TestGBTitle(t *testing.T) {
	rom := makeTestROM("POKEMON_CRYSTAL", false)
	if got := gbTitle(rom); got != "POKEMON_CRYSTAL" {
		t.Fatalf("DMG title = %q", got)
	}
	// CGB: 15 bytes ($0134-$0142); $0143 is the flag, not the title.
	// A 14-char title is NUL-terminated inside the window.
	rom = makeTestROM("ZELDA DX ABCDE", true)
	if got := gbTitle(rom); got != "ZELDA DX ABCDE" {
		t.Fatalf("CGB title = %q, want %q", got, "ZELDA DX ABCDE")
	}
	// 16-char title: the 16th char sits at $0143 (the CGB flag slot)
	// and must be excluded from the CGB title.
	rom = makeTestROM("ABCDEFGHIJKLMNOP", true)
	if got := gbTitle(rom); got != "ABCDEFGHIJKLMNO" {
		t.Fatalf("CGB 16-char title = %q, want %q", got, "ABCDEFGHIJKLMNO")
	}
	// NUL-terminated + trailing spaces
	rom = makeTestROM("MARIO   ", false)
	if got := gbTitle(rom); got != "MARIO" {
		t.Fatalf("title with trailing spaces = %q", got)
	}
	if got := gbTitle(make([]byte, 0x100)); got != "" {
		t.Fatalf("short header title = %q", got)
	}
}

func TestSanitizeROMName(t *testing.T) {
	cases := []struct{ in, want string }{
		{"POKEMON_CRYSTAL", "POKEMON_CRYSTAL"},
		{"A/B:C*D?E\"F<G>H|I", "A_B_C_D_E_F_G_H_I"},
		{"A//B", "A_B"},   // collapse runs of _
		{"GAME.", "GAME"}, // trailing dot stripped
		{"GAME ", "GAME"}, // trailing space stripped
		{"GAME_", "GAME"}, // trailing _ stripped (firmware does this)
		{"", "dumped"},    // empty -> fallback
		{"???", "dumped"}, // all illegal -> "_" -> trimmed -> fallback
		{"CON", "CON_"},   // Windows reserved name
		{"NUL", "NUL_"},
		{"Tetris", "Tetris"}, // case preserved
	}
	for _, c := range cases {
		got := sanitizeROMName(c.in)
		if got != c.want {
			t.Errorf("sanitize(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestDumpCOMFromFriendly(t *testing.T) {
	cases := []struct{ in, want string }{
		{"USB-SERIAL CH340 (COM3)", "COM3"},
		{"USB-SERIAL CH340 (COM12)", "COM12"},
		{"Prolific USB-to-Serial Comm Port (COM5)", "COM5"},
		{"USB-SERIAL CH340", ""},
		{"", ""},
		{"COM3", ""},             // no parentheses
		{"Something (COMX)", ""}, // not digits
		{"Something (COM)", ""},  // no digits
		{"Something (COM3", ""},  // unclosed
		{"Something (COM03)", "COM03"},
	}
	for _, c := range cases {
		if got := dumpCOMFromFriendly(c.in); got != c.want {
			t.Errorf("dumpCOMFromFriendly(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestGBROMSize(t *testing.T) {
	for code, want := range map[byte]int{0x00: 32 * 1024, 0x01: 64 * 1024, 0x05: 1024 * 1024, 0x08: 8 * 1024 * 1024} {
		rom := makeTestROM("X", false)
		rom[0x148] = code
		rom[0x14D] = gbHeaderChecksum(rom)
		sz, ok := gbROMSize(rom)
		if !ok || sz != want {
			t.Errorf("size code %02X: got %d,%v want %d,true", code, sz, ok, want)
		}
	}
	if _, ok := gbROMSize(makeTestROM("X", false)[:0x100]); ok {
		t.Error("short header reports a size")
	}
}

func TestGBROMSizeForDumpMMM01(t *testing.T) {
	// Build a 1 MiB MMM01 ROM: the start header belongs to the first
	// game (MBC1, 512 KB) and the real header (MMM01+RAM+BATTERY,
	// 1 MiB) sits in the last 32 KB at (size - 32 KB) + 0x100.
	const size = 1024 * 1024
	rom := make([]byte, size)
	// Start header: first game (Dengeki 2, MBC1, 512 KB).
	copy(rom[0x104:], gbNintendoLogo[:])
	copy(rom[0x134:], []byte("DENGEKI2"))
	rom[0x147] = 0x01 // MBC1
	rom[0x148] = 0x04 // 512 KB
	rom[0x14D] = gbHeaderChecksum(rom)
	// Real header in the last 32 KB.
	hdr := size - 32*1024 + 0x100
	copy(rom[hdr+0x104:], gbNintendoLogo[:])
	copy(rom[hdr+0x134:], []byte("MOMOTARO2"))
	rom[hdr+0x147] = 0x0D // MMM01+RAM+BATTERY
	rom[hdr+0x148] = 0x05 // 1 MiB
	rom[hdr+0x14D] = gbHeaderChecksum(rom[hdr:])
	if got, ok := gbROMSizeForDump(rom); !ok || got != size {
		t.Fatalf("MMM01 size = %d,%v want %d,true", got, ok, size)
	}
	// The start header alone still says 512 KB.
	if got, ok := gbROMSize(rom); !ok || got != 512*1024 {
		t.Fatalf("start header size = %d,%v want %d,true", got, ok, 512*1024)
	}
	// Non-MMM01: last 32 KB header is not MMM01, start size wins.
	rom2 := make([]byte, size)
	copy(rom2, rom)
	rom2[hdr+0x147] = 0x01 // MBC1, not MMM01
	rom2[hdr+0x14D] = gbHeaderChecksum(rom2[hdr:])
	if got, ok := gbROMSizeForDump(rom2); !ok || got != 512*1024 {
		t.Fatalf("non-MMM01 size = %d,%v want %d,true", got, ok, 512*1024)
	}
	// MMM01 header with a bad logo falls back to the start size.
	rom3 := make([]byte, size)
	copy(rom3, rom)
	rom3[hdr+0x104] ^= 0xFF
	if got, ok := gbROMSizeForDump(rom3); !ok || got != 512*1024 {
		t.Fatalf("bad MMM01 logo size = %d,%v want %d,true", got, ok, 512*1024)
	}
	// MMM01 header with a bad checksum still counts: the header
	// checksum is not verified by the boot ROM, so it is not
	// required here (only the logo and the type are).
	rom4 := make([]byte, size)
	copy(rom4, rom)
	rom4[hdr+0x134] ^= 0x01
	if got, ok := gbROMSizeForDump(rom4); !ok || got != size {
		t.Fatalf("bad MMM01 checksum size = %d,%v want %d,true", got, ok, size)
	}
	// Short ROM: no last-32KB header to read, start size wins.
	rom5 := makeTestROM("X", false)
	if got, ok := gbROMSizeForDump(rom5); !ok || got != 32*1024 {
		t.Fatalf("short ROM size = %d,%v want %d,true", got, ok, 32*1024)
	}
}

func TestGBSRAMSizeForDumpMMM01(t *testing.T) {
	// Same 1 MiB MMM01 ROM as TestGBROMSizeForDumpMMM01, but the
	// start header (first game, Dengeki 2) has no RAM while the real
	// header in the last 32 KB (MMM01+RAM+BATTERY) has 32 KiB RAM.
	const size = 1024 * 1024
	rom := make([]byte, size)
	// Start header: first game (Dengeki 2, MBC1, no RAM).
	copy(rom[0x104:], gbNintendoLogo[:])
	copy(rom[0x134:], []byte("DENGEKI2"))
	rom[0x147] = 0x01 // MBC1
	rom[0x148] = 0x04 // 512 KB
	rom[0x149] = 0x00 // no RAM
	rom[0x14D] = gbHeaderChecksum(rom)
	// Real header in the last 32 KB.
	hdr := size - 32*1024 + 0x100
	copy(rom[hdr+0x104:], gbNintendoLogo[:])
	copy(rom[hdr+0x134:], []byte("MOMOTARO2"))
	rom[hdr+0x147] = 0x0D // MMM01+RAM+BATTERY
	rom[hdr+0x148] = 0x05 // 1 MiB
	rom[hdr+0x149] = 0x03 // 32 KiB RAM
	rom[hdr+0x14D] = gbHeaderChecksum(rom[hdr:])
	if got, ok := gbSRAMSizeForDump(rom); !ok || got != 32*1024 {
		t.Fatalf("MMM01 save size = %d,%v want %d,true", got, ok, 32*1024)
	}
	// The start header alone says no save.
	if got, ok := gbSRAMSize(rom); !ok || got != 0 {
		t.Fatalf("start header save size = %d,%v want %d,true", got, ok, 0)
	}
	// Non-MMM01: last 32 KB header is not MMM01, start size wins.
	rom2 := make([]byte, size)
	copy(rom2, rom)
	rom2[hdr+0x147] = 0x01 // MBC1, not MMM01
	rom2[hdr+0x14D] = gbHeaderChecksum(rom2[hdr:])
	if got, ok := gbSRAMSizeForDump(rom2); !ok || got != 0 {
		t.Fatalf("non-MMM01 save size = %d,%v want %d,true", got, ok, 0)
	}
	// MMM01 header with a bad logo falls back to the start size.
	rom3 := make([]byte, size)
	copy(rom3, rom)
	rom3[hdr+0x104] ^= 0xFF
	if got, ok := gbSRAMSizeForDump(rom3); !ok || got != 0 {
		t.Fatalf("bad MMM01 logo save size = %d,%v want %d,true", got, ok, 0)
	}
	// Short ROM: no last-32KB header to read, start size wins.
	rom4 := makeTestROM("X", false)
	if got, ok := gbSRAMSizeForDump(rom4); !ok || got != 0 {
		t.Fatalf("short ROM save size = %d,%v want %d,true", got, ok, 0)
	}
}

// TestGBDumpHeaderDiag checks the size-mismatch diagnostic string
// reports the last-32KB header offset, type, size code, and logo
// match count.
func TestGBDumpHeaderDiag(t *testing.T) {
	const size = 1024 * 1024
	rom := make([]byte, size)
	copy(rom[0x104:], gbNintendoLogo[:])
	rom[0x147] = 0x01
	rom[0x148] = 0x04
	hdr := size - 32*1024 + 0x100
	copy(rom[hdr+0x104:], gbNintendoLogo[:])
	rom[hdr+0x147] = 0x0D
	rom[hdr+0x148] = 0x05
	got := gbDumpHeaderDiag(rom)
	want := "last32K hdr=0xF8100 type=0x0D sizecode=0x05 logo=48/48"
	if got != want {
		t.Fatalf("diag = %q want %q", got, want)
	}
	// Bad logo: type and size code still reported, logo count drops.
	rom[hdr+0x104] ^= 0xFF
	got = gbDumpHeaderDiag(rom)
	want = "last32K hdr=0xF8100 type=0x0D sizecode=0x05 logo=47/48"
	if got != want {
		t.Fatalf("diag bad logo = %q want %q", got, want)
	}
	// Short ROM: too-short message.
	if got := gbDumpHeaderDiag(make([]byte, 1024)); got != "last32K: too short" {
		t.Fatalf("diag short = %q want %q", got, "last32K: too short")
	}
}

// TestGBFindMMM01Header checks the MMM01 header scan finds the
// menu header at the real position (size - 32 KB, Riko's _bad.gb
// analysis) and also at (size - 32 KB) + 0x100, and reports none
// when there is no MMM01 header.
func TestGBFindMMM01Header(t *testing.T) {
	const size = 1024 * 1024
	// Real layout: menu header at (size - 32 KB).
	rom := make([]byte, size)
	copy(rom[0x104:], gbNintendoLogo[:])
	rom[0x147] = 0x01
	rom[0x148] = 0x04
	hdr := size - 32*1024
	copy(rom[hdr+0x104:], gbNintendoLogo[:])
	rom[hdr+0x147] = 0x0D
	rom[hdr+0x148] = 0x05
	rom[hdr+0x149] = 0x02
	if got, ok := gbFindMMM01Header(rom); !ok || got != hdr {
		t.Fatalf("find real layout = 0x%X,%v want 0x%X,true", got, ok, hdr)
	}
	if got, ok := gbROMSizeForDump(rom); !ok || got != size {
		t.Fatalf("ROM size real layout = %d,%v want %d,true", got, ok, size)
	}
	if got, ok := gbSRAMSizeForDump(rom); !ok || got != 8*1024 {
		t.Fatalf("SRAM size real layout = %d,%v want %d,true", got, ok, 8*1024)
	}
	// Header at (size - 32 KB) + 0x100: the scan finds it too.
	rom2 := make([]byte, size)
	copy(rom2, rom)
	// Clear the real-position header, place one at +0x100.
	for i := range gbNintendoLogo {
		rom2[hdr+0x104+i] = 0
	}
	hdr2 := size - 32*1024 + 0x100
	copy(rom2[hdr2+0x104:], gbNintendoLogo[:])
	rom2[hdr2+0x147] = 0x0D
	rom2[hdr2+0x148] = 0x05
	if got, ok := gbFindMMM01Header(rom2); !ok || got != hdr2 {
		t.Fatalf("find +0x100 layout = 0x%X,%v want 0x%X,true", got, ok, hdr2)
	}
	if got, ok := gbROMSizeForDump(rom2); !ok || got != size {
		t.Fatalf("ROM size +0x100 layout = %d,%v want %d,true", got, ok, size)
	}
	// No MMM01 header: not found, start size wins.
	rom3 := make([]byte, size)
	copy(rom3, rom)
	rom3[hdr+0x147] = 0x01
	if _, ok := gbFindMMM01Header(rom3); ok {
		t.Fatalf("find non-MMM01 = found, want not found")
	}
	if got, ok := gbROMSizeForDump(rom3); !ok || got != 512*1024 {
		t.Fatalf("ROM size non-MMM01 = %d,%v want %d,true", got, ok, 512*1024)
	}
}

// TestGBScanMMM01Headers checks the MMM01 header scan finds an
// MMM01 header wherever it is in the dump, and reports none when
// there is no MMM01 header.
func TestGBScanMMM01Headers(t *testing.T) {
	const size = 1024 * 1024
	rom := make([]byte, size)
	// Start header: Dengeki 2 (MBC1), logo present.
	copy(rom[0x104:], gbNintendoLogo[:])
	rom[0x147] = 0x01
	// MMM01 menu header placed in the middle (not at the end).
	mid := 512 * 1024
	copy(rom[mid+0x104:], gbNintendoLogo[:])
	rom[mid+0x147] = 0x0D
	got := gbScanMMM01Headers(rom)
	want := "MMM01 headers: hdr=0x80000 type=0x0D (logos=2)"
	if got != want {
		t.Fatalf("scan = %q want %q", got, want)
	}
	// No MMM01 header: only the Dengeki 2 logo.
	rom[mid+0x147] = 0x01
	got = gbScanMMM01Headers(rom)
	want = "MMM01 headers: none (logos=2)"
	if got != want {
		t.Fatalf("scan none = %q want %q", got, want)
	}
	// No logo at all.
	if got := gbScanMMM01Headers(make([]byte, 1024)); got != "MMM01 headers: none (logos=0)" {
		t.Fatalf("scan empty = %q want %q", got, "MMM01 headers: none (logos=0)")
	}
}

// fakeDumper is a minimal CheapDumperJP device for the session test:
// it speaks the packet protocol over one side of a net.Pipe.
// makeSaveHeader builds a 0x150-byte header for a save-dump test:
// cart type, ROM size code ($0148) and RAM size code ($0149).
func makeSaveHeader(cartType, romCode, ramCode byte) []byte {
	h := make([]byte, 0x150)
	copy(h[0x104:], gbNintendoLogo[:])
	h[0x147] = cartType
	h[0x148] = romCode
	h[0x149] = ramCode
	h[0x14D] = gbHeaderChecksum(h)
	return h
}

// runSaveSessionHeader runs runSaveDumpSessionHeader against
// fakeSaveDumper over a net.Pipe.
func TestAcceptSaveSizeMBC7(t *testing.T) {
	// MBC7, Korokoro Kirby on real hardware (v0.7.14): the device
	// streams 256 bytes with no PROGRESS packet and the host guesses
	// 512 (gbSRAMSize fallback). The plugin caller's
	// defence-in-depth check must accept the 256 bytes — the v0.7.14
	// session fix alone was not enough, because the caller rejected
	// them. (The caller, dumpPluginRunSave, is Windows-only, so this
	// test covers the shared acceptSaveSize predicate it uses.)
	mbc7 := makeSaveHeader(0x22, 0x00, 0x00)
	if !acceptSaveSize(mbc7, 512, 256) {
		t.Fatal("MBC7 256 bytes vs 512 expected: must accept")
	}
	if !acceptSaveSize(mbc7, 512, 512) {
		t.Fatal("MBC7 512 bytes vs 512 expected: must accept")
	}
	if acceptSaveSize(mbc7, 512, 128) {
		t.Fatal("MBC7 128 bytes vs 512 expected: must reject")
	}
	// Non-MBC7 cartridges must match exactly: a short dump or a
	// ROM mis-sent as a save is still rejected.
	mbc3 := makeSaveHeader(0x13, 0x05, 0x03) // MBC3, 32 KB save
	if acceptSaveSize(mbc3, 0x8000, 256) {
		t.Fatal("MBC3 256 bytes vs 32 KB expected: must reject")
	}
	if !acceptSaveSize(mbc3, 0x8000, 0x8000) {
		t.Fatal("MBC3 exact size: must accept")
	}
	// A short/empty header must not panic and must not accept.
	if acceptSaveSize(nil, 512, 256) {
		t.Fatal("nil header: must reject")
	}
	if acceptSaveSize([]byte{0x22}, 512, 256) {
		t.Fatal("short header: must reject")
	}
}

func TestDumpSaveDataForRestore(t *testing.T) {
	// Non-MBC7 header: the MBC7 branch does not apply.
	header := makeSaveHeader(0x13, 0x05, 0x03) // MBC3, 32 KB save
	// .sav without a trailer passes through unchanged.
	sav := bytes.Repeat([]byte{0x5A}, 0x2000)
	got, err := dumpSaveDataForRestore(sav, header, 0x2000)
	if err != nil || !bytes.Equal(got, sav) {
		t.Fatalf("plain .sav: got %d bytes err=%v", len(got), err)
	}
	// .sav with a 48-byte RTC trailer: the trailer is stripped.
	withTrailer := append(append([]byte(nil), sav...), bytes.Repeat([]byte{0x11}, 48)...)
	got, err = dumpSaveDataForRestore(withTrailer, header, 0x2000)
	if err != nil || len(got) != 0x2000 || !bytes.Equal(got, sav) {
		t.Fatalf("trailer .sav: got %d bytes err=%v", len(got), err)
	}
	// Any other size is an error (probably another game's save).
	for _, n := range []int{0x1FFF, 0x2001, 0x2000 + 47, 0x2000 + 49, 0x8000} {
		bad := bytes.Repeat([]byte{0x00}, n)
		if _, err := dumpSaveDataForRestore(bad, header, 0x2000); err == nil {
			t.Fatalf("size %d accepted", n)
		}
	}
}

func TestDumpSaveDataForRestoreMBC7(t *testing.T) {
	// MBC7 (type $22), Korokoro Kirby on real hardware (v0.8.5):
	// the real EEPROM is 256 bytes, but gbSRAMSize guesses 512,
	// so a dumped 256-byte .sav was rejected as "想定 512 バイト"
	// and could not be written back. Both sizes are accepted now.
	mbc7 := makeSaveHeader(0x22, 0x00, 0x00)
	for _, n := range []int{256, 512} {
		sav := bytes.Repeat([]byte{0x5A}, n)
		got, err := dumpSaveDataForRestore(sav, mbc7, 512)
		if err != nil || len(got) != n || !bytes.Equal(got, sav) {
			t.Fatalf("MBC7 %d-byte .sav: got %d bytes err=%v", n, len(got), err)
		}
	}
	// Any other size is still an error.
	for _, n := range []int{0, 128, 255, 300, 511, 513, 1024} {
		bad := bytes.Repeat([]byte{0x00}, n)
		if _, err := dumpSaveDataForRestore(bad, mbc7, 512); err == nil {
			t.Fatalf("MBC7 size %d accepted", n)
		}
	}
	// A 256-byte .sav for a non-MBC7 cart expecting 512 is still
	// rejected — the MBC7 acceptance must not leak to other carts.
	mbc3 := makeSaveHeader(0x13, 0x05, 0x03)
	if _, err := dumpSaveDataForRestore(bytes.Repeat([]byte{0x00}, 256), mbc3, 512); err == nil {
		t.Fatal("non-MBC7 256-byte .sav vs 512 expected: must reject")
	}
}

func TestDumpSaveDataForRestoreTAMA5HuC3(t *testing.T) {
	// TAMA5 (type $FD): the core's .sav is 32-byte RAM + 80-byte
	// TC8521 trailer (emu_sram_size 112). The 112-byte file must be
	// accepted with the trailer stripped; a bare 32-byte file passes
	// through. HuC3 (type $FE) is the same with a 264-byte trailer.
	// (Regression: a 112-byte TAMA5 .sav was rejected as "112 バイト、
	// 想定 32 バイト" because only the 48-byte MBC3 trailer was
	// recognised.)
	tama5 := makeSaveHeader(0xFD, 0x00, 0x00)
	sav := bytes.Repeat([]byte{0x5A}, 32)
	got, err := dumpSaveDataForRestore(sav, tama5, 32)
	if err != nil || !bytes.Equal(got, sav) {
		t.Fatalf("TAMA5 plain .sav: got %d bytes err=%v", len(got), err)
	}
	withTrailer := append(append([]byte(nil), sav...), bytes.Repeat([]byte{0x11}, 80)...)
	got, err = dumpSaveDataForRestore(withTrailer, tama5, 32)
	if err != nil || len(got) != 32 || !bytes.Equal(got, sav) {
		t.Fatalf("TAMA5 trailer .sav: got %d bytes err=%v", len(got), err)
	}
	// A 48-byte (MBC3) trailer on a TAMA5 file is not a valid size.
	bad := append(append([]byte(nil), sav...), bytes.Repeat([]byte{0x11}, 48)...)
	if _, err := dumpSaveDataForRestore(bad, tama5, 32); err == nil {
		t.Fatal("TAMA5 48-byte trailer accepted")
	}
	huc3 := makeSaveHeader(0xFE, 0x00, 0x03)
	huc3sav := bytes.Repeat([]byte{0x5A}, 0x8000)
	got, err = dumpSaveDataForRestore(huc3sav, huc3, 0x8000)
	if err != nil || !bytes.Equal(got, huc3sav) {
		t.Fatalf("HuC3 plain .sav: got %d bytes err=%v", len(got), err)
	}
	withTrailer = append(append([]byte(nil), huc3sav...), bytes.Repeat([]byte{0x11}, 264)...)
	got, err = dumpSaveDataForRestore(withTrailer, huc3, 0x8000)
	if err != nil || len(got) != 0x8000 || !bytes.Equal(got, huc3sav) {
		t.Fatalf("HuC3 trailer .sav: got %d bytes err=%v", len(got), err)
	}
}

// restoreRecord is what the fake restore device observed.
type restoreRecord struct {
	starts      int
	dataOffsets []int
	chunkLens   []int
	total       int
}

// restoreScript controls the fake restore device's answers.
type restoreScript struct {
	startErr           string // ERROR to answer the first START with
	sizeMismatchDevice int    // if >0, first START gets "Size mismatch: host <H> device <D>"
	failDataAt         int    // fail the Nth DATA packet with failDataMsg (0 = never)
	failDataMsg        string
	endErr             string // ERROR to answer END with ("" = COMPLETE)
}

// fakeRestoreDumper plays a CheapDumperJP device with the save-restore
// firmware over conn: IDENTIFY -> HANDSHAKE, then CMD_SEND_DATA
// START/DATA/END. It validates the host's packets (platform, phase,
// offsets, chunk bytes) and records the session in rec. On an error
// it discards the session (received/total reset), like the firmware.
func TestDumpRTCTrailer(t *testing.T) {
	// 23:59:45, day 300 (0x12C), no halt/carry: registers
	// $08=45, $09=59, $0A=23, $0B=0x2C, $0C=0x01 (day bit 8).
	// nowUnix 1764860000 = 0x6931BCA0.
	rtc5 := []byte{45, 59, 23, 0x2C, 0x01}
	tr, err := dumpRTCTrailer(rtc5, 1764860000)
	if err != nil {
		t.Fatal(err)
	}
	if len(tr) != dumpRTCTrailerSize {
		t.Fatalf("trailer len = %d, want %d", len(tr), dumpRTCTrailerSize)
	}
	// rtc[0..4] at +0..+19 and rtcL[0..4] at +20..+39, each uint32 LE.
	for i, want := range []uint32{45, 59, 23, 0x2C, 0x01} {
		if got := binary.LittleEndian.Uint32(tr[i*4:]); got != want {
			t.Fatalf("rtc[%d] = %d, want %d", i, got, want)
		}
		if got := binary.LittleEndian.Uint32(tr[20+i*4:]); got != want {
			t.Fatalf("rtcL[%d] = %d, want %d", i, got, want)
		}
	}
	// rtcTime at +40..+47, 64-bit LE: 1764860000 = 0x6931BCA0.
	if got := binary.LittleEndian.Uint32(tr[40:]); got != 1764860000 {
		t.Fatalf("rtcTime low = %d, want 1764860000", got)
	}
	if got := binary.LittleEndian.Uint32(tr[44:]); got != 0 {
		t.Fatalf("rtcTime high = %d, want 0", got)
	}
	// A large rtcTime exercises the high word: 2^32 + 12345.
	tr, err = dumpRTCTrailer(rtc5, (1<<32)+12345)
	if err != nil {
		t.Fatal(err)
	}
	if got := binary.LittleEndian.Uint32(tr[40:]); got != 12345 {
		t.Fatalf("rtcTime low = %d, want 12345", got)
	}
	if got := binary.LittleEndian.Uint32(tr[44:]); got != 1 {
		t.Fatalf("rtcTime high = %d, want 1", got)
	}
	// Wrong length is an error.
	if _, err := dumpRTCTrailer([]byte{1, 2, 3, 4}, 0); err == nil {
		t.Fatal("4-byte clock accepted")
	}
	if _, err := dumpRTCTrailer([]byte{1, 2, 3, 4, 5, 6}, 0); err == nil {
		t.Fatal("6-byte clock accepted")
	}
}

func TestDumpRTCTrailerMask(t *testing.T) {
	// A real cartridge can read back undefined values in the unused
	// bits: all 0xFF must be masked to gb.c's write masks
	// (sec $3F, min $3F, hour $1F, day low $FF, day high $C1).
	tr, err := dumpRTCTrailer([]byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF}, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []uint32{0x3F, 0x3F, 0x1F, 0xFF, 0xC1} {
		if got := binary.LittleEndian.Uint32(tr[i*4:]); got != want {
			t.Fatalf("rtc[%d] = %02X, want %02X", i, got, want)
		}
		if got := binary.LittleEndian.Uint32(tr[20+i*4:]); got != want {
			t.Fatalf("rtcL[%d] = %02X, want %02X", i, got, want)
		}
	}
	// Realistic garbage: seconds 0x7B (123) -> 0x3B (59), hours
	// 0x9F -> 0x1F (31), day high 0xFF -> 0xC1 (halt + carry kept,
	// day bit 8 kept, other bits cleared).
	tr, err = dumpRTCTrailer([]byte{0x7B, 0x40, 0x9F, 0x80, 0xFF}, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []uint32{0x3B, 0x00, 0x1F, 0x80, 0xC1} {
		if got := binary.LittleEndian.Uint32(tr[i*4:]); got != want {
			t.Fatalf("rtc[%d] = %02X, want %02X", i, got, want)
		}
	}
}

func TestGBHasRTC(t *testing.T) {
	mk := func(cartType byte) []byte {
		h := make([]byte, 0x150)
		h[0x147] = cartType
		return h
	}
	for _, tc := range []struct {
		cartType byte
		want     bool
	}{
		{0x0F, true},  // MBC3+TIMER+BATTERY
		{0x10, true},  // MBC3+TIMER+RAM+BATTERY (incl. MBC30)
		{0x11, false}, // MBC3 (no timer)
		{0x12, false}, // MBC3+RAM
		{0x13, false}, // MBC3+RAM+BATTERY
		{0x03, false}, // MBC1+RAM+BATTERY
		{0x1B, false}, // MBC5+RAM+BATTERY
		{0xFE, false}, // HuC3: clock, but not MBC3 registers
		{0xFD, false}, // TAMA5: clock, but not MBC3 registers
		{0x00, false}, // ROM ONLY
	} {
		if got := gbHasRTC(mk(tc.cartType)); got != tc.want {
			t.Fatalf("gbHasRTC(type $%02X) = %v, want %v", tc.cartType, got, tc.want)
		}
	}
	if gbHasRTC(nil) || gbHasRTC(make([]byte, 0x100)) {
		t.Fatal("gbHasRTC accepted a short header")
	}
}

// fakeRTCDumper is a minimal CheapDumperJP device for the RTC-dump
// session test: it answers IDENTIFY with a HANDSHAKE, checks the
// START_DUMP payload asks for fileType RTC, then sends the 5 clock
// bytes as one DATA packet and COMPLETE (no PROGRESS, like the
// firmware's RTC handler). When errMsg is set it answers START_DUMP
// with an ERROR packet instead.
