// Muppi delete / replace, virtual planning only (2026-12-18, リコ:
// 「削除を入れて（もしくは書き換えたら機能を入れて）使えるように
// するのがスマートだね」).
//
// Why deletion is different from W1/W2+W3: flash programming only
// clears bits (1 -> 0). Adding a game into all-FF space needs no
// erase; deleting one must set bits back to 1, which only a sector
// erase can do. The erase units this plan names explicitly:
//   - the game's own 128 KiB blocks (whole sectors, nothing else
//     lives there);
//   - sector 0, because the directory slot (name list) lives in
//     the menu block: erasing it would take the menu with it, so
//     the plan carries the whole new sector-0 image (old menu with
//     only the one slot back to FF) to rewrite after the erase.
//     This is why the menu is kept at dump time (muppiKeepMenu);
//   - the hidden map as a whole, because its one entry must return
//     to FF: the plan carries the whole new map image (old map
//     with only the one entry cleared; 0x6E-0x77 and every other
//     entry byte-identical, 温存).
// SRAM needs no erase (byte-writable); clearing a save region is
// optional and only with an explicit 8 KiB-unit range.
//
// This file only builds and checks plans against the 控え 3点セット
// images in memory (virtual). There is no erase call in the dumper
// API, and muppiExecuteDelete refuses: real-cartridge erase/write
// is a separate リコ decision, after the plugin/firmware grow an
// explicit erase opening with the same safeguards (3点セット控え,
// read-back match before, verify after, stop on mismatch).

package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// muppiSlotInfo is one occupied title slot as read from the images.
type muppiSlotInfo struct {
	slot       int
	firstBlock int
	blockCount int
}

// muppiListSlots reads occupied slots 1..7 from flash+map. A slot
// counts as occupied only when both its directory record and its
// map entry are present and agree; a half state is an error, never
// silently treated as free or deletable.
func muppiListSlots(flash, mapData []byte) ([]muppiSlotInfo, error) {
	if len(flash) != muppiWEnd || len(mapData) != muppiMapSize {
		return nil, errors.New("控えの大きさが合いません（rom 1MB・map 256バイト）")
	}
	var out []muppiSlotInfo
	for slot := 1; slot <= 7; slot++ {
		dirOff := int(muppiDirBase + muppiDirSlotSz*uint32(slot))
		rec := flash[dirOff : dirOff+muppiDirSlotSz]
		entry := mapData[slot*3 : slot*3+3]
		dirEmpty := allFF(rec)
		mapEmpty := allFF(entry)
		if dirEmpty && mapEmpty {
			continue
		}
		if dirEmpty != mapEmpty {
			return nil, fmt.Errorf("欄%dが途中まで登録された状態です（名前一覧と地図が合いません）。削除計画を作りません", slot)
		}
		start32k := int(entry[1] & 0x7F)
		if start32k%4 != 0 {
			return nil, fmt.Errorf("欄%dの地図の項目の場所がブロックの境目に合っていません", slot)
		}
		first := start32k / 4
		size32k := 1 << ((entry[0] >> 2) & 7)
		count := (size32k + 3) / 4
		if int(rec[0]) != slot || int(rec[1]) != first || int(rec[3]) != count {
			return nil, fmt.Errorf("欄%dの名前一覧と地図が合いません。削除計画を作りません", slot)
		}
		if first < 1 || first+count > 8 {
			return nil, fmt.Errorf("欄%dの場所が範囲の外です", slot)
		}
		out = append(out, muppiSlotInfo{slot: slot, firstBlock: first, blockCount: count})
	}
	return out, nil
}

func allFF(b []byte) bool {
	for _, v := range b {
		if v != 0xFF {
			return false
		}
	}
	return true
}

// muppiDeletePlan is a virtual delete/replace: complete new images
// plus the explicit erase scope. Nothing here touches a cart.
type muppiDeletePlan struct {
	slot         int
	newFlash     []byte // whole 1 MiB after the operation
	newSav       []byte // whole 128 KiB (unchanged unless cleared)
	newMap       []byte // whole 256 B, 0x6E-0x77 preserved
	eraseSectors []int  // 128 KiB flash sectors needing erase
	eraseMap     bool   // map must be erased+rewritten as a whole
	clearSave    bool
}

