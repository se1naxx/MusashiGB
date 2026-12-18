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
// Plans are built and checked against the 控え 3点セット images in
// memory. muppiExecuteRewrite (below) runs a plan on the real cart
// with the dumper's rewriteAll: the whole chip and the map are
// erased and written again (リコ 2026-12-19, the FlashGBX way), so
// eraseSectors is only shown to the user, not used for the erase.

package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
// plan.slot == 0 is deleting unregistered blocks: the menu and the
// map must not change at all (the write stamp in muppiExecuteRewrite
// is the only map change, and it happens after this check).
func muppiCheckDeleteInvariants(flash, mapData []byte, plan *muppiDeletePlan) error {
	if plan.slot == 0 {
		if !bytes.Equal(plan.newFlash[:muppiWBlock], flash[:muppiWBlock]) {
			return errors.New("メニューが変わっています。削除計画を作りません")
		}
		if !bytes.Equal(plan.newMap, mapData) {
			return errors.New("地図が変わっています（0x6E〜含む）。削除計画を作りません")
		}
		return nil
	}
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

// ---- unregistered blocks (dirSlot == 0, 2026-12-19) ----
//
// リコ 2026-12-19: a game can sit in blocks 1..7 with no directory
// slot and no map entry (written by W1 alone, say). Muppi names it
// with dirSlot == 0 and firstBlock/blockCount = the blocks to erase:
//   - DELETE alone: erase just those blocks. Menu and map do not
//     change (apart from the write stamp at execute time).
//   - DELETE|HAS_MAP|HAS_DIR with data: erase those blocks, write
//     the new ROM at firstBlock, and register it in mapIndex, a new
//     slot that must be empty in both the directory and the map.
//     blockCount is the erase range; the new game (dirRecord /
//     mapEntry) must start at firstBlock and fit inside it, so a
//     smaller new game still leaves the rest of the old one erased.
// Either way the range must stay in blocks 1..7, must not overlap a
// registered title, and must hold something: all-FF blocks have
// nothing to delete. muppiListSlots still refuses a half-registered
// slot first, so a half state is never mistaken for unregistered.

// muppiCheckUnregisteredRange validates an unregistered erase range
// against the 控え images and returns the registered slots.
func muppiCheckUnregisteredRange(flash, sav, mapData []byte, first, count int) ([]muppiSlotInfo, error) {
	if len(sav) != gbMemorySaveSize {
		return nil, errors.New("控え（セーブ）が128KBではありません")
	}
	if first < 1 || count < 1 || first+count > 8 {
		return nil, fmt.Errorf("メニュー未登録ブロックの範囲が外です（ブロック%dから%dブロック。ブロック1〜7の中で指定してください）", first, count)
	}
	slots, err := muppiListSlots(flash, mapData)
	if err != nil {
		return nil, err
	}
	for _, s := range slots {
		if first < s.firstBlock+s.blockCount && s.firstBlock < first+count {
			return nil, fmt.Errorf("ブロック%dから%dブロックは、登録済みの欄%dと重なっています。受け付けません", first, count, s.slot)
		}
	}
	if allFF(flash[first*muppiWBlock : (first+count)*muppiWBlock]) {
		return nil, fmt.Errorf("ブロック%dから%dブロックは空いています。消すものがありません", first, count)
	}
	return slots, nil
}

// muppiPlanDeleteUnregistered builds the plan that erases only the
// named unregistered blocks. plan.slot is 0.
func muppiPlanDeleteUnregistered(flash, sav, mapData []byte, first, count int) (*muppiDeletePlan, error) {
	if _, err := muppiCheckUnregisteredRange(flash, sav, mapData, first, count); err != nil {
		return nil, err
	}
	plan := &muppiDeletePlan{slot: 0}
	plan.newFlash = append([]byte(nil), flash...)
	for i := first * muppiWBlock; i < (first+count)*muppiWBlock; i++ {
		plan.newFlash[i] = 0xFF
	}
	plan.newMap = append([]byte(nil), mapData...)
	plan.newSav = append([]byte(nil), sav...)
	plan.eraseSectors = muppiEraseSectors(flash, plan.newFlash)
	if err := muppiCheckDeleteInvariants(flash, mapData, plan); err != nil {
		return nil, err
	}
	return plan, nil
}

// muppiPlanReplaceUnregistered builds the plan that erases the named
// unregistered blocks and registers sub.data as a new game in the
// empty slot sub.mapIndex. plan.slot is that new slot.
func muppiPlanReplaceUnregistered(flash, sav, mapData []byte, sub *muppiWritePlan) (*muppiDeletePlan, error) {
	slot := int(sub.mapIndex)
	if slot < 1 || slot > 7 {
		return nil, fmt.Errorf("新しい欄の番号が範囲の外です（%d）", slot)
	}
	slots, err := muppiCheckUnregisteredRange(flash, sav, mapData, int(sub.firstBlock), int(sub.blockCount))
	if err != nil {
		return nil, err
	}
	for _, s := range slots {
		if s.slot == slot {
			return nil, fmt.Errorf("欄%dは空いていません。新しい欄として使えません", slot)
		}
	}
	// muppiListSlots has already refused a half state, so an
	// unlisted slot is empty in both; check anyway, stated not assumed.
	dirOff := int(muppiDirBase + muppiDirSlotSz*uint32(slot))
	if !allFF(flash[dirOff:dirOff+muppiDirSlotSz]) || !allFF(mapData[slot*3:slot*3+3]) {
		return nil, fmt.Errorf("欄%dは空いていません。新しい欄として使えません", slot)
	}
	if err := muppiCheckSourceROM(sub.data); err != nil {
		return nil, err
	}
	if len(sub.dirRecord) != muppiDirSlotSz {
		return nil, errors.New("名前一覧の欄の大きさが合いません")
	}
	title := sub.title
	if title == "" {
		title = "replace"
	}
	probe := &muppiWritePlan{
		version: muppiWriteVersion, structSize: 72,
		flags:    muppiWHasMap | muppiWHasDir,
		mapIndex: uint32(slot), mapEntry: sub.mapEntry,
		dirSlot: uint32(slot), dirRecord: sub.dirRecord, title: title,
		firstBlock: uint32(sub.dirRecord[1]), blockCount: uint32(sub.dirRecord[3]),
	}
	if err := validateMuppiW2W3(probe); err != nil {
		return nil, err
	}
	if probe.firstBlock != sub.firstBlock {
		return nil, fmt.Errorf("新しいROMの場所（ブロック%d）が、消す未登録ブロック（ブロック%d）と合いません", probe.firstBlock, sub.firstBlock)
	}
	if probe.blockCount > sub.blockCount {
		return nil, errors.New("新しいROMが、消す未登録ブロックの範囲に入りません")
	}
	if len(sub.data) > int(probe.blockCount)*muppiWBlock {
		return nil, errors.New("新しいROMが、登録するブロックに入りません")
	}
	// The new game's save frames must not overlap a registered
	// title's (the unregistered game held no save allocation).
	if _, units := muppiEntrySaveCode(sub.mapEntry[:]); units > 0 {
		if sub.mapEntry[2]&3 != 0 {
			return nil, errors.New("地図の項目のセーブの場所が合いません")
		}
		ramOff := int(sub.mapEntry[2]) / 4
		if ramOff+units > 16 || (units == 4 && ramOff%4 != 0) {
			return nil, errors.New("地図の項目のセーブの場所が範囲の外です")
		}
		for _, s := range slots {
			e := mapData[s.slot*3 : s.slot*3+3]
			if _, u := muppiEntrySaveCode(e); u > 0 {
				o := int(e[2]) / 4
				if ramOff < o+u && o < ramOff+units {
					return nil, fmt.Errorf("新しいROMのセーブの場所が欄%dと重なっています", s.slot)
				}
			}
		}
	}
	plan := &muppiDeletePlan{slot: slot, eraseMap: true}
	plan.newFlash = append([]byte(nil), flash...)
	for i := int(sub.firstBlock) * muppiWBlock; i < int(sub.firstBlock+sub.blockCount)*muppiWBlock; i++ {
		plan.newFlash[i] = 0xFF
	}
	copy(plan.newFlash[int(sub.firstBlock)*muppiWBlock:], sub.data)
	copy(plan.newFlash[dirOff:], sub.dirRecord)
	plan.newMap = append([]byte(nil), mapData...)
	copy(plan.newMap[slot*3:], sub.mapEntry[:])
	plan.newSav = append([]byte(nil), sav...)
	plan.eraseSectors = muppiEraseSectors(flash, plan.newFlash)
	if err := muppiCheckDeleteInvariants(flash, mapData, plan); err != nil {
		return nil, err
	}
	return plan, nil
}

// ---- real cartridge: erase whole, write whole (2026-12-19) ----
//
// リコ 2026-12-19: 「1それでいい（画面に一度チビはいっぱい頑張るので
// 数分かかりますの表記つき）」— the FlashGBX way: erase the whole
// chip and the map, write the whole new image, verify. The dumper's
// rewriteAll does erase+write+verify in one call; this side keeps the
// 控え 3点セット first (muppiReadAndKeep), re-reads the cart right
// before and refuses if it no longer matches the 控え, stamps the
// map's write record, and reads the cart back once more after.

// muppiKioskID is written into the map's kiosk field (8 ASCII bytes,
// FF-padded), so a cartridge rewritten here is told apart from one
// written in a store (リコ: 転売対策).
const muppiKioskID = "MUPPI"

// muppiStampMap writes the write time (18 ASCII, DD/MM/YYYYhh:mm:ss,
// the PC's clock) and the kiosk name into a map image in place. Only
// 0x54-0x6D change; the entries and 0x6E- stay as they are.
func muppiStampMap(m []byte, now time.Time, kiosk string) {
	ts := now.Format("02/01/200615:04:05")
	copy(m[0x54:0x66], ts)
	for i := 0x66; i < 0x6E; i++ {
		m[i] = 0xFF
	}
	if len(kiosk) > 8 {
		kiosk = kiosk[:8]
	}
	copy(m[0x66:0x6E], kiosk)
}

// muppiRewritePlanFor turns a Muppi submit with MUPPI_W_DELETE into
// a delete/replace plan against the 控え images:
//   - flags == DELETE, dirSlot 1..7: delete the game in dirSlot;
//   - flags == DELETE|MAP|DIR with data, dirSlot 1..7: replace the
//     game in dirSlot with data (dirRecord + mapEntry from Muppi,
//     mapIndex == dirSlot);
//   - dirSlot == 0: the game is in no slot (unregistered blocks
//     firstBlock..+blockCount). DELETE alone erases just those
//     blocks; DELETE|MAP|DIR with data erases them, writes data at
//     firstBlock and registers it in the new empty slot mapIndex.
//
// Anything else is refused. what is a one-line description for the
// confirmation.
func muppiRewritePlanFor(sub *muppiWritePlan, flash, sav, mapData []byte) (plan *muppiDeletePlan, what string, err error) {
	if sub == nil || sub.structSize < 72 {
		return nil, "", errors.New("消す・入れ替える計画の形が古いため、受け付けません")
	}
	slot := int(sub.dirSlot)
	if slot < 0 || slot > 7 {
		return nil, "", fmt.Errorf("欄の番号が範囲の外です（%d）", slot)
	}
	switch sub.flags {
	case muppiWDelete:
		if len(sub.data) != 0 || sub.flashLen != 0 {
			return nil, "", errors.New("消すだけの計画に、書くデータがついています。受け付けません")
		}
		if slot == 0 {
			plan, err = muppiPlanDeleteUnregistered(flash, sav, mapData, int(sub.firstBlock), int(sub.blockCount))
			if sub.title != "" {
				what = fmt.Sprintf("メニュー未登録の「%s」（ブロック %d から %d ブロック）を消す", sub.title, sub.firstBlock, sub.blockCount)
			} else {
				what = fmt.Sprintf("メニュー未登録のブロック %d から %d ブロックを消す", sub.firstBlock, sub.blockCount)
			}
		} else {
			plan, err = muppiPlanDelete(flash, sav, mapData, slot, false, 0, 0)
			what = fmt.Sprintf("欄 %d のゲームを消す", slot)
		}
	case muppiWDelete | muppiWHasMap | muppiWHasDir:
		if len(sub.data) == 0 || len(sub.dirRecord) != muppiDirSlotSz {
			return nil, "", errors.New("入れ替えの計画の欄・地図・データがそろっていません。受け付けません")
		}
		if slot == 0 {
			if sub.mapIndex < 1 || sub.mapIndex > 7 {
				return nil, "", errors.New("入れ替えの計画の欄・地図・データがそろっていません（新しい欄の番号が範囲の外です）。受け付けません")
			}
			plan, err = muppiPlanReplaceUnregistered(flash, sav, mapData, sub)
			what = fmt.Sprintf("メニュー未登録のブロック %d を「%s」に入れ替えて、欄 %d に登録する", sub.firstBlock, sub.title, sub.mapIndex)
		} else {
			if int(sub.mapIndex) != slot {
				return nil, "", errors.New("入れ替えの計画の欄・地図・データがそろっていません。受け付けません")
			}
			plan, err = muppiPlanReplace(flash, sav, mapData, slot, sub.data, sub.dirRecord, sub.mapEntry)
			what = fmt.Sprintf("欄 %d のゲームを「%s」に入れ替える", slot, sub.title)
		}
	default:
		return nil, "", muppiPlanFlagsError(sub.flags)
	}
	if err != nil {
		return nil, "", err
	}
	return plan, what, nil
}

// muppiExecuteRewrite runs one delete/replace plan on the real
// cartridge. expectFlash/expectMap are the 控え just kept: the cart
// must still read exactly as them, or nothing is erased. The save
// (SRAM) is never touched here; a plan that clears a save is refused.
func muppiExecuteRewrite(call dumperCaller, p *dumperPlugin, sess dumperSession, host *dumperHost, plan *muppiDeletePlan, expectFlash, expectMap []byte, now time.Time) error {
	if plan == nil || len(plan.newFlash) != muppiWEnd || len(plan.newMap) != muppiMapSize {
		return errors.New("書き直しの計画の形が合いません。何も消していません")
	}
	if plan.clearSave {
		return errors.New("セーブを消す書き直しには、まだ対応していません。何も消していません")
	}
	if p == nil || !p.hasRewrite() || !p.hasRom() || !p.hasMap() {
		return errors.New("この吸い出し機は、まるごと消して書き直すことに対応していません。何も消していません")
	}
	if len(expectFlash) != muppiWEnd || len(expectMap) != muppiMapSize {
		return errors.New("控え（rom と map）がそろっていないため、何も消していません")
	}
	cart := dumperCartForSystem(nil, 0, "gb")
	readFlash := func() ([]byte, error) {
		return dumperCallBuf(muppiWEnd, func(buf []byte) (int, error) { return call.dumpRom(host, sess, cart, buf) })
	}
	readMap := func() ([]byte, error) {
		return dumperCallBuf(muppiMapSize, func(buf []byte) (int, error) { return call.dumpMap(host, sess, cart, buf) })
	}
	flash, err := readFlash()
	if err != nil {
		return fmt.Errorf("消す前の読み直しに失敗したため、何も消していません: %w", err)
	}
	mapNow, err := readMap()
	if err != nil {
		return fmt.Errorf("消す前に地図を読めなかったため、何も消していません: %w", err)
	}
	if !bytes.Equal(flash, expectFlash) || !bytes.Equal(mapNow, expectMap) {
		return errors.New("カートの中身が控えと合いません（控えを取ったあとにカートが変わった可能性があります）。何も消していません")
	}
	newMap := append([]byte(nil), plan.newMap[:muppiWPage]...)
	muppiStampMap(newMap, now, muppiKioskID)
	written, err := call.rewriteAll(host, sess, cart, plan.newFlash, newMap)
	if err != nil {
		return fmt.Errorf("書き直しが途中で止まりました。控え（rom・sav・map）は残っています: %w", err)
	}
	if written != muppiWEnd {
		return fmt.Errorf("書き直しが途中で止まりました（%d / %dバイト）。控え（rom・sav・map）は残っています", written, muppiWEnd)
	}
	// 二重の守り：本体でももう一度読んで確かめる
	after, err := readFlash()
	if err != nil {
		return fmt.Errorf("書き直したあとの読み直しに失敗しました: %w", err)
	}
	if !bytes.Equal(after, plan.newFlash) {
		return errors.New("書き直したあとの中身が計画と合いません。控え（rom・sav・map）は残っています")
	}
	mapAfter, err := readMap()
	if err != nil {
		return fmt.Errorf("書き直したあとの地図を読めませんでした: %w", err)
	}
	if !bytes.Equal(mapAfter[:muppiWPage], newMap) {
		return errors.New("書き直したあとの地図が計画と合いません。控え（rom・sav・map）は残っています")
	}
	return nil
}

// ---- restore from a 控え (2026-12-19) ----
//
// リコ: 控えから戻す. A 控え set kept before a write (map/gbmem-
// YYYYMMDD-HHMMSS.gb + .map) is written back whole with rewriteAll:
// the flash and the map go back exactly as kept, with the store's own
// write record (no MUPPI stamp). The save is not touched. This also
// works on a cart left empty by a failed rewrite (Chibi 0.8.1 does
// not compare the parts that are erased).

// muppiLoadRestoreSet reads a 控え .gb (the whole 1 MiB flash with its
// menu) and its .map beside it. A kept menu block alone
// (gbmem-menu-*.gb, 128 KiB) is not enough to restore and is refused.
func muppiLoadRestoreSet(romPath string) (flash, mapData []byte, err error) {
	flash, err = os.ReadFile(romPath)
	if err != nil {
		return nil, nil, fmt.Errorf("控えを読めませんでした: %w", err)
	}
	if len(flash) != muppiWEnd || !isGBMemoryMenuDump(flash) {
		return nil, nil, errors.New("この控えは、メニューつきの GB メモリカートリッジ 1MB まるごとではありません（メニューだけの控えでは戻せません）")
	}
	mapPath := strings.TrimSuffix(romPath, filepath.Ext(romPath)) + ".map"
	mapData, err = os.ReadFile(mapPath)
	if err != nil {
		return nil, nil, fmt.Errorf("控えの地図（%s）を読めませんでした。地図がないと戻せません: %w", filepath.Base(mapPath), err)
	}
	if len(mapData) != muppiMapSize {
		return nil, nil, fmt.Errorf("控えの地図が256バイトではありません（%dバイト）", len(mapData))
	}
	if _, err := muppiListSlots(flash, mapData); err != nil {
		return nil, nil, fmt.Errorf("控えのメニューと地図が合いません: %w", err)
	}
	return flash, mapData, nil
}

// muppiExecuteRestore writes a 控え set back to the cart whole and
// reads it back. The map's first 128 bytes go back as kept.
func muppiExecuteRestore(call dumperCaller, p *dumperPlugin, sess dumperSession, host *dumperHost, flash, mapData []byte) error {
	if p == nil || !p.hasRewrite() || !p.hasRom() || !p.hasMap() {
		return errors.New("この吸い出し機は、まるごと書き直すことに対応していません（チビ 0.8.1 から）。何もしていません")
	}
	if len(flash) != muppiWEnd || len(mapData) != muppiMapSize {
		return errors.New("控えの大きさが合いません。何もしていません")
	}
	cart := dumperCartForSystem(nil, 0, "gb")
	written, err := call.rewriteAll(host, sess, cart, flash, mapData[:muppiWPage])
	if err != nil {
		return fmt.Errorf("控えから戻す途中で止まりました。控えはそのまま残っているので、もう一度試せます: %w", err)
	}
	if written != muppiWEnd {
		return fmt.Errorf("控えから戻す途中で止まりました（%d / %dバイト）。もう一度試せます", written, muppiWEnd)
	}
	after, err := dumperCallBuf(muppiWEnd, func(buf []byte) (int, error) { return call.dumpRom(host, sess, cart, buf) })
	if err != nil {
		return fmt.Errorf("戻したあとの読み直しに失敗しました: %w", err)
	}
	if !bytes.Equal(after, flash) {
		return errors.New("戻したあとの中身が控えと合いません。もう一度試せます")
	}
	mapAfter, err := dumperCallBuf(muppiMapSize, func(buf []byte) (int, error) { return call.dumpMap(host, sess, cart, buf) })
	if err != nil {
		return fmt.Errorf("戻したあとの地図を読めませんでした: %w", err)
	}
	if !bytes.Equal(mapAfter[:muppiWPage], mapData[:muppiWPage]) {
		return errors.New("戻したあとの地図が控えと合いません。もう一度試せます")
	}
	return nil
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
