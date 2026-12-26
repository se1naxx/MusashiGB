package main

import (
	"fmt"
	"syscall"
	"unsafe"
)

var pModifyMenuW = user32.NewProc("ModifyMenuW")

// turboCallbacks makes ToolHost.set_turbo and turbo_state for one tool,
// once: its own pair, so that the setting belongs to that tool.
func (t *toolPlugin) turboCallbacks() (set, state uintptr) {
	if t.turboSet == 0 {
		t.turboSet = syscall.NewCallback(func(buttons, rate uintptr) uintptr {
			return toolCode(turbo.set(t, uint32(buttons), uint32(rate)))
		})
		t.turboState = syscall.NewCallback(func() uintptr { return toolCode(turbo.state(t)) })
	}
	return t.turboSet, t.turboState
}

// turboTick runs in every round of the main loop.
func turboTick() {
	if app.core == nil || app.paused {
		turbo.idle()
	}
	if turbo.takeChanged() {
		linkMenuItem()
	}
}

// turboWhy is why link play cannot be started, "" when it can.
func turboWhy() string {
	t := turbo.user()
	if t == nil {
		return ""
	}
	key, name := turboLinkText(t, app.cfg.Lang == 1)
	if name == "" {
		return L(key)
	}
	return fmt.Sprintf(L(key), name)
}

// linkMenuItem shows whether link play can be started, and why not when
// rapid fire is on.
func linkMenuItem() {
	if app.menu == 0 {
		return
	}
	text, why := L("通信プレイ（2P）を開始..."), turboWhy()
	if why != "" {
		text = L("通信プレイ（2P）を開始") + "  ― " + why
	}
	pModifyMenuW.Call(app.menu, idLinkStart, MF_BYCOMMAND, idLinkStart, uintptr(unsafe.Pointer(u16(text))))
	enable(idLinkStart, app.core != nil && app.p2 == nil && app.cfg.Hardware != hwSGB && why == "") // fix29: no link port on SGB
}
