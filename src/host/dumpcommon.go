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
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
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

// gbHasRTC reports whether the header's cart type has a clock the
// dumper plugin's dumpClock can capture: MBC3 with a timer (types
// 0x0F MBC3+TIMER+BATTERY, 0x10 MBC3+TIMER+RAM+BATTERY; MBC30 is
// the same header type with 64 KB RAM, so it is covered too), HuC3
// (0xFE) and TAMA5 (0xFD). Their .sav trailers differ (48 / 264 /
// 80 bytes); dumpClockTrailer builds the right one per type.
func gbHasRTC(header []byte) bool {
	if len(header) <= 0x147 {
		return false
	}
	switch header[0x147] {
	case 0x0F, 0x10, 0xFD, 0xFE:
		return true
	}
	return false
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

// No copy of the 48-byte header logo ($0104-$0133) is kept in this
// tree; only its SHA-256 is held (gbLogoSHA256) so a single header
// can be checked without carrying the logo bytes. Where a logo area
// has to be trusted against another header in the same ROM, the two
// areas are compared with each other (mmm01MenuOffset).
// uniformBytes reports whether every byte in b is the same: a blank
// or unread area (all $00, all $FF, ...) reads that way, while a real
// logo area and a real entry point do not.
func uniformBytes(b []byte) bool {
	if len(b) == 0 {
		return true
	}
	for _, v := range b[1:] {
		if v != b[0] {
			return false
		}
	}
	return true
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

// gbLogoSHA256 is the SHA-256 of the 48-byte header logo area
// ($0104-$0133). Only the hash is held, not a copy of the logo.
// It is a var so tests whose fake dumper returns a generated
// logo-area pattern can swap in that pattern's hash for the
// duration of the test (and restore it afterwards).
var gbLogoSHA256 = "daf4cabdc852baa0291849203f0b41fd0b4ecd58e0d7aff4a509f5de4d7f9a2e"

// validateGBHeader checks a dumped ROM from its own header fields:
// minimum size, a non-blank entry point ($0100-$0103), the logo area
// ($0104-$0133) against its SHA-256, the header checksum, and the
// ROM/RAM size codes. The device does not
// stop on a bad cart (it only logs "HEADER CHECKSUM ERROR"), so the
// host validates here: a bad dump must never be saved or loaded.
func validateGBHeader(data []byte) error {
	if len(data) < 0x150 {
		return fmt.Errorf("ROM が小さすぎます（%d バイト）", len(data))
	}
	if uniformBytes(data[0x100:0x104]) {
		return errors.New("カートリッジを読み取れませんでした。差し込み口を清掃して、もう一度試してください。")
	}
	logoSum := sha256.Sum256(data[0x104:0x134])
	if hex.EncodeToString(logoSum[:]) != gbLogoSHA256 {
		return errors.New("カートリッジを読み取れませんでした。差し込み口を清掃して、もう一度試してください。")
	}
	if gbHeaderChecksum(data) != data[0x14D] {
		return errors.New("ヘッダチェックサムが合いません（カセットが正しく読めていません）")
	}
	if _, ok := gbROMSize(data); !ok {
		return fmt.Errorf("ROM サイズコードが不正です（$0148 = $%02X）", data[0x148])
	}
	if data[0x149] > 0x05 {
		return fmt.Errorf("RAM サイズコードが不正です（$0149 = $%02X）", data[0x149])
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

// dumpPickPort returns the index of the port to pre-select in the dump
// window, or -1 to let the user choose. The port used last time wins.
// Without a remembered port, a single CH340 port is taken. When the
// remembered port is not connected, nothing is selected: the CH340 that
// is left may be something else (an Arduino has the same chip).
func dumpPickPort(names []string, ch340 []bool, saved string) int {
	if saved != "" {
		for i, n := range names {
			if n == saved {
				return i
			}
		}
		return -1
	}
	sel := -1
	for i := range names {
		if ch340[i] {
			if sel >= 0 {
				return -1
			}
			sel = i
		}
	}
	return sel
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

// gbMemoryMenuDumpSize is the whole flash of a GB Memory cartridge
// (G-MMC1, Nintendo Power): 1 MiB, and its save is 128 KiB.
const (
	gbMemoryMenuDumpSize = 1024 * 1024
	gbMemorySaveSize     = 128 * 1024
)

// isGBMemoryMenuDump reports whether data is a whole GB Memory
// cartridge dumped with its menu: the header at the start is the
// menu's (title starting with "NP M-MENU", or "MUPPI MENU" for the
// menu Muppi writes on a cartridge that had none; an MBC5 type, ROM
// size code 128 KiB) and the dump is exactly 1 MiB. The menu header
// describes only the menu, so without this the 1 MiB dump would be
// refused as "longer than the header says". Interim rule (agreed with
// Muse, 2026-12-18): a GB Memory cartridge with a single game and no
// menu has the game's own header at the start and is not recognised
// here; the plugin will report the cartridge kind in a later API.
func isGBMemoryMenuDump(data []byte) bool {
	if len(data) != gbMemoryMenuDumpSize {
		return false
	}
	title := data[0x134:0x143]
	if !bytes.HasPrefix(title, []byte("NP M-MENU")) && !bytes.HasPrefix(title, []byte("MUPPI MENU")) {
		return false
	}
	if t := data[0x147]; t < 0x19 || t > 0x1E {
		return false
	}
	return data[0x148] == 0x02
}

// mmm01MenuOffset returns the offset of the last 32 KB (the MMM01
// menu) when its header can be trusted: cartridge type 0x0B-0x0D, a
// logo area identical to the start header's logo area in the same
// ROM (the first game carries the same logo; no logo copy is kept),
// that logo area not blank/uniform, and both headers' checksums
// matching. The header is at menu+0x100..0x14F, the same offsets as
// at the start of a ROM. Shared by gbSRAMSizeForDump and
// gbROMSizeForDump; an untrusted or absent menu header means the
// start header's size stands. The core makes the identical test
// (cartMMM01Type in src/core/gb.c), so host and core agree on which
// ROMs are MMM01.
func mmm01MenuOffset(data []byte) (int, bool) {
	const menuSize = 32 * 1024
	if len(data) < menuSize+0x150 {
		return 0, false
	}
	menu := len(data) - menuSize
	typ := data[menu+0x147]
	if typ < 0x0B || typ > 0x0D {
		return 0, false
	}
	if uniformBytes(data[0x104:0x134]) ||
		!bytes.Equal(data[menu+0x104:menu+0x134], data[0x104:0x134]) {
		return 0, false
	}
	if gbHeaderChecksum(data) != data[0x14D] ||
		gbHeaderChecksum(data[menu:]) != data[menu+0x14D] {
		return 0, false
	}
	return menu, true
}

// gbSRAMSizeForDump returns the expected save (SRAM) size for a
// dumped ROM. For MMM01 cartridges (types 0x0B-0x0D), the header at
// the start of the ROM belongs to the first game (e.g. Dengeki 2,
// no RAM), while the real header is in the last 32 KB at (ROM size -
// 32 KB) + 0x100 (Pan Docs). When the header in the last 32 KB has
// cartridge type 0x0B-0x0D, that header's RAM size ($0149) is used
// instead. The MMM01 header is only trusted when its logo area
// matches the start header's and both header checksums match;
// otherwise the start header's size is used. Same rule as
// gbROMSizeForDump.
func gbSRAMSizeForDump(data []byte) (int, bool) {
	if isGBMemoryMenuDump(data) {
		return gbMemorySaveSize, true
	}
	sz, ok := gbSRAMSize(data)
	if !ok {
		return 0, false
	}
	menu, trusted := mmm01MenuOffset(data)
	if !trusted {
		return sz, true
	}
	return gbSRAMSize(data[menu:])
}

// gbROMSizeForDump returns the expected ROM size for a dumped ROM.
// For MMM01 cartridges (types 0x0B-0x0D), the header at the start of
// the ROM belongs to the first game (e.g. Dengeki 2, 512 KB), while
// the real header is in the last 32 KB at (ROM size - 32 KB) + 0x100
// (Pan Docs). When the header in the last 32 KB has cartridge type
// 0x0B-0x0D, that header's ROM size is used instead. The MMM01
// header is only trusted when its logo area matches the start
// header's and both header checksums match, so a corrupt dump
// cannot smuggle in a wrong size; otherwise the start header's
// size is used.
func gbROMSizeForDump(data []byte) (int, bool) {
	if isGBMemoryMenuDump(data) {
		return gbMemoryMenuDumpSize, true
	}
	sz, ok := gbROMSize(data)
	if !ok {
		return 0, false
	}
	menu, trusted := mmm01MenuOffset(data)
	if !trusted {
		return sz, true
	}
	code := data[menu+0x148]
	if code > 0x08 {
		return sz, true
	}
	return 32 * 1024 << code, true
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
	dumpKindFlashPrep  // Muppi W1: read the GB Memory flash and map, keep backups, plan (no write)
	dumpKindFlashWrite // Muppi W1: write the plan to free blocks and verify
	dumpKindMuppi      // a read or write asked by the Muppi window (Muppi shows the result itself)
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

// dumpClockTrailer builds the .sav trailer for a clock dump, in the
// shape the core reads back (emu_sram_save / emu_sram_load in gb.c).
// The plugin returns the clock in the dumper's own shape (the same
// shape the Musashi dumper's mr_dump_clock already returns, and
// Chibi returns too):
//
//   - MBC3+TIMER (0x0F/0x10): 5 register bytes -> the 48-byte RTC
//     trailer (dumpRTCTrailer).
//   - HuC3 (0xFE): 256 bytes, one RTC nibble per byte, in .sav order
//     -> those 256 bytes plus the 8-byte receipt time (264 total).
//   - TAMA5 (0xFD): 72 bytes — the 4 TC8521 pages (64 bytes) plus
//     the running flag / sub-second remainder (8 bytes) — -> the
//     64 page bytes, the 8-byte receipt time, then the last 8 bytes
//     (80 total), matching the core's trailer layout.
//
// nowUnix is the PC time of receipt, stored little-endian like the
// core's put64. Any other cart type or clock length is an error, so
// a wrong-size clock is never appended as a trailer the core would
// misread.
func dumpClockTrailer(header, clock []byte, nowUnix int64) ([]byte, error) {
	if len(header) <= 0x147 {
		return nil, fmt.Errorf("ヘッダーが短すぎます")
	}
	switch header[0x147] {
	case 0x0F, 0x10:
		return dumpRTCTrailer(clock, nowUnix)
	case 0xFE: // HuC3
		if len(clock) != 256 {
			return nil, fmt.Errorf("HuC-3 の時計データが 256 バイトではありません（%d バイト）", len(clock))
		}
		t := make([]byte, 0, dumpHuC3TrailerSize)
		t = append(t, clock...)
		t = binary.LittleEndian.AppendUint64(t, uint64(nowUnix))
		return t, nil
	case 0xFD: // TAMA5
		if len(clock) != 72 {
			return nil, fmt.Errorf("TAMA5 の時計データが 72 バイトではありません（%d バイト）", len(clock))
		}
		t := make([]byte, 0, dumpTAMA5TrailerSize)
		t = append(t, clock[:64]...)
		t = binary.LittleEndian.AppendUint64(t, uint64(nowUnix))
		t = append(t, clock[64:]...)
		return t, nil
	}
	return nil, fmt.Errorf("時計のないカートの種類です（$%02X）", header[0x147])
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
