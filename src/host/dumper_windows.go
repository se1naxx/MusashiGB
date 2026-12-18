//go:build windows

package main

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

// Dumper plugins (dumper API v1, 0.8.3) — Windows side, v4 header
// (sdk/dumper_plugin.h).
//
// The host loads plugins/dumper_*.dll at startup, asks each one its
// API version, and shows one menu item per plugin. The pure
// registry/version/table logic and the systems matching are in
// dumper_plugin.go (no build tag); this file is the Windows part:
// DLL loading and the DumperHost callbacks.
//
// Callbacks: progress/log/cancelled are created ONCE at startup
// (syscall.NewCallback has a limit — README ch. 3 item 3). They
// dispatch through the DumperHost.user pointer to the per-session
// dumperCallState, so one trio serves every plugin and every session.
// The DLL calls them on the same thread that called the DLL function
// (the dump goroutine), so the state is always live while a call is
// in flight.
//
// The call part (SyscallN wrappers + dumpPluginRun* drivers) is
// v4: DumperCart (system/header/saveSize), dumpClock, allocate-big +
// retry on E_TOO_SMALL. The drivers themselves live in
// dumper_plugin.go (platform-independent, testable on Linux);
// this file is the Windows bridge (the raw function pointers) and
// the entry points (dumpPluginBeginROM/Save/Restore).

// loadDumperPlugins loads every plugins/dumper_*.dll at startup. A
// DLL is skipped (and logged, one line with its reason) when it
// cannot be opened, when it does not export the three dumper
// functions, when its dumper_api_version() is not dumperAPIVersion,
// when its info/api table is too short to read safely, or when it
// has no systems field (a v3 DLL — README ch. 3 item 7). A skipped
// DLL never stops the host: the emulator runs exactly as without it,
// and the built-in dumper keeps working (robustness: an unknown or
// mismatched DLL must never break the emulator). A short table
// (structSize < sizeof(DumperApi)) is NOT skipped: it is a valid v1
// DLL, and the host uses DUMPER_HAS (dumperFuncsPresent) to call only
// the functions it has (Claude's correction, 2026-12-05).
func loadDumperPlugins(dir string) ([]*dumperPlugin, []string) {
	// dllFilesInDir, not filepath.Glob: Go's Glob is case-sensitive
	// even on Windows, so Glob("dumper_*.dll") misses Dumper_Fake.DLL
	// (0.8.5). The old comment here claimed "Windows matching is
	// case-insensitive" — that is wrong for Go's Glob.
	files := dllFilesInDir(dir, "dumper_")
	var out []*dumperPlugin
	var errs []string
	for _, f := range files {
		p, err := loadDumperPluginDLL(f)
		if err != nil {
			errs = append(errs, filepath.Base(f)+": "+err.Error())
			continue
		}
		out = append(out, p)
	}
	return out, errs
}

// dumperInfoC is the C DumperInfo layout (sdk/dumper_plugin.h, v4):
// apiVersion(4) + structSize(4) + name(8) + version(8) + caps(4) +
// padding(4) + systems(8) = 40 bytes. A v3 DLL's struct is 32 bytes
// (no systems); the loader reads systems only when
// dumperInfoHasSystems says the struct covers it.
type dumperInfoC struct {
	apiVersion uint32
	structSize uint32
	name       uintptr
	version    uintptr
	caps       uint32
	_          uint32
	systems    uintptr
}

// dumperApiC is the C DumperApi layout (sdk/dumper_plugin.h, v4):
// apiVersion(4) + structSize(4) + nine 8-byte function pointers = 80
// bytes (56 before writeFlash/dumpMap/writeMap were appended).
type dumperApiC struct {
	apiVersion  uint32
	structSize  uint32
	open        uintptr
	close       uintptr
	dumpRom     uintptr
	dumpSave    uintptr
	dumpClock   uintptr
	restoreSave uintptr
	// Appended 2026-12-18. An old DLL's table ends before these;
	// never read them unless structSize covers them (dumperApiPtr).
	writeFlash uintptr
	dumpMap    uintptr
	writeMap   uintptr
	rewriteAll uintptr // appended 2026-12-19
}

// dumperApiPtr reads the function pointer at off only when the
// DLL's table is long enough to hold it. Reading past structSize
// would read whatever follows the table in the DLL.
func dumperApiPtr(apiPtr uintptr, structSize uint32, off uintptr) uintptr {
	if uint32(off)+8 > structSize {
		return 0
	}
	return *(*uintptr)(unsafe.Pointer(apiPtr + off))
}