// muppiPlanDelete builds the delete plan for one slot from the
// 控え images. keepSave=true leaves SRAM untouched. Clearing a
// save needs its explicit 8 KiB-unit range (saveOff/saveLen),
// because the save allocation encoding is not assumed here.
func muppiPlanDelete(flash, sav, mapData []byte, slot int, clearSave bool, saveOff, saveLen int) (*muppiDeletePlan, error) {
	if len(sav) != gbMemorySaveSize {
		return nil, errors.New("控え（セーブ）が128KBではありません")
	}
	slots, err := muppiListSlots(flash, mapData)
	if err != nil {
		return nil, err
	}
	var target *muppiSlotInfo
	for i := range slots {
		if slots[i].slot == slot {
			target = &slots[i]
		}
		// Another title sharing the target's blocks would be
		// destroyed by the erase: refuse overlapping layouts.
	}
	if target == nil {
		return nil, fmt.Errorf("欄%dは空いています。削除するものがありません", slot)
	}
	for _, s := range slots {
		if s.slot == slot {
			continue
		}
		if s.firstBlock < target.firstBlock+target.blockCount && target.firstBlock < s.firstBlock+s.blockCount {
			return nil, fmt.Errorf("欄%dと欄%dの場所が重なっています。削除計画を作りません", slot, s.slot)
		}
	}
	plan := &muppiDeletePlan{slot: slot, eraseMap: true, clearSave: clearSave}
	plan.newFlash = append([]byte(nil), flash...)
	dirOff := int(muppiDirBase + muppiDirSlotSz*uint32(slot))
	for i := range plan.newFlash[dirOff : dirOff+muppiDirSlotSz] {
		plan.newFlash[dirOff+i] = 0xFF
	}
	for b := target.firstBlock; b < target.firstBlock+target.blockCount; b++ {
		for i := range plan.newFlash[b*muppiWBlock : (b+1)*muppiWBlock] {
			plan.newFlash[b*muppiWBlock+i] = 0xFF
		}
	}
	plan.newMap = append([]byte(nil), mapData...)
	for i := 0; i < 3; i++ {
		plan.newMap[slot*3+i] = 0xFF
	}
	plan.newSav = append([]byte(nil), sav...)
	if clearSave {
		if saveLen <= 0 || saveOff < 0 || saveOff%0x2000 != 0 || saveLen%0x2000 != 0 ||
			saveOff+saveLen > len(sav) {
			return nil, errors.New("セーブを消す範囲は8KB単位で指定してください")
		}
		for i := range plan.newSav[saveOff : saveOff+saveLen] {
			plan.newSav[saveOff+i] = 0xFF
		}
	}
	plan.eraseSectors = muppiEraseSectors(flash, plan.newFlash)
	if err := muppiCheckDeleteInvariants(flash, mapData, plan); err != nil {
		return nil, err
	}
	return plan, nil
}

// muppiEraseSectors lists the 128 KiB sectors where the new image
// sets any bit back to 1 (only an erase can do that). Sectors
// whose changes only clear bits need no erase.
func muppiEraseSectors(oldImg, newImg []byte) []int {
	var out []int
	for s := 0; s < len(oldImg)/muppiWBlock; s++ {
		for i := s * muppiWBlock; i < (s+1)*muppiWBlock; i++ {
			if newImg[i]&^oldImg[i] != 0 {
				out = append(out, s)
				break
			}
		}
	}
	return out
}

// muppiCheckDeleteInvariants: menu outside the one directory slot
// unchanged, other slots/entries unchanged, 0x6E-0x77 preserved.
func muppiCheckDeleteInvariants(flash, mapData []byte, plan *muppiDeletePlan) error {
	dirOff := int(muppiDirBase + muppiDirSlotSz*uint32(plan.slot))
	for i := 0; i < muppiWBlock; i++ { // sector 0 = menu block
		if i >= dirOff && i < dirOff+muppiDirSlotSz {
			continue
		}
		if plan.newFlash[i] != flash[i] {
			return errors.New("メニューの欄の外が変わっています。削除計画を作りません")
		}
	}
	for i := range mapData {
		if i >= plan.slot*3 && i < plan.slot*3+3 {
			continue
		}
		if plan.newMap[i] != mapData[i] {
			return errors.New("地図の項目の外（0x6E〜含む）が変わっています。削除計画を作りません")
		}
	}
	if !bytes.Equal(plan.newMap[0x6E:0x78], mapData[0x6E:0x78]) {
		return errors.New("地図の0x6E〜0x77が温存されていません")
	}
	return nil
}

