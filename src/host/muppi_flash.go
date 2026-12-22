// Muppi W1 write, host side of the "start" (2026-12-18, Rico: Claude
// builds the host part, Muse the Muppi part). Platform-independent
// steps so they are testable on Linux; the window and the session
// wiring are in muppi_flash_windows.go.
//
// Two sessions, with the user's confirmation between them:
//  1. prepare: read the whole GB Memory flash (1 MiB), the whole
//     SRAM (128 KiB) and the hidden map, write all three to the
//     map/ folder (the "控え" 3点セット, リコ 2026-12-18: rom・sav・
//     map together, so a rollback cannot leave the menu, the games
//     and the saves out of step), find free blocks for
//     the chosen ROM, and build a W1 plan. Nothing is written to the
//     cart.
//  2. write: muppiWriteW1 (muppi_write.go) — read again, precheck,
//     one writeFlash, read back and verify. No erase, no retry.
// Only W1: the map is not written, so the new game is on the cart but
// does not appear in the menu yet (W2 is a separate decision).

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
	backupROM  string // map/gbmem-YYYYMMDD-HHMMSS.gb (the whole flash)
	backupSav  string // same base + .sav (the whole SRAM, 128 KiB)
	backupMap  string // same base + .map (256 bytes), "" when the dumper cannot read the map
	sourcePath string
}

// muppiBackupDir is where the pre-write backup (控え) lives: a map/
// folder next to the exe. The .gb, .sav and .map share a base name there,
// so opening the backup ROM in MusashiGB finds its .map beside it
// (applyCartMapFile) and the menu boots as it did on the cart.
func muppiBackupDir(exeDir string) string { return filepath.Join(exeDir, "map") }

// muppiFreshBase picks a timestamped base name in dir whose files
// (base+each ext) do not exist yet, never overwriting an earlier
// backup: two preparations in the same second get -2, -3, ...
// Tries suffixes up to -100, then reports failure (the caller
// words the error). Shared by the 控え set and the kept menu
// (dedup trial 2026-12-21).
func muppiFreshBase(dir, prefix string, exts []string, now time.Time) (string, bool) {
	for i := 1; ; i++ {
		name := prefix + now.Format("20060102-150405")
		if i > 1 {
			name += fmt.Sprintf("-%d", i)
		}
		cand := filepath.Join(dir, name)
		free := true
		for _, ext := range exts {
			if _, err := os.Stat(cand + ext); !os.IsNotExist(err) {
				free = false
				break
			}
		}
		if free {
			return cand, true
		}
		if i > 99 {
			return "", false
		}
	}
}

// muppiWriteBackupFile writes data to path and reads it back,
// byte for byte. The write goes to a temp file in the same folder,
// is synced, then renamed, so a crash mid-write never leaves a
// truncated file under the backup name. path must not exist yet:
// an earlier backup is never overwritten.
func muppiWriteBackupFile(path string, data []byte) error {
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("控えのファイルがもうあります: %s", path)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".gbmem-backup-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	got, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(got, data) {
		return fmt.Errorf("控えを読み直したら中身が合いませんでした: %s", path)
	}
	return nil
}

// muppiLoadBackup reads a kept backup back from disk, for the
// write-time check that the cart still matches it exactly. A
// missing or wrong-size backup is an error: the write must not
// start without a usable 控え.
func muppiLoadBackup(prep *muppiPrepared) (flash, mapData []byte, err error) {
	if prep == nil || prep.backupROM == "" {
		return nil, nil, errors.New("控えがありません。書き込みを開始しませんでした")
	}
	flash, err = os.ReadFile(prep.backupROM)
	if err != nil {
		return nil, nil, fmt.Errorf("控え（カートの中身）を読めませんでした。書き込みを開始しませんでした: %w", err)
	}
	if len(flash) != muppiWEnd {
		return nil, nil, fmt.Errorf("控え（カートの中身）が1MBではありません（%dバイト）。書き込みを開始しませんでした", len(flash))
	}
	if prep.backupSav == "" {
		return nil, nil, errors.New("控え（セーブ）がありません。書き込みを開始しませんでした")
	}
	sav, err := os.ReadFile(prep.backupSav)
	if err != nil {
		return nil, nil, fmt.Errorf("控え（セーブ）を読めませんでした。書き込みを開始しませんでした: %w", err)
	}
	if len(sav) != gbMemorySaveSize {
		return nil, nil, fmt.Errorf("控え（セーブ）が128KBではありません（%dバイト）。書き込みを開始しませんでした", len(sav))
	}
	if prep.backupMap != "" {
		mapData, err = os.ReadFile(prep.backupMap)
		if err != nil {
			return nil, nil, fmt.Errorf("控え（地図）を読めませんでした。書き込みを開始しませんでした: %w", err)
		}
		if len(mapData) != muppiMapSize {
			return nil, nil, fmt.Errorf("控え（地図）が256バイトではありません（%dバイト）。書き込みを開始しませんでした", len(mapData))
		}
	}
	return flash, mapData, nil
}

