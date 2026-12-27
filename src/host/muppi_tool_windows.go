//go:build windows

// Muppi as a tool in the Plugins menu (2026-12-18, Rico: Claude makes
// the host side, Muse the Muppi side). muppi.dll is not an emulation
// core: loadPlugins skips it and loadMuppiTool loads it here.
//
// Before MuppiPreview the host registers its MuppiWriter
// (sdk/muppi_write.h, etc_Plug-in include/muppi_write.h) with
// muppi_set_write_callback. Muppi's window runs on its own thread
// (MuppiPreview does not return until the window closes), so the host
// window, the game and dumpTick keep running. The callbacks run on
// Muppi's thread and are synchronous: Muppi waits for the answer and
// shows it itself. Each one uses the dump session (dumpKindMuppi), so
// the dump window shows the progress and a second job cannot start
// on the same port at the same time.

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

type muppiTool struct {
	dll       *syscall.DLL
	preview   *syscall.Proc
	setWriter *syscall.Proc
	progress  *syscall.Proc // optional muppi_progress (2026-12-19); nil in an old DLL
	version   string
	open      int32 // 1 while the Muppi window is open
}

// muppiWriterC is MuppiWriter on 64-bit Windows: structSize (4), pad
// (4), user, submit, portName, readCart, readBackup (8 each), then
// language (4, appended 2026-12-19: 0 = Japanese, 1 = English, for
// the custom menu) and pad = 56.
type muppiWriterC struct {
	structSize uint32
	_          uint32
	user       uintptr
	submit     uintptr
	portName   uintptr
	readCart   uintptr
	readBackup uintptr
	language   uint32
	_          uint32
}

var pMuppiGetActiveWindow = user32.NewProc("GetActiveWindow")

var (
	muppiWriterMem  muppiWriterC // a package variable: never moved by the GC
	muppiWriterOnce sync.Once
)

// loadMuppiTool loads plugins/muppi.dll when it is there. A DLL that
// is not Muppi (missing exports) is refused with a reason; the host
// keeps running either way.
func loadMuppiTool(dir string) (*muppiTool, error) {
	var path string
	for _, f := range dllFilesInDir(dir, "muppi") {
		if isMuppiDLLName(filepath.Base(f)) {
			path = f
		}
	}
	if path == "" {
		return nil, nil
	}
	startupMeterStep(path)
	dll, err := syscall.LoadDLL(path)
	if err != nil {
		return nil, err
	}
	t := &muppiTool{dll: dll}
	if t.preview, err = dll.FindProc("MuppiPreview"); err != nil {
		dll.Release()
		return nil, errors.New(L("ムッピーの窓を開く関数（MuppiPreview）がありません"))
	}
	if t.setWriter, err = dll.FindProc("muppi_set_write_callback"); err != nil {
		dll.Release()
		return nil, errors.New(L("本体の口を渡す関数（muppi_set_write_callback）がありません"))
	}
	if v, err := dll.FindProc("muppi_version"); err == nil {
		r, _, _ := v.Call()
		t.version = cstr(r)
	}
	// Optional (2026-12-19, リコ: バックアップ/書き込み中メーター):
	// an old muppi.dll without muppi_progress still works; the dump
	// window keeps showing the progress either way.
	if pr, err := dll.FindProc("muppi_progress"); err == nil {
		t.progress = pr
	}
	return t, nil
}

// The current stage line for muppi_progress. Callbacks run one job
// at a time (the dump session), but the stage is set on Muppi's
// thread and read from the dumper's progress callback, so guard it.
var (
	muppiStageMu sync.Mutex
	muppiStage   string
)