// dumperHostC is the C DumperHost layout (sdk/dumper_plugin.h): four
// 8-byte pointers = 32 bytes. Built fresh for every DLL call; the DLL
// only reads it during the call.
type dumperHostC struct {
	user      uintptr
	progress  uintptr
	log       uintptr
	cancelled uintptr
}

var (
	dumperCBOnce      sync.Once
	dumperCBProgress  uintptr
	dumperCBLog       uintptr
	dumperCBCancelled uintptr
)

// dumperCallbacks returns the three C callback pointers, creating
// them once (see the file header).
func dumperCallbacks() (progress, log, cancelled uintptr) {
	dumperCBOnce.Do(func() {
		dumperCBProgress = syscall.NewCallback(dumperProgressCB)
		dumperCBLog = syscall.NewCallback(dumperLogCB)
		dumperCBCancelled = syscall.NewCallback(dumperCancelledCB)
	})
	return dumperCBProgress, dumperCBLog, dumperCBCancelled
}

// dumperHostCFor builds the C DumperHost for one DLL call. user is the
// session's dumperCallState; the DLL passes it back to the callbacks.
func dumperHostCFor(h *dumperHost) dumperHostC {
	prog, lg, cancel := dumperCallbacks()
	return dumperHostC{
		user:      uintptr(unsafe.Pointer(h.state)),
		progress:  prog,
		log:       lg,
		cancelled: cancel,
	}
}

// dumperProgressCB is the C progress callback: (user, done, total).
func dumperProgressCB(user, done, total uintptr) uintptr {
	st := (*dumperCallState)(unsafe.Pointer(user))
	if st != nil && st.host != nil && st.host.onProgress != nil {
		st.host.onProgress(int(done), int(total))
	}
	return 0
}

// dumperLogCB is the C log callback: (user, utf8str). The string is
// only valid during the call, so cstr copies it immediately (README
// ch. 3 item 2); the Go onLog records it as the current call's line
// and appends it to the dump session's log.
func dumperLogCB(user, str uintptr) uintptr {
	st := (*dumperCallState)(unsafe.Pointer(user))
	if st != nil && st.host != nil && st.host.onLog != nil {
		st.host.onLog(cstr(str))
	}
	return 0
}

// dumperCancelledCB is the C cancelled callback: (user) -> 1 to cancel.
func dumperCancelledCB(user uintptr) uintptr {
	st := (*dumperCallState)(unsafe.Pointer(user))
	if st != nil && st.host != nil && st.host.cancelled != nil && st.host.cancelled() {
		return 1
	}
	return 0
}

