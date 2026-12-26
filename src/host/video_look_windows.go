//go:build windows

package main

import (
	"encoding/binary"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// videoTick runs in every round of the main loop, after lightTick.
func videoTick() {
	rom := ""
	if app.core != nil {
		rom = app.romPath
	}
	videos.tick(time.Now(), rom, videoNow)
}

// videoNow copies the material of the game in this window (1P).
func videoNow() videoCopy {
	if !app.core.Has("emu_video_copy") {
		return videoCopy{code: videoOldCore}
	}
	b := make([]byte, videoCoreSize)
	if int32(app.core.Call("emu_video_copy", uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))) != videoCoreSize {
		return videoCopy{code: videoOldCore}
	}
	c := videoCopy{data: b}
	color := &b[videoCoreSize-4]
	if *color != 0 {
		c.flags |= videoColor
	}
	*color = 0 // it is a flag for the tool, not a register
	if app.paused {
		c.flags |= videoStopped
	}
	if app.p2 != nil {
		c.flags |= videoLink
	}
	return c
}

// toolLookVideo is ToolHost.look_video. The tool's memory is written
// only when the answer is TOOL_OK, and never past its structSize.
var toolLookVideo = sync.OnceValue(func() uintptr {
	return syscall.NewCallback(func(out uintptr) uintptr {
		if out == 0 || *(*uint32)(unsafe.Pointer(out)) < videoSize {
			return toolCode(videoParam)
		}
		c := videos.look(videoWait)
		if c.code != 0 {
			return toolCode(c.code)
		}
		to := unsafe.Slice((*byte)(unsafe.Pointer(out)), videoSize)
		for i, x := range [4]uint32{videoSize, c.flags, c.game, 0} {
			binary.LittleEndian.PutUint32(to[i*4:], x)
		}
		copy(to[videoHead:], c.data)
		return 0
	})
})
