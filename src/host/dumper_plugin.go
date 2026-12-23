// Dumper plugins (dumper API v1, 0.8.3) — v4 header (sdk/dumper_plugin.h).
//
// The host loads plugins/dumper_*.dll at startup and shows one menu
// item per plugin. The DLL only talks to the device and hands back
// raw bytes; the host keeps all the save-protection machinery
// (header/size checks, RTC trailer, MBC6 rejection, save lock,
// backup, verify, main-thread .sav writing).
//
// This file is the platform-independent part (registry, version and
// table checks, systems matching, button visibility) so it is
// exercised on any OS. The Windows-only wiring (DLL loading, the dump
// window, the menu) is in dumper_windows.go / dumpwin.go / main.go,
// and the non-Windows loader stub is in dumper_unix.go.
//
// ------------------------------------------------------------------
// v3 -> v4 (2026-12-05, リコの方針): the API stays v1, but the shape
// widened from Game Boy-only to any system / any dumper (0.8.3 was
// not shipped yet, so v1 could still change):
//   - DumperInfo gained systems ("gb,gbc", "md", ...); 32 -> 40 bytes.
//     A DLL without systems is a v3 DLL and is refused at load
//     (DUMPER_INFO_HAS, dumperInfoHasSystems): calling it would crash,
//     because v3 functions take different arguments.
//   - hdr0150 is gone; each call takes a DumperCart (structSize,
//     system, header, headerSize, saveSize). gb/gbc headerSize is
//     0x150, md is 0x200.
//   - dumpRtc (MBC3's 5 bytes) became dumpClock (variable length:
//     buf/cap/size). gb is still 5 bytes.
//   - The fixed size caps are gone (no DUMPER_ROM_MAX /
//     DUMPER_SAVE_MAX): the host allocates generously and retries with
//     the *size the plugin returns on E_TOO_SMALL.
//   - DUMPER_CAP_RTC is now DUMPER_CAP_CLOCK (same value 0x04).
// The safety promises are unchanged (background thread only, the DLL
// owns its timeouts, only the host writes files, the save-protection
// machinery stays in the host).
//
// ------------------------------------------------------------------
// Call part (v4, 2026-12-05)
//
// The drivers below call a plugin's session functions through the
// dumperCaller interface (SyscallN on Windows, a fake in tests) and
// follow the built-in dumper's flow (dumper.go): save is open ->
// dumpSave -> (MBC3+TIMER) dumpClock -> close; restore is open ->
// dumpSave (backup) -> restoreSave -> dumpSave (verify) -> close.
// The host keeps the save-protection machinery (header/size checks,
// RTC trailer, MBC6 rejection, save lock, backup, verify,
// main-thread .sav writing) — the DLL only hands back raw bytes.
// A plugin button only starts a dump when the plugin has that
// capability (caps + DUMPER_HAS, dumperPluginButtons); the drivers
// themselves assume the function exists.
//
// Short tables are VALID v1 DLLs (Claude's correction, 2026-12-05):
// the API appends functions while staying v1, so the host must use
// DUMPER_HAS (dumperFuncsPresent) to decide which functions exist
// from structSize, and must NOT refuse a short table. Refusing one
// would break every old DLL when v1 later gains a function.

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// dumperAPIVersion is the dumper API version this host speaks
// (sdk/dumper_plugin.h DUMPER_API_VERSION). A DLL whose
// dumper_api_version() differs is not loaded.
const dumperAPIVersion = 1

// Dumper capabilities (sdk/dumper_plugin.h DUMPER_CAP_*).
const (
	dumperCapROM     = 0x01
	dumperCapSave    = 0x02
	dumperCapClock   = 0x04
	dumperCapRestore = 0x08
	dumperCapPort    = 0x10
	dumperCapFlash   = 0x20  // writeFlash (GB Memory free blocks, W1)
	dumperCapMap     = 0x40  // dumpMap (read-only)
	dumperCapMapW    = 0x80  // writeMap (W2 map registration)
	dumperCapRewrite = 0x100 // rewriteAll (GB Memory: erase the chip, write it whole)
)

// Dumper error codes (sdk/dumper_plugin.h DUMPER_E_*). A DLL sends the
// detailed message with host->log just before returning one.
const (
	dumperOK           = 0
	dumperENoDevice    = -1
	dumperENoCart      = -2
	dumperENoSave      = -3
	dumperECancelled   = -4
	dumperETimeout     = -5
	dumperETooSmall    = -6
	dumperEDevice      = -7
	dumperEUnsupported = -8
)

// dumperSession is an open device session (DumperSession* in C).
// Opaque: only the DLL knows what it is. 0 means "no session".
type dumperSession uintptr

// dumperHost is the Go side of the DumperHost callbacks
// (sdk/dumper_plugin.h). The plugin calls these while it runs; on
// Windows they are reached through the C callbacks
// (dumper_windows.go), in tests they are plain Go funcs. Kept for the
// v4 resume: DumperHost is unchanged in v4.
type dumperHost struct {
	state      *dumperCallState // per-session state (last log line)
	onProgress func(done, total int)
	onLog      func(line string)
	cancelled  func() bool
}

// dumperCallState is the per-session state the C callbacks dispatch
// through. One is created per dump session (background goroutine) and
// lives until the session closes; the goroutine holds the reference,
// so the DLL's callbacks (which only run during a DLL call on that
// goroutine's thread) always see a live object.
type dumperCallState struct {
	mu      sync.Mutex
	lastLog string // the log line of the current DLL call (reset per call)
	host    *dumperHost
}