// loadDumperPluginDLL opens one dumper plugin DLL and reads its
// version, info and function table. A short table loads fine, with
// the missing functions marked absent (DUMPER_HAS). The function
// pointers are read from the table and kept (dumperPlugin.api) so
// the Windows caller (newDumperWindowsCaller) can wrap them.
func loadDumperPluginDLL(path string) (*dumperPlugin, error) {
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
	fail := func(format string, args ...interface{}) (*dumperPlugin, error) {
		dll.Release()
		return nil, fmt.Errorf(format, args...)
	}
	verProc, err := dll.FindProc("dumper_api_version")
	if err != nil {
		return fail("no dumper_api_version")
	}
	infoProc, err := dll.FindProc("dumper_info")
	if err != nil {
		return fail("no dumper_info")
	}
	apiProc, err := dll.FindProc("dumper_api")
	if err != nil {
		return fail("no dumper_api")
	}
	ver, _, _ := verProc.Call()
	if !dumperVersionOK(uint32(ver)) {
		return fail("API v%d (host is v%d)", uint32(ver), dumperAPIVersion)
	}
	infoPtr, _, _ := infoProc.Call()
	if infoPtr == 0 {
		return fail("dumper_info() returned NULL")
	}
	apiPtr, _, _ := apiProc.Call()
	if apiPtr == 0 {
		return fail("dumper_api() returned NULL")
	}
	info := (*dumperInfoC)(unsafe.Pointer(infoPtr))
	api := (*dumperApiC)(unsafe.Pointer(apiPtr))
	// A table shorter than the smallest valid struct cannot be read
	// safely (name/version/caps live past its end), so refuse it
	// instead of reading garbage.
	if info.structSize < dumperInfoMinSize {
		return fail("DumperInfo too short (%d bytes)", info.structSize)
	}
	// A DLL without a systems field is a v3 DLL (DUMPER_INFO_HAS
	// (info, systems) is false): refuse it. Its function signatures
	// differ from v4, so calling one would crash (README ch. 3 item
	// 7). This is a one-time exception — v3 was never shipped — so a
	// refused v3 DLL is only ever a stale file in the plugins folder.
	if !dumperInfoHasSystems(info.structSize) {
		return fail("no systems field (v3 DLL)")
	}
	if api.structSize < dumperApiMinSize {
		return fail("DumperApi too short (%d bytes)", api.structSize)
	}
	present := dumperFuncsPresent(api.structSize)
	ptrs := [10]uintptr{}
	for i, off := range dumperApiOffs {
		ptrs[i] = dumperApiPtr(apiPtr, api.structSize, off)
	}
	for i := range present {
		present[i] = present[i] && ptrs[i] != 0
	}
	p := &dumperPlugin{
		name:        filepath.Base(path),
		path:        path,
		version:     uint32(ver),
		dispName:    cstr(info.name),
		dispVersion: cstr(info.version),
		caps:        info.caps,
		funcs:       present,
		api:         apiPtr,
	}
	if p.dispName == "" {
		p.dispName = strings.TrimSuffix(p.name, filepath.Ext(p.name))
	}
	// systems (v4): v3 DLLs were refused above, so the field is
	// always present here.
	p.hasSystems = dumperInfoHasSystems(info.structSize)
	if p.hasSystems {
		p.systems = cstr(info.systems)
	}
	return p, nil
}

// ------------------------------------------------------------------
// Calling a plugin (v4)
//
// dumperCartC is the C DumperCart layout (sdk/dumper_plugin.h v4):
// structSize(4) + padding(4) + system(8) + header(8) +
// headerSize(4) + saveSize(4) = 32 bytes.
type dumperCartC struct {
	structSize uint32
	_          uint32
	system     uintptr
	header     uintptr
	headerSize uint32
	saveSize   uint32
}

// dumperCallMem holds every piece of memory the DLL sees by address
// during one call: the DumperHost, the DumperCart and the out-values
// (*size / *written / *out). It MUST live on the Go heap, never in a
// local variable. syscall.SyscallN is //go:noescape, so a local whose
// address is passed stays on the goroutine stack; when the DLL calls
// back into Go (progress/log/cancelled), the callback runs on that
// same goroutine stack and may grow it, which copies the stack to a
// new address. The DLL would then read the DumperHost and write *size
// through the old, freed address (Claude's review of 0.8.3, shown with
// a cgo demo). Go's own syscall.(*Proc).Call is //go:uintptrescapes
// for exactly this reason. One dumperCallMem is allocated per caller
// (heap) and reused for every call of the session (calls never
// overlap: one session, one goroutine).
type dumperCallMem struct {
	host dumperHostC
	cart dumperCartC
	out  uint32  // *size (dumpRom/dumpSave/dumpClock) or *written (restoreSave)
	sess uintptr // *out of open
}

// dumperWindowsCaller calls a loaded plugin's functions through
// SyscallN. The function pointers are read once from the plugin's
// DumperApi table (newDumperWindowsCaller). A missing function
// (DUMPER_HAS false, pointer 0) is never called: the method returns
// E_UNSUPPORTED instead — the drivers and the window buttons already
// gate on caps + DUMPER_HAS, so this is only a safety net.
type dumperWindowsCaller struct {
	fnOpen        uintptr
	fnClose       uintptr
	fnDumpRom     uintptr
	fnDumpSave    uintptr
	fnDumpClock   uintptr
	fnRestoreSave uintptr
	fnWriteFlash  uintptr
	fnDumpMap     uintptr
	fnWriteMap    uintptr
	fnRewriteAll  uintptr
	mem           *dumperCallMem // heap; see dumperCallMem
}

