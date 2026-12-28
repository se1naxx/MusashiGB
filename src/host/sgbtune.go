package main

import "time"

// A hidden tune of the SGB menu: "Air on the G String" (J. S. Bach, BWV
// 1068), arranged for three Game Boy voices by リコ (2026-12-11). It is
// played beside the game: the core and its sound registers are not
// touched, the game goes on, only its sound is silent for 11 seconds.

const (
	sgbTuneRate = 48000
	sgbTuneSlot = sgbTuneRate * 21 / 100 // an eighth note, double speed
	sgbTuneRest = 2                      // silent slots after the last note
	sgbTuneFade = sgbTuneRate / 50
)

// Pitches as a Game Boy counts them: 131072/(2048-x) Hz, the bass half of it.
var sgbTuneNotes = [3][53]uint16{
	{ // violin I
		1871, 1871, 1871, 1871, 1871, 1871, 1871, 1871, 1871, 1915, 1881, 1849, 1825, 1812, 1825, 1812,
		1783, 1750, 1899, 1899, 1899, 1899, 1871, 1797, 1783, 1849, 1837, 1750, 1714, 1881, 1881, 1881,
		1881, 1849, 1783, 1750, 1825, 1812, 1714, 1694, 1871, 1871, 1871, 1890, 1899, 1825, 1825, 1849,
		1871, 1849, 1849, 1825, 1825,
	},
	{ // violin II and viola
		1825, 1825, 1812, 1812, 1783, 1783, 1750, 1750, 1783, 1783, 1825, 1812, 1783, 1750, 1783, 1750,
		1714, 1694, 1797, 1797, 1783, 1783, 1783, 1750, 1714, 1714, 1694, 1650, 1650, 1714, 1714, 1694,
		1783, 1783, 1714, 1714, 1750, 1750, 1650, 1602, 1694, 1694, 1714, 1732, 1750, 1783, 1783, 1750,
		1825, 1812, 1812, 1750, 1750,
	},
	{ // continuo
		1155, 263, 1102, 156, 986, 27, 856, 856, 711, 711, 631, 631, 457, 457, 856, 856,
		1155, 263, 1046, 65, 986, 27, 457, 786, 856, 711, 631, 263, 711, 457, 856, 856,
		986, 27, 711, 711, 856, 856, 1155, 263, 1155, 1102, 986, 457, 856, 711, 631, 263,
		711, 856, 856, 1155, 263,
	},
}

type sgbTune struct {
	on    bool
	pos   int        // samples since the start
	phase [3]float64 // 0..1
	keys  []byte     // the last single presses of L and R
	last  time.Time
}

// press takes one press of L or R alone and tells whether the tune was
// asked for. The order is not written here on purpose: it is a secret.
func (t *sgbTune) press(k byte, now time.Time) bool {
	if now.Sub(t.last) > 3*time.Second {
		t.keys = t.keys[:0]
	}
	t.last = now
	if t.keys = append(t.keys, k); len(t.keys) > 16 {
		t.keys = t.keys[1:]
	}
	for i := range t.keys {
		h := uint32(2166136261)
		for _, c := range t.keys[i:] {
			h = (h ^ uint32(c)) * 16777619
		}
		if h == 0x3BDA6375 {
			t.keys = t.keys[:0]
			return true
		}
	}
	return false
}

func (t *sgbTune) start() {
	t.on, t.pos, t.phase = true, 0, [3]float64{}
}

// play puts the tune in place of the game's sound (stereo, 48000 Hz).
func (t *sgbTune) play(buf []int16) {
	const notes = len(sgbTuneNotes[0]) * sgbTuneSlot
	const end = notes + sgbTuneRest*sgbTuneSlot
	for i := 0; i+1 < len(buf) && t.on; i += 2 {
		game := 0.0
		switch {
		case t.pos < sgbTuneFade:
			game = 1 - float64(t.pos)/sgbTuneFade
		case t.pos >= end-sgbTuneFade:
			game = 1 - float64(end-t.pos)/sgbTuneFade
		}
		v := 0.0
		if t.pos < notes {
			v = t.voices(t.pos/sgbTuneSlot) * min(1, float64(t.pos)/sgbTuneFade, float64(notes-t.pos)/sgbTuneFade)
		}
		buf[i] = int16(float64(buf[i])*game + v)
		buf[i+1] = int16(float64(buf[i+1])*game + v)
		if t.pos++; t.pos >= end {
			t.on = false
		}
	}
}

// voices is one sample of the three voices: two squares (50 % and 25 %)
// and a triangle, four steps in between against harsh overtones.
func (t *sgbTune) voices(slot int) float64 {
	const steps = 4
	sum := 0.0
	for v := range t.phase {
		f := 131072 / float64(2048-int(sgbTuneNotes[v][slot]))
		if v == 2 {
			f /= 2
		}
		for s := 0; s < steps; s++ {
			p := t.phase[v] + f/sgbTuneRate/steps
			p -= float64(int(p))
			t.phase[v] = p
			switch {
			case v == 0 && p < 0.5:
				sum += 2400
			case v == 0:
				sum -= 2400
			case v == 1 && p < 0.25:
				sum += 2700
			case v == 1:
				sum -= 900
			case p < 0.5:
				sum += 3400 * (4*p - 1)
			default:
				sum += 3400 * (3 - 4*p)
			}
		}
	}
	return sum / steps
}