// noteLog records a log line (already copied by the caller) as the
// current call's line.
func (s *dumperCallState) noteLog(line string) {
	s.mu.Lock()
	s.lastLog = line
	s.mu.Unlock()
}

// resetLog clears the current call's log line (called before each DLL call).
func (s *dumperCallState) resetLog() {
	s.mu.Lock()
	s.lastLog = ""
	s.mu.Unlock()
}

// lastLogLine returns the current call's log line ("" if it logged nothing).
func (s *dumperCallState) lastLogLine() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastLog
}

// dumperSink receives session events (progress, log, completion). The
// real sink is the global dumpSess (dumper.go); tests use a recording
// fake. It mirrors the dumpSession methods the drivers need, so the
// drivers stay platform-independent. Kept for the v4 resume.
type dumperSink interface {
	setDone(path, title string, err error)
	setPendingSave(save []byte, destPath, romPath string, lock *saveLock)
	onProgress(received, total int)
	onLog(line string)
	setVerified(v bool)
}

// dumperRunCtx bundles the drivers' Windows dependencies so the
// drivers stay platform-independent and testable on Linux. The real
// context (dumper_windows.go) wires sink=&dumpSess, saveROM to
// dumpSaveUnique, and log to logf; tests wire fakes. Kept for the v4
// resume.
type dumperRunCtx struct {
	sink    dumperSink
	saveROM func(rom []byte, title string) (string, error)
	log     func(format string, args ...any)
	// system is the menu-selected dump system ("" = no selection).
	// dumpPluginRun resolves it per kind with dumpEffectiveSystem
	// and passes it as DumperCart.system.
	system string
	// menuDir, when set, is the map/ folder where a dumped GB
	// Memory menu block is kept at dump time (muppiKeepMenu).
	menuDir string
}

// newDumperHost builds the callback host for one dump session. The
// progress/log callbacks feed the sink (so the dump window shows
// them); the log callback also records the line for the failure text
// (README ch. 3 item 1). Cancelled reads the session context, so the
// dump window's cancel button stops the DLL.
func newDumperHost(ctx context.Context, sink dumperSink) *dumperHost {
	st := &dumperCallState{}
	h := &dumperHost{state: st}
	st.host = h
	h.onProgress = func(done, total int) { sink.onProgress(done, total) }
	h.onLog = func(line string) {
		st.noteLog(line)
		sink.onLog(line)
	}
	h.cancelled = func() bool {
		select {
		case <-ctx.Done():
			return true
		default:
			return false
		}
	}
	return h
}

// dumperPlugin is one loaded dumper extension DLL. funcs holds the
// DUMPER_HAS result (open, close, dumpRom, dumpSave, dumpClock,
// restoreSave); api is the address of the DLL's DumperApi table, kept
// so the call part (v4 resume) can wrap the raw function pointers.
// The table itself is owned by the DLL and stays alive while the DLL
// is loaded.
type dumperPlugin struct {
	name        string // file base name, e.g. "dumper_cheapdumperjp.dll"
	path        string
	version     uint32 // dumper_api_version()
	dispName    string // dumper_info()->name, e.g. "CheapDumperJP"
	dispVersion string // dumper_info()->version, e.g. "1.0"
	caps        uint32 // DUMPER_CAP_*
	systems     string // DumperInfo.systems, e.g. "gb,gbc"; "" when the DLL has no systems field
	hasSystems  bool   // DUMPER_INFO_HAS(info, systems)
	funcs       [10]bool
	api         uintptr
}

// hasRom reports whether the plugin can dump ROMs (cap + function).
func (p *dumperPlugin) hasRom() bool { return p.caps&dumperCapROM != 0 && p.funcs[2] }

// hasSave reports whether the plugin can dump saves (cap + function).
func (p *dumperPlugin) hasSave() bool { return p.caps&dumperCapSave != 0 && p.funcs[3] }

// hasClock reports whether the plugin can dump the cartridge clock
// (cap + function). The clock rides on the save dump for carts that
// have one (MBC3+TIMER on gb); there is no separate clock button.
func (p *dumperPlugin) hasClock() bool { return p.caps&dumperCapClock != 0 && p.funcs[4] }

// hasRestore reports whether the plugin can restore saves (cap + function).
func (p *dumperPlugin) hasRestore() bool {
	return p.caps&dumperCapRestore != 0 && p.funcs[5]
}

// hasFlash reports whether the plugin can write flash (cap + function).
func (p *dumperPlugin) hasFlash() bool { return p.caps&dumperCapFlash != 0 && p.funcs[6] }

// hasMap reports whether the plugin can read the GB Memory map.
func (p *dumperPlugin) hasMap() bool { return p.caps&dumperCapMap != 0 && p.funcs[7] }

// hasMapW reports whether the plugin can write the GB Memory map
// (W2 registration checks this before writing anything).
func (p *dumperPlugin) hasMapW() bool { return p.caps&dumperCapMapW != 0 && p.funcs[8] }

// hasRewrite reports whether the plugin can erase a GB Memory
// cartridge whole and write it again (cap + function).
func (p *dumperPlugin) hasRewrite() bool { return p.caps&dumperCapRewrite != 0 && p.funcs[9] }

