//go:build windows

package main

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

// Filter plugins (filter API v1, 0.8.6) — Windows side
// (sdk/filter_plugin.h).
//
// The host loads plugins/filter_*.dll at startup, asks each one its
// API version, and offers its variants in the View > Filter menu
// after the five built-in filters. One session runs per screen (1P
// and 2P in link play get their own), and the session is reopened
// (close -> open) whenever the plugin, variant, system, size or
// scale changes. The pure selection/scale/config logic is in
// filter_plugin.go (no build tag); this file is the Windows part:
// DLL loading and the SyscallN calls.
//
// Memory the DLL sees by address (FilterOpen / FilterFrame) lives on
// the Go heap in filterCallMem, never in a local variable —
// syscall.SyscallN is //go:noescape, so a local whose address is
// passed stays on the goroutine stack, and a stack copy would leave
// the DLL with a stale address (the dumper's 0.8.3 lesson, Claude's
// review). The src/dst pixel buffers are Go slices (heap); the
// FilterFrame struct itself is heap too. Filter plugins take no
// callbacks, so nothing else can move under a call.

// loadFilterPlugins loads every plugins/filter_*.dll at startup. A
// DLL is skipped (and logged, one line with its reason) when it
// cannot be opened, when it does not export the three filter
// functions, when its filter_api_version() is not
// filterAPIVersion, when its info/api table is too short to read
// safely, when it declares no systems, or when it statically links
// a network DLL (pluginimport.go). A skipped DLL never stops the
// host: the emulator runs exactly as without it, and the built-in
// filters keep working (robustness: an unknown or mismatched DLL
// must never break the emulator). A short table (structSize <
// sizeof(FilterApi)) is NOT skipped: it is a valid v1 DLL, and the
// host uses FILTER_HAS (filterFuncsPresent) to call only the
// functions it has (the dumper's rule, Claude's correction,
// 2026-12-05).
func loadFilterPlugins(dir string) ([]*filterPlugin, []string) {
	// dllFilesInDir, not filepath.Glob: Go's Glob is case-sensitive
	// even on Windows, so Glob("filter_*.dll") misses FILTER_X.DLL
	// (0.8.5).
	files := dllFilesInDir(dir, "filter_")
	var out []*filterPlugin
	var errs []string
	for _, f := range files {
		p, err := loadFilterPluginDLL(f)
		if err != nil {
			errs = append(errs, filepath.Base(f)+": "+err.Error())
			continue
		}
		out = append(out, p)
	}
	return out, errs
}

// filterInfoC is the C FilterInfo layout (sdk/filter_plugin.h):
// apiVersion(4) + structSize(4) + name(8) + version(8) + caps(4) +
// systems(4) + scales(4) + padding(4) + variants(8) = 48 bytes.
type filterInfoC struct {
	apiVersion uint32
	structSize uint32
	name       uintptr
	version    uintptr
	caps       uint32
	systems    uint32
	scales     uint32
	_          uint32
	variants   uintptr
}

// filterApiC is the C FilterApi layout (sdk/filter_plugin.h):
// apiVersion(4) + structSize(4) + five 8-byte function pointers
// = 48 bytes.
type filterApiC struct {
	apiVersion   uint32
	structSize   uint32
	open         uintptr
	close        uintptr
	apply        uintptr
	reset        uintptr
	batteryLevel uintptr
}

// filterOpenC is the C FilterOpen layout (sdk/filter_plugin.h):
// structSize(4) + variant(4) + system(4) + width(4) + height(4) +
// scale(4) = 24 bytes.
type filterOpenC struct {
	structSize uint32
	variant    uint32
	system     uint32
	width      uint32
	height     uint32
	scale      uint32
}

// filterFrameC is the C FilterFrame layout (sdk/filter_plugin.h):
// structSize(4) + src(8) + srcStride(4) + dst(8) + dstStride(4) +
// frame(4) + padding(4) + totalFrame(8) = 48 bytes.
type filterFrameC struct {
	structSize uint32
	src        uintptr
	srcStride  uint32
	dst        uintptr
	dstStride  uint32
	frame      uint32
	totalFrame uint64
}

// filterInfoMinSize is the smallest FilterInfo the host reads safely
// (through variants): offsetof(variants) + 8 = 48.
const filterInfoMinSize = 48

// filterApiMinSize is the smallest FilterApi the host reads safely
// (through reset): offsetof(reset) + 8 = 40. batteryLevel lives at
// offset 40 and needs structSize >= 48; filterFuncsPresent
// (filter_plugin.go) reports it, and a short table simply has no
// batteryLevel — the host treats that as full (1000).
const filterApiMinSize = 40

