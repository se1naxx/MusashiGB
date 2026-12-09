//go:build windows

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// Link play: a second emulator instance (a temporary copy of the plugin DLL, so it has its own
// state) is run in lockstep with the first one, with their serial ports connected.

const linkSlice = 64 // T-cycles per lockstep slice (shorter than the fastest CGB transfer)

// fix29: hardware model indexes (config.go: 0 auto, 1 DMG0, 2 DMG, 3 MGB,
// 4 SGB, 5 SGB2, 6 CGB). The original SGB has no link port, so link play
// cannot start in SGB mode; SGB2 keeps it.
const hwSGB = 4

type Player2 struct {
	core       *Plugin
	cartExt    *cartExt   // extension attached to the 2P core (nil when none)
	filterSess filterSess // 2P screen's filter session (its own ghosting)
	tmpPath    string
	romPath    string
	romBase    string
	sameRom    bool
	saveLock   *saveLock // exclusive lock on the 2P save (.2p.sav.lock), held while link play runs
	frame      Image
	prev       []uint32
	work       Image
	shown      *Image
	padKeys    uint32
	pend1      int // byte player 1 is sending
	pend2      int // byte player 2 is sending
	buf        []int16
	// Robustness fix12: the 2P .sav failed to load; while set,
	// writeSRAM2 refuses to save until the game writes RAM.
	sramLoadFailed bool
}

func p2SavePath() string {
	p := app.p2
	if p.sameRom {
		return filepath.Join(app.exeDir, "saves", p.romBase+".2p.sav")
	}
	return filepath.Join(app.exeDir, "saves", p.romBase+".sav")
}

