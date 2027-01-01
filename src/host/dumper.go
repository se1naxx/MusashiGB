//go:build windows

package main

// Dump session state and shared host-side dump helpers.
//
// Dumping itself is plugin-only (v0.8.5): the built-in CheapDumperJP
// driver was removed after the 0.8.3 comparisons (A/B) passed — the
// device communication now lives in dumper_*.dll (dumper API v1).
// This file keeps what the host still owns: the shared session state
// (dumpSession, used by the plugin runner in dumper_windows.go), the
// COM port list (CH340 detection, used by the plugin window), the
// preconditions shared by the plugin entry points
// (dumpValidateSave / dumpValidateRestore), the .sav file writing
// (dumpSaveFile, main-thread only), the unique ROM filename rule
// (dumpSaveUnique), the cancel, and dumpTick (main-thread result
// handling, once per run() iteration).
//
// Threading: the dump I/O runs in a goroutine; the UI is only touched
// from the main thread, via dumpTick(). The goroutine only validates
// the dump and saves the file, then hands the result to the main
// thread through the mutex-guarded dumpSess state.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"go.bug.st/serial"
)

// portsGUID is GUID_DEVCLASS_PORTS
// {4D36E978-E325-11CE-BFC1-08002BE10318} (the "Ports (COM & LPT)" class).
var portsGUID = guid{0x4D36E978, 0xE325, 0x11CE, [8]byte{0xBF, 0xC1, 0x08, 0x00, 0x2B, 0xE1, 0x03, 0x18}}

// dumpPortInfo is one serial port as shown in the dump window's combo box.
type dumpPortInfo struct {
	Name     string // "COM3"
	CH340    bool   // VID 1A86 / PID 7523 (the dumper's USB-serial chip)
	Friendly string // "USB-SERIAL CH340 (COM3)" from the device, or ""
}

// dumpDisplay is the combo-box text for a port. The COM number goes
// first ("COM3 — USB-SERIAL CH340") so the number stays visible even
// when the combo box is too narrow for the whole friendly name. The
// " (COMn)" suffix is only stripped when it is exactly this port's
// own Name; any other friendly name is shown as-is (a device whose
// friendly name does not end in its COM number, or a name with
// trailing spaces, keeps its original text).
func (p dumpPortInfo) dumpDisplay() string {
	if p.Friendly != "" {
		if suffix := " (" + p.Name + ")"; strings.HasSuffix(p.Friendly, suffix) {
			return p.Name + " — " + strings.TrimSuffix(p.Friendly, suffix)
		}
		return p.Friendly
	}
	if p.CH340 {
		return p.Name + " (CH340)"
	}
	return p.Name
}

// dumpLabel is dumpDisplay with a mark on the port that was used last
// time (saved). Two devices with the same chip have the same product
// name, so the mark is what tells them apart.
func (p dumpPortInfo) dumpLabel(saved string) string {
	if p.Name == saved {
		return p.dumpDisplay() + L("（前回）")
	}
	return p.dumpDisplay()
}

// dumpListPorts enumerates serial ports (go.bug.st/serial) and marks
// the ones whose USB hardware ID is the CH340 (VID 1A86 / PID 7523).
// Best effort: if the SetupDi scan fails, the list still works — the
// CH340 mark is just missing and the user picks the port by hand.
func dumpListPorts() []dumpPortInfo {
	names, err := serial.GetPortsList()
	if err != nil {
		logf("dump: GetPortsList failed: %v", err)
		return nil
	}
	ch340, friendly := dumpScanPortsClass()
	var out []dumpPortInfo
	for _, n := range names {
		out = append(out, dumpPortInfo{Name: n, CH340: ch340[n], Friendly: friendly[n]})
	}
	return out
}