// muppiNotifyProgress calls muppi.dll's optional
// muppi_progress(done, total, stageUtf8). total == 0 is a stage
// notice only (the meter has no fraction yet).
func muppiNotifyProgress(done, total int) {
	t := app.muppi
	if t == nil || t.progress == nil {
		return
	}
	muppiStageMu.Lock()
	stage := muppiStage
	muppiStageMu.Unlock()
	ptr, err := syscall.BytePtrFromString(stage)
	if err != nil {
		ptr, _ = syscall.BytePtrFromString("")
	}
	t.progress.Call(uintptr(done), uintptr(total), uintptr(unsafe.Pointer(ptr)))
}

// muppiSetStage starts a stage: remember its line and tell Muppi at
// once (total 0), so the meter names what is about to happen even
// before the first byte moves.
func muppiSetStage(stage string) {
	muppiStageMu.Lock()
	muppiStage = stage
	muppiStageMu.Unlock()
	muppiNotifyProgress(0, 0)
}

// muppiOpenWindow opens Muppi on its own OS thread (once at a time).
func muppiOpenWindow(t *muppiTool) {
	if t == nil || !atomic.CompareAndSwapInt32(&t.open, 0, 1) {
		return
	}
	muppiWriterOnce.Do(func() {
		muppiWriterMem = muppiWriterC{
			structSize: uint32(unsafe.Sizeof(muppiWriterC{})),
			submit:     syscall.NewCallback(muppiCbSubmit),
			portName:   syscall.NewCallback(muppiCbPortName),
			readCart:   syscall.NewCallback(muppiCbReadCart),
			readBackup: syscall.NewCallback(muppiCbReadBackup),
		}
	})
	// The custom menu follows the host's language setting; refresh
	// it on every open (the setting may have changed since last time).
	if app.cfg.Lang == 1 {
		muppiWriterMem.language = 1
	} else {
		muppiWriterMem.language = 0
	}
	owner := app.hwnd
	go func() {
		defer atomic.StoreInt32(&t.open, 0)
		defer logPanic("muppi window")
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		t.setWriter.Call(uintptr(unsafe.Pointer(&muppiWriterMem)))
		logf("muppi: window opened (%s)", t.version)
		t.preview.Call(owner, 0, 0, 1)
		logf("muppi: window closed")
	}()
}

// muppiDumper picks the dumper Muppi works through: the first loaded
// dumper plugin that can write flash, with the port last chosen in
// the dump window.
func muppiDumper() (*dumperPlugin, string, error) {
	for _, p := range app.dumperPlugins {
		if p != nil && p.hasFlash() && p.hasRom() {
			port := app.cfg.DumpPort
			if p.hasPort() && port == "" {
				return nil, "", errors.New("吸い出し機のポートが決まっていません。先に「ROM吸い出し」の窓でポートを選んでください")
			}
			return p, port, nil
		}
	}
	return nil, "", errors.New("書き込みに対応した吸い出し機（チビなど）が plugins にありません")
}

// muppiRun runs one job for Muppi in a dump session, on the calling
// (Muppi) thread, and waits for it.
func muppiRun(job func(call dumperCaller, p *dumperPlugin, sess dumperSession, host *dumperHost) error) error {
	p, port, err := muppiDumper()
	if err != nil {
		return err
	}
	ctx, ok := dumpSessionBegin(port, dumpKindMuppi, 0, "", "", nil)
	if !ok {
		return errors.New("ほかの吸い出しや書き込みが動いています。終わってからもう一度試してください")
	}
	host := newDumperHost(ctx, &dumpSess)
	// Keep the dump window sink, and mirror the same progress to
	// Muppi's meter (muppi_progress) with the current stage line.
	sinkProgress := host.onProgress
	host.onProgress = func(done, total int) {
		if sinkProgress != nil {
			sinkProgress(done, total)
		}
		muppiNotifyProgress(done, total)
	}
	call := newDumperWindowsCaller(p)
	sess, err := call.open(host, port)
	if err == nil {
		err = job(call, p, sess, host)
		call.close(sess)
	}
	dumpSess.setDone("", "", err)
	return err
}

