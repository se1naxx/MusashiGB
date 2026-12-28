package main

import (
	"math"
	"testing"
	"time"
)

func TestSGBTuneKeys(t *testing.T) {
	// Only some of the 2^n orders may start it, and not by accident: the
	// test counts them without telling which.
	hits := 0
	for n := 1; n <= 8; n++ {
		for m := 0; m < 1<<n; m++ {
			var s sgbTune
			now := time.Unix(1, 0)
			for i := 0; i < n; i++ {
				if s.press("LR"[m>>i&1], now) && i == n-1 {
					hits++
				}
				now = now.Add(200 * time.Millisecond)
			}
			var slow sgbTune
			for i := 0; i < n; i++ {
				if slow.press("LR"[m>>i&1], now) {
					t.Fatal("a slow order must not count")
				}
				now = now.Add(4 * time.Second)
			}
		}
	}
	if hits != 1+2+4+8 { // the order itself, with 0 to 3 presses before it
		t.Fatalf("%d orders", hits)
	}
}

func TestSGBTunePlay(t *testing.T) {
	var s sgbTune
	s.start()
	const end = (53 + sgbTuneRest) * sgbTuneSlot
	buf := make([]int16, 803*2)
	n, loud := 0, 0
	for s.on {
		for i := range buf {
			buf[i] = 9000 // the game
		}
		s.play(buf)
		for i := 0; i < len(buf); i += 2 {
			if buf[i] != buf[i+1] {
				t.Fatal("both sides alike")
			}
			loud = max(loud, int(math.Abs(float64(buf[i]))))
			if n >= 53*sgbTuneSlot && n < end-sgbTuneFade && buf[i] != 0 {
				t.Fatalf("not silent at %d: %d", n, buf[i])
			}
			n++
		}
	}
	if n < end || n > end+803 || buf[len(buf)-1] != 9000 {
		t.Fatalf("%d samples, last %d: the game must sound again", n, buf[len(buf)-1])
	}
	if loud > 12000 {
		t.Fatalf("too loud: %d", loud)
	}
	for v := range sgbTuneNotes {
		for i, x := range sgbTuneNotes[v] {
			if x == 0 || x > 2047 {
				t.Fatalf("voice %d note %d: %d", v, i, x)
			}
		}
	}
}
