package main

import (
	"math"
	"testing"
)

func TestTurboRate(t *testing.T) {
	for rate := 1; rate <= turboMax; rate++ {
		const n = 60000
		presses, run, shortest := 0, 0, n
		was := false
		for i := 0; i < n; i++ {
			down := turboDown(i, rate)
			if i == 0 && !down {
				t.Fatalf("rate %d: the first frame is up", rate)
			}
			if down && !was {
				presses++
			}
			if down != was && i > 0 {
				shortest = min(shortest, run)
				run = 0
			}
			run++
			was = down
		}
		if got := float64(presses) / (n / gameFPS); math.Abs(got-float64(rate)) > 0.01 {
			t.Errorf("rate %d: %.3f a second", rate, got)
		}
		if shortest < 1 {
			t.Errorf("rate %d: a press of %d frames", rate, shortest)
		}
	}
}

func TestTurboFrame(t *testing.T) {
	var f turboFire
	x, y := &toolPlugin{name: "tool_x.dll"}, &toolPlugin{name: "tool_y.dll"}
	if f.frame(btnA|btnUp) != btnA|btnUp {
		t.Fatal("off, but the keys changed")
	}
	if f.set(x, turboA, 10) != 0 {
		t.Fatal("refused")
	}
	for i := 0; i < 100; i++ {
		if f.frame(btnStart) != btnStart || f.state(x) != 0 {
			t.Fatal("a button was pressed that the player does not hold")
		}
	}
	up := 0
	for i := 0; i < 60; i++ {
		k := f.frame(btnA | btnB | btnRight | 0xFF00)
		if k|btnA != btnA|btnB|btnRight|0xFF00 {
			t.Fatalf("another key changed: %X", k)
		}
		if i == 0 && k&btnA == 0 {
			t.Fatal("the first frame is up")
		}
		if k&btnA == 0 {
			up++
		}
		if f.state(x) != turboA || f.state(y) != 0 {
			t.Fatal("state")
		}
	}
	if up < 25 || up > 35 {
		t.Fatalf("up in %d of 60 frames", up)
	}
	f.frame(0)
	if f.frame(btnA) != btnA {
		t.Fatal("a new press does not start down")
	}
}

func TestTurboLimits(t *testing.T) {
	var f turboFire
	x, y := &toolPlugin{name: "tool_x.dll"}, &toolPlugin{name: "tool_y.dll"}
	for _, c := range []struct{ b, r uint32 }{{turboA, 0}, {turboA, 17}, {turboA, 1 << 31}, {4, 10}, {turboA | 8, 10}} {
		if f.set(x, c.b, c.r) != turboParam || f.user() != nil {
			t.Errorf("%d at %d was taken", c.b, c.r)
		}
	}
	if f.set(x, turboA|turboB, 16) != 0 || f.set(y, turboA, 5) != turboOwned {
		t.Fatal("owner")
	}
	if f.beginLink() {
		t.Fatal("link play started with rapid fire on")
	}
	if f.set(y, 0, 0) != 0 || f.user() != x {
		t.Fatal("another tool turned it off")
	}
	f.stop(x)
	if f.user() != nil || !f.beginLink() {
		t.Fatal("still on after the window closed")
	}
	if f.set(x, turboA, 10) != turboBusy || f.state(x) != turboBusy || f.set(x, 0, 99) != 0 {
		t.Fatal("link play")
	}
	f.endLink()
	if f.frame(btnA); f.state(x) != 0 {
		t.Fatal("the refused setting was kept")
	}
}
