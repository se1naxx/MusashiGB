// Muppi write opening (W1), 2026-12-18, リコ指示
// 「プニプニさんはMuppiの書き込みをするための間口をつくってね」.
//
// This is the host-side opening only: plan validation, precheck
// against the cart as read back, one writeFlash call, and a
// read-back verification. It does not by itself enable writing in
// the UI, and it never erases or retries: on any mismatch it stops
// and reports, leaving the cart as it is.
//
// Layers (etc_Plug-in include/muppi_write.h, Claude/Muse agreed):
//   - Muppi only plans. It never claims the cart is writable.
//   - The host validates the plan, checks backups and shows the
//     confirmation (UI layer, not in this file), then calls here.
//   - The dumper plugin and firmware re-check cart and range.
// W2 (map) / W3 (directory) flags are refused here: a future plan
// must never be silently treated as W1.

package main

import (
	"bytes"
	"errors"
	"fmt"
)

const (
	muppiWriteVersion = 1
	muppiWHasMap      = 0x01 // W2; refused by the W1 host
	muppiWHasDir      = 0x02 // W3; refused by the W1 host
	muppiWDelete      = 0x04 // delete/replace: erase the whole cart and write it again (rewriteAll)
	muppiWCustomMenu  = 0x08 // custom menu: whole new flash + map for a cart with no menu (rewriteAll)

	muppiWBlock = 0x20000  // 128 KiB
	muppiWPage  = 128      // flash page
	muppiWMin   = 0x60000  // first writable block (block 3)
	muppiWEnd   = 0x100000 // GB Memory flash size (1 MiB)
)

// muppiWritePlan is the Go side of MuppiWritePlan (W1 fields only).
type muppiWritePlan struct {
	version    uint32
	structSize uint32
	flags      uint32
	flashStart uint32
	flashLen   uint32
	data       []byte
	firstBlock uint32
	blockCount uint32
	title      string
	// W2+W3 (empty-slot registration): mapIndex == dirSlot, 1..7.
	mapIndex  uint32
	mapEntry  [3]byte
	dirSlot   uint32
	dirRecord []byte // 512 bytes
	// Custom menu (2026-12-19): the map's first 128 bytes, whole.
	// data is the whole 1 MiB flash (block 0 = MUPPI MENU).
	mapData []byte
}

// muppiPlanMinStructSize is the smallest MuppiWritePlan structSize
// the host accepts (through title). Larger is fine (append-only).
const muppiPlanMinStructSize = 48

// muppiPlanFlagsError says why a plan whose flags are not one whole
// agreed shape is refused (リコ 2026-12-19: 「地図やディレクトリを
// 含む計画は、まだ書けません」では何が足りないか分からない). The
// agreed shapes: 0 (W1 body), HAS_MAP|HAS_DIR (register), DELETE
// (delete), DELETE|HAS_MAP|HAS_DIR (replace), CUSTOM_MENU.
func muppiPlanFlagsError(flags uint32) error {
	switch flags {
	case muppiWHasMap:
		return errors.New("地図だけの計画は受け付けません。名前一覧とそろえてください（登録には地図と名前一覧の両方が要ります）")
	case muppiWHasDir:
		return errors.New("名前一覧だけの計画は受け付けません。地図とそろえてください（登録には地図と名前一覧の両方が要ります）")
	case muppiWHasMap | muppiWHasDir:
		return errors.New("地図と名前一覧の登録計画は、本体を書く計画とは別に送ってください")
	case muppiWDelete, muppiWDelete | muppiWHasMap | muppiWHasDir:
		return errors.New("消す・入れ替える計画は、本体を書く計画とは別に送ってください")
	case muppiWDelete | muppiWHasMap:
		return errors.New("消す計画に地図だけがついています。入れ替えなら名前一覧と新しいデータもそろえてください")
	case muppiWDelete | muppiWHasDir:
		return errors.New("消す計画に名前一覧だけがついています。入れ替えなら地図と新しいデータもそろえてください")
	case muppiWCustomMenu:
		return errors.New("自作のメニューの計画は、本体を書く計画とは別に送ってください")
	}
	if flags&muppiWCustomMenu != 0 {
		return fmt.Errorf("自作のメニューの印にほかの印が混ざっています（0x%X）。受け付けません", flags)
	}
	return fmt.Errorf("知らない計画の印です（0x%X）。受け付けません", flags)
}

