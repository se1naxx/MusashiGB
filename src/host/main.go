//go:build windows

package main

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

func init() { runtime.LockOSThread() }

const appName = "MusashiGB"

// menu command IDs
const (
	idOpen = 100 + iota
	idReset
	idClose
	idExit
	idOpenRomDir
	idOpenSaveDir
	idOpenLogDir
	// idPickRom was here (File > "roms フォルダから選ぶ...") until
	// 0.8.7 fix33 retired the picker: the sidebar lists the ROMs now.
	// idOpenElsewhere was here (File > "別の場所から ROM を開く...")
	// until 0.8.7 fix35 retired it: File > "roms フォルダを開く"
	// opens Explorer, so a ROM outside roms/ opens from there.
)
const (
	idStateSave        = 200
	idStateLoad        = 201
	idSlotBase         = 210 // +1..9
	idSizeBase         = 300 // +1..6
	idFull             = 310
	idFilterBase       = 320
	idFilterPluginBase = 900 // +0..N (filter plugin variants, 0.8.6)
	idPalBase          = 330
	idGhost            = 340 // unused
	idGhostBase        = 350
	idHwBase           = 353 // +0..6 (hardware model: auto, dmg0, dmg, mgb, sgb, sgb2, cgb; Core Phase 7)
	idColorCorr        = 341
	idPopReduce        = 342
	idForceDMG         = 343
	idBootAnim         = 344
	idLinkStart        = 345
	idLinkStop         = 346
	idPad1Settings     = 347 // unified input settings dialog for 1P (0.8.7)
	idPad2Settings     = 348 // unified input settings dialog for 2P (0.8.7)
	idTiltCalib        = 363 // tilt calibration dialog (cart API v1, 0.8.1)
	idSGBBorderBase    = 364 // +0..1 (SGB frame source: game's border / original border; fix25, 0.8.7.2)
	idLinkAudioBase    = 360 // +0..2
	idPad3Settings     = 376 // 3P / 4P (SGB multiplayer, seats.go)
	idPad4Settings     = 377
	idSGBMenu          = 378 // the SGB menu (L+R)
	idSeatsBase        = 380 // +0..2 (seatsChoices)
	idLangJa           = 370
	idLangEn           = 371
	idPause            = 400
	idFast             = 401
	idMute             = 402
	idVolDialog        = 410 // 音量スライダー（モデルレスウィンドウ）を開く
	idPluginBase       = 500
	idPluginDir        = 590
	idPluginInfo       = 591 // プラグイン情報... (all four sections, 0.8.3)
	idMuppi            = 592 // ムッピー（GB メモリの書き込み）... (2026-12-18)
	idMuppiRestore     = 593 // GB メモリを控えから戻す... (2026-12-19)
	idToolBase         = 570 // +0..N (tool plugins, plugins/tool_*.dll; cap toolMenuCap)
	idKeys             = 600
	idAbout            = 601
	idRecentBase       = 700
	idDebugOpen        = 801 // ROMデバッグメニュー（UI Phase 4 で有効化。ROM 未ロード時はグレー表示）
	idDumpNone         = 802 // 吸い出し機プラグインなしの表示（無効化、0.8.5）
	idDumpPluginBase   = 810 // +0..N (dumper plugins, 0.8.3)
	idDumpSysBase      = 850 // dump systems (機種): +0..N, cap 16 -> 850-865 (0.8.7)
	idAudioLog         = 803 // 音声ログメニュー（UI Phase 6。ROM 未ロード時はグレー表示）
	idPPUTrace         = 804 // PPUトレース（0.8.7 fix8。ROM 未ロード時はグレー表示）
	idRomSidebar       = 805 // ROMリストサイドバー（0.8.7 fix14。画像メニュー）
	idIRNone           = 806 // IR（ホタル）プラグインなしの表示（無効化、通信メニュー）
	idMobile           = 807 // モバイルGBアダプタ（リコラジ）着脱（通信メニュー、2027-01-01）
)

type App struct {
	exeDir       string
	hwnd         uintptr
	menu         uintptr
	recentMenu   uintptr
	cfg          Config
	plugins      []*Plugin
	pluginErrs   []string // loadPlugins errs (DLLs not loaded as cores)
	core         *Plugin
	romPath      string
	romBase      string
	romTitle     string
	romCGB       bool // the loaded ROM's header marks a CGB cartridge (dumper menu filtering)
	paused       bool
	fastHold     bool
	tabDown      bool
	dualGame     bool
	fastToggle   bool
	muted        bool
	inMenu       bool
	fullscreen   bool
	savedRect    RECT
	savedStyle   uintptr
	keys         uint32
	padKeys      uint32
	menuOp       uintptr // 操作 menu; the item before the last is SGB マルチプレイ
	sgbMenu      sgbMenu
	sgbKeys      uint32 // L, R, X from the keyboard
	sgbPrevExtra uint32
	sgbTune      sgbTune
	seatKeys     [3]uint32 // 2P-4P of one SGB game (seats.go)
	frame        Image
	prev         []uint32
	work         Image
	shown        *Image
	smooth       bool
	osd          string
	osdUntil     time.Time
	font         uintptr
	audio        *Audio
	sramTimer    time.Time
	saveLock     *saveLock // exclusive lock on saves/<rom>.sav, held while the ROM is open
	// cartridge extensions (cart API v1, 0.8.1)
	cartExts    []*cartExt // loaded plugins/cart_*.dll (startup order)
	cartExtErrs []string   // loadCartExts errs (DLLs not loaded as cart extensions)
	cartExt     *cartExt   // extension attached to the open ROM (nil when none)
	// tilt input for extension cartridges (tilt.go / cart_windows.go)
	tilt1, tilt2    tiltState
	tiltTouchFrames int
	tiltTouchStart  time.Time
	tiltTouchLong   bool
	// modeless tilt calibration window (tiltwin.go)
	tiltWin        uintptr
	tiltStepLabel  uintptr
	tiltReadLabel  uintptr
	tiltReadTick   int
	xinput         *syscall.LazyProc
	xinputSetState *syscall.LazyProc // XInputSetState (same DLL as XInputGetState)
	audioBuf       []int16
	p2             *Player2
	mobile         *mobileAdapter // モバイルGBアダプタ（リコラジ）、nil = 外れている
	active         int            // which console the keyboard controls in link play
	bindIdx        int            // key binding wizard step (-1 = off)
	bindBackup     [8]int
	// modeless volume slider window (volwin.go)
	volWin   uintptr
	volTrack uintptr
	volLabel uintptr
	volMute  uintptr
	// modeless ROM picker window (pickrom.go)
	pickWin   uintptr
	pickList  uintptr
	pickHint  uintptr
	pickOK    uintptr
	pickPaths []string
	// ROM sidebar (romsidebar.go, 0.8.7 fix14): docked ROM list
	romSideList     uintptr
	romSideCollapse uintptr
	romSideExpand   uintptr
	romSidePaths    []string
	// ROM sidebar paging (0.8.7 fix33): the « » pager row at the
	// bottom of the sidebar, and the page the list is showing.
	romSidePrev   uintptr  // ← button (previous page)
	romSideNext   uintptr  // → button (next page)
	romSidePage   uintptr  // "1 / 5" label (STATIC, centered)
	romSideLabels []string // display labels, parallel to romSidePaths
	romSideCur    int      // current page (0-based)
	romSideSize   int      // items per page (from listbox height)
	romSideSel    string   // selected ROM path (kept across pages)
	romSidePend   bool     // refresh deferred while a game runs
	// Effective display size in GB pixels the window was last sized
	// for (0.8.7 fix15): usually emu_width/emu_height, but 160x144
	// for an SGB game whose border never arrived (cropped). loadROM
	// and the per-frame check resize only when this changes, so a
	// manual window resize survives a ROM reload.
	effW, effH int
	// modeless ROM dumper window (dumpwin.go, UI Phase 7)
	dumpWin       uintptr
	dumpCombo     uintptr
	dumpPortLabel uintptr
	dumpStatus    uintptr
	dumpBar       uintptr
	// last status text / bar position written to the dump window.
	// dumpRefreshWindow runs once per frame; without this cache it
	// rewrote the same text and position 60 times a second, and
	// Windows repainted the controls each time — the "完了" text
	// flickered to the human eye after a dump finished.
	dumpStatusText string
	dumpBarPos     int
	dumpLog        uintptr
	dumpStartBtn   uintptr
	dumpSaveBtn    uintptr
	dumpRestoreBtn uintptr
	dumpFlashBtn   uintptr // Muppi W1: GB メモリに書く（the restore slot, shown when the plugin writes flash）
	dumpCancelBtn  uintptr
	dumpRefreshBtn uintptr
	dumpPorts      []dumpPortInfo
	dumpLogShown   int
	// dumper plugins (dumper API v1, 0.8.3): loaded plugins/dumper_*.dll
	// and the plugin the dump window is showing (nil = built-in).
	dumperPlugins []*dumperPlugin
	muppi         *muppiTool    // plugins/muppi.dll (a tool), nil when absent
	muppiErr      string        // why muppi.dll was not loaded ("" = not there or loaded)
	tools         []*toolPlugin // loaded plugins/tool_*.dll (tool API v1)
	toolErrs      []string      // loadToolPlugins errs
	dumperErrs    []string      // loadDumperPlugins errs (DLLs not loaded as dumpers)
	dumpPlugin    *dumperPlugin
	// filter plugins (filter API v1, 0.8.6): loaded
	// plugins/filter_*.dll, their variants in menu order, and the
	// 1P screen's open session (2P has its own in Player2).
	filterPlugins []*filterPlugin
	filterErrs    []string // loadFilterPlugins errs (DLLs not loaded as filters)
	filterMenu    []filterMenuItem
	filterSess    filterSess
	// totalFrame / totalFrame2: frames the game actually advanced,
	// per screen (1P / 2P in link play), counted by the host.
	// Monotonic: +1 per emulated frame (emu_run_frame, one
	// link-play frame, or one debugger frame step), never reset
	// until the process exits — not on reset, state load, ROM
	// change, rewind or filter switch. Passed to the filter as
	// FilterFrame.totalFrame (the "リアル電池" counter, 0.8.7); a
	// redraw while paused passes the same value, so the plugin
	// only drains when it increases.
	totalFrame  uint64
	totalFrame2 uint64
	// batteryLevel / batteryLevelPrev / batteryClicks: the Real
	// Battery filter plugin's screen-fade level (0..1000;
	// 1000 = no fade, 0 = fully white), read after each filter
	// apply (filterDraw in filter_windows.go). The game audio
	// volume is multiplied by batteryLevel/1000 (battery.go), so
	// the BGM fades with the same curve as the screen. prev
	// remembers the previous level so the "プチッ" click plays once
	// when the level first reaches 0; clicks counts the plays.
	// Main UI thread only (draw and audio Push run there), so no
	// atomic is needed. Both levels start at 1000 in main(): the
	// zero value (0) would mean "dead battery" and silence the
	// game before the first draw.
	batteryLevel     uint32
	batteryLevelPrev uint32
	batteryClicks    int
	// modeless unified input settings window (padselect.go, 0.8.7)
	padWin         uintptr
	padDevCombo    uintptr
	padFuncButtons [12]uintptr // 8 Game Boy functions, then L, R, X, Y
	padRowLabels   [12]uintptr
	padSeatLabel   uintptr
	padHint        uintptr
	padStatusLabel uintptr
	padComboDevs   []padDevice
	padDlgPlayer   int // player the dialog is configuring (1 to 4)
	// DirectInput pad button capture (padselect.go, 0.8.7):
	// padBindIdx is the bit being remapped (-1 when idle).
	// padBindKind is which input API the capture reads from
	// (fix37: XInput and DS4 capture too, not just DirectInput).
	padBindIdx         int
	padBindRow         int
	padBindKind        padKind
	padBindDevice      string
	padBindDeviceName  string // product name of the device being remapped (fix5: name fallback)
	padBindJoyID       int
	padBindXInput      int // XInput user index being remapped (fix37)
	padBindDS4Slot     int // DS4 slot being remapped (fix37)
	padBindBackup      [8]int
	padBindBackupX     [4]int
	padBindPad         padDevice
	padBindPrevButtons uint32
	padBindPrevPOV     int
	padBindPrevX       int
	padBindPrevY       int
	padBindPrevXInput  xinputState // previous XInput raw state (fix37)
	padBindPrevDS4     ps4State    // previous DS4 raw state (fix37)
}

var app App