// newDumperWindowsCaller builds the caller for a loaded plugin.
func newDumperWindowsCaller(p *dumperPlugin) *dumperWindowsCaller {
	api := (*dumperApiC)(unsafe.Pointer(p.api))
	ptr := func(off uintptr) uintptr { return dumperApiPtr(p.api, api.structSize, off) }
	return &dumperWindowsCaller{
		fnOpen:        ptr(dumperApiOffOpen),
		fnClose:       ptr(dumperApiOffClose),
		fnDumpRom:     ptr(dumperApiOffDumpRom),
		fnDumpSave:    ptr(dumperApiOffDumpSave),
		fnDumpClock:   ptr(dumperApiOffDumpClock),
		fnRestoreSave: ptr(dumperApiOffRestoreSave),
		fnWriteFlash:  ptr(dumperApiOffWriteFlash),
		fnDumpMap:     ptr(dumperApiOffDumpMap),
		fnWriteMap:    ptr(dumperApiOffWriteMap),
		fnRewriteAll:  ptr(dumperApiOffRewriteAll),
		mem:           new(dumperCallMem),
	}
}

// dumpAvailableSystems returns the systems the loaded dumper
// plugins serve, deduplicated and in canonical order
// (dumpSystemsList): the "機種" submenu of the dump menu. Empty
// when no dumper plugin is loaded.
func dumpAvailableSystems() []string {
	var list []string
	for _, p := range app.dumperPlugins {
		list = append(list, p.systems)
	}
	return dumpSystemsList(list)
}

// dumpSelectedSystem returns the effective system for dumps: the
// config selection (dumpsystem=) when it names an available system,
// else the loaded ROM's system ("gbc" for a CGB ROM, else "gb"),
// else "gb". The menu shows a checkmark on this system.
func dumpSelectedSystem() string {
	avail := dumpAvailableSystems()
	if app.cfg.DumpSystem != "" {
		for _, s := range avail {
			if s == app.cfg.DumpSystem {
				return s
			}
		}
	}
	if app.core != nil {
		if app.romCGB {
			return "gbc"
		}
		return "gb"
	}
	return "gb"
}

// dumpSystemIsGB reports whether the selected dump system is a
// Game Boy system (gb/gbc): only then are save dump / restore
// offered (they read/write a GB cartridge's SRAM and clock).
func dumpSystemIsGB() bool {
	s := dumpSelectedSystem()
	return s == "gb" || s == "gbc"
}

// dumperCartCFor builds the C DumperCart for one call. The returned
// keep-alives (the NUL-terminated system string, the header slice)
// must stay alive until the call returns — the caller holds them in
// locals and runtime.KeepAlive's them after SyscallN.
func dumperCartCFor(cart dumperCartArg) (dumperCartC, *byte) {
	sysBytes, _ := syscall.BytePtrFromString(cart.system)
	c := dumperCartC{
		structSize: uint32(unsafe.Sizeof(dumperCartC{})),
		system:     uintptr(unsafe.Pointer(sysBytes)),
		headerSize: uint32(len(cart.header)),
		saveSize:   cart.saveSize,
	}
	if len(cart.header) > 0 {
		c.header = uintptr(unsafe.Pointer(&cart.header[0]))
	}
	return c, sysBytes
}

// dumperCodeErr translates a DLL return code to a Go error, using
// the log line that arrived just before the failure (README ch. 3
// item 1). E_TOO_SMALL becomes a *dumperTooSmallError carrying the
// size the plugin wrote to *size, so the driver can retry.
func dumperCodeErr(code int, size uint32, lastLog string) error {
	if code >= 0 {
		return nil
	}
	if code == dumperETooSmall {
		return &dumperTooSmallError{need: size}
	}
	return dumperErrText(code, lastLog)
}

func (c *dumperWindowsCaller) open(h *dumperHost, port string) (dumperSession, error) {
	h.state.resetLog()
	m := c.mem
	m.host = dumperHostCFor(h)
	m.sess = 0
	// No port (a plugin without DUMPER_CAP_PORT) means NULL, not an
	// empty string (README ch. 3: port is NULL when the plugin
	// needs no port).
	var portPtr uintptr
	var portBytes *byte
	if port != "" {
		b, _ := syscall.BytePtrFromString(port)
		portBytes = b
		portPtr = uintptr(unsafe.Pointer(b))
	}
	r, _, _ := syscall.SyscallN(c.fnOpen, uintptr(unsafe.Pointer(&m.host)), portPtr, uintptr(unsafe.Pointer(&m.sess)))
	runtime.KeepAlive(portBytes)
	runtime.KeepAlive(m)
	if err := dumperCodeErr(int(int32(r)), 0, h.state.lastLogLine()); err != nil {
		return 0, err
	}
	return dumperSession(m.sess), nil
}

