// Shared dump helpers owned by the host.
//
// Dumping itself is plugin-only (v0.8.5): the built-in CheapDumperJP
// driver (packet framing, session runners, restore sessions) was
// removed after the 0.8.3 comparisons (A/B) passed. The device
// communication now lives in dumper_*.dll (dumper API v1); this file
// keeps what the host still owns and the plugin path still needs:
// the GB header rules (ROM/save sizes, title, filename, header
// validation), the save-size acceptance rule (acceptSaveSize), the
// RTC trailer builder (dumpRTCTrailer), the restore-data preparation
// (dumpSaveDataForRestore), the dump kind, and the cancel sentinel.
//
// Pure logic, no Windows API: this file has no build tag so the
// header validation and filename rules can be exercised on any OS
// (same pattern as ps4parse.go).

package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
)

// dumpRTCTrailerSize is the 48-byte RTC trailer the core appends
// to .sav files (emu_sram_save format). It is stripped before a
// restore: the device can only write SRAM bytes, never RTC state.
const dumpRTCTrailerSize = 48

// dumpTAMA5TrailerSize is the 80-byte TC8521 trailer the core
// appends to TAMA5 .sav files (32-byte RAM + 80-byte trailer =
// emu_sram_size 112). dumpHuC3TrailerSize is the 264-byte trailer
// for HuC3. Both are stripped before a restore, like the RTC
// trailer above.
const dumpTAMA5TrailerSize = 80
const dumpHuC3TrailerSize = 264

// errDumpCancelled is returned when the user cancels mid-dump.
var errDumpCancelled = errors.New("dump cancelled")

// gbSRAMSize returns the battery RAM (save) size in bytes from the
// header ($0147 cart type, $0149 RAM size code), mirroring core
// cartInit (gb.c) — except for MBC6/MBC7, where what the device
// actually streams differs from the core's RAM size (see below). It
// returns (0, true) when the cart has no save RAM, and (0, false) for
// an unknown RAM size code (short header or $0149 > 5). MBC2 (types
// 5/6) is always 512 bytes, and ROM+RAM carts (types 8/9) with
// $0149 == 0 hold 8 KB.
//
// MBC6 (type 32): the device streams the 32 KB SRAM plus the 1 MB
// flash, 0x108000 bytes total, so the expected save size is
// 0x108000, not 32 KB.
// MBC7 (type 34): a 256- or 512-byte EEPROM. The header cannot tell
// which — 512 is the fallback guess, and the dumper plugin adopts
// the device's actual size (256 or 512).
//
// TAMA5 (type 0xFD): 32 bytes of internal RAM. The header RAM size
// code is 0, so without this case the host would report "no save"
// and refuse the save dump — but the cartridge does have a 32-byte
// save, like the core (cartInit sets ramSize=32). The dumper reads
// those 32 bytes only; the clock (TC8521) is not dumped, and a
// write-back is refused by the plugin/firmware.
func gbSRAMSize(header []byte) (int, bool) {
	if len(header) <= 0x149 {
		return 0, false
	}
	t := header[0x147]
	if t == 5 || t == 6 { // MBC2: 512 bytes ($A000-$A1FF, 4-bit cells)
		return 512, true
	}
	if t == 32 { // MBC6: 32 KB SRAM + 1 MB flash streamed by the device
		return 0x108000, true
	}
	if t == 34 { // MBC7 EEPROM: 256 or 512 bytes; see above
		return 512, true
	}
	if t == 0xFD { // TAMA5: 32-byte internal RAM; header $0149 is 0
		return 32, true
	}
	switch header[0x149] {
	case 0:
		if t == 8 || t == 9 { // ROM+RAM / ROM+RAM+BATTERY
			return 0x2000, true
		}
		return 0, true
	case 1:
		return 0x800, true
	case 2:
		return 0x2000, true
	case 3:
		return 0x8000, true
	case 4:
		return 0x20000, true
	case 5:
		return 0x10000, true
	}
	return 0, false
}

