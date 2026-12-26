package main

import (
	"sync"
	"sync/atomic"
	"time"
)

// The light of a real remote as a tool measured it
// (ToolHost.remote_bursts): when each light began on the tool's clock,
// and how long it lasted. The tape plays them back with the same
// spacing, a little later, down to a part of a frame. A real remote
// shines on the console and on the cartridge alike, so both infrared
// ports get it: the console's with the core's 38 kHz blink, the
// cartridge's (HuC1/HuC3) as it is. Only this measured light goes to the
// cartridge. The R key and remote_light know "on" or "off" and no more,
// and a cartridge game reads the pattern: it would answer every remote
// with the same thing.
//
// The tool's thread puts bursts in; everything else is the main thread.

const (
	tapeDelay = 200 * time.Millisecond // room for the USB and the tool's timer
	tapeRest  = 400 * 1000             // us of dark in the tool's clock: the remote was let go
	tapeKeep  = 512
	burstsMax = 64      // in one call
	burstLong = 1000000 // us
)

type burst struct{ at, length uint32 } // us; at wraps around

type tapeSpan struct{ from, to int64 } // T-cycles of the tape's clock

type remoteTape struct {
	mu  sync.Mutex
	in  []burst
	bad bool // the tape was cleared: forget the spacing

	code atomic.Int32 // 0 = the game can take it, or why not (tapeCode)

	// main thread only
	clock  int64 // T-cycles played so far
	play   []tapeSpan
	tied   bool   // zero says which moment of the tool's clock is which T
	last   uint32 // at of the newest burst
	lastT  int64
	resync int // how often a burst came too late
}

func usToT(us int64) int64 { return us * lightHz / 1000000 }

// tapeCode tells whether the light has somewhere to go. ready is the
// answer remote_light gives. They differ in "no infrared" alone: the tape
// also serves a cartridge port, in any mode, and needs a core that can run
// a part of a frame (step).
func tapeCode(ready int32, cart, step bool) int32 {
	switch {
	case ready == lightNoGame:
		return lightNoGame
	case !step || ready == lightNoIR && !cart:
		return lightNoIR
	case ready == lightNoIR:
		return 0
	}
	return ready
}

// take answers a tool.
func (p *remoteTape) take(b []burst) int32 {
	c := p.code.Load()
	if c == 0 {
		p.put(b)
	}
	return c
}

// put is called on a thread of the tool.
func (p *remoteTape) put(b []burst) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.in = append(p.in, b...)
	if n := len(p.in) - tapeKeep; n > 0 {
		p.in = append(p.in[:0], p.in[n:]...)
	}
}

func (p *remoteTape) clear() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.in, p.bad = nil, true
}

// load places new bursts on the tape's clock.
func (p *remoteTape) load() {
	p.mu.Lock()
	in, bad := p.in, p.bad
	p.in, p.bad = nil, false
	p.mu.Unlock()
	if bad {
		p.play, p.tied = nil, false
	}
	for _, b := range in {
		gap := int64(int32(b.at - p.last))
		from := p.lastT + usToT(gap)
		late := p.tied && gap >= 0 && gap < tapeRest && from < p.clock
		if late {
			p.resync++
		}
		if !p.tied || gap < 0 || gap >= tapeRest || late {
			from = p.clock + usToT(tapeDelay.Microseconds())
			if n := len(p.play); n > 0 && from < p.play[n-1].to {
				from = p.play[n-1].to
			}
		}
		p.tied, p.last, p.lastT = true, b.at, from
		p.play = append(p.play, tapeSpan{from, from + usToT(int64(b.length))})
	}
}

// frame runs one frame in place of emu_run_frame when a light falls in
// it, and is false otherwise. light tells the core on or off, run
// advances it.
func (p *remoteTape) frame(light func(bool), run func(maxT int) int) bool {
	p.load()
	end := p.clock + lightFrameT
	for len(p.play) > 0 && p.play[0].to <= p.clock {
		p.play = p.play[1:]
	}
	if len(p.play) == 0 || p.play[0].from >= end {
		p.clock = end
		return false
	}
	for idle := 0; p.clock < end; {
		next, on := end, false
		if len(p.play) > 0 {
			switch s := p.play[0]; {
			case s.to <= p.clock:
				p.play = p.play[1:]
				continue
			case s.from <= p.clock:
				on, next = true, min(s.to, end)
			default:
				next = min(s.from, end)
			}
		}
		light(on)
		el := run(int(next - p.clock))
		p.clock += int64(el)
		if el > 0 {
			idle = 0
		} else if idle++; idle > 8 { // debugger stop
			p.clock = end
		}
	}
	light(false)
	return true
}