// muppiPlanReplace is delete + write a new game into the freed
// slot/blocks, still virtual: dirRecord/mapEntry come from the
// Muppi builder (same agreement checks as W2+W3), the ROM body
// must fit the freed blocks. Erase scope is recomputed against
// the original images, so a same-size replace names exactly the
// sectors that truly need erase.
func muppiPlanReplace(flash, sav, mapData []byte, slot int, rom, dirRecord []byte, mapEntry [3]byte) (*muppiDeletePlan, error) {
	plan, err := muppiPlanDelete(flash, sav, mapData, slot, false, 0, 0)
	if err != nil {
		return nil, err
	}
	if err := muppiCheckSourceROM(rom); err != nil {
		return nil, err
	}
	if len(dirRecord) != muppiDirSlotSz {
		return nil, errors.New("名前一覧の欄の大きさが合いません")
	}
	probe := &muppiWritePlan{
		version: muppiWriteVersion, structSize: 72,
		flags:    muppiWHasMap | muppiWHasDir,
		mapIndex: uint32(slot), mapEntry: mapEntry,
		dirSlot: uint32(slot), dirRecord: dirRecord, title: "replace",
		firstBlock: uint32(dirRecord[1]), blockCount: uint32(dirRecord[3]),
	}
	if err := validateMuppiW2W3(probe); err != nil {
		return nil, err
	}
	start := int(probe.firstBlock) * muppiWBlock
	if len(rom) > int(probe.blockCount)*muppiWBlock {
		return nil, errors.New("新しいROMが、空けるブロックに入りません")
	}
	// The new game must sit in blocks the delete freed (or already
	// free), never over another title.
	slots, err := muppiListSlots(flash, mapData)
	if err != nil {
		return nil, err
	}
	for _, s := range slots {
		if s.slot == slot {
			continue
		}
		if int(probe.firstBlock) < s.firstBlock+s.blockCount &&
			s.firstBlock < int(probe.firstBlock+probe.blockCount) {
			return nil, fmt.Errorf("新しいROMの場所が欄%dと重なっています", s.slot)
		}
	}
	copy(plan.newFlash[start:], rom)
	dirOff := int(muppiDirBase + muppiDirSlotSz*uint32(slot))
	copy(plan.newFlash[dirOff:], dirRecord)
	copy(plan.newMap[slot*3:], mapEntry[:])
	plan.eraseSectors = muppiEraseSectors(flash, plan.newFlash)
	if err := muppiCheckDeleteInvariants(flash, mapData, plan); err != nil {
		return nil, err
	}
	return plan, nil
}

// muppiExecuteDelete is the real-cartridge gate: always refused
// for now. The dumper API has no erase opening, and real erase is
// a separate リコ decision. The plan stays usable virtually
// (menu/boot check on the new images) until then.
func muppiExecuteDelete(plan *muppiDeletePlan) error {
	return errors.New("実カートの削除（消去）はまだできません。消去の口と実機手順は別に決めます（計画は仮想確認用です）")
}

// ---- menu kept at dump time ----
//
// リコ 2026-12-18: 「メニュー画面は吸い出し後にGBメモリカート
// リッジメニューとして吸い出しのときに保管するのがいいかも」.
// When a GB Memory cartridge is dumped, keep its menu block
// (sector 0, 128 KiB) beside the map in the map/ folder as
// gbmem-menu-YYYYMMDD-HHMMSS.gb + .map, so a later delete/replace
// (which must erase sector 0) can restore the menu exactly as
// dumped, and the kept menu can be opened on its own. Never
// overwrites an earlier kept menu; a failure to keep it does not
// fail the dump itself (the caller logs it).

func muppiKeepMenu(flash, mapData []byte, dir string, now time.Time) (string, error) {
	if !isGBMemoryMenuDump(flash) {
		return "", errors.New("メニューつきGBメモリの吸い出しではありません")
	}
	if mapData != nil && len(mapData) != muppiMapSize {
		return "", errors.New("地図が256バイトではありません")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	base := ""
	for i := 1; ; i++ {
		name := "gbmem-menu-" + now.Format("20060102-150405")
		if i > 1 {
			name += fmt.Sprintf("-%d", i)
		}
		cand := filepath.Join(dir, name)
		if _, err := os.Stat(cand + ".gb"); os.IsNotExist(err) {
			if _, err := os.Stat(cand + ".map"); os.IsNotExist(err) {
				base = cand
				break
			}
		}
		if i > 99 {
			return "", errors.New("メニュー保管のファイル名を決められませんでした")
		}
	}
	if err := muppiWriteBackupFile(base+".gb", flash[:muppiWBlock]); err != nil {
		return "", err
	}
	if mapData != nil {
		if err := muppiWriteBackupFile(base+".map", mapData); err != nil {
			return "", err
		}
	}
	return base + ".gb", nil
}