func (c *dumperWindowsCaller) close(s dumperSession) {
	if c.fnClose == 0 || s == 0 {
		return
	}
	syscall.SyscallN(c.fnClose, uintptr(s))
}

// dumperCallDump is the shared SyscallN wrapper for dumpRom /
// dumpSave / dumpClock (same 6-argument shape): session, host,
// cart, buf, cap, *size. It returns the bytes written.
func (c *dumperWindowsCaller) dumperCallDump(fn uintptr, h *dumperHost, s dumperSession, cart dumperCartArg, buf []byte) (int, error) {
	if fn == 0 {
		return 0, dumperErrText(dumperEUnsupported, "")
	}
	h.state.resetLog()
	m := c.mem
	m.host = dumperHostCFor(h)
	var sysBytes *byte
	m.cart, sysBytes = dumperCartCFor(cart)
	m.out = 0
	bufPtr := uintptr(0)
	if len(buf) > 0 {
		bufPtr = uintptr(unsafe.Pointer(&buf[0]))
	}
	r, _, _ := syscall.SyscallN(fn, uintptr(s), uintptr(unsafe.Pointer(&m.host)), uintptr(unsafe.Pointer(&m.cart)), bufPtr, uintptr(len(buf)), uintptr(unsafe.Pointer(&m.out)))
	runtime.KeepAlive(sysBytes)
	runtime.KeepAlive(cart.header)
	runtime.KeepAlive(buf)
	runtime.KeepAlive(m)
	size := m.out
	if err := dumperCodeErr(int(int32(r)), size, h.state.lastLogLine()); err != nil {
		return 0, err
	}
	// A misbehaving DLL must not crash the host (robustness): never
	// trust a size past the buffer it was given.
	if int(size) > len(buf) {
		return 0, fmt.Errorf("吸い出し機が受け取り場所より大きいサイズを返しました（%d バイト、場所は %d バイト）", size, len(buf))
	}
	return int(size), nil
}

func (c *dumperWindowsCaller) dumpRom(h *dumperHost, s dumperSession, cart dumperCartArg, buf []byte) (int, error) {
	return c.dumperCallDump(c.fnDumpRom, h, s, cart, buf)
}

func (c *dumperWindowsCaller) dumpSave(h *dumperHost, s dumperSession, cart dumperCartArg, buf []byte) (int, error) {
	return c.dumperCallDump(c.fnDumpSave, h, s, cart, buf)
}

func (c *dumperWindowsCaller) dumpClock(h *dumperHost, s dumperSession, cart dumperCartArg, buf []byte) (int, error) {
	return c.dumperCallDump(c.fnDumpClock, h, s, cart, buf)
}

func (c *dumperWindowsCaller) restoreSave(h *dumperHost, s dumperSession, cart dumperCartArg, data []byte) (int, error) {
	if c.fnRestoreSave == 0 {
		return 0, dumperErrText(dumperEUnsupported, "")
	}
	h.state.resetLog()
	m := c.mem
	m.host = dumperHostCFor(h)
	var sysBytes *byte
	m.cart, sysBytes = dumperCartCFor(cart)
	m.out = 0
	dataPtr := uintptr(0)
	if len(data) > 0 {
		dataPtr = uintptr(unsafe.Pointer(&data[0]))
	}
	r, _, _ := syscall.SyscallN(c.fnRestoreSave, uintptr(s), uintptr(unsafe.Pointer(&m.host)), uintptr(unsafe.Pointer(&m.cart)), dataPtr, uintptr(len(data)), uintptr(unsafe.Pointer(&m.out)))
	runtime.KeepAlive(sysBytes)
	runtime.KeepAlive(cart.header)
	runtime.KeepAlive(data)
	runtime.KeepAlive(m)
	written := m.out
	if err := dumperCodeErr(int(int32(r)), written, h.state.lastLogLine()); err != nil {
		return 0, err
	}
	// Never trust a written length past what was sent (the verify step
	// slices save[:written]).
	if int(written) > len(data) {
		return 0, fmt.Errorf("吸い出し機が送ったデータより大きい書き込みサイズを返しました（%d バイト、送信 %d バイト）", written, len(data))
	}
	return int(written), nil
}