// gbHasRTC reports whether the header's cart type is an MBC3 with a
// timer (types 0x0F MBC3+TIMER+BATTERY, 0x10 MBC3+TIMER+RAM+
// BATTERY) — the only carts whose clock the dumper's FILE_TYPE_RTC
// read (MBC3 RTC registers $08-$0C) can capture, and whose .sav the
// core expects with a 48-byte RTC trailer. MBC30 is the same header
// type with 64 KB RAM, so it is covered too. HuC3 (0xFE) and TAMA5
// (0xFD) have clocks as well, but theirs are not MBC3 registers
// (HuC3's clock is behind its own command protocol, TAMA5's is in
// its 32-byte internal memory) and their .sav trailers differ (264 /
// 80 bytes), so a 48-byte MBC3 trailer would be ignored by the core
// — they are not attempted here.
func gbHasRTC(header []byte) bool {
	if len(header) <= 0x147 {
		return false
	}
	return header[0x147] == 0x0F || header[0x147] == 0x10
}

// acceptSaveSize reports whether a received save of n bytes is
// acceptable for the cartridge described by header when the host
// expected expected bytes. MBC7's header cannot distinguish a
// 256-byte EEPROM from a 512-byte one (gbSRAMSize guesses 512), so
// either size is accepted for MBC7 — in the dumper plugin's
// defence-in-depth check (dumpPluginRunSave). Every other cartridge
// must match exactly, so a short dump or a ROM mis-sent as a save is
// still rejected.
func acceptSaveSize(header []byte, expected, n int) bool {
	if n == expected {
		return true
	}
	return len(header) > 0x147 && header[0x147] == 0x22 && (n == 256 || n == 512)
}

// gbNintendoLogo is the 48-byte boot logo at $0104-$0133. A dumped ROM
// is only accepted when these bytes match exactly.
var gbNintendoLogo = [...]byte{
	0xCE, 0xED, 0x66, 0x66, 0xCC, 0x0D, 0x00, 0x0B,
	0x03, 0x73, 0x00, 0x83, 0x00, 0x0C, 0x00, 0x0D,
	0x00, 0x08, 0x11, 0x1F, 0x88, 0x89, 0x00, 0x0E,
	0xDC, 0xCC, 0x6E, 0xE6, 0xDD, 0xDD, 0xD9, 0x99,
	0xBB, 0xBB, 0x67, 0x63, 0x6E, 0x0E, 0xEC, 0xCC,
	0xDD, 0xDC, 0x99, 0x9F, 0xBB, 0xB9, 0x33, 0x3E,
}

// gbHeaderChecksum computes the header checksum over $0134-$014C:
// x = 0; for each byte b: x = x - b - 1 (mod 256). It must equal $014D.
func gbHeaderChecksum(data []byte) byte {
	var x byte
	for i := 0x134; i < 0x14D; i++ {
		x = x - data[i] - 1
	}
	return x
}

// validateGBHeader checks a dumped ROM: minimum size, Nintendo logo and
// header checksum. The device does not stop on a bad cart (it only logs
// "HEADER CHECKSUM ERROR"), so the host validates here: a bad dump
// must never be saved or loaded.
func validateGBHeader(data []byte) error {
	if len(data) < 0x150 {
		return fmt.Errorf("ROM が小さすぎます（%d バイト）", len(data))
	}
	for i, b := range gbNintendoLogo {
		if data[0x104+i] != b {
			return errors.New("カートリッジを読み取れませんでした。差し込み口を清掃して、もう一度試してください。")
		}
	}
	if gbHeaderChecksum(data) != data[0x14D] {
		return errors.New("ヘッダチェックサムが合いません（カセットが正しく読めていません）")
	}
	if _, ok := gbROMSize(data); !ok {
		return fmt.Errorf("ROM サイズコードが不正です（$0148 = $%02X）", data[0x148])
	}
	return nil
}

// dumpCOMFromFriendly extracts "COMn" from a friendly name such as
// "USB-SERIAL CH340 (COM3)". Returns "" when there is no such suffix.
func dumpCOMFromFriendly(name string) string {
	i := strings.Index(name, "(COM")
	if i < 0 {
		return ""
	}
	j := strings.Index(name[i:], ")")
	if j < 0 {
		return ""
	}
	com := name[i+1 : i+j]
	if !strings.HasPrefix(com, "COM") || len(com) <= 3 {
		return ""
	}
	for _, r := range com[3:] {
		if r < '0' || r > '9' {
			return ""
		}
	}
	return com
}

// gbIsCGB reports whether the header marks a CGB cartridge
// ($0143 = 0x80 or 0xC0).
func gbIsCGB(data []byte) bool {
	return len(data) > 0x143 && (data[0x143] == 0x80 || data[0x143] == 0xC0)
}

