package main

import (
	"bytes"
	"context"
	"os"
	"testing"
	"time"
)

// Synthetic images for the custom-menu write: a no-menu cart (one
// big game over all 8 blocks) and the image Muppi builds for it
// (MUPPI MENU in block 0, logo copied from the cart, two games).
// No real cart data; the logo area is a generated pattern, the same
// in every header, as in the other header tests.
func testCustomImages() (flash, sav, mapData []byte, sub *muppiWritePlan) {
	header := func(img []byte, title string, typ, romCode, ramCode byte) {
		fillTestLogoArea(img)
		for i := 0x134; i < 0x143; i++ {
			img[i] = 0
		}
		copy(img[0x134:], title)
		img[0x147], img[0x148], img[0x149] = typ, romCode, ramCode
		img[0x14D] = gbHeaderChecksum(img)
	}
	flash = bytes.Repeat([]byte{0x42}, muppiWEnd)
	header(flash, "BIG GAME", 0x1B, 0x05, 0x03)
	sav = bytes.Repeat([]byte{0x5A}, gbMemorySaveSize)
	mapData = bytes.Repeat([]byte{0xFF}, muppiMapSize)
	mapData[0], mapData[1], mapData[2] = 0xB8, 0x00, 0x00 // entry 0: the single game
	for i := 0x6E; i < 0x78; i++ {
		mapData[i] = byte(i) // 個体データ stand-in, must be preserved
	}
	mapData[0x7F] = 0x00

	img := bytes.Repeat([]byte{0xFF}, muppiWEnd)
	header(img, "MUPPI MENU", 0x19, 0x02, 0x00)
	img[0x143] = 0x80
	img[0x14D] = gbHeaderChecksum(img)
	newMap := append([]byte(nil), mapData[:muppiWPage]...)
	for i := 0; i < 24; i++ {
		newMap[i] = 0xFF
	}
	newMap[0], newMap[1], newMap[2] = 0xA8, 0x00, 0x00
	add := func(slot, block, blocks int, title string, typ, romCode, ramCode byte, entry [3]byte, saveOff, saveK int) {
		game := img[block*muppiWBlock:]
		for i := 0; i < blocks*muppiWBlock; i++ {
			game[i] = 0x24
		}
		header(game, title, typ, romCode, ramCode)
		rec := img[muppiDirBase+muppiDirSlotSz*uint32(slot):]
		for i := 0; i < muppiDirSlotSz; i++ {
			rec[i] = 0
		}
		rec[0], rec[1], rec[2], rec[3] = byte(slot), byte(block), byte(saveOff), byte(blocks)
		rec[5], rec[6] = byte(saveK), byte(saveK>>8)
		copy(newMap[slot*3:], entry[:])
	}
	// Slot 1: ROM-only 32 KiB at block 1. Slot 2: MBC5+RAM 256 KiB,
	// 32 KiB save (code 3) at frame 0, blocks 2-3.
	add(1, 1, 1, "TETRIS", 0x00, 0x00, 0x00, [3]byte{0x00, 0x04, 0x00}, 0, 0)
	add(2, 2, 2, "SAVE GAME", 0x1B, 0x03, 0x03, [3]byte{0xAD, 0x88, 0x00}, 0, 256)
	sub = &muppiWritePlan{
		version: muppiWriteVersion, structSize: 88, flags: muppiWCustomMenu,
		flashStart: 0, flashLen: muppiWEnd, data: img,
		firstBlock: 0, blockCount: 8, title: "MUPPI MENU",
		mapIndex: 0, mapEntry: [3]byte{0xA8, 0x00, 0x00}, dirSlot: 0,
		mapData: newMap,
	}
	return flash, sav, mapData, sub
}