// validateMuppiW1 checks the plan shape and W1 range. It mirrors
// muppi_write_check_w1 in etc_Plug-in; the plugin/firmware checks
// remain separate and are not replaced by this.
func validateMuppiW1(p *muppiWritePlan) error {
	if p == nil || p.version != muppiWriteVersion || p.structSize < muppiPlanMinStructSize {
		return errors.New("書き込み計画の形が合いません")
	}
	if p.flags != 0 {
		return muppiPlanFlagsError(p.flags)
	}
	if p.flashLen == 0 || len(p.data) != int(p.flashLen) {
		return errors.New("書き込み計画のデータの長さが合いません")
	}
	if p.flashStart%muppiWPage != 0 || p.flashLen%muppiWPage != 0 {
		return errors.New("書き込み先と長さは128バイトの倍数でなければなりません")
	}
	if p.flashStart < muppiWMin || p.flashStart >= muppiWEnd ||
		p.flashLen > muppiWEnd-p.flashStart {
		return errors.New("書き込み先が空きブロックの範囲の外です")
	}
	first := p.flashStart / muppiWBlock
	count := (p.flashStart%muppiWBlock + p.flashLen + muppiWBlock - 1) / muppiWBlock
	if p.firstBlock != first || p.blockCount != count {
		return errors.New("書き込み計画のブロック表示が番地と合いません")
	}
	return nil
}

// muppiPrecheck compares the plan with the flash image as read
// back, page by page. It returns same=true when every page already
// matches (nothing to write). A page that is neither erased (all
// FF) nor already equal is a conflict: the caller must not write.
func muppiPrecheck(flash []byte, p *muppiWritePlan) (same bool, conflictAt uint32, err error) {
	if len(flash) != muppiWEnd {
		return false, 0, fmt.Errorf("カートの読み戻しが1MBではありません（%dバイト）", len(flash))
	}
	same = true
	for off := uint32(0); off < p.flashLen; off += muppiWPage {
		cur := flash[p.flashStart+off : p.flashStart+off+muppiWPage]
		want := p.data[off : off+muppiWPage]
		if bytes.Equal(cur, want) {
			continue
		}
		same = false
		erased := true
		for _, b := range cur {
			if b != 0xFF {
				erased = false
				break
			}
		}
		if !erased {
			return false, p.flashStart + off, nil
		}
	}
	return same, 0, nil
}

// muppiWriteW1 runs one W1 write on an already-open session:
// read the whole flash, precheck, write once, read back and
// verify. Backup existence and user confirmation are the caller's
// job and must happen before this is called. On mismatch it stops
// without erasing or retrying.
func muppiWriteW1(call dumperCaller, p *dumperPlugin, sess dumperSession, host *dumperHost, plan *muppiWritePlan) error {
	return muppiWriteW1Checked(call, p, sess, host, plan, nil)
}