// muppiCPut writes s as UTF-8 into a C buffer of cap bytes (NUL-ended).
func muppiCPut(buf, cap uintptr, s string) {
	if buf == 0 || cap == 0 {
		return
	}
	b := []byte(s)
	if uintptr(len(b)) > cap-1 {
		b = b[:cap-1]
	}
	dst := unsafe.Slice((*byte)(unsafe.Pointer(buf)), cap)
	copy(dst, b)
	dst[len(b)] = 0
}

// muppiFail is a negative C int return with the reason in message.
func muppiFail(msg, cap uintptr, err error) uintptr {
	muppiCPut(msg, cap, err.Error())
	return uintptr(uint32(0xFFFFFFFF)) // -1 as a C int
}

func muppiCbPortName(user, out, cap uintptr) uintptr {
	_, port, err := muppiDumper()
	if err != nil || port == "" {
		return 0
	}
	muppiCPut(out, cap, port)
	return 1
}

// muppiReadInto reads with job and copies the bytes to Muppi's buffer.
func muppiReadInto(buf, cap, size, msg, mcap uintptr, stage string, read func(call dumperCaller, p *dumperPlugin, sess dumperSession, host *dumperHost) ([]byte, error)) uintptr {
	muppiSetStage(stage)
	var data []byte
	err := muppiRun(func(call dumperCaller, p *dumperPlugin, sess dumperSession, host *dumperHost) error {
		var e error
		data, e = read(call, p, sess, host)
		return e
	})
	if err != nil {
		return muppiFail(msg, mcap, err)
	}
	if uintptr(len(data)) > cap {
		return muppiFail(msg, mcap, fmt.Errorf("ムッピーの置き場所が足りません（%d バイト）", len(data)))
	}
	copy(unsafe.Slice((*byte)(unsafe.Pointer(buf)), cap), data)
	if size != 0 {
		*(*uint32)(unsafe.Pointer(size)) = uint32(len(data))
	}
	return 0
}

func muppiReadFlash(call dumperCaller, p *dumperPlugin, sess dumperSession, host *dumperHost) ([]byte, error) {
	return dumperCallBuf(muppiWEnd, func(b []byte) (int, error) {
		return call.dumpRom(host, sess, dumperCartForSystem(nil, 0, "gb"), b)
	})
}

func muppiCbReadCart(user, buf, cap, size, msg, mcap uintptr) uintptr {
	return muppiReadInto(buf, cap, size, msg, mcap, L("カートを読んでいます"), muppiReadFlash)
}

func muppiCbReadBackup(user, kind, buf, cap, size, msg, mcap uintptr) uintptr {
	stage := L("控えを読んでいます")
	switch uint32(kind) {
	case 0:
		stage = L("控え（カートの中身）を読んでいます")
	case 1:
		stage = L("控え（セーブ）を読んでいます")
	case 2:
		stage = L("控え（地図）を読んでいます")
	}
	return muppiReadInto(buf, cap, size, msg, mcap, stage, func(call dumperCaller, p *dumperPlugin, sess dumperSession, host *dumperHost) ([]byte, error) {
		switch uint32(kind) {
		case 0: // MUPPI_BK_ROM
			return muppiReadFlash(call, p, sess, host)
		case 1: // MUPPI_BK_SAVE
			return dumperCallBuf(gbMemorySaveSize, func(b []byte) (int, error) {
				return call.dumpSave(host, sess, dumperCartForSystem(nil, gbMemorySaveSize, "gb"), b)
			})
		case 2: // MUPPI_BK_MAP
			if !p.hasMap() {
				return nil, errors.New("この吸い出し機は地図を読めません")
			}
			return dumperCallBuf(256, func(b []byte) (int, error) {
				return call.dumpMap(host, sess, dumperCartForSystem(nil, 0, "gb"), b)
			})
		}
		return nil, fmt.Errorf("知らない控えの種類です（%d）", uint32(kind))
	})
}

