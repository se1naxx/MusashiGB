package main

import (
	"sync"
	"sync/atomic"
	"time"
)

// The light of a real remote as a tool measured it
// (ToolHost.remote_bursts): when each light began on the tool's clock,
// and how long it lasted. The tape plays them back with the same
// spacing, a little later, down to a part of a frame. The core adds the
// 38 kHz blink.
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
	bad bool        // the tape was cleared: forget the spacing
	can atomic.Bool // the core can run a part of a frame (emu_cgb_ir_run)

	// main thread only
	clock  int64 // T-cycles played so far
	play   []tapeSpan
	tied   bool   // zero says which moment of the tool's clock is which T
	last   uint32 // at of the newest burst
	lastT  int64
	resync int // how often a burst came too late
}

func usToT(us int64) int64 { return us * lightHz / 1000000 }

// take answers a tool: ready is the answer remote_light would give. A
// core that has emu_set_ir only can be lit, but not played to.
func (p *remoteTape) take(ready int32, b []burst) int32 {
	if ready == 0 && !p.can.Load() {
		return lightNoIR
	}
	if ready == 0 {
		p.put(b)
	}
	return ready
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