func TestMuppiCustomMenuPlanVirtual(t *testing.T) {
	flash, sav, mapData, sub := testCustomImages()
	plan, what, err := muppiCustomMenuPlanFor(sub, flash, sav, mapData)
	if err != nil {
		t.Fatal(err)
	}
	if what == "" || !plan.eraseMap || plan.clearSave {
		t.Fatalf("plan: what=%q eraseMap=%v clearSave=%v", what, plan.eraseMap, plan.clearSave)
	}
	if !bytes.Equal(plan.newFlash, sub.data) || !bytes.Equal(plan.newSav, sav) {
		t.Fatal("new flash/save must be the image and the untouched save")
	}
	if plan.newMap[0] != 0xA8 || !bytes.Equal(plan.newMap[0x6E:0x80], mapData[0x6E:0x80]) ||
		!bytes.Equal(plan.newMap[muppiWPage:], mapData[muppiWPage:]) {
		t.Fatal("entry 0 must be A8 00 00 and the map tail preserved")
	}
	slots, err := muppiListSlots(plan.newFlash, plan.newMap)
	if err != nil || len(slots) != 2 || slots[0].slot != 1 || slots[1].slot != 2 {
		t.Fatalf("slots after: %v %v", slots, err)
	}
	// The whole write through the fake dumper: stamp, verify, save
	// untouched.
	f := newFakeFlashCaller()
	copy(f.flash, flash)
	f.mapData = append([]byte(nil), mapData...)
	now := time.Date(2026, 12, 19, 7, 30, 0, 0, time.Local)
	if err := muppiExecuteRewrite(f, rewritePlugin(), 1, nil, plan, flash, mapData, now); err != nil {
		t.Fatal(err)
	}
	if f.rewrites != 1 || !bytes.Equal(f.flash, sub.data) {
		t.Fatal("flash not rewritten as planned")
	}
	if string(f.mapData[0x66:0x6B]) != "MUPPI" || !bytes.Equal(f.mapData[0x6E:0x80], mapData[0x6E:0x80]) {
		t.Fatal("map stamp or tail wrong after the write")
	}
	// Cart changed after the 控え: refuse, zero rewrites.
	f2 := newFakeFlashCaller()
	copy(f2.flash, flash)
	f2.flash[0x80000] ^= 0xFF
	f2.mapData = append([]byte(nil), mapData...)
	if err := muppiExecuteRewrite(f2, rewritePlugin(), 1, nil, plan, flash, mapData, now); err == nil || f2.rewrites != 0 {
		t.Fatal("must refuse when the cart no longer matches the 控え")
	}
}

func TestMuppiCustomMenuRefusals(t *testing.T) {
	flash, sav, mapData, sub := testCustomImages()
	clone := func() (f, m []byte, s *muppiWritePlan) {
		f = append([]byte(nil), flash...)
		m = append([]byte(nil), mapData...)
		cp := *sub
		cp.data = append([]byte(nil), sub.data...)
		cp.mapData = append([]byte(nil), sub.mapData...)
		return f, m, &cp
	}
	cases := []struct {
		name string
		mut  func(f, m []byte, s *muppiWritePlan)
	}{
		{"store menu cart", func(f, m []byte, s *muppiWritePlan) {
			copy(f[0x134:], "NP M-MENU")
			f[0x14D] = gbHeaderChecksum(f)
		}},
		{"custom menu already", func(f, m []byte, s *muppiWritePlan) {
			copy(f[0x134:], "MUPPI MENU")
			f[0x14D] = gbHeaderChecksum(f)
		}},
		{"logo not copied", func(f, m []byte, s *muppiWritePlan) { s.data[0x110] ^= 0xFF }},
		{"submitted store menu", func(f, m []byte, s *muppiWritePlan) {
			copy(s.data[0x134:], "NP M-MENU")
			s.data[0x14D] = gbHeaderChecksum(s.data)
		}},
		{"entry 0 wrong", func(f, m []byte, s *muppiWritePlan) { s.mapData[0] = 0xB8 }},
		{"map tail changed", func(f, m []byte, s *muppiWritePlan) { s.mapData[0x70] ^= 0xFF }},
		{"map outside entries changed", func(f, m []byte, s *muppiWritePlan) { s.mapData[0x20] = 0x00 }},
		{"map shape bad", func(f, m []byte, s *muppiWritePlan) { m[0x7F] = 0xFF }},
		{"short map", func(f, m []byte, s *muppiWritePlan) { s.mapData = s.mapData[:64] }},
		{"old struct", func(f, m []byte, s *muppiWritePlan) { s.structSize = 72 }},
		{"gap in slots", func(f, m []byte, s *muppiWritePlan) {
			// Move slot 2's record/entry to slot 3, leaving 2 empty.
			rec2 := int(muppiDirBase + muppiDirSlotSz*2)
			rec3 := int(muppiDirBase + muppiDirSlotSz*3)
			copy(s.data[rec3:rec3+muppiDirSlotSz], s.data[rec2:rec2+muppiDirSlotSz])
			s.data[rec3] = 3
			for i := rec2; i < rec2+muppiDirSlotSz; i++ {
				s.data[i] = 0xFF
			}
			copy(s.mapData[9:12], s.mapData[6:9])
			s.mapData[6], s.mapData[7], s.mapData[8] = 0xFF, 0xFF, 0xFF
		}},
		{"overlapping blocks", func(f, m []byte, s *muppiWritePlan) {
			s.mapData[7] = 0x84 // slot 2 onto block 1, like slot 1
			s.data[muppiDirBase+muppiDirSlotSz*2+1] = 1
		}},
		{"save disagrees with header", func(f, m []byte, s *muppiWritePlan) {
			s.mapData[6], s.mapData[7] = 0xAD, 0x08 // save code 2, header wants 3
			s.data[muppiDirBase+muppiDirSlotSz*2+5] = 64
			s.data[muppiDirBase+muppiDirSlotSz*2+6] = 0
		}},
		{"no games", func(f, m []byte, s *muppiWritePlan) {
			for i := 3; i < 24; i++ {
				s.mapData[i] = 0xFF
			}
			for slot := 1; slot <= 7; slot++ {
				off := int(muppiDirBase + muppiDirSlotSz*uint32(slot))
				for i := off; i < off+muppiDirSlotSz; i++ {
					s.data[i] = 0xFF
				}
			}
		}},
	}
	for _, c := range cases {
		f, m, s := clone()
		c.mut(f, m, s)
		if _, _, err := muppiCustomMenuPlanFor(s, f, sav, m); err == nil {
			t.Fatalf("%s: must be refused", c.name)
		}
	}
}

