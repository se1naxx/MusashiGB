// GB ROM dumper protocol (CheapDumperJP) — clean-room Go implementation.
//
// Pure logic, no Windows API: this file has no build tag so the packet
// framing, header validation and filename rules can be exercised on any
// OS (same pattern as ps4parse.go).
//
// Wire protocol (from the CheapDumperJP DEVICE firmware + HOST source,
// read 2026-12-03; no Python host code was copied — this is a fresh
// implementation of the documented packet format):
//   packet: 0xAA | type | len (2 bytes BE) | payload | checksum (XOR of payload)
//   host -> device: IDENTIFY 0x10, START_DUMP 0x11, ABORT 0x12
//   device -> host: LOG 0x20, DATA 0x21, ERROR 0x22, COMPLETE 0x23,
//                   PROGRESS 0x24 (8 bytes: processed u32BE + total u32BE),
//                   HANDSHAKE 0x25 ("OSCR_JULES_V1")
//   GB platform = 0x03. START_DUMP payload = [0x03][fileType][14 zero
//   bytes] (17 bytes; the firmware requires len >= 17). fileType 0x01
//   (or 0x00, backward compatible) = ROM, 0x02 = RAM (save data).
//   For GB the firmware ignores the 14 trailing bytes — setup_GB()
//   auto-detects MBC/ROM size from the cart — and for a RAM dump it
//   streams the save as DATA packets (readSRAM_GB via FileShim) and
//   sends PKT_ERROR ("Cart has no SRAM") when the cart has no SRAM.
//   Serial: 500000 baud 8N1. The Arduino resets when the port is opened,
//   so the host waits ~2s after opening before sending IDENTIFY.
//
// Firmware quirks the host must tolerate (found in DEVICE/src):
//   - A header-checksum error in the cart only produces LOG messages
//     ("HEADER CHECKSUM ERROR"); the dump continues anyway, so the HOST
//     must validate the header itself (validateGBHeader).
//   - print_FatalError sends PKT_ERROR with a checksum byte of 0 (not
//     the XOR), so a bad-checksum packet must be skipped, not fatal.
//   - draw_progressbar sends PKT_PROGRESS, but the host must not depend
//     on it: progress is also derived from DATA bytes received vs. the
//     ROM size in the header.

package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

const (
	dumpStartByte = 0xAA

	dumpCmdIdentify  = 0x10
	dumpCmdStartDump = 0x11
	dumpCmdAbort     = 0x12
	dumpCmdSendData  = 0x13 // CMD_SEND_DATA (save restore, v0.7.11)

	dumpPktLog       = 0x20
	dumpPktData      = 0x21
	dumpPktError     = 0x22
	dumpPktComplete  = 0x23
	dumpPktProgress  = 0x24
	dumpPktHandshake = 0x25

	dumpPlatformGB = 0x03

	// dumpRestorePhaseStart/Data/End are the CMD_SEND_DATA payload[1]
	// values (save restore, tests/save_restore_protocol.md §3).
	dumpRestorePhaseStart = 0x00
	dumpRestorePhaseData  = 0x01
	dumpRestorePhaseEnd   = 0x02

	// dumpRestoreChunkSize is the DATA payload size per packet (1024
	// bytes recommended by the protocol spec; 2048 is the device max).
	dumpRestoreChunkSize = 1024

	// dumpRTCTrailerSize is the 48-byte RTC trailer the core appends
	// to .sav files (emu_sram_save format). It is stripped before a
	// restore: the device can only write SRAM bytes, never RTC state.
	dumpRTCTrailerSize = 48

	// dumpFileTypeROM / dumpFileTypeRAM are the START_DUMP payload[1]
	// values (Protocol.h FILE_TYPE_ROM / FILE_TYPE_RAM). 0x00 also
	// means ROM (the old host sent 16 zero bytes).
	dumpFileTypeROM = 0x01
	dumpFileTypeRAM = 0x02

	// dumpFileTypeRTC is the START_DUMP payload[1] value for a
	// clock (RTC) dump (FILE_TYPE_RTC 0x03 — リコ's firmware
	// addition, not in upstream CheapDumperJP). The device latches
	// the MBC3 RTC and returns the 5 clock registers (seconds,
	// minutes, hours, days low, days high + control) as one 5-byte
	// DATA payload.
	dumpFileTypeRTC = 0x03

	// dumpBaud is the serial speed of the CheapDumperJP firmware
	// (DEVICE/src/main.cpp: Serial.begin(500000)).
	dumpBaud = 500000
)

var (
	// dumpOpenDelay is the wait after opening the port: the Arduino
	// resets on open (DTR), like the Python host's time.sleep(2).
	dumpOpenDelay = 2 * time.Second
	// dumpHandshakeTimeout is how long IDENTIFY waits for HANDSHAKE.
	dumpHandshakeTimeout = 5 * time.Second
	// dumpStallTimeout aborts the dump when no packet arrives at all
	// for this long (device hung / cable pulled).
	dumpStallTimeout = 15 * time.Second
	// dumpOverallTimeout is the hard ceiling for a whole dump. At
	// 500000 baud 8N1 (~50 kB/s raw) an 8 MB cart needs ~3 min.
	dumpOverallTimeout = 300 * time.Second
	// dumpRestoreOverallTimeout is the hard ceiling for a whole save
	// restore session (protocol spec §8): a 128 KB save transfers in
	// ~3 s and an MBC7 EEPROM write takes ~1 s, so 60 s is ample.
	dumpRestoreOverallTimeout = 60 * time.Second
)

