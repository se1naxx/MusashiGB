package main

import (
	"bytes"
	"encoding/binary"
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
	v.tick(now, true, cp)
	if made != 0 {
		t.Fatal("copied without a request")
	}
	// No game.
	a := ask()
	v.tick(now, false, cp)
	if c := <-a; c.code != videoNoGame || c.data != nil || made != 0 {
		t.Fatalf("no game: %+v", c)
	}
	// At most one copy in a frame.
	now = now.Add(time.Second)
	a = ask()
	v.tick(now, true, cp)
	first := <-a
	if first.code != 0 || first.flags != videoColor || len(first.data) != 1 {
		t.Fatalf("copy: %+v", first)
	}
	a = ask()
	v.tick(now.Add(videoGap-time.Millisecond), true, cp)
	if made != 1 {
		t.Fatal("two copies in one frame")
	}
	v.tick(now.Add(videoGap), true, cp)
	if c := <-a; c.game != first.game || made != 2 {
		t.Fatalf("same game: %+v", c)
	}
	// A ROM or a state is loaded, or a reset, while the tool waits: the number tells.
	now = now.Add(time.Second)
	a = ask()
	v.game.Add(1)
	v.tick(now, true, cp)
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
	v.tick(time.Unix(200, 0), true, func() videoCopy { t.Error("copied too late"); return videoCopy{} })
}

func TestVideoSizes(t *testing.T) {
	// ToolVideo: head + VRAM + OAM + 2 palettes + 8 registers + 4.
	if videoSize != 16+0x4000+0xA0+64+64+8+4 {
		t.Fatal(videoSize)
	}
}

func TestVideoPut(t *testing.T) {
	if videoSizeV1 > videoSize {
		t.Fatal("ToolVideo got shorter")
	}
	// A later host has more to give than an old tool has room for.
	c := videoCopy{flags: 5, game: 7, data: bytes.Repeat([]byte{0xAA}, videoCoreSize+8)}
	mem := bytes.Repeat([]byte{0xEE}, videoSizeV1+32)
	c.put(mem[:videoSizeV1])
	if n := binary.LittleEndian.Uint32(mem); n != videoSizeV1 {
		t.Fatalf("size %d", n)
	}
	if mem[4] != 5 || mem[8] != 7 || mem[videoHead] != 0xAA || mem[videoSizeV1-1] != 0xAA {
		t.Fatal("not written")
	}
	if mem[videoSizeV1] != 0xEE {
		t.Fatal("written past the tool's size")
	}
	// A later tool on this host: the size tells what was written.
	c.data = c.data[:videoCoreSize]
	big := bytes.Repeat([]byte{0xEE}, videoSize+32)
	c.put(big)
	if n := binary.LittleEndian.Uint32(big); n != videoSize || big[videoSize] != 0xEE {
		t.Fatalf("size %d", n)
	}
}