// gbTitle returns the cartridge title from the header: $0134-$0142
// (15 bytes) for CGB — $0143 is the CGB flag, not part of the title —
// or $0134-$0143 (16 bytes) otherwise. This mirrors the firmware
// (GB.hpp getCartInfo_GB: loop 0x0134..0x0143-x, x=1 for CGB).
// Note: Pan Docs calls the CGB title 11 chars ($0134-$013E) with a
// 4-byte manufacturer code at $013F-$0142, but the firmware reads the
// full $0134-$0142 range, so MusashiGB does the same. Stops at the
// first NUL and trims trailing spaces.
func gbTitle(data []byte) string {
	if len(data) < 0x144 {
		return ""
	}
	end := 0x144
	if gbIsCGB(data) {
		end = 0x143
	}
	t := data[0x134:end]
	if i := indexByte(t, 0); i >= 0 {
		t = t[:i]
	}
	return strings.TrimRight(string(t), " ")
}

func indexByte(b []byte, v byte) int {
	for i, x := range b {
		if x == v {
			return i
		}
	}
	return -1
}

// gbROMSize returns the ROM size in bytes from the header size code
// ($0148): 32 KB << code for codes 0x00-0x08.
func gbROMSize(data []byte) (int, bool) {
	if len(data) <= 0x148 {
		return 0, false
	}
	code := data[0x148]
	if code > 0x08 {
		return 0, false
	}
	return 32 * 1024 << code, true
}

// gbFindMMM01Header scans a dumped ROM for the first Nintendo-logo
// header whose cartridge type is MMM01 (0x0B-0x0D) and returns its
// header offset. The menu header is not at a fixed offset: in the
// real Momotaro Collection 2 dump it is at (size - 32 KB), not at
// (size - 32 KB) + 0x100 as Pan Docs' CPU-visible address suggests,
// so the code finds it by scanning instead of assuming a position.
func gbFindMMM01Header(data []byte) (int, bool) {
	for off := 0; off+len(gbNintendoLogo) <= len(data); off++ {
		if data[off] != gbNintendoLogo[0] {
			continue
		}
		match := true
		for i, b := range gbNintendoLogo {
			if data[off+i] != b {
				match = false
				break
			}
		}
		if !match {
			continue
		}
		hdr := off - 0x104
		if hdr < 0 || hdr+0x149 >= len(data) {
			continue
		}
		typ := data[hdr+0x147]
		if typ >= 0x0B && typ <= 0x0D {
			return hdr, true
		}
	}
	return 0, false
}

// gbSRAMSizeForDump returns the expected save (SRAM) size for a
// dumped ROM. For MMM01 cartridges (types 0x0B-0x0D), the header at
// the start of the ROM belongs to the first game (e.g. Dengeki 2,
// no RAM), while the real header is the MMM01 menu header found by
// scanning (gbFindMMM01Header). In the real Momotaro Collection 2
// dump the menu header is at (size - 32 KB). When an MMM01 header
// is found, that header's RAM size ($0149) is used instead. The
// MMM01 header is only trusted when its Nintendo logo matches; the
// header checksum is NOT required, because the boot ROM does not
// verify it and the menu header's checksum may not be valid.
// Otherwise the start header's size is used. Same rule as
// gbROMSizeForDump.
func gbSRAMSizeForDump(data []byte) (int, bool) {
	sz, ok := gbSRAMSize(data)
	if !ok {
		return 0, false
	}
	hdr, found := gbFindMMM01Header(data)
	if !found {
		return sz, true
	}
	return gbSRAMSize(data[hdr:])
}

// gbROMSizeForDump returns the expected ROM size for a dumped ROM.
// For MMM01 cartridges (types 0x0B-0x0D), the header at the start of
// the ROM belongs to the first game (e.g. Dengeki 2, 512 KB), while
// the real header is the MMM01 menu header found by scanning
// (gbFindMMM01Header). In the real Momotaro Collection 2 dump the
// menu header is at (size - 32 KB). When an MMM01 header is found,
// that header's ROM size is used instead. The MMM01 header is only
// trusted when its Nintendo logo matches; the header checksum is
// NOT required, because the boot ROM does not verify it and the
// menu header's checksum may not be valid. Otherwise the start
// header's size is used.
func gbROMSizeForDump(data []byte) (int, bool) {
	sz, ok := gbROMSize(data)
	if !ok {
		return 0, false
	}
	hdr, found := gbFindMMM01Header(data)
	if !found {
		return sz, true
	}
	code := data[hdr+0x148]
	if code > 0x08 {
		return sz, true
	}
	return 32 * 1024 << code, true
}

