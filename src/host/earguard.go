package main

import (
	"math"
	"sync"
)

// Ear guard (ToolHost.set_ear_guard and ear_guard_state, for Rosie;
// Riko's idea, 2026-12-26). When the sound goes over a line, the volume
// goes down, and it comes back slowly. It is not a compressor: it never
// changes the shape of the wave, only how loud a stretch of it is.
//
// The sound waits for earLook samples, so that the volume is already
// down when the loud part comes out. The gain is an average over that
// time, so it moves without a click, and nothing comes out over the line.
//
// The line is in dB of the sound MusashiGB puts out, after its own
// volume. How loud that is at the ear depends on the PC and the
// headphones, and cannot be known here.

const (
	earParam = -1
	earOwned = -7

	earLineMin = -600 // tenths of a dB
	earLineMax = 0
	earSilence = -960

	earLook = audioHz * 5 / 1000 // 5 ms
	earHold = audioHz / 2        // stays down this long after the last loud sample
	earRise = 6.0                // then up again, dB in a second
	earNear = 1.004              // a little more than it can rise in earLook samples

	audioHz = 48000 // audioRate (audio.go is Windows only)
)

type earGuard struct {
	mu    sync.Mutex
	owner *toolPlugin
	on    bool
	line  float64 // the highest sample that may come out

	wait [earLook][2]float64 // sound on its way out
	gain [earLook]float64    // the last gains, for the average
	sum  float64
	at   int
	now  float64
	hold int

	in, out int     // loudest sample since the last look
	low     float64 // lowest gain since the last look
}

var ears earGuard

var earUp = math.Pow(10, earRise/20/audioHz)

// set is ToolHost.set_ear_guard, called on the tool's thread. line is in
// tenths of a dB.
func (g *earGuard) set(t *toolPlugin, on bool, line int32) int32 {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !on {
		if g.owner == t {
			g.on = false
		}
		return 0
	}
	if line < earLineMin || line > earLineMax {
		return earParam
	}
	if g.owner != nil && g.owner != t {
		return earOwned
	}
	if g.owner == nil {
		g.take(t)
	}
	g.line = 32767 * math.Pow(10, float64(line)/200)
	if !g.on {
		g.on = true
		g.wait, g.at, g.now, g.hold = [earLook][2]float64{}, 0, 1, 0
		for i := range g.gain {
			g.gain[i] = 1
		}
		g.sum = earLook
	}
	return 0
}

// state is ToolHost.ear_guard_state: the loudest sound before and after
// the guard and how far the volume was turned down, since the last call,
// in tenths of a dB. The first tool that asks holds the guard.
func (g *earGuard) state(t *toolPlugin) (in, out, down int32, code int32) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.owner != nil && g.owner != t {
		return earSilence, earSilence, 0, earOwned
	}
	if g.owner == nil {
		g.take(t)
	}
	in, out = earDB(float64(g.in)/32767), earDB(float64(g.out)/32767)
	if g.on {
		down = -earDB(g.low)
	}
	g.in, g.out, g.low = 0, 0, 1
	return in, out, down, 0
}

// take needs the lock.
func (g *earGuard) take(t *toolPlugin) { g.owner, g.in, g.out, g.low = t, 0, 0, 1 }

// stop is for a tool whose window has closed.
func (g *earGuard) stop(t *toolPlugin) {
	g.mu.Lock()
	if g.owner == t {
		g.owner, g.on = nil, false
	}
	g.mu.Unlock()
}

func earDB(v float64) int32 {
	if v <= 0 {
		return earSilence
	}
	return max(earSilence, int32(math.Round(200*math.Log10(v))))
}

// sound goes over one chunk of stereo samples, just before it is played.
func (g *earGuard) sound(s []int16) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.owner == nil {
		return
	}
	for i := 0; i+1 < len(s); i += 2 {
		l, r := int(s[i]), int(s[i+1])
		peak := max(l, -l, r, -r)
		g.in = max(g.in, peak)
		if !g.on {
			g.out = max(g.out, peak)
			continue
		}
		need := 1.0
		if float64(peak) > g.line {
			need = g.line / float64(peak)
		}
		switch {
		case need < 1 && need <= g.now*earNear:
			g.now = min(g.now, need)
			g.hold = earHold
		case g.hold > 0:
			g.hold--
		default:
			g.now = min(need, g.now*earUp)
		}
		g.low = min(g.low, g.now)
		g.sum += g.now - g.gain[g.at]
		g.gain[g.at] = g.now
		old := g.wait[g.at]
		g.wait[g.at] = [2]float64{float64(l), float64(r)}
		if g.at++; g.at == earLook {
			g.at, g.sum = 0, 0 // add up again, so that rounding never builds up
			for _, v := range g.gain {
				g.sum += v
			}
		}
		k := min(1, g.sum/earLook)
		l, r = int(old[0]*k), int(old[1]*k)
		g.out = max(g.out, l, -l, r, -r)
		s[i], s[i+1] = int16(l), int16(r)
	}
}