// muppiWriteW1Checked is muppiWriteW1 with the backup check: when
// expectFlash is non-nil (the 控え as kept in the map/ folder), the
// cart as read now must match it byte for byte, or nothing is
// written -- the cart may have been swapped since the backup.
func muppiWriteW1Checked(call dumperCaller, p *dumperPlugin, sess dumperSession, host *dumperHost, plan *muppiWritePlan, expectFlash []byte) error {
	if err := validateMuppiW1(plan); err != nil {
		return err
	}
	if p == nil || !p.hasFlash() || !p.hasRom() {
		return errors.New("この吸い出し機は書き込みに対応していません")
	}
	cart := dumperCartForSystem(nil, 0, "gb")
	readFlash := func() ([]byte, error) {
		return dumperCallBuf(muppiWEnd, func(buf []byte) (int, error) {
			return call.dumpRom(host, sess, cart, buf)
		})
	}
	before, err := readFlash()
	if err != nil {
		return fmt.Errorf("書く前の読み戻しに失敗したため、書き込みを開始しませんでした: %w", err)
	}
	if expectFlash != nil && !bytes.Equal(before, expectFlash) {
		return errors.New("カートの中身が控えと合いません（控えを取ったあとにカートが変わった可能性があります）。何も書いていません")
	}
	same, conflictAt, err := muppiPrecheck(before, plan)
	if err != nil {
		return err
	}
	if conflictAt != 0 {
		return fmt.Errorf("書き込み先（0x%X）に空いていない場所があるため、何も書きませんでした", conflictAt)
	}
	if same {
		return nil // already written; nothing to do
	}
	written, err := call.writeFlash(host, sess, cart, plan.flashStart, plan.data)
	if err != nil {
		return err
	}
	if written != int(plan.flashLen) {
		return fmt.Errorf("書き込みが途中で止まりました（%d / %dバイト）。消去や再試行はしていません", written, plan.flashLen)
	}
	after, err := readFlash()
	if err != nil {
		return fmt.Errorf("書き込み後の読み戻しに失敗しました。書けたか確認できていません: %w", err)
	}
	if !bytes.Equal(after[plan.flashStart:plan.flashStart+plan.flashLen], plan.data) {
		return errors.New("書き込み後の照合で不一致がありました。消去や再試行はしていません")
	}
	return nil
}

// ---- W2+W3: register an already-written game in an empty slot ----
//
// Verified virtually 2026-12-18 (Claude's PC-only test, repeated by
// Muse on a copy): adding one directory record (name list) makes
// the menu list the game and drops the free-block display by one.
// Both the directory slot and the map entry for the new title are
// all-FF, so flash programming (which only clears bits) can fill
// them without any erase. This driver therefore accepts ONLY the
// empty-only form:
//   - directory slot and map entry must both be all-FF (or already
//     exactly the planned bytes, for a resumed run);
//   - every changed byte only clears bits (new &^ old == 0);
//   - nothing else in flash or map may differ after the write.
// Order: directory record first, then the map entry. If the map
// step fails, the menu shows a game that does not boot yet, and
// re-running the same plan completes it (the directory step is
// then already-same and is skipped). No erase, no retry of a
// mismatched write: stop and report, as in W1.
// The directory record lives in block 0, below the W1 writeFlash
// floor, so the dumper plugin/firmware must explicitly allow this
// one 512-byte empty slot; if it refuses, nothing is written and
// the error says so. Real-cartridge use is リコ's decision.

const (
	muppiDirBase   = 0x1C000 // directory slot n at +0x200*n
	muppiDirSlotSz = 0x200
	muppiMapSize   = 256 // dumpMap size; entries are in the first 128
)

