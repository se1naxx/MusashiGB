//go:build windows

package main

import (
	"path/filepath"
	"runtime"
	"sync/atomic"
	"syscall"
	"unsafe"
)

type toolSys struct {
	openProc *syscall.Proc
	host     *toolHostC // heap memory the DLL sees while its window is open
	port     []byte     // NUL-terminated dumperPort behind host
}

// toolInfoC is the C ToolInfo layout (sdk/tool_plugin.h):
// apiVersion(4) + structSize(4) + five strings (8 each) = 48 bytes.
type toolInfoC struct {
	apiVersion uint32
	structSize uint32
	nameJa     uintptr
	nameEn     uintptr
	version    uintptr
	menuJa     uintptr
	menuEn     uintptr
}

// toolHostC is the C ToolHost layout (sdk/tool_plugin.h):
// structSize(4) + language(4) + window(8) + dumperPort(8) = 24 bytes.
type toolHostC struct {
	structSize uint32
	language   uint32
	window     uintptr
	dumperPort uintptr
}

func loadToolPlugins(dir string) ([]*toolPlugin, []string) {
	return loadPluginDLLs(dir, "tool_", loadToolPluginDLL)
}

// loadToolPluginDLL opens one tool DLL and reads its version and
// info. Nothing is opened yet: tool_open is called from the menu.
func loadToolPluginDLL(path string) (*toolPlugin, error) {
	dll, procs, err := openPluginDLL(path, "tool_api_version", "tool_info", "tool_open")
	if err != nil {
		return nil, err
	}
	fail := func(format string, args ...interface{}) (*toolPlugin, error) {
		return pluginFail[toolPlugin](dll, format, args...)
	}
	ver, _, _ := procs[0].Call()
	if uint32(ver) != toolAPIVersion {
		return fail("API v%d (host is v%d)", uint32(ver), toolAPIVersion)
	}
	ptr, _, _ := procs[1].Call()
	if ptr == 0 {
		return fail("tool_info() returned NULL")
	}
	info := (*toolInfoC)(unsafe.Pointer(ptr))
	if uintptr(info.structSize) < unsafe.Sizeof(toolInfoC{}) {
		return fail("ToolInfo too short (%d bytes)", info.structSize)
	}
	return &toolPlugin{
		name:    filepath.Base(path),
		path:    path,
		nameJa:  cstr(info.nameJa),
		nameEn:  cstr(info.nameEn),
		version: cstr(info.version),
		menuJa:  cstr(info.menuJa),
		menuEn:  cstr(info.menuEn),
		toolSys: toolSys{openProc: procs[2]},
	}, nil
}

// toolOpenWindow opens the tool on its own OS thread (one window at a
// time for each tool). tool_open does not return until the window
// closes, so the game and the host window keep running.
func toolOpenWindow(t *toolPlugin) {
	if t == nil || !atomic.CompareAndSwapInt32(&t.open, 0, 1) {
		return
	}
	// The dumper's port goes to the tool so that it never opens it
	// (sdk/tool_plugin.h). Refreshed on every open, like the language.
	t.port = append([]byte(app.cfg.DumpPort), 0)
	t.host = &toolHostC{
		window:     app.hwnd,
		dumperPort: uintptr(unsafe.Pointer(&t.port[0])),
	}
	t.host.structSize = uint32(unsafe.Sizeof(*t.host))
	if app.cfg.Lang == 1 {
		t.host.language = 1
	}
	go func() {
		defer atomic.StoreInt32(&t.open, 0)
		defer logPanic("tool window")
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		logf("tool: %s opened (%s)", t.name, t.version)
		r, _, _ := t.openProc.Call(uintptr(unsafe.Pointer(t.host)))
		logf("tool: %s closed (%d)", t.name, int32(r))
	}()
}
