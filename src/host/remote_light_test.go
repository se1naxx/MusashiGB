package main

import (
	"testing"
	"time"
)

func TestRemoteLight(t *testing.T) {
	r := &remoteLight{}
	r.code.Store(lightNoGame)
	at := func(ms int) time.Time { return time.UnixMilli(int64(1000000 + ms)) }
	light, calls := false, 0
	set := func(on bool) { light = on; calls++ }

	if c := r.shine(300, at(0)); c != lightNoGame {
		t.Fatalf("before a game: %d", c)
	}
	r.tick(0, at(0), set)
	if calls != 0 {
		t.Fatal("the core was called with nothing to say")
	}
	for _, ms := range []uint32{0, remoteMax + 1} {
		if c := r.shine(ms, at(0)); c != lightFormat {
			t.Fatalf("%d ms: %d", ms, c)
		}
	}

	// On, stretched by the next call, then off.
	for _, s := range []struct {
		ms, shine int
		want      bool
	}{{0, 300, true}, {290, 0, true}, {291, 300, true}, {590, 0, true}, {592, 0, false}, {600, 0, false}} {
		if s.shine > 0 {
			if c := r.shine(uint32(s.shine), at(s.ms)); c != 0 {
				t.Fatalf("shine at %d: %d", s.ms, c)
			}
		}
		if r.tick(0, at(s.ms), set); light != s.want {
			t.Fatalf("at %d ms: %v", s.ms, light)
		}
	}
	if n := calls; true {
		if r.tick(0, at(700), set); calls != n {
			t.Fatal("the core is called while dark")
		}
	}

	// The key and the tool: one ends, the other still shines.
	r.key = true
	r.shine(100, at(1000))
	r.tick(0, at(1000), set)
	r.key = false
	if r.tick(0, at(1050), set); !light {
		t.Fatal("letting go of the key put out the tool's light")
	}
	if r.tick(0, at(1100), set); light {
		t.Fatal("still lit")
	}

	// Busy, or the window closed: dark at once, and it does not come back.
	r.shine(1000, at(2000))
	r.tick(0, at(2000), set)
	if r.tick(lightBusy, at(2001), set); light {
		t.Fatal("lit while busy")
	}
	if c := r.shine(300, at(2002)); c != lightBusy {
		t.Fatalf("busy: %d", c)
	}
	if r.tick(0, at(2003), set); light {
		t.Fatal("an old light came back")
	}
	r.shine(1000, at(3000))
	r.tick(0, at(3000), set)
	r.off()
	if r.tick(0, at(3001), set); light {
		t.Fatal("lit after off")
	}
}
