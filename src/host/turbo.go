package main

import "sync"

// Rapid fire for A and B (ToolHost.set_turbo and turbo_state, the rules
// are in sdk/tool_plugin.h). A tool only says which button and how fast;
// the host does the rest, and only while the player holds that button.
// The limits are Riko's (2026-12-26) and live here, so that no tool can
// go past them: at most 16 a second, and never together with link play.

const (
	turboA = 1
	turboB = 2

	turboParam = -1
	turboBusy  = -6
	turboOwned = -7

	turboMax = 16

	gameFPS = 4194304.0 / 70224 // frames in one second of the game
)

type turboFire struct {
	mu      sync.Mutex
	owner   *toolPlugin
	buttons uint32 // 0: off, and then owner is nil
	rate    int
	link    bool   // link play is on, or being started
	frames  [2]int // game frames that A and B have been held
	held    uint32 // the turbo buttons the player holds now
	changed bool   // for the menu
}

var turbo turboFire

// set is ToolHost.set_turbo, called on the tool's thread.
func (f *turboFire) set(t *toolPlugin, buttons, rate uint32) int32 {
	f.mu.Lock()
	defer f.mu.Unlock()
	if buttons == 0 { // off: always taken
		if f.owner == t {
			f.off()
		}
		return 0
	}
	if buttons&^(turboA|turboB) != 0 || rate < 1 || rate > turboMax {
		return turboParam
	}
	if f.link {
		return turboBusy
	}
	if f.owner != nil && f.owner != t {
		return turboOwned
	}
	f.owner, f.buttons, f.rate, f.changed = t, buttons, int(rate), true
	return 0
}

// off needs the lock.
func (f *turboFire) off() {
	f.owner, f.buttons, f.held, f.frames, f.changed = nil, 0, 0, [2]int{}, true
}

// stop is for a tool whose window has closed.
func (f *turboFire) stop(t *toolPlugin) { f.set(t, 0, 0) }

// state is ToolHost.turbo_state.
func (f *turboFire) state(t *toolPlugin) int32 {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.link {
		return turboBusy
	}
	if f.owner != t {
		return 0
	}
	return int32(f.held)
}

// beginLink claims link play. It fails while a button is on rapid fire;
// after it, no tool can turn rapid fire on until endLink.
func (f *turboFire) beginLink() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.buttons != 0 {
		return false
	}
	f.link = true
	return true
}

func (f *turboFire) endLink() {
	f.mu.Lock()
	f.link = false
	f.mu.Unlock()
}

// user is the tool that has a button on rapid fire, or nil.
func (f *turboFire) user() *toolPlugin {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.owner
}

// idle says that no game frame is running, so nothing is being held.
func (f *turboFire) idle() {
	f.mu.Lock()
	f.held, f.frames = 0, [2]int{}
	f.mu.Unlock()
}

// takeChanged reports, once, that rapid fire was turned on or off.
func (f *turboFire) takeChanged() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.changed
	f.changed = false
	return c
}

// frame turns the buttons that the player holds into what the game sees
// in this one frame. Called once for every game frame. The first frame of
// a press is always down.
func (f *turboFire) frame(keys uint32) uint32 {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.held = 0
	for i, b := range [2]struct{ bit, key uint32 }{{turboA, btnA}, {turboB, btnB}} {
		if f.buttons&b.bit == 0 || keys&b.key == 0 {
			f.frames[i] = 0
			continue
		}
		f.held |= b.bit
		if !turboDown(f.frames[i], f.rate) {
			keys &^= b.key
		}
		f.frames[i]++
	}
	return keys
}

// turboDown says whether a button held for n frames is down in this one,
// at rate presses in a second of the game.
func turboDown(n, rate int) bool {
	turn := float64(n) * float64(rate) / gameFPS
	return turn-float64(int(turn)) < 0.5
}

// turboLinkText is why link play cannot be started, for the menu line.
// Riko's words for Buddy; any other tool goes by its own name.
func turboLinkText(t *toolPlugin, en bool) (key, name string) {
	if t.name == "tool_buddy.dll" {
		return "バディが尻尾を振ってます（連射機能）", ""
	}
	return "%s を使っています（連射機能）", t.dispName(en)
}
