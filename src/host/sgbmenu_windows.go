//go:build windows

package main

import (
	"path/filepath"
	"time"
)

// What the SGB menu does. The core tells what is true (the palette, what
// the game forbids); nothing of it is remembered here.

// sgbMenuCan: a running SGB game in one window, and a core that knows
// about the menu.
func sgbMenuCan() bool {
	return app.p2 == nil && sgbRunning() && app.core.Has("emu_sgb_menu_palette")
}

func sgbMenuToggle() {
	if !app.sgbMenu.open && (!sgbMenuCan() || app.paused) {
		return
	}
	app.sgbMenu.toggle()
}

// sgbMenuRefused: the game forbids the change (ICON_EN, PAL_PRI).
func sgbMenuRefused(tab int) bool {
	switch tab {
	case sgbTabColor:
		return app.core.Call("emu_sgb_icon_en")&1 != 0 || app.core.Call("emu_sgb_pal_pri") != 0
	case sgbTabAB:
		return app.core.Call("emu_sgb_icon_en")&2 != 0
	}
	return false
}

// sgbColorChoice: 0 = the game's colors, then the palettes.
func sgbColorChoice() int {
	if app.core.Call("emu_sgb_menu_palette") == 0 {
		return 0
	}
	return app.cfg.Palette + 1
}

func sgbSetColor(choice int) {
	if choice == 0 {
		app.core.Call("emu_sgb_restore_game_palette")
		return
	}
	app.cfg.Palette = choice - 1
	applyPaletteMenu()
	refreshMenuChecks()
}

func sgbMenuChange(change int) {
	if sgbMenuRefused(app.sgbMenu.tab) {
		return
	}
	switch app.sgbMenu.tab {
	case sgbTabColor:
		sgbSetColor(sgbCycle(sgbColorChoice(), change, len(palettes)+1))
	case sgbTabFrame:
		app.cfg.SGBBorder = sgbCycle(app.cfg.SGBBorder, change, 2)
		applySGBBorderMode()
		refreshMenuChecks()
	case sgbTabAB:
		app.cfg.SGBSwapAB = !app.cfg.SGBSwapAB
	default:
		return
	}
	saveConfig(filepath.Join(app.exeDir, "config.ini"), app.cfg)
}

// sgbExtraKeys reads L, R, X, Y of 1P's controller and of the keyboard
// (A, S, D).
func sgbExtraKeys() uint32 {
	k := app.sgbKeys
	d, ok := padDeviceByID(app.cfg.Pad1)
	if app.cfg.Pad1 == "" || !ok {
		return k
	}
	m := padMapXForPad(d)
	switch d.kind {
	case padXInput:
		if st, ok := xinputReadRaw(d.index); ok {
			k |= sgbExtra(m, func(s int) bool { return xinputMapSourceActive(s, st) })
		}
	case padDS4:
		if st, ok := ps4LiveState(ps4SlotByPath(d.path)); ok {
			k |= sgbExtra(m, func(s int) bool { return ps4MapSourceActive(s, st) })
		}
	case padDirectInput:
		// Several pads can have the same name; those go by number.
		id := d.index
		if kind, name, _ := parsePadID(d.id); kind == "dinput" {
			if n, ok := joyIDForName(name); ok {
				id = n
			}
		}
		if b, pov, x, y, ok := joyReadRaw(id); ok {
			k |= sgbExtra(m, func(s int) bool { return padMapSourceActive(s, b, pov, x, y) })
		}
	}
	return k
}

// sgbMenuPoll runs once per frame, after the controllers were read.
func sgbMenuPoll() {
	if !sgbMenuCan() || app.padBindIdx >= 0 || app.bindIdx >= 0 {
		app.sgbMenu = sgbMenu{}
		app.sgbPrevExtra = 0
		app.sgbTune = sgbTune{}
		return
	}
	if change := app.sgbMenu.step(app.keys | app.padKeys); change != 0 {
		sgbMenuChange(change)
	}
	extra := sgbExtraKeys()
	const lr = sgbL | sgbR
	if extra&lr == lr && app.sgbPrevExtra&lr != lr {
		sgbMenuToggle()
		app.sgbTune.keys = nil
	} else if k := extra &^ app.sgbPrevExtra & lr; k != 0 && !app.sgbMenu.open {
		if app.sgbTune.press(map[uint32]byte{sgbL: 'L', sgbR: 'R'}[k], time.Now()) {
			app.sgbTune.start()
			showOSD(L("♪ G線上のアリア"))
		}
	}
	if extra&^app.sgbPrevExtra&sgbX != 0 && !app.sgbMenu.open {
		// X, as on the SGB: the game's colors or the player's.
		switch {
		case sgbMenuRefused(sgbTabColor):
			showOSD(sgbText(sgbTextRefused))
		case sgbColorChoice() == 0:
			sgbSetColor(app.cfg.Palette + 1)
		default:
			sgbSetColor(0)
		}
	}
	app.sgbPrevExtra = extra
}

// sgbKeyDown takes A, S, D as L, R, X when they are no game keys.
func sgbKeyDown(vk int, down bool) bool {
	bit := map[int]uint32{'A': sgbL, 'S': sgbR, 'D': sgbX}[vk]
	if bit == 0 || ctrlDown() || !sgbMenuCan() {
		return false
	}
	if down {
		app.sgbKeys |= bit
	} else {
		app.sgbKeys &^= bit
	}
	return true
}

// sgbMenuDraw paints the open menu into the frame that will be shown.
func sgbMenuDraw(f *Image) {
	if !app.sgbMenu.open || f == nil || f.W != sgbW || f.H != sgbH {
		return
	}
	var value string
	var swatch []uint32
	switch app.sgbMenu.tab {
	case sgbTabColor:
		value = sgbTextGameColor
		if n := sgbColorChoice(); n > 0 {
			value, swatch = palettes[n-1].Name, palettes[n-1].Colors[:]
		}
	case sgbTabFrame:
		value = [2]string{sgbTextGameFrame, sgbTextOurFrame}[app.cfg.SGBBorder]
	case sgbTabAB:
		value = sgbTextABSame
		if app.cfg.SGBSwapAB {
			value = sgbTextABSwap
		}
	default:
		value = sgbTextClose
	}
	if sgbMenuRefused(app.sgbMenu.tab) {
		value, swatch = sgbTextRefused, nil
	}
	sgbDraw(f.Pix, app.sgbMenu.tab, sgbText(value), swatch, sgbText)
}

func sgbText(s string) string {
	if e, ok := sgbEnglish[s]; ok && app.cfg.Lang == 1 {
		return e
	}
	return L(s)
}
