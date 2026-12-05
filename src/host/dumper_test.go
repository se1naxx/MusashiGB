//go:build windows

// Tests for the GB ROM dumper caller (dumper.go, Windows-only).
// Run on Windows: cd src/host && go test -run TestDumpRunSave -v .
// (dumper.go is Windows-only, so this file is too; the shared
// acceptSaveSize predicate is covered on Linux by
// TestAcceptSaveSizeMBC7 in dumpproto_test.go.)

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDumpRunSaveMBC7NoProgress(t *testing.T) {
	// MBC7, Korokoro Kirby on real hardware: the device streams 256
	// bytes with no PROGRESS packet and the host guesses 512
	// (gbSRAMSize fallback). v0.7.14 fixed the session
	// (dumpproto.go) to accept the 256 bytes, but dumpRunSave's
	// defence-in-depth check still rejected them ("dump save: size
	// mismatch 256 != 512", dumper.go:532) — the v0.7.14 fix was
	// incomplete. This test drives dumpRunSave itself, so it fails
	// without the v0.7.15 caller fix and passes with it.
	header := makeSaveHeader(0x22, 0x00, 0x00) // 32 KB ROM, $0149==0
	save := bytes.Repeat([]byte{0xA5}, 256)
	expected, ok := gbSRAMSize(header)
	if !ok || expected != 512 {
		t.Fatalf("MBC7 fallback size = %d (want 512)", expected)
	}
	dir := t.TempDir()
	destPath := filepath.Join(dir, "KORO2_KIRBYKKKJ.sav")
	romPath := filepath.Join(dir, "KORO2_KIRBYKKKJ.gbc")
	dumpSess = dumpSession{} // reset the global session state
	c1, c2 := net.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fakeSaveDumper(t, c2, save, 0, "", false)
	}()
	dumpRunSave(context.Background(), c1, expected, romPath, destPath, header)
	c1.Close()
	<-done
	snap := dumpSess.snapshot()
	if snap.err != nil {
		t.Fatalf("dumpRunSave MBC7 256 bytes failed: %v", snap.err)
	}
	if snap.savedPath != destPath {
		t.Fatalf("dumpRunSave savedPath = %q, want %q", snap.savedPath, destPath)
	}
	got, err := os.ReadFile(destPath)
	if err != nil {
		t.Fatalf("sav file not written: %v", err)
	}
	if !bytes.Equal(got, save) {
		t.Fatalf("sav mismatch (%d vs %d bytes)", len(got), len(save))
	}
}

// fakeSaveRTCDumper serves two sessions back to back on one
// connection: a save dump (fileType RAM) and then an RTC dump
// (fileType RTC), exactly as dumpRunSave does for an MBC3+TIMER
// cart. Each session is IDENTIFY -> HANDSHAKE -> START_DUMP ->
// DATA chunks -> COMPLETE. The save session reports its total via
// PROGRESS (like the patched firmware); the RTC session sends no
// PROGRESS (like the firmware's RTC handler).
func fakeSaveRTCDumper(t *testing.T, conn net.Conn, save, rtc []byte) {
	t.Helper()
	defer conn.Close()
	br := bufio.NewReader(conn)
	serve := func(wantFileType byte, data []byte, progressTotal int) bool {
		cmd := make([]byte, 5)
		if _, err := readFull(br, cmd); err != nil {
			t.Logf("fake save+RTC: identify read: %v", err)
			return false
		}
		if !bytes.Equal(cmd, []byte{0xAA, 0x10, 0x00, 0x00, 0x00}) {
			t.Errorf("fake save+RTC: IDENTIFY = %x", cmd)
			return false
		}
		if err := dumpWritePacket(conn, dumpPktHandshake, []byte("OSCR_JULES_V1")); err != nil {
			t.Logf("fake save+RTC: handshake write: %v", err)
			return false
		}
		cmd = make([]byte, 22)
		if _, err := readFull(br, cmd); err != nil {
			t.Logf("fake save+RTC: startdump read: %v", err)
			return false
		}
		wantStart := []byte{0xAA, 0x11, 0x00, 0x11, 0x03, wantFileType}
		wantStart = append(wantStart, make([]byte, 15)...)
		wantStart = append(wantStart, 0x03^wantFileType)
		if !bytes.Equal(cmd, wantStart) {
			t.Errorf("fake save+RTC: START_DUMP = %x\nwant %x", cmd, wantStart)
			return false
		}
		if progressTotal > 0 {
			prog := make([]byte, 8)
			binary.BigEndian.PutUint32(prog[0:4], 0)
			binary.BigEndian.PutUint32(prog[4:8], uint32(progressTotal))
			if err := dumpWritePacket(conn, dumpPktProgress, prog); err != nil {
				t.Logf("fake save+RTC: progress write: %v", err)
				return false
			}
		}
		for off := 0; off < len(data); off += 64 {
			end := off + 64
			if end > len(data) {
				end = len(data)
			}
			if err := dumpWritePacket(conn, dumpPktData, data[off:end]); err != nil {
				t.Logf("fake save+RTC: data write: %v", err)
				return false
			}
		}
		if err := dumpWritePacket(conn, dumpPktComplete, nil); err != nil {
			t.Logf("fake save+RTC: complete write: %v", err)
			return false
		}
		return true
	}
	if !serve(dumpFileTypeRAM, save, len(save)) {
		return
	}
	serve(dumpFileTypeRTC, rtc, 0)
}