// dumpScanPortsClass scans the Ports device class for the CH340 USB
// hardware ID (VID_1A86&PID_7523) and the friendly name of each port.
// Returns maps keyed by COM name ("COM3"). Any failure returns what
// was found so far (possibly empty).
func dumpScanPortsClass() (ch340 map[string]bool, friendly map[string]string) {
	ch340 = make(map[string]bool)
	friendly = make(map[string]string)
	h, _, _ := pSetupDiGetClassDevsW.Call(
		uintptr(unsafe.Pointer(&portsGUID)), 0, 0, DIGCF_PRESENT)
	if h == ^uintptr(0) {
		logf("dump: SetupDiGetClassDevs (Ports) failed")
		return ch340, friendly
	}
	defer pSetupDiDestroyDeviceInfoList.Call(h)

	for i := uint32(0); ; i++ {
		var info spDevInfoData
		info.CbSize = uint32(unsafe.Sizeof(info))
		ok, _, _ := pSetupDiEnumDeviceInfo.Call(h, uintptr(i), uintptr(unsafe.Pointer(&info)))
		if ok == 0 {
			break
		}
		hwid := dumpDeviceProperty(h, &info, SPDRP_HARDWAREID)
		name := dumpDeviceProperty(h, &info, SPDRP_FRIENDLYNAME)
		com := dumpCOMFromFriendly(name)
		if com == "" {
			continue
		}
		friendly[com] = name
		if strings.Contains(strings.ToUpper(hwid), "VID_1A86&PID_7523") {
			ch340[com] = true
		}
	}
	return ch340, friendly
}

// dumpDeviceProperty reads one REG_SZ / REG_MULTI_SZ device registry
// property and returns its first string ("" on failure).
func dumpDeviceProperty(h uintptr, info *spDevInfoData, prop uint32) string {
	buf := make([]uint16, 512)
	var reqSize uint32
	ok, _, _ := pSetupDiGetDeviceRegistryPropertyW.Call(
		h, uintptr(unsafe.Pointer(info)), uintptr(prop), 0,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)*2),
		uintptr(unsafe.Pointer(&reqSize)))
	if ok == 0 || reqSize < 2 {
		return ""
	}
	// First string of the (possibly multi-sz) value.
	n := int(reqSize/2) - 1
	if n > len(buf) {
		n = len(buf)
	}
	return syscall.UTF16ToString(buf[:n])
}

// ------------------------------------------------------------------ session

// dumpSession is the shared state between the dump goroutine (serial
// I/O, validation, file save) and the main thread (dumpTick: progress
// bar refresh, loadROM, message boxes). All fields are guarded by mu;
// the UI copies what it needs through dumpSnapshot().
type dumpSession struct {
	mu          sync.Mutex
	running     bool
	port        string
	kind        dumpKind
	expected    int    // save dumps: expected SRAM size in bytes
	savePath    string // save dumps: destination saves/<rom>.sav
	saveRomPath string // save dumps: ROM the save belongs to
	saveLoaded  bool   // save dumps: dumped save was loaded into the core
	verified    bool   // restores: post-restore re-dump matched the sent bytes
	received    int
	total       int
	logs        []string
	done        bool   // terminal state reached (success or failure)
	uiDone      bool   // main thread already showed the result
	savedPath   string // set on success
	title       string // cartridge title, set on success
	err         error
	cancel      context.CancelFunc
	// save dumps: the dumped bytes waiting for the main thread
	// (dumpTick) to write saves/<rom>.sav and load them into the core.
	// The dump goroutine never touches the core or the .sav itself:
	// the core is not thread-safe (the main thread runs emu_run_frame
	// on it), and the 3 s autosave (writeSRAM) also runs on the main
	// thread, so doing both there means they can never interleave.
	pendingSave []byte
	pendingRom  string
	pendingDest string
	pendingLock *saveLock // the save lock, handed over by the dump goroutine; released by dumpTick
}

var dumpSess dumpSession

// setPendingSave hands a dumped save to the main thread (see pendingSave).
func (s *dumpSession) setPendingSave(save []byte, destPath, romPath string, lock *saveLock) {
	s.mu.Lock()
	s.pendingSave, s.pendingDest, s.pendingRom, s.pendingLock = save, destPath, romPath, lock
	s.mu.Unlock()
}

// takePendingSave returns the handed-over save once and clears it.
func (s *dumpSession) takePendingSave() (save []byte, destPath, romPath string, lock *saveLock) {
	s.mu.Lock()
	defer s.mu.Unlock()
	save, destPath, romPath, lock = s.pendingSave, s.pendingDest, s.pendingRom, s.pendingLock
	s.pendingSave, s.pendingDest, s.pendingRom, s.pendingLock = nil, "", "", nil
	return
}