// hasPort reports whether the plugin needs a port (COM port or, for
// the fake plugin, its mode selector).
func (p *dumperPlugin) hasPort() bool { return p.caps&dumperCapPort != 0 }

// dumperPluginButtons returns which dump-window controls a plugin
// shows (ROM button, save button, restore button, port field), from
// its caps + DUMPER_HAS. The window frame (dumpwin.go) uses this so
// the decision is testable on Linux.
func dumperPluginButtons(p *dumperPlugin) (rom, save, restore, port bool) {
	if p == nil {
		return true, true, true, true
	}
	return p.hasRom(), p.hasSave(), p.hasRestore(), p.hasPort()
}

// dumperPluginByName returns the loaded plugin with the given file
// base name (case-insensitive), or nil.
func dumperPluginByName(plugins []*dumperPlugin, name string) *dumperPlugin {
	for _, p := range plugins {
		if p != nil && strings.EqualFold(p.name, name) {
			return p
		}
	}
	return nil
}

// ------------------------------------------------------------------ DUMPER_HAS / DUMPER_INFO_HAS

// DumperApi table offsets on 64-bit (sdk/dumper_plugin.h): apiVersion
// (4) + structSize (4), then 8-byte function pointers.
// sizeof(DumperApi) = 88 (56 before the 2026-12-18 append, 80 before 2026-12-19).
const (
	dumperApiOffOpen        = 8
	dumperApiOffClose       = 16
	dumperApiOffDumpRom     = 24
	dumperApiOffDumpSave    = 32
	dumperApiOffDumpClock   = 40
	dumperApiOffRestoreSave = 48
	// Appended 2026-12-18, order fixed with etc_Plug-in / Chibi:
	// writeFlash, dumpMap, writeMap. Never reorder or compact.
	dumperApiOffWriteFlash = 56
	dumperApiOffDumpMap    = 64
	dumperApiOffWriteMap   = 72
	// Appended 2026-12-19: rewriteAll.
	dumperApiOffRewriteAll = 80
	dumperApiSize          = 88
)

// dumperApiOffs lists the DumperApi function offsets in table order
// (open … rewriteAll); funcs[i] and the loader's pointers follow it.
var dumperApiOffs = []uintptr{dumperApiOffOpen, dumperApiOffClose, dumperApiOffDumpRom, dumperApiOffDumpSave, dumperApiOffDumpClock, dumperApiOffRestoreSave, dumperApiOffWriteFlash, dumperApiOffDumpMap, dumperApiOffWriteMap, dumperApiOffRewriteAll}

// dumperInfoSystemsOff is the offset of the systems field in
// DumperInfo (sdk/dumper_plugin.h): apiVersion(4) + structSize(4) +
// name(8) + version(8) + caps(4) + padding(4) = 32. sizeof(DumperInfo)
// is 40 in v4 (32 in v3, without systems).
const dumperInfoSystemsOff = 32

// dumperVersionOK reports whether a DLL's apiVersion is one this host loads.
func dumperVersionOK(v uint32) bool { return v == dumperAPIVersion }

// dumperFuncsPresent computes which DumperApi functions are usable
// from a table of structSize bytes (mirrors DUMPER_HAS: the function
// exists when structSize covers its 8-byte pointer). The order is
// open, close, dumpRom, dumpSave, dumpClock, restoreSave,
// writeFlash, dumpMap, writeMap, rewriteAll. A short
// table (structSize 40, up to dumpSave) is valid: the last two are
// false, and the host simply does not call them. The loader also
// ANDs each entry with the pointer being non-NULL (DUMPER_HAS checks
// that too); this function is the size half only.
func dumperFuncsPresent(structSize uint32) [10]bool {
	var out [10]bool
	for i, off := range dumperApiOffs {
		out[i] = uint32(off)+8 <= structSize
	}
	return out
}

// dumperInfoHasSystems mirrors DUMPER_INFO_HAS(info, systems): the
// DLL's DumperInfo has a systems field when its structSize covers it
// (40 bytes in v4). A v3 DLL (structSize 32) has none and is treated
// as gb (see dumperSystemsMatch).
func dumperInfoHasSystems(structSize uint32) bool {
	return structSize >= dumperInfoSystemsOff+8
}

// dumperInfoMinSize is the smallest valid DumperInfo (v3, 32 bytes:
// apiVersion + structSize + name + version + caps). A DLL whose info
// struct is shorter cannot be read safely, so the loader refuses it.
const dumperInfoMinSize = 32

// dumperApiMinSize is the smallest usable DumperApi table: apiVersion
// + structSize + open (16 bytes). Shorter than that, the table holds
// no function at all, so the loader refuses it.
const dumperApiMinSize = 16

// ------------------------------------------------------------------ systems

// dumperSystemsMatch reports whether a plugin serves the given system
// ("gb", "gbc", "md", ...). systems is the DLL's DumperInfo.systems
// ("gb,gbc"). A DLL without a systems field is refused at load
// (README ch. 3 item 7 — it is a v3 DLL), so hasSystems is always
// true for a loaded plugin; the false branch only exists for the
// tests. Matching is case-insensitive and ignores spaces around the
// commas.
func dumperSystemsMatch(systems string, hasSystems bool, system string) bool {
	if !hasSystems {
		return strings.EqualFold(system, "gb")
	}
	for _, s := range strings.Split(systems, ",") {
		if strings.EqualFold(strings.TrimSpace(s), system) {
			return true
		}
	}
	return false
}

