package main

import (
	"sync/atomic"
	"time"
)

// The light of a TV remote on the console's infrared port ($FF56): the
// R key, or a real remote seen by a tool (ToolHost.remote_light). The
// core blinks the light at 38 kHz; the host only says on or off.
//
// The tool calls shine on its own thread. The main thread applies it
// between two frames and publishes whether the game can take it.

const remoteMax = 1000 // ms in one call

type remoteLight struct {
	until atomic.Int64 // UnixNano: the tool's light ends here
	code  atomic.Int32 // lightRead (0) = ready, or why not

	// main thread only
	key bool // the R key is down
	lit bool
}

// remote starts as "no game": the first tick publishes the real answer.
var remote = func() *remoteLight {
	r := &remoteLight{}
	r.code.Store(lightNoGame)
	return r
}()

// shine keeps the light on for ms from now. It does not wait.
func (r *remoteLight) shine(ms uint32, now time.Time) int32 {
	if ms < 1 || ms > remoteMax {
		return lightFormat
	}
	if c := r.code.Load(); c != 0 {
		return c
	}
	r.until.Store(now.Add(time.Duration(ms) * time.Millisecond).UnixNano())
	return 0
}

// off ends the tool's light (its window closed, the game changed).
func (r *remoteLight) off() { r.until.Store(0) }

// tick runs on the main thread in every round. set tells the core. It is
// called on each round while lit, because a loaded state brings back an
// old value.
func (r *remoteLight) tick(ready int32, now time.Time, set func(bool)) {
	r.code.Store(ready)
	if ready != 0 {
		r.off()
	}
	on := r.key || now.UnixNano() < r.until.Load()
	if on || r.lit {
		set(on)
	}
	r.lit = on
}
