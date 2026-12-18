// GB Memory: restore a 控え set to the cart (2026-12-19).
//
// The plugin menu has 「GB メモリを控えから戻す...」 next to Muppi.
// The user picks a 控え .gb in the map/ folder; the host keeps one
// more 控え of the cart as it is now (when it can still be read),
// asks (with the "Chibi works hard, a few minutes" note), then the
// dumper writes the 控え back whole and the host reads it back. The
// work runs off the UI thread; the answer comes as a message box.

package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

var muppiRestoreBusy atomic.Bool

// pickGBMemBackup shows the open dialog in the map/ folder.
func pickGBMemBackup() string {
	pat := "gbmem-*.gb"
	filter := L("GB メモリの控え (") + pat + ")\x00" + pat + L("\x00すべてのファイル (*.*)\x00*.*\x00")
	buf := make([]uint16, 1024)
	ofn := OPENFILENAMEW{
		LStructSize:     uint32(unsafe.Sizeof(OPENFILENAMEW{})),
		HwndOwner:       app.hwnd,
		LpstrFilter:     u16z(filter),
		NFilterIndex:    1,
		LpstrFile:       &buf[0],
		NMaxFile:        uint32(len(buf)),
		LpstrInitialDir: u16(muppiBackupDir(app.exeDir)),
		LpstrTitle:      u16(L("戻す控えを選ぶ")),
		Flags:           0x1000 | 0x800 | 0x8 | 0x80000,
	}
	r, _, _ := pGetOpenFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
	if r == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}

// muppiRestoreStart is the menu command.
func muppiRestoreStart() {
	if muppiRestoreBusy.Load() {
		msgBox(app.hwnd, L("控えから戻す作業が、まだ動いています"), L("GB メモリを控えから戻す"), MB_ICONINFORMATION)
		return
	}
	path := pickGBMemBackup()
	if path == "" {
		return
	}
	flash, mapData, err := muppiLoadRestoreSet(path)
	if err != nil {
		msgBox(app.hwnd, err.Error(), L("GB メモリを控えから戻す"), MB_ICONERROR)
		return
	}
	muppiRestoreBusy.Store(true)
	go func() {
		defer muppiRestoreBusy.Store(false)
		title := L("GB メモリを控えから戻す")
		// One more 控え of the cart as it is now, when it can be read.
		// A cart left empty by a failed rewrite cannot be read; that
		// is the case this command is for, so it is not an error.
		nowLine := ""
		var prep *muppiPrepared
		kerr := muppiRun(func(call dumperCaller, p *dumperPlugin, sess dumperSession, host *dumperHost) error {
			if !p.hasRewrite() {
				return errors.New("この吸い出し機は、まるごと書き直すことに対応していません（チビ 0.8.1 から）。何もしていません")
			}
			var e error
			_, prep, e = muppiReadAndKeep(call, p, sess, host, muppiBackupDir(app.exeDir), time.Now())
			if e != nil {
				nowLine = fmt.Sprintf(L("今のカートは読めませんでした（空になっているのかもしれません）：%v"), e)
			}
			return nil
		})
		if kerr != nil {
			msgBox(app.hwnd, kerr.Error(), title, MB_ICONERROR)
			return
		}
		if prep != nil {
			nowLine = fmt.Sprintf(L("今のカートの控えも保存しました：%s"), prep.backupROM)
		}
		text := fmt.Sprintf(L("GB メモリカートリッジを、控えの中身にまるごと戻します。\n\n戻す控え：%s\n%s\n\nカートを一度まるごと消してから、控えを全部書き戻します。地図もお店で書いたときの記録のまま戻します。\nチビはいっぱい頑張るので、数分かかります。終わるまでケーブルを抜かないでください。\nセーブ（SRAM）には触りません。\n\n戻しますか？"),
			filepath.Base(path), nowLine)
		if !msgBoxYesNo(app.hwnd, text, title) {
			return
		}
		err := muppiRun(func(call dumperCaller, p *dumperPlugin, sess dumperSession, host *dumperHost) error {
			return muppiExecuteRestore(call, p, sess, host, flash, mapData)
		})
		if err != nil {
			logf("muppi: restore failed: %v", err)
			msgBox(app.hwnd, err.Error(), title, MB_ICONERROR)
			return
		}
		logf("muppi: restored %s (verified)", path)
		msgBox(app.hwnd, fmt.Sprintf(L("控え（%s）に戻して、読み戻しで全部合うことを確かめました。"), filepath.Base(path)), title, MB_ICONINFORMATION)
	}()
}