// gbDumpHeaderDiag describes what the size check sees in the last
// 32 KB of a dumped ROM, for diagnosis when the size check fails.
// It reports the header offset, the cartridge type byte and ROM
// size code there, and how many of the 48 Nintendo logo bytes match.
// This is a diagnostic only; it does not change the size decision.
func gbDumpHeaderDiag(data []byte) string {
	const menuSize = 32 * 1024
	if len(data) < menuSize+0x150 {
		return "last32K: too short"
	}
	hdr := len(data) - menuSize + 0x100
	typ := data[hdr+0x147]
	code := data[hdr+0x148]
	logoMatch := 0
	for i, b := range gbNintendoLogo {
		if data[hdr+0x104+i] == b {
			logoMatch++
		}
	}
	return fmt.Sprintf("last32K hdr=0x%X type=0x%02X sizecode=0x%02X logo=%d/48", hdr, typ, code, logoMatch)
}

// gbScanMMM01Headers scans a dumped ROM for Nintendo-logo headers
// whose cartridge type is MMM01 (0x0B-0x0D) and reports each one's
// header offset and type. It also reports how many Nintendo logos
// were found in total. This is a diagnostic for when the MMM01
// header is not at the expected last-32KB offset: it shows whether
// a menu header exists anywhere in the dump and where.
func gbScanMMM01Headers(data []byte) string {
	logoCount := 0
	var found []string
	for off := 0; off+len(gbNintendoLogo) <= len(data); off++ {
		if data[off] != gbNintendoLogo[0] {
			continue
		}
		match := true
		for i, b := range gbNintendoLogo {
			if data[off+i] != b {
				match = false
				break
			}
		}
		if !match {
			continue
		}
		logoCount++
		hdr := off - 0x104
		if hdr < 0 || hdr+0x148 >= len(data) {
			continue
		}
		typ := data[hdr+0x147]
		if typ >= 0x0B && typ <= 0x0D {
			found = append(found, fmt.Sprintf("hdr=0x%X type=0x%02X", hdr, typ))
		}
	}
	if len(found) == 0 {
		return fmt.Sprintf("MMM01 headers: none (logos=%d)", logoCount)
	}
	return fmt.Sprintf("MMM01 headers: %s (logos=%d)", strings.Join(found, ", "), logoCount)
}

// sanitizeROMName turns a header title into a safe Windows file name
// (without extension). Mirrors the firmware's romName logic
// (DEVICE/src/oscr/GB.hpp getCartInfo_GB): printable characters are
// kept, Windows-illegal characters (\/:*?"<>|) and control codes
// become "_", collapsing runs of "_" into one. Trailing spaces and
// dots are stripped (Windows forbids them), and an empty result falls
// back to "dumped".
func sanitizeROMName(title string) string {
	var b strings.Builder
	lastUnderscore := false
	for _, r := range title {
		if r >= 0x20 && r < 0x7F && !strings.ContainsRune(`\/:*?"<>|`, r) {
			b.WriteRune(r)
			lastUnderscore = false
		} else if !lastUnderscore {
			b.WriteByte('_')
			lastUnderscore = true
		}
	}
	name := strings.TrimRight(b.String(), " ._")
	if name == "" {
		return "dumped"
	}
	// Windows reserved device names (CON, PRN, AUX, NUL, COM1-9,
	// LPT1-9) cannot be file names.
	upper := strings.ToUpper(name)
	reserved := map[string]bool{
		"CON": true, "PRN": true, "AUX": true, "NUL": true,
		"COM1": true, "COM2": true, "COM3": true, "COM4": true,
		"COM5": true, "COM6": true, "COM7": true, "COM8": true,
		"COM9": true, "LPT1": true, "LPT2": true, "LPT3": true,
		"LPT4": true, "LPT5": true, "LPT6": true, "LPT7": true,
		"LPT8": true, "LPT9": true,
	}
	if reserved[upper] {
		name += "_"
	}
	return name
}

