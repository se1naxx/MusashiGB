//go:build windows

package main

import (
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

// lightOut is where the core stores the game's light. A package
// variable: its address stays valid during the call.
var lightOut int32

var lightRunNames = map[int][2]string{
	lightCart: {"emu_ir_run", "emu_ir_in"},
	lightCGB:  {"emu_cgb_ir_run", "emu_cgb_ir_in"},
}

// lightReady tells whether the running game can use the port now.
func lightReady(p *Plugin, port int) int32 {
	if p == nil {
		return lightNoGame
	}
	// The mobile adapter owns the serial port and the frame run
	// while attached; a light talk accepted now would stall
	// instead of answering, so say busy (レコ review 2027-01-01).
	if app.p2 != nil || app.mobile != nil || app.paused {
		return lightBusy
	}
	for _, f := range []string{lightRunNames[port][0], lightRunNames[port][1], "emu_debug_read", "emu_state_save", "emu_state_load"} {
		if !p.Has(f) {
			return lightNoIR
		}
	}
	switch port {
	case lightCart:
		if t := byte(p.Call("emu_debug_read", 0x147)); t != 0xFE && t != 0xFF {
			return lightNoIR
		}
	case lightCGB:
		// The console port exists only in color mode.
		if !p.Has("emu_is_color") || p.Call("emu_is_color") == 0 {
			return lightNoIR
		}
	}
	return 0
}

// lightGame is the game in this window. Main thread only.
var lightGame = &lightCore{
	ready: func(port int) int32 { return lightReady(app.core, port) },
	run: func(port, maxT, light int) (int, int) {
		el := app.core.Call(lightRunNames[port][0], uintptr(maxT), uintptr(light), uintptr(unsafe.Pointer(&lightOut)))
		return int(int32(el)), int(lightOut)
	},
	free: func(port int) {
		if app.core == nil || !app.core.Has(lightRunNames[port][1]) {
			return
		}
		dark := 0
		if port == lightCGB {
			dark = -1 // back to the emu_set_ir blink
		}
		app.core.Call(lightRunNames[port][1], uintptr(dark))
	},
	save: func() []byte {
		if app.core == nil {
			return nil
		}
		b, _ := coreStateBytes(app.core)
		return b
	},
	load: func(b []byte) {
		app.core.Call("emu_state_load", uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	},
	letgo:  func() { app.core.Call("emu_set_input", 0) },
	backup: func() (string, error) { return coreSaveBackup(app.core, savePath(), "light", time.Now()) },
	quiet:  func() { letterDropAudio(app.core) },
	pause: func(on bool) {
		setPaused(on)
		if on {
			draw() // the line that says what it waits for
		}
	},
	paused: func() bool { return app.core != nil && app.paused },
	log:    logf,
}

// lightTick runs in every round of the main loop.
func lightTick() {
	if app.core == nil {
		games.setRunning("")
	} else {
		games.setRunning(app.romPath)
	}
	lights.tick(lightGame, time.Now())
}

// remoteBusy: another game or a talk needs the light, the mobile
// adapter owns the frame run, or time stands still.
func remoteBusy() bool {
	return app.p2 != nil || app.mobile != nil || app.paused || atomic.LoadInt32(lights.busy) != 0
}

// remoteReady tells whether the running game can take the light of a
// remote. It needs less from the core than a talk does (lightReady).
func remoteReady(p *Plugin) int32 {
	switch {
	case p == nil:
		return lightNoGame
	case !p.Has("emu_set_ir") || !p.Has("emu_is_color") || p.Call("emu_is_color") == 0:
		return lightNoIR
	case remoteBusy():
		return lightBusy
	}
	return 0
}

// cartHasIR: the cartridge has its own infrared port (HuC1, HuC3).
func cartHasIR(p *Plugin) bool {
	if p == nil || !p.Has("emu_ir_in") || !p.Has("emu_debug_read") {
		return false
	}
	t := byte(p.Call("emu_debug_read", 0x147))
	return t == 0xFE || t == 0xFF
}

// tapeStep names the export that runs a part of a frame. Both advance the
// whole machine; they differ in whose light ends the run early.
func tapeStep(p *Plugin) string {
	for _, f := range []string{"emu_cgb_ir_run", "emu_ir_run"} {
		if p != nil && p.Has(f) {
			return f
		}
	}
	return ""
}

// remoteTick runs right after lightTick.
func remoteTick() {
	if app.romPath != remoteROM { // the light belongs to the game it was meant for
		remoteROM = app.romPath
		remote.off()
		tape.clear()
	}
	ready, cart := remoteReady(app.core), cartHasIR(app.core)
	code := tapeCode(ready, cart, tapeStep(app.core) != "")
	if code == 0 && remoteBusy() {
		code = lightBusy
	}
	tape.code.Store(code)
	held := remote.tick(ready, time.Now(), setIR)
	if code != 0 || held && remote.lit {
		tape.clear() // the held light covers it, or the game cannot take it now
	}
	if cart && !remoteBusy() {
		setCartIR(false) // the tape lights it for a part of a frame, never longer
	}
}

// setCartIR shows the light to the cartridge's port.
func setCartIR(on bool) {
	v := uintptr(0)
	if on {
		v = 1
	}
	app.core.Call("emu_ir_in", v)
}

// tape plays the light of a real remote the way it was seen.
var tape remoteTape

// tapeFrame runs one frame in place of emu_run_frame when the tape has
// a light in it.
func tapeFrame(p *Plugin) bool {
	step := tapeStep(p)
	if remote.lit || step == "" || tape.code.Load() != 0 {
		return false
	}
	cart := cartHasIR(p)
	light := false
	return tape.frame(func(on bool) {
		light = on
		setIR(on)
		if cart {
			setCartIR(on)
		}
	}, func(maxT int) int {
		in := ^uintptr(0) // the console follows the emu_set_ir blink
		if step == "emu_ir_run" {
			in = 0
			if light {
				in = 1
			}
		}
		return int(int32(p.Call(step, uintptr(maxT), in, 0)))
	})
}

// burstC is ToolBurst in C (sdk/tool_plugin.h).
type burstC struct{ at, length uint32 }

// ToolHost.remote_bursts. It runs on a thread of the tool and does not wait.
var toolRemoteBursts = sync.OnceValue(func() uintptr {
	return syscall.NewCallback(func(list, count uintptr) uintptr {
		n := uint32(count)
		if list == 0 || n < 1 || n > burstsMax {
			return toolCode(lightFormat)
		}
		in := make([]burst, n)
		for i, b := range unsafe.Slice((*burstC)(unsafe.Pointer(list)), n) {
			if b.length < 1 || b.length > burstLong {
				return toolCode(lightFormat)
			}
			in[i] = burst{b.at, b.length}
		}
		return toolCode(tape.take(in))
	})
})

var remoteROM string // main thread only

// ToolHost.remote_light. It runs on a thread of the tool and does not wait.
var toolRemoteLight = sync.OnceValue(func() uintptr {
	return syscall.NewCallback(func(ms uintptr) uintptr {
		return toolCode(remote.shine(uint32(ms), time.Now()))
	})
})

// ToolTalk and ToolLight in C (sdk/tool_plugin.h).
type toolTalkC struct {
	structSize uint32
	port       uint32
	armMs      uint32
	talkMs     uint32
	holdMs     uint32
	resume     uint32
	talk       uintptr
	user       uintptr
}

type toolLightC struct {
	structSize uint32
	port       uint32
	header     gameHeader
	ctx        uintptr
	run        uintptr
}

type toolGameC struct {
	header  gameHeader
	running int32
}

// lightNow is the talk going on (main thread). The ctx a tool hands
// back is only compared, never used as a pointer.
var (
	lightNow    *lightLine
	lightNowCtx uintptr
	lightBlock  toolLightC // what the tool sees; valid during the call
)

var toolLightRun = sync.OnceValue(func() uintptr {
	return syscall.NewCallback(func(ctx, maxT, light, out uintptr) uintptr {
		if lightNow == nil || ctx != lightNowCtx {
			return toolCode(-1)
		}
		el, seen := lightNow.run(int(int32(maxT)), int(int32(light)))
		if out != 0 {
			*(*int32)(unsafe.Pointer(out)) = int32(seen)
		}
		return toolCode(int32(el))
	})
})

// toolTalkLight is ToolHost.talk_light. It runs on a thread of the tool;
// the talk function itself is called on the main thread.
var toolTalkLight = sync.OnceValue(func() uintptr {
	run := toolLightRun()
	return syscall.NewCallback(func(talk uintptr) uintptr {
		if talk == 0 {
			return toolCode(lightFormat)
		}
		t := *(*toolTalkC)(unsafe.Pointer(talk))
		if uintptr(t.structSize) < unsafe.Sizeof(t) || t.talk == 0 {
			return toolCode(lightFormat)
		}
		ms := func(v uint32) time.Duration { return time.Duration(v) * time.Millisecond }
		return toolCode(lights.ask(&lightReq{
			port:   int(t.port),
			resume: t.resume != 0,
			arm:    ms(t.armMs),
			limit:  ms(t.talkMs),
			hold:   ms(t.holdMs),
			talk: func(l *lightLine) int32 {
				lightNowCtx++
				lightNow = l
				defer func() { lightNow = nil }()
				b := &lightBlock
				*b = toolLightC{port: uint32(l.port), ctx: lightNowCtx, run: run}
				b.structSize = uint32(unsafe.Sizeof(*b))
				for i := range b.header {
					b.header[i] = byte(app.core.Call("emu_debug_read", uintptr(gameHeaderAt+i)))
				}
				r, _, _ := syscall.SyscallN(t.talk, t.user, uintptr(unsafe.Pointer(b)))
				return int32(r)
			},
		}, letterWait))
	})
})

var toolCancelLight = sync.OnceValue(func() uintptr {
	return syscall.NewCallback(func() uintptr {
		lights.cancel()
		tape.clear() // up to 0.2 s of light still waits there
		return 0
	})
})

var toolListGames = sync.OnceValue(func() uintptr {
	return syscall.NewCallback(func(out, max, more uintptr) uintptr {
		n := int(int32(max))
		if out == 0 || n <= 0 {
			return toolCode(lightFormat)
		}
		heads, first, reading := games.list(n, func() []string {
			var paths []string
			for _, e := range collectROMs() {
				if x := strings.ToLower(filepath.Ext(e.path)); x == ".gb" || x == ".gbc" {
					paths = append(paths, e.path)
				}
			}
			return paths
		})
		dst := unsafe.Slice((*toolGameC)(unsafe.Pointer(out)), n)
		for i, h := range heads {
			dst[i] = toolGameC{header: h}
			if i == 0 && first {
				dst[i].running = 1
			}
		}
		if more != 0 {
			var v int32
			if reading {
				v = 1
			}
			*(*int32)(unsafe.Pointer(more)) = v
		}
		return toolCode(int32(len(heads)))
	})
})
