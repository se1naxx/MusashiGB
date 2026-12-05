//go:build windows

package main

// Native GB ROM dumping (UI Phase 7) — talks to 作者's CheapDumperJP
// hardware (Arduino PRO MEGA2560 + CH340 USB-serial) directly over a
// COM port. No Python is involved: the packet protocol lives in
// dumpproto.go (clean-room Go reimplementation of the wire format).
// v0.7.3.1 adds save-data (SRAM) dumping: the same window, a
// "セーブ吸い出し" button, saves/<rom>.sav (old .sav -> .sav.bak),
// loaded into the core on success. Requires the reflashed Arduino
// firmware (read-only; no restore/write-back).
//
// Threading: the serial I/O runs in a goroutine (runDumpSession blocks
// on reads); the UI is only touched from the main thread, via
// dumpTick(), which run() calls once per iteration. The goroutine
// only validates the dump and saves the file, then hands the result
// to the main thread through the mutex-guarded dumpSess state.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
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

// dumpDisplay is the combo-box text for a port.
func (p dumpPortInfo) dumpDisplay() string {
	if p.Friendly != "" {
		return p.Friendly
	}
	if p.CH340 {
		return p.Name + " (CH340)"
	}
	return p.Name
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
	pendingLock *saveLock // the save lock, handed over by dumpRun; released by dumpTick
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

// dumpStart begins a ROM dump on the given COM port. No-op while a
// dump is already running. The 2 s Arduino-reset wait and the whole
// session run in a goroutine; dumpTick() on the main thread picks up
// the result.
func dumpStart(portName string) {
	dumpStartKind(portName, dumpKindROM, 0, "", "", nil, nil, nil)
}

// dumpStartSave begins a save-data dump on the given COM port for the
// currently loaded ROM (expectedSize from gbSRAMSize on its header,
// header is the ROM's first 0x150 bytes, for the session's
// PROGRESS-total checks). No-op while a dump is already running.
func dumpStartSave(portName string, expectedSize int, romPath, destPath string, header []byte, saveLock *saveLock) {
	dumpStartKind(portName, dumpKindSave, expectedSize, romPath, destPath, header, nil, saveLock)
}

// dumpStartRestore begins a save-data restore on the given COM port:
// the trailer-stripped bytes of saves/<rom>.sav (save) are sent to
// the cartridge in the slot. The session first dumps the cart's
// current save to .sav.bak (retreat), then restores, then verifies by
// re-dumping. No-op while a dump is already running.
func dumpStartRestore(portName string, save []byte, romPath, destPath string, header []byte, saveLock *saveLock) {
	dumpStartKind(portName, dumpKindRestore, len(save), romPath, destPath, header, save, saveLock)
}

// dumpSessionBegin resets the session state for a new dump and returns
// the session context. It returns ok=false (releasing the save lock
// immediately) when a dump is already running. Shared by the built-in
// (dumpStartKind) and plugin (dumpStartPluginKind) entry points.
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

// dumpStartKind is the shared entry point: it resets the session
// state and runs dumpRun in a goroutine. saveLock (save dumps and
// restores only, nil otherwise) is held for the whole session and
// released when dumpRun returns; if a dump is already running the
// lock is released immediately instead.
func dumpStartKind(portName string, kind dumpKind, expectedSize int, romPath, destPath string, header []byte, restoreData []byte, saveLock *saveLock) {
	ctx, ok := dumpSessionBegin(portName, kind, expectedSize, romPath, destPath, saveLock)
	if !ok {
		return
	}
	go dumpRun(ctx, portName, kind, expectedSize, romPath, destPath, header, restoreData, saveLock)
}

// dumpSaveParams is the validated input for a save dump (built-in or
// plugin), produced by dumpValidateSave.
type dumpSaveParams struct {
	expected int
	romPath  string
	destPath string
	header   []byte
	lock     *saveLock
}

// dumpValidateSave checks the preconditions for a save dump and
// returns the parameters (or false after showing the reason). Used by
// the built-in (dumpBeginSave) and plugin (dumpPluginBeginSave) save
// dumps. A ROM must be loaded (the save header supplies the filename
// and expected size), and the ROM must have save RAM.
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
	size, ok := gbSRAMSize(data)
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
	// Save lock, held for the whole dump (see dumpRun): another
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
// when the restore cannot start). Shared by the built-in
// (dumpBeginRestore) and plugin (dumpPluginBeginRestore) restores: a
// ROM must be loaded, MBC6 restores are refused (double protection —
// the DLL also refuses them), the ROM must have save RAM, and
// saves/<rom>.sav must exist.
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
	size, ok := gbSRAMSize(data)
	if !ok {
		msgBox(app.hwnd, L("ROMヘッダのRAMサイズコードが不正です。セーブデータのサイズが分かりません。"), L("セーブデータの書き戻し"), MB_ICONERROR)
		return out, false
	}
	if size == 0 {
		msgBox(app.hwnd, L("このゲームにはセーブデータ（SRAM）がありません。"), L("セーブデータの書き戻し"), MB_ICONERROR)
		return out, false
	}
	savPath := savePath()
	raw, err := os.ReadFile(savPath)
	if err != nil {
		msgBox(app.hwnd, fmt.Sprintf(L("セーブファイルが見つかりません。\n%s\n先にゲームを遊ぶか、セーブデータを吸い出してください。"), savPath), L("セーブデータの書き戻し"), MB_ICONERROR)
		return out, false
	}
	save, err := dumpSaveDataForRestore(raw, size)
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
	if !msgBoxYesNo(app.hwnd, b.String(), L("セーブデータの書き戻し")) {
		return out, false
	}
	// Save lock, held for the whole restore (see dumpRun): another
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

// dumpBeginSave validates the preconditions for a save dump and
// starts it on the given COM port: a ROM must be loaded (the save
// belongs to it — its header supplies the filename and expected
// size), and the ROM must have save RAM. Shows a message box and
// returns false when the dump cannot start. Called from the dump
// window's save button and the "セーブデータの吸い出し" menu item.
func dumpBeginSave(portName string) bool {
	params, ok := dumpValidateSave()
	if !ok {
		return false
	}
	dumpStartSave(portName, params.expected, params.romPath, params.destPath, params.header, params.lock)
	return true
}

// dumpSaveMenuAction is the "セーブデータの吸い出し" menu item: it
// opens the dump window (so the COM port is visible) and starts a
// save dump on the selected port.
func dumpSaveMenuAction() {
	openDumpWindow()
	port := dumpSelectedPort()
	if port == "" {
		msgBox(app.hwnd, L("COM ポートが見つかりません。吸い出し機を接続して「更新」を押してください。"), L("セーブデータの吸い出し"), MB_ICONERROR)
		return
	}
	app.cfg.DumpPort = port
	saveConfig(filepath.Join(app.exeDir, "config.ini"), app.cfg)
	dumpBeginSave(port)
}

// dumpBeginRestore validates the preconditions for a save restore
// and, after a confirmation dialog, starts it on the given COM port:
// a ROM must be loaded (the save belongs to it — its header supplies
// the expected size and the MBC6 rejection), and saves/<rom>.sav
// must exist. The dialog shows the game title and byte count and
// warns that the cartridge's current save will be overwritten (and,
// for MBC7, erased first). Returns false when the restore cannot
// start. Called from the dump window's restore button and the
// "セーブデータの書き戻し" menu item.
func dumpBeginRestore(portName string) bool {
	params, ok := dumpValidateRestore()
	if !ok {
		return false
	}
	dumpStartRestore(portName, params.save, params.romPath, params.destPath, params.header, params.lock)
	return true
}

// dumpRestoreMenuAction is the "セーブデータの書き戻し" menu item:
// it opens the dump window (so the COM port is visible) and starts a
// save restore on the selected port.
func dumpRestoreMenuAction() {
	openDumpWindow()
	port := dumpSelectedPort()
	if port == "" {
		msgBox(app.hwnd, L("COM ポートが見つかりません。吸い出し機を接続して「更新」を押してください。"), L("セーブデータの書き戻し"), MB_ICONERROR)
		return
	}
	app.cfg.DumpPort = port
	saveConfig(filepath.Join(app.exeDir, "config.ini"), app.cfg)
	dumpBeginRestore(port)
}

// dumpCancel asks a running dump to stop. The session sends ABORT to
// the device and returns errDumpCancelled; dumpTick() stays silent
// for a user-initiated cancel.
func dumpCancel() {
	dumpSess.mu.Lock()
	cancel := dumpSess.cancel
	dumpSess.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func dumpRun(ctx context.Context, portName string, kind dumpKind, expectedSize int, romPath, destPath string, header []byte, restoreData []byte, saveLock *saveLock) {
	// The save lock is held for the whole session (no check-then-act
	// gap): another MusashiGB cannot replace the .sav while this
	// dump / restore runs. Released on every return path.
	defer func() {
		if saveLock != nil {
			saveLock.Release()
		}
	}()
	port, err := serial.Open(portName, &serial.Mode{
		BaudRate: dumpBaud, DataBits: 8,
		Parity: serial.NoParity, StopBits: serial.OneStopBit,
	})
	if err != nil {
		logf("dump: open %s failed: %v", portName, err)
		dumpSess.setDone("", "", fmt.Errorf("COM ポート %s を開けませんでした: %v", portName, err))
		return
	}
	defer port.Close()

	// The Arduino resets when the port is opened; wait it out (the
	// Python host sleeps 2 s here). Abort the wait on cancel.
	select {
	case <-ctx.Done():
		dumpSess.setDone("", "", errDumpCancelled)
		return
	case <-time.After(dumpOpenDelay):
	}

	if kind == dumpKindSave {
		if save := dumpRunSave(ctx, port, expectedSize, romPath, destPath, header); save != nil {
			// The main thread writes the .sav (dumpTick); the save lock
			// stays held until then, so it moves with the bytes.
			dumpSess.setPendingSave(save, destPath, romPath, saveLock)
			saveLock = nil // not released by the deferred func
			base := strings.TrimSuffix(filepath.Base(romPath), filepath.Ext(romPath))
			dumpSess.setDone(destPath, base, nil)
		}
		return
	}
	if kind == dumpKindRestore {
		dumpRunRestore(ctx, port, header, restoreData, romPath, destPath)
		return
	}
	rom, err := runDumpSession(ctx, port, dumpCallbacks{
		onProgress: dumpSess.onProgress,
		onLog:      dumpSess.onLog,
	})
	if err != nil {
		logf("dump: session failed: %v", err)
		dumpSess.setDone("", "", err)
		return
	}
	// The device does not stop on a bad cart (it only logs
	// "HEADER CHECKSUM ERROR"), so the host validates here.
	if err := validateGBHeader(rom); err != nil {
		logf("dump: header validation failed: %v", err)
		dumpSess.setDone("", "", fmt.Errorf("吸い出したデータが正しいROMではありません。%v", err))
		return
	}
	// F1 (dump_verify_v0711.md): defence in depth with the session's
	// COMPLETE length check — a short dump must never be saved.
	if sz, ok := gbROMSize(rom); ok && len(rom) != sz {
		logf("dump: ROM length mismatch %d != %d", len(rom), sz)
		dumpSess.setDone("", "", fmt.Errorf("受信サイズがヘッダの ROM サイズと合いません（受信 %d バイト、想定 %d バイト）。吸い出しが途中で止まっている可能性があります", len(rom), sz))
		return
	}
	title := gbTitle(rom)
	name := sanitizeROMName(title)
	path, err := dumpSaveUnique(rom, name, gbIsCGB(rom))
	if err != nil {
		logf("dump: save failed: %v", err)
		dumpSess.setDone("", "", fmt.Errorf("ROMの保存に失敗しました: %v", err))
		return
	}
	logf("dump: saved %s (%d bytes, title %q)", path, len(rom), title)
	dumpSess.setDone(path, title, nil)
}

// dumpRunSave is the save-dump half of dumpRun: it runs the save
// session (the session enforces the exact expected size — see
// runSaveDumpSessionHeader) and returns the dumped bytes (nil on
// failure, with the session already marked done). It does NOT write
// the .sav or touch the core: dumpTick does that on the main thread.
func dumpRunSave(ctx context.Context, port io.ReadWriter, expectedSize int, romPath, destPath string, header []byte) []byte {
	save, err := runSaveDumpSessionHeader(ctx, port, header, dumpCallbacks{
		onProgress: dumpSess.onProgress,
		onLog:      dumpSess.onLog,
	})
	if err != nil {
		logf("dump save: session failed: %v", err)
		dumpSess.setDone("", "", err)
		return nil
	}
	// MBC7: the header cannot tell a 256-byte EEPROM from a 512-byte
	// one (gbSRAMSize guesses 512), and the session already accepts
	// either size (v0.7.14, dumpproto.go). Accept either size here
	// too (acceptSaveSize), or this defence-in-depth check rejects
	// a valid 256-byte save when the firmware sends no PROGRESS
	// packet (Korokoro Kirby on real hardware, v0.7.14).
	if len(save) == 0 || !acceptSaveSize(header, expectedSize, len(save)) {
		// Defence in depth: the session already enforces the size.
		logf("dump save: size mismatch %d != %d", len(save), expectedSize)
		dumpSess.setDone("", "", fmt.Errorf("セーブデータのサイズが合いません（受信 %d バイト、想定 %d バイト）。古いファームウェアはセーブ吸い出しに対応しておらず ROM を送っている可能性があります。Arduino のファームウェアを更新してください", len(save), expectedSize))
		return nil
	}
	// RTC carts (MBC3+TIMER, incl. MBC30): the device can also dump
	// the clock (FILE_TYPE_RTC, 5 bytes in MBC3 register order).
	// Append the 48-byte RTC trailer the core expects, so the dumped
	// .sav restores the in-game clock (emu_sram_load reads the
	// trailer and catches up the closed time). This runs on the same
	// open port, still inside the save lock held by dumpRun. A
	// failed RTC dump is not fatal: the save is still written
	// without the trailer (the in-game clock restarts, same as after
	// a restore).
	if gbHasRTC(header) {
		rtc, err := runRTCDumpSession(ctx, port, dumpCallbacks{
			onLog: dumpSess.onLog,
		})
		if err != nil {
			logf("dump save: RTC dump failed, saving without clock: %v", err)
		} else if trailer, err := dumpRTCTrailer(rtc, time.Now().Unix()); err != nil {
			logf("dump save: RTC trailer build failed: %v", err)
		} else {
			save = append(save, trailer...)
			dumpSess.onProgress(len(save), len(save))
			logf("dump save: RTC clock dumped, .sav is %d bytes", len(save))
		}
	}
	logf("dump save: received %d bytes; writing %s on the main thread", len(save), destPath)
	return save
}

// dumpRunRestore is the save-restore half of dumpRun. It runs three
// sessions back to back on the same open port (each does its own
// IDENTIFY handshake):
//  1. Retreat: dump the cartridge's current save and store it as
//     saves/<rom>.sav.bak. If this fails the restore never starts —
//     never overwrite a cart save that cannot be backed up.
//  2. Restore: send the .sav bytes (RTC trailer already stripped) to
//     the cart (runSaveRestoreSession).
//  3. Verify (protocol spec §6-2, mandatory): dump the save again
//     and compare every byte with what was sent. On mismatch the
//     re-dumped bytes are kept as <dest>.verify for inspection and
//     the restore is reported as failed. On success the .sav file on
//     disk is untouched (it was only read) and the core keeps the
//     save it already has loaded.
func dumpRunRestore(ctx context.Context, port io.ReadWriter, header, save []byte, romPath, destPath string) {
	cb := dumpCallbacks{
		onProgress: dumpSess.onProgress,
		onLog:      dumpSess.onLog,
	}
	// 1. Retreat: the cart's current save -> .sav.bak.
	backup, err := runSaveDumpSessionHeader(ctx, port, header, cb)
	if err != nil {
		logf("dump restore: backup dump failed: %v", err)
		dumpSess.setDone("", "", fmt.Errorf("退避のためのセーブ吸い出しに失敗したため、書き戻しを開始しませんでした。%v", err))
		return
	}
	bakPath := destPath + ".bak"
	if err := os.WriteFile(bakPath, backup, 0644); err != nil {
		logf("dump restore: backup save failed: %v", err)
		dumpSess.setDone("", "", fmt.Errorf("カートのセーブの退避（%s への保存）に失敗したため、書き戻しを開始しませんでした: %v", bakPath, err))
		return
	}
	logf("dump restore: backed up cart save to %s (%d bytes)", bakPath, len(backup))
	// 2. Restore.
	sent, err := runSaveRestoreSession(ctx, port, header, save, cb)
	if err != nil {
		logf("dump restore: session failed: %v", err)
		dumpSess.setDone("", "", err)
		return
	}
	// 3. Verify by re-dumping and comparing every byte. For MBC7
	// the re-dump size is the device's 256/512 total, which is the
	// same size the restore session confirmed (sent).
	verify, err := runSaveDumpSessionHeader(ctx, port, header, cb)
	if err != nil {
		logf("dump restore: verify dump failed: %v", err)
		dumpSess.setDone("", "", fmt.Errorf("書き戻しは完了しましたが、確認のための再吸い出しに失敗しました（%v）。カートのセーブが正しく書けたか確認できていません。退避したセーブは %s にあります", err, bakPath))
		return
	}
	if len(verify) != sent || !bytes.Equal(verify, save[:sent]) {
		verifyPath := destPath + ".verify"
		_ = os.WriteFile(verifyPath, verify, 0644)
		logf("dump restore: verify mismatch (re-dumped %d bytes, sent %d bytes)", len(verify), sent)
		dumpSess.setDone("", "", fmt.Errorf("書き戻し後の確認で不一致がありました（送信 %d バイト、再吸い出し %d バイト）。カートのセーブが正しく書けていない可能性があります。再吸い出したデータは %s に残してあります。退避したセーブは %s にあります", sent, len(verify), verifyPath, bakPath))
		return
	}
	base := strings.TrimSuffix(filepath.Base(romPath), filepath.Ext(romPath))
	logf("dump restore: restored %s (%d bytes, verified)", destPath, sent)
	dumpSess.setVerified(true)
	dumpSess.setDone(destPath, base, nil)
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
	tmp := destPath + ".tmp"
	if err := os.WriteFile(tmp, save, 0644); err != nil {
		return false, err
	}
	if err := os.Rename(tmp, destPath); err != nil {
		os.Remove(tmp)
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
		title := L("ROM吸い出し")
		switch snap.kind {
		case dumpKindSave:
			title = L("セーブデータの吸い出し")
		case dumpKindRestore:
			title = L("セーブデータの書き戻し")
		}
		msgBox(app.hwnd, snap.err.Error(), title, MB_ICONERROR)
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
			msgBox(app.hwnd, fmt.Sprintf(L("セーブデータの保存に失敗しました: %v"), err), L("セーブデータの吸い出し"), MB_ICONERROR)
			return
		}
		logf("dump save: saved %s (%d bytes, loaded into core: %v)", destPath, len(save), loaded)
		if loaded {
			msgBox(app.hwnd, fmt.Sprintf(L("セーブデータを吸い出して、読み込んでいるゲームに反映しました（%d バイト）。\n%s"), snap.received, snap.savedPath), L("セーブデータの吸い出し"), MB_ICONINFORMATION)
		} else {
			msgBox(app.hwnd, fmt.Sprintf(L("セーブデータを吸い出しました（%d バイト）。\n%s\n吸い出し中に別のROMが読み込まれたため、ゲームへの反映はしていません。ROMを開き直すと反映されます。"), snap.received, snap.savedPath), L("セーブデータの吸い出し"), MB_ICONINFORMATION)
		}
		return
	}
	if snap.kind == dumpKindRestore {
		// 100%: the save was written to the cart and the post-write
		// re-dump matched every byte sent. The .sav file on disk is
		// unchanged (it was only read) and the cart's previous save
		// is in .sav.bak.
		msgBox(app.hwnd, fmt.Sprintf(L("セーブデータをカートリッジに書き戻しました（%d バイト）。\n書き戻し後の確認（再吸い出し・全バイト比較）も一致しました。\nカートの以前のセーブは %s.bak に退避してあります。"), snap.received, snap.savedPath), L("セーブデータの書き戻し"), MB_ICONINFORMATION)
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
	if msgBoxYesNo(app.hwnd, fmt.Sprintf(L("ROM を吸い出しました（%s）。今すぐ開きますか？\n開くと、今のゲームを閉じます（通信プレイ中なら通信も終了します）。"), snap.savedPath), L("ROM吸い出し")) {
		loadROM(snap.savedPath)
	} else {
		// The ROM is already saved; remember it so it can be
		// opened from the recent list.
		addRecent(snap.savedPath)
	}
}