// dumpKind is what a dump session transfers: a ROM image, the
// cartridge's save data (SRAM), or a save restore (host .sav ->
// cartridge). A save dump replaces saves/<rom>.sav (with a .sav.bak
// backup) and loads the dumped save into the core; a ROM dump is
// saved under a unique name and loaded as a new ROM. A restore first
// dumps the cart's current save to .sav.bak (retreat), then sends
// saves/<rom>.sav to the cart and verifies by re-dumping. (Moved here
// from dumper.go in 0.8.3 so the plugin drivers in dumper_plugin.go,
// which have no build tag, can use it.)
type dumpKind int

const (
	dumpKindROM dumpKind = iota
	dumpKindSave
	dumpKindRestore
)

// dumpRTCMasks are the write masks gb.c applies to the MBC3 RTC
// registers (cartRamWrite, mask[5] = {0x3F, 0x3F, 0x1F, 0xFF, 0xC1}):
// a real cartridge can read back undefined values in the unused
// bits, so they are masked off on receipt.
var dumpRTCMasks = [...]byte{0x3F, 0x3F, 0x1F, 0xFF, 0xC1}

// dumpRTCTrailer builds the 48-byte RTC trailer the core appends to
// .sav files (emu_sram_save format) from the 5 clock bytes the
// dumper returns (MBC3 register order: seconds, minutes, hours,
// days low, days high + control) and the PC time of receipt
// (nowUnix, seconds since epoch). The masked clock values go into
// both rtc[0..4] (+0..+19) and rtcL[0..4] (+20..+39) — the latch
// holds the value at dump time — and rtcTime (+40..+47, 64-bit
// little-endian) is the receipt time. All fields are uint32
// little-endian, matching gb.c put32. Returns an error unless
// exactly 5 bytes are given.
func dumpRTCTrailer(rtc5 []byte, nowUnix int64) ([]byte, error) {
	if len(rtc5) != 5 {
		return nil, fmt.Errorf("時計データが 5 バイトではありません（%d バイト）", len(rtc5))
	}
	t := make([]byte, dumpRTCTrailerSize)
	for i := 0; i < 5; i++ {
		v := uint32(rtc5[i] & dumpRTCMasks[i])
		binary.LittleEndian.PutUint32(t[i*4:], v)
		binary.LittleEndian.PutUint32(t[20+i*4:], v)
	}
	binary.LittleEndian.PutUint32(t[40:], uint32(nowUnix))
	binary.LittleEndian.PutUint32(t[44:], uint32(nowUnix>>32))
	return t, nil
}

// dumpSaveDataForRestore returns the bytes to send for a restore from
// a .sav file: the file content itself, or with a trailer stripped
// (core emu_sram_save format: ramSize bytes + trailer). The trailer
// size depends on the cart: MBC3 RTC = 48 bytes, TAMA5 TC8521 = 80
// bytes, HuC3 = 264 bytes. The clock state cannot be written back
// to the cartridge — the in-game clock restarts, same as after a
// save dump. Any other size is an error (probably another game's
// save file). MBC7 (type $22) is special: a 256- or 512-byte EEPROM
// the header cannot tell apart (gbSRAMSize guesses 512), so either
// size is accepted as-is; MBC7 has no clock, so there is never a
// trailer to strip.
func dumpSaveDataForRestore(sav []byte, header []byte, ramSize int) ([]byte, error) {
	if len(header) > 0x147 && header[0x147] == 0x22 {
		if len(sav) == 256 || len(sav) == 512 {
			return sav, nil
		}
		return nil, fmt.Errorf("セーブファイルのサイズが合いません（%d バイト、MBC7 は 256 または 512 バイト）。別のゲームのセーブファイルの可能性があります", len(sav))
	}
	trailer := dumpRTCTrailerSize
	if len(header) > 0x147 {
		switch header[0x147] {
		case 0xFD: // TAMA5: 80-byte TC8521 trailer
			trailer = dumpTAMA5TrailerSize
		case 0xFE: // HuC3: 264-byte trailer
			trailer = dumpHuC3TrailerSize
		}
	}
	switch len(sav) {
	case ramSize:
		return sav, nil
	case ramSize + trailer:
		return sav[:ramSize], nil
	default:
		return nil, fmt.Errorf("セーブファイルのサイズが合いません（%d バイト、想定 %d バイト）。別のゲームのセーブファイルの可能性があります", len(sav), ramSize)
	}
}