// muppiPlanFromC copies a MuppiWritePlan (64-bit layout: version 0,
// structSize 4, flags 8, flashStart 12, flashLen 16, data 24,
// firstBlock 32, blockCount 36, title 40) into Go memory.
func muppiPlanFromC(ptr uintptr) (*muppiWritePlan, error) {
	if ptr == 0 {
		return nil, errors.New("書き込み計画がありません")
	}
	u32 := func(off uintptr) uint32 { return *(*uint32)(unsafe.Pointer(ptr + off)) }
	pl := &muppiWritePlan{version: u32(0), structSize: u32(4), flags: u32(8), flashStart: u32(12), flashLen: u32(16)}
	if pl.structSize < muppiPlanMinStructSize {
		return pl, nil // validateMuppiW1 refuses it
	}
	pl.firstBlock, pl.blockCount = u32(32), u32(36)
	data := *(*uintptr)(unsafe.Pointer(ptr + 24))
	if data != 0 && pl.flashLen > 0 && pl.flashLen <= muppiWEnd {
		pl.data = append([]byte(nil), unsafe.Slice((*byte)(unsafe.Pointer(data)), pl.flashLen)...)
	}
	pl.title = cstr(*(*uintptr)(unsafe.Pointer(ptr + 40)))
	if pl.structSize >= 72 {
		pl.mapIndex = u32(48)
		for i := 0; i < 3; i++ {
			pl.mapEntry[i] = *(*byte)(unsafe.Pointer(ptr + 52 + uintptr(i)))
		}
		pl.dirSlot = u32(56)
		rec := *(*uintptr)(unsafe.Pointer(ptr + 64))
		if rec != 0 {
			pl.dirRecord = append([]byte(nil), unsafe.Slice((*byte)(unsafe.Pointer(rec)), muppiDirSlotSz)...)
		}
	}
	if pl.structSize >= 88 { // appended 2026-12-19: mapData (72), mapLen (80)
		mapPtr := *(*uintptr)(unsafe.Pointer(ptr + 72))
		mapLen := u32(80)
		if mapPtr != 0 && mapLen > 0 && mapLen <= 4096 {
			pl.mapData = append([]byte(nil), unsafe.Slice((*byte)(unsafe.Pointer(mapPtr)), mapLen)...)
		}
	}
	return pl, nil
}