func main() {
	exe, _ := os.Executable()
	app.exeDir = filepath.Dir(exe)
	// Single-instance guard (one MusashiGB per folder): a second
	// launch forwards its ROM argument to the first instance,
	// brings its window forward, and exits. The save lock stays as
	// a separate guard for the same .sav.
	romArg := ""
	if len(os.Args) > 1 {
		romArg = os.Args[1]
	}
	if ensureSingleInstance(app.exeDir, romArg) {
		return
	}
	for _, d := range []string{"plugins", "roms", "saves", "states", "bios"} {
		os.MkdirAll(filepath.Join(app.exeDir, d), 0755)
	}
	app.cfg = loadConfig(filepath.Join(app.exeDir, "config.ini"))
	app.bindIdx = -1
	app.padBindIdx = -1
	app.padBindXInput = -1
	app.padBindDS4Slot = -1
	// Real Battery: the battery level starts full (see the App
	// field comment — the zero value would silence the game).
	app.batteryLevel = batteryLevelFull
	app.batteryLevelPrev = batteryLevelFull
	openLog()
	defer logPanic("main")
	if app.cfg.Lang < 0 {
		app.cfg.Lang = detectLanguage()
	}
	cleanupTempPlugins()
	pSetProcessDPIAware.Call()
	pTimeBeginPeriod.Call(1)

	var errs []string
	startupMeterBegin(filepath.Join(app.exeDir, "plugins"))
	app.plugins, errs = loadPlugins(filepath.Join(app.exeDir, "plugins"))
	app.pluginErrs = errs
	for _, p := range app.plugins {
		v := ""
		if p.Has("emu_core_version") {
			v = cstr(p.Call("emu_core_version"))
		}
		logf("plugin %s: %s %s [%s]", filepath.Base(p.Path), p.Name, v, strings.Join(p.Exts, ","))
	}
	for _, e := range errs {
		logf("plugin error: %s", e)
	}
	// Cartridge extensions (cart API v1, 0.8.1): plugins/cart_*.dll.
	// A DLL that fails to load never stops the host; without one the
	// emulator runs exactly as before.
	app.cartExts, errs = loadCartExts(filepath.Join(app.exeDir, "plugins"))
	app.cartExtErrs = errs
	for _, e := range app.cartExts {
		logf("cart extension: %s (API v%d)", e.name, e.version)
	}
	for _, e := range errs {
		logf("cart extension error: %s", e)
	}
	// Dumper plugins (dumper API v1, 0.8.3): plugins/dumper_*.dll.
	// A DLL that fails to load never stops the host; without one the
	// built-in dumper runs exactly as before. A refused DLL (bad
	// version, missing export, not a DLL at all) is logged with its
	// reason, one line each, and the host keeps running (robustness:
	// an unknown DLL must never break the emulator).
	// Muppi (GB Memory write tool, 2026-12-18): plugins/muppi.dll is a
	// tool, not a core; loadPlugins skips it and it is loaded here.
	if t, err := loadMuppiTool(filepath.Join(app.exeDir, "plugins")); err != nil {
		app.muppiErr = "muppi.dll: " + err.Error()
		logf("muppi: %v", err)
	} else if t != nil {
		app.muppi = t
		logf("muppi: muppi.dll %s", t.version)
	}
	app.dumperPlugins, errs = loadDumperPlugins(filepath.Join(app.exeDir, "plugins"))
	app.dumperErrs = errs
	for _, p := range app.dumperPlugins {
		logf("dumper plugin: %s %s (API v%d)", p.dispName, p.dispVersion, p.version)
	}
	for _, e := range errs {
		logf("dumper plugin error: %s", e)
	}
	// Filter plugins (filter API v1, 0.8.6): plugins/filter_*.dll.
	// A DLL that fails to load never stops the host; without one the
	// built-in filters run exactly as before. A refused DLL (bad
	// version, missing export, not a DLL at all, network imports)
	// is logged with its reason, one line each, and the host keeps
	// running (robustness: an unknown DLL must never break the
	// emulator).
	app.filterPlugins, errs = loadFilterPlugins(filepath.Join(app.exeDir, "plugins"))
	app.filterErrs = errs
	app.filterMenu = filterMenuItems(app.filterPlugins)
	for _, p := range app.filterPlugins {
		logf("filter plugin: %s %s (API v%d)", p.dispName, p.dispVersion, p.version)
	}
	for _, e := range errs {
		logf("filter plugin error: %s", e)
	}
	// Tool plugins (tool API v1): plugins/tool_*.dll, windows opened
	// from the Plugins menu. Same rules: a refused DLL is logged and
	// the host keeps running.
	app.tools, app.toolErrs = loadToolPlugins(filepath.Join(app.exeDir, "plugins"))
	if len(app.tools) > toolMenuCap {
		app.tools = app.tools[:toolMenuCap]
	}
	for _, t := range app.tools {
		logf("tool plugin: %s %s", t.name, t.version)
	}
	for _, e := range app.toolErrs {
		logf("tool plugin error: %s", e)
	}
	// A configured plugin filter whose DLL is missing falls back to
	// the built-in filter for this run (filterResolveChoice); the
	// config value itself is kept, so the selection comes back when
	// the DLL reappears.
	if app.cfg.FilterPlugin != "" {
		if _, _, ok := filterLookupPlugin(app.filterPlugins, app.cfg.FilterPlugin); !ok {
			logf("filter plugin %s not loaded; falling back to built-in filter", app.cfg.FilterPlugin)
		}
	}

	for _, name := range []string{"xinput1_4.dll", "xinput1_3.dll", "xinput9_1_0.dll"} {
		d := syscall.NewLazyDLL(name)
		if d.Load() == nil {
			app.xinput = d.NewProc("XInputGetState")
			app.xinputSetState = d.NewProc("XInputSetState")
			break
		}
	}

	createWindow()
	startupMeterEnd()
	ps4Init(app.hwnd)
	// Unified controller selection (v0.7.0): migrate a pre-v0.7.0
	// config (XInput indices + PS4 toggle) to name-based assignments,
	// or auto-assign the first connected device to 1P on a fresh
	// install. Needs XInput (loaded above) and the DS4 scan.
	migratePadConfig()
	app.audio = openAudio()
	if !app.audio.ok {
		logf("audio: waveOutOpen failed, running without sound")
	}
	app.audioBuf = make([]int16, 8192*2)

	if len(app.plugins) == 0 {
		msg := L("plugins フォルダにエミュレーションプラグイン(.dll)が見つかりません。\n\n") + filepath.Join(app.exeDir, "plugins")
		if len(errs) > 0 {
			msg += "\n\n" + strings.Join(errs, "\n")
		}
		msgBox(app.hwnd, msg, appName, MB_ICONERROR)
	}
	toolWake() // before the game, but on their own threads: the very first sound may still come before Rosie
	if len(os.Args) > 1 {
		loadROM(os.Args[1])
	} else if entries := collectROMs(); len(entries) == 1 {
		// A single ROM still auto-loads, exactly like the picker
		// used to (0.8.7 fix14 behavior kept).
		loadROM(entries[0].path)
	}
	// 0.8.7 fix16: never pop the "ROM を選ぶ" dialog at startup,
	// sidebar shown or not. fix14 only suppressed it while the
	// sidebar was visible, so with romsidebar=0 saved in
	// config.ini it came back on every launch. Pick a ROM from
	// the sidebar (» button or View > ROMリスト). The picker
	// itself (File > "roms フォルダから選ぶ...") was retired in
	// 0.8.7 fix33: the sidebar replaces it.
	run()

	letters.close()
	lights.close()
	toolCloseAll()
	closeROM()
	app.audio.Close()
	saveConfig(filepath.Join(app.exeDir, "config.ini"), app.cfg)
	ppuTraceShutdown()
	closeLog()
}

// ------------------------------------------------------------------ window

func createWindow() {
	hinst, _, _ := pGetModuleHandleW.Call(0)
	// Pomeranian icon embedded in the exe (app.rc: 1 ICON "pomeranian_icon.ico").
	// Load it from our own module so the title bar (HIconSm) and Alt-Tab/taskbar
	// (HIcon) show it instead of the default IDI_APPLICATION icon.
	icon, _, _ := pLoadIconW.Call(hinst, 1)
	if icon == 0 {
		icon, _, _ = pLoadIconW.Call(0, 32512)
	}
	brush, _, _ := pGetStockObject.Call(4) // BLACK_BRUSH
	cls := u16(mainWindowClass)
	registerClass(mainWindowClass, syscall.NewCallback(wndProc), icon, brush)
	app.menu = buildMenu()
	hwnd, _, _ := pCreateWindowExW.Call(0x10, // WS_EX_ACCEPTFILES
		uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(u16(appName))),
		WS_OVERLAPPEDWINDOW|WS_VISIBLE|WS_CLIPCHILDREN, CW_USEDEFAULT, CW_USEDEFAULT, 640, 576, 0, app.menu, hinst, 0)
	app.hwnd = hwnd
	pDragAcceptFiles.Call(hwnd, 1)
	// disable the IME for this window so Z/X/Enter reach the game even when Japanese input is on
	if pImmAssociateContext.Find() == nil {
		pImmAssociateContext.Call(hwnd, 0)
	}
	app.font, _, _ = pCreateFontW.Call(uintptr(uint32(0xFFFFFFE8)), 0, 0, 0, 700, 0, 0, 0, 128, 0, 0, 4, 0,
		uintptr(unsafe.Pointer(u16("Meiryo UI"))))
	romSidebarCreate() // left ROM list (0.8.7 fix14); before setWindowScale so its width is counted
	setWindowScale(app.cfg.Scale)
	refreshMenuChecks()
	updateTitle()
}

func clientSize() (int, int) {
	var r RECT
	pGetClientRect.Call(app.hwnd, uintptr(unsafe.Pointer(&r)))
	return int(r.Right - r.Left), int(r.Bottom - r.Top)
}

func setWindowScale(s int) {
	if app.fullscreen {
		toggleFullscreen()
	}
	app.cfg.Scale = s
	// Core Phase 8 Stage 3 (0.8.7 fix15): the base size follows the
	// display size (256x224 in SGB mode, 160x144 otherwise; an SGB
	// game whose border never arrived is cropped to 160x144, so the
	// window is 160-wide too). No core loaded yet (startup) means
	// the 160x144 default.
	w, h := 160*s, 144*s
	if app.core != nil {
		ew, eh := emuDisplaySize()
		w, h = ew*s, eh*s
		app.effW, app.effH = ew, eh
	} else {
		app.effW, app.effH = 160, 144
	}
	if app.p2 != nil {
		w = 2*w + 8
	}
	// ROM sidebar (0.8.7 fix14): the window is wider by the sidebar
	// so the game itself keeps its exact scale.
	w += romSidebarOffset()
	for i := 0; i < 2; i++ { // second pass corrects for menu bar wrapping
		r := RECT{0, 0, int32(w), int32(h)}
		pAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(&r)), WS_OVERLAPPEDWINDOW, 1, 0x10)
		cw, ch := clientSize()
		if i == 1 {
			r.Bottom += int32(h - ch)
			r.Right += int32(w - cw)
			if ch == h && cw == w {
				break
			}
		}
		pSetWindowPos.Call(app.hwnd, 0, 0, 0, uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), SWP_NOMOVE|SWP_NOZORDER|SWP_NOOWNERZORDER)
	}
	refreshMenuChecks()
}

func toggleFullscreen() {
	gwlStyle := -16
	if !app.fullscreen {
		pGetWindowRect.Call(app.hwnd, uintptr(unsafe.Pointer(&app.savedRect)))
		app.savedStyle, _, _ = pGetWindowLongPtrW.Call(app.hwnd, uintptr(gwlStyle))
		mon, _, _ := pMonitorFromWindow.Call(app.hwnd, MONITOR_DEFAULTTONEAREST)
		mi := MONITORINFO{CbSize: uint32(unsafe.Sizeof(MONITORINFO{}))}
		pGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi)))
		pSetMenu.Call(app.hwnd, 0)
		pSetWindowLongPtrW.Call(app.hwnd, uintptr(gwlStyle), WS_POPUP|WS_VISIBLE)
		r := mi.RcMonitor
		pSetWindowPos.Call(app.hwnd, 0, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), SWP_FRAMECHANGED|SWP_NOOWNERZORDER)
		app.fullscreen = true
	} else {
		pSetWindowLongPtrW.Call(app.hwnd, uintptr(gwlStyle), app.savedStyle)
		pSetMenu.Call(app.hwnd, app.menu)
		r := app.savedRect
		pSetWindowPos.Call(app.hwnd, 0, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), SWP_FRAMECHANGED|SWP_NOOWNERZORDER)
		app.fullscreen = false
	}
	refreshMenuChecks()
	pInvalidateRect.Call(app.hwnd, 0, 1)
}

// ------------------------------------------------------------------ menu

func addItem(m uintptr, id int, text string) {
	pAppendMenuW.Call(m, MF_STRING, uintptr(id), uintptr(unsafe.Pointer(u16(text))))
}
func addSub(m, sub uintptr, text string) {
	pAppendMenuW.Call(m, MF_POPUP, sub, uintptr(unsafe.Pointer(u16(text))))
}
func addSep(m uintptr) { pAppendMenuW.Call(m, MF_SEPARATOR, 0, 0) }
func addGrayedItem(m uintptr, text string) {
	pAppendMenuW.Call(m, MF_STRING|MF_GRAYED, 0, uintptr(unsafe.Pointer(u16(text))))
}
func popup() uintptr { h, _, _ := pCreatePopupMenu.Call(); return h }

