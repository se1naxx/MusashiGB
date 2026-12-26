package main

import (
	"sync"
	"sync/atomic"
	"time"
)

// A tool looks at what the picture is made of (ToolHost.look_video):
// tiles, maps, sprites, colors and the screen registers. It is a copy,
// and there is no address in the request, so nothing else of the game
// can be asked for.
//
// The tool calls look on its own thread. The main thread makes the copy
// between two frames, or at once while the game is stopped.

const (
	videoParam   = -1
	videoNoGame  = -2
	videoOldCore = -3
	videoTimeout = -7

	videoColor   = 1
	videoStopped = 2
	videoLink    = 4

	videoCoreSize = 0x412C // EMU_VIDEO_SIZE (sdk/emu_plugin.h)
	videoHead     = 16     // structSize, flags, game, reserved
	videoSize     = videoHead + videoCoreSize

	videoWait = 250 * time.Millisecond
	videoGap  = 15 * time.Millisecond // at most one copy in a frame
)

type videoCopy struct {
	flags, game uint32
	data        []byte // videoCoreSize bytes
	code        int32  // 0 or video*
}

type videoReq struct {
	done chan videoCopy // room for one: the main thread never waits
}

type videoLooker struct {
	one  sync.Mutex // one tool at a time
	want atomic.Pointer[videoReq]

	// main thread only
	last time.Time
	rom  string
	game uint32
}

var videos videoLooker

// look asks the main thread for a copy and waits for it.
func (v *videoLooker) look(wait time.Duration) videoCopy {
	v.one.Lock()
	defer v.one.Unlock()
	r := &videoReq{done: make(chan videoCopy, 1)}
	v.want.Store(r)
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case c := <-r.done:
		return c
	case <-t.C:
	}
	if v.want.CompareAndSwap(r, nil) {
		return videoCopy{code: videoTimeout}
	}
	return <-r.done // the main thread has it in hand
}

// tick runs on the main thread in every round. rom is "" with no game.
func (v *videoLooker) tick(now time.Time, rom string, copyNow func() videoCopy) {
	if rom != v.rom {
		v.rom = rom
		v.game++
	}
	if v.want.Load() == nil || now.Sub(v.last) < videoGap {
		return
	}
	r := v.want.Swap(nil)
	if r == nil {
		return // it gave up just now
	}
	v.last = now
	c := videoCopy{code: videoNoGame}
	if rom != "" {
		c = copyNow()
		c.game = v.game
	}
	r.done <- c
}