// muppiCbSubmit: check the plan, keep the backups, ask, write, verify.
// Synchronous: Muppi waits and shows the answer itself.
func muppiCbSubmit(user, planPtr, msg, mcap uintptr) uintptr {
	plan, err := muppiPlanFromC(planPtr)
	if err == nil && plan.flags == muppiWHasMap|muppiWHasDir {
		return muppiCbSubmitW2W3(plan, msg, mcap)
	}
	if err == nil && plan.flags == muppiWCustomMenu {
		return muppiCbSubmitCustomMenu(plan, msg, mcap)
	}
	if err == nil && plan.flags&muppiWDelete != 0 {
		return muppiCbSubmitRewrite(plan, msg, mcap)
	}
	if err == nil {
		err = validateMuppiW1(plan)
	}
	if err != nil {
		return muppiFail(msg, mcap, err)
	}
	var prep *muppiPrepared
	var same bool
	muppiSetStage(L("控えを取っています"))
	err = muppiRun(func(call dumperCaller, p *dumperPlugin, sess dumperSession, host *dumperHost) error {
		var e error
		prep, same, e = muppiPrepareForPlan(call, p, sess, host, plan, muppiBackupDir(app.exeDir), time.Now())
		return e
	})
	if err != nil {
		return muppiFail(msg, mcap, err)
	}
	if same {
		muppiCPut(msg, mcap, "同じ中身がもう書いてあるので、書きませんでした")
		return 0
	}
	mapLine := L("地図：読めなかったので控えはありません")
	if prep.backupMap != "" {
		mapLine = fmt.Sprintf(L("地図の控え：%s"), prep.backupMap)
	}
	text := fmt.Sprintf(L("ムッピーの計画で、GB メモリカートリッジに書き込みます。\n\nゲーム：%s\n書く場所：ブロック %d から %d ブロック（番地 0x%X、%d バイト）\n\n控え（rom・sav・mapの3点セット）を保存しました：\n%s\nセーブの控え：%s\n%s\n\n書くのは空いている所だけです。消すことも、やり直すこともしません。書いたあと読み直して確かめ、違えばそこで止めます。\n\n書き込みますか？"),
		plan.title, plan.firstBlock, plan.blockCount, plan.flashStart, plan.flashLen, prep.backupROM, prep.backupSav, mapLine)
	// Owner: Muppi's active window on this (Muppi's) thread, so the
	// question comes up in front of Muppi.
	owner, _, _ := pMuppiGetActiveWindow.Call()
	if !msgBoxYesNo(owner, text, L("GB メモリに書く — ムッピー")) {
		return muppiFail(msg, mcap, errors.New("書き込みを取りやめました。何も書いていません"))
	}
	expect, _, e := muppiLoadBackup(prep)
	if e != nil {
		return muppiFail(msg, mcap, e)
	}
	muppiSetStage(L("書き込んで、読み戻して確かめています"))
	err = muppiRun(func(call dumperCaller, p *dumperPlugin, sess dumperSession, host *dumperHost) error {
		return muppiWriteW1Checked(call, p, sess, host, plan, expect)
	})
	if err != nil {
		logf("muppi: write failed: %v", err)
		return muppiFail(msg, mcap, err)
	}
	logf("muppi: wrote %q at 0x%X (%d bytes, verified)", plan.title, plan.flashStart, plan.flashLen)
	muppiCPut(msg, mcap, fmt.Sprintf("書いて、読み戻しで全部のバイトが合うことを確かめました。控え：%s", prep.backupROM))
	return 0
}

// muppiCbSubmitW2W3: register an already-written game into an
// empty directory slot + empty map entry (no erase). Backups are
// kept first, the user confirms, then muppiWriteW2W3 re-reads and
// checks both slots are still empty before writing anything.
func muppiCbSubmitW2W3(plan *muppiWritePlan, msg, mcap uintptr) uintptr {
	if err := validateMuppiW2W3(plan); err != nil {
		return muppiFail(msg, mcap, err)
	}
	var prep *muppiPrepared
	muppiSetStage(L("控えを取っています"))
	err := muppiRun(func(call dumperCaller, p *dumperPlugin, sess dumperSession, host *dumperHost) error {
		var e error
		_, prep, e = muppiReadAndKeep(call, p, sess, host, muppiBackupDir(app.exeDir), time.Now())
		return e
	})
	if err != nil {
		return muppiFail(msg, mcap, err)
	}
	// Registration writes the map itself, so a map backup in the
	// map/ folder is required before anything is written.
	if prep.backupMap == "" {
		return muppiFail(msg, mcap, errors.New("地図の控えを取れなかったため、登録しませんでした。何も書いていません"))
	}
	mapLine := fmt.Sprintf(L("地図の控え：%s"), prep.backupMap)
	text := fmt.Sprintf(L("ムッピーの計画で、GB メモリカートリッジのメニューに登録します。\n\nゲーム：%s（ブロック %d から %d ブロック）\n登録先：名前一覧の欄 %d と地図の項目 %d（どちらも空いている所だけ）\n\n控え（rom・sav・mapの3点セット）を保存しました：\n%s\nセーブの控え：%s\n%s\n\n消すことはしません。空きでなければ何も書かずに止めます。書いたあと読み直して確かめ、欄と項目の外が変わっていれば止めます。\n\n登録しますか？"),
		plan.title, plan.firstBlock, plan.blockCount, plan.dirSlot, plan.mapIndex, prep.backupROM, prep.backupSav, mapLine)
	owner, _, _ := pMuppiGetActiveWindow.Call()
	if !msgBoxYesNo(owner, text, L("メニューに登録する — ムッピー")) {
		return muppiFail(msg, mcap, errors.New("登録を取りやめました。何も書いていません"))
	}
	expect, expectMap, e := muppiLoadBackup(prep)
	if e != nil {
		return muppiFail(msg, mcap, e)
	}
	muppiSetStage(L("メニューに登録して、読み戻して確かめています"))
	err = muppiRun(func(call dumperCaller, p *dumperPlugin, sess dumperSession, host *dumperHost) error {
		return muppiWriteW2W3Checked(call, p, sess, host, plan, expect, expectMap)
	})
	if err != nil {
		logf("muppi: register failed: %v", err)
		return muppiFail(msg, mcap, err)
	}
	logf("muppi: registered %q in slot %d (verified)", plan.title, plan.dirSlot)
	muppiCPut(msg, mcap, fmt.Sprintf("メニューに登録して、読み戻しで確かめました。控え：%s", prep.backupROM))
	return 0
}

