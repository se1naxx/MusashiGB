package main

import (
	"testing"
)

// tapeGame records when the light was on. A real core stops a few
// cycles late.
type tapeGame struct {
	t     int64
	on    bool
	since int64
	seen  []tapeSpan
}

func (g *tapeGame) light(on bool) {
	if on && !g.on {
		g.since = g.t
		if n := len(g.seen); n > 0 && g.seen[n-1].to == g.t { // it only went over the end of a frame
			g.since, g.seen = g.seen[n-1].from, g.seen[:n-1]
		}
	}
	if !on && g.on && g.t > g.since {
		g.seen = append(g.seen, tapeSpan{g.since, g.t})
	}
	g.on = on
}
func (g *tapeGame) run(max int) int { g.t += int64(max) + 8; return max + 8 }
func (g *tapeGame) frames(p *remoteTape, n int) {
	for i := 0; i < n; i++ {
		if !p.frame(g.light, g.run) {
			g.t += lightFrameT
		}
	}
}

func near(a, b int64) bool { d := a - b; return d < 400 && d > -400 } // 0.1 ms

func TestTapeKeepsTheSpacing(t *testing.T) {
	p, g := &remoteTape{}, &tapeGame{}
	g.frames(p, 10)
	at := uint32(0xFFFF0000) // the tool's clock wraps on the way
	var want []burst
	for i := 0; i < 12; i++ { // a held button: 9 ms, then 0.56 ms, every 108 ms
		for _, b := range []burst{{at, 9000}, {at + 11250, 560}} {
			want = append(want, b)
			p.put([]burst{b})
		}
		at += 108000
		g.frames(p, []int{6, 7, 6}[i%3])
	}
	g.frames(p, 40)
	if len(g.seen) != len(want) || p.resync != 0 {
		t.Fatalf("%d lights, want %d (%d late)", len(g.seen), len(want), p.resync)
	}
	for i, s := range g.seen {
		if !near(s.to-s.from, usToT(int64(want[i].length))) ||
			!near(s.from-g.seen[0].from, usToT(int64(want[i].at-want[0].at))) {
			t.Fatalf("light %d: %+v, want %+v", i, s, want[i])
		}
	}
	if d := g.seen[0].from - 10*lightFrameT; !near(d, usToT(tapeDelay.Microseconds())) {
		t.Fatalf("the first light came after %d T", d)
	}
}

func TestTapeCode(t *testing.T) {
	for _, c := range []struct {
		name       string
		ready      int32
		cart, step bool
		want       int32
	}{
		{"color", 0, false, true, 0},
		{"color, infrared in the cartridge too", 0, true, true, 0},
		{"no color, infrared in the cartridge", lightNoIR, true, true, 0},
		{"no color, none in the cartridge", lightNoIR, false, true, lightNoIR},
		{"a core that cannot play", 0, true, false, lightNoIR},
		{"the same, no color", lightNoIR, true, false, lightNoIR},
		{"no game", lightNoGame, false, false, lightNoGame},
		{"busy", lightBusy, true, true, lightBusy},
	} {
		if got := tapeCode(c.ready, c.cart, c.step); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}

func TestTapeTake(t *testing.T) {
	p, b := &remoteTape{}, []burst{{0, 9000}}
	for _, code := range []int32{lightNoIR, lightNoGame, lightBusy} {
		p.code.Store(code)
		if c := p.take(b); c != code || len(p.in) != 0 {
			t.Fatalf("%d: %d, %d kept", code, c, len(p.in))
		}
	}
	p.code.Store(0)
	if c := p.take(b); c != 0 || len(p.in) != 1 {
		t.Fatalf("ready: %d, %d kept", c, len(p.in))
	}
	for i := 0; i < tapeKeep; i++ { // the oldest goes first
		p.take([]burst{{uint32(i + 1), 1}})
	}
	if len(p.in) != tapeKeep || p.in[0].at != 1 {
		t.Fatalf("%d kept, the first at %d", len(p.in), p.in[0].at)
	}
}

func TestTapeLateRestAndClear(t *testing.T) {
	p, g := &remoteTape{}, &tapeGame{}
	p.put([]burst{{1000, 9000}})
	g.frames(p, 60)
	p.put([]burst{{109000, 9000}}) // a second late: start over, do not drop it
	g.frames(p, 60)
	if len(g.seen) != 2 || p.resync != 1 {
		t.Fatalf("%d lights, %d late", len(g.seen), p.resync)
	}
	p.put([]burst{{9000000, 9000}}) // pressed again much later
	g.frames(p, 60)
	p.put([]burst{{500, 9000}}) // the tool started over
	g.frames(p, 60)
	if len(g.seen) != 4 || p.resync != 1 {
		t.Fatalf("%d lights, %d late", len(g.seen), p.resync)
	}
	p.put([]burst{{600000, 900000}})
	g.frames(p, 20)
	p.clear()
	g.frames(p, 2)
	if g.on {
		t.Fatal("lit after clear")
	}
	n := g.t
	g.frames(p, 60)
	if len(g.seen) != 5 || g.seen[4].to > n {
		t.Fatalf("a cleared light came back: %+v", g.seen)
	}
}
