// Muppi W1 write, host side of the "start" (2026-12-18, Rico: Claude
// builds the host part, Muse the Muppi part). Platform-independent
// steps so they are testable on Linux; the window and the session
// wiring are in muppi_flash_windows.go.
//
// Two sessions, with the user's confirmation between them:
//  1. prepare: read the whole GB Memory flash (1 MiB) and the hidden
//     map, write both to backups/ (the "控え"), find free blocks for
//     the chosen ROM, and build a W1 plan. Nothing is written to the
//     cart.
//  2. write: muppiWriteW1 (muppi_write.go) — read again, precheck,
//     one writeFlash, read back and verify. No erase, no retry.
// Only W1: the map is not written, so the new game is on the cart but
// does not appear in the menu yet (W2 is a separate decision).

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// muppiMaxROM is the largest ROM W1 can place: blocks 3-7 (5 x 128 KiB).
const muppiMaxROM = muppiWEnd - muppiWMin

// muppiCheckSourceROM checks the ROM chosen for writing: a valid Game
// Boy header and a size that fits in the free blocks.
func muppiCheckSourceROM(rom []byte) error {
	if err := validateGBHeader(rom); err != nil {
		return fmt.Errorf("書き込む ROM が正しくありません。%v", err)
	}
	if len(rom) > muppiMaxROM {
		return fmt.Errorf("書き込む ROM が大きすぎます（%d バイト。空きブロックに入るのは %d バイトまで）", len(rom), muppiMaxROM)
	}
	return nil
}

// muppiBlocksFor is the number of 128 KiB blocks a ROM of n bytes uses.
func muppiBlocksFor(n int) uint32 { return uint32((n + muppiWBlock - 1) / muppiWBlock) }

// muppiFindFree returns the start of the first run of whole free
// blocks (all FF) from block 3 that can hold n bytes.
func muppiFindFree(flash []byte, n int) (uint32, bool) {
	if len(flash) != muppiWEnd || n <= 0 {
		return 0, false
	}
	need := muppiBlocksFor(n)
	for b := uint32(muppiWMin / muppiWBlock); b+need <= muppiWEnd/muppiWBlock; b++ {
		free := true
		for _, v := range flash[b*muppiWBlock : (b+need)*muppiWBlock] {
			if v != 0xFF {
				free = false
				break
			}
		}
		if free {
			return b * muppiWBlock, true
		}
	}
	return 0, false
}

// muppiBuildPlan makes a W1 plan for rom at start. The data is padded
// with FF to a multiple of 128 bytes (FF leaves erased flash as it is).
func muppiBuildPlan(rom []byte, start uint32, title string) *muppiWritePlan {
	data := append([]byte(nil), rom...)
	for len(data)%muppiWPage != 0 {
		data = append(data, 0xFF)
	}
	return &muppiWritePlan{
		version:    muppiWriteVersion,
		structSize: muppiPlanMinStructSize,
		flashStart: start,
		flashLen:   uint32(len(data)),
		data:       data,
		firstBlock: start / muppiWBlock,
		blockCount: (start%muppiWBlock + uint32(len(data)) + muppiWBlock - 1) / muppiWBlock,
		title:      title,
	}
}

// muppiPrepared is the result of the prepare session, handed to the
// main thread for the confirmation.
type muppiPrepared struct {
	plan       *muppiWritePlan
	backupROM  string // backups/gbmem-YYYYMMDD-HHMMSS.gb (the whole flash)
	backupMap  string // .map (256 bytes), "" when the dumper cannot read the map
	sourcePath string
}

