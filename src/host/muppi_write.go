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
}

// muppiPlanMinStructSize is the smallest MuppiWritePlan structSize
// the host accepts (through title). Larger is fine (append-only).
const muppiPlanMinStructSize = 48

// validateMuppiW1 checks the plan shape and W1 range. It mirrors
// muppi_write_check_w1 in etc_Plug-in; the plugin/firmware checks
// remain separate and are not replaced by this.
func validateMuppiW1(p *muppiWritePlan) error {
	if p == nil || p.version != muppiWriteVersion || p.structSize < muppiPlanMinStructSize {
		return errors.New("書き込み計画の形が合いません")
	}
	if p.flags != 0 {
		return errors.New("地図やディレクトリを含む計画は、まだ書けません")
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
