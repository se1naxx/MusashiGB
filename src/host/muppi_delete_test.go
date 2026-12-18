package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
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
}

func rewritePlugin() *dumperPlugin {
	return &dumperPlugin{caps: dumperCapROM | dumperCapMap | dumperCapRewrite,
		funcs: [10]bool{true, true, true, true, false, false, false, true, false, true}}
}

func TestMuppiExecuteRewrite(t *testing.T) {
	flash, sav, mapData := testGBMemImages()
	plan, err := muppiPlanDelete(flash, sav, mapData, 2, false, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	f := newFakeFlashCaller()
	copy(f.flash, flash)
	f.mapData = append([]byte(nil), mapData...)
	now := time.Date(2026, 12, 19, 5, 40, 7, 0, time.Local)
	if err := muppiExecuteRewrite(f, rewritePlugin(), 1, nil, plan, flash, mapData, now); err != nil {
		t.Fatal(err)
	}
	if f.rewrites != 1 || !bytes.Equal(f.flash, plan.newFlash) {
		t.Fatal("flash not rewritten as planned")
	}
	if string(f.mapData[0x54:0x66]) != "19/12/202605:40:07" || string(f.mapData[0x66:0x6B]) != "MUPPI" || !allFF(f.mapData[0x6B:0x6E]) {
		t.Fatalf("map stamp = %q %x", f.mapData[0x54:0x66], f.mapData[0x66:0x6E])
	}
	if !bytes.Equal(f.mapData[:0x54], plan.newMap[:0x54]) || !bytes.Equal(f.mapData[0x6E:0x80], mapData[0x6E:0x80]) {
		t.Fatal("map outside the stamp must be the plan's")
	}
}

func TestMuppiExecuteRewriteRefusals(t *testing.T) {
	flash, sav, mapData := testGBMemImages()
	plan, err := muppiPlanDelete(flash, sav, mapData, 2, false, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	fresh := func() *fakeFlashCaller {
		f := newFakeFlashCaller()
		copy(f.flash, flash)
		f.mapData = append([]byte(nil), mapData...)
		return f
	}
	// cart changed after the 控え
	f := fresh()
	f.flash[0x70000] = 0
	if err := muppiExecuteRewrite(f, rewritePlugin(), 1, nil, plan, flash, mapData, now); err == nil || f.rewrites != 0 {
		t.Fatal("must refuse when the cart no longer matches the 控え")
	}
	// no 控え
	f = fresh()
	if err := muppiExecuteRewrite(f, rewritePlugin(), 1, nil, plan, nil, mapData, now); err == nil || f.rewrites != 0 {
		t.Fatal("must refuse without the 控え")
	}
	// dumper without rewriteAll
	f = fresh()
	p := rewritePlugin()
	p.caps &^= dumperCapRewrite
	if err := muppiExecuteRewrite(f, p, 1, nil, plan, flash, mapData, now); err == nil || f.rewrites != 0 {
		t.Fatal("must refuse when the dumper cannot rewrite")
	}
	// clearing a save is not supported yet
	f = fresh()
	pc, err := muppiPlanDelete(flash, sav, mapData, 2, true, 0, 0x2000)
	if err != nil {
		t.Fatal(err)
	}
	if err := muppiExecuteRewrite(f, rewritePlugin(), 1, nil, pc, flash, mapData, now); err == nil || f.rewrites != 0 {
		t.Fatal("must refuse a save-clearing plan")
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

func TestMuppiRewritePlanFor(t *testing.T) {
	flash, sav, mapData := testGBMemImages()
	del := &muppiWritePlan{version: 1, structSize: 72, flags: muppiWDelete, dirSlot: 2}
	plan, what, err := muppiRewritePlanFor(del, flash, sav, mapData)
	if err != nil || plan.slot != 2 || what == "" {
		t.Fatalf("delete: %v %q", err, what)
	}
	for _, bad := range []*muppiWritePlan{
		{version: 1, structSize: 48, flags: muppiWDelete, dirSlot: 2},
		{version: 1, structSize: 72, flags: muppiWDelete, dirSlot: 0},
		{version: 1, structSize: 72, flags: muppiWDelete, dirSlot: 2, flashLen: 128, data: make([]byte, 128)},
		{version: 1, structSize: 72, flags: muppiWDelete | muppiWHasMap, dirSlot: 2},
		{version: 1, structSize: 72, flags: muppiWDelete | muppiWHasMap | muppiWHasDir, dirSlot: 2, mapIndex: 3},
	} {
		if _, _, err := muppiRewritePlanFor(bad, flash, sav, mapData); err == nil {
			t.Errorf("want refusal for %+v", bad)
		}
	}
}

func TestMuppiRestore(t *testing.T) {
	flash, sav, mapData := testGBMemImages()
	dir := t.TempDir()
	rom := filepath.Join(dir, "gbmem-20261219-054000.gb")
	if err := os.WriteFile(rom, flash, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := muppiLoadRestoreSet(rom); err == nil {
		t.Fatal("must refuse without the .map")
	}
	if err := os.WriteFile(filepath.Join(dir, "gbmem-20261219-054000.map"), mapData, 0o644); err != nil {
		t.Fatal(err)
	}
	kf, km, err := muppiLoadRestoreSet(rom)
	if err != nil {
		t.Fatal(err)
	}
	// a rewrite went wrong and left the cart empty
	f := newFakeFlashCaller()
	f.mapData = bytes.Repeat([]byte{0xFF}, muppiMapSize)
	_ = sav
	if err := muppiExecuteRestore(f, rewritePlugin(), 1, nil, kf, km); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(f.flash, flash) || !bytes.Equal(f.mapData[:muppiWPage], mapData[:muppiWPage]) {
		t.Fatal("cart not back as kept")
	}
	// the map's write record goes back as kept (no MUPPI stamp)
	if !bytes.Equal(f.mapData[0x54:0x6E], mapData[0x54:0x6E]) {
		t.Fatal("write record must be the kept one")
	}
	// a kept menu block alone cannot restore
	menu := filepath.Join(dir, "gbmem-menu-20261219-054000.gb")
	if err := os.WriteFile(menu, flash[:muppiWBlock], 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := muppiLoadRestoreSet(menu); err == nil {
		t.Fatal("menu-only backup must be refused")
	}
}

// Unregistered blocks: junk in blocks 5-6, no slot, no map entry.
func testUnregisteredImages() (flash, sav, mapData []byte) {
	flash, sav, mapData = testGBMemImages()
	for i := 5 * muppiWBlock; i < 7*muppiWBlock; i++ {
		flash[i] = 0x77
	}
	return flash, sav, mapData
}

func testNewROM() []byte {
	rom := make([]byte, 32768)
	copy(rom[0x134:], "NEWGAME")
	rom[0x147], rom[0x148] = 0x00, 0x00
	var cs byte
	for i := 0x134; i <= 0x14C; i++ {
		cs = cs - rom[i] - 1
	}
	rom[0x14D] = cs
	copy(rom[0x104:], gbNintendoLogo[:])
	return rom
}

func TestMuppiDeleteUnregistered(t *testing.T) {
	flash, sav, mapData := testUnregisteredImages()
	sub := &muppiWritePlan{version: 1, structSize: 72, flags: muppiWDelete,
		dirSlot: 0, firstBlock: 5, blockCount: 2, title: "OLDGAME"}
	plan, what, err := muppiRewritePlanFor(sub, flash, sav, mapData)
	if err != nil {
		t.Fatal(err)
	}
	if plan.slot != 0 || !strings.Contains(what, "未登録") || !strings.Contains(what, "OLDGAME") {
		t.Fatalf("slot/what = %d %q", plan.slot, what)
	}
	if !allFF(plan.newFlash[5*muppiWBlock : 7*muppiWBlock]) {
		t.Fatal("unregistered blocks not erased")
	}
	// Menu and map unchanged; registered games kept.
	if !bytes.Equal(plan.newFlash[:muppiWBlock], flash[:muppiWBlock]) ||
		!bytes.Equal(plan.newMap, mapData) {
		t.Fatal("menu/map must be unchanged")
	}
	slots, err := muppiListSlots(plan.newFlash, plan.newMap)
	if err != nil || len(slots) != 2 {
		t.Fatalf("slots after = %v %v", slots, err)
	}
	if len(plan.eraseSectors) != 2 || plan.eraseSectors[0] != 5 || plan.eraseSectors[1] != 6 {
		t.Fatalf("eraseSectors = %v, want [5 6]", plan.eraseSectors)
	}
}

func TestMuppiDeleteUnregisteredRefusals(t *testing.T) {
	flash, sav, mapData := testUnregisteredImages()
	for name, sub := range map[string]*muppiWritePlan{
		"overlap registered": {version: 1, structSize: 72, flags: muppiWDelete, dirSlot: 0, firstBlock: 3, blockCount: 1},
		"overlap tail":       {version: 1, structSize: 72, flags: muppiWDelete, dirSlot: 0, firstBlock: 4, blockCount: 2},
		"block 0":            {version: 1, structSize: 72, flags: muppiWDelete, dirSlot: 0, firstBlock: 0, blockCount: 1},
		"past end":           {version: 1, structSize: 72, flags: muppiWDelete, dirSlot: 0, firstBlock: 7, blockCount: 2},
		"no range":           {version: 1, structSize: 72, flags: muppiWDelete, dirSlot: 0},
		"all FF":             {version: 1, structSize: 72, flags: muppiWDelete, dirSlot: 0, firstBlock: 7, blockCount: 1},
	} {
		if _, _, err := muppiRewritePlanFor(sub, flash, sav, mapData); err == nil {
			t.Errorf("%s: want refusal", name)
		}
	}
	// All-FF says there is nothing to delete.
	_, _, err := muppiRewritePlanFor(&muppiWritePlan{version: 1, structSize: 72,
		flags: muppiWDelete, dirSlot: 0, firstBlock: 7, blockCount: 1}, flash, sav, mapData)
	if err == nil || !strings.Contains(err.Error(), "消すものがありません") {
		t.Fatalf("all FF error = %v", err)
	}
	// A half-registered slot still refuses, unregistered or not.
	mapData[6], mapData[7], mapData[8] = 0xFF, 0xFF, 0xFF
	sub := &muppiWritePlan{version: 1, structSize: 72, flags: muppiWDelete,
		dirSlot: 0, firstBlock: 5, blockCount: 2}
	if _, _, err := muppiRewritePlanFor(sub, flash, sav, mapData); err == nil {
		t.Fatal("half state should refuse")
	}
}

// Replace unregistered blocks 5-6 with a 32 KiB game in new slot 1.
func testReplaceUnregisteredSub() *muppiWritePlan {
	rec := bytes.Repeat([]byte{0xFF}, muppiDirSlotSz)
	rec[0], rec[1], rec[3] = 1, 5, 1 // slot1, block5, 1 block
	return &muppiWritePlan{version: 1, structSize: 72,
		flags:   muppiWDelete | muppiWHasMap | muppiWHasDir,
		dirSlot: 0, mapIndex: 1, firstBlock: 5, blockCount: 2,
		flashLen: 32768, data: testNewROM(), title: "NEWGAME",
		mapEntry: [3]byte{0x00, 5 * 4, 0x00}, dirRecord: rec}
}

func TestMuppiReplaceUnregistered(t *testing.T) {
	flash, sav, mapData := testUnregisteredImages()
	sub := testReplaceUnregisteredSub()
	plan, what, err := muppiRewritePlanFor(sub, flash, sav, mapData)
	if err != nil {
		t.Fatal(err)
	}
	if plan.slot != 1 || !strings.Contains(what, "欄 1") {
		t.Fatalf("slot/what = %d %q", plan.slot, what)
	}
	if !bytes.Equal(plan.newFlash[5*muppiWBlock:5*muppiWBlock+len(sub.data)], sub.data) {
		t.Fatal("new ROM not placed at the unregistered block")
	}
	// The rest of the erase range is FF, including block 6.
	if !allFF(plan.newFlash[5*muppiWBlock+len(sub.data) : 7*muppiWBlock]) {
		t.Fatal("old unregistered tail not erased")
	}
	dirOff := int(muppiDirBase + muppiDirSlotSz*1)
	if !bytes.Equal(plan.newFlash[dirOff:dirOff+muppiDirSlotSz], sub.dirRecord) {
		t.Fatal("directory record not in the new slot")
	}
	if !bytes.Equal(plan.newMap[3:6], sub.mapEntry[:]) ||
		!bytes.Equal(plan.newMap[0x6E:0x78], mapData[0x6E:0x78]) {
		t.Fatal("map entry / 0x6E-0x77 wrong")
	}
	slots, err := muppiListSlots(plan.newFlash, plan.newMap)
	if err != nil || len(slots) != 3 || slots[0].slot != 1 {
		t.Fatalf("slots after = %v %v", slots, err)
	}
	// blockCount == the new game's blocks also works (block 6 kept).
	sub2 := testReplaceUnregisteredSub()
	sub2.blockCount = 1
	plan2, _, err := muppiRewritePlanFor(sub2, flash, sav, mapData)
	if err != nil {
		t.Fatal(err)
	}
	if allFF(plan2.newFlash[6*muppiWBlock : 7*muppiWBlock]) {
		t.Fatal("block 6 outside the erase range must be kept")
	}
}

func TestMuppiReplaceUnregisteredRefusals(t *testing.T) {
	flash, sav, mapData := testUnregisteredImages()
	mut := func(f func(*muppiWritePlan)) *muppiWritePlan {
		p := testReplaceUnregisteredSub()
		f(p)
		return p
	}
	for name, sub := range map[string]*muppiWritePlan{
		"occupied new slot": mut(func(p *muppiWritePlan) {
			p.mapIndex = 2
			p.dirRecord[0] = 2
		}),
		"mapIndex 0": mut(func(p *muppiWritePlan) { p.mapIndex = 0 }),
		"mapIndex 8": mut(func(p *muppiWritePlan) { p.mapIndex = 8 }),
		"placement elsewhere": mut(func(p *muppiWritePlan) {
			p.dirRecord[1] = 7
			p.mapEntry[1] = 7 * 4
		}),
		"overlap registered": mut(func(p *muppiWritePlan) {
			p.firstBlock = 3
			p.blockCount = 1
			p.dirRecord[1] = 3
			p.mapEntry[1] = 3 * 4
		}),
		"range smaller than game": mut(func(p *muppiWritePlan) {
			p.blockCount = 1
			p.dirRecord[3] = 2
			p.mapEntry[0] = 3 << 2 // 256 KiB = 2 blocks
		}),
		"all FF": mut(func(p *muppiWritePlan) {
			p.firstBlock = 7
			p.blockCount = 1
			p.dirRecord[1] = 7
			p.mapEntry[1] = 7 * 4
		}),
		"no data": mut(func(p *muppiWritePlan) { p.data = nil; p.flashLen = 0 }),
	} {
		if _, _, err := muppiRewritePlanFor(sub, flash, sav, mapData); err == nil {
			t.Errorf("%s: want refusal", name)
		}
	}
}

func TestMuppiHalfPlanMessages(t *testing.T) {
	flash, sav, mapData := testGBMemImages()
	// flags = HAS_MAP alone reaches the W1 check: say what is missing.
	p := testPlan()
	p.flags = muppiWHasMap
	err := validateMuppiW1(p)
	if err == nil || !strings.Contains(err.Error(), "地図だけの計画は受け付けません") ||
		!strings.Contains(err.Error(), "名前一覧とそろえてください") ||
		strings.Contains(err.Error(), "まだ書けません") {
		t.Fatalf("HAS_MAP only = %v", err)
	}
	p.flags = muppiWHasDir
	if err := validateMuppiW1(p); err == nil ||
		!strings.Contains(err.Error(), "名前一覧だけの計画は受け付けません") {
		t.Fatalf("HAS_DIR only = %v", err)
	}
	// DELETE with only one of map/dir, through the rewrite path.
	for flags, want := range map[uint32]string{
		muppiWDelete | muppiWHasMap: "地図だけ",
		muppiWDelete | muppiWHasDir: "名前一覧だけ",
	} {
		sub := &muppiWritePlan{version: 1, structSize: 72, flags: flags, dirSlot: 2}
		if _, _, err := muppiRewritePlanFor(sub, flash, sav, mapData); err == nil ||
			!strings.Contains(err.Error(), want) {
			t.Errorf("flags 0x%X = %v, want %q", flags, err, want)
		}
	}
}