func startLink() {
	if app.core == nil {
		msgBox(app.hwnd, L("先に1P側のROMを開いてください。"), appName, MB_ICONINFORMATION)
		return
	}
	if app.p2 != nil {
		return
	}
	if app.cfg.Hardware == hwSGB {
		// fix29: the original SGB has no link port (only SGB2 does).
		msgBox(app.hwnd, L("SGB では通信できません。SGB にはリンクポートがありません（SGB2 なら通信できます）。"), appName, MB_ICONINFORMATION)
		return
	}
	if !app.core.Has("emu_run_slice") {
		msgBox(app.hwnd, L("このプラグインは通信プレイに対応していません。"), appName, MB_ICONERROR)
		return
	}
	path := pickROM(L("2P側のROMを選んでください（同じROMでも可）"))
	if path == "" {
		return
	}
	data, ext, err := readROMFile(path)
	if err != nil || len(data) == 0 {
		msgBox(app.hwnd, L("ROMを読み込めませんでした。"), appName, MB_ICONERROR)
		return
	}
	if pluginFor(app.plugins, ext) != nil && pluginFor(app.plugins, ext) != app.core {
		msgBox(app.hwnd, L("通信プレイは1Pと同じプラグインのROM同士でのみ使えます。"), appName, MB_ICONERROR)
		return
	}
	// independent second instance: load a temporary copy of the plugin DLL
	tmp, err := os.CreateTemp("", "musashigb_p2_*.dll")
	if err != nil {
		msgBox(app.hwnd, L("一時ファイルを作れませんでした: ")+err.Error(), appName, MB_ICONERROR)
		return
	}
	src, err := os.Open(app.core.Path)
	if err == nil {
		_, err = io.Copy(tmp, src)
		src.Close()
	}
	tmp.Close()
	if err != nil {
		os.Remove(tmp.Name())
		msgBox(app.hwnd, L("プラグインを複製できませんでした: ")+err.Error(), appName, MB_ICONERROR)
		return
	}
	core, err := openPlugin(tmp.Name())
	if err != nil {
		os.Remove(tmp.Name())
		msgBox(app.hwnd, L("2P用のプラグインを読み込めませんでした: ")+err.Error(), appName, MB_ICONERROR)
		return
	}
	p2 := &Player2{core: core, tmpPath: tmp.Name(), romPath: path, buf: make([]int16, 8192*2)}
	p2.romBase = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	// Compare save names, not ROM paths: the .sav name comes from the
	// file name alone, so a different file (e.g. Pokemon.zip, or
	// another folder's Pokemon.gb) can still produce the same
	// <rom>.sav. When the names collide, 2P must use .2p.sav, or 1P
	// and 2P would write the same file (the same-process lock would
	// "succeed" via the refcount and not stop it).
	p2.sameRom = strings.EqualFold(p2.romBase, app.romBase)
	setOption(core, "force_dmg", app.cfg.ForceDMG)
	setOption(core, "boot_anim", false)
	setOptionInt(core, "hardware", app.cfg.Hardware)
	loadBootROMs(core)
	// Cartridge extension (cart API v1): the same table as 1P — one DLL
	// serves both cores, and the extension state is per-core, so the
	// two players never mix. attachCartExtForROM always settles it.
	ext2, note := attachCartExtForROM(core, app.cartExts, data)
	if note != "" {
		logf("%s", note)
	}
	core.Call("emu_set_time", uintptr(time.Now().Unix()))
	if core.Call("emu_load_rom", uintptr(unsafe.Pointer(&data[0])), uintptr(len(data))) == 0 {
		detachCartExt(core)
		core.Release()
		os.Remove(tmp.Name())
		msgBox(app.hwnd, L("2P側のROMを読み込めませんでした。"), appName, MB_ICONERROR)
		return
	}
	app.p2 = p2
	p2.cartExt = ext2
	tiltReset(2) // extension carts: re-take the level (neutral) for 2P tilt
	// 2P save lock (.2p.sav.lock when the same ROM is used, otherwise
	// <rom>.sav.lock): a separate file from 1P's, so the two players
	// in one process never collide. Another MusashiGB already playing
	// this save must stop the link start instead of letting both
	// processes write the same .sav.
	p2Lock, err := acquireSaveLock(p2SavePath())
	if err != nil {
		if errors.Is(err, errSaveLockBusy) {
			detachCartExt(core)
			app.p2 = nil
			core.Release()
			os.Remove(tmp.Name())
			msgBox(app.hwnd, L("このセーブは別のムサシが使っています"), appName, MB_ICONERROR)
			return
		}
		logf("save lock %s: %v (continuing unlocked)", p2SavePath(), err)
		p2Lock = nil
	}
	p2.saveLock = p2Lock
	logf("link play started: 2P ROM %s (%s)", path, romInfo(data))
	dbgSyncCore() // UI Phase 8: clear the core BP/WP tables, so a stop in one linked core cannot desync the pair
	core.Call("emu_set_audio_rate", audioRate)
	core.Call("emu_set_time", uintptr(time.Now().Unix()))
	applyPalette()
	applySGBBorderMode()
	// Robustness fix12 (Gemini test 3): check the 2P load result, same
	// as the 1P load in loadROM -- a refused .sav stays on disk and
	// writeSRAM2 stays blocked until the game writes RAM.
	p2.sramLoadFailed = false
	if n := core.Call("emu_sram_size"); n > 0 {
		if b, err := os.ReadFile(p2SavePath()); err == nil {
			if len(b) == 0 {
				p2.sramLoadFailed = true
				logf("save %s is empty, ignoring (keeping the file)", p2SavePath())
				msgBox(app.hwnd, L("2P側のセーブデータが空のため読み込めませんでした。ファイルはそのまま残しています。"), appName, MB_ICONERROR)
			} else if core.Call("emu_sram_load", uintptr(unsafe.Pointer(&b[0])), uintptr(len(b))) == 0 {
				p2.sramLoadFailed = true
				logf("save %s is truncated or invalid (%d bytes), ignoring (keeping the file)", p2SavePath(), len(b))
				msgBox(app.hwnd, L("2P側のセーブデータが壊れているため読み込めませんでした。ファイルはそのまま残しています。"), appName, MB_ICONERROR)
			}
		}
	}
	app.core.Call("emu_link_enable", 1)
	core.Call("emu_link_enable", 1)
	p2.pend1, p2.pend2 = -1, -1
	app.active = 0
	setWindowScale(app.cfg.Scale)
	msg := L("通信プレイ開始。F2で操作する側（1P/2P）を切り替えます")
	if p2.sameRom {
		msg += L("（2Pのセーブは ") + p2.romBase + L(".2p.sav）")
	}
	showOSD(msg)
	refreshMenuChecks()
	updateTitle()
}

func stopLink() {
	p := app.p2
	if p == nil {
		return
	}
	writeSRAM2()
	detachCartExt(p.core)          // the extension's sram_save ran above; now detach
	p.filterSess.filterSessClose() // filter plugin: free the 2P screen's session
	if p.saveLock != nil {
		p.saveLock.Release()
		p.saveLock = nil
	}
	logf("link play stopped")
	if app.core != nil {
		app.core.Call("emu_link_enable", 0)
	}
	p.core.Release()
	os.Remove(p.tmpPath)
	app.p2 = nil
	app.active = 0
	dbgSyncCore() // UI Phase 8: re-arm the core BP/WP tables from the host lists now that link play is off
	if app.core != nil {
		setWindowScale(app.cfg.Scale)
	}
	refreshMenuChecks()
	updateTitle()
	pInvalidateRect.Call(app.hwnd, 0, 1)
}