// loadFilterPluginDLL opens one filter plugin DLL and reads its
// version, info and function table.
func loadFilterPluginDLL(path string) (*filterPlugin, error) {
	// Network imports are refused before the DLL is loaded at all:
	// a DLL that talks to the network must never run inside the
	// host (pluginimport.go). A file debug/pe cannot read is left
	// to the normal load path below, which reports it.
	if lib, err := dllNetworkImport(path); err == nil && lib != "" {
		return nil, fmt.Errorf("uses network DLL %s", lib)
	}
	dll, err := syscall.LoadDLL(path)
	if err != nil {
		return nil, err
	}
	fail := func(format string, args ...interface{}) (*filterPlugin, error) {
		dll.Release()
		return nil, fmt.Errorf(format, args...)
	}
	verProc, err := dll.FindProc("filter_api_version")
	if err != nil {
		return fail("no filter_api_version")
	}
	infoProc, err := dll.FindProc("filter_info")
	if err != nil {
		return fail("no filter_info")
	}
	apiProc, err := dll.FindProc("filter_api")
	if err != nil {
		return fail("no filter_api")
	}
	ver, _, _ := verProc.Call()
	if uint32(ver) != filterAPIVersion {
		return fail("API v%d (host is v%d)", uint32(ver), filterAPIVersion)
	}
	infoPtr, _, _ := infoProc.Call()
	if infoPtr == 0 {
		return fail("filter_info() returned NULL")
	}
	apiPtr, _, _ := apiProc.Call()
	if apiPtr == 0 {
		return fail("filter_api() returned NULL")
	}
	info := (*filterInfoC)(unsafe.Pointer(infoPtr))
	api := (*filterApiC)(unsafe.Pointer(apiPtr))
	// A table shorter than the smallest valid struct cannot be read
	// safely (variants lives past its end), so refuse it instead of
	// reading garbage.
	if info.structSize < filterInfoMinSize {
		return fail("FilterInfo too short (%d bytes)", info.structSize)
	}
	if api.structSize < filterApiMinSize {
		return fail("FilterApi too short (%d bytes)", api.structSize)
	}
	// A plugin with no systems handles no screen at all.
	if info.systems == 0 {
		return fail("no systems")
	}
	present := filterFuncsPresent(api.structSize)
	// batteryLevel lives at offset 40: only read it when the
	// table actually has it. Reading it out of a 40-byte table
	// (Real Battery 1.2) reads past the struct and returns
	// garbage — that DLL gave -1, which the == 0 guard in
	// batteryLevel() cannot catch and crashed the first frame.
	ptrs := [5]uintptr{api.open, api.close, api.apply, api.reset, 0}
	if present[4] {
		ptrs[4] = api.batteryLevel
	}
	for i := range present {
		present[i] = present[i] && ptrs[i] != 0
	}
	// open/close/apply are required to draw anything; reset is
	// optional (FILTER_HAS: NULL means "nothing to forget").
	if !present[0] || !present[1] || !present[2] {
		return fail("missing filter function (open/close/apply)")
	}
	p := &filterPlugin{
		name:        filepath.Base(path),
		path:        path,
		version:     uint32(ver),
		dispName:    cstr(info.name),
		dispVersion: cstr(info.version),
		caps:        info.caps,
		systems:     info.systems,
		scales:      info.scales,
		funcs:       present,
		api:         apiPtr,
	}
	if p.dispName == "" {
		p.dispName = strings.TrimSuffix(p.name, filepath.Ext(p.name))
	}
	// variants: "" or NULL means one variant (the name alone).
	variants := cstr(info.variants)
	if variants == "" {
		p.variants = []string{""}
	} else {
		p.variants = strings.Split(variants, "\n")
	}
	return p, nil
}

// filterCallMem holds every piece of memory the DLL sees by address
// during one call: the FilterOpen and the FilterFrame. It MUST live
// on the Go heap, never in a local variable (see the file header).
// One filterCallMem is allocated per caller (heap) and reused for
// every call of the session (calls never overlap: one session, one
// goroutine — the draw thread).
type filterCallMem struct {
	open  filterOpenC
	frame filterFrameC
	out   uintptr // *out of open (the session handle)
}

// filterWindowsCaller calls a loaded plugin's functions through
// SyscallN. The function pointers are read once from the plugin's
// FilterApi table (newFilterWindowsCaller). A missing reset
// (FILTER_HAS false, pointer 0) is never called; a missing
// batteryLevel reports full (1000) instead.
type filterWindowsCaller struct {
	fnOpen         uintptr
	fnClose        uintptr
	fnApply        uintptr
	fnReset        uintptr
	fnBatteryLevel uintptr
	mem            *filterCallMem // heap; see filterCallMem
}