// dumpSnapshot is a copy of the session state for the UI thread.
type dumpSnapshot struct {
	running    bool
	port       string
	kind       dumpKind
	saveLoaded bool
	verified   bool
	received   int
	total      int
	logs       []string
	done       bool
	savedPath  string
	title      string
	err        error
}

func (s *dumpSession) snapshot() dumpSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return dumpSnapshot{
		running: s.running, port: s.port,
		kind: s.kind, saveLoaded: s.saveLoaded, verified: s.verified,
		received: s.received, total: s.total,
		logs: append([]string(nil), s.logs...),
		done: s.done, savedPath: s.savedPath, title: s.title, err: s.err,
	}
}

func (s *dumpSession) onProgress(received, total int) {
	s.mu.Lock()
	s.received = received
	if total > 0 {
		s.total = total
	}
	s.mu.Unlock()
}

func (s *dumpSession) onLog(line string) {
	s.mu.Lock()
	s.logs = append(s.logs, strings.TrimRight(line, "\r\n"))
	s.mu.Unlock()
}

func (s *dumpSession) setDone(path, title string, err error) {
	s.mu.Lock()
	s.running = false
	s.done = true
	s.savedPath = path
	s.title = title
	s.err = err
	s.mu.Unlock()
}

// setSaveLoaded records whether the dumped save was loaded into the
// core (save dumps only; read by dumpTick for the confirmation text).
func (s *dumpSession) setSaveLoaded(v bool) {
	s.mu.Lock()
	s.saveLoaded = v
	s.mu.Unlock()
}

// setVerified records whether a restore's post-restore re-dump
// matched the sent bytes (restores only; read by dumpTick).
func (s *dumpSession) setVerified(v bool) {
	s.mu.Lock()
	s.verified = v
	s.mu.Unlock()
}

func (s *dumpSession) markUIHandled() {
	s.mu.Lock()
	s.uiDone = true
	s.mu.Unlock()
}

func (s *dumpSession) uiHandled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.uiDone
}

// dumpSessionBegin resets the session state for a new dump and returns
// the session context. It returns ok=false (releasing the save lock
// immediately) when a dump is already running. Shared by the plugin
// entry point (dumpStartPluginKind).
func dumpSessionBegin(portName string, kind dumpKind, expectedSize int, romPath, destPath string, saveLock *saveLock) (context.Context, bool) {
	dumpSess.mu.Lock()
	if dumpSess.running {
		dumpSess.mu.Unlock()
		if saveLock != nil {
			saveLock.Release()
		}
		return nil, false
	}
	dumpSess.running = true
	dumpSess.port = portName
	dumpSess.kind = kind
	dumpSess.expected = expectedSize
	dumpSess.savePath = destPath
	dumpSess.saveRomPath = romPath
	dumpSess.saveLoaded = false
	dumpSess.verified = false
	dumpSess.received = 0
	dumpSess.total = 0
	dumpSess.logs = nil
	dumpSess.done = false
	dumpSess.uiDone = false
	dumpSess.savedPath = ""
	dumpSess.title = ""
	dumpSess.err = nil
	ctx, cancel := context.WithCancel(context.Background())
	dumpSess.cancel = cancel
	dumpSess.mu.Unlock()
	return ctx, true
}

// dumpSaveParams is the validated input for a save dump (plugin),
// produced by dumpValidateSave.
type dumpSaveParams struct {
	expected int
	romPath  string
	destPath string
	header   []byte
	lock     *saveLock
}

