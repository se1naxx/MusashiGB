package main

// ROM sidebar game keys (0.8.7.5a fix40): while a game is running,
// the keyboard game keys must reach the game even when the focus is
// on a sidebar control. The listbox and pager buttons are child
// windows, so their keys never reach the main wndProc — the child
// window's procedure swallows them. Enter was fixed the same way in
// fix30, Ctrl+O in fix36, PageUp/PageDown in fix33, but Backspace
// (SELECT) and the other game keys were still swallowed: おそがみ's
// report (2026-12-08) was Backspace doing nothing after clicking
// the ROM list, although config.ini keys= was correct
// (27,25,26,28,5a,58,8,d — Select is 0x08 Backspace).
//
// romSideGameKeyForward is the pump's forwarding condition, kept
// pure (no app state, no Win32 calls) so it is unit-tested on Linux
// too — the key forwarding itself only runs on Windows. keys is the
// 8 configured game keys in GB bit order (Right, Left, Up, Down, A,
// B, Select, Start), the same array keyBit reads.
//
// Rules, mirroring fix30/fix36:
//   - only while a game is loaded (coreLoaded): with no game the
//     arrows keep driving the list (selection moves), as before.
//   - only when the focus is on a sidebar control.
//   - Enter (0x0D) is excluded: fix30 owns it (same ROM → START as
//     the game key, other ROM → load it).
//   - Ctrl is excluded, so Ctrl+O / Ctrl+R / Ctrl+1..6 still work.
//   - key-capture states are excluded, like fix36: while the
//     keyboard bind wizard or the pad button capture waits for a
//     key, the key must fall through to onKey and be captured there.
func romSideGameKeyForward(vk int, keys [8]int, coreLoaded, focusOnSidebar, ctrl, capturing bool) bool {
	if !coreLoaded || !focusOnSidebar || ctrl || capturing {
		return false
	}
	if vk == 0x0D { // Enter: fix30
		return false
	}
	for _, k := range keys {
		if k != 0 && k == vk {
			return true
		}
	}
	return false
}
