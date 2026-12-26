//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

// videoBuf is where the core writes. Main thread only.
var videoBuf [videoCoreSize]byte

// videoFrame records the game in this window (1P). It is called on the
// main thread right after every frame the core has run.
func videoFrame() { videoRecord(false) }

// videoTick runs in every round of the main loop: while the game is
// stopped, it records only a change (a step of the debugger).
func videoTick() {
	if !videos.on.Load() {
		return
	}
	if app.core == nil {
		videos.none(videoNoGame)
	} else if app.paused {
		videoRecord(true)
	}
}

func videoRecord(onlyNew bool) {
	if !videos.on.Load() || app.core == nil {
		return
	}
	if !app.core.Has("emu_video_copy") ||
		int32(app.core.Call("emu_video_copy", uintptr(unsafe.Pointer(&videoBuf[0])), videoCoreSize)) != videoCoreSize {
		videos.none(videoOldCore)
		return
	}
	var flags uint32
	color := &videoBuf[videoCoreSize-4]
	if *color != 0 {
		flags |= videoColor
	}
	*color = 0 // it is a flag for the tool, not a register
	if app.paused {
		flags |= videoStopped
	}
	if app.p2 != nil {
		flags |= videoLink
	}
	videos.frame(videoBuf[:], flags, onlyNew)
}

// videoCallbacks makes ToolHost.video_watch and video_next for one
// tool, once: its own pair, so that a record belongs to that tool.
func (t *toolPlugin) videoCallbacks() (watch, next uintptr) {
	if t.videoWatch == 0 {
		t.videoWatch = syscall.NewCallback(func(on uintptr) uintptr {
			if uint32(on) == 0 {
				videos.stop(t)
				return 0
			}
			return toolCode(videos.start(t))
		})
		// The tool's memory is written only when the answer is TOOL_OK,
		// and never past its structSize.
		t.videoNext = syscall.NewCallback(func(out uintptr) uintptr {
			if out == 0 {
				return toolCode(videoParam)
			}
			room := *(*uint32)(unsafe.Pointer(out))
			if room < videoSizeV1 {
				return toolCode(videoParam)
			}
			return toolCode(videos.next(t, unsafe.Slice((*byte)(unsafe.Pointer(out)), min(room, videoSize))))
		})
	}
	return t.videoWatch, t.videoNext
}