func (c *dumperWindowsCaller) writeFlash(h *dumperHost, s dumperSession, cart dumperCartArg, start uint32, data []byte) (int, error) {
	if c.fnWriteFlash == 0 {
		return 0, dumperErrText(dumperEUnsupported, "")
	}
	h.state.resetLog()
	m := c.mem
	m.host = dumperHostCFor(h)
	var sysBytes *byte
	m.cart, sysBytes = dumperCartCFor(cart)
	m.out = 0
	dataPtr := uintptr(0)
	if len(data) > 0 {
		dataPtr = uintptr(unsafe.Pointer(&data[0]))
	}
	r, _, _ := syscall.SyscallN(c.fnWriteFlash, uintptr(s), uintptr(unsafe.Pointer(&m.host)), uintptr(unsafe.Pointer(&m.cart)), uintptr(start), dataPtr, uintptr(len(data)), uintptr(unsafe.Pointer(&m.out)))
	runtime.KeepAlive(sysBytes)
	runtime.KeepAlive(cart.header)
	runtime.KeepAlive(data)
	runtime.KeepAlive(m)
	written := m.out
	if err := dumperCodeErr(int(int32(r)), written, h.state.lastLogLine()); err != nil {
		return int(written), err
	}
	if int(written) > len(data) {
		return 0, fmt.Errorf("吸い出し機が送ったデータより大きい書き込みサイズを返しました（%d バイト、送信 %d バイト）", written, len(data))
	}
	return int(written), nil
}

func (c *dumperWindowsCaller) dumpMap(h *dumperHost, s dumperSession, cart dumperCartArg, buf []byte) (int, error) {
	return c.dumperCallDump(c.fnDumpMap, h, s, cart, buf)
}

// writeMap writes the GB Memory map (W2 registration; the host
// checks the empty slot and the backup before calling, and reads
// back after). Same call shape as restoreSave.
func (c *dumperWindowsCaller) writeMap(h *dumperHost, s dumperSession, cart dumperCartArg, data []byte) (int, error) {
	if c.fnWriteMap == 0 {
		return 0, dumperErrText(dumperEUnsupported, "")
	}
	h.state.resetLog()
	m := c.mem
	m.host = dumperHostCFor(h)
	var sysBytes *byte
	m.cart, sysBytes = dumperCartCFor(cart)
	m.out = 0
	dataPtr := uintptr(0)
	if len(data) > 0 {
		dataPtr = uintptr(unsafe.Pointer(&data[0]))
	}
	r, _, _ := syscall.SyscallN(c.fnWriteMap, uintptr(s), uintptr(unsafe.Pointer(&m.host)), uintptr(unsafe.Pointer(&m.cart)), dataPtr, uintptr(len(data)), uintptr(unsafe.Pointer(&m.out)))
	runtime.KeepAlive(sysBytes)
	runtime.KeepAlive(cart.header)
	runtime.KeepAlive(data)
	runtime.KeepAlive(m)
	written := m.out
	if err := dumperCodeErr(int(int32(r)), written, h.state.lastLogLine()); err != nil {
		return int(written), err
	}
	if int(written) > len(data) {
		return 0, fmt.Errorf("吸い出し機が送ったデータより大きい書き込みサイズを返しました（%d バイト、送信 %d バイト）", written, len(data))
	}
	return int(written), nil
}

// rewriteAll erases a GB Memory cartridge whole (chip + map) and
// writes flash (1 MiB) and the map's first 128 bytes, then verifies
// (sdk/dumper_plugin.h). The caller keeps the 3点セット backup and
// asks the user first; this is only the call.
func (c *dumperWindowsCaller) rewriteAll(h *dumperHost, s dumperSession, cart dumperCartArg, flash, mapData []byte) (int, error) {
	if c.fnRewriteAll == 0 || len(flash) == 0 || len(mapData) == 0 {
		return 0, dumperErrText(dumperEUnsupported, "")
	}
	h.state.resetLog()
	m := c.mem
	m.host = dumperHostCFor(h)
	var sysBytes *byte
	m.cart, sysBytes = dumperCartCFor(cart)
	m.out = 0
	r, _, _ := syscall.SyscallN(c.fnRewriteAll, uintptr(s), uintptr(unsafe.Pointer(&m.host)), uintptr(unsafe.Pointer(&m.cart)),
		uintptr(unsafe.Pointer(&flash[0])), uintptr(len(flash)), uintptr(unsafe.Pointer(&mapData[0])), uintptr(len(mapData)), uintptr(unsafe.Pointer(&m.out)))
	runtime.KeepAlive(sysBytes)
	runtime.KeepAlive(cart.header)
	runtime.KeepAlive(flash)
	runtime.KeepAlive(mapData)
	runtime.KeepAlive(m)
	written := m.out
	if err := dumperCodeErr(int(int32(r)), written, h.state.lastLogLine()); err != nil {
		return int(written), err
	}
	if int(written) > len(flash) {
		return 0, fmt.Errorf("吸い出し機が送ったデータより大きい書き込みサイズを返しました（%d バイト、送信 %d バイト）", written, len(flash))
	}
	return int(written), nil
}

