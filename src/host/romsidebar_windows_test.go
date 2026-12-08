//go:build windows

package main

import "testing"

// ROM sidebar (0.8.7 fix14): the game area starts at the sidebar width
// when shown, at 0 when hidden.
func TestRomSidebarOffset(t *testing.T) {
	old := app.cfg
	defer func() { app.cfg = old }()
	app.cfg.RomSidebar = true
	if got := romSidebarOffset(); got != romSidebarW {
		t.Errorf("romSidebarOffset() visible = %d, want %d", got, romSidebarW)
	}
	app.cfg.RomSidebar = false
	if got := romSidebarOffset(); got != 0 {
		t.Errorf("romSidebarOffset() hidden = %d, want 0", got)
	}
}

// fix30: sameROMPath compares ROM paths the way Windows sees them —
// case-insensitive, separator-insensitive. A ROM opened from the
// file dialog must still match the sidebar scan of the same file.
func TestSameROMPath(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{`roms\TETRIS.gb`, `roms\TETRIS.gb`, true},
		{`roms\TETRIS.gb`, `ROMS\tetris.gb`, true}, // case differs
		{`roms/TETRIS.gb`, `roms\TETRIS.gb`, true}, // separator differs
		{`roms\TETRIS.gb`, `roms\DKC_2001.gbc`, false},
		{`roms\TETRIS.gb`, ``, false},
		{``, `roms\TETRIS.gb`, false},
	}
	for _, c := range cases {
		if got := sameROMPath(c.a, c.b); got != c.want {
			t.Errorf("sameROMPath(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

// The list-refresh skip: identical entries must not rebuild the list
// (keeps selection and scroll position when nothing changed).
func TestRomSidebarPathsEqual(t *testing.T) {
	old := app.romSidePaths
	defer func() { app.romSidePaths = old }()
	app.romSidePaths = []string{"roms/a.gb", "roms/b.gbc"}
	if !romSidebarPathsEqual([]romEntry{{path: "roms/a.gb"}, {path: "roms/b.gbc"}}) {
		t.Errorf("romSidebarPathsEqual identical lists = false, want true")
	}
	if romSidebarPathsEqual([]romEntry{{path: "roms/a.gb"}}) {
		t.Errorf("romSidebarPathsEqual shorter list = true, want false")
	}
	if romSidebarPathsEqual([]romEntry{{path: "roms/a.gb"}, {path: "roms/c.gbc"}}) {
		t.Errorf("romSidebarPathsEqual changed entry = true, want false")
	}
}

// The » expand button rule (0.8.7 fix15): it shows only while the
// sidebar is hidden AND no ROM is loaded. Once a game is running it
// would sit on top of the game screen.
func TestRomSideExpandVisible(t *testing.T) {
	cases := []struct {
		vis, loaded bool
		want        bool
	}{
		{false, false, true}, // hidden sidebar, no ROM: show »
		{false, true, false}, // hidden sidebar, game running: hide »
		{true, false, false}, // sidebar shown: no » needed
		{true, true, false},  // sidebar shown, game running: no »
	}
	for _, c := range cases {
		if got := romSideExpandVisible(c.vis, c.loaded); got != c.want {
			t.Errorf("romSideExpandVisible(vis=%v, loaded=%v) = %v, want %v", c.vis, c.loaded, got, c.want)
		}
	}
}

// fix36: the pump's Ctrl+O interception applies when the focus is on
// any sidebar control (list, pager buttons, « / » buttons), not just
// the list — after clicking ← / → the focus sits on the button, and
// Ctrl+O there must still toggle the sidebar.
func TestRomSideFocus(t *testing.T) {
	oldList, oldPrev, oldNext, oldCollapse, oldExpand := app.romSideList, app.romSidePrev, app.romSideNext, app.romSideCollapse, app.romSideExpand
	defer func() {
		app.romSideList, app.romSidePrev, app.romSideNext, app.romSideCollapse, app.romSideExpand = oldList, oldPrev, oldNext, oldCollapse, oldExpand
	}()
	app.romSideList, app.romSidePrev, app.romSideNext, app.romSideCollapse, app.romSideExpand = 11, 22, 33, 44, 55
	for _, h := range []uintptr{11, 22, 33, 44, 55} {
		if !romSideFocus(h) {
			t.Errorf("romSideFocus(%d) = false, want true", h)
		}
	}
	for _, h := range []uintptr{0, 1, 99} {
		if romSideFocus(h) {
			t.Errorf("romSideFocus(%d) = true, want false", h)
		}
	}
}
