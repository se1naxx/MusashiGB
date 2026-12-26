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
	owner *toolPlugin // the tool whose guard is on
	line  float64     // the highest sample that may come out

	wait [earLook][2]float64 // sound on its way out
	gain [earLook]float64    // the last gains, for the average
	sum  float64
	at   int
	now  float64
	hold int

	// Turning on goes from the live sound to the waiting one, and turning
	// off goes back, both through a short fade and not a jump. fade counts
	// the samples of that; it is at the end when nothing is going on.
	fade    int
	leaving bool

	in, out int     // loudest sample since the last look
	low     float64 // lowest gain since the last look, 0 before the first
}

const earFade = 2 * earLook

var ears = earGuard{fade: earFade}

var earUp = math.Pow(10, earRise/20/audioHz)

// set is ToolHost.set_ear_guard, called on the tool's thread. line is in
// tenths of a dB. A tool holds the guard only while its guard is on.
func (g *earGuard) set(t *toolPlugin, on bool, line int32) int32 {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !on {
		if g.owner == t && t != nil {
			g.owner, g.leaving, g.fade = nil, true, 0
		}
		return 0
	}
	if line < earLineMin || line > earLineMax {
		return earParam
	}
	if g.owner != nil && g.owner != t {
		return earOwned
	}
	g.line = 32767 * math.Pow(10, float64(line)/200)
	if g.owner == nil {
		g.owner, g.leaving, g.fade = t, false, 0
		g.wait, g.at, g.now, g.hold = [earLook][2]float64{}, 0, 1, 0
		for i := range g.gain {
			g.gain[i] = 1
		}
		g.sum = earLook
	}
	return 0
}

// state is ToolHost.ear_guard_state: the loudest sound before and after
// the guard and how far the volume was really turned down, since the last
// call, in tenths of a dB. Asking does not hold the guard.
func (g *earGuard) state(t *toolPlugin) (in, out, down int32, code int32) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.owner != nil && g.owner != t {
		return earSilence, earSilence, 0, earOwned
	}
	in, out = earDB(float64(g.in)/32767), earDB(float64(g.out)/32767)
	if g.low > 0 {
		down = -earDB(g.low)
	}
	g.in, g.out, g.low = 0, 0, 1
	return in, out, down, 0
}

// stop is for a tool whose window has closed.
func (g *earGuard) stop(t *toolPlugin) { g.set(t, false, 0) }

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
	if g.low == 0 {
		g.low = 1
	}
	for i := 0; i+1 < len(s); i += 2 {
		l, r := int(s[i]), int(s[i+1])
		peak := max(l, -l, r, -r)
		g.in = max(g.in, peak)
		if g.owner == nil && !(g.leaving && g.fade < earFade) {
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
		live := [2]float64{float64(l), float64(r)}
		if g.fade < earFade {
			// First half: what was heard goes down to nothing. Second
			// half: the other one comes up.
			first := g.fade < earLook
			f := math.Abs(float64(g.fade-earLook)) / earLook
			g.fade++
			if first != g.leaving {
				// The live sound. Where it meets the sound without the
				// guard its gain is 1, and it goes to or from there little
				// by little, or a loud sound would jump.
				old, k = live, g.now+(1-g.now)*f
			}
			old[0], old[1] = old[0]*f, old[1]*f
		}
		g.low = min(g.low, k)
		l, r = int(old[0]*k), int(old[1]*k)
		g.out = max(g.out, l, -l, r, -r)
		s[i], s[i+1] = int16(l), int16(r)
	}
}