// validateMuppiW2W3 checks the combined empty-slot plan shape and
// that directory record, map entry and confirmation fields agree.
func validateMuppiW2W3(p *muppiWritePlan) error {
	if p == nil || p.version != muppiWriteVersion || p.structSize < 72 {
		return errors.New("書き込み計画の形が合いません")
	}
	if p.flags != muppiWHasMap|muppiWHasDir {
		return errors.New("地図と名前一覧の両方を含む計画でなければ書けません")
	}
	if p.flashLen != 0 || len(p.data) != 0 {
		return errors.New("本体も書く計画は、登録だけの書き込みでは受け付けません")
	}
	if p.mapIndex < 1 || p.mapIndex > 7 || p.dirSlot != p.mapIndex {
		return errors.New("地図の項目と名前一覧の欄の番号が合いません")
	}
	if len(p.dirRecord) != muppiDirSlotSz {
		return errors.New("名前一覧の欄の大きさが合いません")
	}
	if p.title == "" {
		return errors.New("書き込み計画に名前がありません")
	}
	// Map entry: start block and block count must match the
	// confirmation fields and the directory record head.
	start32k := uint32(p.mapEntry[1] & 0x7F)
	if start32k%4 != 0 {
		return errors.New("地図の項目の場所がブロックの境目に合っていません")
	}
	first := start32k / 4
	size32k := uint32(1) << ((p.mapEntry[0] >> 2) & 7)
	count := (size32k + 3) / 4
	if first < 1 || first+count > 8 || p.firstBlock != first || p.blockCount != count {
		return errors.New("書き込み計画のブロック表示が地図の項目と合いません")
	}
	rec := p.dirRecord
	if uint32(rec[0]) != p.dirSlot || uint32(rec[1]) != first || uint32(rec[3]) != count {
		return errors.New("名前一覧の欄が地図の項目と合いません")
	}
	return nil
}

// emptyOrSame reports whether cur is all-FF (writable without
// erase) or already exactly want (resumed run). Anything else is
// a conflict: never overwrite a used slot/entry.
func emptyOrSame(cur, want []byte) (same bool, ok bool) {
	if bytes.Equal(cur, want) {
		return true, true
	}
	for _, b := range cur {
		if b != 0xFF {
			return false, false
		}
	}
	// Bit-clear only is automatic from all-FF, but check anyway so
	// the invariant is stated, not assumed.
	for i := range want {
		if want[i]&^cur[i] != 0 {
			return false, false
		}
	}
	return false, true
}

// muppiWriteW2W3 runs one empty-slot registration on an open
// session: read flash and map, check both slots empty, write the
// directory record, then the map (old map with only the one entry
// filled), then read both back and verify nothing else changed.
// Backup existence and user confirmation are the caller's job.
func muppiWriteW2W3(call dumperCaller, p *dumperPlugin, sess dumperSession, host *dumperHost, plan *muppiWritePlan) error {
	return muppiWriteW2W3Checked(call, p, sess, host, plan, nil, nil)
}