// muppiCbSubmitRewrite: delete or replace a game by erasing the whole
// cartridge and writing it again (リコ 2026-12-19, the FlashGBX way).
// The 控え 3点セット is kept first; the plan is built from the 控え;
// the user confirms (with the "it takes a few minutes" note); then
// muppiExecuteRewrite re-reads, refuses on any change, and runs the
// dumper's rewriteAll.
func muppiCbSubmitRewrite(sub *muppiWritePlan, msg, mcap uintptr) uintptr {
	var prep *muppiPrepared
	muppiSetStage(L("控えを取っています"))
	err := muppiRun(func(call dumperCaller, p *dumperPlugin, sess dumperSession, host *dumperHost) error {
		if !p.hasRewrite() {
			return errors.New("この吸い出し機は、まるごと消して書き直すことに対応していません（チビ 0.8.0 から）。何も消していません")
		}
		var e error
		_, prep, e = muppiReadAndKeep(call, p, sess, host, muppiBackupDir(app.exeDir), time.Now())
		return e
	})
	if err != nil {
		return muppiFail(msg, mcap, err)
	}
	if prep.backupMap == "" {
		return muppiFail(msg, mcap, errors.New("地図の控えを取れなかったため、何も消していません"))
	}
	flash, mapData, err := muppiLoadBackup(prep)
	if err != nil {
		return muppiFail(msg, mcap, err)
	}
	sav, err := os.ReadFile(prep.backupSav)
	if err != nil {
		return muppiFail(msg, mcap, fmt.Errorf("控え（セーブ）を読めませんでした。何も消していません: %w", err))
	}
	plan, what, err := muppiRewritePlanFor(sub, flash, sav, mapData)
	if err != nil {
		return muppiFail(msg, mcap, err)
	}
	text := fmt.Sprintf(L("ムッピーの計画で、GB メモリカートリッジをまるごと消して書き直します。\n\nすること：%s\n\n控え（rom・sav・mapの3点セット）を保存しました：\n%s\nセーブの控え：%s\n地図の控え：%s\n\nカートを一度まるごと消してから、全部を書き直します。\nチビはいっぱい頑張るので、数分かかります。終わるまでケーブルを抜かないでください。\nセーブ（SRAM）には触りません。\n\n書き直しますか？"),
		what, prep.backupROM, prep.backupSav, prep.backupMap)
	owner, _, _ := pMuppiGetActiveWindow.Call()
	if !msgBoxYesNo(owner, text, L("まるごと書き直す — ムッピー")) {
		return muppiFail(msg, mcap, errors.New("書き直しを取りやめました。何も消していません"))
	}
	muppiSetStage(L("まるごと消して書き直しています（数分かかります）"))
	err = muppiRun(func(call dumperCaller, p *dumperPlugin, sess dumperSession, host *dumperHost) error {
		return muppiExecuteRewrite(call, p, sess, host, plan, flash, mapData, time.Now())
	})
	if err != nil {
		logf("muppi: rewrite failed: %v", err)
		return muppiFail(msg, mcap, err)
	}
	logf("muppi: rewrote the cart (%s, verified)", what)
	muppiCPut(msg, mcap, fmt.Sprintf("まるごと書き直して、読み戻しで全部合うことを確かめました。控え：%s", prep.backupROM))
	return 0
}