// muppiReadAndKeep reads the whole flash and the map on an open
// session and writes both to backupDir (the 控え). It checks that the
// cart reads as a GB Memory cartridge with its menu. Nothing is
// written to the cart.
func muppiReadAndKeep(call dumperCaller, p *dumperPlugin, sess dumperSession, host *dumperHost, backupDir string, now time.Time) ([]byte, *muppiPrepared, error) {
	return muppiReadAndKeepMode(call, p, sess, host, backupDir, now, false)
}

// muppiReadAndKeepNoMenu is muppiReadAndKeep for the custom-menu
// write: the cart has no menu (a single game over all 8 blocks,
// say), so the menu check is replaced by a header check, and the
// map must be readable -- reading it is the proof that this really
// is a GB Memory cartridge, and its tail (0x6E-) is preserved.
func muppiReadAndKeepNoMenu(call dumperCaller, p *dumperPlugin, sess dumperSession, host *dumperHost, backupDir string, now time.Time) ([]byte, *muppiPrepared, error) {
	return muppiReadAndKeepMode(call, p, sess, host, backupDir, now, true)
}

func muppiReadAndKeepMode(call dumperCaller, p *dumperPlugin, sess dumperSession, host *dumperHost, backupDir string, now time.Time, allowNoMenu bool) ([]byte, *muppiPrepared, error) {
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
	if allowNoMenu {
		if muppiMenuKind(flash) != muppiMenuNone {
			return nil, nil, errors.New("挿さっているカートには、もうメニューがあります。自作のメニューは書きません。何も書いていません")
		}
		if err := validateGBHeader(flash); err != nil {
			return nil, nil, fmt.Errorf("挿さっているカートのヘッダーが読めませんでした。何も書いていません: %v", err)
		}
		if !p.hasMap() {
			return nil, nil, errors.New("この吸い出し機は地図を読めないため、GB メモリカートリッジかどうか確かめられません。何も書いていません")
		}
	} else if !isGBMemoryMenuDump(flash) {
		return nil, nil, errors.New("挿さっているカートが、メニューつきの GB メモリカートリッジとして読めませんでした。何も書いていません")
	}
	// The SRAM is part of the 控え 3点セット: without it a rollback
	// could restore the menu and games but not the saves, so a cart
	// whose save cannot be read stops the preparation here.
	if !p.hasSave() {
		return nil, nil, errors.New("この吸い出し機はセーブデータを読めないため、控え（rom・sav・mapの3点セット）を取れません。何も書いていません")
	}
	saveCart := dumperCartForSystem(flash, gbMemorySaveSize, "gb")
	sav, err := dumperCallBuf(gbMemorySaveSize, func(buf []byte) (int, error) {
		return call.dumpSave(host, sess, saveCart, buf)
	})
	if err != nil {
		return nil, nil, fmt.Errorf("セーブデータを読めなかったため、書き込みの準備をやめました: %w", err)
	}
	if len(sav) != gbMemorySaveSize {
		return nil, nil, fmt.Errorf("セーブデータの読み戻しが128KBではありません（%dバイト）。書き込みの準備をやめました", len(sav))
	}
	var mapData []byte
	if p.hasMap() {
		mapData, err = dumperCallBuf(muppiMapSize, func(buf []byte) (int, error) {
			return call.dumpMap(host, sess, cart, buf)
		})
		if err != nil {
			return nil, nil, fmt.Errorf("地図を読めなかったため、書き込みの準備をやめました: %w", err)
		}
		if len(mapData) != muppiMapSize {
			return nil, nil, fmt.Errorf("地図の読み戻しが256バイトではありません（%dバイト）。書き込みの準備をやめました", len(mapData))
		}
	}
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		return nil, nil, fmt.Errorf("控えのフォルダを作れませんでした: %w", err)
	}
	base, ok := muppiFreshBase(backupDir, "gbmem-", []string{".gb", ".sav", ".map"}, now)
	if !ok {
		return nil, nil, errors.New("控えのファイル名を決められませんでした。書き込みの準備をやめました")
	}
	out := &muppiPrepared{backupROM: base + ".gb"}
	if err := muppiWriteBackupFile(out.backupROM, flash); err != nil {
		return nil, nil, fmt.Errorf("控え（カートの中身）を保存できませんでした: %w", err)
	}
	out.backupSav = base + ".sav"
	if err := muppiWriteBackupFile(out.backupSav, sav); err != nil {
		return nil, nil, fmt.Errorf("控え（セーブ）を保存できませんでした: %w", err)
	}
	if mapData != nil {
		out.backupMap = base + ".map"
		if err := muppiWriteBackupFile(out.backupMap, mapData); err != nil {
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