func buildMenu() uintptr {
	bar, _, _ := pCreateMenu.Call()

	file := popup()
	addItem(file, idOpen, L("ROMを開く...\tCtrl+O"))
	app.recentMenu = popup()
	addSub(file, app.recentMenu, L("最近使ったROM"))
	addSep(file)
	addItem(file, idReset, L("リセット\tCtrl+R"))
	addItem(file, idClose, L("ROMを閉じる"))
	addSep(file)
	addItem(file, idOpenRomDir, L("roms フォルダを開く"))
	addItem(file, idOpenSaveDir, L("saves フォルダを開く"))
	addItem(file, idOpenLogDir, L("logs フォルダを開く"))
	addSep(file)
	addItem(file, idExit, L("終了\tAlt+F4"))

	st := popup()
	addItem(st, idStateSave, L("ステートセーブ\tF5"))
	addItem(st, idStateLoad, L("ステートロード\tF7"))
	addSep(st)
	for i := 1; i <= 9; i++ {
		addItem(st, idSlotBase+i, fmt.Sprintf(L("スロット %d\t%d"), i, i))
	}

	view := popup()
	size := popup()
	for i := 1; i <= 6; i++ {
		addItem(size, idSizeBase+i, fmt.Sprintf(L("%d倍 (%d×%d)\tCtrl+%d"), i, 160*i, 144*i, i))
	}
	addSub(view, size, L("画面サイズ"))
	addItem(view, idFull, L("フルスクリーン\tF11 / Alt+Enter"))
	addItem(view, idRomSidebar, L("ROMリスト"))
	addSep(view)
	flt := popup()
	for i, n := range filterNames {
		label := L(n)
		if i == 0 {
			label += L("\tF9で切替")
		}
		addItem(flt, idFilterBase+i, label)
	}
	// Filter plugins (filter API v1, 0.8.6): one item per variant,
	// after the five built-ins ("名前：種類").
	for i, m := range app.filterMenu {
		addItem(flt, idFilterPluginBase+i, m.label)
	}
	addSub(view, flt, L("フィルター"))
	pal := popup()
	for i, p := range palettes {
		addItem(pal, idPalBase+i, L(p.Name))
	}
	addSub(view, pal, L("カラーパレット（白黒ソフト用）"))
	// SGB frame (fix25, 0.8.7.2): which border the SGB display shows.
	// "ゲームのボーダー" is the real-hardware behaviour (the game's
	// own border if it sends one, else the cropped 160x144 window);
	// "オリジナルのボーダー" always shows the MusashiGB border.
	sgb := popup()
	addItem(sgb, idSGBBorderBase+0, L("ゲームのボーダー"))
	addItem(sgb, idSGBBorderBase+1, L("オリジナルのボーダー"))
	addSub(view, sgb, L("SGBフレーム"))
	gh := popup()
	addItem(gh, idGhostBase+0, L("なし（くっきり）"))
	addItem(gh, idGhostBase+1, L("2フレーム合成（点滅による半透明・多重スクロール向け）"))
	addItem(gh, idGhostBase+2, L("実機液晶風（2フレーム合成＋動く物に残像）"))
	addSub(view, gh, L("液晶の残像"))
	addItem(view, idColorCorr, L("GBC液晶の色味を再現（色補正）"))

	emu := popup()
	addItem(emu, idPause, L("一時停止\tP"))
	addItem(emu, idFast, L("早送り（切替）\tTab長押しでも可"))
	addSep(emu)
	addItem(emu, idForceDMG, L("カラー対応ソフト（黒カートリッジ）を白黒で遊ぶ"))
	// Core Phase 7: hardware model selection (GBHardware). Takes effect on
	// the next load/reset; changing it while a ROM is loaded restarts it.
	hw := popup()
	for i, n := range []string{"自動", "DMG0", "DMG", "MGB", "SGB", "SGB2", "CGB"} {
		addItem(hw, idHwBase+i, L(n))
	}
	addSub(emu, hw, L("機種選択"))
	addItem(emu, idBootAnim, L("起動時のロゴ演出"))
	addSep(emu)
	// Tilt calibration (cart API v1): DS4 accelerometer to milli-g.
	// Always available — it works before opening an extension cart,
	// and the values apply when one is opened.
	addItem(emu, idTiltCalib, L("傾きの校正..."))

	// Audio menu (2027-01-01, リコ): sound items gathered out of
	// the Emulation menu, link-play audio with them.
	audio := popup()
	addItem(audio, idMute, L("ミュート\tM"))
	addItem(audio, idVolDialog, L("音量..."))
	addItem(audio, idPopReduce, L("ポップノイズ軽減（音の切り替え時のプチッを消す）"))
	addSep(audio)
	la := popup()
	addItem(la, idLinkAudioBase+0, L("操作中の側だけ（F2で切替）"))
	addItem(la, idLinkAudioBase+1, L("1Pだけ"))
	addItem(la, idLinkAudioBase+2, L("両方を混ぜる"))
	addSub(audio, la, L("通信プレイの音声"))

	// Communication menu (2027-01-01, リコ): link play and IR
	// (Hotaru) side by side. Hotaru is a tool plugin, so it moves
	// here from the Plugins menu; the other tools stay there.
	// Without it, one disabled item says where to get it, like
	// the dump menu.
	comm := popup()
	addItem(comm, idLinkStart, L("通信プレイ（2P）を開始..."))
	addItem(comm, idLinkStop, L("通信プレイを終了"))
	addItem(comm, idMobile, L("モバイルGBアダプタ（リコラジ）"))
	addSep(comm)
	irTools := 0
	for i, t := range app.tools {
		if toolIsIR(t.name) {
			addItem(comm, idToolBase+i, t.menuText(app.cfg.Lang == 1))
			irTools++
		}
	}
	if irTools == 0 {
		addItem(comm, idIRNone, L("IR（ホタル）のプラグインがありません（etc_Plug-in を入れてください）"))
		pEnableMenuItem.Call(comm, uintptr(idIRNone), uintptr(MF_BYCOMMAND|MF_GRAYED))
	}

	// Operation menu (0.8.7): unified input settings, moved out of
	// the Emulation menu. One dialog per player. The device select
	// box lists the connected controllers (DirectInput / XInput /
	// DS4) and the 8 function buttons remap a DirectInput pad's
	// buttons. The old keyboard bind wizard is started from inside
	// that dialog (it coexists).
	op := popup()
	addItem(op, idPad1Settings, L("1P操作設定"))
	addItem(op, idPad2Settings, L("2P操作設定"))
	// Always listed, grey unless the machine is an SGB / SGB2 (リコ,
	// 2026-12-26), so the menu tells what they are for.
	addSep(op)
	addItem(op, idPad3Settings, L("3P操作設定（SGB・SGB2 専用）"))
	addItem(op, idPad4Settings, L("4P操作設定（SGB・SGB2 専用）"))
	seats := popup()
	for i, n := range []string{"ゲームに合わせる（4P まで）", "2P まで", "使わない（1P だけ）"} {
		addItem(seats, idSeatsBase+i, L(n))
	}
	addSub(op, seats, L("SGB マルチプレイ（SGB・SGB2 専用）"))
	app.menuOp = op
	addItem(op, idSGBMenu, L("SGB メニュー（SGB・SGB2 専用）\tL+R"))

	pl := popup()
	// プラグイン情報 comes first (リコ 2026-12-23).
	addItem(pl, idPluginInfo, L("プラグイン情報..."))
	addSep(pl)
	if len(app.plugins) == 0 {
		addGrayedItem(pl, L("（プラグインなし）"))
	}
	for i, p := range app.plugins {
		addItem(pl, idPluginBase+i, fmt.Sprintf("%s  [%s]  %s", p.Name, strings.Join(p.Exts, ", "), filepath.Base(p.Path)))
	}
	addSep(pl)
	if app.muppi != nil {
		addItem(pl, idMuppi, L("ムッピー（GB メモリの書き込み）..."))
		addItem(pl, idMuppiRestore, L("GB メモリを控えから戻す..."))
	}
	for i, t := range app.tools {
		if toolIsIR(t.name) {
			continue // Hotaru lives in the Communication menu
		}
		addItem(pl, idToolBase+i, t.menuText(app.cfg.Lang == 1))
	}
	addItem(pl, idPluginDir, L("plugins フォルダを開く"))

	// ROMデバッグ（ヘルプの左。Windows の慣例でヘルプを最右にする）。
	// UI Phase 4 で GUI ライブデバッガを搭載し、項目は有効化された。
	// ROM がロードされていない間は refreshMenuChecks() がグレー表示にする。
	dbg := popup()
	pAppendMenuW.Call(dbg, MF_STRING, idDebugOpen, uintptr(unsafe.Pointer(u16(L("デバッガを開く...")))))
	pAppendMenuW.Call(dbg, MF_STRING, idAudioLog, uintptr(unsafe.Pointer(u16(L("音声ログを開く...")))))
	// PPU trace (0.8.7 fix8): logs SCX/SCY/LCDC/STAT/WY/WX writes to
	// logs/ppu_trace.log without stopping execution. The checkmark is
	// refreshed by refreshMenuChecks().
	pAppendMenuW.Call(dbg, MF_STRING, idPPUTrace, uintptr(unsafe.Pointer(u16(L("PPUトレース")))))

	// ROM吸い出し（ROMデバッグの隣、ヘルプの左。UI Phase 7）。
	// 0.8.5: plugin-only. One item per dumper plugin, named from
	// dumper_info()->name (no "(plugin)" suffix — everything here
	// is a plugin now). Plugin items are always enabled: dumping
	// does not depend on the loaded game, and a plugin returns
	// E_UNSUPPORTED for a wrong-machine cartridge. With no plugin,
	// one disabled item explains where to get one. The system
	// submenu (0.8.7) lists the systems the plugins serve
	// (dumpAvailableSystems); the choice is remembered in
	// config.ini (dumpsystem=) and passed as DumperCart.system.
	dump := popup()
	systems := dumpAvailableSystems()
	if len(systems) > 0 {
		sys := popup()
		for i, s := range systems {
			addItem(sys, idDumpSysBase+i, L(dumpSystemLabel(s)))
		}
		addSub(dump, sys, L("機種"))
		addSep(dump)
	}
	if len(app.dumperPlugins) > 0 {
		for i, p := range app.dumperPlugins {
			addItem(dump, idDumpPluginBase+i, p.dispName+"...")
		}
	} else {
		addItem(dump, idDumpNone, L("吸い出し機のプラグインがありません（etc_Plug-in を入れてください）"))
		// Grey it here: enable() uses app.menu, which buildMenu
		// has not returned yet, so it cannot grey this item.
		pEnableMenuItem.Call(dump, uintptr(idDumpNone), uintptr(MF_BYCOMMAND|MF_GRAYED))
	}

	help := popup()
	addItem(help, idKeys, L("操作方法"))
	addItem(help, idAbout, L("MusashiGBについて"))
	lang := popup()
	addItem(lang, idLangJa, "日本語")
	addItem(lang, idLangEn, "English")
	addSep(help)
	addSub(help, lang, "Language / 言語")

	// Menu bar order (2027-01-01, リコ): file, emulation, video,
	// audio, state, operation, communication, plugins, dump,
	// debug, help. Construction order above is older and does not
	// matter; this is the order on the bar.
	addSub(bar, file, L("ファイル(&F)"))
	addSub(bar, emu, L("エミュレーション(&E)"))
	addSub(bar, view, L("画像(&V)"))
	addSub(bar, audio, L("音声(&A)"))
	addSub(bar, st, L("ステート(&S)"))
	addSub(bar, op, L("操作(&O)"))
	addSub(bar, comm, L("通信(&C)"))
	addSub(bar, pl, L("プラグイン(&L)"))
	addSub(bar, dump, L("ROM吸い出し(&R)"))
	addSub(bar, dbg, L("ROMデバッグ(&D)"))
	addSub(bar, help, L("ヘルプ(&H)"))

	rebuildRecent()
	return bar
}

func rebuildRecent() {
	m := app.recentMenu
	n, _, _ := pGetMenuItemCount.Call(m)
	for i := int(n) - 1; i >= 0; i-- {
		pDeleteMenu.Call(m, uintptr(i), MF_BYPOSITION)
	}
	if len(app.cfg.Recent) == 0 {
		addGrayedItem(m, L("（なし）"))
	}
	for i, r := range app.cfg.Recent {
		addItem(m, idRecentBase+i, fmt.Sprintf("&%d  %s", i+1, filepath.Base(r)))
	}
}

func check(id int, on bool) {
	f := uintptr(MF_BYCOMMAND | MF_UNCHECKED)
	if on {
		f = MF_BYCOMMAND | MF_CHECKED
	}
	pCheckMenuItem.Call(app.menu, uintptr(id), f)
}

// checkRadio checks base+sel and unchecks the other n-1 items
// (the plain radio groups in refreshMenuChecks; groups that also
// enable/grey items stay hand-written).
func checkRadio(base, sel, n int) {
	for i := 0; i < n; i++ {
		check(base+i, sel == i)
	}
}

func enable(id int, on bool) {
	f := uintptr(MF_BYCOMMAND | MF_ENABLED)
	if !on {
		f = MF_BYCOMMAND | MF_GRAYED
	}
	pEnableMenuItem.Call(app.menu, uintptr(id), f)
}

func refreshMenuChecks() {
	if app.menu == 0 {
		return
	}
	for i := 1; i <= 9; i++ {
		check(idSlotBase+i, app.cfg.Slot == i)
	}
	w, h := clientSize()
	for i := 1; i <= 6; i++ {
		// The client is wider than the game by the sidebar (0.8.7 fix14).
		check(idSizeBase+i, !app.fullscreen && w-romSidebarOffset() == 160*i && h == 144*i)
	}
	check(idFull, app.fullscreen)
	check(idRomSidebar, romSidebarVisible())
	choice := app.currentFilterChoice()
	for i := 0; i < FilterCount; i++ {
		check(idFilterBase+i, choice.builtin == i)
	}
	// Plugin filters: checked when selected, greyed out when the
	// plugin cannot run on the current screen (SGB screens grey out
	// DMG/CGB-only filters, FilterApi item 3). With no screen yet,
	// everything is enabled.
	sys, sysOK := currentFilterSystem()
	for i, m := range app.filterMenu {
		check(idFilterPluginBase+i, choice.plugin == m.plugin && choice.variant == m.variant)
		enable(idFilterPluginBase+i, !sysOK || filterSupportsSystem(m.plugin, sys))
	}
	colorGame := app.core != nil && app.core.Has("emu_is_color") && app.core.Call("emu_is_color") != 0
	for i := range palettes {
		check(idPalBase+i, app.cfg.Palette == i)
		enable(idPalBase+i, !colorGame) // colour games use their own 15-bit palettes
	}
	// SGB frame source (fix25, 0.8.7.2): always selectable, even with
	// no ROM loaded (the choice applies when an SGB game is opened).
	checkRadio(idSGBBorderBase, app.cfg.SGBBorder, 2)
	enable(idColorCorr, app.core == nil || colorGame)
	checkRadio(idGhostBase, app.cfg.Ghost, 3)
	check(idColorCorr, app.cfg.ColorCorrection)
	check(idPopReduce, app.cfg.PopReduction)
	check(idForceDMG, app.cfg.ForceDMG)
	checkRadio(idHwBase, app.cfg.Hardware, 7)
	// Dump systems (0.8.7): checkmark on the effective system
	// (the config selection, else the loaded ROM's system).
	sel := dumpSelectedSystem()
	for i, s := range dumpAvailableSystems() {
		check(idDumpSysBase+i, s == sel)
	}
	sgb := sgbSelected()
	enable(idPad3Settings, sgb)
	enable(idPad4Settings, sgb)
	n, _, _ := pGetMenuItemCount.Call(app.menuOp)
	grey := uintptr(MF_GRAYED)
	if sgb {
		grey = MF_ENABLED
	}
	pEnableMenuItem.Call(app.menuOp, n-2, MF_BYPOSITION|grey)
	enable(idSGBMenu, sgbMenuCan())
	for i, m := range seatsChoices {
		check(idSeatsBase+i, app.cfg.SGBPlayers == m)
		enable(idSeatsBase+i, sgb)
	}
	padUpdateFuncCombos() // L, R, X, Y follow the machine
	check(idBootAnim, app.cfg.BootAnim)
	check(idLangJa, app.cfg.Lang == 0)
	check(idLangEn, app.cfg.Lang == 1)
	linkMenuItem()
	enable(idLinkStop, app.p2 != nil)
	check(idMobile, app.mobile != nil)
	enable(idMobile, app.core != nil && app.p2 == nil && app.cfg.Hardware != hwSGB)
	checkRadio(idLinkAudioBase, app.cfg.LinkAudio, 3)
	enable(idForceDMG, app.core == nil || app.dualGame)
	check(idPause, app.paused)
	check(idFast, app.fastToggle)
	check(idMute, app.muted)
	syncVolWindow(true) // mute checkbox / label / thumb of the modeless slider
	for i, p := range app.plugins {
		check(idPluginBase+i, app.core == p)
	}
	loaded := app.core != nil
	for _, id := range []int{idReset, idClose, idStateSave, idStateLoad, idDebugOpen, idAudioLog, idPPUTrace} {
		enable(id, loaded)
	}
	check(idPPUTrace, ppuTraceOn)
	if !app.fullscreen {
		pDrawMenuBar.Call(app.hwnd)
	}
}

func updateTitle() {
	t := appName
	if app.romTitle != "" {
		t = app.romTitle + " - " + appName
	}
	if app.core != nil {
		t += fmt.Sprintf(L("   [スロット%d]"), app.cfg.Slot)
		if app.p2 != nil {
			t += fmt.Sprintf(L(" [通信中: キーボード→%dP  F2で切替]"), app.active+1)
		}
		if app.paused {
			t += L(" [一時停止]")
		}
	}
	pSetWindowTextW.Call(app.hwnd, uintptr(unsafe.Pointer(u16(t))))
}

func showOSD(s string) {
	app.osd = s
	app.osdUntil = time.Now().Add(2 * time.Second)
	if app.paused || app.core == nil {
		draw()
	}
}

// ------------------------------------------------------------------ ROM / saves

func readROMFile(path string) ([]byte, string, error) {
	ext := strings.ToLower(filepath.Ext(path))
	if ext != ".zip" {
		b, err := os.ReadFile(path)
		return b, ext, err
	}
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, "", err
	}
	defer zr.Close()
	for _, f := range zr.File {
		e := strings.ToLower(filepath.Ext(f.Name))
		if pluginFor(app.plugins, e) == nil {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, "", err
		}
		b, err := io.ReadAll(io.LimitReader(rc, 64<<20))
		rc.Close()
		return b, e, err
	}
	return nil, "", fmt.Errorf("%s", L("zip内に対応するROMがありません"))
}

// setPaused changes the pause state shared by the menu (一時停止)
// and the debugger's 一時停止/再開 button. A no-op when the state
// is already what was asked for, so callers never need to check
// first. While paused the debugger freezes its memory snapshot
// (dbgOnPause); while running the game steps normally.
func setPaused(paused bool) {
	if app.core == nil || app.paused == paused {
		return
	}
	app.paused = paused
	if paused {
		// No OSD here: the persistent "❚❚ 一時停止" overlay (drawStatus)
		// and the "[一時停止]" title already show the state. Showing
		// "一時停止" a third time at the bottom only duplicates it.
		dbgOnPause()
	} else {
		showOSD(L("再開"))
		// fix7: remember the resume frame while the debugger is
		// open, so a stop on the very next frame can be logged as
		// an instant re-stop (a still-armed per-frame watchpoint
		// looks exactly like "resume does nothing"). Covers every
		// resume path (debugger Run/P, menu, P key) in one place.
		if dbg.hwnd != 0 {
			dbg.lastResumeFrame = app.totalFrame
			dbg.resumeArmed = true
		}
	}
	refreshMenuChecks()
	updateTitle()
}