// dumpValidateSave checks the preconditions for a save dump and
// returns the parameters (or false after showing the reason). Used by
// the plugin (dumpPluginBeginSave) save dumps. A ROM must be loaded
// (the save header supplies the filename and expected size), and the
// ROM must have save RAM.
func dumpValidateSave() (dumpSaveParams, bool) {
	var out dumpSaveParams
	if app.core == nil || app.romPath == "" {
		msgBox(app.hwnd, L("先にROMを読み込んでください。\nセーブデータの吸い出しは、現在読み込んでいるゲームのセーブを吸い出します。"), L("セーブデータの吸い出し"), MB_ICONERROR)
		return out, false
	}
	data, _, err := readROMFile(app.romPath)
	if err != nil {
		msgBox(app.hwnd, L("読み込んでいるROMを読み直せませんでした。\n")+err.Error(), L("セーブデータの吸い出し"), MB_ICONERROR)
		return out, false
	}
	size, ok := gbSRAMSizeForDump(data)
	if !ok {
		msgBox(app.hwnd, L("ROMヘッダのRAMサイズコードが不正です。セーブデータのサイズが分かりません。"), L("セーブデータの吸い出し"), MB_ICONERROR)
		return out, false
	}
	if size == 0 {
		msgBox(app.hwnd, L("このゲームにはセーブデータ（SRAM）がありません。"), L("セーブデータの吸い出し"), MB_ICONERROR)
		return out, false
	}
	base := strings.TrimSuffix(filepath.Base(app.romPath), filepath.Ext(app.romPath))
	dest := filepath.Join(app.exeDir, "saves", base+".sav")
	// Save lock, held for the whole dump (see dumpPluginRun): another
	// MusashiGB playing this game must not have the .sav replaced
	// under it, and its 3 s autosave must not overwrite the freshly
	// dumped file. Usually this process already holds it (the game
	// is open), so this is a reference-counted re-acquire.
	saveLock, err := acquireSaveLock(dest)
	if err != nil {
		if errors.Is(err, errSaveLockBusy) {
			msgBox(app.hwnd, L("このセーブは別のムサシが使っています"), L("セーブデータの吸い出し"), MB_ICONERROR)
			return out, false
		}
		logf("save lock %s: %v (continuing unlocked)", dest, err)
		saveLock = nil
	}
	return dumpSaveParams{expected: size, romPath: app.romPath, destPath: dest, header: data[:0x150], lock: saveLock}, true
}

// dumpRestoreParams is the validated input for a save restore
// (built-in or plugin), produced by dumpValidateRestore.
type dumpRestoreParams struct {
	save     []byte
	romPath  string
	destPath string
	header   []byte
	lock     *saveLock
}

