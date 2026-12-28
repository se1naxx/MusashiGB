//go:build windows

package main

import (
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

type toolSys struct {
	openProc  *syscall.Proc
	closeProc *syscall.Proc // optional tool_request_close; nil when the DLL has none
	wakeProc  *syscall.Proc // optional tool_wants_open, only for a tool that toolMayWake
	host      *toolHostC    // heap memory the DLL sees while its window is open
	port      []byte        // NUL-terminated dumperPort behind host

	videoWatch, videoNext uintptr // callbacks, made once (videoCallbacks)
	turboSet, turboState  uintptr // likewise (turboCallbacks)
	earSet, earState      uintptr // likewise (earCallbacks)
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
// structSize(4) + language(4) + window(8) + dumperPort(8) +
// send_kiss_mail_letter(8) + take_kiss_mail_letter(8) + talk_light(8) +
// cancel_light(8) + list_games(8) + remote_light(8) +
// remote_bursts(8) + video_watch(8) + video_next(8) + set_turbo(8) +
// turbo_state(8) + set_ear_guard(8) + ear_guard_state(8) = 128 bytes.
type toolHostC struct {
	structSize uint32
	language   uint32
	window     uintptr
	dumperPort uintptr
	sendLetter uintptr
	takeLetter uintptr
	talkLight  uintptr
	stopLight  uintptr
	listGames  uintptr
	remote     uintptr
	bursts     uintptr
	videoWatch uintptr
	videoNext  uintptr
	setTurbo   uintptr
	turboState uintptr
	setEar     uintptr
	earState   uintptr
}

// toolCode is an int32 answer in a C return register.
func toolCode(c int32) uintptr { return uintptr(uint32(c)) }

// toolSendLetter is ToolHost.send_kiss_mail_letter. It runs on the
// tool's thread; one callback serves all tools.
var toolSendLetter = sync.OnceValue(func() uintptr {
	return syscall.NewCallback(func(letter, size uintptr) uintptr {
		if letter == 0 || uint32(size) != irLetterSize {
			return toolCode(letterFormat)
		}
		data := unsafe.Slice((*byte)(unsafe.Pointer(letter)), irLetterSize)
		return toolCode(letters.send(data, letterWait))
	})
})

// toolTakeLetter is ToolHost.take_kiss_mail_letter. The tool's buffer is
// written only when the answer is letterOK.
var toolTakeLetter = sync.OnceValue(func() uintptr {
	return syscall.NewCallback(func(letter, size uintptr) uintptr {
		if letter == 0 || uint32(size) != irLetterSize {
			return toolCode(letterFormat)
		}
		data, code := letters.take(letterWait)
		if code == letterOK {
			copy(unsafe.Slice((*byte)(unsafe.Pointer(letter)), irLetterSize), data)
		}
		return toolCode(code)
	})
})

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
	t := &toolPlugin{
		name:    filepath.Base(path),
		path:    path,
		nameJa:  toolText(cstr(info.nameJa), toolNameMax),
		nameEn:  toolText(cstr(info.nameEn), toolNameMax),
		version: toolText(cstr(info.version), toolVersionMax),
		menuJa:  toolText(cstr(info.menuJa), toolMenuMax),
		menuEn:  toolText(cstr(info.menuEn), toolMenuMax),
		toolSys: toolSys{openProc: procs[2]},
	}
	if p, err := dll.FindProc("tool_request_close"); err == nil {
		t.closeProc = p
	}
	if p, err := dll.FindProc("tool_wants_open"); err == nil && toolMayWake(t.name) {
		t.wakeProc = p
	}
	return t, nil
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
		sendLetter: toolSendLetter(),
		takeLetter: toolTakeLetter(),
		talkLight:  toolTalkLight(),
		stopLight:  toolCancelLight(),
		listGames:  toolListGames(),
		remote:     toolRemoteLight(),
		bursts:     toolRemoteBursts(),
	}
	t.host.videoWatch, t.host.videoNext = t.videoCallbacks()
	t.host.setTurbo, t.host.turboState = t.turboCallbacks()
	t.host.setEar, t.host.earState = t.earCallbacks()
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
		lights.cancel() // a window that is gone must not hold the game
		remote.off()
		tape.clear()
		turbo.stop(t)
		ears.stop(t)
		videos.stop(t) // and nothing of the picture stays behind
		logf("tool: %s closed (%d)", t.name, int32(r))
	}()
}

// toolWake opens the tools that were on when MusashiGB was closed, once,
// after the window is up. The same way in as the menu.
func toolWake() {
	for _, t := range app.tools {
		if t.wakeProc == nil {
			continue
		}
		if r, _, _ := t.wakeProc.Call(); int32(r) == 1 {
			logf("tool: %s asked to be opened at startup", t.name)
			toolOpenWindow(t)
		}
	}
}

// toolCloseWait is how long the host waits at exit for tools to clean
// up. A tool that is still busy after it ends with the process, and
// Windows releases its port.
const toolCloseWait = time.Second

// toolCloseAll asks every open tool to close its window (optional
// tool_request_close) and waits until they are done or the time is up.
func toolCloseAll() {
	var open []*toolPlugin
	for _, t := range app.tools {
		if t.closeProc != nil && atomic.LoadInt32(&t.open) == 1 {
			t.closeProc.Call()
			open = append(open, t)
		}
	}
	end := time.Now().Add(toolCloseWait)
	for _, t := range open {
		for atomic.LoadInt32(&t.open) == 1 && time.Now().Before(end) {
			time.Sleep(10 * time.Millisecond)
		}
	}
}