func loadROM(path string) {
	data, ext, err := readROMFile(path)
	if err == nil {
		logf("load ROM %s (%s)", path, romInfo(data))
	} else {
		logf("load ROM %s failed: %v", path, err)
	}
	if err != nil {
		msgBox(app.hwnd, L("ROMを読み込めませんでした。\n")+path+"\n\n"+err.Error(), appName, MB_ICONERROR)
		return
	}
	p := pluginFor(app.plugins, ext)
	if p == nil && len(app.plugins) > 0 {
		p = app.plugins[0]
	}
	if p == nil {
		msgBox(app.hwnd, L("対応するプラグインがありません。"), appName, MB_ICONERROR)
		return
	}
	// Save lock (one exclusive lock per .sav, held from ROM open to
	// close): another MusashiGB already playing this game must stop
	// this open instead of letting both processes write the same
	// .sav every 3 s. Acquired before closeROM() so a failed open
	// leaves the current game running.
	newBase := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	newSave := filepath.Join(app.exeDir, "saves", newBase+".sav")
	lock, err := acquireSaveLock(newSave)
	if err != nil {
		if errors.Is(err, errSaveLockBusy) {
			msgBox(app.hwnd, L("このセーブは別のムサシが使っています"), appName, MB_ICONERROR)
			return
		}
		logf("save lock %s: %v (continuing unlocked)", newSave, err)
		lock = nil
	}
	if !saveSafeToClose() {
		lock.Release()
		return
	}
	closeROM()
	// After closeROM: opening the same game again must read what it wrote.
	save, err := readSave(newSave)
	if err != nil {
		lock.Release()
		saveUnreadable(newSave, err)
		return
	}
	setOption(p, "force_dmg", app.cfg.ForceDMG)
	setOption(p, "boot_anim", app.cfg.BootAnim)
	setOptionInt(p, "hardware", app.cfg.Hardware)
	loadBootROMs(p)
	// Cartridge extension (cart API v1): attach the extension for this
	// ROM's type before emu_load_rom, or detach any previous one
	// (attachCartExtForROM always settles it — see cart.go).
	attached, note := attachCartExtForROM(p, app.cartExts, data)
	if note != "" {
		logf("%s", note)
	}
	// Extension needed (cart API v1, 0.8.2): the type is not built-in
	// and no extension handles it. Without the DLL the ROM opens to a
	// silent white screen, so warn with an OSD after the ROM loads
	// (instead of the title) below.
	needsExt := false
	var cartType byte
	if attached == nil {
		if t, ok := cartTypeOf(data); ok {
			cartType = t
			if p.Has("emu_cart_builtin") && p.Call("emu_cart_builtin", uintptr(t)) == 0 {
				needsExt = true
			}
		}
	}
	app.dualGame = len(data) > 0x143 && data[0x143] == 0x80
	p.Call("emu_set_time", uintptr(time.Now().Unix()))
	if len(data) == 0 || p.Call("emu_load_rom", uintptr(unsafe.Pointer(&data[0])), uintptr(len(data))) == 0 {
		detachCartExt(p)
		if lock != nil {
			lock.Release()
		}
		msgBox(app.hwnd, L("このROMは読み込めませんでした（サイズまたは形式が不正）。"), appName, MB_ICONERROR)
		return
	}
	if attached != nil {
		if note := applyCartMapFile(p, path); note != "" {
			logf("%s", note)
		}
	}
	app.core = p
	app.cartExt = attached
	app.romPath = path
	app.romBase = newBase
	app.romTitle = app.romBase
	app.romCGB = gbIsCGB(data)
	app.saveLock = lock
	// Core Phase 8 Stage 3 (0.8.7 fix15): resize the window when
	// the game's display size changes (SGB 256x224 vs 160x144, or
	// an SGB game whose border never arrived -> cropped to
	// 160x144). Other games keep the current window size (a manual
	// resize survives a ROM reload).
	if ew, eh := emuDisplaySize(); ew != app.effW || eh != app.effH {
		setWindowScale(app.cfg.Scale)
	}
	p.Call("emu_set_audio_rate", audioRate)
	p.Call("emu_set_time", uintptr(time.Now().Unix()))
	// fix17: default palette per ROM type, from the CGB flag ($0143):
	// DMG-only -> オリジナル, CGB-compatible -> ポケット, CGB-only
	// and anything else -> keep the current palette. Runs once here,
	// so a manual menu choice afterwards stays until the next ROM.
	if idx, ok := autoPaletteForROM(data); ok {
		app.cfg.Palette = idx
		logf("palette auto: %s (CGB flag $%02X)", palettes[idx].Name, data[0x143])
	}
	applyPalette()
	applySGBBorderMode()
	// battery save
	giveSRAM(p, save)
	if needsExt {
		showOSD(fmt.Sprintf(L("このカートリッジ（種類 $%02X）は拡張が必要です"), cartType))
	} else if p.Has("emu_is_color") && p.Call("emu_is_color") != 0 {
		showOSD(app.romTitle + L("（カラーモード）"))
	} else {
		showOSD(app.romTitle)
	}
	tiltReset(1) // extension carts: re-take the level (neutral) for tilt
	app.prev = nil
	app.paused = false
	app.sramTimer = time.Now()
	addRecent(path)
	refreshMenuChecks()
	updateTitle()
	dbgInvalidateMem()   // new ROM: re-seed the debugger's memory snapshot
	audioLogInvalidate() // new ROM: re-seed the audio log's NR snapshot
	layoutRomSidebar()   // 0.8.7 fix15: hide the » expand button now that a ROM is loaded
	// fix40: a ROM started from the sidebar list left the focus on
	// the listbox, so the game keys kept driving the list instead
	// of the game. Move the focus to the main window now that the
	// game is running (a no-op when the focus was never on the
	// sidebar, e.g. loading from the file dialog or drag-and-drop).
	romSidebarFocusToMain()
}

func addRecent(path string) {
	abs, err := filepath.Abs(path)
	if err == nil {
		path = abs
	}
	list := []string{path}
	for _, r := range app.cfg.Recent {
		if !strings.EqualFold(r, path) && len(list) < 8 {
			list = append(list, r)
		}
	}
	app.cfg.Recent = list
	rebuildRecent()
}

func savePath() string { return filepath.Join(app.exeDir, "saves", app.romBase+".sav") }
func statePath(slot int) string {
	return filepath.Join(app.exeDir, "states", fmt.Sprintf("%s.st%d", app.romBase, slot))
}