// dumpValidateRestore checks the preconditions for a save restore
// and, after a confirmation dialog, returns the parameters (or false
// when the restore cannot start). Shared by the plugin
// (dumpPluginBeginRestore) restores: a ROM must be loaded, MBC6
// restores are refused (double protection — the DLL also refuses
// them), TAMA5/HuC3 restores are refused (the firmware does not
// write them yet), the ROM must have save RAM, and saves/<rom>.sav
// must exist.
func dumpValidateRestore() (dumpRestoreParams, bool) {
	var out dumpRestoreParams
	if app.core == nil || app.romPath == "" {
		msgBox(app.hwnd, L("先にROMを読み込んでください。\nセーブデータの書き戻しは、現在読み込んでいるゲームのセーブをカートリッジに書き戻します。"), L("セーブデータの書き戻し"), MB_ICONERROR)
		return out, false
	}
	data, _, err := readROMFile(app.romPath)
	if err != nil {
		msgBox(app.hwnd, L("読み込んでいるROMを読み直せませんでした。\n")+err.Error(), L("セーブデータの書き戻し"), MB_ICONERROR)
		return out, false
	}
	if len(data) > 0x147 && data[0x147] == 32 {
		msgBox(app.hwnd, L("MBC6 カートのセーブ書き戻しは未対応です。\nMBC6 のセーブはフラッシュ書き込みが必要で、転送が途中で止まると復旧できないため、書き戻しはできません（吸い出しはできます）。"), L("セーブデータの書き戻し"), MB_ICONERROR)
		return out, false
	}
	if isGBMemoryMenuDump(data) {
		msgBox(app.hwnd, L("GB メモリカートリッジのセーブ書き戻しは未対応です。\nGB メモリのセーブは中のゲームごとに分けて使われていて、書き戻しにはまだ確かめていない手順が要るため、書き戻しはできません（吸い出しはできます）。"), L("セーブデータの書き戻し"), MB_ICONERROR)
		return out, false
	}
	if len(data) > 0x147 && (data[0x147] == 0xFD || data[0x147] == 0xFE) {
		msgBox(app.hwnd, L("TAMA5・HuC3 カートのセーブ書き戻しは未対応です。\nファームウェアが書き込みにまだ対応していないため、書き戻しはできません（吸い出しはできます）。"), L("セーブデータの書き戻し"), MB_ICONERROR)
		return out, false
	}
	size, ok := gbSRAMSizeForDump(data)
	if !ok {
		msgBox(app.hwnd, L("ROMヘッダのRAMサイズコードが不正です。セーブデータのサイズが分かりません。"), L("セーブデータの書き戻し"), MB_ICONERROR)
		return out, false
	}
	if size == 0 {
		msgBox(app.hwnd, L("このゲームにはセーブデータ（SRAM）がありません。"), L("セーブデータの書き戻し"), MB_ICONERROR)
		return out, false
	}
	savPath := savePath()
	// 書き戻しの前に、遊んでいるゲームの最新のセーブをファイルへ
	// 保存する。3 秒ごとの自動保存があるが、進行直後に書き戻すと
	// ファイルがまだ古い（最大 3 秒）ため、書き戻しは必ず最新の
	// セーブを使う。writeSRAM は app.core が nil なら何もしない
	// ので安全（この関数は先頭で app.core==nil を弾いている）。
	writeSRAM()
	raw, err := os.ReadFile(savPath)
	if err != nil {
		msgBox(app.hwnd, fmt.Sprintf(L("セーブファイルが見つかりません。\n%s\n先にゲームを遊ぶか、セーブデータを吸い出してください。"), savPath), L("セーブデータの書き戻し"), MB_ICONERROR)
		return out, false
	}
	save, err := dumpSaveDataForRestore(raw, data, size)
	if err != nil {
		msgBox(app.hwnd, err.Error(), L("セーブデータの書き戻し"), MB_ICONERROR)
		return out, false
	}
	title := gbTitle(data)
	if title == "" {
		title = app.romBase
	}
	var b strings.Builder
	fmt.Fprintf(&b, L("「%s」のセーブデータ（%d バイト）をカートリッジに書き戻します。\n\n"), title, len(save))
	b.WriteString(L("カートの現在のセーブデータは上書きされます（書き戻し前に吸い出して .sav.bak に退避します）。\n"))
	if len(raw) != len(save) {
		b.WriteString(L("セーブファイルの時計情報（RTC トレーラー）は書き戻せません。ゲーム内時計はリスタートします。\n"))
	}
	if len(data) > 0x147 && data[0x147] == 34 {
		b.WriteString(L("MBC7 のカートでは、書き込み前に EEPROM 全体が消去されます。\n"))
	}
	b.WriteString(L("書き戻し中はカートリッジを抜いたり、電源を切ったりしないでください。\n\n書き戻しますか？"))
	if !msgBoxLose(app.hwnd, b.String(), L("セーブデータの書き戻し")) {
		return out, false
	}
	// Save lock, held for the whole restore (see dumpPluginRun): another
	// MusashiGB playing this game must not replace the .sav while
	// it is being written back to the cartridge.
	saveLock, err := acquireSaveLock(savPath)
	if err != nil {
		if errors.Is(err, errSaveLockBusy) {
			msgBox(app.hwnd, L("このセーブは別のムサシが使っています"), L("セーブデータの書き戻し"), MB_ICONERROR)
			return out, false
		}
		logf("save lock %s: %v (continuing unlocked)", savPath, err)
		saveLock = nil
	}
	return dumpRestoreParams{save: save, romPath: app.romPath, destPath: savPath, header: data[:0x150], lock: saveLock}, true
}

