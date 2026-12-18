// Muppi custom menu, host side (2026-12-19, リコ「進めていい」).
//
// A GB Memory cartridge with no menu (a single game over all 8
// blocks, say) cannot take the W1/W2 writes: there is no directory
// to register a game in. Muppi builds a whole new flash image
// instead -- block 0 is Muppi's own menu (MUPPI MENU, MBC5 128 KiB,
// in the host's language), the games follow from block 1, and the
// map's entry 0 is A8 00 00 -- and the host writes it with the
// dumper's rewriteAll, the same erase-whole/write-whole path as
// delete/replace (muppiExecuteRewrite: 控え first, re-read and
// refuse on any change, stamp the map, verify after).
//
// The menu ROM in Muppi has a zero logo area ($0104-$0133); Muppi
// copies the logo from the cartridge being written, and this side
// checks that the copy matches the 控え byte for byte (Chibi's
// rewriteAll checks it again against the cart before erasing).
// Games on the custom menu carry no "(M)" mark in their names: the
// custom menu itself is the mark. The directory record (MUPPI001)
// and the map's write stamp stay as they are.
//
// Refusals, all before anything is erased: a cart that already has
// the store menu (never overwritten) or the custom menu (the normal
// writes apply there), a map that cannot be read (reading the map
// is also the proof that this is a GB Memory cartridge), and any
// disagreement between the directory, the map and the game headers
// in the image Muppi built.

package main

import (
	"bytes"
	"errors"
	"fmt"
)

// Menu kinds by block-0 title. The title alone decides refusal: a
// cart calling itself NP M-MENU is never overwritten with the
// custom menu, whatever its other header bytes say.
const (
	muppiMenuNone   = 0
	muppiMenuStore  = 1
	muppiMenuCustom = 2
)

func muppiMenuKind(flash []byte) int {
	if len(flash) != muppiWEnd {
		return muppiMenuNone
	}
	title := flash[0x134:0x143]
	switch {
	case bytes.HasPrefix(title, []byte("NP M-MENU")):
		return muppiMenuStore
	case bytes.HasPrefix(title, []byte("MUPPI MENU")):
		return muppiMenuCustom
	}
	return muppiMenuNone
}

// muppiEntrySaveCode is the map entry's save code (3 bits) and the
// number of 8 KiB frames it takes.
func muppiEntrySaveCode(e []byte) (code, units int) {
	code = int(e[0]&3)<<1 | int(e[1]>>7)
	switch code {
	case 1, 2:
		units = 1
	case 3:
		units = 4
	}
	return code, units
}

// muppiExpectedSaveCode mirrors muppi_save_code in etc_Plug-in:
// the save code a game header (type, RAM size code) must carry in
// its map entry, or -1 when Muppi cannot build an entry for it
// (timer, rumble and other types, 64/128 KiB saves).
func muppiExpectedSaveCode(cartType, ramCode byte) int {
	switch cartType {
	case 0x00, 0x01, 0x11, 0x19: // no RAM in the type
		return 0
	case 0x05, 0x06: // MBC2
		return 1
	case 0x02, 0x03, 0x12, 0x13, 0x1A, 0x1B:
		switch ramCode {
		case 0:
			return 0
		case 1, 2:
			return 2
		case 3:
			return 3
		}
	}
	return -1
}

// muppiEntryMapper is the map entry's mapper code for a header type,
// or -1 when Muppi cannot build an entry for it.
func muppiEntryMapper(cartType byte) int {
	switch cartType {
	case 0x00:
		return 0
	case 0x01, 0x02, 0x03:
		return 1
	case 0x05, 0x06:
		return 2
	case 0x11, 0x12, 0x13:
		return 3
	case 0x19, 0x1A, 0x1B:
		return 5
	}
	return -1
}

