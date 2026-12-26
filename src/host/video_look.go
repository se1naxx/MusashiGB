package main

import (
	"encoding/binary"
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

	videoCoreSize = 0x412C                    // EMU_VIDEO_SIZE (sdk/emu_plugin.h)
	videoHead     = 16                        // structSize, flags, game, reserved
	videoSize     = videoHead + videoCoreSize // ToolVideo now
	videoSizeV1   = 0x413C                    // the first ToolVideo: a tool always has room for this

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
	game atomic.Uint32 // goes up when a ROM or a state is loaded, and on a reset (Plugin.Call)

	last time.Time // main thread only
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

// tick runs on the main thread in every round.
func (v *videoLooker) tick(now time.Time, running bool, copyNow func() videoCopy) {
	if v.want.Load() == nil || now.Sub(v.last) < videoGap {
		return
	}
	r := v.want.Swap(nil)
	if r == nil {
		return // it gave up just now
	}
	v.last = now
	c := videoCopy{code: videoNoGame}
	if running {
		c = copyNow()
		c.game = v.game.Load()
	}
	r.done <- c
}

// put writes the copy into the tool's ToolVideo, as much as the tool
// has room for: a tool built with a shorter ToolVideo keeps working.
func (c *videoCopy) put(to []byte) {
	n := min(len(to), videoHead+len(c.data))
	for i, x := range [4]uint32{uint32(n), c.flags, c.game, 0} {
		binary.LittleEndian.PutUint32(to[i*4:], x)
	}
	copy(to[videoHead:n], c.data)
}