// dumpCancel asks a running dump to stop. The session returns
// errDumpCancelled; dumpTick() stays silent for a user-initiated
// cancel.
func dumpCancel() {
	dumpSess.mu.Lock()
	cancel := dumpSess.cancel
	dumpSess.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// dumpSaveFile writes a dumped save to destPath, backing the existing
// .sav up to .sav.bak first (same pattern as loadState in main.go: a
// save dump replaces the existing .sav). It then loads the dumped
// save into the core with emu_sram_load — but only when the ROM the
// save belongs to is still loaded (the user may have loaded another
// ROM mid-dump). MAIN THREAD ONLY (dumpTick): the core is not
// thread-safe, and the 3 s writeSRAM autosave runs on the main thread
// too, so the file write, the core load and the autosave can never
// interleave. The .sav is written like writeSRAM does (.tmp, then
// rename), so a crash mid-write leaves the old file whole.
// Returns whether the core load happened.
func dumpSaveFile(save []byte, destPath, romPath string) (bool, error) {
	if len(save) == 0 {
		return false, errors.New("セーブデータが空です")
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
		return false, err
	}
	if cur, err := os.ReadFile(destPath); err == nil && len(cur) > 0 {
		if err := os.WriteFile(destPath+".bak", cur, 0644); err != nil {
			return false, fmt.Errorf("既存セーブのバックアップに失敗しました: %w", err)
		}
	}
	if err := writeFileAtomic(destPath, save); err != nil {
		return false, err
	}
	if app.core != nil && app.romPath == romPath {
		app.core.Call("emu_sram_load", uintptr(unsafe.Pointer(&save[0])), uintptr(len(save)))
		return true, nil
	}
	return false, nil
}

// dumpSaveUnique writes the ROM to <exeDir>/roms/<base><ext>, adding a
// " (2)", " (3)", ... suffix when the name is taken — a dump never
// overwrites an existing file. The extension follows the cartridge
// type: .gbc for CGB, .gb otherwise.
func dumpSaveUnique(rom []byte, base string, cgb bool) (string, error) {
	ext := ".gb"
	if cgb {
		ext = ".gbc"
	}
	dir := filepath.Join(app.exeDir, "roms")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	for i := 0; i < 100; i++ {
		name := base + ext
		if i > 0 {
			name = fmt.Sprintf("%s (%d)%s", base, i+1, ext)
		}
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); os.IsNotExist(err) {
			if err := os.WriteFile(path, rom, 0644); err != nil {
				return "", err
			}
			return path, nil
		}
	}
	return "", fmt.Errorf("保存先の空きファイル名が見つかりません（%s）", base+ext)
}

// dumpTick runs on the main thread once per run() iteration: it
// refreshes the dump window's progress bar / status / log, and when
// the session reaches a terminal state it performs the UI actions
// exactly once — loadROM on a ROM-dump success, a confirmation
// message on a save-dump success (the save is already loaded into
// the core by the dump goroutine), a message box on failure (silent
// for a user-initiated cancel).

// dumpDialogOwner returns the dump window as dialog owner when it
// exists, so completion dialogs stay above it instead of appearing
// behind Explorer; falls back to the main window.
func dumpDialogOwner() uintptr {
	if app.dumpWin != 0 {
		return app.dumpWin
	}
	return app.hwnd
}