var (
	// errDumpChecksum is returned by dumpReadPacket when a packet's
	// checksum does not match. It is not fatal: the reader resyncs on
	// the next 0xAA and keeps going (the Python host does the same).
	errDumpChecksum = errors.New("dump packet checksum mismatch")
	// errDumpCancelled is returned when the user cancels mid-dump.
	errDumpCancelled = errors.New("dump cancelled")
)

// dumpChecksum is the packet checksum: XOR of the payload bytes.
func dumpChecksum(payload []byte) byte {
	var cs byte
	for _, b := range payload {
		cs ^= b
	}
	return cs
}

// dumpWritePacket writes one packet: AA | type | len BE | payload | XOR.
func dumpWritePacket(w io.Writer, typ byte, payload []byte) error {
	head := []byte{dumpStartByte, typ, byte(len(payload) >> 8), byte(len(payload))}
	if _, err := w.Write(head); err != nil {
		return err
	}
	if len(payload) > 0 {
		if _, err := w.Write(payload); err != nil {
			return err
		}
	}
	_, err := w.Write([]byte{dumpChecksum(payload)})
	return err
}

// dumpReadPacket reads one packet from r, resyncing on 0xAA: bytes before
// the start marker are skipped (boot noise, partial packets). On a
// checksum mismatch it returns errDumpChecksum and the caller should
// read the next packet. A transport read timeout is retried internally
// (no data is consumed by a timed-out read), so dumpReadPacket only
// returns when a full packet arrived, the transport failed, or the
// transport was closed. r should be a *bufio.Reader so a timeout
// mid-packet does not lose already-read bytes.
func dumpReadPacket(r *bufio.Reader) (byte, []byte, error) {
	for {
		b, err := readByteRetry(r)
		if err != nil {
			return 0, nil, err
		}
		if b == dumpStartByte {
			break
		}
		// resync: skip noise until the start marker
	}
	typ, err := readByteRetry(r)
	if err != nil {
		return 0, nil, err
	}
	lenBuf := make([]byte, 2)
	if err := readFullRetry(r, lenBuf); err != nil {
		return 0, nil, err
	}
	n := int(binary.BigEndian.Uint16(lenBuf))
	payload := make([]byte, n)
	if n > 0 {
		if err := readFullRetry(r, payload); err != nil {
			return 0, nil, err
		}
	}
	cs, err := readByteRetry(r)
	if err != nil {
		return 0, nil, err
	}
	if cs != dumpChecksum(payload) {
		return 0, nil, errDumpChecksum
	}
	return typ, payload, nil
}

// readByteRetry reads one byte, retrying transport read timeouts.
func readByteRetry(r *bufio.Reader) (byte, error) {
	for {
		b, err := r.ReadByte()
		if err == nil || !isTimeoutErr(err) {
			return b, err
		}
	}
}

// readFullRetry reads exactly len(buf) bytes, retrying transport read
// timeouts (partial reads are kept).
func readFullRetry(r *bufio.Reader, buf []byte) error {
	for len(buf) > 0 {
		n, err := r.Read(buf)
		buf = buf[n:]
		if err != nil {
			if isTimeoutErr(err) {
				continue
			}
			return err
		}
	}
	return nil
}

// errDumpTimeout is returned by readPacketUntil when the deadline
// passes with no packet. runDumpSession turns it into a user-facing
// message (handshake / stall / overall, by context).
var errDumpTimeout = errors.New("dump read timeout")

// readPacketUntil reads one packet, returning early if ctx is cancelled
// or the deadline passes. The read runs in a goroutine so a transport
// without read timeouts (or a hung device) cannot block cancellation;
// the caller closes the transport after the session returns, which
// releases the blocked read.
func readPacketUntil(ctx context.Context, br *bufio.Reader, deadline time.Time) (byte, []byte, error) {
	type result struct {
		typ     byte
		payload []byte
		err     error
	}
	ch := make(chan result, 1)
	go func() {
		typ, payload, err := dumpReadPacket(br)
		ch <- result{typ, payload, err}
	}()
	var timer *time.Timer
	var timerCh <-chan time.Time
	if !deadline.IsZero() {
		timer = time.NewTimer(time.Until(deadline))
		timerCh = timer.C
		defer timer.Stop()
	}
	select {
	case <-ctx.Done():
		return 0, nil, errDumpCancelled
	case <-timerCh:
		return 0, nil, errDumpTimeout
	case r := <-ch:
		return r.typ, r.payload, r.err
	}
}

// dumpGBStartPayload is the START_DUMP payload for a Game Boy ROM
// dump: platform 0x03, fileType ROM, followed by 15 zero bytes.
// Confirmed from DEVICE/src/main.cpp (payload = [PLAT][HEADER(16)],
// len >= 17 required) and HOST/dumper.py (header_bytes = bytearray(16)
// for GB). payload[1] == 0x01 (ROM); the old host sent 0x00 here,
// which the firmware also treats as ROM.
func dumpGBStartPayload() []byte {
	p := make([]byte, 17)
	p[0] = dumpPlatformGB
	p[1] = dumpFileTypeROM
	return p
}

