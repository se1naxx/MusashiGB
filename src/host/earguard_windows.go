package main

import (
	"syscall"
	"unsafe"
)

// toolEarC is the C ToolEarGuard layout (sdk/tool_plugin.h).
type toolEarC struct {
	structSize          uint32
	before, after, down int32
}

// The two rates must be one and the same.
const _ = uint(audioRate-audioHz) + uint(audioHz-audioRate)

// earCallbacks makes ToolHost.set_ear_guard and ear_guard_state for one
// tool, once: its own pair, so that the setting belongs to that tool.
func (t *toolPlugin) earCallbacks() (set, state uintptr) {
	if t.earSet == 0 {
		t.earSet = syscall.NewCallback(func(on, line uintptr) uintptr {
			return toolCode(ears.set(t, uint32(on) != 0, int32(uint32(line))))
		})
		t.earState = syscall.NewCallback(func(out uintptr) uintptr {
			if out == 0 {
				return toolCode(earParam)
			}
			c := (*toolEarC)(unsafe.Pointer(out))
			if uintptr(c.structSize) < unsafe.Sizeof(*c) {
				return toolCode(earParam)
			}
			before, after, down, code := ears.state(t)
			if code == 0 {
				c.before, c.after, c.down = before, after, down
			}
			return toolCode(code)
		})
	}
	return t.earSet, t.earState
}
