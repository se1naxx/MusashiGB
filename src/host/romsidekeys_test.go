package main

import "testing"

// fix40: the pump forwards a keyboard game key to the game while the
// focus is on a sidebar control and a game is loaded — otherwise
// Backspace-as-SELECT (and the arrows, X, Z) is swallowed by the
// listbox and never reaches onKey. Enter is excluded: fix30 owns it.
func TestRomSideGameKeyForward(t *testing.T) {
	keys := [8]int{0x27, 0x25, 0x26, 0x28, 'X', 'Z', 0x08, 0x0D} // the defaults
	cases := []struct {
		name                                        string
		vk                                          int
		keys                                        [8]int
		coreLoaded, focusOnSidebar, ctrl, capturing bool
		want                                        bool
	}{
		{"Backspace is SELECT", 0x08, keys, true, true, false, false, true},
		{"Up arrow", 0x26, keys, true, true, false, false, true},
		{"Down arrow", 0x28, keys, true, true, false, false, true},
		{"Left arrow", 0x25, keys, true, true, false, false, true},
		{"Right arrow", 0x27, keys, true, true, false, false, true},
		{"X is A", 'X', keys, true, true, false, false, true},
		{"Z is B", 'Z', keys, true, true, false, false, true},
		{"Enter is fix30, not forwarded here", 0x0D, keys, true, true, false, false, false},
		{"no game loaded: arrows stay with the list", 0x26, keys, false, true, false, false, false},
		{"no game loaded: Backspace stays with the list", 0x08, keys, false, true, false, false, false},
		{"focus on main window: no forwarding needed", 0x08, keys, true, false, false, false, false},
		{"Ctrl held: Ctrl+O / Ctrl+R keep working", 0x26, keys, true, true, true, false, false},
		{"key capture: wizard / pad capture gets the key", 0x08, keys, true, true, false, true, false},
		{"unbound key is not a game key", 'A', keys, true, true, false, false, false},
		{"F5 is not a game key", 0x74, keys, true, true, false, false, false},
		{"rebound SELECT follows keys=", 'S', [8]int{0x27, 0x25, 0x26, 0x28, 'X', 'Z', 'S', 0x0D}, true, true, false, false, true},
		{"rebound SELECT: old Backspace no longer a game key", 0x08, [8]int{0x27, 0x25, 0x26, 0x28, 'X', 'Z', 'S', 0x0D}, true, true, false, false, false},
		{"unassigned slot (0) never matches", 0x00, keys, true, true, false, false, false},
	}
	for _, c := range cases {
		if got := romSideGameKeyForward(c.vk, c.keys, c.coreLoaded, c.focusOnSidebar, c.ctrl, c.capturing); got != c.want {
			t.Errorf("romSideGameKeyForward(vk=%#x, core=%v, focus=%v, ctrl=%v, capturing=%v) = %v, want %v (%s)",
				c.vk, c.coreLoaded, c.focusOnSidebar, c.ctrl, c.capturing, got, c.want, c.name)
		}
	}
}
