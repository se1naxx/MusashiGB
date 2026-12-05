// Tests for the GB ROM dumper protocol (dumpproto.go).
// Run on Linux: cd src/host && go test -run TestDump -v .
// (The Windows-only files are excluded by build tags, so only the
// tag-free files — ps4parse.go, dumpproto.go — are compiled here.)

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"
)

// makeTestROM builds a minimal valid GB ROM image (32 KB) with the
// given title and CGB flag, correct logo and header checksum.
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

func TestDumpPacketRoundtrip(t *testing.T) {
	var buf bytes.Buffer
	if err := dumpWritePacket(&buf, dumpPktData, []byte{1, 2, 3, 4}); err != nil {
		t.Fatal(err)
	}
	typ, payload, err := dumpReadPacket(bufio.NewReader(&buf))
	if err != nil {
		t.Fatal(err)
	}
	if typ != dumpPktData || !bytes.Equal(payload, []byte{1, 2, 3, 4}) {
		t.Fatalf("got type=%02X payload=%v", typ, payload)
	}
	// empty payload (IDENTIFY / COMPLETE)
	buf.Reset()
	if err := dumpWritePacket(&buf, dumpCmdIdentify, nil); err != nil {
		t.Fatal(err)
	}
	if got := buf.Bytes(); !bytes.Equal(got, []byte{0xAA, 0x10, 0x00, 0x00, 0x00}) {
		t.Fatalf("IDENTIFY bytes = %x", got)
	}
	typ, payload, err = dumpReadPacket(bufio.NewReader(&buf))
	if err != nil || typ != dumpCmdIdentify || len(payload) != 0 {
		t.Fatalf("IDENTIFY read: typ=%02X payload=%v err=%v", typ, payload, err)
	}
}

func TestDumpPacketResync(t *testing.T) {
	var buf bytes.Buffer
	buf.Write([]byte{0x00, 0xFF, 0x55}) // noise before the start byte
	_ = dumpWritePacket(&buf, dumpPktLog, []byte("hello"))
	typ, payload, err := dumpReadPacket(bufio.NewReader(&buf))
	if err != nil || typ != dumpPktLog || string(payload) != "hello" {
		t.Fatalf("resync failed: typ=%02X payload=%q err=%v", typ, payload, err)
	}
}

func TestDumpPacketBadChecksumSkipped(t *testing.T) {
	var buf bytes.Buffer
	_ = dumpWritePacket(&buf, dumpPktData, []byte{9, 9, 9})
	// corrupt the checksum byte (last byte)
	b := buf.Bytes()
	b[len(b)-1] ^= 0xFF
	_ = dumpWritePacket(&buf, dumpPktComplete, nil)
	br := bufio.NewReader(&buf)
	if _, _, err := dumpReadPacket(br); !errors.Is(err, errDumpChecksum) {
		t.Fatalf("expected errDumpChecksum, got %v", err)
	}
	typ, _, err := dumpReadPacket(br)
	if err != nil || typ != dumpPktComplete {
		t.Fatalf("next packet after bad checksum: typ=%02X err=%v", typ, err)
	}
}

func TestDumpGBStartPayload(t *testing.T) {
	p := dumpGBStartPayload()
	if len(p) != 17 || p[0] != dumpPlatformGB || p[1] != dumpFileTypeROM {
		t.Fatalf("START_DUMP GB payload = %x (len %d)", p, len(p))
	}
	for i := 2; i < 17; i++ {
		if p[i] != 0 {
			t.Fatalf("payload byte %d = %02X, want 00", i, p[i])
		}
	}
	if dumpChecksum(p) != 0x03^dumpFileTypeROM {
		t.Fatalf("payload XOR = %02X, want %02X", dumpChecksum(p), 0x03^dumpFileTypeROM)
	}
	// full command bytes: AA 11 00 11 <17 payload> 02
	var buf bytes.Buffer
	if err := dumpWritePacket(&buf, dumpCmdStartDump, p); err != nil {
		t.Fatal(err)
	}
	want := []byte{0xAA, 0x11, 0x00, 0x11, 0x03, dumpFileTypeROM}
	want = append(want, make([]byte, 15)...)
	want = append(want, 0x03^dumpFileTypeROM)
	if !bytes.Equal(buf.Bytes(), want) {
		t.Fatalf("START_DUMP command = %x\nwant %x", buf.Bytes(), want)
	}
}