// dumperPluginServesSystem reports whether a loaded plugin serves the
// given system (convenience wrapper over dumperSystemsMatch).
func dumperPluginServesSystem(p *dumperPlugin, system string) bool {
	if p == nil {
		return false
	}
	return dumperSystemsMatch(p.systems, p.hasSystems, system)
}

// ------------------------------------------------------------------
// dump system selection (0.8.7)
//
// The dump ("ROM吸い出し") menu lets the user pick the target
// system (gb, gbc, fc, sfc, md, msx, ...) from the systems the
// loaded dumper plugins serve. The choice is remembered in
// config.ini (dumpsystem=) and passed as DumperCart.system when a
// dump starts. For ROM dumps the header is not known yet, so the
// selection is used as-is; for save/clock/restore the selection
// only applies when it matches the loaded ROM (the save belongs to
// the loaded game).

// dumpSystemOrder is the canonical order for the menu: the Game
// Boy systems first, then the others the dumper API knows.
var dumpSystemOrder = []string{"gb", "gbc", "fc", "sfc", "md", "msx"}

// dumpSystemNames maps a system code to its menu label (Japanese;
// the menu passes it through L() for the English text). Unknown
// codes are shown as-is (dumpSystemLabel).
var dumpSystemNames = map[string]string{
	"gb":  "ゲームボーイ",
	"gbc": "ゲームボーイカラー",
	"fc":  "ファミコン",
	"sfc": "スーパーファミコン",
	"md":  "メガドライブ",
	"msx": "MSX",
}

// dumpSystemLabel returns the menu label for a system code.
func dumpSystemLabel(system string) string {
	if n, ok := dumpSystemNames[strings.ToLower(strings.TrimSpace(system))]; ok {
		return n
	}
	return system
}

// dumpSystemsList merges the systems of several plugins into one
// deduplicated list in canonical order (dumpSystemOrder first, then
// anything else alphabetically). Each entry is a plugin's
// DumperInfo.systems ("gb,gbc"). Codes are lowercased, so "GB" and
// "gb" are the same system.
func dumpSystemsList(systemsList []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, systems := range systemsList {
		for _, s := range strings.Split(systems, ",") {
			s = strings.ToLower(strings.TrimSpace(s))
			if s == "" || seen[s] {
				continue
			}
			seen[s] = true
			out = append(out, s)
		}
	}
	order := map[string]int{}
	for i, s := range dumpSystemOrder {
		order[s] = i
	}
	sort.Slice(out, func(i, j int) bool {
		oi, iOK := order[out[i]]
		oj, jOK := order[out[j]]
		if iOK && jOK {
			return oi < oj
		}
		if iOK {
			return true
		}
		if jOK {
			return false
		}
		return out[i] < out[j]
	})
	return out
}

// dumpEffectiveSystem returns the DumperCart.system for a dump.
// selected is the menu-selected system ("" = no selection). For ROM
// dumps the header is not known yet, so the selected system is used
// (default "gb"). For save/clock/restore the selected system is
// used only when it matches the loaded ROM's system; otherwise the
// loaded ROM's system (the save belongs to the loaded game). With
// no selection this is dumperCartFor's rule.
func dumpEffectiveSystem(header []byte, selected string, romDump bool) string {
	selected = strings.ToLower(strings.TrimSpace(selected))
	loaded := "gb"
	if gbIsCGB(header) {
		loaded = "gbc"
	}
	if romDump {
		if selected != "" {
			return selected
		}
		return loaded
	}
	if selected != "" && selected == loaded {
		return selected
	}
	return loaded
}

// dumperCartForSystem builds the cart arg for a dump with an
// explicitly chosen system (the menu selection). It is
// dumperCartFor with the system overridden.
func dumperCartForSystem(header []byte, saveSize int, system string) dumperCartArg {
	c := dumperCartFor(header, saveSize)
	c.system = system
	return c
}

// ------------------------------------------------------------------
// GBA-cartridge safety confirmation (0.8.7, Chibi dumper)
//
// The Chibi dumper (GBxCart RW v1.3, MusashiRipper MR_CHIBI) is
// normally 3.3 V and switches to 5 V only when MusashiGB selects
// GB. A GBA cartridge is 3.3 V, so 5 V can damage it, and the
// GBxCart RW has a shared slot that accepts both GB and GBA
// cartridges. The host therefore asks, before every GB/GBC dump,
// whether the inserted cartridge is NOT a GBA cartridge.
//
// gbaCheckSuppressed is the session-only "don't show again" flag: it
// lives in memory only and is never saved to config.ini, so the
// dialog shows again after MusashiGB restarts. The dialog UI itself
// is Windows-only (gbacheck_windows.go); this file holds only the
// decision, so it stays testable on Linux.

// gbaCheckSuppressed suppresses the GBA confirmation for the rest of
// this MusashiGB session (set when the user checks "don't show
// again" and answers Yes). Never persisted to config.ini.
var gbaCheckSuppressed bool

// dumpIsGBSystem reports whether a dump system is a Game Boy system
// (gb/gbc): only then does the dumper switch to 5 V, so only then
// is the GBA-cartridge confirmation needed. The code is normalised
// like dumpEffectiveSystem (lowercase, trimmed).
func dumpIsGBSystem(system string) bool {
	s := strings.ToLower(strings.TrimSpace(system))
	return s == "gb" || s == "gbc"
}