// muppiWriteW2W3Checked is muppiWriteW2W3 with the backup check:
// non-nil expectFlash/expectMap (the 控え) must match the cart as
// read now, byte for byte, or nothing is written.
func muppiWriteW2W3Checked(call dumperCaller, p *dumperPlugin, sess dumperSession, host *dumperHost, plan *muppiWritePlan, expectFlash, expectMap []byte) error {
	if err := validateMuppiW2W3(plan); err != nil {
		return err
	}
	if p == nil || !p.hasFlash() || !p.hasRom() || !p.hasMap() || !p.hasMapW() {
		return errors.New("この吸い出し機は、地図と名前一覧への登録に対応していません")
	}
	cart := dumperCartForSystem(nil, 0, "gb")
	readFlash := func() ([]byte, error) {
		return dumperCallBuf(muppiWEnd, func(buf []byte) (int, error) {
			return call.dumpRom(host, sess, cart, buf)
		})
	}
	readMap := func() ([]byte, error) {
		return dumperCallBuf(muppiMapSize, func(buf []byte) (int, error) {
			return call.dumpMap(host, sess, cart, buf)
		})
	}
	flash, err := readFlash()
	if err != nil {
		return fmt.Errorf("書く前の読み戻しに失敗したため、書き込みを開始しませんでした: %w", err)
	}
	if len(flash) != muppiWEnd {
		return fmt.Errorf("カートの読み戻しが1MBではありません（%dバイト）", len(flash))
	}
	mapBefore, err := readMap()
	if err != nil {
		return fmt.Errorf("地図を読めなかったため、何も書いていません: %w", err)
	}
	if len(mapBefore) != muppiMapSize {
		return fmt.Errorf("地図の読み戻しが256バイトではありません（%dバイト）", len(mapBefore))
	}
	if expectFlash != nil && !bytes.Equal(flash, expectFlash) {
		return errors.New("カートの中身が控えと合いません（控えを取ったあとにカートが変わった可能性があります）。何も書いていません")
	}
	if expectMap != nil && !bytes.Equal(mapBefore, expectMap) {
		return errors.New("地図が控えと合いません（控えを取ったあとにカートが変わった可能性があります）。何も書いていません")
	}
	dirOff := int(muppiDirBase + muppiDirSlotSz*plan.dirSlot)
	dirSame, dirOK := emptyOrSame(flash[dirOff:dirOff+muppiDirSlotSz], plan.dirRecord)
	if !dirOK {
		return errors.New("名前一覧の欄が空いていないため、何も書いていません")
	}
	entryOff := int(plan.mapIndex * 3)
	mapSame, mapOK := emptyOrSame(mapBefore[entryOff:entryOff+3], plan.mapEntry[:])
	if !mapOK {
		return errors.New("地図の項目が空いていないため、何も書いていません")
	}
	if dirSame && mapSame {
		return nil // already registered; nothing to do
	}
	if !dirSame {
		written, err := call.writeFlash(host, sess, cart, uint32(dirOff), plan.dirRecord)
		if err != nil {
			return fmt.Errorf("名前一覧の欄を書けませんでした（吸い出し機がブロック0への書き込みを断った可能性があります）。地図はまだ書いていません: %w", err)
		}
		if written != muppiDirSlotSz {
			return fmt.Errorf("名前一覧の書き込みが途中で止まりました（%d / %dバイト）。消去や再試行はしていません", written, muppiDirSlotSz)
		}
	}
	if !mapSame {
		// The dumper's writeMap takes the map's first 128 bytes (one
		// flash page: the 8 entries and the write record); the read
		// gives 256. Chibi refuses any other size.
		newMap := append([]byte(nil), mapBefore[:muppiWPage]...)
		copy(newMap[entryOff:entryOff+3], plan.mapEntry[:])
		written, err := call.writeMap(host, sess, cart, newMap)
		if err != nil {
			return fmt.Errorf("地図の項目を書けませんでした。名前一覧は書いてあるので、同じ計画でもう一度実行すれば続きから登録できます: %w", err)
		}
		if written != muppiWPage {
			return fmt.Errorf("地図の書き込みが途中で止まりました（%d / %dバイト）。消去や再試行はしていません", written, muppiWPage)
		}
	}
	// Read back: planned bytes present, and nothing else changed.
	after, err := readFlash()
	if err != nil {
		return fmt.Errorf("書き込み後の読み戻しに失敗しました。書けたか確認できていません: %w", err)
	}
	if !bytes.Equal(after[dirOff:dirOff+muppiDirSlotSz], plan.dirRecord) {
		return errors.New("書き込み後の照合で名前一覧が合いませんでした。消去や再試行はしていません")
	}
	for i := range flash {
		if i >= dirOff && i < dirOff+muppiDirSlotSz {
			continue
		}
		if after[i] != flash[i] {
			return errors.New("書き込み後の照合で、名前一覧の欄の外が変わっていました。消去や再試行はしていません")
		}
	}
	mapAfter, err := readMap()
	if err != nil {
		return fmt.Errorf("地図の読み戻しに失敗しました。書けたか確認できていません: %w", err)
	}
	if !bytes.Equal(mapAfter[entryOff:entryOff+3], plan.mapEntry[:]) {
		return errors.New("書き込み後の照合で地図の項目が合いませんでした。消去や再試行はしていません")
	}
	for i := range mapBefore {
		if i >= entryOff && i < entryOff+3 {
			continue
		}
		if mapAfter[i] != mapBefore[i] {
			return errors.New("書き込み後の照合で、地図の項目の外が変わっていました。消去や再試行はしていません")
		}
	}
	return nil
}