// muppiReadAndKeep reads the whole flash and the map on an open
// session and writes both to backupDir (the 控え). It checks that the
// cart reads as a GB Memory cartridge with its menu. Nothing is
// written to the cart.
func muppiReadAndKeep(call dumperCaller, p *dumperPlugin, sess dumperSession, host *dumperHost, backupDir string, now time.Time) ([]byte, *muppiPrepared, error) {
	if p == nil || !p.hasFlash() || !p.hasRom() {
		return nil, nil, errors.New("この吸い出し機は書き込みに対応していません")
	}
	cart := dumperCartForSystem(nil, 0, "gb")
	flash, err := dumperCallBuf(muppiWEnd, func(buf []byte) (int, error) {
		return call.dumpRom(host, sess, cart, buf)
	})
	if err != nil {
		return nil, nil, fmt.Errorf("カートを読めなかったため、書き込みの準備をやめました: %w", err)
	}
	if !isGBMemoryMenuDump(flash) {
		return nil, nil, errors.New("挿さっているカートが、メニューつきの GB メモリカートリッジとして読めませんでした。何も書いていません")
	}
	var mapData []byte
	if p.hasMap() {
		mapData, err = dumperCallBuf(256, func(buf []byte) (int, error) {
			return call.dumpMap(host, sess, cart, buf)
		})
		if err != nil {
			return nil, nil, fmt.Errorf("地図を読めなかったため、書き込みの準備をやめました: %w", err)
		}
	}
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		return nil, nil, fmt.Errorf("控えのフォルダを作れませんでした: %w", err)
	}
	base := filepath.Join(backupDir, "gbmem-"+now.Format("20060102-150405"))
	out := &muppiPrepared{backupROM: base + ".gb"}
	if err := os.WriteFile(out.backupROM, flash, 0o644); err != nil {
		return nil, nil, fmt.Errorf("控え（カートの中身）を保存できませんでした: %w", err)
	}
	if mapData != nil {
		out.backupMap = base + ".map"
		if err := os.WriteFile(out.backupMap, mapData, 0o644); err != nil {
			return nil, nil, fmt.Errorf("控え（地図）を保存できませんでした: %w", err)
		}
	}
	return flash, out, nil
}

// muppiPrepare runs on an open session: read the whole flash and the
// map, keep them in backupDir, and plan rom into the first free
// blocks. It never writes to the cart.
func muppiPrepare(call dumperCaller, p *dumperPlugin, sess dumperSession, host *dumperHost, rom []byte, sourcePath, backupDir string, now time.Time) (*muppiPrepared, error) {
	if err := muppiCheckSourceROM(rom); err != nil {
		return nil, err
	}
	flash, out, err := muppiReadAndKeep(call, p, sess, host, backupDir, now)
	if err != nil {
		return nil, err
	}
	out.sourcePath = sourcePath
	start, ok := muppiFindFree(flash, len(rom))
	if !ok {
		return nil, fmt.Errorf("この ROM（%d ブロック分）が入る空きブロックがありません。何も書いていません", muppiBlocksFor(len(rom)))
	}
	out.plan = muppiBuildPlan(rom, start, gbTitle(rom))
	if err := validateMuppiW1(out.plan); err != nil {
		return nil, err
	}
	if _, conflict, err := muppiPrecheck(flash, out.plan); err != nil || conflict != 0 {
		return nil, errors.New("書き込み先が空いていませんでした。何も書いていません")
	}
	return out, nil
}

// muppiPrepareForPlan is the same preparation for a plan that Muppi
// made (submit): keep the backups, then check the plan against the
// cart as read now. same=true when the plan is already on the cart.
func muppiPrepareForPlan(call dumperCaller, p *dumperPlugin, sess dumperSession, host *dumperHost, plan *muppiWritePlan, backupDir string, now time.Time) (*muppiPrepared, bool, error) {
	if err := validateMuppiW1(plan); err != nil {
		return nil, false, err
	}
	flash, out, err := muppiReadAndKeep(call, p, sess, host, backupDir, now)
	if err != nil {
		return nil, false, err
	}
	out.plan = plan
	same, conflict, err := muppiPrecheck(flash, plan)
	if err != nil {
		return nil, false, err
	}
	if conflict != 0 {
		return nil, false, fmt.Errorf("書き込み先（0x%X）に空いていない場所があるため、何も書いていません", conflict)
	}
	return out, same, nil
}

// isMuppiDLLName reports whether a DLL in plugins is Muppi (a tool,
// not an emulation core): loadPlugins skips it and loadMuppiTool
// loads it, so it is no longer listed as "not a plugin API v1".
func isMuppiDLLName(name string) bool { return strings.EqualFold(name, "muppi.dll") }