func writeSRAM2() {
	p := app.p2
	if p == nil {
		return
	}
	// Robustness fix12: same guard as writeSRAM, for the 2P save.
	if p.sramLoadFailed {
		if p.core.Call("emu_sram_dirty") == 0 {
			return
		}
		p.sramLoadFailed = false
	}
	n := p.core.Call("emu_sram_size")
	if n == 0 {
		return
	}
	buf := make([]byte, n)
	if p.core.Call("emu_sram_save", uintptr(unsafe.Pointer(&buf[0])), n) == 0 {
		return
	}
	tmp := p2SavePath() + ".tmp"
	if os.WriteFile(tmp, buf, 0644) == nil {
		os.Rename(tmp, p2SavePath())
	}
}

// emulateLinked runs both instances one frame (70224 T-cycles) in small lockstep slices.
func emulateLinked(fast bool) {
	c1, p := app.core, app.p2
	c2 := p.core
	keys1, keys2 := app.padKeys, p.padKeys
	if app.active == 0 {
		keys1 |= app.keys
	} else {
		keys2 |= app.keys
	}
	c1.Call("emu_set_input", uintptr(keys1))
	c2.Call("emu_set_input", uintptr(keys2))
	now := uintptr(time.Now().Unix())
	c1.Call("emu_set_time", now)
	c2.Call("emu_set_time", now)
	frames := 1
	if fast {
		frames = 4
	}
	for f := 0; f < frames; f++ {
		tiltTick() // extension carts: one tilt input per emulated frame (both players)
		for t := 0; t < 70224; t += linkSlice {
			f1 := int(c1.Call("emu_run_slice", linkSlice))
			f2 := int(c2.Call("emu_run_slice", linkSlice))
			// Completion-time re-check: a transfer already in progress (started in an
			// earlier slice; pend >= 0) is re-sampled every slice. The partner may have
			// armed (SC=$80) after the transfer started; adopting its SB now updates
			// linkIn before the core latches the received byte at completion, widening
			// the master's tolerance from ~0T to about one transfer time (STD ~4096T,
			// FAST ~2048T). A check at done-time alone would be too late: the core
			// already latched g.sb = linkIn when the serial timer expired, and the ROM
			// reads SB (~20-50T later) before the host sees linkDone (~65-128T later).
			// Only update linkIn when the partner IS waiting; never overwrite a
			// previously caught byte with 0xFF when the partner is not waiting.
			// Skipped in the start slice (pend is still -1; the start handling below
			// already peeks) and in the completion slice (f&2 set; already latched).
			if p.pend1 >= 0 && f1&2 == 0 {
				pk := int(c2.Call("emu_link_peek"))
				if pk&0x100 != 0 {
					c1.Call("emu_link_set_in", uintptr(pk&0xFF))
				}
			}
			if p.pend2 >= 0 && f2&2 == 0 {
				pk := int(c1.Call("emu_link_peek"))
				if pk&0x100 != 0 {
					c2.Call("emu_link_set_in", uintptr(pk&0xFF))
				}
			}
			if f1&1 != 0 { // P1 started a transfer: it receives P2's byte if P2 is waiting
				pk := int(c2.Call("emu_link_peek"))
				in := 0xFF
				if pk&0x100 != 0 {
					in = pk & 0xFF
				}
				c1.Call("emu_link_set_in", uintptr(in))
				p.pend1 = (f1 >> 8) & 0xFF
			}
			if f2&1 != 0 {
				pk := int(c1.Call("emu_link_peek"))
				in := 0xFF
				if pk&0x100 != 0 {
					in = pk & 0xFF
				}
				c2.Call("emu_link_set_in", uintptr(in))
				p.pend2 = (f2 >> 8) & 0xFF
			}
			if f1&2 != 0 && p.pend1 >= 0 {
				c2.Call("emu_link_receive", uintptr(p.pend1))
				p.pend1 = -1
			}
			if f2&2 != 0 && p.pend2 >= 0 {
				c1.Call("emu_link_receive", uintptr(p.pend2))
				p.pend2 = -1
			}
		}
		// "リアル電池" counter: one emulated frame per core (the
		// slice loop above advanced exactly one frame's worth of
		// T-cycles; link play never calls emu_run_frame).
		app.totalFrame++
		app.totalFrame2++
		n1 := int(c1.Call("emu_audio_read", uintptr(unsafe.Pointer(&app.audioBuf[0])), 8192))
		n2 := int(c2.Call("emu_audio_read", uintptr(unsafe.Pointer(&p.buf[0])), 8192))
		if f == 0 && !fast && n1 > 0 {
			// LinkAudio: 0 = the console the keyboard controls, 1 = always 1P, 2 = mix both
			src := 0
			switch app.cfg.LinkAudio {
			case 0:
				src = app.active
			case 2:
				src = -1
			}
			for i := 0; i < n1*2; i++ {
				a := int(app.audioBuf[i])
				b := 0
				if i < n2*2 {
					b = int(p.buf[i])
				}
				switch src {
				case 1:
					app.audioBuf[i] = int16(b)
				case -1:
					app.audioBuf[i] = int16((a + b) / 2)
				}
			}
			vol := app.cfg.Volume
			if app.muted {
				vol = 0
			}
			// Real Battery: fade the BGM with the screen (see
			// main.go: the level is read in filterDraw, one
			// frame behind).
			vol = batteryVolume(vol, app.batteryLevel)
			app.audio.Push(app.audioBuf[:n1*2], vol)
		}
	}
	app.shown = capture(c1, &app.frame, &app.prev)
	p.shown = capture(c2, &p.frame, &p.prev)
	draw()
	if time.Since(app.sramTimer) > 3*time.Second {
		app.sramTimer = time.Now()
		// Robustness fix12: while a failed .sav load is pending, let
		// writeSRAM/writeSRAM2 decide (see the 1P tick in main.go).
		if app.sramLoadFailed {
			writeSRAM()
		} else if c1.Call("emu_sram_dirty") != 0 {
			writeSRAM()
		}
		if p.sramLoadFailed {
			writeSRAM2()
		} else if c2.Call("emu_sram_dirty") != 0 {
			writeSRAM2()
		}
	}
	// MBC5 rumble -> 1P DS4 vibration (USB only, v0.7.9); 1P is c1.
	rumbleTick()
}