func TestDumpRunSaveRTC(t *testing.T) {
	// MBC3+TIMER+RAM+BATTERY (type 0x10): dumpRunSave dumps the
	// 32 KB save and then the 5-byte clock, and the .sav gets the
	// 48-byte RTC trailer (masked clock in rtc/rtcL, receipt time
	// in rtcTime). Without the integration the file would be
	// exactly 32 KB.
	header := makeSaveHeader(0x10, 0x05, 0x03) // 1 MB ROM, 32 KB RAM
	expected, ok := gbSRAMSize(header)
	if !ok || expected != 0x8000 {
		t.Fatalf("MBC3 save size = %d (want 32768)", expected)
	}
	save := make([]byte, 0x8000)
	for i := range save {
		save[i] = byte(i & 0xFF)
	}
	// 23:59:45 (seconds byte 0x7D has an undefined bit set: a real
	// cart reads it back undefined, so it must be masked to 0x3D),
	// day 300, day high + control 0xC1.
	rtc := []byte{0x7D, 59, 23, 0x2C, 0xC1}
	dir := t.TempDir()
	destPath := filepath.Join(dir, "POKEMON_CRYSTAL.sav")
	romPath := filepath.Join(dir, "POKEMON_CRYSTAL.gbc")
	dumpSess = dumpSession{} // reset the global session state
	c1, c2 := net.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fakeSaveRTCDumper(t, c2, save, rtc)
	}()
	before := time.Now().Unix()
	dumpRunSave(context.Background(), c1, expected, romPath, destPath, header)
	after := time.Now().Unix()
	c1.Close()
	<-done
	snap := dumpSess.snapshot()
	if snap.err != nil {
		t.Fatalf("dumpRunSave RTC failed: %v", snap.err)
	}
	if snap.savedPath != destPath {
		t.Fatalf("dumpRunSave savedPath = %q, want %q", snap.savedPath, destPath)
	}
	got, err := os.ReadFile(destPath)
	if err != nil {
		t.Fatalf("sav file not written: %v", err)
	}
	if len(got) != 0x8000+dumpRTCTrailerSize {
		t.Fatalf("sav len = %d, want %d", len(got), 0x8000+dumpRTCTrailerSize)
	}
	if !bytes.Equal(got[:0x8000], save) {
		t.Fatal("sav RAM bytes differ from the dumped save")
	}
	tr := got[0x8000:]
	for i, want := range []uint32{0x3D, 59, 23, 0x2C, 0xC1} {
		if got32 := binary.LittleEndian.Uint32(tr[i*4:]); got32 != want {
			t.Fatalf("trailer rtc[%d] = %02X, want %02X", i, got32, want)
		}
		if got32 := binary.LittleEndian.Uint32(tr[20+i*4:]); got32 != want {
			t.Fatalf("trailer rtcL[%d] = %02X, want %02X", i, got32, want)
		}
	}
	rt := int64(binary.LittleEndian.Uint32(tr[40:])) | int64(binary.LittleEndian.Uint32(tr[44:]))<<32
	if rt < before || rt > after {
		t.Fatalf("trailer rtcTime = %d, want within [%d, %d]", rt, before, after)
	}
}

func TestDumpRunSaveNoRTC(t *testing.T) {
	// MBC1+RAM+BATTERY (type 0x03): no clock — the .sav is exactly
	// the dumped save, with no RTC trailer appended.
	header := makeSaveHeader(0x03, 0x00, 0x02) // 32 KB ROM, 8 KB RAM
	expected, ok := gbSRAMSize(header)
	if !ok || expected != 0x2000 {
		t.Fatalf("MBC1 save size = %d (want 8192)", expected)
	}
	save := bytes.Repeat([]byte{0x5A}, 0x2000)
	dir := t.TempDir()
	destPath := filepath.Join(dir, "GAME.sav")
	romPath := filepath.Join(dir, "GAME.gb")
	dumpSess = dumpSession{} // reset the global session state
	c1, c2 := net.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fakeSaveDumper(t, c2, save, 0x2000, "", false)
	}()
	dumpRunSave(context.Background(), c1, expected, romPath, destPath, header)
	c1.Close()
	<-done
	snap := dumpSess.snapshot()
	if snap.err != nil {
		t.Fatalf("dumpRunSave no-RTC failed: %v", snap.err)
	}
	got, err := os.ReadFile(destPath)
	if err != nil {
		t.Fatalf("sav file not written: %v", err)
	}
	if !bytes.Equal(got, save) {
		t.Fatalf("sav mismatch (%d vs %d bytes): no trailer expected", len(got), len(save))
	}
}