// dumpGBSaveStartPayload is the START_DUMP payload for a save-data
// (SRAM) dump: platform 0x03, fileType RAM (0x02), followed by 14
// zero bytes (17 bytes total). Requires the reflashed Arduino
// firmware (v0.7.3.1): the stock firmware ignores payload[1] and
// always dumps the ROM.
func dumpGBSaveStartPayload() []byte {
	p := make([]byte, 17)
	p[0] = dumpPlatformGB
	p[1] = dumpFileTypeRAM
	return p
}

// dumpGBRTCStartPayload is the START_DUMP payload for an RTC (clock)
// dump: platform 0x03, fileType RTC (0x03), followed by 14 zero
// bytes (17 bytes total). Same shape as dumpGBSaveStartPayload.
// The device answers with the 5 MBC3 RTC registers (see
// dumpRTCTrailer).
func dumpGBRTCStartPayload() []byte {
	p := make([]byte, 17)
	p[0] = dumpPlatformGB
	p[1] = dumpFileTypeRTC
	return p
}

// gbSRAMSize returns the battery RAM (save) size in bytes from the
// header ($0147 cart type, $0149 RAM size code), mirroring core
// cartInit (gb.c) — except for MBC6/MBC7, where what the firmware
// actually streams differs from the core's RAM size (see below). It
// returns (0, true) when the cart has no save RAM, and (0, false) for
// an unknown RAM size code (short header or $0149 > 5). MBC2 (types
// 5/6) is always 512 bytes, and ROM+RAM carts (types 8/9) with
// $0149 == 0 hold 8 KB.
//
// MBC6 (type 32): readSRAMFLASH_MBC6_GB() streams the 32 KB SRAM plus
// the 1 MB flash, 0x108000 bytes total (firmware patch, v0.7.3.1), so
// the expected save size is 0x108000, not 32 KB.
// MBC7 (type 34): a 256- or 512-byte EEPROM. The header cannot tell
// which — 512 is the fallback guess, and the device's PKT_PROGRESS
// total overrides it (runDumpSessionKind adopts a 256/512 PROGRESS
// total for MBC7).
func gbSRAMSize(header []byte) (int, bool) {
	if len(header) <= 0x149 {
		return 0, false
	}
	t := header[0x147]
	if t == 5 || t == 6 { // MBC2: 512 bytes ($A000-$A1FF, 4-bit cells)
		return 512, true
	}
	if t == 32 { // MBC6: 32 KB SRAM + 1 MB flash streamed by the firmware
		return 0x108000, true
	}
	if t == 34 { // MBC7 EEPROM: 256 or 512 bytes; see PROGRESS override
		return 512, true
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
// BATTERY) — the only carts whose clock the firmware's FILE_TYPE_RTC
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
// either size is accepted for MBC7 — in the session (COMPLETE
// check, v0.7.14) and in the caller's defence-in-depth check
// (dumpRunSave, v0.7.15). Every other cartridge must match exactly,
// so a short dump or a ROM mis-sent as a save is still rejected.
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
// "HEADER CHECKSUM ERROR"), so the host is the last line of defence:
// a bad dump must never be saved or loaded.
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

// dumpCallbacks receives events from the dump session. All callbacks
// run on the session goroutine; the UI must only copy the values
// (dumpSession guards them with a mutex) and refresh on the main thread.
type dumpCallbacks struct {
	onProgress func(received, total int)
	onLog      func(line string)
}

// runDumpSession performs one full ROM dump over rw (an open serial
// port): IDENTIFY -> wait HANDSHAKE -> START_DUMP -> collect DATA
// until COMPLETE. It returns the raw ROM bytes. Cancellation (ctx)
// and the stall/overall deadlines are honoured even while a read is
// blocked (readPacketUntil). On checksum errors the bad packet is
// skipped and reading continues. The caller must NOT close rw until
// runDumpSession has returned; closing it afterwards releases any
// blocked read.
func runDumpSession(ctx context.Context, rw io.ReadWriter, cb dumpCallbacks) ([]byte, error) {
	return runDumpSessionKind(ctx, rw, dumpGBStartPayload(), dumpExpect{}, false, cb)
}

// dumpExpect carries what a save dump is expected to receive. size is
// the header-derived save size (gbSRAMSize); romSize is the loaded
// ROM size (gbROMSize) and cartType the $0147 cart type — both let the
// session tell a real save stream from an old firmware's ROM dump
// (see runDumpSessionKind). Zero values mean "unknown" (the
// test-facing runSaveDumpSession fills size only).
type dumpExpect struct {
	size     int
	romSize  int
	cartType byte
}

// runSaveDumpSession performs one save-data (SRAM) dump over rw:
// same IDENTIFY -> HANDSHAKE -> START_DUMP flow, but START_DUMP asks
// for fileType RAM and the session fails unless exactly expectedSize
// bytes arrive before COMPLETE. The size check also catches an old
// firmware that ignores the file type and dumps the ROM instead (the
// ROM size will not match the expected save size). expectedSize must
// come from gbSRAMSize on the loaded ROM's header. Requires the
// reflashed Arduino firmware (v0.7.3.1). Prefer
// runSaveDumpSessionHeader (it also passes the ROM size and cart
// type, so a device PROGRESS total can be trusted — see below).
func runSaveDumpSession(ctx context.Context, rw io.ReadWriter, expectedSize int, cb dumpCallbacks) ([]byte, error) {
	if expectedSize <= 0 {
		return nil, errors.New("このROMにはセーブデータがありません（SRAM サイズ 0）")
	}
	return runDumpSessionKind(ctx, rw, dumpGBSaveStartPayload(), dumpExpect{size: expectedSize}, true, cb)
}

// runSaveDumpSessionHeader performs a save dump for the ROM described
// by header (the loaded ROM's first 0x150 bytes). The expected size
// comes from gbSRAMSize; the ROM size and cart type are passed along
// so the session can adopt the device's PKT_PROGRESS total when it is
// the authoritative size for this cart (MBC6: 0x108000, MBC7: 256 or
// 512) and can recognise an old firmware streaming the ROM instead
// (PROGRESS total == ROM size) and fail with a firmware-update hint.
func runSaveDumpSessionHeader(ctx context.Context, rw io.ReadWriter, header []byte, cb dumpCallbacks) ([]byte, error) {
	size, ok := gbSRAMSize(header)
	if !ok {
		return nil, errors.New("ROMヘッダのRAMサイズコードが不正です。セーブデータのサイズが分かりません。")
	}
	if size == 0 {
		return nil, errors.New("このROMにはセーブデータがありません（SRAM サイズ 0）")
	}
	romSize, _ := gbROMSize(header)
	var cartType byte
	if len(header) > 0x147 {
		cartType = header[0x147]
	}
	return runDumpSessionKind(ctx, rw, dumpGBSaveStartPayload(), dumpExpect{size: size, romSize: romSize, cartType: cartType}, true, cb)
}

// dumpRTCMasks are the write masks gb.c applies to the MBC3 RTC
// registers (cartRamWrite, mask[5] = {0x3F, 0x3F, 0x1F, 0xFF, 0xC1}):
// a real cartridge can read back undefined values in the unused
// bits, so they are masked off on receipt.
var dumpRTCMasks = [...]byte{0x3F, 0x3F, 0x1F, 0xFF, 0xC1}

// dumpRTCTrailer builds the 48-byte RTC trailer the core appends to
// .sav files (emu_sram_save format) from the 5 clock bytes the
// firmware returns (MBC3 register order: seconds, minutes, hours,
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

// runRTCDumpSession performs one RTC (clock) dump over rw: the same
// IDENTIFY -> HANDSHAKE -> START_DUMP flow as a save dump, but
// START_DUMP asks for fileType RTC and the session expects exactly
// 5 bytes before COMPLETE. It returns the 5 raw clock bytes (MBC3
// register order: seconds, minutes, hours, days low, days high +
// control). The caller masks them and builds the trailer with
// dumpRTCTrailer.
func runRTCDumpSession(ctx context.Context, rw io.ReadWriter, cb dumpCallbacks) ([]byte, error) {
	return runDumpSessionKind(ctx, rw, dumpGBRTCStartPayload(), dumpExpect{size: 5}, true, cb)
}

// runDumpSessionKind is the shared session loop behind runDumpSession
// (ROM, exp zero = size taken from the ROM header / PROGRESS) and the
// save sessions (exp.size = exact size enforced, unless the device's
// PROGRESS total overrides it — see below).
//
// Save mode and PKT_PROGRESS: the patched firmware sends
// draw_progressbar(0, totalSaveBytes) before streaming (and MBC6's
// readSRAMFLASH sends its own 0x108000 progress), so the device's
// PROGRESS total is the authoritative expected size for the cart in
// the slot — it is adopted when it matches the header size, or when
// it is the known streamed size for the cart type (MBC6: 0x108000,
// MBC7: 256 or 512). It is NOT adopted blindly: an old firmware
// ignores the file type and dumps the ROM, reporting the ROM size as
// its PROGRESS total — when the total equals the ROM size (and not
// the expected save size) the session fails immediately with a
// firmware-update hint. With no PROGRESS packet the header size is
// the fallback, and COMPLETE still enforces received == expected.
func runDumpSessionKind(ctx context.Context, rw io.ReadWriter, startPayload []byte, exp dumpExpect, save bool, cb dumpCallbacks) ([]byte, error) {
	br := bufio.NewReader(rw)
	// 1. IDENTIFY (empty payload).
	if err := dumpWritePacket(rw, dumpCmdIdentify, nil); err != nil {
		return nil, fmt.Errorf("IDENTIFY の送信に失敗しました: %w", err)
	}
	deadline := time.Now().Add(dumpHandshakeTimeout)
	handshake := false
	for !handshake {
		typ, payload, err := readPacketUntil(ctx, br, deadline)
		if err != nil {
			if errors.Is(err, errDumpCancelled) {
				return nil, errDumpCancelled
			}
			if errors.Is(err, errDumpTimeout) {
				return nil, errors.New("吸い出し機が応答しません（HANDSHAKE タイムアウト）。COM ポートが違うか、機器の電源・接続を確認してください")
			}
			if errors.Is(err, errDumpChecksum) {
				continue
			}
			return nil, fmt.Errorf("IDENTIFY の応答読み取りに失敗しました: %w", err)
		}
		switch typ {
		case dumpPktHandshake:
			handshake = true
			if cb.onLog != nil {
				cb.onLog(fmt.Sprintf("機器を認識しました: %s", strings.TrimRight(string(payload), "\x00")))
			}
		case dumpPktLog:
			if cb.onLog != nil {
				cb.onLog(string(payload))
			}
		case dumpPktError:
			return nil, fmt.Errorf("機器からエラーが返されました: %s", string(payload))
		}
	}
	// 2. START_DUMP (GB ROM or save, per startPayload).
	if err := dumpWritePacket(rw, dumpCmdStartDump, startPayload); err != nil {
		return nil, fmt.Errorf("START_DUMP の送信に失敗しました: %w", err)
	}
	var data []byte
	total := exp.size // save mode: total is known up front
	lastPacket := time.Now()
	overallDeadline := time.Now().Add(dumpOverallTimeout)
	for {
		// The next read ends at the sooner of the stall and overall
		// deadlines; a packet (or a checksum error, which proves the
		// device is alive) resets the stall clock.
		readDeadline := lastPacket.Add(dumpStallTimeout)
		if overallDeadline.Before(readDeadline) {
			readDeadline = overallDeadline
		}
		typ, payload, err := readPacketUntil(ctx, br, readDeadline)
		if err != nil {
			if errors.Is(err, errDumpCancelled) {
				// Tell the device to stop, best effort.
				_ = dumpWritePacket(rw, dumpCmdAbort, nil)
				return nil, errDumpCancelled
			}
			if errors.Is(err, errDumpTimeout) {
				if time.Now().After(overallDeadline) {
					return nil, fmt.Errorf("吸い出しがタイムアウトしました（%d バイト受信済み）", len(data))
				}
				return nil, fmt.Errorf("機器からの応答が %d 秒ありません（%d バイト受信済み）。ケーブル・カセットを確認してください", int(dumpStallTimeout/time.Second), len(data))
			}
			if errors.Is(err, errDumpChecksum) {
				lastPacket = time.Now()
				continue
			}
			return nil, fmt.Errorf("吸い出し中の読み取りに失敗しました: %w", err)
		}
		lastPacket = time.Now()
		switch typ {
		case dumpPktData:
			data = append(data, payload...)
			if !save && total == 0 && len(data) >= 0x150 {
				if sz, ok := gbROMSize(data); ok {
					total = sz
				}
			}
			if cb.onProgress != nil {
				cb.onProgress(len(data), total)
			}
		case dumpPktProgress:
			if len(payload) >= 8 {
				processed := int(binary.BigEndian.Uint32(payload[0:4]))
				tot := int(binary.BigEndian.Uint32(payload[4:8]))
				if save {
					// The device's total is authoritative when it is
					// the size this cart actually streams: the header
					// size, or the known streamed size for MBC6
					// (0x108000: 32 KB SRAM + 1 MB flash) / MBC7
					// (256 or 512-byte EEPROM, which the header
					// cannot distinguish). An old firmware dumps the
					// ROM and reports the ROM size here instead —
					// fail at once with a firmware-update hint.
					switch {
					case tot == exp.size:
						// matches the header — nothing to change
					case exp.cartType == 32 && tot == 0x108000:
						total, exp.size = tot, tot
					case exp.cartType == 34 && (tot == 256 || tot == 512):
						total, exp.size = tot, tot
					case exp.romSize > 0 && tot == exp.romSize:
						return nil, fmt.Errorf("機器がセーブデータではなくROMを送っています（受信予定 %d バイトがROMサイズと一致）。古いファームウェアの可能性があります。Arduino のファームウェアを更新してください", tot)
					default:
						// Unexpected total: keep the header-derived
						// expectation; the COMPLETE check fails if
						// the received bytes don't match it.
					}
				} else if tot > 0 {
					total = tot
				}
				if cb.onProgress != nil {
					cb.onProgress(processed, total)
				}
			}
		case dumpPktLog:
			if cb.onLog != nil {
				cb.onLog(string(payload))
			}
		case dumpPktError:
			if save && strings.Contains(string(payload), "SRAM") {
				return nil, fmt.Errorf("カセットにセーブデータ（SRAM）がありません。電池付きカートリッジか確認してください（機器: %s）", string(payload))
			}
			return nil, fmt.Errorf("機器からエラーが返されました: %s", string(payload))
		case dumpPktComplete:
			if cb.onProgress != nil {
				cb.onProgress(len(data), len(data))
			}
			// MBC7 (type 34): a 256- or 512-byte EEPROM. The header
			// cannot tell which — 512 is the fallback guess — and
			// the device's PROGRESS total may not arrive (Korokoro
			// Kirby on real hardware: the v2 firmware streamed 256
			// bytes with no PROGRESS override, and the session
			// failed on the 512-byte guess, discarding the save).
			// Accept either size: for MBC7 the device's actual
			// stream is authoritative. This never collides with the
			// ROM mis-send detection below (a ROM is >= 32 KB).
			if save && exp.cartType == 34 && (len(data) == 256 || len(data) == 512) {
				exp.size = len(data)
			}
			if save && len(data) != exp.size {
				if exp.romSize > 0 && len(data) == exp.romSize {
					return nil, fmt.Errorf("セーブデータのサイズが合いません（受信 %d バイト、想定 %d バイト）。機器がROMを送っているようです。古いファームウェアはセーブ吸い出しに対応していません。Arduino のファームウェアを更新してください", len(data), exp.size)
				}
				return nil, fmt.Errorf("セーブデータのサイズが合いません（受信 %d バイト、想定 %d バイト）。古いファームウェアはセーブ吸い出しに対応しておらず ROM を送っている可能性があります。Arduino のファームウェアを更新してください", len(data), exp.size)
			}
			// F1 (dump_verify_v0711.md): ROM mode had no length check
			// — a firmware that stopped early and still sent COMPLETE
			// produced a short ROM that was saved and auto-loaded.
			// total is known by now (ROM header at 0x150 bytes, or
			// the device's PROGRESS total); enforce received == total.
			if !save && total > 0 && len(data) != total {
				return nil, fmt.Errorf("ROM のサイズが合いません（受信 %d バイト、想定 %d バイト）。吸い出しが途中で止まっている可能性があります。カセットを挿し直して再試行してください", len(data), total)
			}
			return data, nil
		}
	}
}

// isTimeoutErr reports whether err is a read timeout (serial
// SetReadTimeout, or net.Error with Timeout()). Timeouts are not
// failures: the session just checks deadlines and reads again.
func isTimeoutErr(err error) bool {
	if err == nil {
		return false
	}
	var ne interface{ Timeout() bool }
	if errors.As(err, &ne) {
		return ne.Timeout()
	}
	return false
}

// ------------------------------------------------------------------
// Save restore (write-back, v0.7.11)
//
// Protocol: tests/save_restore_protocol.md. One session is IDENTIFY
// -> CMD_SEND_DATA START -> DATA x N -> END -> COMPLETE / ERROR.
// START payload: [0x03 0x00 0x02 total-BE] (7 bytes). DATA payload:
// [0x03 0x01 offset-BE] + chunk (1024 bytes recommended, 2048 max).
// END payload: [0x03 0x02]. MBC6 (cart type 32) is not supported by
// the device and is rejected host-side before touching the port.
// The 48-byte RTC trailer of a .sav file is stripped before sending
// (dumpSaveDataForRestore); RTC state cannot be written back.

// dumpGBSaveRestoreStartPayload is the CMD_SEND_DATA START payload:
// platform 0x03, phase START, fileType RAM (0x02), total bytes BE.
func dumpGBSaveRestoreStartPayload(total int) []byte {
	p := make([]byte, 7)
	p[0] = dumpPlatformGB
	p[1] = dumpRestorePhaseStart
	p[2] = dumpFileTypeRAM
	binary.BigEndian.PutUint32(p[3:7], uint32(total))
	return p
}

// dumpGBSaveRestoreDataPayload is the CMD_SEND_DATA DATA payload:
// platform 0x03, phase DATA, chunk start offset BE, then the chunk.
func dumpGBSaveRestoreDataPayload(offset int, chunk []byte) []byte {
	p := make([]byte, 6+len(chunk))
	p[0] = dumpPlatformGB
	p[1] = dumpRestorePhaseData
	binary.BigEndian.PutUint32(p[2:6], uint32(offset))
	copy(p[6:], chunk)
	return p
}

// dumpGBSaveRestoreEndPayload is the CMD_SEND_DATA END payload:
// platform 0x03, phase END.
func dumpGBSaveRestoreEndPayload() []byte {
	return []byte{dumpPlatformGB, dumpRestorePhaseEnd}
}

// dumpSaveDataForRestore returns the bytes to send for a restore from
// a .sav file: the file content itself, or with a 48-byte RTC trailer
// stripped (core emu_sram_save format: ramSize bytes + 48-byte RTC
// trailer). The RTC state cannot be written back to the cartridge —
// the in-game clock restarts, same as after a save dump. Any other
// size is an error (probably another game's save file).
func dumpSaveDataForRestore(sav []byte, ramSize int) ([]byte, error) {
	switch len(sav) {
	case ramSize:
		return sav, nil
	case ramSize + dumpRTCTrailerSize:
		return sav[:ramSize], nil
	default:
		return nil, fmt.Errorf("セーブファイルのサイズが合いません（%d バイト、想定 %d バイト）。別のゲームのセーブファイルの可能性があります", len(sav), ramSize)
	}
}

// dumpSizeMismatchError is a device "Size mismatch: host <H> device
// <D>" error, parsed so the session can retry an MBC7 restore with
// the device's size (protocol spec §4.2).
type dumpSizeMismatchError struct {
	host, device int
}

func (e *dumpSizeMismatchError) Error() string {
	return fmt.Sprintf("セーブデータのサイズが合いません（ホスト %d バイト、機器 %d バイト）。カートリッジとセーブファイルの組み合わせを確認してください", e.host, e.device)
}

// parseSizeMismatch extracts the host/device sizes from a device
// "Size mismatch: host <H> device <D>" message.
func parseSizeMismatch(msg string) (host, device int, ok bool) {
	if !strings.HasPrefix(msg, "Size mismatch:") {
		return 0, 0, false
	}
	var h, d int
	if _, err := fmt.Sscanf(msg, "Size mismatch: host %d device %d", &h, &d); err != nil {
		return 0, 0, false
	}
	return h, d, true
}

// isRestoreRetriable reports whether a restore error is fixed by
// restarting from START (protocol spec §5: after these errors the
// device has discarded the session; resending a single DATA chunk
// cannot recover it).
func isRestoreRetriable(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	for _, s := range []string{"Offset mismatch", "Restore overflow", "Incomplete restore", "No restore session"} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

// dumpHandshake sends IDENTIFY and waits for HANDSHAKE (shared by
// the restore session; runDumpSessionKind has its own copy of this
// loop for the dump sessions).
func dumpHandshake(ctx context.Context, br *bufio.Reader, rw io.Writer, cb dumpCallbacks) error {
	if err := dumpWritePacket(rw, dumpCmdIdentify, nil); err != nil {
		return fmt.Errorf("IDENTIFY の送信に失敗しました: %w", err)
	}
	deadline := time.Now().Add(dumpHandshakeTimeout)
	for {
		typ, payload, err := readPacketUntil(ctx, br, deadline)
		if err != nil {
			if errors.Is(err, errDumpCancelled) {
				return errDumpCancelled
			}
			if errors.Is(err, errDumpTimeout) {
				return errors.New("吸い出し機が応答しません（HANDSHAKE タイムアウト）。COM ポートが違うか、機器の電源・接続を確認してください")
			}
			if errors.Is(err, errDumpChecksum) {
				continue
			}
			return fmt.Errorf("IDENTIFY の応答読み取りに失敗しました: %w", err)
		}
		switch typ {
		case dumpPktHandshake:
			if cb.onLog != nil {
				cb.onLog(fmt.Sprintf("機器を認識しました: %s", strings.TrimRight(string(payload), "\x00")))
			}
			return nil
		case dumpPktLog:
			if cb.onLog != nil {
				cb.onLog(string(payload))
			}
		case dumpPktError:
			return fmt.Errorf("機器からエラーが返されました: %s", string(payload))
		}
	}
}

// runSaveRestoreSession performs one save-restore session over rw:
// IDENTIFY -> HANDSHAKE -> START -> DATA x N -> END -> COMPLETE.
// header is the loaded ROM's first 0x150 bytes (cart type decides
// MBC6 rejection and the MBC7 size-mismatch retry); save is the
// trailer-stripped bytes from dumpSaveDataForRestore. It returns the
// device-confirmed total bytes written (normally len(save); for MBC7
// it may be the device's 256/512 size after a size-mismatch retry).
// A retriable device error restarts the session from START (up to 3
// attempts); other errors fail at once. Cancellation sends ABORT.
func runSaveRestoreSession(ctx context.Context, rw io.ReadWriter, header, save []byte, cb dumpCallbacks) (int, error) {
	var cartType byte
	if len(header) > 0x147 {
		cartType = header[0x147]
	}
	if cartType == 32 {
		return 0, errors.New("MBC6 の書き戻しは未対応です。MBC6 カートのセーブ書き戻しはできません（吸い出しはできます）。")
	}
	if len(save) == 0 {
		return 0, errors.New("書き戻すセーブデータが空です")
	}
	br := bufio.NewReader(rw)
	if err := dumpHandshake(ctx, br, rw, cb); err != nil {
		return 0, err
	}
	overallDeadline := time.Now().Add(dumpRestoreOverallTimeout)
	data := save
	for attempt := 0; attempt < 3; attempt++ {
		err := runSaveRestoreAttempt(ctx, br, rw, data, cb, overallDeadline)
		if err == nil {
			return len(data), nil
		}
		if errors.Is(err, errDumpCancelled) {
			// Tell the device to stop, best effort.
			_ = dumpWritePacket(rw, dumpCmdAbort, nil)
			return 0, errDumpCancelled
		}
		// MBC7 size mismatch (§4.2): the header cannot tell a
		// 256-byte EEPROM from a 512-byte one — the device's number
		// wins. Retry from START with the first <device> bytes of
		// the .sav (only when the file actually holds that many).
		var sm *dumpSizeMismatchError
		if errors.As(err, &sm) && cartType == 34 && (sm.device == 256 || sm.device == 512) && len(save) >= sm.device {
			if len(data) == sm.device {
				return 0, err
			}
			data = save[:sm.device]
			if cb.onLog != nil {
				cb.onLog(fmt.Sprintf("MBC7 の EEPROM サイズは %d バイトでした。先頭 %d バイトで書き戻しをやり直します", sm.device, sm.device))
			}
			continue
		}
		if isRestoreRetriable(err) && attempt < 2 {
			if cb.onLog != nil {
				cb.onLog(fmt.Sprintf("書き戻しを最初からやり直します（%s）", err.Error()))
			}
			continue
		}
		return 0, err
	}
	return 0, errors.New("書き戻しに 3 回失敗しました")
}

// runSaveRestoreAttempt is one START -> DATA -> END pass. It returns
// nil on COMPLETE, a *dumpSizeMismatchError on a START size mismatch,
// or any other device/transport error. It never retries on its own:
// the caller (runSaveRestoreSession) restarts from START.
func runSaveRestoreAttempt(ctx context.Context, br *bufio.Reader, rw io.Writer, data []byte, cb dumpCallbacks, overallDeadline time.Time) error {
	total := len(data)
	lastPacket := time.Now()
	// next reads one packet, skipping bad-checksum packets (the
	// device discarded them, so the session state is unchanged) and
	// turning timeouts into user-facing stall/overall errors.
	next := func() (byte, []byte, error) {
		for {
			readDeadline := lastPacket.Add(dumpStallTimeout)
			if overallDeadline.Before(readDeadline) {
				readDeadline = overallDeadline
			}
			typ, payload, err := readPacketUntil(ctx, br, readDeadline)
			if err != nil {
				if errors.Is(err, errDumpChecksum) {
					lastPacket = time.Now()
					continue
				}
				if errors.Is(err, errDumpCancelled) {
					return 0, nil, errDumpCancelled
				}
				if errors.Is(err, errDumpTimeout) {
					if time.Now().After(overallDeadline) {
						return 0, nil, fmt.Errorf("書き戻しがタイムアウトしました（全体 %d 秒）", int(dumpRestoreOverallTimeout/time.Second))
					}
					return 0, nil, fmt.Errorf("機器からの応答が %d 秒ありません。ケーブル・カセットを確認してください", int(dumpStallTimeout/time.Second))
				}
				return 0, nil, fmt.Errorf("書き戻し中の読み取りに失敗しました: %w", err)
			}
			lastPacket = time.Now()
			return typ, payload, nil
		}
	}
	// START: wait for PROGRESS (0, total) (LOG lines pass through).
	if err := dumpWritePacket(rw, dumpCmdSendData, dumpGBSaveRestoreStartPayload(total)); err != nil {
		return fmt.Errorf("書き戻し開始の送信に失敗しました: %w", err)
	}
	started := false
	for !started {
		typ, payload, err := next()
		if err != nil {
			return err
		}
		switch typ {
		case dumpPktProgress:
			if len(payload) >= 8 {
				processed := int(binary.BigEndian.Uint32(payload[0:4]))
				tot := int(binary.BigEndian.Uint32(payload[4:8]))
				if processed == 0 && tot == total {
					started = true
				} else {
					return fmt.Errorf("機器の応答が想定と合いません（PROGRESS %d / %d、想定 0 / %d）", processed, tot, total)
				}
			}
		case dumpPktLog:
			if cb.onLog != nil {
				cb.onLog(string(payload))
			}
		case dumpPktError:
			msg := string(payload)
			if h, d, ok := parseSizeMismatch(msg); ok {
				return &dumpSizeMismatchError{host: h, device: d}
			}
			return fmt.Errorf("機器からエラーが返されました: %s", msg)
		case dumpPktComplete:
			return errors.New("機器が書き戻し開始前に完了を返しました")
		}
	}
	if cb.onProgress != nil {
		cb.onProgress(0, total)
	}
	// DATA: 1024-byte chunks, each answered by PROGRESS
	// (offset+len, total). A chunk is never resent on its own: an
	// offset/overflow error discards the session, and the caller
	// restarts from START.
	for off := 0; off < total; {
		end := off + dumpRestoreChunkSize
		if end > total {
			end = total
		}
		chunk := data[off:end]
		if err := dumpWritePacket(rw, dumpCmdSendData, dumpGBSaveRestoreDataPayload(off, chunk)); err != nil {
			return fmt.Errorf("セーブデータの送信に失敗しました（オフセット %d）: %w", off, err)
		}
		want := off + len(chunk)
		gotProgress := false
		for !gotProgress {
			typ, payload, err := next()
			if err != nil {
				return err
			}
			switch typ {
			case dumpPktProgress:
				if len(payload) >= 8 {
					processed := int(binary.BigEndian.Uint32(payload[0:4]))
					tot := int(binary.BigEndian.Uint32(payload[4:8]))
					if processed == want && tot == total {
						gotProgress = true
					} else {
						return fmt.Errorf("機器の応答が想定と合いません（PROGRESS %d / %d、想定 %d / %d）", processed, tot, want, total)
					}
				}
			case dumpPktLog:
				if cb.onLog != nil {
					cb.onLog(string(payload))
				}
			case dumpPktError:
				return fmt.Errorf("機器からエラーが返されました: %s", string(payload))
			case dumpPktComplete:
				return errors.New("機器が書き戻し途中で完了を返しました")
			}
		}
		if cb.onProgress != nil {
			cb.onProgress(want, total)
		}
		off = end
	}
	// END: wait for COMPLETE (LOG "Save restore finished" passes
	// through; ERROR "Verify failed: <N> errors" fails the session).
	if err := dumpWritePacket(rw, dumpCmdSendData, dumpGBSaveRestoreEndPayload()); err != nil {
		return fmt.Errorf("書き戻し終了の送信に失敗しました: %w", err)
	}
	for {
		typ, payload, err := next()
		if err != nil {
			return err
		}
		switch typ {
		case dumpPktComplete:
			if cb.onProgress != nil {
				cb.onProgress(total, total)
			}
			return nil
		case dumpPktLog:
			if cb.onLog != nil {
				cb.onLog(string(payload))
			}
		case dumpPktError:
			return fmt.Errorf("機器からエラーが返されました: %s", string(payload))
		case dumpPktProgress:
			// stray progress after END: ignore
		}
	}
}