// gbaConfirmNeeded reports whether the GBA-cartridge confirmation
// dialog must be shown for a dump of the given system: a GB/GBC
// dump, unless the user already said "don't show again" this
// session. The user may swap cartridges between dumps, so the
// dialog is shown before every GB/GBC dump while not suppressed.
func gbaConfirmNeeded(system string) bool {
	return dumpIsGBSystem(system) && !gbaCheckSuppressed
}

// ------------------------------------------------------------------ extension DLL names

// isExtensionDLLName reports whether a DLL file name is a cartridge,
// dumper, filter or tool extension (cart_*.dll / dumper_*.dll /
// filter_*.dll / tool_*.dll), not an emulation core. The match is case-insensitive:
// Windows file names are case-insensitive, so Dumper_Fake.DLL is a
// dumper plugin too (Claude's note, 2026-12-05). loadPlugins uses
// this to skip extensions instead of logging a "not a plugin" error
// for each one.
func isExtensionDLLName(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasPrefix(lower, "cart_") || strings.HasPrefix(lower, "dumper_") || strings.HasPrefix(lower, "filter_") || strings.HasPrefix(lower, "tool_")
}

// dllFilesInDir returns the full paths of .dll files in dir whose
// lowercased names start with prefix, sorted by name. An empty prefix
// matches every .dll file. Go's filepath.Glob is case-sensitive even
// on Windows, so Glob("dumper_*.dll") misses Dumper_Fake.DLL; listing
// the directory and comparing lowercased names finds it (0.8.5).
// The three plugin loaders (loadPlugins, loadCartExts,
// loadDumperPlugins) all use this so a plugin is found whatever its
// name's case.
func dllFilesInDir(dir, prefix string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		lower := strings.ToLower(e.Name())
		if strings.HasPrefix(lower, prefix) && strings.HasSuffix(lower, ".dll") {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(out)
	return out
}

// ------------------------------------------------------------------ error text

// dumperErrText builds the error for a plugin failure code, using the
// log line that arrived just before the failure (README ch. 3 item 1:
// both plugins send the detailed message with host->log just before
// returning a negative code, and the host shows it in the message
// box). When the DLL sent no log line, a generic message names the
// code. Cancelled returns the sentinel so dumpTick stays silent.
// Kept for the v4 resume: the error codes are unchanged in v4.
func dumperErrText(code int, lastLog string) error {
	if lastLog != "" {
		if code == dumperECancelled {
			return errDumpCancelled
		}
		return errors.New(lastLog)
	}
	switch code {
	case dumperECancelled:
		return errDumpCancelled
	case dumperENoDevice:
		return errors.New("吸い出し機が見つかりません")
	case dumperENoCart:
		return errors.New("カートリッジが読み込めません")
	case dumperENoSave:
		return errors.New("このカートにセーブデータがありません")
	case dumperETimeout:
		return errors.New("吸い出し機からの応答がありません（時間切れ）")
	case dumperETooSmall:
		return errors.New("受け取る場所が足りません")
	case dumperEUnsupported:
		return errors.New("このカートではできません")
	default:
		return fmt.Errorf("吸い出し機からエラーが返されました（%d）", code)
	}
}

// ------------------------------------------------------------------
// Calling a plugin (v4)
//
// dumperCaller is the platform bridge that calls one plugin's
// session functions. The Windows implementation (dumper_windows.go)
// wraps the DLL's raw function pointers (SyscallN); tests use a
// fake. All methods take the session's dumperHost (for callbacks)
// and return the DLL's int code translated to Go: the bytes written
// (dumpRom/dumpSave/dumpClock) or written (restoreSave) on success,
// a *dumperTooSmallError on E_TOO_SMALL (so the driver can retry
// with a bigger buffer), or dumperErrText(code, lastLog) on any
// other negative code. open returns the session handle. close never
// fails.
type dumperCaller interface {
	open(h *dumperHost, port string) (dumperSession, error)
	close(s dumperSession)
	dumpRom(h *dumperHost, s dumperSession, cart dumperCartArg, buf []byte) (int, error)
	dumpSave(h *dumperHost, s dumperSession, cart dumperCartArg, buf []byte) (int, error)
	dumpClock(h *dumperHost, s dumperSession, cart dumperCartArg, buf []byte) (int, error)
	restoreSave(h *dumperHost, s dumperSession, cart dumperCartArg, data []byte) (int, error)
	writeFlash(h *dumperHost, s dumperSession, cart dumperCartArg, start uint32, data []byte) (int, error)
	dumpMap(h *dumperHost, s dumperSession, cart dumperCartArg, buf []byte) (int, error)
	writeMap(h *dumperHost, s dumperSession, cart dumperCartArg, data []byte) (int, error)
	rewriteAll(h *dumperHost, s dumperSession, cart dumperCartArg, flash, mapData []byte) (int, error)
}

// dumperCartArg is the Go-side DumperCart (sdk/dumper_plugin.h v4):
// which system the cart belongs to, the loaded ROM's header, and
// the expected save size. The Windows caller builds the C struct
// from it (keeping the system string and header alive for the
// call); the test fake reads it directly.
type dumperCartArg struct {
	system   string // "gb" or "gbc" (one of the plugin's systems)
	header   []byte // loaded ROM's first 0x150 bytes; nil for ROM dumps
	saveSize uint32 // expected save size (gbSRAMSize); 0 when unknown
}

// dumperCartFor builds the cart arg for a dump. header is the loaded
// ROM's first 0x150 bytes (nil for ROM dumps, where the header is
// not known yet). saveSize is the expected save size (0 for ROM
// dumps). The system is "gbc" when the header marks a CGB ROM, else
// "gb" (README ch. 3 item 8).
func dumperCartFor(header []byte, saveSize int) dumperCartArg {
	system := "gb"
	if gbIsCGB(header) {
		system = "gbc"
	}
	return dumperCartArg{system: system, header: header, saveSize: uint32(saveSize)}
}

// dumperTooSmallError is returned when a DLL call reports
// DUMPER_E_TOO_SMALL: the buffer was too small and need is the size
// the plugin wants. The driver retries with a bigger buffer (see
// dumperCallBuf). A plugin that answers cap+1 every time (the fake
// plugin's fake:small) would loop forever without the retry limit.
type dumperTooSmallError struct{ need uint32 }

func (e *dumperTooSmallError) Error() string {
	return fmt.Sprintf("受け取る場所が足りません（%d バイト必要）", e.need)
}

// Buffer sizes for plugin dumps (README ch. 3 item 6: v4 has no
// fixed caps; the host allocates generously and retries on
// E_TOO_SMALL with the size the plugin returns). Game Boy sizes:
// ROM 8 MiB (the largest GB ROM), save 0x108000 (MBC6: SRAM 32K +
// flash 1M), clock 256 bytes (HuC3, the largest clock).
const (
	dumperROMBufSize   = 8 << 20
	dumperSaveBufSize  = 0x108000
	dumperClockBufSize = 256
)

// dumperMaxBufRetries is how many times a driver retries a call
// after E_TOO_SMALL before giving up. A real plugin answers the
// true size once, so one retry is the normal case; the limit only
// stops a misbehaving plugin (fake:small answers cap+1 forever)
// from looping. 4 retries = 5 attempts total.
const dumperMaxBufRetries = 4

// dumperMaxBuf is the largest buffer a driver will allocate for one
// call (64 MiB). A plugin asking for more is misbehaving; the
// driver fails instead of allocating without bound.
const dumperMaxBuf = 64 << 20

// dumperCallBuf calls a DLL dump function with a buffer, retrying on
// E_TOO_SMALL. fn is called with the current buffer and returns the
// bytes written, or a *dumperTooSmallError carrying the size the
// plugin wants. The buffer starts at initial and grows to need on
// each retry. It returns the written bytes, or an error (a
// non-TOO_SMALL error, the retry limit, a need that does not grow
// the buffer, or a need past dumperMaxBuf).
func dumperCallBuf(initial int, fn func(buf []byte) (int, error)) ([]byte, error) {
	cap_ := initial
	for attempt := 0; ; attempt++ {
		buf := make([]byte, cap_)
		n, err := fn(buf)
		if err == nil {
			return buf[:n], nil
		}
		var tooSmall *dumperTooSmallError
		if !errors.As(err, &tooSmall) {
			return nil, err
		}
		if attempt >= dumperMaxBufRetries {
			return nil, fmt.Errorf("受け取る場所が足りません（%d バイト必要ですが、%d 回のやり直しでも足りません）", tooSmall.need, dumperMaxBufRetries)
		}
		need := int(tooSmall.need)
		if need <= cap_ {
			return nil, fmt.Errorf("吸い出し機が正しい大きさを返しません（必要 %d バイト、確保 %d バイト）", need, cap_)
		}
		if need > dumperMaxBuf {
			return nil, fmt.Errorf("吸い出し機が大きすぎる場所を求めています（%d バイト）", need)
		}
		cap_ = need
	}
}

// dumpPluginRunROM runs a ROM dump through a plugin: dumpRom on the
// open session, retrying on E_TOO_SMALL. The cart has no header (it
// is not known yet); the system is the menu-selected one
// (dumpEffectiveSystem, romDump=true). The caller (dumpPluginRun)
// validates the header and saves the ROM, mirroring dumpRun.
func dumpPluginRunROM(call dumperCaller, sess dumperSession, host *dumperHost, system string) ([]byte, error) {
	cart := dumperCartForSystem(nil, 0, dumpEffectiveSystem(nil, system, true))
	return dumperCallBuf(dumperROMBufSize, func(buf []byte) (int, error) {
		return call.dumpRom(host, sess, cart, buf)
	})
}

// dumpPluginRunSave runs a save dump through a plugin: dumpSave on
// the open session, then (MBC3+TIMER) dumpClock, mirroring
// dumpRunSave. It returns the dumped bytes (nil on failure, with the
// session already marked done). It does NOT write the .sav or touch
// the core: dumpTick does that on the main thread (via the pending
// save handed over by dumpPluginRun).
func dumpPluginRunSave(call dumperCaller, p *dumperPlugin, sess dumperSession, host *dumperHost, expectedSize int, destPath string, header []byte, system string, rc *dumperRunCtx) []byte {
	sink := rc.sink
	// The save belongs to the loaded game: the selected system is
	// used only when it matches the loaded ROM's system.
	cart := dumperCartForSystem(header, expectedSize, dumpEffectiveSystem(header, system, false))
	save, err := dumperCallBuf(dumperSaveBufSize, func(buf []byte) (int, error) {
		return call.dumpSave(host, sess, cart, buf)
	})
	if err != nil {
		rc.log("dump plugin: save session failed: %v", err)
		sink.setDone("", "", err)
		return nil
	}
	// MBC7: the header cannot tell a 256-byte EEPROM from a 512-byte
	// one (gbSRAMSize guesses 512), and the plugin already accepts
	// either size. Accept either here too (acceptSaveSize), or this
	// check rejects a valid 256-byte save (same as dumpRunSave).
	if len(save) == 0 || !acceptSaveSize(header, expectedSize, len(save)) {
		rc.log("dump plugin: save size mismatch %d != %d", len(save), expectedSize)
		sink.setDone("", "", fmt.Errorf("セーブデータのサイズが合いません（受信 %d バイト、想定 %d バイト）。古いファームウェアはセーブ吸い出しに対応しておらず ROM を送っている可能性があります。Arduino のファームウェアを更新してください", len(save), expectedSize))
		return nil
	}
	// Clock carts (MBC3+TIMER incl. MBC30, HuC3, TAMA5): dump the
	// clock on the same open session and append the trailer the
	// core expects (48 / 264 / 80 bytes, dumpClockTrailer). A
	// failed clock dump is not fatal: the save is still
	// written without the trailer (the in-game clock restarts, same
	// as after a restore). No clock function (short table) means no
	// trailer, same as a cart without a clock.
	if gbHasRTC(header) && p.hasClock() {
		clock, err := dumperCallBuf(dumperClockBufSize, func(buf []byte) (int, error) {
			return call.dumpClock(host, sess, cart, buf)
		})
		if err != nil {
			rc.log("dump plugin: clock dump failed, saving without clock: %v", err)
		} else if trailer, err := dumpClockTrailer(header, clock, time.Now().Unix()); err != nil {
			rc.log("dump plugin: RTC trailer build failed: %v", err)
		} else {
			save = append(save, trailer...)
			sink.onProgress(len(save), len(save))
			rc.log("dump plugin: clock dumped: %d bytes, trailer %d bytes (.sav is %d bytes)", len(clock), len(trailer), len(save))
		}
	}
	rc.log("dump plugin: save received %d bytes; writing %s on the main thread", len(save), destPath)
	return save
}

// dumpPluginRunRestore runs a save restore through a plugin: three
// steps back to back on the same open session (mirroring
// dumpRunRestore, which does three sessions on the same open port):
//  1. Retreat: dump the cartridge's current save and store it as
//     saves/<rom>.sav.bak. If this fails the restore never starts —
//     never overwrite a cart save that cannot be backed up.
//  2. Restore: send the .sav bytes (RTC trailer already stripped) to
//     the cart.
//  3. Verify (mandatory): dump the save again and compare every byte
//     with what was sent, using restoreSave's *written length (MBC7
//     can be 256). On mismatch the re-dumped bytes are kept as
//     <dest>.verify and the restore is reported as failed.
//
// It marks the session done on every path.
func dumpPluginRunRestore(call dumperCaller, sess dumperSession, host *dumperHost, header, save []byte, romPath, destPath string, system string, rc *dumperRunCtx) {
	sink := rc.sink
	// The backup dumpSave uses the header-derived expected size
	// (what the cart actually holds); fall back to the .sav length
	// when the header does not give one (it was already validated
	// by dumpValidateRestore, so this is only a safety net).
	expected, ok := gbSRAMSize(header)
	if !ok {
		expected = len(save)
	}
	// The save belongs to the loaded game: the selected system is
	// used only when it matches the loaded ROM's system.
	cart := dumperCartForSystem(header, expected, dumpEffectiveSystem(header, system, false))
	// 1. Retreat: the cart's current save -> .sav.bak.
	backup, err := dumperCallBuf(dumperSaveBufSize, func(buf []byte) (int, error) {
		return call.dumpSave(host, sess, cart, buf)
	})
	if err != nil {
		rc.log("dump plugin: restore backup dump failed: %v", err)
		sink.setDone("", "", fmt.Errorf("退避のためのセーブ吸い出しに失敗したため、書き戻しを開始しませんでした。%v", err))
		return
	}
	bakPath := destPath + ".bak"
	if err := os.WriteFile(bakPath, backup, 0644); err != nil {
		rc.log("dump plugin: restore backup save failed: %v", err)
		sink.setDone("", "", fmt.Errorf("カートのセーブの退避（%s への保存）に失敗したため、書き戻しを開始しませんでした: %v", bakPath, err))
		return
	}
	rc.log("dump plugin: restore backed up cart save to %s (%d bytes)", bakPath, len(backup))
	// 2. Restore.
	sent, err := call.restoreSave(host, sess, cart, save)
	if err != nil {
		rc.log("dump plugin: restore session failed: %v", err)
		sink.setDone("", "", err)
		return
	}
	// 3. Verify by re-dumping and comparing every byte. For MBC7
	// the re-dump size is the device's 256/512 total, which is the
	// same size the restore confirmed (sent).
	verify, err := dumperCallBuf(dumperSaveBufSize, func(buf []byte) (int, error) {
		return call.dumpSave(host, sess, cart, buf)
	})
	if err != nil {
		rc.log("dump plugin: restore verify dump failed: %v", err)
		sink.setDone("", "", fmt.Errorf("書き戻しは完了しましたが、確認のための再吸い出しに失敗しました（%v）。カートのセーブが正しく書けたか確認できていません。退避したセーブは %s にあります", err, bakPath))
		return
	}
	if len(verify) != sent || !bytes.Equal(verify, save[:sent]) {
		verifyPath := destPath + ".verify"
		_ = os.WriteFile(verifyPath, verify, 0644)
		rc.log("dump plugin: restore verify mismatch (re-dumped %d bytes, sent %d bytes)", len(verify), sent)
		sink.setDone("", "", fmt.Errorf("書き戻し後の確認で不一致がありました（送信 %d バイト、再吸い出し %d バイト）。カートのセーブが正しく書けていない可能性があります。再吸い出したデータは %s に残してあります。退避したセーブは %s にあります", sent, len(verify), verifyPath, bakPath))
		return
	}
	base := strings.TrimSuffix(filepath.Base(romPath), filepath.Ext(romPath))
	rc.log("dump plugin: restored %s (%d bytes, verified)", destPath, sent)
	sink.setVerified(true)
	sink.setDone(destPath, base, nil)
}

// dumpPluginRun is the plugin dump goroutine (mirrors dumpRun): it
// opens the session, runs the kind's driver, closes the session,
// and marks the session done. The save lock is held for the whole
// session and released on every return path (for save dumps it
// moves with the pending save to the main thread, like dumpRun).
func dumpPluginRun(ctx context.Context, call dumperCaller, p *dumperPlugin, port string, kind dumpKind, expectedSize int, romPath, destPath string, header []byte, restoreData []byte, saveLock *saveLock, rc *dumperRunCtx) {
	defer func() {
		if saveLock != nil {
			saveLock.Release()
		}
	}()
	sink := rc.sink
	host := newDumperHost(ctx, sink)
	sess, err := call.open(host, port)
	if err != nil {
		rc.log("dump plugin: open failed: %v", err)
		sink.setDone("", "", err)
		return
	}
	defer call.close(sess)
	switch kind {
	case dumpKindSave:
		if save := dumpPluginRunSave(call, p, sess, host, expectedSize, destPath, header, rc.system, rc); save != nil {
			// The main thread writes the .sav (dumpTick); the save
			// lock stays held until then, so it moves with the bytes.
			sink.setPendingSave(save, destPath, romPath, saveLock)
			saveLock = nil // not released by the deferred func
			base := strings.TrimSuffix(filepath.Base(romPath), filepath.Ext(romPath))
			sink.setDone(destPath, base, nil)
		}
		return
	case dumpKindRestore:
		dumpPluginRunRestore(call, sess, host, header, restoreData, romPath, destPath, rc.system, rc)
		return
	default: // ROM
		rom, err := dumpPluginRunROM(call, sess, host, rc.system)
		if err != nil {
			rc.log("dump plugin: ROM session failed: %v", err)
			sink.setDone("", "", err)
			return
		}
		// The device does not stop on a bad cart (it only logs
		// "HEADER CHECKSUM ERROR"), so the host validates here.
		if err := validateGBHeader(rom); err != nil {
			rc.log("dump plugin: header validation failed: %v", err)
			sink.setDone("", "", fmt.Errorf("吸い出したデータが正しいROMではありません。%v", err))
			return
		}
		// Defence in depth with the session's COMPLETE length check
		// — a short dump must never be saved. For MMM01 the header
		// at the start belongs to the first game, so the size comes
		// from the real header in the last 32 KB (gbROMSizeForDump).
		if sz, ok := gbROMSizeForDump(rom); ok && len(rom) != sz {
			rc.log("dump plugin: ROM length mismatch %d != %d", len(rom), sz)
			sink.setDone("", "", fmt.Errorf("受信サイズがヘッダの ROM サイズと合いません（受信 %d バイト、想定 %d バイト）。吸い出しが途中で止まっている可能性があります", len(rom), sz))
			return
		}
		title := gbTitle(rom)
		path, err := rc.saveROM(rom, title)
		if err != nil {
			rc.log("dump plugin: save failed: %v", err)
			sink.setDone("", "", fmt.Errorf("ROMの保存に失敗しました: %v", err))
			return
		}
		rc.log("dump plugin: saved %s (%d bytes, title %q)", path, len(rom), title)
		// GB Memory: keep the menu block (+map) in the map/
		// folder at dump time, for a later delete/replace that
		// must erase sector 0. Keeping it must not fail the dump.
		if rc.menuDir != "" && isGBMemoryMenuDump(rom) {
			var mapData []byte
			if p.hasMap() {
				cart := dumperCartForSystem(nil, 0, "gb")
				if md, err := dumperCallBuf(muppiMapSize, func(buf []byte) (int, error) {
					return call.dumpMap(host, sess, cart, buf)
				}); err == nil && len(md) == muppiMapSize {
					mapData = md
				} else {
					rc.log("dump plugin: menu map read failed, keeping menu only: %v", err)
				}
			}
			if kept, err := muppiKeepMenu(rom, mapData, rc.menuDir, time.Now()); err != nil {
				rc.log("dump plugin: keeping GB Memory menu failed: %v", err)
			} else {
				rc.log("dump plugin: kept GB Memory menu %s", kept)
			}
		}
		sink.setDone(path, title, nil)
	}
}
