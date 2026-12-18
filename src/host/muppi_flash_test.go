package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// gbmemFlash is a fake GB Memory flash with the menu (128 KiB) in
// block 0, a game in blocks 1-2, block 3 taken, blocks 4-7 free.
func gbmemFlash() *fakeFlashCaller {
	f := newFakeFlashCaller()
	for i := 0; i < 0x80000; i++ {
		f.flash[i] = byte(i * 7)
	}
	h := f.flash
	copy(h[0x104:], gbNintendoLogo[:])
	copy(h[0x134:], []byte("NP M-MENU  MENU"))
	h[0x147], h[0x148], h[0x149] = 0x19, 0x02, 0x00
	h[0x14D] = gbHeaderChecksum(h)
	return f
}

func testROM(size int, title string) []byte {
	rom := make([]byte, size)
	for i := range rom {
		rom[i] = byte(i ^ 0x3C)
	}
	for i := 0x100; i < 0x150; i++ {
		rom[i] = 0
	}
	copy(rom[0x104:], gbNintendoLogo[:])
	copy(rom[0x134:], []byte(title))
	rom[0x148] = 0x00
	rom[0x14D] = gbHeaderChecksum(rom)
	return rom
}

func TestMuppiFindFree(t *testing.T) {
	f := gbmemFlash()
	if s, ok := muppiFindFree(f.flash, 32*1024); !ok || s != 0x80000 {
		t.Fatalf("32 KiB: %X,%v want 80000 (block 3 is taken)", s, ok)
	}
	if s, ok := muppiFindFree(f.flash, 0x40001); !ok || s != 0x80000 {
		t.Fatalf("3 blocks: %X,%v want 80000", s, ok)
	}
	if _, ok := muppiFindFree(f.flash, 0x80001); ok {
		t.Fatal("5 blocks do not fit in 4 free blocks")
	}
	f.flash[0xA0000+5] = 0x00 // block 5 taken: a 2-block ROM fits only at 6-7
	if s, ok := muppiFindFree(f.flash, 0x20001); !ok || s != 0xC0000 {
		t.Fatalf("2 blocks around a taken block: %X,%v want C0000", s, ok)
	}
}

