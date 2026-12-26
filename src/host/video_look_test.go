package main

import (
	"testing"
	"time"
)

func TestVideoLook(t *testing.T) {
	var v videoLooker
	now := time.Unix(100, 0)
	made := 0
	cp := func() videoCopy { made++; return videoCopy{flags: videoColor, data: []byte{byte(made)}} }
	ask := func() chan videoCopy {
		out := make(chan videoCopy, 1)
		go func() { out <- v.look(5 * time.Second) }()
		for v.want.Load() == nil {
			time.Sleep(time.Millisecond)
		}
		return out
	}

	// Nobody asks: nothing is copied.
	v.tick(now, "a.gb", cp)
	if made != 0 {
		t.Fatal("copied without a request")
	}
	// No game.
	a := ask()
	v.tick(now, "", cp)
	if c := <-a; c.code != videoNoGame || c.data != nil || made != 0 {
		t.Fatalf("no game: %+v", c)
	}
	// At most one copy in a frame.
	now = now.Add(time.Second)
	a = ask()
	v.tick(now, "a.gb", cp)
	first := <-a
	if first.code != 0 || first.flags != videoColor || len(first.data) != 1 {
		t.Fatalf("copy: %+v", first)
	}
	a = ask()
	v.tick(now.Add(videoGap-time.Millisecond), "a.gb", cp)
	if made != 1 {
		t.Fatal("two copies in one frame")
	}
	v.tick(now.Add(videoGap), "a.gb", cp)
	if c := <-a; c.game != first.game || made != 2 {
		t.Fatalf("same game: %+v", c)
	}
	// Another game is opened while the tool waits: the number tells.
	now = now.Add(time.Second)
	a = ask()
	v.tick(now, "b.gb", cp)
	if c := <-a; c.code != 0 || c.game == first.game {
		t.Fatalf("game changed: %+v", c)
	}
}

func TestVideoLookGivesUp(t *testing.T) {
	var v videoLooker
	if c := v.look(5 * time.Millisecond); c.code != videoTimeout {
		t.Fatalf("got %+v", c)
	}
	// The request is gone: a later round does not copy.
	v.tick(time.Unix(200, 0), "a.gb", func() videoCopy { t.Error("copied too late"); return videoCopy{} })
}

func TestVideoSizes(t *testing.T) {
	// ToolVideo: head + VRAM + OAM + 2 palettes + 8 registers + 4.
	if videoSize != 16+0x4000+0xA0+64+64+8+4 {
		t.Fatal(videoSize)
	}
}