// muppiCbSubmitCustomMenu: write Muppi's own menu onto a GB Memory
// cartridge that has no menu (2026-12-19). Same shape as the
// delete/replace rewrite: the 控え 3点セット is kept first (the map
// must be readable -- that is also the proof this is a GB Memory
// cartridge), the plan is validated against the 控え, the user
// confirms, then muppiExecuteRewrite re-reads, refuses on any
// change, and runs the dumper's rewriteAll. The menu's language is
// the host's setting, passed to Muppi in MuppiWriter.language.
func muppiCbSubmitCustomMenu(sub *muppiWritePlan, msg, mcap uintptr) uintptr {
	var prep *muppiPrepared
	muppiSetStage(L("控えを取っています"))
	err := muppiRun(func(call dumperCaller, p *dumperPlugin, sess dumperSession, host *dumperHost) error {
		if !p.hasRewrite() {
			return errors.New("この吸い出し機は、まるごと消して書き直すことに対応していません（チビ 0.8.0 から）。何も消していません")
		}
		var e error
		_, prep, e = muppiReadAndKeepNoMenu(call, p, sess, host, muppiBackupDir(app.exeDir), time.Now())
		return e
	})
	if err != nil {
		return muppiFail(msg, mcap, err)
	}
	if prep.backupMap == "" {
		return muppiFail(msg, mcap, errors.New("地図の控えを取れなかったため、何も消していません"))
	}
	flash, mapData, err := muppiLoadBackup(prep)
	if err != nil {
		return muppiFail(msg, mcap, err)
	}
	sav, err := os.ReadFile(prep.backupSav)
	if err != nil {
		return muppiFail(msg, mcap, fmt.Errorf("控え（セーブ）を読めませんでした。何も消していません: %w", err))
	}
	plan, what, err := muppiCustomMenuPlanFor(sub, flash, sav, mapData)
	if err != nil {
		return muppiFail(msg, mcap, err)
	}
	text := fmt.Sprintf(L("ムッピーの計画で、メニューがない GB メモリカートリッジに自作のメニューを書きます。\n\nすること：%s\n\n控え（rom・sav・mapの3点セット）を保存しました：\n%s\nセーブの控え：%s\n地図の控え：%s\n\nカートを一度まるごと消してから、自作のメニューとゲームを全部書き直します。今の中身は消えます（控えから戻せます）。\nチビはいっぱい頑張るので、数分かかります。終わるまでケーブルを抜かないでください。\nセーブ（SRAM）には触りません。\n\n書き直しますか？"),
		what, prep.backupROM, prep.backupSav, prep.backupMap)
	owner, _, _ := pMuppiGetActiveWindow.Call()
	if !msgBoxYesNo(owner, text, L("自作のメニューを書く — ムッピー")) {
		return muppiFail(msg, mcap, errors.New("書き直しを取りやめました。何も消していません"))
	}
	muppiSetStage(L("まるごと消して書き直しています（数分かかります）"))
	err = muppiRun(func(call dumperCaller, p *dumperPlugin, sess dumperSession, host *dumperHost) error {
		return muppiExecuteRewrite(call, p, sess, host, plan, flash, mapData, time.Now())
	})
	if err != nil {
		logf("muppi: custom menu rewrite failed: %v", err)
		return muppiFail(msg, mcap, err)
	}
	logf("muppi: wrote the custom menu (%s, verified)", what)
	muppiCPut(msg, mcap, fmt.Sprintf("自作のメニューを書いて、読み戻しで全部合うことを確かめました。控え：%s", prep.backupROM))
	return 0
}