func TestMuppiReadAndKeepNoMenu(t *testing.T) {
	flash, _, mapData, _ := testCustomImages()
	host := newDumperHost(context.Background(), &recDumperSink{})
	plugin := rewritePlugin()
	plugin.caps |= dumperCapSave | dumperCapFlash
	plugin.funcs[3], plugin.funcs[6] = true, true
	dir := t.TempDir()
	now := time.Date(2026, 12, 19, 7, 30, 0, 0, time.UTC)
	fresh := func() *fakeFlashCaller {
		f := newFakeFlashCaller()
		copy(f.flash, flash)
		f.mapData = append([]byte(nil), mapData...)
		return f
	}
	// The normal path still refuses a no-menu cart.
	if _, _, err := muppiReadAndKeep(fresh(), plugin, 1, host, dir, now); err == nil {
		t.Fatal("the menu path must refuse a no-menu cart")
	}
	// The custom-menu path keeps the 3点セット.
	f := fresh()
	got, prep, err := muppiReadAndKeepNoMenu(f, plugin, 1, host, dir, now)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, flash) || prep.backupMap == "" {
		t.Fatal("flash or map backup wrong")
	}
	if b, err := os.ReadFile(prep.backupROM); err != nil || !bytes.Equal(b, flash) {
		t.Fatal("rom backup differs")
	}
	if b, err := os.ReadFile(prep.backupSav); err != nil || !bytes.Equal(b, f.sav) {
		t.Fatal("sav backup differs")
	}
	// A dumper that cannot read the map cannot prove the cart kind.
	p := rewritePlugin()
	p.caps |= dumperCapSave | dumperCapFlash
	p.funcs[3], p.funcs[6] = true, true
	p.funcs[7] = false
	p.caps &^= dumperCapMap
	if _, _, err := muppiReadAndKeepNoMenu(fresh(), p, 1, host, dir, now); err == nil {
		t.Fatal("no map reader must be refused")
	}
	// A cart that already has a menu is refused here too.
	g := fresh()
	copy(g.flash[0x134:], "NP M-MENU")
	g.flash[0x14D] = gbHeaderChecksum(g.flash)
	if _, _, err := muppiReadAndKeepNoMenu(g, plugin, 1, host, dir, now); err == nil {
		t.Fatal("a menu cart must be refused by the no-menu path")
	}
}