// newFilterWindowsCaller builds the caller for a loaded plugin.
// The function pointers are read once from the plugin's FilterApi
// table — but only the ones the table actually has (p.funcs):
// reset/batteryLevel are optional, and reading batteryLevel out of
// a 40-byte table reads past the struct and can return garbage
// (Real Battery 1.2 gave -1), which the == 0 guard in
// batteryLevel() cannot catch — that crashed the first frame in
// 0.8.7. A missing function stays 0 and is never called.
func newFilterWindowsCaller(p *filterPlugin) *filterWindowsCaller {
	api := (*filterApiC)(unsafe.Pointer(p.api))
	c := &filterWindowsCaller{
		fnOpen:  api.open,
		fnClose: api.close,
		fnApply: api.apply,
		mem:     new(filterCallMem),
	}
	if p.funcs[3] {
		c.fnReset = api.reset
	}
	if p.funcs[4] {
		c.fnBatteryLevel = api.batteryLevel
	}
	return c
}

// filterOpen opens one session for a key. The returned handle is
// opaque (0 means "no session"); a negative return is the plugin's
// error code.
func (c *filterWindowsCaller) open(key filterSessionKey) (uintptr, int) {
	m := c.mem
	m.open = filterOpenC{
		structSize: uint32(unsafe.Sizeof(filterOpenC{})),
		variant:    uint32(key.variant),
		system:     uint32(key.system),
		width:      uint32(key.w),
		height:     uint32(key.h),
		scale:      uint32(key.scale),
	}
	m.out = 0
	r, _, _ := syscall.SyscallN(c.fnOpen, uintptr(unsafe.Pointer(&m.open)), uintptr(unsafe.Pointer(&m.out)))
	runtime.KeepAlive(m)
	return m.out, int(int32(r))
}

func (c *filterWindowsCaller) close(sess uintptr) {
	if c.fnClose == 0 || sess == 0 {
		return
	}
	syscall.SyscallN(c.fnClose, sess)
}

func (c *filterWindowsCaller) reset(sess uintptr) {
	if c.fnReset == 0 || sess == 0 {
		return
	}
	syscall.SyscallN(c.fnReset, sess)
}

// batteryLevel asks the plugin how far the screen has faded
// (0..1000; 1000 = no fade, 0 = fully white — the "画面の見え方"
// curve, same as the visual fade). A plugin without the function
// (an old 40-byte table, or a NULL pointer) reports full: no
// battery effect. Out-of-range values are clamped to full.
func (c *filterWindowsCaller) batteryLevel(sess uintptr) uint32 {
	if c.fnBatteryLevel == 0 || sess == 0 {
		return batteryLevelFull
	}
	r, _, _ := syscall.SyscallN(c.fnBatteryLevel, sess)
	if r > uintptr(batteryLevelFull) {
		return batteryLevelFull
	}
	return uint32(r)
}

// appNoteBatteryLevel records a battery level read from the filter
// plugin after apply, and plays the "プチッ" click once when the
// battery first dies (the level falls to 0). The game audio volume
// is multiplied by level/1000 at the Push sites (battery.go), so
// the BGM fades with the same curve as the screen. The click is
// pushed at the configured volume (not the battery-faded one): at
// battery death the game audio is silent, so only the click is
// heard. Called from filterDraw on the main UI thread, like the
// audio Push calls, so no atomic is needed. app.audio may be nil
// in tests: then the click is counted but not played.
func appNoteBatteryLevel(level uint32) {
	if level > batteryLevelFull {
		level = batteryLevelFull
	}
	if batteryClickDue(app.batteryLevelPrev, level) {
		app.batteryClicks++
		if app.audio != nil {
			vol := app.cfg.Volume
			if app.muted {
				vol = 0
			}
			app.audio.Push(batteryClickSamples(), vol)
		}
	}
	app.batteryLevelPrev = level
	app.batteryLevel = level
}

// filterApply runs one frame through the session. src/dst are the
// pixel buffers (heap slices); the FilterFrame struct itself is heap
// (c.mem). totalFrame is the screen's monotonic frame count (the
// "リアル電池" counter, 0.8.7): it only increases, so a redraw while
// paused passes the same value. Returns the plugin's return code
// (0 = ok).
func (c *filterWindowsCaller) apply(sess uintptr, src *Image, dst *Image, frame uint32, totalFrame uint64) int {
	m := c.mem
	m.frame = filterFrameC{
		structSize: uint32(unsafe.Sizeof(filterFrameC{})),
		src:        uintptr(unsafe.Pointer(&src.Pix[0])),
		srcStride:  uint32(src.W),
		dst:        uintptr(unsafe.Pointer(&dst.Pix[0])),
		dstStride:  uint32(dst.W),
		frame:      frame,
		totalFrame: totalFrame,
	}
	r, _, _ := syscall.SyscallN(c.fnApply, sess, uintptr(unsafe.Pointer(&m.frame)))
	runtime.KeepAlive(src)
	runtime.KeepAlive(dst)
	runtime.KeepAlive(m)
	return int(int32(r))
}

