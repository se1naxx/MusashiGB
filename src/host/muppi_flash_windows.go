//go:build windows

// Muppi W1 write: the dump window's "GB メモリに書く" button
// (2026-12-18). See muppi_flash.go for the steps. The user chooses a
// ROM, the prepare session reads the cart and keeps the backups, the
// main thread shows what will be written and asks, and only a "yes"
// starts the write session.

package main

import (
	"fmt"
	"path/filepath"
	"sync"
	"time"
)

// muppiPending hands the prepare result from the dump goroutine to
// the main thread (muppiTick).
var muppiPending struct {
	mu     sync.Mutex
	prep   *muppiPrepared
	plugin *dumperPlugin
	port   string
}

// muppiBeginPrepare is the button: choose a ROM, check it, and start
// the prepare session (read + backups + plan; nothing is written).
func muppiBeginPrepare(plugin *dumperPlugin, port string) {
	if plugin == nil || !plugin.hasFlash() {
		return
	}
	path := pickROM(L("GB メモリに書く ROM を選ぶ"))
	if path == "" {
		return
	}
	rom, _, err := readROMFile(path)
	if err == nil {
		err = muppiCheckSourceROM(rom)
	}
	if err != nil {
		msgBox(dumpDialogOwner(), err.Error(), L("GB メモリに書く"), MB_ICONERROR)
		return
	}
	system := dumpSelectedSystem()
	if !gbaConfirmDump(system) {
		return
	}
	ctx, ok := dumpSessionBegin(port, dumpKindFlashPrep, 0, path, "", nil)
	if !ok {
		return
	}
	backupDir := muppiBackupDir(app.exeDir)
	go func() {
		defer logPanic("muppi prepare")
		host := newDumperHost(ctx, &dumpSess)
		call := newDumperWindowsCaller(plugin)
		sess, err := call.open(host, port)
		if err != nil {
			dumpSess.setDone("", "", err)
			return
		}
		prep, err := muppiPrepare(call, plugin, sess, host, rom, path, backupDir, time.Now())
		call.close(sess)
		if err != nil {
			logf("muppi: prepare failed: %v", err)
			dumpSess.setDone("", "", err)
			return
		}
		logf("muppi: prepared %q at 0x%X (%d bytes), backup %s", prep.plan.title, prep.plan.flashStart, prep.plan.flashLen, prep.backupROM)
		muppiPending.mu.Lock()
		muppiPending.prep, muppiPending.plugin, muppiPending.port = prep, plugin, port
		muppiPending.mu.Unlock()
		dumpSess.setDone(prep.backupROM, prep.plan.title, nil)
	}()
}

// muppiTick runs on the main thread when a Muppi session is done
// without error (dumpTick shows errors itself).
func muppiTick(snap dumpSnapshot) {
	if snap.kind == dumpKindFlashWrite {
		msgBox(dumpDialogOwner(), fmt.Sprintf(L("GB メモリに「%s」を書きました。読み戻しで全部のバイトが合うことも確かめました。\n地図はまだ書いていないので、メニューにはまだ出ません。"), snap.title), L("GB メモリに書く"), MB_ICONINFORMATION)
		return
	}
	muppiPending.mu.Lock()
	prep, plugin, port := muppiPending.prep, muppiPending.plugin, muppiPending.port
	muppiPending.prep, muppiPending.plugin = nil, nil
	muppiPending.mu.Unlock()
	if prep == nil {
		return
	}
	p := prep.plan
	mapLine := L("地図：読めなかったので控えはありません")
	if prep.backupMap != "" {
		mapLine = fmt.Sprintf(L("地図の控え：%s"), prep.backupMap)
	}
	text := fmt.Sprintf(L("GB メモリカートリッジに書き込みます。\n\nROM：%s（%s）\n書く場所：ブロック %d から %d ブロック（番地 0x%X、%d バイト）\n\n控え（rom・sav・mapの3点セット）を保存しました：\n%s\nセーブの控え：%s\n%s\n\n書くのは空いているブロックだけです。消すことも、やり直すこともしません。書いたあと読み直して確かめ、違えばそこで止めます。\n地図は書かないので、書いたゲームはまだメニューに出ません。\n\n書き込みますか？"),
		p.title, filepath.Base(prep.sourcePath), p.firstBlock, p.blockCount, p.flashStart, p.flashLen, prep.backupROM, prep.backupSav, mapLine)
	if !msgBoxYesNo(dumpDialogOwner(), text, L("GB メモリに書く")) {
		logf("muppi: write cancelled by the user (nothing written)")
		return
	}
	muppiBeginWrite(plugin, port, prep)
}

// muppiBeginWrite starts the write session: muppiWriteW1 reads the
// cart again, prechecks, writes once and verifies (no erase, no retry).
func muppiBeginWrite(plugin *dumperPlugin, port string, prep *muppiPrepared) {
	plan := prep.plan
	ctx, ok := dumpSessionBegin(port, dumpKindFlashWrite, 0, "", "", nil)
	if !ok {
		return
	}
	go func() {
		defer logPanic("muppi write")
		host := newDumperHost(ctx, &dumpSess)
		call := newDumperWindowsCaller(plugin)
		sess, err := call.open(host, port)
		if err != nil {
			dumpSess.setDone("", "", err)
			return
		}
		// The backup in the map/ folder must still match the cart
		// exactly, or nothing is written (cart swapped since 控え).
		expect, _, e := muppiLoadBackup(prep)
		if e != nil {
			err = e
		} else {
			err = muppiWriteW1Checked(call, plugin, sess, host, plan, expect)
		}
		call.close(sess)
		if err != nil {
			logf("muppi: write failed: %v", err)
			dumpSess.setDone("", "", err)
			return
		}
		logf("muppi: wrote %q at 0x%X (%d bytes, verified)", plan.title, plan.flashStart, plan.flashLen)
		dumpSess.setVerified(true)
		dumpSess.setDone("", plan.title, nil)
	}()
}