func dumpTick() {
	snap := dumpSess.snapshot()
	if app.dumpWin != 0 {
		dumpRefreshWindow(snap)
	}
	if !snap.done || dumpSess.uiHandled() {
		return
	}
	dumpSess.markUIHandled()
	if snap.err != nil {
		if errors.Is(snap.err, errDumpCancelled) {
			logf("dump: cancelled by user")
			return
		}
		if snap.kind == dumpKindMuppi {
			return // Muppi shows the result in its own window
		}
		title := L("ROM吸い出し")
		switch snap.kind {
		case dumpKindSave:
			title = L("セーブデータの吸い出し")
		case dumpKindRestore:
			title = L("セーブデータの書き戻し")
		case dumpKindFlashPrep, dumpKindFlashWrite:
			title = L("GB メモリに書く")
		}
		msgBox(dumpDialogOwner(), snap.err.Error(), title, MB_ICONERROR)
		return
	}
	if snap.kind == dumpKindMuppi {
		return // Muppi shows the result in its own window
	}
	if snap.kind == dumpKindFlashPrep || snap.kind == dumpKindFlashWrite {
		muppiTick(snap)
		return
	}
	if snap.kind == dumpKindSave {
		// 100%: the save is dumped. Write the .sav and load it into
		// the core HERE, on the main thread (see pendingSave), then
		// release the save lock the dump goroutine handed over.
		// Do NOT load the ROM (it is already loaded).
		save, destPath, romPath, lock := dumpSess.takePendingSave()
		loaded, err := dumpSaveFile(save, destPath, romPath)
		if lock != nil {
			lock.Release()
		}
		if err != nil {
			logf("dump save: save failed: %v", err)
			msgBox(dumpDialogOwner(), fmt.Sprintf(L("セーブデータの保存に失敗しました: %v"), err), L("セーブデータの吸い出し"), MB_ICONERROR)
			return
		}
		logf("dump save: saved %s (%d bytes, loaded into core: %v)", destPath, len(save), loaded)
		if loaded {
			if app.p2 != nil {
				// 通信プレイ中はリセットを出さない。1P だけリセット
				// するとリンクが壊れるため。今までどおりの表示にし、
				// リセットは出さない（次に ROM を開いたときに反映）。
				msgBox(dumpDialogOwner(), fmt.Sprintf(L("セーブデータを吸い出して、読み込んでいるゲームに反映しました（%d バイト）。\n%s"), snap.received, snap.savedPath), L("セーブデータの吸い出し"), MB_ICONINFORMATION)
			} else if msgBoxYesNo(dumpDialogOwner(), fmt.Sprintf(L("セーブデータを吸い出しました（%d バイト）。\nゲームは起動したときにセーブを読み込むため、今のままでは吸い出したセーブは反映されません。\nゲームをリセットして、吸い出したセーブで始めますか？"), snap.received), L("セーブデータの吸い出し")) {
				// リセット：idReset と同じ手順だが writeSRAM() は
				// 呼ばない。dumpSaveFile が書いたばかりのファイルを
				// 同じ内容で上書きするだけの無駄な書き込みになるため。
				app.core.Call("emu_reset")
				mobileReset()
				tiltReset(1)         // extension carts: re-take the level (neutral)
				filterResetAll()     // plugin filters: forget the previous screen
				dbgInvalidateMem()   // new game state: no false "changed" bytes
				audioLogInvalidate() // new game state: no false changes in the audio log
				showOSD(L("リセットしました"))
			} else {
				msgBox(dumpDialogOwner(), fmt.Sprintf(L("セーブデータを吸い出しました（%d バイト）。\n%s\nファイルは更新済みです。次に ROM を開いたときに反映されます。"), snap.received, snap.savedPath), L("セーブデータの吸い出し"), MB_ICONINFORMATION)
			}
		} else {
			msgBox(dumpDialogOwner(), fmt.Sprintf(L("セーブデータを吸い出しました（%d バイト）。\n%s\n吸い出し中に別のROMが読み込まれたため、ゲームへの反映はしていません。ROMを開き直すと反映されます。"), snap.received, snap.savedPath), L("セーブデータの吸い出し"), MB_ICONINFORMATION)
		}
		return
	}
	if snap.kind == dumpKindRestore {
		// 100%: the save was written to the cart and the post-write
		// re-dump matched every byte sent. The .sav file on disk is
		// unchanged (it was only read) and the cart's previous save
		// is in .sav.bak.
		msgBox(dumpDialogOwner(), fmt.Sprintf(L("セーブデータをカートリッジに書き戻しました（%d バイト）。\n書き戻し後の確認（再吸い出し・全バイト比較）も一致しました。\nカートの以前のセーブは %s.bak に退避してあります。"), snap.received, snap.savedPath), L("セーブデータの書き戻し"), MB_ICONINFORMATION)
		return
	}
	// 100%: the dump is complete.
	if app.core == nil {
		// No game open: open the dumped ROM right away (as before).
		loadROM(snap.savedPath)
		return
	}
	// A game is open (link play included): ask before closing it.
	// loadROM closes the current game — and ends link play via
	// closeROM -> stopLink — so opening now would drop the player
	// out of the game, or out of a link match, without warning.
	// Single-instance means there is no second MusashiGB to dump
	// with, so this prompt is the escape hatch. The buttons are the
	// system Yes/No (msgBoxYesNo): Yes opens the ROM, No leaves
	// the game running and remembers the ROM in the recent list.
	if msgBoxYesNo(dumpDialogOwner(), fmt.Sprintf(L("ROM を吸い出しました（%s）。今すぐ開きますか？\n開くと、今のゲームを閉じます（通信プレイ中なら通信も終了します）。"), snap.savedPath), L("ROM吸い出し")) {
		loadROM(snap.savedPath)
	} else {
		// The ROM is already saved; remember it so it can be
		// opened from the recent list.
		addRecent(snap.savedPath)
	}
}