// filterSess is one open plugin session for one screen (1P and 2P
// in link play have their own). It lives in App / Player2 as a
// value; caller == nil means "no session open".
type filterSess struct {
	caller *filterWindowsCaller
	sess   uintptr
	key    filterSessionKey
	frame  uint32 // frames applied through this session
	failed bool   // apply/open failed: stay on "なし" for this play session
}

// filterSessClose closes the session, if any, and forgets it.
func (s *filterSess) filterSessClose() {
	if s.caller != nil && s.sess != 0 {
		s.caller.close(s.sess)
	}
	*s = filterSess{}
}

// filterSessReset forgets the session's previous frames (the DLL's
// reset). A failed or missing session has nothing to forget.
func (s *filterSess) filterSessReset() {
	if s.caller == nil || s.sess == 0 || s.failed {
		return
	}
	s.caller.reset(s.sess)
	s.frame = 0
}

// filterDraw draws src through the selected filter into dst and
// returns the image to blit and whether the final stretch should be
// smoothed. It is the plugin-aware replacement for applyFilter in
// drawScreen (FilterApi item 1): built-in choices go through the
// old path unchanged; plugin choices open/apply a session, and any
// failure falls back to "なし" for this play session (one log line).
func filterDraw(sess *filterSess, choice filterChoice, core *Plugin, src *Image, dst *Image, destH int, totalFrame uint64) (*Image, bool) {
	// No battery fade unless a plugin apply reports one below:
	// a stale level from an earlier plugin must not linger and
	// silence the game when the plugin stops drawing (built-in
	// filter, failed session, unsupported system). The successful
	// apply at the end overwrites this with the real level.
	app.batteryLevel = batteryLevelFull
	if choice.plugin == nil {
		return applyFilter(choice.builtin, src, dst, destH)
	}
	p := choice.plugin
	k := filterScaleK(destH, src.H)
	system := filterSystemFor(src.W, src.H, core != nil && core.Has("emu_is_color") && core.Call("emu_is_color") != 0)
	// The plugin cannot run on this screen (the menu greys it out;
	// this is the safety net for a stale selection): draw plain.
	if !filterSupportsSystem(p, system) {
		return applyFilter(FilterNearest, src, dst, destH)
	}
	scale, ok := filterChooseScale(p.scales, k)
	if !ok {
		return applyFilter(FilterNearest, src, dst, destH)
	}
	key := filterSessionKey{plugin: p, variant: choice.variant, system: system, w: src.W, h: src.H, scale: scale}
	// A failed session stays failed for this play session (FilterApi
	// item 8): do not retry every frame. A new key (another variant,
	// system, size or scale) starts fresh.
	if sess.failed && sess.key == key {
		return applyFilter(FilterNearest, src, dst, destH)
	}
	if sess.caller == nil || sess.key != key {
		sess.filterSessClose()
		sess.caller = newFilterWindowsCaller(p)
		sess.key = key
		sess.frame = 0
		sess.failed = false
		handle, rc := sess.caller.open(key)
		if rc < 0 || handle == 0 {
			logf("filter plugin %s: open failed (%d); falling back to none", p.name, rc)
			sess.failed = true
			return applyFilter(FilterNearest, src, dst, destH)
		}
		sess.sess = handle
	}
	ensure(dst, src.W*scale, src.H*scale)
	if rc := sess.caller.apply(sess.sess, src, dst, sess.frame, totalFrame); rc < 0 {
		logf("filter plugin %s: apply failed (%d); falling back to none", p.name, rc)
		sess.filterSessClose()
		sess.failed = true
		sess.key = key
		return applyFilter(FilterNearest, src, dst, destH)
	}
	sess.frame++
	// Real Battery: read the fade level after apply (the screen's
	// look, 1000 = no fade, 0 = fully white) and feed the audio
	// fade + "プチッ" click (appNoteBatteryLevel). A plugin without
	// batteryLevel reports full, so nothing changes.
	appNoteBatteryLevel(sess.caller.batteryLevel(sess.sess))
	return dst, p.caps&filterCapSmooth != 0
}