// giveSRAM hands a save from readSave to a core. No save, an empty one,
// or a cartridge without SRAM is not an error.
func giveSRAM(p *Plugin, b []byte) {
	if len(b) > 0 && p.Call("emu_sram_size") > 0 {
		p.Call("emu_sram_load", uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	}
}

// saveUnreadable tells that a save exists but could not be read.
func saveUnreadable(path string, err error) {
	logf("save read failed, not opening: %s: %v", path, err)
	msgBox(app.hwnd, L(saveTextUnreadable)+path+"\n"+err.Error(), appName, MB_ICONERROR)
}

// saveSafeToClose writes the save once more if the last write failed, and
// asks when it still cannot be written.
func saveSafeToClose() bool {
	if len(saveFailed) == 0 || app.core == nil {
		return true
	}
	writeSRAM()
	writeSRAM2()
	return len(saveFailed) == 0 || msgBoxLose(app.hwnd, L(saveTextClose), appName)
}

// saveFailed: the saves whose last write failed (main thread only).
var saveFailed = map[string]bool{}

func writeSRAMTo(p *Plugin, path string) {
	n := p.Call("emu_sram_size")
	if n == 0 {
		return
	}
	buf := make([]byte, n)
	if p.Call("emu_sram_save", uintptr(unsafe.Pointer(&buf[0])), n) == 0 {
		return
	}
	if err := writeFileAtomic(path, buf); err != nil {
		logf("save write failed: %s: %v (.tmp kept)", path, err)
		if !saveFailed[path] {
			saveFailed[path] = true // before the box: once, not every 3 s
			msgBox(app.hwnd, L(saveTextUnwritten)+path+"\n"+err.Error(), appName, MB_ICONERROR)
		}
	} else if saveFailed[path] {
		delete(saveFailed, path)
		logf("save write works again: %s", path)
		showOSD(L("セーブを書けました"))
	}
}

// coreStateBytes snapshots a core state. The second return is ""
// on success, else the 2P error wording ("no state"/"save
// failed"); the 1P caller shows its OSD instead.
func coreStateBytes(p *Plugin) ([]byte, string) {
	n := p.Call("emu_state_size")
	if n == 0 {
		return nil, "no state"
	}
	buf := make([]byte, n)
	if p.Call("emu_state_save", uintptr(unsafe.Pointer(&buf[0])), n) == 0 {
		return nil, "save failed"
	}
	return buf, ""
}

func writeSRAM() {
	if app.core != nil {
		writeSRAMTo(app.core, savePath())
	}
}

func closeROM() {
	if app.core == nil {
		return
	}
	stopMobile()
	stopLink()
	writeSRAM()
	clear(saveFailed)
	clear(loadedSRAM)
	detachCartExt(app.core) // the extension's sram_save ran above; now detach
	app.cartExt = nil
	filterCloseAll() // plugin filters: free the sessions for this game
	if app.saveLock != nil {
		app.saveLock.Release()
		app.saveLock = nil
	}
	app.core = nil
	app.romTitle = ""
	app.romCGB = false
	app.prev = nil
	app.shown = nil
	refreshMenuChecks()
	updateTitle()
	pInvalidateRect.Call(app.hwnd, 0, 1)
	layoutRomSidebar() // 0.8.7 fix15: no ROM loaded, so show the » expand button again when the sidebar is hidden
}

func saveState() {
	p := app.core
	if p == nil || !p.Has("emu_state_save") {
		return
	}
	buf, fail := coreStateBytes(p)
	if fail != "" {
		showOSD(L("ステートセーブに失敗しました"))
		return
	}
	var buf2 []byte
	if app.p2 != nil {
		if buf2, fail = coreStateBytes(app.p2.core); fail != "" {
			logf("save state slot %d: 2P %s", app.cfg.Slot, fail)
			showOSD(L("2P側のステートセーブに失敗しました"))
			return
		}
	}
	err := writeStates(statePath(app.cfg.Slot), buf, buf2)
	logf("save state slot %d: %v", app.cfg.Slot, err)
	if err != nil {
		showOSD(L("書き込みに失敗: ") + err.Error())
		return
	}
	writeSRAM()
	if app.p2 != nil {
		writeSRAM2()
		showOSD(fmt.Sprintf(L("スロット%d に 1P・2P をセーブしました"), app.cfg.Slot))
		return
	}
	showOSD(fmt.Sprintf(L("スロット%d にセーブしました"), app.cfg.Slot))
}

func loadState() {
	p := app.core
	if p == nil || !p.Has("emu_state_load") {
		return
	}
	b, err := os.ReadFile(statePath(app.cfg.Slot))
	if err != nil || len(b) == 0 {
		showOSD(fmt.Sprintf(L("スロット%d は空です"), app.cfg.Slot))
		return
	}
	// Known older formats (v0.8.8 and the 0.8.9a candidate) are
	// converted by the core on load; the original file is left as-is
	// and the next save writes the current format. Any other size is
	// an unknown format: say so plainly instead of the generic
	// load-failure OSD, so the reason is not a mystery.
	want := int(p.Call("emu_state_size"))
	converted := len(b) != want && isOldStateSize(len(b)) // an older core DLL may still use an old size itself
	if want > 0 && len(b) != want && !converted {
		logf("load state slot %d refused: state size %d, current format %d (unknown format)", app.cfg.Slot, len(b), want)
		msgBox(app.hwnd, L("このステートは対応していない形式のため読み込めません。\n別のソフトのステートか、壊れている可能性があります。"), L("ステートの読み込み"), MB_ICONERROR)
		return
	}
	// A state saved with a cartridge extension (g.mbc == 7) cannot be
	// loaded without that extension: the core would run it as ROM-only
	// and the cartridge banks would break. Refuse, and point at the
	// missing cart_*.dll, instead of leaving a broken game running.
	// (Claude's caution 2, 2026-12-05.)
	if mbc, ok := stateMBC(b, p.Call("emu_state_size")); ok && mbc == cartMBCExternal && app.cartExt == nil {
		logf("load state slot %d refused: state needs a cartridge extension (mbc=7), none attached", app.cfg.Slot)
		msgBox(app.hwnd, L("このステートはカートリッジ拡張を使って保存されています。\n対応する cart_*.dll を plugins フォルダに置いてください。"), L("ステートの読み込み"), MB_ICONERROR)
		return
	}
	sides := []stateSide{coreStateSide(p, savePath(), b)}
	converted2 := false
	if app.p2 != nil {
		b2, err := os.ReadFile(statePath(app.cfg.Slot) + linkStateSuffix)
		if err != nil || len(b2) == 0 {
			// 1P alone would go back in time and 2P would not.
			logf("load state slot %d: no 2P state (%v)", app.cfg.Slot, err)
			if !msgBoxLose(app.hwnd, L(stateTextNo2P), L("ステートの読み込み")) {
				return
			}
		} else {
			if mbc, ok := stateMBC(b2, app.p2.core.Call("emu_state_size")); ok && mbc == cartMBCExternal && app.p2.cartExt == nil {
				logf("load state 2P slot %d refused: state needs a cartridge extension (mbc=7), none attached", app.cfg.Slot)
				showOSD(L("2P側のステートは拡張が必要なので、どちらも読み込みませんでした"))
				return
			}
			sides = append(sides, coreStateSide(app.p2.core, p2SavePath(), b2))
			converted2 = len(b2) != want && isOldStateSize(len(b2)) // both players run the same core
		}
	}
	if app.p2 != nil {
		// A loaded game says itself what it is sending; a byte of the
		// game before the load must not reach the other one.
		sides[0].loaded = func() { app.p2.pend1 = -1 }
		if len(sides) == 2 {
			sides[1].loaded = func() { app.p2.pend2 = -1 }
		}
	}
	at, err := loadStates(sides)
	if app.p2 != nil {
		app.p2.resume(p, app.p2.core)
	}
	logf("load state slot %d: %d side(s), size=%d: %v", app.cfg.Slot, len(sides), len(b), err)
	switch {
	case errors.Is(err, errStateBackup):
		msgBox(app.hwnd, L(stateTextNoBackup)+sides[at].sav+".bak", L("ステートの読み込み"), MB_ICONERROR)
		return
	case errors.Is(err, errStateRollback):
		msgBox(app.hwnd, L(stateTextNoRollback)+sides[at].sav+".bak", L("ステートの読み込み"), MB_ICONERROR)
		return
	case errors.Is(err, errStateRefused) && at == 1:
		showOSD(L("2P側のステートを読み込めないので、どちらも読み込みませんでした"))
		return
	case err != nil:
		showOSD(L("このステートは読み込めません（別のROM・バージョンか、こわれています）"))
		return
	}
	if converted {
		logf("load state slot %d: converted old format (%d bytes) to current (%d bytes)", app.cfg.Slot, len(b), want)
		msgBox(app.hwnd, L("旧バージョンのステートを、新しい形式に変換して読み込みました。\n元のファイルは変更していません。次にセーブすると新しい形式で保存されます。"), L("ステートの読み込み"), MB_ICONINFORMATION)
	}
	app.prev = nil
	mobileReset()        // a loaded game and the adapter must forget old bytes together
	filterResetAll()     // plugin filters: forget the pre-load screen
	dbgInvalidateMem()   // new state: no false "changed" bytes in the debugger
	audioLogInvalidate() // new state: no false changes in the audio log
	if len(sides) == 2 {
		app.p2.prev = nil
		if converted2 {
			showOSD(fmt.Sprintf(L("スロット%d の 1P・2P をロードしました（旧形式を変換）"), app.cfg.Slot))
		} else {
			showOSD(fmt.Sprintf(L("スロット%d の 1P・2P をロードしました"), app.cfg.Slot))
		}
		return
	}
	if app.p2 != nil {
		showOSD(fmt.Sprintf(L("スロット%d をロードしました（2P側のステートなし）"), app.cfg.Slot))
		return
	}
	showOSD(fmt.Sprintf(L("スロット%d をロードしました"), app.cfg.Slot))
}

// coreStateSide is a running core for loadStates.
func coreStateSide(p *Plugin, sav string, state []byte) stateSide {
	return stateSide{
		state: state,
		sav:   sav,
		snap: func() ([]byte, error) {
			b, fail := coreStateBytes(p)
			if fail != "" {
				return nil, errors.New(fail)
			}
			return b, nil
		},
		load: func(b []byte) bool {
			return p.Call("emu_state_load", uintptr(unsafe.Pointer(&b[0])), uintptr(len(b))) != 0
		},
		sram: func() ([]byte, error) {
			n := p.Call("emu_sram_size")
			if n == 0 {
				return nil, nil
			}
			b := make([]byte, n)
			if p.Call("emu_sram_save", uintptr(unsafe.Pointer(&b[0])), n) == 0 {
				return nil, errors.New("emu_sram_save failed")
			}
			return b, nil
		},
	}
}

// loadBootROMs passes the user's own boot ROM dumps (if any) from the bios folder to the core.
// It does nothing when the bios option is off (config.ini: bios=0).
func loadBootROMs(p *Plugin) {
	if !app.cfg.Bios {
		return
	}
	if !p.Has("emu_load_bootrom") {
		return
	}
	for _, name := range []string{"dmg_boot.bin", "DMG_ROM.bin", "dmg.bin", "cgb_boot.bin", "CGB_ROM.bin", "cgb.bin"} {
		b, err := os.ReadFile(filepath.Join(app.exeDir, "bios", name))
		if err == nil && (len(b) == 0x100 || len(b) == 0x900) {
			p.Call("emu_load_bootrom", uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
		}
	}
}

func setOption(p *Plugin, key string, on bool) {
	if p == nil || !p.Has("emu_set_option") {
		return
	}
	k := append([]byte(key), 0)
	p.Call("emu_set_option", uintptr(unsafe.Pointer(&k[0])), uintptr(boolInt(on)))
}

// setOptionInt passes an integer-valued option to the core (same channel as
// setOption; used for "hardware", the GBHardware model number, Core Phase 7).
func setOptionInt(p *Plugin, key string, v int) {
	if p == nil || !p.Has("emu_set_option") {
		return
	}
	k := append([]byte(key), 0)
	p.Call("emu_set_option", uintptr(unsafe.Pointer(&k[0])), uintptr(v))
}

func applyPalette() {
	applyPaletteTo(app.core)
	if app.p2 != nil {
		applyPaletteTo(app.p2.core)
		app.p2.prev = nil
	}
}

func applyPaletteTo(core *Plugin) {
	if core == nil {
		return
	}
	saved := app.core
	app.core = core
	defer func() { app.core = saved }()
	setOption(core, "color_correction", app.cfg.ColorCorrection)
	setOption(core, "pop_reduction", app.cfg.PopReduction)
	if app.core != nil && app.core.Has("emu_set_palette") {
		c := palettes[app.cfg.Palette].Colors
		app.core.Call("emu_set_palette", uintptr(unsafe.Pointer(&c[0])))
	}
}

// applyPaletteMenu: the palette-menu path (fix24, 0.8.7.1). Like
// applyPalette, plus the SGB menu palette: in SGB mode the chosen
// palette also applies to the SGB display (emu_set_sgb_palette),
// so the colour menu works for SGB games like Tamagotchi and
// Pomape World. Used only where the user (re-)applies a palette
// choice: the palette menu itself, hardware change, and force-DMG.
// ROM load deliberately keeps plain applyPalette, so an SGB game
// still opens in the SGB default grayscale, as on real hardware.
func applyPaletteMenu() {
	applyPalette()
	applySGBPaletteTo(app.core)
	if app.p2 != nil {
		applySGBPaletteTo(app.p2.core)
	}
}

func applySGBPaletteTo(core *Plugin) {
	if core == nil || !core.Has("emu_set_sgb_palette") {
		return
	}
	saved := app.core
	app.core = core
	defer func() { app.core = saved }()
	c := palettes[app.cfg.Palette].Colors
	app.core.Call("emu_set_sgb_palette", uintptr(unsafe.Pointer(&c[0])))
}

// applySGBBorderMode: the SGB-frame menu path (fix25, 0.8.7.2).
// Sends the configured border source (0 = game's border, 1 =
// original MusashiGB border) to the loaded core(s). A core without
// the export keeps its default (game's border). Called on ROM load,
// on link start, and on menu change; the mode itself survives a
// reset (it is a user setting, not game state), but re-applying is
// harmless and covers a freshly loaded core.
func applySGBBorderMode() {
	applySGBBorderModeTo(app.core)
	if app.p2 != nil {
		applySGBBorderModeTo(app.p2.core)
	}
}

func applySGBBorderModeTo(core *Plugin) {
	if core == nil || !core.Has("emu_set_sgb_border_mode") {
		return
	}
	core.Call("emu_set_sgb_border_mode", uintptr(app.cfg.SGBBorder))
}

func shellOpen(path string) {
	pShellExecuteW.Call(app.hwnd, uintptr(unsafe.Pointer(u16("open"))), uintptr(unsafe.Pointer(u16(path))), 0, 0, SW_SHOW)
}

// ------------------------------------------------------------------ input

func keyBit(vk int) uint32 {
	for i, k := range app.cfg.Keys {
		if k == vk {
			return 1 << uint(i)
		}
	}
	return 0
}

// key binding wizard order: Up, Down, Left, Right, A, B, Start, Select (as bit indexes)
var bindOrder = []int{2, 3, 1, 0, 4, 5, 7, 6}
var bindNames = []string{L("右"), L("左"), L("上"), L("下"), "A", "B", "SELECT", "START"}

func bindPrompt() {
	app.osd = fmt.Sprintf(L("【キー設定 %d/8】「%s」に使うキーを押してください（Escで中止）"), app.bindIdx+1, L(bindNames[bindOrder[app.bindIdx]]))
	app.osdUntil = time.Now().Add(time.Hour)
	draw()
}

// startKeyBindWizard starts the keyboard bind wizard (the old
// keyboard-only binding, kept alongside the unified input settings
// dialog). It is invoked from the dialog's "キーボード設定..." button.
func startKeyBindWizard() {
	app.bindBackup = app.cfg.Keys
	app.bindIdx = 0
	app.keys = 0
	bindPrompt()
}

// vkFromModifier turns the generic Shift/Ctrl/Alt code into the left/right specific one.
func vkFromModifier(vk int, down bool) int {
	l, r := 0xA0, 0xA1
	if vk == 0x11 {
		l, r = 0xA2, 0xA3
	} else if vk == 0x12 {
		l, r = 0xA4, 0xA5
	}
	ls, _, _ := pGetKeyState.Call(uintptr(l))
	rs, _, _ := pGetKeyState.Call(uintptr(r))
	lDown, rDown := int16(ls) < 0, int16(rs) < 0
	if down {
		if rDown && !lDown {
			return r
		}
		return l
	}
	// key released: the side that is no longer down (prefer one that is bound)
	if !rDown && keyBit(r) != 0 {
		return r
	}
	if !lDown {
		return l
	}
	return r
}

func ctrlDown() bool {
	r, _, _ := pGetKeyState.Call(0x11)
	return int16(r) < 0
}

func altDown() bool {
	r, _, _ := pGetKeyState.Call(0x12)
	return int16(r) < 0
}

// sgbRunning: the game is running on a Super Game Boy now.
func sgbRunning() bool { return app.core != nil && app.core.Call("emu_sgb_active") != 0 }

// sgbSelected: running there, or that is the machine that was chosen.
func sgbSelected() bool {
	return app.cfg.Hardware == hwSGB || app.cfg.Hardware == hwSGB2 || sgbRunning()
}

// gameKeys is what the game in this window sees (not link play).
func gameKeys() uint32 {
	p1 := app.sgbMenu.pass(app.keys | app.padKeys)
	if app.cfg.SGBSwapAB && sgbRunning() {
		p1 = sgbSwapAB(p1)
	}
	return seatKeys(p1, app.seatKeys, app.cfg.SGBPlayers)
}

func pollPad() {
	// Unified input settings (0.8.7): each player reads from the
	// device assigned to them by name (DirectInput, XInput or
	// DualShock 4). An unassigned or disconnected device reads as 0;
	// the keyboard still drives the player (app.keys).
	app.padKeys = padKeysForPlayer(1)
	app.seatKeys = [3]uint32{}
	if app.p2 != nil {
		app.p2.padKeys = 0
		if app.cfg.seatFree(2) {
			app.p2.padKeys = padKeysForPlayer(2)
		}
	} else if sgbRunning() {
		for p := 2; p <= seatMax(app.cfg.SGBPlayers); p++ {
			if app.cfg.seatFree(p) {
				app.seatKeys[p-2] = padKeysForPlayer(p)
			}
		}
	}
	sgbMenuPoll()
	// Pad button capture (0.8.7 DirectInput, fix37 XInput/DS4):
	// while the unified input settings dialog waits for a button
	// press, watch the device being remapped for a new press and
	// assign it. The capture reads from whichever input API the
	// selected device belongs to; each kind keeps its own previous
	// raw state for edge detection.
	if app.padBindIdx >= 0 {
		switch app.padBindKind {
		case padXInput:
			if cur, ok := xinputReadRaw(app.padBindXInput); ok {
				if src, found := xinputDetectNewPress(cur, app.padBindPrevXInput); found {
					padBindAssign(src)
				}
				app.padBindPrevXInput = cur
			}
		case padDS4:
			if st, ok := ps4LiveState(app.padBindDS4Slot); ok {
				if src, found := ps4DetectNewPress(st, app.padBindPrevDS4); found {
					padBindAssign(src)
				}
				app.padBindPrevDS4 = st
			}
		default: // padDirectInput
			src, buttons, pov, x, y, found := joyDetectNewPress(app.padBindJoyID, app.padBindPrevButtons, app.padBindPrevPOV, app.padBindPrevX, app.padBindPrevY)
			app.padBindPrevButtons = buttons
			app.padBindPrevPOV = pov
			app.padBindPrevX = x
			app.padBindPrevY = y
			if found {
				padBindAssign(src)
			}
		}
	}
}

// padConnected reports whether XInput controller index (0-3) is plugged in.
func padConnected(index int) bool {
	if app.xinput == nil || index < 0 || index > 3 {
		return false
	}
	var st [16]byte
	r, _, _ := app.xinput.Call(uintptr(index), uintptr(unsafe.Pointer(&st[0])))
	return r == 0
}

func readPad(index int) uint32 {
	st, ok := xinputReadRaw(index)
	if !ok {
		return 0
	}
	// The fixed mapping lives in xinputmap.go (xinputLegacyKeys)
	// so the Linux test run can exercise it.
	k, ff := xinputLegacyKeys(st, sgbMenuCan())
	if ff {
		app.fastHold = true
	}
	return k
}

// setIR passes the remote-control (infrared) light to the core
// (Chee Chai Alien, $FF56 Stage 1). The core blinks the light at 38kHz;
// the host only passes on/off. A plugin without emu_set_ir ignores the
// call (Call returns 0 for a missing export). Called by remote.tick.
func setIR(on bool) {
	if app.core == nil {
		return
	}
	v := uintptr(0)
	if on {
		v = 1
	}
	app.core.Call("emu_set_ir", v)
}

func onKey(vk int, down, repeat bool) bool {
	if app.padBindIdx >= 0 {
		// DirectInput pad button capture (0.8.7): Esc cancels it;
		// other keys are swallowed while waiting for a pad button
		// (the capture is driven by the pad, not the keyboard).
		if !down || repeat {
			return true
		}
		if vk == 0x1B {
			padBindCancel()
			padUpdateFuncCombos()
			if app.padWin != 0 {
				setText(app.padStatusLabel, L("ボタンの割り当てを中止しました"))
			}
			return true
		}
		return true
	}
	if app.bindIdx >= 0 {
		if !down || repeat {
			return true
		}
		if vk == 0x1B {
			app.bindIdx = -1
			app.cfg.Keys = app.bindBackup
			showOSD(L("キー設定を中止しました"))
			return true
		}
		if vk == 0x10 || vk == 0x11 || vk == 0x12 { // modifier keys: use the specific key code
			vk = vkFromModifier(vk, true)
		}
		bit := bindOrder[app.bindIdx]
		for i := range app.cfg.Keys { // a key can only have one function
			if app.cfg.Keys[i] == vk {
				app.cfg.Keys[i] = 0
			}
		}
		app.cfg.Keys[bit] = vk
		app.bindIdx++
		if app.bindIdx >= len(bindOrder) {
			app.bindIdx = -1
			saveConfig(filepath.Join(app.exeDir, "config.ini"), app.cfg)
			showOSD(L("キー設定を保存しました"))
		} else {
			bindPrompt()
		}
		return true
	}
	if vk == 0x10 || vk == 0x11 || vk == 0x12 {
		if v := vkFromModifier(vk, down); keyBit(v) != 0 {
			vk = v
		}
	}
	if bit := keyBit(vk); bit != 0 && !(ctrlDown() && vk != 0xA2 && vk != 0xA3) {
		if down {
			app.keys |= bit
		} else {
			app.keys &^= bit
		}
		return true
	}
	if sgbKeyDown(vk, down) {
		return true
	}
	if vk == 0x09 { // Tab: hold to fast-forward
		if app.tabDown != down {
			filterResetAll() // fast-forward toggle: the plugin's history is stale
		}
		app.tabDown = down
		return true
	}
	if vk == 'R' && !ctrlDown() && !repeat { // R: hold for the IR remote (Chee Chai Alien, $FF56 Stage 1)
		remote.key = down
		return true
	}
	if !down || repeat {
		return false
	}
	ctrl := ctrlDown()
	switch {
	case ctrl && vk == 'O':
		// fix34: Ctrl+O shows the sidebar ROM list (same as
		// File > "ROMを開く..."), not the file dialog.
		command(idOpen)
	case ctrl && vk == 'R':
		command(idReset)
	case ctrl && vk >= '1' && vk <= '6':
		setWindowScale(vk - '0')
	case !ctrl && vk >= '1' && vk <= '9':
		command(idSlotBase + vk - '0')
	case vk == 0x74: // F5
		saveState()
	case vk == 0x76: // F7
		loadState()
	case vk == 0x78: // F9
		filterCycle()
	case vk == 0x71: // F2: which console the keyboard controls in link play
		if app.p2 != nil {
			app.active ^= 1
			app.keys = 0
			showOSD(fmt.Sprintf(L("キーボードで %dP を操作します"), app.active+1))
			updateTitle()
		}
	case vk == 0x7A: // F11
		toggleFullscreen()
	case vk == 0x1B: // Esc
		if lights.waiting() {
			lights.cancel()
		} else if app.fullscreen {
			toggleFullscreen()
		}
	case vk == 'P':
		command(idPause)
	case vk == 'M':
		command(idMute)
	default:
		return false
	}
	return true
}

// currentFilterChoice resolves the configured filter selection to
// the filter that actually runs (the named plugin variant when its
// DLL is loaded, otherwise the built-in filter index).
func (a *App) currentFilterChoice() filterChoice {
	return filterResolveChoice(a.cfg.Filter, a.cfg.FilterPlugin, a.filterPlugins)
}

// currentFilterSystem is the screen system of the current 1P frame
// (DMG/CGB/SGB), or false when there is no frame yet to tell from.
func currentFilterSystem() (int, bool) {
	if app.core == nil || app.shown == nil {
		return 0, false
	}
	isColor := app.core.Has("emu_is_color") && app.core.Call("emu_is_color") != 0
	return filterSystemFor(app.shown.W, app.shown.H, isColor), true
}

// filterSelect applies a filter choice from the menu or F9: it
// stores the selection in the config (saved at once, so it survives
// a crash as well as a clean exit) and shows it on screen.
func filterSelect(c filterChoice) {
	if c.plugin == nil {
		app.cfg.Filter = c.builtin
		app.cfg.FilterPlugin = ""
	} else {
		app.cfg.Filter = FilterNearest
		app.cfg.FilterPlugin = filterSelFor(c.plugin, c.variant)
	}
	// The plugin sessions stay open across selections, so without a
	// reset the first frame after switching back to a plugin filter
	// would mix in the ghosting left over from before the switch.
	filterResetAll()
	saveConfig(filepath.Join(app.exeDir, "config.ini"), app.cfg)
	showOSD(L("フィルター: ") + filterLabel(app.currentFilterChoice()))
}

// filterCycle advances to the next filter in menu order (the five
// built-ins first, then the plugin variants) and applies it (F9).
func filterCycle() {
	total := FilterCount + len(app.filterMenu)
	if total <= 0 {
		return
	}
	choice := app.currentFilterChoice()
	idx := -1
	if choice.plugin == nil {
		idx = choice.builtin
	} else {
		for i, m := range app.filterMenu {
			if m.plugin == choice.plugin && m.variant == choice.variant {
				idx = FilterCount + i
				break
			}
		}
	}
	next := (idx + 1) % total
	if next < FilterCount {
		filterSelect(filterChoice{builtin: next})
	} else {
		m := app.filterMenu[next-FilterCount]
		filterSelect(filterChoice{builtin: -1, plugin: m.plugin, variant: m.variant})
	}
}

// filterResetAll forgets both screens' plugin sessions' previous
// frames (the DLLs' reset): reset, state load, fast-forward toggle,
// hardware / force-DMG restart (FilterApi item 5). The sessions stay
// open; only their history is cleared.
func filterResetAll() {
	app.filterSess.filterSessReset()
	if app.p2 != nil {
		app.p2.filterSess.filterSessReset()
	}
}

// filterCloseAll closes both screens' plugin sessions (ROM change /
// close): the plugin's static session slots are freed, and a
// previously failed plugin may be tried again on the next game.
func filterCloseAll() {
	app.filterSess.filterSessClose()
	if app.p2 != nil {
		app.p2.filterSess.filterSessClose()
	}
}

// ------------------------------------------------------------------ commands

func command(id int) {
	switch {
	case id == idOpen:
		// fix34: "ROMを開く" shows the sidebar only — no file
		// dialog. The sidebar list is the ROM picker now; focus
		// moves to it so arrow keys + Enter pick a ROM at once.
		// The game keeps running; showing the sidebar only
		// resizes the window. A ROM outside roms/ opens from
		// Explorer via File > "roms フォルダを開く" (fix35:
		// "別の場所から ROM を開く..." was retired — the
		// Explorer route does the same job).
		// fix35: toggles — pressing Ctrl+O / "ROMを開く..." again
		// closes the sidebar.
		romSidebarToggleOpen()
	case id == idReset:
		if app.core != nil {
			writeSRAM()
			app.core.Call("emu_reset")
			mobileReset()
			if app.p2 != nil {
				writeSRAM2()
				app.p2.reset()
			}
			tiltReset(1) // extension carts: re-take the level (neutral)
			if app.p2 != nil {
				tiltReset(2)
			}
			filterResetAll()     // plugin filters: forget the previous screen
			dbgInvalidateMem()   // new game state: no false "changed" bytes
			audioLogInvalidate() // new game state: no false changes in the audio log
			showOSD(L("リセットしました"))
		}
	case id >= idLinkAudioBase && id < idLinkAudioBase+3:
		app.cfg.LinkAudio = id - idLinkAudioBase
		showOSD([]string{L("通信プレイの音声: 操作中の側だけ"), L("通信プレイの音声: 1Pだけ"), L("通信プレイの音声: 両方")}[app.cfg.LinkAudio])
	case id == idLinkStart:
		startLink()
	case id == idLinkStop:
		if linkSafeToStop() {
			stopLink()
			showOSD(L("通信プレイを終了しました"))
		}
	case id == idMobile:
		toggleMobile()
	case id == idClose:
		if saveSafeToClose() {
			closeROM()
		}
	case id == idExit:
		if saveSafeToClose() {
			pDestroyWindow.Call(app.hwnd)
		}
	case id == idOpenRomDir:
		// fix33: make sure roms/ exists before opening it in
		// Explorer, so the folder opens even on a fresh install.
		os.MkdirAll(filepath.Join(app.exeDir, "roms"), 0755)
		shellOpen(filepath.Join(app.exeDir, "roms"))
	case id == idOpenLogDir:
		shellOpen(filepath.Join(app.exeDir, "logs"))
	case id == idLangJa || id == idLangEn:
		setLanguage(id - idLangJa)
	case id == idOpenSaveDir:
		shellOpen(filepath.Join(app.exeDir, "saves"))
	case id == idPluginDir:
		shellOpen(filepath.Join(app.exeDir, "plugins"))
	case id == idStateSave:
		saveState()
	case id == idStateLoad:
		loadState()
	case id > idSlotBase && id <= idSlotBase+9:
		app.cfg.Slot = id - idSlotBase
		showOSD(fmt.Sprintf(L("スロット%d を選択"), app.cfg.Slot))
		updateTitle()
	case id > idSizeBase && id <= idSizeBase+6:
		setWindowScale(id - idSizeBase)
	case id == idFull:
		toggleFullscreen()
	case id == idRomSidebar:
		romSidebarToggle()
	case id >= idFilterBase && id < idFilterBase+FilterCount:
		filterSelect(filterChoice{builtin: id - idFilterBase})
	case id >= idFilterPluginBase && id < idFilterPluginBase+len(app.filterMenu):
		m := app.filterMenu[id-idFilterPluginBase]
		filterSelect(filterChoice{builtin: -1, plugin: m.plugin, variant: m.variant})
	case id >= idPalBase && id < idPalBase+len(palettes):
		app.cfg.Palette = id - idPalBase
		applyPaletteMenu()
		app.prev = nil
		showOSD(L("パレット: ") + L(palettes[app.cfg.Palette].Name))
	case id >= idSGBBorderBase && id < idSGBBorderBase+2:
		// SGB frame source (fix25, 0.8.7.2): the game's border
		// (real hardware) or the original MusashiGB border. Applies
		// at once; saved to config.ini so it survives a restart.
		app.cfg.SGBBorder = id - idSGBBorderBase
		applySGBBorderMode()
		saveConfig(filepath.Join(app.exeDir, "config.ini"), app.cfg)
		if app.cfg.SGBBorder == 1 {
			showOSD(L("SGBフレーム: オリジナルのボーダー"))
		} else {
			showOSD(L("SGBフレーム: ゲームのボーダー"))
		}
	case id == idBootAnim:
		app.cfg.BootAnim = !app.cfg.BootAnim
		if app.core != nil {
			setOption(app.core, "boot_anim", app.cfg.BootAnim)
		}
		if app.cfg.BootAnim {
			showOSD(L("起動演出: オン（次のROM読み込み・リセットから）"))
		} else {
			showOSD(L("起動演出: オフ"))
		}
	case id == idForceDMG:
		app.cfg.ForceDMG = !app.cfg.ForceDMG
		if app.core != nil && app.dualGame {
			writeSRAM()
			setOption(app.core, "force_dmg", app.cfg.ForceDMG)
			app.core.Call("emu_reset")
			mobileReset()
			if app.p2 != nil { // both start again, or the two are out of step
				writeSRAM2()
				setOption(app.p2.core, "force_dmg", app.cfg.ForceDMG)
				app.p2.reset()
			}
			filterResetAll() // plugin filters: forget the previous screen
			applyPaletteMenu()
			app.prev = nil
			if app.cfg.ForceDMG {
				showOSD(L("白黒（初代ゲームボーイ）モードで再起動しました"))
			} else {
				showOSD(L("カラーモードで再起動しました"))
			}
		}
	case id >= idHwBase && id < idHwBase+7:
		// Core Phase 7: hardware model selection. Unlike force_dmg this
		// affects every ROM (JOYP/DIV/NR52 initial values), so a loaded
		// game restarts on the newly selected model.
		if (app.p2 != nil || app.mobile != nil) && id-idHwBase == hwSGB {
			msgBox(app.hwnd, L(linkTextNoSGB), appName, MB_ICONINFORMATION)
			return
		}
		app.cfg.Hardware = id - idHwBase
		saveConfig(filepath.Join(app.exeDir, "config.ini"), app.cfg)
		if app.core != nil {
			writeSRAM()
			setOptionInt(app.core, "hardware", app.cfg.Hardware)
			app.core.Call("emu_reset")
			mobileReset()
			if app.p2 != nil {
				writeSRAM2()
				setOptionInt(app.p2.core, "hardware", app.cfg.Hardware)
				app.p2.reset()
			}
			filterResetAll() // plugin filters: forget the previous screen
			applyPaletteMenu()
			app.prev = nil
			dbgInvalidateMem()   // new game state: no false "changed" bytes
			audioLogInvalidate() // new game state: no false changes in the audio log
			showOSD(L("機種: ") + []string{L("自動"), "DMG0", "DMG", "MGB", "SGB", "SGB2", "CGB"}[app.cfg.Hardware])
		}
	case id == idPopReduce:
		app.cfg.PopReduction = !app.cfg.PopReduction
		applyPalette()
		if app.cfg.PopReduction {
			showOSD(L("ポップノイズ軽減: オン"))
		} else {
			showOSD(L("ポップノイズ軽減: オフ（実機どおり）"))
		}
	case id == idColorCorr:
		app.cfg.ColorCorrection = !app.cfg.ColorCorrection
		applyPalette()
		app.prev = nil
	case id >= idGhostBase && id < idGhostBase+3:
		app.cfg.Ghost = id - idGhostBase
		app.prev = nil
		showOSD([]string{L("残像: なし"), L("残像: 2フレーム合成"), L("残像: 実機液晶風")}[app.cfg.Ghost])
	case id == idPause:
		setPaused(!app.paused)
	case id == idDebugOpen:
		openDebugger()
	case id == idAudioLog:
		openAudioLog()
	case id == idPPUTrace:
		ppuTraceSet(!ppuTraceOn)
	case id >= idDumpSysBase && id < idDumpSysBase+len(dumpAvailableSystems()):
		// Dump system (0.8.7): remember the choice and show the
		// checkmark. ROM dumps use it as DumperCart.system; save
		// dumps only when it matches the loaded ROM.
		app.cfg.DumpSystem = dumpAvailableSystems()[id-idDumpSysBase]
		saveConfig(filepath.Join(app.exeDir, "config.ini"), app.cfg)
		refreshMenuChecks()
		showOSD(L("吸い出しの機種: ") + L(dumpSystemLabel(app.cfg.DumpSystem)))
	case id >= idDumpPluginBase && id < idDumpPluginBase+len(app.dumperPlugins):
		openDumpPluginWindow(app.dumperPlugins[id-idDumpPluginBase])
	case id == idFast:
		app.fastToggle = !app.fastToggle
		filterResetAll() // fast-forward toggle: the plugin's history is stale
	case id == idMute:
		app.muted = !app.muted
		if app.muted {
			showOSD(L("ミュート"))
		} else {
			showOSD(L("ミュート解除"))
		}
	case id == idPad1Settings:
		openPadSettingsWindow(1)
	case id == idPad2Settings:
		openPadSettingsWindow(2)
	case id == idPad3Settings:
		openPadSettingsWindow(3)
	case id == idSGBMenu:
		sgbMenuToggle()
	case id == idPad4Settings:
		openPadSettingsWindow(4)
	case id >= idSeatsBase && id < idSeatsBase+len(seatsChoices):
		app.cfg.SGBPlayers = seatsChoices[id-idSeatsBase]
		saveConfig(filepath.Join(app.exeDir, "config.ini"), app.cfg)
		refreshMenuChecks()
	case id == idTiltCalib:
		tiltCalibOpen()
	case id == idVolDialog:
		openVolumeWindow()
	case id >= idPluginBase && id < idPluginBase+len(app.plugins):
		p := app.plugins[id-idPluginBase]
		msgBox(app.hwnd, fmt.Sprintf(L("%s\n\nファイル: %s\n対応拡張子: %s"), p.Name, p.Path, strings.Join(p.Exts, ", ")), L("プラグイン情報"), MB_ICONINFORMATION)
	case id >= idToolBase && id < idToolBase+len(app.tools):
		toolOpenWindow(app.tools[id-idToolBase])
	case id == idMuppi:
		muppiOpenWindow(app.muppi)
	case id == idMuppiRestore:
		muppiRestoreStart()
	case id == idPluginInfo:
		info := pluginInfoFrom(app.plugins, app.cartExts, app.cartExt, app.dumperPlugins, app.filterPlugins, app.pluginErrs, app.cartExtErrs, app.dumperErrs, app.filterErrs)
		var tools, refused []string
		if app.muppi != nil {
			tools = append(tools, "muppi.dll  "+L("ムッピー")+" "+app.muppi.version)
		} else if app.muppiErr != "" {
			refused = append(refused, app.muppiErr)
		}
		for _, t := range app.tools {
			tools = append(tools, strings.TrimSpace(t.name+"  "+t.dispName(app.cfg.Lang == 1)+" "+t.version))
		}
		refused = append(refused, app.toolErrs...)
		info += toolInfoText(L("仲間"), L("仲間（読み込まなかったもの）"), tools, refused)
		msgBox(app.hwnd, info, L("プラグイン情報"), MB_ICONINFORMATION)
	case id == idKeys:
		msgBox(app.hwnd, keysHelp(), L("操作方法"), MB_ICONINFORMATION)
	case id == idAbout:
		core := ""
		if app.core != nil && app.core.Has("emu_core_version") {
			core = cstr(app.core.Call("emu_core_version"))
		} else if len(app.plugins) > 0 && app.plugins[0].Has("emu_core_version") {
			core = cstr(app.plugins[0].Call("emu_core_version"))
		}
		msgBox(app.hwnd, fmt.Sprintf(L("MusashiGB バージョン %s（コア %s）\nプラグイン方式のゲームボーイ / ゲームボーイカラー エミュレータ\n\nコアは plugins フォルダの DLL として読み込まれます。\n仕様は sdk/emu_plugin.h を参照してください。\n動作記録: logs フォルダ"), appVersion, core), L("MusashiGBについて"), MB_ICONINFORMATION)
	case id >= idRecentBase && id < idRecentBase+len(app.cfg.Recent):
		loadROM(app.cfg.Recent[id-idRecentBase])
	}
	refreshMenuChecks()
}

// pluginInfoLabelsCurrent builds the translated labels for the info
// screen from L().
func pluginInfoLabelsCurrent() pluginInfoLabels {
	return pluginInfoLabels{
		console:  L("ゲーム機"),
		cart:     L("カート"),
		dumper:   L("吸い出し機"),
		filter:   L("フィルター"),
		refused:  L("読み込まなかったもの"),
		none:     L("なし"),
		file:     L("ファイル:"),
		exts:     L("対応拡張子:"),
		attached: L("← 今のゲームで使用中"),
	}
}

// pluginInfoFrom converts the live plugin registries into the
// plugin info screen text (five sections). The refused list is the
// four loaders' errs in startup order (cores, carts, dumpers,
// filters). The cart types are probed here (cartExtTypes) so the
// pure builder (pluginInfoText, plugininfo.go) stays testable on
// Linux.
func pluginInfoFrom(cores []*Plugin, carts []*cartExt, attached *cartExt, dumpers []*dumperPlugin, filters []*filterPlugin, coreErrs, cartErrs, dumperErrs, filterErrs []string) string {
	var cs []pluginInfoCore
	for _, p := range cores {
		v := ""
		if p.Has("emu_core_version") {
			v = cstr(p.Call("emu_core_version"))
		}
		cs = append(cs, pluginInfoCore{name: p.Name, version: v, path: p.Path, exts: p.Exts})
	}
	var ca []pluginInfoCart
	for _, e := range carts {
		ca = append(ca, pluginInfoCart{name: e.name, types: cartExtTypes(e), attached: e == attached})
	}
	var du []pluginInfoDumper
	for _, d := range dumpers {
		du = append(du, pluginInfoDumper{name: d.name, dispName: d.dispName, dispVersion: d.dispVersion, systems: d.systems})
	}
	var fi []pluginInfoFilter
	for _, f := range filters {
		fi = append(fi, pluginInfoFilter{name: f.name, dispName: f.dispName, dispVersion: f.dispVersion, systems: filterSystemsText(f.systems)})
	}
	var refused []string
	refused = append(refused, coreErrs...)
	refused = append(refused, cartErrs...)
	refused = append(refused, dumperErrs...)
	refused = append(refused, filterErrs...)
	return pluginInfoText(pluginInfoLabelsCurrent(), cs, ca, du, fi, refused)
}

func keysHelp() string {
	return L("ゲーム操作（初期設定。操作 > 1P操作設定／2P操作設定で変更可）\n  十字キー: 矢印キー\n  A: X    B: Z\n  START: Enter    SELECT: Backspace\n  Xbox・PS4・DirectInputコントローラー対応（右トリガーで早送り）\n\n機能\n  Ctrl+O  ROMを開く（ウィンドウへのドラッグ&ドロップも可）\n  Ctrl+R  リセット\n  F5 / F7  ステートセーブ / ロード\n  1～9  スロット選択\n  Ctrl+1～6  画面サイズ\n  F9  フィルター切替\n  F11 / Alt+Enter  フルスクリーン（Escで解除）\n  Tab（長押し）  早送り\n  P  一時停止    M  ミュート\n  R（長押し）  赤外線リモコン（ちっちゃいエイリアン）\n  F2  通信プレイ中に操作する側（1P/2P）を切替")
}

// ------------------------------------------------------------------ wndproc

func wndProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	defer logPanic("window")
	switch msg {
	case WM_COMMAND:
		// ROM sidebar (0.8.7 fix14): list double-click and the
		// « / » buttons arrive here as control notifications.
		if romSidebarWndCommand(wp, lp) {
			return 0
		}
		command(loword(wp))
		return 0
	case WM_KEYDOWN, WM_KEYUP:
		if onKey(int(wp), msg == WM_KEYDOWN, lp&(1<<30) != 0) {
			return 0
		}
	case WM_SYSKEYDOWN:
		if wp == 0x0D { // Alt+Enter
			if lp&(1<<30) == 0 {
				toggleFullscreen()
			}
			return 0
		}
	case WM_KILLFOCUS:
		app.keys = 0
		app.sgbKeys = 0
		app.tabDown = false
		remote.key = false // release the IR remote key if it was held
	case WM_LBUTTONDOWN:
		// fix40: clicking the game area must take the keyboard
		// focus back from the sidebar. A click on the parent
		// window's own client area does not move the focus off a
		// child control by itself, so after starting a game from
		// the list the arrows kept moving the ROM selection even
		// after clicking the game screen (リコ 2026-12-08). Only
		// while a game is loaded; with no game the list keeps the
		// keys. Clicks on the sidebar controls themselves never
		// reach this window procedure, so picking ROMs is
		// unaffected. Falls through to DefWindowProc afterwards.
		if app.core != nil {
			romSidebarFocusToMain()
		}
	case WM_INPUT:
		ps4HandleInput(lp)
		return 0
	case WM_INPUT_DEVICE_CHANGE:
		ps4HandleDeviceChange(wp, lp)
		return 0
	case WM_ENTERMENULOOP:
		app.inMenu = true
	case WM_EXITMENULOOP:
		app.inMenu = false
	case WM_DROPFILES:
		buf := make([]uint16, 1024)
		pDragQueryFileW.Call(wp, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		pDragFinish.Call(wp)
		loadROM(syscall.UTF16ToString(buf))
		return 0
	case WM_COPYDATA:
		// A second instance forwards its ROM argument here (see
		// singleinstance.go). Bring this window forward and open
		// the ROM; loadROM closes the current game first, exactly
		// as a drag-and-drop does.
		if path, ok := parseInstanceCopyData(lp); ok {
			pSetForegroundWindow.Call(hwnd)
			if path != "" {
				loadROM(path)
			}
		}
		return 0
	case WM_ACTIVATE:
		// ROM sidebar (0.8.7 fix14): a ROM added to / removed from
		// roms/ while the app runs shows up when the window is
		// activated again (the refresh is a no-op when unchanged).
		if loword(wp) == WA_ACTIVE || loword(wp) == WA_CLICKACTIVE {
			romSidebarRefresh()
		}
	case WM_SIZE:
		layoutRomSidebar()
		refreshMenuChecks()
		pInvalidateRect.Call(hwnd, 0, 0)
		return 0
	case WM_CTLCOLORLISTBOX, WM_CTLCOLORSTATIC, WM_CTLCOLORBTN:
		// 0.8.7 fix35: the ROM sidebar list and its pager row share
		// one background color (the list's). See romSidebarCtlColor.
		if br, ok := romSidebarCtlColor(msg, wp, lp); ok {
			return br
		}
	case WM_ERASEBKGND:
		// 0.8.7 fix35: erase the sidebar strips (the top 28 px, fix15,
		// and the pager row at the bottom) with the ROM list's
		// background color. The strips belong to no child window and
		// draw() never paints them, so a stale selection highlight
		// could survive a resize in the gaps around the pager row.
		// This runs only when Windows invalidates the area
		// (event-driven), not every frame.
		if gx := romSidebarOffset(); gx > 0 {
			br, _ := romSideBg()
			_, ch := clientSize()
			rc := RECT{Left: 0, Top: 0, Right: int32(gx), Bottom: 28}
			pFillRect.Call(wp, uintptr(unsafe.Pointer(&rc)), br)
			rc = RECT{Left: 0, Top: int32(ch - 28), Right: int32(gx), Bottom: int32(ch)}
			pFillRect.Call(wp, uintptr(unsafe.Pointer(&rc)), br)
		}
		return 1
	case WM_PAINT:
		var ps PAINTSTRUCT
		pBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		pEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		draw()
		return 0
	case WM_CLOSE:
		if !saveSafeToClose() {
			return 0
		}
	case WM_DESTROY:
		pPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, uintptr(msg), wp, lp)
	return r
}

// ------------------------------------------------------------------ main loop

func run() {
	var msg MSG
	next := time.Now()
	for {
		for {
			r, _, _ := pPeekMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, PM_REMOVE)
			if r == 0 {
				break
			}
			if msg.Message == WM_QUIT {
				return
			}
			// DirectInput pad button capture (0.8.7): Esc cancels the
			// capture without closing the dialog. This is intercepted
			// here, before IsDialogMessage (which would turn Esc into
			// IDCANCEL and close the dialog) and before the key
			// reaches the focused button.
			if msg.Message == WM_KEYDOWN && msg.WParam == 0x1B && app.padBindIdx >= 0 {
				padBindCancel()
				padUpdateFuncCombos()
				if app.padWin != 0 {
					setText(app.padStatusLabel, L("ボタンの割り当てを中止しました"))
				}
				continue
			}
			// Debugger plain-key shortcuts (fix7): the debugger
			// buttons show (&S) etc. mnemonics, but a plain letter
			// key never reaches a dialog button, so pressing the
			// keys looked like a frozen debugger. Handled here,
			// before IsDialogMessage (which only maps Alt+letter).
			if dbgKeyShortcut(&msg) {
				continue
			}
			// ROM sidebar (0.8.7 fix14): Enter on the sidebar list
			// loads the selected ROM. The list is a child window, so
			// its keys never reach the main wndProc; intercept them
			// here in the pump, before IsDialogMessage.
			// fix30: if the selected ROM is the one already running,
			// do not reload it — forward Enter to the game as START
			// instead, so pressing Enter mid-game does not reset it.
			// The listbox would swallow the key, so onKey is called
			// directly, mirroring wndProc. The matching keyup must
			// be forwarded too, or START would stick down.
			if (msg.Message == WM_KEYDOWN || msg.Message == WM_KEYUP) && msg.WParam == 0x0D {
				if focus, _, _ := pGetFocus.Call(); focus != 0 && focus == app.romSideList {
					if app.core != nil && sameROMPath(romSidebarSelectedPath(), app.romPath) {
						onKey(0x0D, msg.Message == WM_KEYDOWN, msg.LParam&(1<<30) != 0)
						continue
					}
					if msg.Message == WM_KEYDOWN {
						romSidebarLoadSelected()
						continue
					}
					// Keyup for a different (or no) ROM: let it fall
					// through to the listbox as before.
				}
			}
			// ROM sidebar paging (0.8.7 fix33): PageUp/PageDown on
			// the sidebar list flips pages, like the ← → buttons.
			// Display only — the game keeps running.
			if msg.Message == WM_KEYDOWN && (msg.WParam == 0x21 || msg.WParam == 0x22) {
				if focus, _, _ := pGetFocus.Call(); focus != 0 && focus == app.romSideList {
					if msg.WParam == 0x21 {
						romSidebarPagePrev()
					} else {
						romSidebarPageNext()
					}
					continue
				}
			}
			// ROM sidebar game keys (0.8.7.5a fix40): while a game is
			// running, the keyboard game keys must reach the game
			// even when the focus is on a sidebar control — the
			// listbox and pager buttons are child windows, so their
			// keys never reach the main wndProc. Enter got this
			// treatment in fix30 and Ctrl+O in fix36, but
			// Backspace-as-SELECT (and the arrows, X, Z) were still
			// swallowed: おそがみ's report (2026-12-08) was
			// Backspace doing nothing after clicking the ROM list,
			// although config.ini keys= was correct. The matching
			// keyup is forwarded too, or a held key would stick.
			// With no game loaded the keys stay with the list
			// (arrow selection etc.), as before. The condition is
			// romSideGameKeyForward (romsidekeys.go), pure and
			// unit-tested; Enter is excluded here because fix30
			// owns it above.
			if msg.Message == WM_KEYDOWN || msg.Message == WM_KEYUP {
				if focus, _, _ := pGetFocus.Call(); romSideFocus(focus) &&
					romSideGameKeyForward(int(msg.WParam), app.cfg.Keys, app.core != nil, true, ctrlDown(), app.padBindIdx >= 0 || app.bindIdx >= 0) {
					onKey(int(msg.WParam), msg.Message == WM_KEYDOWN, msg.LParam&(1<<30) != 0)
					continue
				}
			}
			// ROM sidebar toggle (0.8.7 fix36): Ctrl+O toggles the
			// sidebar whenever MusashiGB is running — game running,
			// paused, or no ROM loaded, whatever has the focus.
			// fix35 added the toggle, but it only worked when the
			// focus was on the main window: showing the sidebar
			// moves the focus to the listbox, and a child window's
			// keys never reach the main wndProc, so the second
			// Ctrl+O was swallowed (the same reason Enter and
			// PageUp/PageDown are intercepted above). リコの報告
			// (2026-12-08): 「なんかできたりできなかったりするよ」
			// — it worked or not depending on where the focus
			// happened to be. Intercept it here in the pump,
			// before IsDialogMessage, and call the toggle directly;
			// no dialog uses Ctrl+O, so nothing is stolen from a
			// dialog. Autorepeat is ignored, or holding Ctrl+O
			// would flap the sidebar open and shut. Key-capture
			// states are left alone: while the keyboard bind wizard
			// or the pad button capture waits for a key, Ctrl+O
			// still falls through to onKey and is captured there.
			if msg.Message == WM_KEYDOWN && msg.WParam == 0x4F {
				if ctrlDown() && msg.LParam&(1<<30) == 0 && app.padBindIdx < 0 && app.bindIdx < 0 {
					romSidebarToggleOpen()
					continue
				}
			}
			// Modeless child windows (volume slider / ROM picker /
			// debugger / ROM dumper / controller selection / tilt
			// calibration) behave like dialogs: Tab navigation, Enter =
			// default button, Esc = cancel. IsDialogMessage handles those
			// keys; other messages fall through to the normal pump.
			if app.volWin != 0 || app.pickWin != 0 || dbgWindow() != 0 || app.dumpWin != 0 || audioLogWindow() != 0 || app.padWin != 0 || app.tiltWin != 0 {
				handled := false
				if app.volWin != 0 {
					if v, _, _ := pIsDialogMessageW.Call(app.volWin, uintptr(unsafe.Pointer(&msg))); v != 0 {
						handled = true
					}
				}
				if !handled && app.pickWin != 0 {
					if v, _, _ := pIsDialogMessageW.Call(app.pickWin, uintptr(unsafe.Pointer(&msg))); v != 0 {
						handled = true
					}
				}
				if !handled && dbgWindow() != 0 {
					if v, _, _ := pIsDialogMessageW.Call(dbgWindow(), uintptr(unsafe.Pointer(&msg))); v != 0 {
						handled = true
					}
				}
				if !handled && app.dumpWin != 0 {
					if v, _, _ := pIsDialogMessageW.Call(app.dumpWin, uintptr(unsafe.Pointer(&msg))); v != 0 {
						handled = true
					}
				}
				if !handled && audioLogWindow() != 0 {
					if v, _, _ := pIsDialogMessageW.Call(audioLogWindow(), uintptr(unsafe.Pointer(&msg))); v != 0 {
						handled = true
					}
				}
				if !handled && app.padWin != 0 {
					if v, _, _ := pIsDialogMessageW.Call(app.padWin, uintptr(unsafe.Pointer(&msg))); v != 0 {
						handled = true
					}
				}
				if !handled && app.tiltWin != 0 {
					if v, _, _ := pIsDialogMessageW.Call(app.tiltWin, uintptr(unsafe.Pointer(&msg))); v != 0 {
						handled = true
					}
				}
				if handled {
					continue
				}
			}
			pTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
			pDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
		}
		// ROM dumper progress / completion (main thread only). Runs
		// every iteration, even with no ROM loaded or while paused.
		dumpTick()
		// A letter from a tool's window (Hotaru), between two frames.
		letters.tick(letterCarry)
		lightTick()
		remoteTick()
		videoTick()
		turboTick()
		// Tilt calibration readout: live even with no ROM loaded or
		// while paused (tiltTick also calls it once per emulated frame).
		tiltCalibFrameTick()
		now := time.Now()
		if app.core == nil || app.paused {
			// ROM sidebar (0.8.7 fix33): a list rebuild deferred
			// while a game was running is flushed here, where it
			// cannot disturb the game.
			romSidebarFlushPending()
			// DirectInput pad button capture (0.8.7 fix4): the
			// unified input settings dialog's "press a button to
			// assign it" capture is driven by pollPad(), which
			// only ran on the emulated-frame path below. With no
			// ROM loaded (or while paused) the loop never
			// reached it, so a button press was never detected
			// and the capture hung at "押下待機中...". Poll here
			// too, so remapping works before a ROM is opened.
			// pollPad only reads devices (and the capture state);
			// padKeys is not consumed while no frame runs.
			pollPad()
			time.Sleep(15 * time.Millisecond)
			next = now
			dbgRefresh() // the debugger stays live while paused
			audioLogRefresh(0)
			continue
		}
		if now.Before(next) {
			d := next.Sub(now)
			if d > 2*time.Millisecond {
				d = time.Millisecond
			}
			time.Sleep(d)
			continue
		}
		pollPad()
		fast := app.fastToggle || app.tabDown || app.fastHold
		app.fastHold = false
		if app.audio.ok && !fast {
			// Audio is the master clock: keep ~4 buffers (~67 ms) queued, never drop or starve.
			ran := 0
			for app.audio.Queued() < app.cfg.AudioBuffers && ran < 4 && !app.paused {
				emulateFrame(false)
				ran++
			}
			dbgRefresh()
			audioLogRefresh(ran)
			if ran == 0 {
				time.Sleep(time.Millisecond)
			}
			next = time.Now()
			continue
		}
		fps := 59.7275
		if app.core.Has("emu_fps_milli") {
			fps = float64(app.core.Call("emu_fps_milli")) / 1000
		}
		emulateFrame(fast)
		dbgRefresh()
		audioLogRefresh(1)
		next = next.Add(time.Duration(float64(time.Second) / fps))
		if now.Sub(next) > 100*time.Millisecond {
			next = now
		}
	}
}

func emulateFrame(fast bool) {
	if app.p2 != nil {
		emulateLinked(fast)
		return
	}
	// UI Phase 8: the core is the single breakpoint/watchpoint path.
	// emulateFrame runs the whole frame (emu_run_frame) and checks
	// DebugStop() after it; a core stop pauses the game. The 64-T
	// slice-polling path (emulateFrameDbg) was retired: two paths made
	// "which path stopped it" ambiguous and were a bug nest, so the
	// core path is the only one now (作者's decision 2026-12-03).
	// Link play never reaches here (emulateLinked above), so a stop
	// in one linked core cannot desync the pair.
	p := app.core
	frames := 1
	if fast {
		frames = 4
	}
	keys := gameKeys()
	p.Call("emu_set_time", uintptr(time.Now().Unix()))
	for i := 0; i < frames; i++ {
		p.Call("emu_set_input", uintptr(turbo.frame(keys))) // rapid fire changes from frame to frame, in fast-forward too
		tiltTick()                                          // extension carts: one tilt input per emulated frame
		if app.mobile != nil {                              // リコラジ: slice run, adapter on the serial port
			mobileRunFrame()
		} else if !lights.frame(lightGame, time.Now()) && !tapeFrame(p) { // a tool waits for the game's light, or shows one
			p.Call("emu_run_frame")
		}
		videoFrame()     // a tool that watches the picture gets every frame
		app.totalFrame++ // "リアル電池" counter: one emulated frame
		ppuTraceDrain()  // fix8: PPU register writes -> logs/ppu_trace.log (no stop)
		n := int(p.Call("emu_audio_read", uintptr(unsafe.Pointer(&app.audioBuf[0])), 8192))
		if i == 0 && !fast && n > 0 {
			app.sgbTune.play(app.audioBuf[:n*2])
			vol := app.cfg.Volume
			if app.muted {
				vol = 0 // still queue silence so the audio clock keeps pacing the game
			}
			// Real Battery: fade the BGM with the screen (the
			// level is read in filterDraw, one frame behind —
			// Push runs before draw in this frame).
			vol = batteryVolume(vol, app.batteryLevel)
			app.audio.Push(app.audioBuf[:n*2], vol)
		}
		captureFrame()
		// 0.8.7 fix15: an SGB game can transfer its border after
		// boot (or lose it on reset), changing the display size
		// mid-game. Resize the window when it changes, so the game
		// keeps its scale. Not in fullscreen: the window must stay
		// fullscreen; draw() scales to fill there. Cheap: two
		// plugin calls and a compare per frame.
		if !app.fullscreen {
			if ew, eh := emuDisplaySize(); ew != app.effW || eh != app.effH {
				setWindowScale(app.cfg.Scale)
			}
		}
		draw()
		if time.Since(app.sramTimer) > 3*time.Second {
			app.sramTimer = time.Now()
			if p.Call("emu_sram_dirty") != 0 || len(saveFailed) > 0 {
				writeSRAM()
			}
		}
		if stop := p.DebugStop(); stop != 0 {
			dbgOnStop(stop)
			setPaused(true)
			dbgRefresh()
			return
		}
		if app.paused { // held by a tool (lights)
			return
		}
	}
	// MBC5 rumble -> 1P DS4 vibration (USB only, v0.7.9): once per
	// emulated frame, sent only when the motor state changed.
	rumbleTick()
}

func captureFrame() {
	app.shown = capture(app.core, &app.frame, &app.prev)
	sgbMenuDraw(app.shown)
}

// emuDisplaySizeFor returns the size the game is actually shown at.
// An SGB game whose border was never transferred renders a black
// 256x224 frame with the 160x144 game in the middle (Tamagotchi:
// verified 0/8576 border pixels non-black at 3600 frames). Showing
// the empty border wastes most of the window, so the host crops to
// the central game window instead (0.8.7 fix15). A transferred
// border (any border data at all) keeps the full 256x224 frame.
func emuDisplaySizeFor(p *Plugin) (int, int) {
	if p == nil {
		return 160, 144
	}
	w, h := int(p.Call("emu_width")), int(p.Call("emu_height"))
	if w <= 0 || h <= 0 {
		return 160, 144
	}
	if app.sgbMenu.open && p == app.core {
		return w, h // the menu needs the whole picture
	}
	if w == 256 && h == 224 && p.Has("emu_sgb_border_empty") && p.Call("emu_sgb_border_empty") != 0 {
		return 160, 144
	}
	return w, h
}

func emuDisplaySize() (int, int) { return emuDisplaySizeFor(app.core) }

// sgbCrop returns the source offset of the central 160x144 game
// window inside a 256x224 SGB frame, and whether the frame should
// be cropped (empty border). Pure, so it is unit-tested.
func sgbCrop(rawW, rawH, effW, effH int) (sx, sy int, crop bool) {
	if rawW == 256 && rawH == 224 && effW == 160 && effH == 144 {
		return 48, 40, true
	}
	return 0, 0, false
}

// capture copies a core's framebuffer and applies the LCD ghosting setting.
func capture(p *Plugin, frame *Image, prevp *[]uint32) *Image {
	rawW, rawH := int(p.Call("emu_width")), int(p.Call("emu_height"))
	w, h := emuDisplaySizeFor(p)
	ptr := p.Call("emu_framebuffer")
	if ptr == 0 || rawW <= 0 || rawH <= 0 || w <= 0 || h <= 0 {
		return nil
	}
	ensure(frame, w, h)
	src := unsafe.Slice((*uint32)(unsafe.Pointer(ptr)), rawW*rawH)
	if sx, sy, crop := sgbCrop(rawW, rawH, w, h); crop {
		// Empty-border SGB frame: copy the central 160x144 game
		// window at (48,40) row by row (0.8.7 fix15). The rest of
		// capture (ghosting, filter) works on the cropped 160x144
		// frame, which is a DMG LCD frame.
		for y := 0; y < h; y++ {
			copy(frame.Pix[y*w:(y+1)*w], src[(y+sy)*rawW+sx:(y+sy)*rawW+sx+w])
		}
	} else {
		copy(frame.Pix, src)
	}
	// Core Phase 8 Stage 3: no LCD ghosting on SGB frames (256x224 is
	// SNES output, not a DMG LCD).
	// Filter plugins with the NO_GHOST cap (filter API v1, 0.8.6)
	// do their own ghosting, so the host's ghosting stops while one
	// runs — otherwise the screen would ghost twice. The host's
	// previous-frame buffer is dropped, so turning the host ghosting
	// back on re-seeds from the current frame instead of blending a
	// stale one.
	isColor := p.Has("emu_is_color") && p.Call("emu_is_color") != 0
	noGhost := filterNoGhostActive(app.currentFilterChoice(), filterSystemFor(w, h, isColor))
	if noGhost {
		*prevp = nil
	}
	if app.cfg.Ghost > 0 && !noGhost && !(w == 256 && h == 224) {
		// prev holds [raw previous frame | previous output]. The DMG LCD is slow, so games that
		// draw objects every other frame (flicker multiplexing) are seen blended on hardware.
		if len(*prevp) != 2*w*h {
			*prevp = make([]uint32, 2*w*h)
			copy((*prevp)[:w*h], frame.Pix)
			copy((*prevp)[w*h:], frame.Pix)
		}
		raw, out := (*prevp)[:w*h], (*prevp)[w*h:]
		for i, c := range frame.Pix {
			v := blend(c, raw[i]) // exact average of the last two frames: 30 Hz flicker disappears
			raw[i] = c
			if app.cfg.Ghost == 2 {
				v = blendToward(v, out[i]) // extra persistence: trails on moving objects
			}
			out[i] = v
			frame.Pix[i] = v
		}
	}
	return frame
}

// linkSplit computes the link-play split-screen geometry from the
// client width cw and the game area's left edge gx (the ROM sidebar
// width when visible, 0 when hidden): the 1P area (ax1, aw1), the 2P
// area (ax2, aw2), and the divider x. The 8px gap between the two
// areas is the divider.
//
// 0.8.7 fix23: the divider was painted at half, missing the sidebar
// offset gx (a leftover from before the fix14 sidebar, when gx was
// always 0). With the sidebar visible the divider landed 220px too
// far left, cutting through the middle of the 1P screen, while the
// two screens met at the true center with no black separation — so
// full-width text (the Tetris copyright screen) looked overlapped.
func linkSplit(cw, gx int) (ax1, aw1, ax2, aw2, divX int) {
	half := (cw - gx - 8) / 2
	return gx, half, gx + half + 8, cw - gx - half - 8, gx + half
}

func draw() {
	hdc, _, _ := pGetDC.Call(app.hwnd)
	defer pReleaseDC.Call(app.hwnd, hdc)
	cw, ch := clientSize()
	if cw <= 0 || ch <= 0 {
		return
	}
	// ROM sidebar (0.8.7 fix14): the game area starts right of it.
	gx := romSidebarOffset()
	// 0.8.7 fix15: the strip above the sidebar list (0,0,gx,28)
	// belongs to no child window and was never painted: draw()
	// only paints x>=gx, and WM_ERASEBKGND is a no-op (returns 1).
	// So whatever was there when the window opened (menu-bar ghost
	// text, the no-ROM prompt drawn while the sidebar was hidden)
	// stayed visible forever. Paint it white every frame, like the
	// list below it. The « button is a child window, excluded from
	// the parent DC by WS_CLIPCHILDREN (the hidden-sidebar » button
	// staying visible over the game painting proves the clipping
	// works), so this cannot cover the button.
	if gx > 0 {
		pPatBlt.Call(hdc, 0, 0, uintptr(gx), 28, 0x00FF0062) // WHITENESS
	}
	if app.core == nil || app.shown == nil {
		pPatBlt.Call(hdc, uintptr(gx), 0, uintptr(cw-gx), uintptr(ch), BLACKNESS)
		drawText(hdc, gx+16, 16, L("ROMを開いてください（Ctrl+O またはドラッグ&ドロップ）"))
		drawOSD(hdc, cw, ch)
		return
	}
	if app.p2 == nil || app.p2.shown == nil {
		x, y, _, _ := drawScreen(hdc, app.shown, &app.work, app.core, &app.filterSess, gx, 0, cw-gx, ch, app.totalFrame)
		drawStatus(hdc, x, y)
		drawOSD(hdc, cw, ch)
		return
	}
	ax1, aw1, ax2, aw2, divX := linkSplit(cw, gx)
	x1, y1, w1, h1 := drawScreen(hdc, app.shown, &app.work, app.core, &app.filterSess, ax1, 0, aw1, ch, app.totalFrame)
	x2, y2, w2, h2 := drawScreen(hdc, app.p2.shown, &app.p2.work, app.p2.core, &app.p2.filterSess, ax2, 0, aw2, ch, app.totalFrame2)
	pPatBlt.Call(hdc, uintptr(divX), 0, 8, uintptr(ch), BLACKNESS)
	// mark the console the keyboard controls
	mark := func(x, y, w, h int, on bool) {
		if !on {
			return
		}
		pPatBlt.Call(hdc, uintptr(x), uintptr(y+h-3), uintptr(w), 3, 0x00FF0062) // WHITENESS
	}
	mark(x1, y1, w1, h1, app.active == 0)
	mark(x2, y2, w2, h2, app.active == 1)
	drawText(hdc, x1+6, y1+4, "1P")
	drawText(hdc, x2+6, y2+4, "2P")
	drawStatus(hdc, x1+40, y1)
	drawOSD(hdc, cw, ch)
}

func drawStatus(hdc uintptr, x, y int) {
	if app.fastToggle || app.tabDown {
		drawText(hdc, x+8, y+8, L("▶▶ 早送り"))
	}
	if app.paused && lights.held.on {
		drawText(hdc, x+8, y+8, L("❚❚ 実機を待っています（やめる: Esc）"))
	} else if app.paused {
		drawText(hdc, x+8, y+8, L("❚❚ 一時停止"))
	}
}

// drawScreen draws src scaled into the area (ax, ay, aw, ah), keeping the aspect ratio, and
// returns the destination rectangle. core is the screen's core (for the DMG/CGB
// distinction a filter plugin needs); sess is the screen's filter session
// (1P and 2P in link play have their own, so each ghosts separately).
func drawScreen(hdc uintptr, src *Image, work *Image, core *Plugin, sess *filterSess, ax, ay, aw, ah int, totalFrame uint64) (int, int, int, int) {
	dw, dh := aw, aw*src.H/src.W
	if dh > ah {
		dh = ah
		dw = ah * src.W / src.H
	}
	// prefer exact integer scaling when it fills at least 90% of the space
	if k := min(aw/src.W, ah/src.H); k >= 1 && k*src.H*10 >= dh*9 {
		dw, dh = k*src.W, k*src.H
	}
	dx, dy := ax+(aw-dw)/2, ay+(ah-dh)/2
	img, smooth := filterDraw(sess, app.currentFilterChoice(), core, src, work, dh, totalFrame)
	bmi := BITMAPINFO{Header: BITMAPINFOHEADER{
		BiSize: uint32(unsafe.Sizeof(BITMAPINFOHEADER{})), BiWidth: int32(img.W), BiHeight: -int32(img.H),
		BiPlanes: 1, BiBitCount: 32,
	}}
	if smooth {
		pSetStretchBltMode.Call(hdc, HALFTONE)
		pSetBrushOrgEx.Call(hdc, 0, 0, 0)
	} else {
		pSetStretchBltMode.Call(hdc, COLORONCOLOR)
	}
	pStretchDIBits.Call(hdc, uintptr(dx), uintptr(dy), uintptr(dw), uintptr(dh), 0, 0, uintptr(img.W), uintptr(img.H),
		uintptr(unsafe.Pointer(&img.Pix[0])), uintptr(unsafe.Pointer(&bmi)), DIB_RGB_COLORS, SRCCOPY)
	// black bars inside the area
	if dx > ax {
		pPatBlt.Call(hdc, uintptr(ax), uintptr(ay), uintptr(dx-ax), uintptr(ah), BLACKNESS)
		pPatBlt.Call(hdc, uintptr(dx+dw), uintptr(ay), uintptr(ax+aw-dx-dw), uintptr(ah), BLACKNESS)
	}
	if dy > ay {
		pPatBlt.Call(hdc, uintptr(ax), uintptr(ay), uintptr(aw), uintptr(dy-ay), BLACKNESS)
		pPatBlt.Call(hdc, uintptr(ax), uintptr(dy+dh), uintptr(aw), uintptr(ay+ah-dy-dh), BLACKNESS)
	}
	return dx, dy, dw, dh
}

func drawText(hdc uintptr, x, y int, s string) {
	old, _, _ := pSelectObject.Call(hdc, app.font)
	pSetBkMode.Call(hdc, TRANSPARENT)
	t := syscall.StringToUTF16(s)
	n := uintptr(len(t) - 1)
	pSetTextColor.Call(hdc, 0x000000)
	pTextOutW.Call(hdc, uintptr(x+2), uintptr(y+2), uintptr(unsafe.Pointer(&t[0])), n)
	pSetTextColor.Call(hdc, 0xFFFFFF)
	pTextOutW.Call(hdc, uintptr(x), uintptr(y), uintptr(unsafe.Pointer(&t[0])), n)
	pSelectObject.Call(hdc, old)
}

func drawOSD(hdc uintptr, cw, ch int) {
	if app.osd != "" && time.Now().Before(app.osdUntil) {
		// ROM sidebar (0.8.7 fix14): keep the text out from under it.
		drawText(hdc, romSidebarOffset()+12, ch-36, app.osd)
	}
}