func linkStateSuffix() string { return ".2p" }

func saveState2(slot int) error {
	p := app.p2
	n := p.core.Call("emu_state_size")
	if n == 0 {
		return fmt.Errorf("no state")
	}
	buf := make([]byte, n)
	if p.core.Call("emu_state_save", uintptr(unsafe.Pointer(&buf[0])), n) == 0 {
		return fmt.Errorf("save failed")
	}
	return os.WriteFile(statePath(slot)+linkStateSuffix(), buf, 0644)
}

func loadState2(slot int) (loaded, refused bool) {
	p := app.p2
	b, err := os.ReadFile(statePath(slot) + linkStateSuffix())
	if err != nil || len(b) == 0 {
		return false, false
	}
	// Same guard as loadState (1P): a state saved with a cartridge
	// extension cannot be loaded without it.
	if mbc, ok := stateMBC(b, p.core.Call("emu_state_size")); ok && mbc == cartMBCExternal && p.cartExt == nil {
		logf("load state 2P slot %d refused: state needs a cartridge extension (mbc=7), none attached", slot)
		return false, true
	}
	if p.core.Call("emu_state_load", uintptr(unsafe.Pointer(&b[0])), uintptr(len(b))) == 0 {
		return false, false
	}
	return true, false
}

// pickROM shows the open dialog and returns the chosen path ("" if cancelled).
func pickROM(title string) string {
	var exts []string
	for _, p := range app.plugins {
		for _, e := range p.Exts {
			exts = append(exts, "*."+e)
		}
	}
	exts = append(exts, "*.zip")
	pat := strings.Join(exts, ";")
	filter := L("ROMファイル (") + pat + ")\x00" + pat + L("\x00すべてのファイル (*.*)\x00*.*\x00")
	buf := make([]uint16, 1024)
	ofn := OPENFILENAMEW{
		LStructSize:     uint32(unsafe.Sizeof(OPENFILENAMEW{})),
		HwndOwner:       app.hwnd,
		LpstrFilter:     u16z(filter),
		NFilterIndex:    1,
		LpstrFile:       &buf[0],
		NMaxFile:        uint32(len(buf)),
		LpstrInitialDir: u16(filepath.Join(app.exeDir, "roms")),
		LpstrTitle:      u16(title),
		Flags:           0x1000 | 0x800 | 0x8 | 0x80000,
	}
	r, _, _ := pGetOpenFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
	if r == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}