func TestDumpGBSaveStartPayload(t *testing.T) {
	p := dumpGBSaveStartPayload()
	if len(p) != 17 || p[0] != dumpPlatformGB || p[1] != dumpFileTypeRAM {
		t.Fatalf("START_DUMP save payload = %x (len %d)", p, len(p))
	}
	for i := 2; i < 17; i++ {
		if p[i] != 0 {
			t.Fatalf("payload byte %d = %02X, want 00", i, p[i])
		}
	}
	if dumpChecksum(p) != 0x03^dumpFileTypeRAM {
		t.Fatalf("payload XOR = %02X, want %02X", dumpChecksum(p), 0x03^dumpFileTypeRAM)
	}
	// full command bytes: AA 11 00 11 <17 payload> 01
	var buf bytes.Buffer
	if err := dumpWritePacket(&buf, dumpCmdStartDump, p); err != nil {
		t.Fatal(err)
	}
	want := []byte{0xAA, 0x11, 0x00, 0x11, 0x03, dumpFileTypeRAM}
	want = append(want, make([]byte, 15)...)
	want = append(want, 0x03^dumpFileTypeRAM)
	if !bytes.Equal(buf.Bytes(), want) {
		t.Fatalf("START_DUMP save command = %x\nwant %x", buf.Bytes(), want)
	}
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

// fakeDumper is a minimal CheapDumperJP device for the session test:
// it speaks the packet protocol over one side of a net.Pipe.
func fakeDumper(t *testing.T, conn net.Conn, rom []byte, corruptFirst bool) {
	t.Helper()
	defer conn.Close()
	br := bufio.NewReader(conn)
	// IDENTIFY (5 bytes: AA 10 00 00 00)
	cmd := make([]byte, 5)
	if _, err := readFull(br, cmd); err != nil {
		t.Logf("fake: identify read: %v", err)
		return
	}
	if !bytes.Equal(cmd, []byte{0xAA, 0x10, 0x00, 0x00, 0x00}) {
		t.Errorf("fake: IDENTIFY = %x", cmd)
		return
	}
	if err := dumpWritePacket(conn, dumpPktHandshake, []byte("OSCR_JULES_V1")); err != nil {
		t.Logf("fake: handshake write: %v", err)
		return
	}
	// START_DUMP (22 bytes)
	cmd = make([]byte, 22)
	if _, err := readFull(br, cmd); err != nil {
		t.Logf("fake: startdump read: %v", err)
		return
	}
	wantStart := []byte{0xAA, 0x11, 0x00, 0x11, 0x03, dumpFileTypeROM}
	wantStart = append(wantStart, make([]byte, 15)...)
	wantStart = append(wantStart, 0x03^dumpFileTypeROM)
	if !bytes.Equal(cmd, wantStart) {
		t.Errorf("fake: START_DUMP = %x\nwant %x", cmd, wantStart)
		return
	}
	// stream DATA in 512-byte chunks, with one corrupted packet first
	// (bad checksum) to prove the host skips it.
	if corruptFirst {
		var bad bytes.Buffer
		_ = dumpWritePacket(&bad, dumpPktData, []byte{0xDE, 0xAD})
		bb := bad.Bytes()
		bb[len(bb)-1] ^= 0xFF
		if _, err := conn.Write(bb); err != nil {
			t.Logf("fake: corrupt write: %v", err)
			return
		}
	}
	for off := 0; off < len(rom); off += 512 {
		end := off + 512
		if end > len(rom) {
			end = len(rom)
		}
		if err := dumpWritePacket(conn, dumpPktData, rom[off:end]); err != nil {
			t.Logf("fake: data write: %v", err)
			return
		}
	}
	if err := dumpWritePacket(conn, dumpPktComplete, nil); err != nil {
		t.Logf("fake: complete write: %v", err)
	}
}

func readFull(r *bufio.Reader, b []byte) (int, error) {
	n := 0
	for n < len(b) {
		m, err := r.Read(b[n:])
		n += m
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

func TestRunDumpSession(t *testing.T) {
	rom := makeTestROM("TESTGAME", false)
	for _, corrupt := range []bool{false, true} {
		c1, c2 := net.Pipe()
		done := make(chan struct{})
		go func() {
			defer close(done)
			fakeDumper(t, c2, rom, corrupt)
		}()
		var progress []int
		var logs []string
		got, err := runDumpSession(context.Background(), c1, dumpCallbacks{
			onProgress: func(received, total int) { progress = append(progress, received) },
			onLog:      func(line string) { logs = append(logs, line) },
		})
		c1.Close()
		<-done
		if err != nil {
			t.Fatalf("corrupt=%v: session failed: %v", corrupt, err)
		}
		if !bytes.Equal(got, rom) {
			t.Fatalf("corrupt=%v: ROM mismatch (%d vs %d bytes)", corrupt, len(got), len(rom))
		}
		if err := validateGBHeader(got); err != nil {
			t.Fatalf("corrupt=%v: dumped ROM fails validation: %v", corrupt, err)
		}
		if len(progress) == 0 || progress[len(progress)-1] != len(rom) {
			t.Fatalf("corrupt=%v: progress did not reach 100%%: %v", corrupt, progress)
		}
		if len(logs) == 0 || !strings.Contains(logs[0], "OSCR_JULES_V1") {
			t.Fatalf("corrupt=%v: handshake log missing: %v", corrupt, logs)
		}
	}
}

func TestRunDumpSessionError(t *testing.T) {
	// Device answers IDENTIFY with ERROR.
	c1, c2 := net.Pipe()
	go func() {
		defer c2.Close()
		br := bufio.NewReader(c2)
		cmd := make([]byte, 5)
		if _, err := readFull(br, cmd); err != nil {
			return
		}
		_ = dumpWritePacket(c2, dumpPktError, []byte("NO CART"))
	}()
	_, err := runDumpSession(context.Background(), c1, dumpCallbacks{})
	c1.Close()
	if err == nil || !strings.Contains(err.Error(), "NO CART") {
		t.Fatalf("expected NO CART error, got %v", err)
	}
}

func TestRunDumpSessionCancel(t *testing.T) {
	// Device never answers START_DUMP: cancel must stop the session.
	ctx, cancel := context.WithCancel(context.Background())
	c1, c2 := net.Pipe()
	go func() {
		defer c2.Close()
		br := bufio.NewReader(c2)
		cmd := make([]byte, 5)
		if _, err := readFull(br, cmd); err != nil {
			return
		}
		_ = dumpWritePacket(c2, dumpPktHandshake, []byte("OSCR_JULES_V1"))
		// read START_DUMP, then go silent
		cmd = make([]byte, 22)
		if _, err := readFull(br, cmd); err != nil {
			return
		}
		time.Sleep(2 * time.Second)
	}()
	go func() {
		time.Sleep(200 * time.Millisecond)
		cancel()
	}()
	// shorten the stall timeout so the test does not wait 15s
	oldStall, oldOverall := dumpStallTimeout, dumpOverallTimeout
	dumpStallTimeout, dumpOverallTimeout = time.Second, 5*time.Second
	defer func() { dumpStallTimeout, dumpOverallTimeout = oldStall, oldOverall }()
	start := time.Now()
	_, err := runDumpSession(ctx, c1, dumpCallbacks{})
	c1.Close()
	if !errors.Is(err, errDumpCancelled) {
		t.Fatalf("expected errDumpCancelled, got %v", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("cancel took too long: %v", time.Since(start))
	}
}

// fakeSaveDumper is a minimal CheapDumperJP device for the save-dump
// session test: it answers IDENTIFY with a HANDSHAKE, checks the
// START_DUMP payload asks for fileType RAM, then plays the given
// script — an optional PROGRESS total, DATA chunks, and either
// COMPLETE or an ERROR packet. When oldFirmware is true it ignores
// the file type entirely (like the stock firmware) and streams data
// without checking the START_DUMP payload.
func fakeSaveDumper(t *testing.T, conn net.Conn, save []byte, progressTotal int, errMsg string, oldFirmware bool) {
	t.Helper()
	defer conn.Close()
	br := bufio.NewReader(conn)
	// IDENTIFY (5 bytes)
	cmd := make([]byte, 5)
	if _, err := readFull(br, cmd); err != nil {
		t.Logf("fake save: identify read: %v", err)
		return
	}
	if !bytes.Equal(cmd, []byte{0xAA, 0x10, 0x00, 0x00, 0x00}) {
		t.Errorf("fake save: IDENTIFY = %x", cmd)
		return
	}
	if err := dumpWritePacket(conn, dumpPktHandshake, []byte("OSCR_JULES_V1")); err != nil {
		t.Logf("fake save: handshake write: %v", err)
		return
	}
	// START_DUMP (22 bytes)
	cmd = make([]byte, 22)
	if _, err := readFull(br, cmd); err != nil {
		t.Logf("fake save: startdump read: %v", err)
		return
	}
	if !oldFirmware {
		wantStart := []byte{0xAA, 0x11, 0x00, 0x11, 0x03, dumpFileTypeRAM}
		wantStart = append(wantStart, make([]byte, 15)...)
		wantStart = append(wantStart, 0x03^dumpFileTypeRAM)
		if !bytes.Equal(cmd, wantStart) {
			t.Errorf("fake save: START_DUMP = %x\nwant %x", cmd, wantStart)
			return
		}
	}
	if errMsg != "" {
		_ = dumpWritePacket(conn, dumpPktError, []byte(errMsg))
		return
	}
	if progressTotal > 0 {
		prog := make([]byte, 8)
		binary.BigEndian.PutUint32(prog[0:4], 0)
		binary.BigEndian.PutUint32(prog[4:8], uint32(progressTotal))
		if err := dumpWritePacket(conn, dumpPktProgress, prog); err != nil {
			t.Logf("fake save: progress write: %v", err)
			return
		}
	}
	// stream DATA in 64-byte chunks, like readSRAM_GB via FileShim
	for off := 0; off < len(save); off += 64 {
		end := off + 64
		if end > len(save) {
			end = len(save)
		}
		if err := dumpWritePacket(conn, dumpPktData, save[off:end]); err != nil {
			t.Logf("fake save: data write: %v", err)
			return
		}
	}
	if err := dumpWritePacket(conn, dumpPktComplete, nil); err != nil {
		t.Logf("fake save: complete write: %v", err)
	}
}

// runSaveSession is a small helper for the save tests: it runs
// runSaveDumpSession against fakeSaveDumper over a net.Pipe.
func runSaveSession(t *testing.T, save []byte, expected int, progressTotal int, errMsg string, oldFirmware bool) ([]byte, error) {
	t.Helper()
	c1, c2 := net.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fakeSaveDumper(t, c2, save, progressTotal, errMsg, oldFirmware)
	}()
	var progress []int
	got, err := runSaveDumpSession(context.Background(), c1, expected, dumpCallbacks{
		onProgress: func(received, total int) { progress = append(progress, received) },
	})
	c1.Close()
	<-done
	if err == nil && (len(progress) == 0 || progress[len(progress)-1] != len(save)) {
		t.Fatalf("progress did not reach 100%%: %v (save %d bytes)", progress, len(save))
	}
	return got, err
}

func TestRunSaveDumpSession(t *testing.T) {
	// 8 KB save (MBC1+RAM+BATTERY, $0149==2), device reports the
	// total up front via PROGRESS like the patched firmware does.
	save := make([]byte, 0x2000)
	for i := range save {
		save[i] = byte(i & 0xFF)
	}
	got, err := runSaveSession(t, save, 0x2000, 0x2000, "", false)
	if err != nil {
		t.Fatalf("save session failed: %v", err)
	}
	if !bytes.Equal(got, save) {
		t.Fatalf("save mismatch (%d vs %d bytes)", len(got), len(save))
	}
}

func TestRunSaveDumpSessionNoProgress(t *testing.T) {
	// Same 8 KB save, but the device sends no PROGRESS packet: the
	// host still knows the total from the expected size.
	save := bytes.Repeat([]byte{0x5A}, 0x2000)
	got, err := runSaveSession(t, save, 0x2000, 0, "", false)
	if err != nil {
		t.Fatalf("save session without PROGRESS failed: %v", err)
	}
	if !bytes.Equal(got, save) {
		t.Fatalf("save mismatch (%d vs %d bytes)", len(got), len(save))
	}
}

func TestRunSaveDumpSessionSizeMismatch(t *testing.T) {
	// Old firmware ignores the file type and dumps the 32 KB ROM
	// instead of the 8 KB save: the size check must fail, and the
	// message must tell the user the firmware may need updating.
	rom := makeTestROM("TESTGAME", false)
	_, err := runSaveSession(t, rom, 0x2000, 0, "", true)
	if err == nil {
		t.Fatal("ROM-sized dump accepted as a save")
	}
	if !strings.Contains(err.Error(), "サイズが合いません") {
		t.Fatalf("mismatch error missing size detail: %v", err)
	}
	if !strings.Contains(err.Error(), "ファームウェア") {
		t.Fatalf("mismatch error missing firmware hint: %v", err)
	}
}

func TestRunSaveDumpSessionShort(t *testing.T) {
	// Device stops after 4 KB (e.g. the $0149==1 firmware quirk
	// dumping 0 bytes, or a truncated transfer): must fail.
	save := bytes.Repeat([]byte{0xA5}, 0x1000)
	_, err := runSaveSession(t, save, 0x2000, 0x2000, "", false)
	if err == nil || !strings.Contains(err.Error(), "サイズが合いません") {
		t.Fatalf("short save: expected size-mismatch error, got %v", err)
	}
}

func TestRunSaveDumpSessionNoSRAM(t *testing.T) {
	// Device answers START_DUMP with ERROR "Cart has no SRAM".
	_, err := runSaveSession(t, nil, 0x2000, 0, "Cart has no SRAM", false)
	if err == nil || !strings.Contains(err.Error(), "SRAM") {
		t.Fatalf("expected no-SRAM error, got %v", err)
	}
}

func TestRunSaveDumpSessionNoSave(t *testing.T) {
	// expectedSize 0 (ROM has no SRAM) fails before touching the port.
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()
	if _, err := runSaveDumpSession(context.Background(), c1, 0, dumpCallbacks{}); err == nil {
		t.Fatal("expectedSize 0 accepted")
	}
}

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
func runSaveSessionHeader(t *testing.T, header, save []byte, progressTotal int, errMsg string, oldFirmware bool) ([]byte, error) {
	t.Helper()
	c1, c2 := net.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fakeSaveDumper(t, c2, save, progressTotal, errMsg, oldFirmware)
	}()
	got, err := runSaveDumpSessionHeader(context.Background(), c1, header, dumpCallbacks{})
	c1.Close()
	<-done
	return got, err
}

func TestRunSaveDumpSessionProgressTotalMBC7(t *testing.T) {
	// MBC7 (type 0x22): the header cannot tell a 256-byte EEPROM
	// from a 512-byte one (gbSRAMSize guesses 512). The patched
	// firmware reports the real size via PROGRESS — here 256 — and
	// the session must adopt it instead of failing on the guess.
	header := makeSaveHeader(0x22, 0x00, 0x00) // 32 KB ROM, $0149==0
	save := bytes.Repeat([]byte{0xA5}, 256)
	got, err := runSaveSessionHeader(t, header, save, 256, "", false)
	if err != nil {
		t.Fatalf("MBC7 save session failed: %v", err)
	}
	if !bytes.Equal(got, save) {
		t.Fatalf("MBC7 save mismatch (%d vs %d bytes)", len(got), len(save))
	}
}

func TestRunSaveDumpSessionNoProgressMBC7(t *testing.T) {
	// MBC7 (type 0x22), Korokoro Kirby on real hardware: the header
	// cannot tell a 256-byte EEPROM from a 512-byte one (gbSRAMSize
	// guesses 512), and the v2 firmware's save path does not always
	// report the real size via PROGRESS. The device streams 256
	// bytes with no PROGRESS packet; the session must accept the
	// 256 bytes instead of failing on the 512-byte guess.
	header := makeSaveHeader(0x22, 0x00, 0x00) // 32 KB ROM, $0149==0
	save := bytes.Repeat([]byte{0xA5}, 256)
	got, err := runSaveSessionHeader(t, header, save, 0, "", false)
	if err != nil {
		t.Fatalf("MBC7 save session without PROGRESS failed: %v", err)
	}
	if !bytes.Equal(got, save) {
		t.Fatalf("MBC7 save mismatch (%d vs %d bytes)", len(got), len(save))
	}
}

func TestAcceptSaveSizeMBC7(t *testing.T) {
	// MBC7, Korokoro Kirby on real hardware (v0.7.14): the device
	// streams 256 bytes with no PROGRESS packet and the host guesses
	// 512 (gbSRAMSize fallback). dumpRunSave's defence-in-depth
	// check must accept the 256 bytes — the v0.7.14 session fix
	// alone was not enough, because the caller rejected them.
	// (The caller itself, dumpRunSave, is Windows-only, so this
	// test covers the shared acceptSaveSize predicate it uses;
	// TestDumpRunSaveMBC7NoProgress in dumper_test.go drives the
	// caller end to end on Windows.)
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

func TestRunSaveDumpSessionProgressTotalMBC6(t *testing.T) {
	// MBC6 (type 0x20): the firmware streams 32 KB SRAM + 1 MB
	// flash = 0x108000 bytes and reports that total via PROGRESS.
	// The session must expect 0x108000, not 32 KB.
	header := makeSaveHeader(0x20, 0x05, 0x03) // 1 MB ROM, $0149==3
	save := make([]byte, 0x108000)
	for i := range save {
		save[i] = byte(i & 0xFF)
	}
	got, err := runSaveSessionHeader(t, header, save, 0x108000, "", false)
	if err != nil {
		t.Fatalf("MBC6 save session failed: %v", err)
	}
	if len(got) != 0x108000 || !bytes.Equal(got, save) {
		t.Fatalf("MBC6 save mismatch (%d vs %d bytes)", len(got), len(save))
	}
}

func TestRunSaveDumpSessionProgressTotalROMDump(t *testing.T) {
	// Old firmware ignores the file type and dumps the ROM: it
	// reports the ROM size (32 KB) as its PROGRESS total while the
	// header expects an 8 KB save. The session must fail at once
	// with the firmware-update hint — not adopt the ROM size.
	header := makeSaveHeader(0x03, 0x00, 0x02) // 32 KB ROM, 8 KB save
	rom := makeTestROM("TESTGAME", false)
	_, err := runSaveSessionHeader(t, header, rom, 32*1024, "", true)
	if err == nil {
		t.Fatal("ROM dump accepted as a save")
	}
	if !strings.Contains(err.Error(), "ROMを送っています") {
		t.Fatalf("expected ROM-dump error, got %v", err)
	}
	if !strings.Contains(err.Error(), "ファームウェア") {
		t.Fatalf("ROM-dump error missing firmware hint: %v", err)
	}
}

func TestRunSaveDumpSessionHeaderNoSave(t *testing.T) {
	// Header with no SRAM (ROM ONLY): fails before touching the port.
	header := makeSaveHeader(0x00, 0x00, 0x00)
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()
	if _, err := runSaveDumpSessionHeader(context.Background(), c1, header, dumpCallbacks{}); err == nil {
		t.Fatal("header with no SRAM accepted")
	}
}

// ------------------------------------------------------------------
// Save restore (v0.7.11)

func TestDumpGBSaveRestorePayloads(t *testing.T) {
	// START: [03 00 02 total-BE] (7 bytes) — protocol spec §3.1, §9.1.
	start := dumpGBSaveRestoreStartPayload(8192)
	if want := []byte{0x03, 0x00, 0x02, 0x00, 0x00, 0x20, 0x00}; !bytes.Equal(start, want) {
		t.Fatalf("START payload = %x, want %x", start, want)
	}
	// DATA: [03 01 offset-BE] + chunk — spec §3.2.
	data := dumpGBSaveRestoreDataPayload(1024, []byte{0xAA, 0xBB})
	if want := []byte{0x03, 0x01, 0x00, 0x00, 0x04, 0x00, 0xAA, 0xBB}; !bytes.Equal(data, want) {
		t.Fatalf("DATA payload = %x, want %x", data, want)
	}
	// END: [03 02] — spec §3.3.
	if end := dumpGBSaveRestoreEndPayload(); !bytes.Equal(end, []byte{0x03, 0x02}) {
		t.Fatalf("END payload = %x, want 0302", end)
	}
	// Full START command bytes: AA 13 00 07 <7 payload> <xor>.
	var buf bytes.Buffer
	if err := dumpWritePacket(&buf, dumpCmdSendData, start); err != nil {
		t.Fatal(err)
	}
	want := []byte{0xAA, 0x13, 0x00, 0x07, 0x03, 0x00, 0x02, 0x00, 0x00, 0x20, 0x00, 0x03 ^ 0x02 ^ 0x20}
	if !bytes.Equal(buf.Bytes(), want) {
		t.Fatalf("START command = %x\nwant %x", buf.Bytes(), want)
	}
}

func TestDumpSaveDataForRestore(t *testing.T) {
	// .sav without a trailer passes through unchanged.
	sav := bytes.Repeat([]byte{0x5A}, 0x2000)
	got, err := dumpSaveDataForRestore(sav, 0x2000)
	if err != nil || !bytes.Equal(got, sav) {
		t.Fatalf("plain .sav: got %d bytes err=%v", len(got), err)
	}
	// .sav with a 48-byte RTC trailer: the trailer is stripped.
	withTrailer := append(append([]byte(nil), sav...), bytes.Repeat([]byte{0x11}, 48)...)
	got, err = dumpSaveDataForRestore(withTrailer, 0x2000)
	if err != nil || len(got) != 0x2000 || !bytes.Equal(got, sav) {
		t.Fatalf("trailer .sav: got %d bytes err=%v", len(got), err)
	}
	// Any other size is an error (probably another game's save).
	for _, n := range []int{0x1FFF, 0x2001, 0x2000 + 47, 0x2000 + 49, 0x8000} {
		bad := bytes.Repeat([]byte{0x00}, n)
		if _, err := dumpSaveDataForRestore(bad, 0x2000); err == nil {
			t.Fatalf("size %d accepted", n)
		}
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
func fakeRestoreDumper(t *testing.T, conn net.Conn, save []byte, script restoreScript, rec *restoreRecord) {
	t.Helper()
	defer conn.Close()
	br := bufio.NewReader(conn)
	typ, payload, err := dumpReadPacket(br)
	if err != nil || typ != dumpCmdIdentify || len(payload) != 0 {
		t.Errorf("fake restore: IDENTIFY: typ=%02X payload=%x err=%v", typ, payload, err)
		return
	}
	if err := dumpWritePacket(conn, dumpPktHandshake, []byte("OSCR_JULES_V1")); err != nil {
		return
	}
	var received, total int
	var dataCount int
	var failUsed bool
	sizeMismatchSent := false
	progress := func(processed, tot int) error {
		prog := make([]byte, 8)
		binary.BigEndian.PutUint32(prog[0:4], uint32(processed))
		binary.BigEndian.PutUint32(prog[4:8], uint32(tot))
		return dumpWritePacket(conn, dumpPktProgress, prog)
	}
	for {
		typ, payload, err := dumpReadPacket(br)
		if err != nil {
			return
		}
		if typ == dumpCmdAbort {
			return
		}
		if typ != dumpCmdSendData {
			t.Errorf("fake restore: unexpected command %02X", typ)
			return
		}
		if len(payload) < 2 || payload[0] != dumpPlatformGB {
			t.Errorf("fake restore: bad restore packet %x", payload)
			_ = dumpWritePacket(conn, dumpPktError, []byte("Bad restore packet"))
			continue
		}
		switch payload[1] {
		case dumpRestorePhaseStart:
			if len(payload) != 7 || payload[2] != dumpFileTypeRAM {
				_ = dumpWritePacket(conn, dumpPktError, []byte("Bad restore START"))
				continue
			}
			total = int(binary.BigEndian.Uint32(payload[3:7]))
			rec.starts++
			rec.total = total
			received, dataCount = 0, 0
			if script.startErr != "" {
				_ = dumpWritePacket(conn, dumpPktError, []byte(script.startErr))
				continue
			}
			if script.sizeMismatchDevice > 0 && !sizeMismatchSent {
				sizeMismatchSent = true
				_ = dumpWritePacket(conn, dumpPktError, []byte(fmt.Sprintf("Size mismatch: host %d device %d", total, script.sizeMismatchDevice)))
				continue
			}
			_ = dumpWritePacket(conn, dumpPktLog, []byte("Starting GB save restore..."))
			if err := progress(0, total); err != nil {
				return
			}
		case dumpRestorePhaseData:
			if len(payload) < 6 {
				_ = dumpWritePacket(conn, dumpPktError, []byte("Bad restore packet"))
				continue
			}
			off := int(binary.BigEndian.Uint32(payload[2:6]))
			chunk := payload[6:]
			dataCount++
			rec.dataOffsets = append(rec.dataOffsets, off)
			rec.chunkLens = append(rec.chunkLens, len(chunk))
			if script.failDataAt > 0 && !failUsed && dataCount == script.failDataAt {
				failUsed = true
				received, total = 0, 0
				_ = dumpWritePacket(conn, dumpPktError, []byte(script.failDataMsg))
				continue
			}
			if off != received {
				_ = dumpWritePacket(conn, dumpPktError, []byte("Offset mismatch"))
				received, total = 0, 0
				continue
			}
			if received+len(chunk) > total || received+len(chunk) > len(save) {
				_ = dumpWritePacket(conn, dumpPktError, []byte("Restore overflow"))
				received, total = 0, 0
				continue
			}
			if !bytes.Equal(chunk, save[received:received+len(chunk)]) {
				t.Errorf("fake restore: DATA at offset %d does not match expected bytes", off)
			}
			received += len(chunk)
			if err := progress(received, total); err != nil {
				return
			}
		case dumpRestorePhaseEnd:
			if len(payload) != 2 {
				_ = dumpWritePacket(conn, dumpPktError, []byte("Bad restore packet"))
				continue
			}
			if received != total {
				_ = dumpWritePacket(conn, dumpPktError, []byte("Incomplete restore"))
				continue
			}
			if script.endErr != "" {
				_ = dumpWritePacket(conn, dumpPktError, []byte(script.endErr))
				continue
			}
			_ = dumpWritePacket(conn, dumpPktLog, []byte("Save restore finished"))
			_ = dumpWritePacket(conn, dumpPktComplete, nil)
			return
		default:
			_ = dumpWritePacket(conn, dumpPktError, []byte("Unknown restore phase"))
		}
	}
}

// runRestoreSession runs runSaveRestoreSession against
// fakeRestoreDumper over a net.Pipe.
func runRestoreSession(t *testing.T, header, save []byte, script restoreScript) (int, *restoreRecord, error) {
	t.Helper()
	c1, c2 := net.Pipe()
	rec := &restoreRecord{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		fakeRestoreDumper(t, c2, save, script, rec)
	}()
	var progress []int
	var logs []string
	total, err := runSaveRestoreSession(context.Background(), c1, header, save, dumpCallbacks{
		onProgress: func(received, total int) { progress = append(progress, received) },
		onLog:      func(line string) { logs = append(logs, line) },
	})
	c1.Close()
	<-done
	if err == nil {
		if len(progress) == 0 || progress[len(progress)-1] != total {
			t.Fatalf("progress did not reach 100%%: %v (total %d)", progress, total)
		}
		if len(logs) == 0 || !strings.Contains(logs[0], "OSCR_JULES_V1") {
			t.Fatalf("handshake log missing: %v", logs)
		}
	}
	return total, rec, err
}

func TestRunSaveRestoreSession(t *testing.T) {
	// 8 KB save (MBC1+RAM+BATTERY, $0149==2): START -> 8x DATA
	// (1024-byte chunks, offsets 0..7168) -> END -> COMPLETE.
	header := makeSaveHeader(0x03, 0x00, 0x02)
	save := make([]byte, 0x2000)
	for i := range save {
		save[i] = byte(i & 0xFF)
	}
	total, rec, err := runRestoreSession(t, header, save, restoreScript{})
	if err != nil {
		t.Fatalf("restore session failed: %v", err)
	}
	if total != 0x2000 {
		t.Fatalf("restored total = %d, want %d", total, 0x2000)
	}
	if rec.starts != 1 {
		t.Fatalf("START count = %d, want 1", rec.starts)
	}
	wantOffsets := []int{0, 1024, 2048, 3072, 4096, 5120, 6144, 7168}
	if len(rec.dataOffsets) != len(wantOffsets) {
		t.Fatalf("DATA offsets = %v, want %v", rec.dataOffsets, wantOffsets)
	}
	for i, off := range wantOffsets {
		if rec.dataOffsets[i] != off {
			t.Fatalf("DATA[%d] offset = %d, want %d", i, rec.dataOffsets[i], off)
		}
		if rec.chunkLens[i] != 1024 {
			t.Fatalf("DATA[%d] chunk = %d bytes, want 1024", i, rec.chunkLens[i])
		}
	}
}

func TestRunSaveRestoreSessionOddSize(t *testing.T) {
	// 2500-byte save: chunks are 1024, 1024, 452 (last chunk short).
	header := makeSaveHeader(0x03, 0x00, 0x02)
	save := bytes.Repeat([]byte{0xA5}, 2500)
	total, rec, err := runRestoreSession(t, header, save, restoreScript{})
	if err != nil {
		t.Fatalf("restore session failed: %v", err)
	}
	if total != 2500 {
		t.Fatalf("restored total = %d, want 2500", total)
	}
	if want := []int{0, 1024, 2048}; !equalInts(rec.dataOffsets, want) {
		t.Fatalf("DATA offsets = %v, want %v", rec.dataOffsets, want)
	}
	if want := []int{1024, 1024, 452}; !equalInts(rec.chunkLens, want) {
		t.Fatalf("chunk sizes = %v, want %v", rec.chunkLens, want)
	}
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestRunSaveRestoreSessionSizeMismatchMBC7(t *testing.T) {
	// MBC7 (type 0x22): host guesses 512, device says 256 — the
	// session retries from START with the first 256 bytes (§4.2).
	header := makeSaveHeader(0x22, 0x00, 0x00)
	save := make([]byte, 512)
	for i := range save {
		save[i] = byte(i & 0xFF)
	}
	total, rec, err := runRestoreSession(t, header, save, restoreScript{sizeMismatchDevice: 256})
	if err != nil {
		t.Fatalf("MBC7 size-mismatch retry failed: %v", err)
	}
	if total != 256 {
		t.Fatalf("restored total = %d, want 256 (device size)", total)
	}
	if rec.starts != 2 {
		t.Fatalf("START count = %d, want 2 (retry)", rec.starts)
	}
	if rec.total != 256 {
		t.Fatalf("retried START total = %d, want 256", rec.total)
	}
	if want := []int{0}; !equalInts(rec.dataOffsets, want) {
		t.Fatalf("DATA offsets = %v, want %v", rec.dataOffsets, want)
	}
}

func TestRunSaveRestoreSessionSizeMismatchOther(t *testing.T) {
	// Non-MBC7 size mismatch: no retry, the error carries both sizes.
	header := makeSaveHeader(0x03, 0x00, 0x02)
	save := bytes.Repeat([]byte{0xA5}, 0x2000)
	_, rec, err := runRestoreSession(t, header, save, restoreScript{sizeMismatchDevice: 0x1000})
	if err == nil {
		t.Fatal("size mismatch accepted")
	}
	if !strings.Contains(err.Error(), "サイズが合いません") {
		t.Fatalf("size-mismatch error missing detail: %v", err)
	}
	if rec.starts != 1 {
		t.Fatalf("START count = %d, want 1 (no retry)", rec.starts)
	}
}

func TestRunSaveRestoreSessionOffsetMismatch(t *testing.T) {
	// Device fails the 2nd DATA packet with "Offset mismatch": the
	// host must restart from START (re-sending from offset 0), not
	// resend the single failed chunk.
	header := makeSaveHeader(0x03, 0x00, 0x02)
	save := make([]byte, 0x2000)
	for i := range save {
		save[i] = byte(i & 0xFF)
	}
	total, rec, err := runRestoreSession(t, header, save, restoreScript{failDataAt: 2, failDataMsg: "Offset mismatch"})
	if err != nil {
		t.Fatalf("offset-mismatch restart failed: %v", err)
	}
	if total != 0x2000 {
		t.Fatalf("restored total = %d, want %d", total, 0x2000)
	}
	if rec.starts != 2 {
		t.Fatalf("START count = %d, want 2 (restart from START)", rec.starts)
	}
	// DATA offsets: 0, 1024 (failed), then 0..7168 from the restart.
	want := []int{0, 1024, 0, 1024, 2048, 3072, 4096, 5120, 6144, 7168}
	if !equalInts(rec.dataOffsets, want) {
		t.Fatalf("DATA offsets = %v, want %v", rec.dataOffsets, want)
	}
}

func TestRunSaveRestoreSessionVerifyFailed(t *testing.T) {
	// Device answers END with "Verify failed: 3 errors": an error.
	header := makeSaveHeader(0x03, 0x00, 0x02)
	save := bytes.Repeat([]byte{0xA5}, 0x2000)
	_, _, err := runRestoreSession(t, header, save, restoreScript{endErr: "Verify failed: 3 errors"})
	if err == nil || !strings.Contains(err.Error(), "Verify failed") {
		t.Fatalf("expected Verify failed error, got %v", err)
	}
}

func TestRunSaveRestoreSessionNoSRAM(t *testing.T) {
	// Device answers START with ERROR "Cart has no SRAM".
	header := makeSaveHeader(0x03, 0x00, 0x02)
	save := bytes.Repeat([]byte{0xA5}, 0x2000)
	_, _, err := runRestoreSession(t, header, save, restoreScript{startErr: "Cart has no SRAM"})
	if err == nil || !strings.Contains(err.Error(), "Cart has no SRAM") {
		t.Fatalf("expected no-SRAM error, got %v", err)
	}
}

func TestRunSaveRestoreSessionMBC6(t *testing.T) {
	// MBC6 (type 32) is rejected host-side before touching the port.
	header := makeSaveHeader(0x20, 0x05, 0x03)
	save := bytes.Repeat([]byte{0xA5}, 0x2000)
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()
	if _, err := runSaveRestoreSession(context.Background(), c1, header, save, dumpCallbacks{}); err == nil || !strings.Contains(err.Error(), "MBC6") {
		t.Fatalf("expected MBC6 rejection, got %v", err)
	}
}

func TestRunSaveRestoreSessionEmpty(t *testing.T) {
	header := makeSaveHeader(0x03, 0x00, 0x02)
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()
	if _, err := runSaveRestoreSession(context.Background(), c1, header, nil, dumpCallbacks{}); err == nil {
		t.Fatal("empty save accepted")
	}
}

// ------------------------------------------------------------------
// F1 (dump_verify_v0711.md): ROM length validation on COMPLETE.

func TestRunDumpSessionROMLengthMismatch(t *testing.T) {
	// Device streams only the first 16 KB of a 32 KB ROM, then
	// COMPLETE: the session must fail instead of returning a short ROM.
	rom := makeTestROM("TESTGAME", false)
	c1, c2 := net.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer c2.Close()
		br := bufio.NewReader(c2)
		cmd := make([]byte, 5)
		if _, err := readFull(br, cmd); err != nil {
			return
		}
		_ = dumpWritePacket(c2, dumpPktHandshake, []byte("OSCR_JULES_V1"))
		cmd = make([]byte, 22)
		if _, err := readFull(br, cmd); err != nil {
			return
		}
		for off := 0; off < 16*1024; off += 512 {
			if err := dumpWritePacket(c2, dumpPktData, rom[off:off+512]); err != nil {
				return
			}
		}
		_ = dumpWritePacket(c2, dumpPktComplete, nil)
	}()
	_, err := runDumpSession(context.Background(), c1, dumpCallbacks{})
	c1.Close()
	<-done
	if err == nil || !strings.Contains(err.Error(), "サイズが合いません") {
		t.Fatalf("short ROM dump: expected size-mismatch error, got %v", err)
	}
}

func TestRunDumpSessionROMLengthMismatchProgressTotal(t *testing.T) {
	// Same short dump, but the device also reports the full ROM size
	// via PROGRESS first: the COMPLETE check must still fail.
	rom := makeTestROM("TESTGAME", false)
	c1, c2 := net.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer c2.Close()
		br := bufio.NewReader(c2)
		cmd := make([]byte, 5)
		if _, err := readFull(br, cmd); err != nil {
			return
		}
		_ = dumpWritePacket(c2, dumpPktHandshake, []byte("OSCR_JULES_V1"))
		cmd = make([]byte, 22)
		if _, err := readFull(br, cmd); err != nil {
			return
		}
		prog := make([]byte, 8)
		binary.BigEndian.PutUint32(prog[0:4], 0)
		binary.BigEndian.PutUint32(prog[4:8], uint32(len(rom)))
		_ = dumpWritePacket(c2, dumpPktProgress, prog)
		for off := 0; off < 16*1024; off += 512 {
			if err := dumpWritePacket(c2, dumpPktData, rom[off:off+512]); err != nil {
				return
			}
		}
		_ = dumpWritePacket(c2, dumpPktComplete, nil)
	}()
	_, err := runDumpSession(context.Background(), c1, dumpCallbacks{})
	c1.Close()
	<-done
	if err == nil || !strings.Contains(err.Error(), "サイズが合いません") {
		t.Fatalf("short ROM dump with PROGRESS total: expected size-mismatch error, got %v", err)
	}
}

// ------------------------------------------------------------------
// RTC dump (FILE_TYPE_RTC 0x03, v0.7.18): the device latches the MBC3
// RTC and returns the 5 clock registers; the host builds the 48-byte
// trailer the core appends to .sav files.

func TestDumpGBRTCStartPayload(t *testing.T) {
	p := dumpGBRTCStartPayload()
	if len(p) != 17 || p[0] != dumpPlatformGB || p[1] != dumpFileTypeRTC {
		t.Fatalf("START_DUMP RTC payload = %x (len %d)", p, len(p))
	}
	for i := 2; i < 17; i++ {
		if p[i] != 0 {
			t.Fatalf("payload byte %d = %02X, want 00", i, p[i])
		}
	}
	if dumpChecksum(p) != 0x03^dumpFileTypeRTC {
		t.Fatalf("payload XOR = %02X, want %02X", dumpChecksum(p), 0x03^dumpFileTypeRTC)
	}
	// full command bytes: AA 11 00 11 <17 payload> 00 (0x03^0x03)
	var buf bytes.Buffer
	if err := dumpWritePacket(&buf, dumpCmdStartDump, p); err != nil {
		t.Fatal(err)
	}
	want := []byte{0xAA, 0x11, 0x00, 0x11, 0x03, dumpFileTypeRTC}
	want = append(want, make([]byte, 15)...)
	want = append(want, 0x03^dumpFileTypeRTC)
	if !bytes.Equal(buf.Bytes(), want) {
		t.Fatalf("START_DUMP RTC command = %x\nwant %x", buf.Bytes(), want)
	}
}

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
func fakeRTCDumper(t *testing.T, conn net.Conn, rtc []byte, errMsg string) {
	t.Helper()
	defer conn.Close()
	br := bufio.NewReader(conn)
	// IDENTIFY (5 bytes)
	cmd := make([]byte, 5)
	if _, err := readFull(br, cmd); err != nil {
		t.Logf("fake RTC: identify read: %v", err)
		return
	}
	if !bytes.Equal(cmd, []byte{0xAA, 0x10, 0x00, 0x00, 0x00}) {
		t.Errorf("fake RTC: IDENTIFY = %x", cmd)
		return
	}
	if err := dumpWritePacket(conn, dumpPktHandshake, []byte("OSCR_JULES_V1")); err != nil {
		t.Logf("fake RTC: handshake write: %v", err)
		return
	}
	// START_DUMP (22 bytes)
	cmd = make([]byte, 22)
	if _, err := readFull(br, cmd); err != nil {
		t.Logf("fake RTC: startdump read: %v", err)
		return
	}
	wantStart := []byte{0xAA, 0x11, 0x00, 0x11, 0x03, dumpFileTypeRTC}
	wantStart = append(wantStart, make([]byte, 15)...)
	wantStart = append(wantStart, 0x03^dumpFileTypeRTC)
	if !bytes.Equal(cmd, wantStart) {
		t.Errorf("fake RTC: START_DUMP = %x\nwant %x", cmd, wantStart)
		return
	}
	if errMsg != "" {
		_ = dumpWritePacket(conn, dumpPktError, []byte(errMsg))
		return
	}
	if err := dumpWritePacket(conn, dumpPktData, rtc); err != nil {
		t.Logf("fake RTC: data write: %v", err)
		return
	}
	if err := dumpWritePacket(conn, dumpPktComplete, nil); err != nil {
		t.Logf("fake RTC: complete write: %v", err)
	}
}

// runRTCSession runs runRTCDumpSession against fakeRTCDumper over a
// net.Pipe.
func runRTCSession(t *testing.T, rtc []byte, errMsg string) ([]byte, error) {
	t.Helper()
	c1, c2 := net.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fakeRTCDumper(t, c2, rtc, errMsg)
	}()
	got, err := runRTCDumpSession(context.Background(), c1, dumpCallbacks{})
	c1.Close()
	<-done
	return got, err
}

func TestRunRTCDumpSession(t *testing.T) {
	// 23:59:45, day 300: the 5 bytes come back exactly as sent.
	rtc := []byte{45, 59, 23, 0x2C, 0x01}
	got, err := runRTCSession(t, rtc, "")
	if err != nil {
		t.Fatalf("RTC session failed: %v", err)
	}
	if !bytes.Equal(got, rtc) {
		t.Fatalf("RTC bytes = %v, want %v", got, rtc)
	}
}

func TestRunRTCDumpSessionError(t *testing.T) {
	// The device answers START_DUMP with an ERROR: the session
	// fails (the caller treats this as "save without clock").
	_, err := runRTCSession(t, nil, "No RTC")
	if err == nil {
		t.Fatal("RTC error accepted")
	}
}