func TestMuppiPrepareAndWrite(t *testing.T) {
	dir := t.TempDir()
	host := newDumperHost(context.Background(), &recDumperSink{})
	f := gbmemFlash()
	before := append([]byte(nil), f.flash...)
	rom := testROM(32*1024, "TETRIS")
	prep, err := muppiPrepare(f, flashPlugin(), 1, host, rom, "tetris.gb", dir, time.Date(2026, 12, 18, 22, 30, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if f.writes != 0 {
		t.Fatal("prepare must not write")
	}
	if got, _ := os.ReadFile(prep.backupROM); !bytes.Equal(got, before) {
		t.Fatal("backup of the flash differs from the cart")
	}
	if filepath.Base(prep.backupROM) != "gbmem-20261218-223000.gb" || prep.backupMap == "" {
		t.Fatalf("backup names: %s %s", prep.backupROM, prep.backupMap)
	}
	// The 控え is the rom・sav・map 3点セット, same base name.
	if filepath.Base(prep.backupSav) != "gbmem-20261218-223000.sav" {
		t.Fatalf("backup sav name: %s", prep.backupSav)
	}
	if got, _ := os.ReadFile(prep.backupSav); !bytes.Equal(got, f.sav) {
		t.Fatal("backup of the SRAM differs from the cart")
	}
	if prep.plan.flashStart != 0x80000 || prep.plan.firstBlock != 4 || prep.plan.blockCount != 1 || prep.plan.title != "TETRIS" {
		t.Fatalf("plan: %+v", prep.plan)
	}
	if err := muppiWriteW1(f, flashPlugin(), 1, host, prep.plan); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(f.flash[0x80000:0x88000], rom) || !bytes.Equal(f.flash[:0x80000], before[:0x80000]) {
		t.Fatal("the ROM must land in block 4 only")
	}
}

func TestMuppiPrepareRefuses(t *testing.T) {
	dir := t.TempDir()
	host := newDumperHost(context.Background(), &recDumperSink{})
	// Not a GB Memory menu cart.
	f := newFakeFlashCaller()
	if _, err := muppiPrepare(f, flashPlugin(), 1, host, testROM(32*1024, "TETRIS"), "", dir, time.Now()); err == nil {
		t.Fatal("a cart that is not a GB Memory menu cart must be refused")
	}
	// Bad source ROM header.
	g := gbmemFlash()
	bad := testROM(32*1024, "TETRIS")
	bad[0x14D] ^= 1
	if _, err := muppiPrepare(g, flashPlugin(), 1, host, bad, "", dir, time.Now()); err == nil {
		t.Fatal("a ROM with a bad header must be refused")
	}
	// Too big for the free blocks.
	if _, err := muppiPrepare(g, flashPlugin(), 1, host, testROM(muppiMaxROM+0x8000, "BIG"), "", dir, time.Now()); err == nil {
		t.Fatal("a ROM larger than blocks 3-7 must be refused")
	}
	// A dumper without writeFlash.
	p := flashPlugin()
	p.funcs[6] = false
	if _, err := muppiPrepare(g, p, 1, host, testROM(32*1024, "TETRIS"), "", dir, time.Now()); err == nil {
		t.Fatal("a dumper without writeFlash must be refused")
	}
	// A dumper that cannot read the save: no 3点セット, no prepare.
	p2 := flashPlugin()
	p2.funcs[3] = false
	if _, err := muppiPrepare(g, p2, 1, host, testROM(32*1024, "TETRIS"), "", dir, time.Now()); err == nil {
		t.Fatal("a dumper without dumpSave must be refused (控え 3点セット)")
	}
	if g.writes != 0 || f.writes != 0 {
		t.Fatal("refusals must not write")
	}
}

func TestMuppiPrepareForPlan(t *testing.T) {
	dir := t.TempDir()
	host := newDumperHost(context.Background(), &recDumperSink{})
	f := gbmemFlash()
	rom := testROM(32*1024, "TETRIS")
	plan := muppiBuildPlan(rom, 0x80000, "TETRIS")
	prep, same, err := muppiPrepareForPlan(f, flashPlugin(), 1, host, plan, dir, time.Now())
	if err != nil || same || prep.backupROM == "" || f.writes != 0 {
		t.Fatalf("prepare for a Muppi plan: %v same=%v writes=%d", err, same, f.writes)
	}
	// Into the taken block 3: refused, nothing written.
	bad := muppiBuildPlan(rom, 0x60000, "TETRIS")
	if _, _, err := muppiPrepareForPlan(f, flashPlugin(), 1, host, bad, dir, time.Now()); err == nil || f.writes != 0 {
		t.Fatal("a plan into a taken block must be refused")
	}
	// A W2 (map) plan: refused by the W1 host.
	w2 := muppiBuildPlan(rom, 0x80000, "TETRIS")
	w2.flags = muppiWHasMap
	if _, _, err := muppiPrepareForPlan(f, flashPlugin(), 1, host, w2, dir, time.Now()); err == nil {
		t.Fatal("a W2 plan must be refused")
	}
	// Already written: same.
	copy(f.flash[0x80000:], plan.data)
	if _, same, err := muppiPrepareForPlan(f, flashPlugin(), 1, host, plan, dir, time.Now()); err != nil || !same {
		t.Fatalf("already written: same=%v err=%v", same, err)
	}
}

func TestIsMuppiDLLName(t *testing.T) {
	for name, want := range map[string]bool{"muppi.dll": true, "MUPPI.DLL": true, "Muppi.dll": true, "muppi2.dll": false, "gb.dll": false} {
		if isMuppiDLLName(name) != want {
			t.Fatalf("%s: want %v", name, want)
		}
	}
}

// TestMuppiBackupMapFolder: the backup lands in a map/ folder with
// a shared .gb/.map base, a second preparation in the same second
// does not overwrite the first, the backup loads back exactly, and
// a write whose cart no longer matches the backup writes nothing.
func TestMuppiBackupMapFolder(t *testing.T) {
	if got := muppiBackupDir("exe"); got != filepath.Join("exe", "map") {
		t.Fatalf("backup dir: %s", got)
	}
	dir := muppiBackupDir(t.TempDir())
	host := newDumperHost(context.Background(), &recDumperSink{})
	f := gbmemFlash()
	now := time.Date(2026, 12, 18, 23, 3, 0, 0, time.UTC)
	rom := testROM(32*1024, "TETRIS")
	prep, err := muppiPrepare(f, flashPlugin(), 1, host, rom, "tetris.gb", dir, now)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(prep.backupROM) != dir ||
		filepath.Base(prep.backupMap) != "gbmem-20261218-230300.map" {
		t.Fatalf("backup pair: %s %s", prep.backupROM, prep.backupMap)
	}
	// Same second again: a new name, the first backup untouched.
	first, _ := os.ReadFile(prep.backupROM)
	prep2, err := muppiPrepare(f, flashPlugin(), 1, host, rom, "tetris.gb", dir, now)
	if err != nil {
		t.Fatal(err)
	}
	if prep2.backupROM == prep.backupROM {
		t.Fatal("second backup overwrote the first")
	}
	if got, _ := os.ReadFile(prep.backupROM); !bytes.Equal(got, first) {
		t.Fatal("first backup changed")
	}
	// The backup loads back and matches the cart.
	expect, expectMap, err := muppiLoadBackup(prep)
	if err != nil || !bytes.Equal(expect, f.flash) || len(expectMap) != 256 {
		t.Fatalf("load backup: %v map %d bytes", err, len(expectMap))
	}
	// Cart changed since the backup (swapped / written elsewhere):
	// the checked write refuses and writes nothing.
	f.flash[0x90000] = 0x00
	if err := muppiWriteW1Checked(f, flashPlugin(), 1, host, prep.plan, expect); err == nil {
		t.Fatal("a cart that no longer matches the backup must be refused")
	}
	if f.writes != 0 {
		t.Fatal("refused checked write must not write")
	}
	// A missing backup file refuses the load (no write without 控え).
	os.Remove(prep.backupSav)
	if _, _, err := muppiLoadBackup(prep); err == nil {
		t.Fatal("a missing sav backup must be refused")
	}
	os.Remove(prep.backupMap)
	if _, _, err := muppiLoadBackup(prep); err == nil {
		t.Fatal("a missing map backup must be refused")
	}
}
