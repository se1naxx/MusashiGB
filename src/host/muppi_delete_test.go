package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Synthetic GB Memory images: menu sector 0, slot2 = 1 block at
// block3, slot3 = 1 block at block4. No real cart data.
func testGBMemImages() (flash, sav, mapData []byte) {
	flash = bytes.Repeat([]byte{0xFF}, muppiWEnd)
	copy(flash[0x134:], "NP M-MENU")
	flash[0x147] = 0x19
	flash[0x148] = 0x02
	sav = bytes.Repeat([]byte{0x5A}, gbMemorySaveSize)
	mapData = bytes.Repeat([]byte{0xFF}, muppiMapSize)
	for i := 0x6E; i < 0x78; i++ {
		mapData[i] = byte(i) // 個体データ stand-in, must be preserved
	}
	add := func(slot, block int) {
		dirOff := int(muppiDirBase + muppiDirSlotSz*uint32(slot))
		rec := flash[dirOff : dirOff+muppiDirSlotSz]
		for i := range rec {
			rec[i] = 0
		}
		rec[0], rec[1], rec[3] = byte(slot), byte(block), 1
		// map entry: size code for 128KiB: size32k=4 => (0>>2)&7=2
		mapData[slot*3+0] = 2 << 2
		mapData[slot*3+1] = byte(block * 4)
		mapData[slot*3+2] = 0
		for i := block * muppiWBlock; i < (block+1)*muppiWBlock; i++ {
			flash[i] = 0x42
		}
	}
	add(2, 3)
	add(3, 4)
	return flash, sav, mapData
}

func TestMuppiPlanDeleteVirtual(t *testing.T) {
	flash, sav, mapData := testGBMemImages()
	plan, err := muppiPlanDelete(flash, sav, mapData, 2, false, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Erase scope: sector0 (directory) + block3 (game). Not block4.
	if len(plan.eraseSectors) != 2 || plan.eraseSectors[0] != 0 || plan.eraseSectors[1] != 3 {
		t.Fatalf("eraseSectors = %v, want [0 3]", plan.eraseSectors)
	}
	if !plan.eraseMap {
		t.Fatal("eraseMap should be true")
	}
	if !bytes.Equal(plan.newMap[0x6E:0x78], mapData[0x6E:0x78]) {
		t.Fatal("0x6E-0x77 not preserved")
	}
	if !allFF(plan.newMap[6:9]) || allFF(plan.newMap[9:12]) {
		t.Fatal("entry2 should be FF, entry3 kept")
	}
	if !bytes.Equal(plan.newSav, sav) {
		t.Fatal("save must be untouched when keepSave")
	}
	slots, err := muppiListSlots(plan.newFlash, plan.newMap)
	if err != nil || len(slots) != 1 || slots[0].slot != 3 {
		t.Fatalf("after delete slots = %v, %v", slots, err)
	}
	if err := muppiExecuteDelete(plan); err == nil {
		t.Fatal("real delete must be refused")
	}
}

func TestMuppiPlanDeleteRefusals(t *testing.T) {
	flash, sav, mapData := testGBMemImages()
	if _, err := muppiPlanDelete(flash, sav, mapData, 5, false, 0, 0); err == nil {
		t.Fatal("empty slot delete should fail")
	}
	if _, err := muppiPlanDelete(flash, sav, mapData, 2, true, 0x1000, 0x2000); err == nil {
		t.Fatal("non-8KiB save range should fail")
	}
	plan, err := muppiPlanDelete(flash, sav, mapData, 2, true, 0, 0x2000)
	if err != nil || !allFF(plan.newSav[:0x2000]) || plan.newSav[0x2000] != 0x5A {
		t.Fatalf("clearSave: %v", err)
	}
	// Half-registered slot refuses.
	mapData[6], mapData[7], mapData[8] = 0xFF, 0xFF, 0xFF
	if _, err := muppiPlanDelete(flash, sav, mapData, 3, false, 0, 0); err == nil {
		t.Fatal("half state should refuse")
	}
}

func TestMuppiPlanReplaceVirtual(t *testing.T) {
	flash, sav, mapData := testGBMemImages()
	rom := make([]byte, 32768)
	copy(rom[0x134:], "NEWGAME")
	rom[0x147], rom[0x148] = 0x00, 0x00
	// header checksum
	var cs byte
	for i := 0x134; i <= 0x14C; i++ {
		cs = cs - rom[i] - 1
	}
	rom[0x14D] = cs
	copy(rom[0x104:], gbNintendoLogo[:])
	dirOff := int(muppiDirBase + muppiDirSlotSz*2)
	rec := append([]byte(nil), flash[dirOff:dirOff+muppiDirSlotSz]...)
	entry := [3]byte{mapData[6], mapData[7], mapData[8]}
	plan, err := muppiPlanReplace(flash, sav, mapData, 2, rom, rec, entry)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(plan.newFlash[3*muppiWBlock:3*muppiWBlock+len(rom)], rom) {
		t.Fatal("new ROM not placed")
	}
	if !bytes.Equal(plan.newMap[0x6E:0x78], mapData[0x6E:0x78]) {
		t.Fatal("0x6E-0x77 not preserved")
	}
}

func TestMuppiKeepMenuAtDump(t *testing.T) {
	flash, _, mapData := testGBMemImages()
	dir := t.TempDir()
	now := time.Date(2026, 12, 18, 23, 47, 0, 0, time.Local)
	kept, err := muppiKeepMenu(flash, mapData, dir, now)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(kept) != "gbmem-menu-20261218-234700.gb" {
		t.Fatalf("kept = %s", kept)
	}
	got, err := os.ReadFile(kept)
	if err != nil || len(got) != muppiWBlock || !bytes.Equal(got, flash[:muppiWBlock]) {
		t.Fatalf("menu image: %v %d", err, len(got))
	}
	if _, err := os.Stat(filepath.Join(dir, "gbmem-menu-20261218-234700.map")); err != nil {
		t.Fatal(err)
	}
	kept2, err := muppiKeepMenu(flash, mapData, dir, now)
	if err != nil || filepath.Base(kept2) != "gbmem-menu-20261218-234700-2.gb" {
		t.Fatalf("second keep must not overwrite: %s %v", kept2, err)
	}
}