// muppiCustomMenuPlanFor validates a MUPPI_W_CUSTOM_MENU submit
// against the 控え images and turns it into a rewrite plan. what is
// a one-line description for the confirmation.
func muppiCustomMenuPlanFor(sub *muppiWritePlan, flash, sav, mapData []byte) (plan *muppiDeletePlan, what string, err error) {
	if sub == nil || sub.version != muppiWriteVersion || sub.structSize < 88 || sub.flags != muppiWCustomMenu {
		return nil, "", errors.New("自作のメニューの計画の形が合いません。受け付けません")
	}
	if sub.flashStart != 0 || sub.flashLen != muppiWEnd || len(sub.data) != muppiWEnd ||
		sub.firstBlock != 0 || sub.blockCount != 8 || sub.title == "" ||
		sub.mapIndex != 0 || sub.mapEntry != [3]byte{0xA8, 0x00, 0x00} || sub.dirSlot != 0 ||
		len(sub.mapData) != muppiWPage {
		return nil, "", errors.New("自作のメニューの計画（フラッシュ全部と地図）がそろっていません。受け付けません")
	}
	if len(flash) != muppiWEnd || len(sav) != gbMemorySaveSize || len(mapData) != muppiMapSize {
		return nil, "", errors.New("控えの大きさが合いません。何も消していません")
	}
	switch muppiMenuKind(flash) {
	case muppiMenuStore:
		return nil, "", errors.New("元のメニューがあるカートには、自作のメニューを書きません。何も消していません")
	case muppiMenuCustom:
		return nil, "", errors.New("自作のメニューがもうあるカートです。ふつうの書き込み・消す・入れ替えるを使ってください。何も消していません")
	}
	if err := validateGBHeader(flash); err != nil {
		return nil, "", fmt.Errorf("今のカートのヘッダーが読めないため、自作のメニューを書きません。何も消していません: %v", err)
	}
	if mapData[0x7F] != 0x00 {
		return nil, "", errors.New("今の地図の形がおかしいため、自作のメニューを書きません。何も消していません")
	}

	img := sub.data
	if muppiMenuKind(img) != muppiMenuCustom || img[0x147] != 0x19 || img[0x148] != 0x02 || img[0x149] != 0x00 {
		return nil, "", errors.New("書く中身のブロック 0 が、自作のメニュー（MUPPI MENU、MBC5 128 KB）ではありません。受け付けません")
	}
	if err := validateGBHeader(img); err != nil {
		return nil, "", fmt.Errorf("書く中身のメニューのヘッダーが正しくありません。受け付けません: %v", err)
	}
	if !bytes.Equal(img[0x104:0x134], flash[0x104:0x134]) {
		return nil, "", errors.New("書く中身のロゴが、今のカートから写したものと合いません。受け付けません")
	}
	newMap := append([]byte(nil), sub.mapData...)
	newMap = append(newMap, mapData[muppiWPage:]...)
	if newMap[0] != 0xA8 || newMap[1] != 0x00 || newMap[2] != 0x00 {
		return nil, "", errors.New("地図の項目 0 が A8 00 00 ではありません。受け付けません")
	}
	if !bytes.Equal(newMap[24:muppiWPage], mapData[24:muppiWPage]) {
		return nil, "", errors.New("地図の項目の外（0x18〜0x7F、0x6E〜含む）が今の地図と違います。受け付けません")
	}

	slots, err := muppiListSlots(img, newMap)
	if err != nil {
		return nil, "", err
	}
	if len(slots) == 0 {
		return nil, "", errors.New("ゲームが 1 本も入っていない計画です。受け付けません")
	}
	usedBlock := [8]bool{true}
	usedSave := [16]bool{}
	for i, s := range slots {
		if s.slot != i+1 {
			return nil, "", fmt.Errorf("欄 %d が空いています（欄は 1 から順に使ってください）。受け付けません", i+1)
		}
		for b := s.firstBlock; b < s.firstBlock+s.blockCount; b++ {
			if usedBlock[b] {
				return nil, "", fmt.Errorf("欄 %d の場所が、ほかのゲームと重なっています。受け付けません", s.slot)
			}
			usedBlock[b] = true
		}
		entry := newMap[s.slot*3 : s.slot*3+3]
		rec := img[muppiDirBase+muppiDirSlotSz*uint32(s.slot):]
		game := img[s.firstBlock*muppiWBlock:]
		if err := validateGBHeader(game); err != nil {
			return nil, "", fmt.Errorf("欄 %d のゲームのヘッダーが正しくありません。受け付けません: %v", s.slot, err)
		}
		mapper := int(entry[0] >> 5)
		sizeCode := int(entry[0]>>2) & 7
		if mapper != muppiEntryMapper(game[0x147]) || sizeCode > 5 {
			return nil, "", fmt.Errorf("欄 %d の地図の項目が、ゲームの種類と合いません。受け付けません", s.slot)
		}
		if game[0x148] > 5 || int(game[0x148]) > sizeCode {
			return nil, "", fmt.Errorf("欄 %d の地図の項目の大きさが、ゲームのヘッダーより小さいです。受け付けません", s.slot)
		}
		code, units := muppiEntrySaveCode(entry)
		if code != muppiExpectedSaveCode(game[0x147], game[0x149]) {
			return nil, "", fmt.Errorf("欄 %d の地図の項目のセーブが、ゲームのヘッダーと合いません。受け付けません", s.slot)
		}
		ramOff := int(entry[2]) / 4
		if entry[2]&3 != 0 || ramOff+units > 16 || (units == 4 && ramOff%4 != 0) || (units == 0 && entry[2] != 0) {
			return nil, "", fmt.Errorf("欄 %d のセーブの場所が範囲の外です。受け付けません", s.slot)
		}
		for u := 0; u < units; u++ {
			if usedSave[ramOff+u] {
				return nil, "", fmt.Errorf("欄 %d のセーブが、ほかのゲームと重なっています。受け付けません", s.slot)
			}
			usedSave[ramOff+u] = true
		}
		// The directory record must agree with the entry: save frame
		// and save size in 128-byte units (0, 4, 64, 256).
		kSize := []int{0, 4, 64, 256}[code]
		wantOff := 0
		if units > 0 {
			wantOff = ramOff
		}
		if int(rec[2]) != wantOff || int(rec[5])|int(rec[6])<<8 != kSize {
			return nil, "", fmt.Errorf("欄 %d の名前一覧のセーブが、地図の項目と合いません。受け付けません", s.slot)
		}
	}

	plan = &muppiDeletePlan{
		slot:     0,
		newFlash: append([]byte(nil), img...),
		newSav:   append([]byte(nil), sav...),
		newMap:   newMap,
		eraseMap: true,
	}
	plan.eraseSectors = muppiEraseSectors(flash, plan.newFlash)
	what = fmt.Sprintf("自作のメニュー（Muppi メニュー）とゲーム %d 本を書く（今の「%s」は消えます）", len(slots), gbTitle(flash))
	return plan, what, nil
}