// dumpStartPluginKind is the plugin entry point (mirrors
// dumpStartKind): it resets the session state and runs dumpPluginRun
// in a goroutine. The save lock is held for the whole session and
// released when dumpPluginRun returns (or moves with the pending
// save, like the built-in).
func dumpStartPluginKind(plugin *dumperPlugin, portName string, kind dumpKind, expectedSize int, romPath, destPath string, header []byte, restoreData []byte, saveLock *saveLock) {
	system := dumpSelectedSystem()
	// GBA-cartridge safety confirmation (0.8.7, Chibi dumper): a
	// GB/GBC dump switches the dumper to 5 V, which can damage a
	// GBA cartridge in the shared slot. Ask before the plugin is
	// invoked (the voltage switches when SELECT (GB) is sent). A
	// "no" cancels the dump; the save lock (save/restore) is
	// released, like dumpSessionBegin does when a dump is already
	// running.
	if !gbaConfirmDump(system) {
		if saveLock != nil {
			saveLock.Release()
		}
		return
	}
	ctx, ok := dumpSessionBegin(portName, kind, expectedSize, romPath, destPath, saveLock)
	if !ok {
		return
	}
	rc := &dumperRunCtx{
		sink: &dumpSess,
		saveROM: func(rom []byte, title string) (string, error) {
			return dumpSaveUnique(rom, sanitizeROMName(title), gbIsCGB(rom))
		},
		log: logf,
		// The menu-selected dump system (dumpSelectedSystem): the
		// drivers pass it as DumperCart.system (ROM dumps use it
		// as-is; save/clock/restore only when it matches the
		// loaded ROM).
		system:  system,
		menuDir: muppiBackupDir(app.exeDir),
	}
	call := newDumperWindowsCaller(plugin)
	go dumpPluginRun(ctx, call, plugin, portName, kind, expectedSize, romPath, destPath, header, restoreData, saveLock, rc)
}

// dumpPluginBeginROM starts a ROM dump through a plugin. Called
// from the dump window's ROM button (which is only enabled when the
// plugin has the ROM capability).
func dumpPluginBeginROM(plugin *dumperPlugin, portName string) {
	if plugin == nil {
		return
	}
	dumpStartPluginKind(plugin, portName, dumpKindROM, 0, "", "", nil, nil, nil)
}

// dumpPluginBeginSave starts a save-data dump through a plugin.
// Shared validation with the built-in (dumpValidateSave): a ROM must
// be loaded and have save RAM. Returns false when the dump cannot
// start. Called from the dump window's save button and the plugin
// menu item.
func dumpPluginBeginSave(plugin *dumperPlugin, portName string) bool {
	if plugin == nil {
		return false
	}
	params, ok := dumpValidateSave()
	if !ok {
		return false
	}
	dumpStartPluginKind(plugin, portName, dumpKindSave, params.expected, params.romPath, params.destPath, params.header, nil, params.lock)
	return true
}

// dumpPluginBeginRestore starts a save-data restore through a
// plugin. Shared validation with the built-in
// (dumpValidateRestore): a ROM must be loaded, MBC6 restores are
// refused, saves/<rom>.sav must exist. Returns false when the
// restore cannot start. Called from the dump window's restore
// button and the plugin menu item.
func dumpPluginBeginRestore(plugin *dumperPlugin, portName string) bool {
	if plugin == nil {
		return false
	}
	params, ok := dumpValidateRestore()
	if !ok {
		return false
	}
	dumpStartPluginKind(plugin, portName, dumpKindRestore, len(params.save), params.romPath, params.destPath, params.header, params.save, params.lock)
	return true
}
