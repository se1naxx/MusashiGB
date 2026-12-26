//go:build windows

package main

import (
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// videoTick runs in every round of the main loop, after lightTick.
func videoTick() {
	videos.tick(time.Now(), app.core != nil, videoNow)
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
		if out == 0 {
			return toolCode(videoParam)
		}
		room := *(*uint32)(unsafe.Pointer(out))
		if room < videoSizeV1 {
			return toolCode(videoParam)
		}
		c := videos.look(videoWait)
		if c.code != 0 {
			return toolCode(c.code)
		}
		c.put(unsafe.Slice((*byte)(unsafe.Pointer(out)), min(room, videoSize)))
		return 0
	})
})
