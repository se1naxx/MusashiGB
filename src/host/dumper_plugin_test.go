// Tests for the dumper plugin call part (dumper_plugin.go, v4).
// Platform-independent: the drivers are driven through a fake
// dumperCaller that mirrors dumper_fake.c (same modes, same
// answers). The real DLLs are exercised on Windows
// (dumper_plugin_windows_test.go).

package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// ------------------------------------------------------------------
// fake caller (mirrors dumper_fake.c)

// fakeDumperCaller simulates one fake plugin DLL (dumper_fake.c) for
// the platform-independent drivers. The mode is the port name
// ("fake:ok", "fake:mbc7", ...). It records the call order and the
// carts it was given. The fake cart's save (cartData) starts as
// 0x5A ^ i (like the C fake) and is overwritten by restores, so a
// restore followed by a dump returns the restored bytes.
type fakeDumperCaller struct {
	mode     string
	calls    []string
	carts    []dumperCartArg
	cartData []byte
	opened   bool
	closed   int
}

func newFakeDumperCaller() *fakeDumperCaller {
	cart := make([]byte, 0x108000)
	for i := range cart {
		cart[i] = byte(0x5A ^ i)
	}
	return &fakeDumperCaller{cartData: cart}
}

func (f *fakeDumperCaller) failLog(h *dumperHost, line string, code int) error {
	h.onLog(line)
	return dumperErrText(code, h.state.lastLogLine())
}

func (f *fakeDumperCaller) systemOK(h *dumperHost, cart dumperCartArg) error {
	if cart.system != "gb" && cart.system != "gbc" {
		return f.failLog(h, "偽：この機種には対応していません", dumperEUnsupported)
	}
	return nil
}

// commonFail mirrors the C fake's common_fail: timeout / device /
// cancel. Cancel checks the host's cancelled callback (the context).
func (f *fakeDumperCaller) commonFail(h *dumperHost) error {
	switch f.mode {
	case "fake:timeout":
		return f.failLog(h, "偽：機器からの応答がありません（時間切れ）", dumperETimeout)
	case "fake:device":
		return f.failLog(h, "偽：機器からエラーが返されました: FAKE ERROR", dumperEDevice)
	case "fake:cancel":
		if h.cancelled() {
			return f.failLog(h, "偽：中止されました", dumperECancelled)
		}
		return f.failLog(h, "偽：中止されないまま 10 秒たちました", dumperETimeout)
	}
	return nil
}

var fakeDumperModes = map[string]bool{
	"fake:ok": true, "fake:nodevice": true, "fake:nocart": true,
	"fake:nosave": true, "fake:timeout": true, "fake:device": true,
	"fake:cancel": true, "fake:small": true, "fake:mbc7": true,
	"fake:verifybad": true, "fake:rtcfail": true, "fake:slow": true,
	"fake:badrom": true,
}

func (f *fakeDumperCaller) open(h *dumperHost, port string) (dumperSession, error) {
	h.state.resetLog()
	f.calls = append(f.calls, "open")
	if f.opened {
		return 0, f.failLog(h, "偽：すでに開かれています", dumperEDevice)
	}
	if !fakeDumperModes[port] {
		return 0, f.failLog(h, "偽：知らないポート名です（fake:ok などを使ってください）", dumperENoDevice)
	}
	if port == "fake:nodevice" {
		return 0, f.failLog(h, "偽：吸い出し機が見つかりません", dumperENoDevice)
	}
	f.mode = port
	f.opened = true
	h.onLog("偽：機器を認識しました: FAKE_V1")
	return dumperSession(1), nil
}

func (f *fakeDumperCaller) close(s dumperSession) {
	f.calls = append(f.calls, "close")
	f.opened = false
	f.closed++
}

func (f *fakeDumperCaller) checkOpen(h *dumperHost) error {
	if !f.opened {
		return f.failLog(h, "偽：開かれていません", dumperENoDevice)
	}
	return nil
}

func (f *fakeDumperCaller) dumpRom(h *dumperHost, s dumperSession, cart dumperCartArg, buf []byte) (int, error) {
	h.state.resetLog()
	f.calls = append(f.calls, "dumpRom")
	f.carts = append(f.carts, cart)
	if err := f.checkOpen(h); err != nil {
		return 0, err
	}
	if err := f.systemOK(h, cart); err != nil {
		return 0, err
	}
	if err := f.commonFail(h); err != nil {
		return 0, err
	}
	if f.mode == "fake:nocart" {
		return 0, f.failLog(h, "偽：カセットが読めません", dumperENoCart)
	}
	rom := makeFakeROM(f.mode == "fake:badrom")
	if f.mode == "fake:small" || len(buf) < len(rom) {
		need := len(rom)
		if f.mode == "fake:small" {
			need = len(buf) + 1
		}
		return 0, &dumperTooSmallError{need: uint32(need)}
	}
	copy(buf, rom)
	return len(rom), nil
}

func (f *fakeDumperCaller) dumpSave(h *dumperHost, s dumperSession, cart dumperCartArg, buf []byte) (int, error) {
	h.state.resetLog()
	f.calls = append(f.calls, "dumpSave")
	f.carts = append(f.carts, cart)
	if err := f.checkOpen(h); err != nil {
		return 0, err
	}
	if err := f.systemOK(h, cart); err != nil {
		return 0, err
	}
	if err := f.commonFail(h); err != nil {
		return 0, err
	}
	if f.mode == "fake:nocart" {
		return 0, f.failLog(h, "偽：カセットが読めません", dumperENoCart)
	}
	expected := int(cart.saveSize)
	if f.mode == "fake:nosave" || expected == 0 {
		return 0, f.failLog(h, "偽：カセットにセーブデータ（SRAM）がありません", dumperENoSave)
	}
	n := expected
	if f.mode == "fake:mbc7" {
		n = 256
	}
	if n > len(f.cartData) {
		n = len(f.cartData)
	}
	if f.mode == "fake:small" || len(buf) < n {
		need := n
		if f.mode == "fake:small" {
			need = len(buf) + 1
		}
		return 0, &dumperTooSmallError{need: uint32(need)}
	}
	copy(buf, f.cartData[:n])
	return n, nil
}

func (f *fakeDumperCaller) dumpClock(h *dumperHost, s dumperSession, cart dumperCartArg, buf []byte) (int, error) {
	h.state.resetLog()
	f.calls = append(f.calls, "dumpClock")
	f.carts = append(f.carts, cart)
	if err := f.checkOpen(h); err != nil {
		return 0, err
	}
	if err := f.systemOK(h, cart); err != nil {
		return 0, err
	}
	if err := f.commonFail(h); err != nil {
		return 0, err
	}
	if f.mode == "fake:rtcfail" {
		return 0, f.failLog(h, "偽：機器からエラーが返されました: No RTC", dumperEDevice)
	}
	// The clock shape follows the cart type, like a real plugin:
	// HuC3 256 nibble bytes, TAMA5 72 bytes, MBC3 5 register bytes.
	n := 5
	if len(cart.header) > 0x147 {
		switch cart.header[0x147] {
		case 0xFE:
			n = 256
		case 0xFD:
			n = 72
		}
	}
	if len(buf) < n {
		return 0, &dumperTooSmallError{need: uint32(n)}
	}
	if n == 5 {
		copy(buf, []byte{45, 59, 23, 0x2C, 0x01}) // 23:59:45、300 日目
	} else {
		for i := 0; i < n; i++ {
			buf[i] = byte(i)
		}
	}
	return n, nil
}

func (f *fakeDumperCaller) restoreSave(h *dumperHost, s dumperSession, cart dumperCartArg, data []byte) (int, error) {
	h.state.resetLog()
	f.calls = append(f.calls, "restoreSave")
	f.carts = append(f.carts, cart)
	if err := f.checkOpen(h); err != nil {
		return 0, err
	}
	if err := f.systemOK(h, cart); err != nil {
		return 0, err
	}
	if len(cart.header) >= 0x150 && cart.header[0x147] == 32 {
		return 0, f.failLog(h, "偽：MBC6 の書き戻しは未対応です", dumperEUnsupported)
	}
	if err := f.commonFail(h); err != nil {
		return 0, err
	}
	if f.mode == "fake:nosave" {
		return 0, f.failLog(h, "偽：機器からエラーが返されました: Cart has no SRAM", dumperENoSave)
	}
	if len(data) == 0 {
		return 0, f.failLog(h, "偽：書き戻すセーブデータが空です", dumperEDevice)
	}
	n := len(data)
	if f.mode == "fake:mbc7" && n > 256 {
		n = 256
	}
	if n > len(f.cartData) {
		n = len(f.cartData)
	}
	copy(f.cartData, data[:n])
	if f.mode == "fake:verifybad" {
		f.cartData[n/2] ^= 0x01
	}
	return n, nil
}

// makeFakeROM builds the 32 KB ROM the fake plugin returns
// (dumper_fake.c f_dump_rom): bytes i*7+3, a valid header with a
// generated logo-area pattern (no logo copy is kept), title
// "FAKEDUMPER", cart type 0, ROM size 0, and computed checksums.
// badLogo zeroes the logo area (fake:badrom).
func makeFakeROM(badLogo bool) []byte {
	n := 32 * 1024
	rom := make([]byte, n)
	for i := range rom {
		rom[i] = byte(i*7 + 3)
	}
	rom[0x100] = 0
	rom[0x101] = 0xC3
	rom[0x102] = 0x50
	rom[0x103] = 0x01
	if badLogo {
		for i := 0x104; i < 0x134; i++ {
			rom[i] = 0
		}
	} else {
		fillTestLogoArea(rom)
	}
	// Zero the title / manufacturer area so the title is exactly
	// "FAKEDUMPER" (the i*7+3 pattern would otherwise leak into
	// gbTitle's 16-byte read).
	for i := 0x134; i <= 0x14C; i++ {
		rom[i] = 0
	}
	copy(rom[0x134:], []byte("FAKEDUMPER"))
	rom[0x147] = 0x00
	rom[0x148] = 0x00
	rom[0x149] = 0x00
	rom[0x14A] = 1
	rom[0x14B] = 0x33
	rom[0x14D] = gbHeaderChecksum(rom)
	var gs uint16
	for i := 0; i < n; i++ {
		if i != 0x14E && i != 0x14F {
			gs += uint16(rom[i])
		}
	}
	rom[0x14E] = byte(gs >> 8)
	rom[0x14F] = byte(gs)
	return rom
}

// recDumperSink records what the drivers hand to the sink.
type recDumperSink struct {
	donePath, doneTitle string
	doneErr             error
	doneCalled          bool
	pendingSave         []byte
	pendingDest         string
	pendingRom          string
	pendingLock         *saveLock
	progress            [][2]int
	logs                []string
	verified            bool
}

func (s *recDumperSink) setDone(path, title string, err error) {
	s.donePath, s.doneTitle, s.doneErr = path, title, err
	s.doneCalled = true
}

func (s *recDumperSink) setPendingSave(save []byte, destPath, romPath string, lock *saveLock) {
	s.pendingSave, s.pendingDest, s.pendingRom, s.pendingLock = save, destPath, romPath, lock
}

func (s *recDumperSink) onProgress(received, total int) {
	s.progress = append(s.progress, [2]int{received, total})
}

func (s *recDumperSink) onLog(line string) { s.logs = append(s.logs, line) }

func (s *recDumperSink) setVerified(v bool) { s.verified = v }

// testPlugin builds a dumperPlugin for driver tests. full has all
// six functions; short has only up to dumpSave (no clock/restore).
func testPlugin(full bool) *dumperPlugin {
	p := &dumperPlugin{
		name: "dumper_fake.dll", dispName: "FakeDumper", dispVersion: "1.1",
		caps:    dumperCapROM | dumperCapSave | dumperCapPort,
		systems: "gb,gbc", hasSystems: true,
	}
	if full {
		p.caps |= dumperCapClock | dumperCapRestore
		p.funcs = [10]bool{true, true, true, true, true, true}
	} else {
		p.funcs = [10]bool{true, true, true, true, false, false}
	}
	return p
}

// testRunCtx builds the drivers' context for tests: the recording
// sink, a saveROM that writes into romDir, and a log that goes to
// the test log.
func testRunCtx(t *testing.T, sink *recDumperSink, romDir string) *dumperRunCtx {
	t.Helper()
	return &dumperRunCtx{
		sink: sink,
		saveROM: func(rom []byte, title string) (string, error) {
			path := filepath.Join(romDir, sanitizeROMName(title)+".gb")
			if err := os.WriteFile(path, rom, 0644); err != nil {
				return "", err
			}
			return path, nil
		},
		log: func(format string, args ...any) { t.Logf(format, args...) },
	}
}

// runPlugin is a helper: drive dumpPluginRun synchronously (not in
// a goroutine) with the fake caller and return the sink.
func runPlugin(t *testing.T, call *fakeDumperCaller, p *dumperPlugin, port string, kind dumpKind, expectedSize int, romPath, destPath string, header []byte, restoreData []byte) (*recDumperSink, *dumperRunCtx) {
	t.Helper()
	return runPluginSystem(t, call, p, port, kind, expectedSize, romPath, destPath, header, restoreData, "")
}

// runPluginSystem is runPlugin with the menu-selected dump system
// (rc.system): "" keeps the old behaviour (the loaded ROM's
// system, or "gb" for a ROM dump).
func runPluginSystem(t *testing.T, call *fakeDumperCaller, p *dumperPlugin, port string, kind dumpKind, expectedSize int, romPath, destPath string, header []byte, restoreData []byte, system string) (*recDumperSink, *dumperRunCtx) {
	t.Helper()
	sink := &recDumperSink{}
	romDir := t.TempDir()
	rc := testRunCtx(t, sink, romDir)
	rc.system = system
	dumpPluginRun(context.Background(), call, p, port, kind, expectedSize, romPath, destPath, header, restoreData, nil, rc)
	return sink, rc
}

func assertCalls(t *testing.T, call *fakeDumperCaller, wantClose int, want ...string) {
	t.Helper()
	got := strings.Join(call.calls, ",")
	wantS := strings.Join(want, ",")
	if got != wantS {
		t.Errorf("calls = %q, want %q", got, wantS)
	}
	if call.closed != wantClose {
		t.Errorf("close called %d times, want %d", call.closed, wantClose)
	}
}

func (f *fakeDumperCaller) writeFlash(h *dumperHost, s dumperSession, cart dumperCartArg, start uint32, data []byte) (int, error) {
	f.calls = append(f.calls, "writeFlash")
	return 0, f.failLog(h, "偽：書き込みは未対応です", dumperEUnsupported)
}

func (f *fakeDumperCaller) dumpMap(h *dumperHost, s dumperSession, cart dumperCartArg, buf []byte) (int, error) {
	f.calls = append(f.calls, "dumpMap")
	return 0, f.failLog(h, "偽：地図は未対応です", dumperEUnsupported)
}

func (f *fakeDumperCaller) writeMap(h *dumperHost, s dumperSession, cart dumperCartArg, data []byte) (int, error) {
	f.calls = append(f.calls, "writeMap")
	return 0, f.failLog(h, "偽：地図書き込みは未対応です", dumperEUnsupported)
}

func (f *fakeDumperCaller) rewriteAll(h *dumperHost, s dumperSession, cart dumperCartArg, flash, mapData []byte) (int, error) {
	f.calls = append(f.calls, "rewriteAll")
	return 0, f.failLog(h, "偽：書き直しは未対応です", dumperEUnsupported)
}

// ------------------------------------------------------------------
// registry / table / systems / buttons / error text

func TestDumperFuncsPresent(t *testing.T) {
	full := dumperFuncsPresent(56)
	for i, want := range [10]bool{true, true, true, true, true, true} {
		if full[i] != want {
			t.Errorf("full funcs[%d] = %v, want %v", i, full[i], want)
		}
	}
	// Short table (structSize 40, up to dumpSave): the last two are
	// absent, and the host must still load the DLL.
	short := dumperFuncsPresent(40)
	for i, want := range [10]bool{true, true, true, true, false, false} {
		if short[i] != want {
			t.Errorf("short funcs[%d] = %v, want %v", i, short[i], want)
		}
	}
	if got := dumperFuncsPresent(0); got != [10]bool{} {
		t.Errorf("empty funcs = %v, want all false", got)
	}
}

func TestDumperInfoHasSystems(t *testing.T) {
	if !dumperInfoHasSystems(40) {
		t.Error("structSize 40 should have systems")
	}
	if dumperInfoHasSystems(32) {
		t.Error("structSize 32 (v3) should not have systems")
	}
}

func TestDumperSystemsMatch(t *testing.T) {
	cases := []struct {
		systems string
		has     bool
		system  string
		want    bool
	}{
		{"gb,gbc", true, "gb", true},
		{"gb,gbc", true, "gbc", true},
		{"gb,gbc", true, "GB", true},   // case-insensitive
		{"gb, gbc", true, "gbc", true}, // spaces around commas
		{"gb,gbc", true, "md", false},
		{"md", true, "gb", false},
		{"md", true, "md", true},
		{"", false, "gb", true},   // no systems field: treated as gb
		{"", false, "gbc", false}, // ... but not as gbc
		{"", false, "md", false},
	}
	for _, c := range cases {
		if got := dumperSystemsMatch(c.systems, c.has, c.system); got != c.want {
			t.Errorf("dumperSystemsMatch(%q, %v, %q) = %v, want %v", c.systems, c.has, c.system, got, c.want)
		}
	}
	// The plugin wrapper.
	p := &dumperPlugin{systems: "gb,gbc", hasSystems: true}
	if !dumperPluginServesSystem(p, "gb") || !dumperPluginServesSystem(p, "gbc") || dumperPluginServesSystem(p, "md") {
		t.Error("dumperPluginServesSystem wrong for gb,gbc plugin")
	}
	if dumperPluginServesSystem(nil, "gb") {
		t.Error("nil plugin should serve nothing")
	}
}

func TestDumperPluginButtons(t *testing.T) {
	rom, save, restore, port := dumperPluginButtons(nil)
	if !rom || !save || !restore || !port {
		t.Errorf("nil plugin buttons = %v %v %v %v, want all true", rom, save, restore, port)
	}
	full := testPlugin(true)
	rom, save, restore, port = dumperPluginButtons(full)
	if !rom || !save || !restore || !port {
		t.Errorf("full plugin buttons = %v %v %v %v, want all true", rom, save, restore, port)
	}
	short := testPlugin(false)
	rom, save, restore, port = dumperPluginButtons(short)
	if !rom || !save || restore || !port {
		t.Errorf("short plugin buttons = %v %v %v %v, want true true false true", rom, save, restore, port)
	}
	// Caps without the function: the button stays hidden even when
	// the cap is set (DUMPER_HAS).
	noFn := testPlugin(true)
	noFn.funcs[2] = false
	if rom, _, _, _ := dumperPluginButtons(noFn); rom {
		t.Error("ROM button should hide when dumpRom is absent")
	}
}

func TestDumperErrText(t *testing.T) {
	// The log line just before the failure wins (README ch. 3 item 1).
	if got := dumperErrText(dumperEDevice, "偽：機器からエラーが返されました: FAKE ERROR"); got.Error() != "偽：機器からエラーが返されました: FAKE ERROR" {
		t.Errorf("errText with log = %q", got.Error())
	}
	// Cancel returns the sentinel even with a log line.
	if got := dumperErrText(dumperECancelled, "偽：中止されました"); !errors.Is(got, errDumpCancelled) {
		t.Errorf("cancel errText = %v, want errDumpCancelled", got)
	}
	// Without a log line, a generic message names the code.
	if got := dumperErrText(dumperENoDevice, ""); got.Error() == "" || strings.Contains(got.Error(), "%") {
		t.Errorf("no-device errText = %q", got.Error())
	}
	if got := dumperErrText(dumperECancelled, ""); !errors.Is(got, errDumpCancelled) {
		t.Errorf("cancel errText without log = %v", got)
	}
	if got := dumperErrText(123, ""); !strings.Contains(got.Error(), "123") {
		t.Errorf("unknown code errText = %q", got.Error())
	}
}

// TestIsExtensionDLLName covers the loadPlugins skip predicate
// (plugin.go): cart_, dumper_ and filter_ DLLs are extensions, not
// cores. The match is case-insensitive (Windows file names are).
func TestIsExtensionDLLName(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{"gb.dll", false},
		{"cart_mbc7.dll", true},
		{"CART_TEMPLATE.DLL", true},
		{"dumper_fake.dll", true},
		{"dumper_cheapdumperjp.dll", true},
		{"Dumper_Fake.DLL", true}, // uppercase, from the Windows test
		{"DUMPER_FAKE_BADVER.DLL", true},
		{"filter_lcd.dll", true},
		{"FILTER_LCD.DLL", true},
		{"mydumper.dll", false},
		{"cartoon.dll", false},
		{"dumper.dll", false},
		{"filter.dll", false},
		{"tool_hotaru.dll", true},
		{"TOOL_Hotaru.DLL", true},
		{"hotaru.dll", false},
	}
	for _, c := range cases {
		if got := isExtensionDLLName(c.name); got != c.want {
			t.Errorf("isExtensionDLLName(%q) = %v, want %v", c.name, got, c.want)
		}
	}
}

// TestDllFilesInDir covers the case-insensitive directory listing
// (0.8.5): Go's filepath.Glob is case-sensitive even on Windows, so
// Glob("dumper_*.dll") misses Dumper_Fake.DLL. dllFilesInDir lists
// the directory and compares lowercased names, so it finds it.
func TestDllFilesInDir(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{
		"Dumper_Fake.DLL", "dumper_real.dll", "CART_X.dll", "cart_real.dll",
		"gb.dll", "notes.txt",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	// A directory named like a DLL must not be listed.
	if err := os.Mkdir(filepath.Join(dir, "dumper_sub.dll"), 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	basename := func(paths []string) []string {
		var out []string
		for _, p := range paths {
			out = append(out, filepath.Base(p))
		}
		return out
	}
	if got := basename(dllFilesInDir(dir, "dumper_")); !reflect.DeepEqual(got, []string{"Dumper_Fake.DLL", "dumper_real.dll"}) {
		t.Errorf("dumper_ = %v, want [Dumper_Fake.DLL dumper_real.dll]", got)
	}
	if got := basename(dllFilesInDir(dir, "cart_")); !reflect.DeepEqual(got, []string{"CART_X.dll", "cart_real.dll"}) {
		t.Errorf("cart_ = %v, want [CART_X.dll cart_real.dll]", got)
	}
	if got := basename(dllFilesInDir(dir, "")); !reflect.DeepEqual(got, []string{"CART_X.dll", "Dumper_Fake.DLL", "cart_real.dll", "dumper_real.dll", "gb.dll"}) {
		t.Errorf("all = %v, want [CART_X.dll Dumper_Fake.DLL cart_real.dll dumper_real.dll gb.dll]", got)
	}
	if got := dllFilesInDir(filepath.Join(dir, "no-such-dir"), "dumper_"); got != nil {
		t.Errorf("missing dir = %v, want nil", got)
	}
}

func TestDumperCartFor(t *testing.T) {
	// DMG header -> "gb".
	h := makeSaveHeader(0x03, 0x00, 0x02)
	if c := dumperCartFor(h, 0x2000); c.system != "gb" || c.saveSize != 0x2000 || len(c.header) != 0x150 {
		t.Errorf("DMG cart = %+v", c)
	}
	// CGB header ($0143 = 0x80) -> "gbc".
	hc := makeSaveHeader(0x03, 0x00, 0x02)
	hc[0x143] = 0x80
	if c := dumperCartFor(hc, 0x2000); c.system != "gbc" {
		t.Errorf("CGB cart system = %q, want gbc", c.system)
	}
	// ROM dump (no header) -> "gb", saveSize 0.
	if c := dumperCartFor(nil, 0); c.system != "gb" || c.header != nil || c.saveSize != 0 {
		t.Errorf("ROM cart = %+v", c)
	}
}

// ------------------------------------------------------------------
// dump system selection (0.8.7)

func TestDumpEffectiveSystem(t *testing.T) {
	dmg := makeSaveHeader(0x03, 0x00, 0x02)
	cgb := makeSaveHeader(0x03, 0x00, 0x02)
	cgb[0x143] = 0x80
	cases := []struct {
		header   []byte
		selected string
		romDump  bool
		want     string
	}{
		// ROM dumps use the selection as-is (the header is not
		// known yet); no selection means "gb".
		{nil, "", true, "gb"},
		{nil, "md", true, "md"},
		{nil, "gbc", true, "gbc"},
		// Save/clock/restore: the selection only applies when it
		// matches the loaded ROM; otherwise the loaded ROM's
		// system (the save belongs to the loaded game).
		{dmg, "", false, "gb"},
		{dmg, "gb", false, "gb"},
		{dmg, "md", false, "gb"},
		{dmg, "gbc", false, "gb"},
		{cgb, "", false, "gbc"},
		{cgb, "gbc", false, "gbc"},
		{cgb, "gb", false, "gbc"},
		{cgb, "md", false, "gbc"},
	}
	for _, tc := range cases {
		if got := dumpEffectiveSystem(tc.header, tc.selected, tc.romDump); got != tc.want {
			t.Errorf("dumpEffectiveSystem(header CGB=%v, selected %q, romDump %v) = %q, want %q", gbIsCGB(tc.header), tc.selected, tc.romDump, got, tc.want)
		}
	}
}

func TestDumperCartForSystem(t *testing.T) {
	h := makeSaveHeader(0x03, 0x00, 0x02)
	c := dumperCartForSystem(h, 0x2000, "md")
	if c.system != "md" || c.saveSize != 0x2000 || len(c.header) != 0x150 {
		t.Errorf("cart = %+v", c)
	}
}

func TestDumpSystemsList(t *testing.T) {
	// Dedup, lowercase, canonical order (gb, gbc, fc, sfc, md,
	// msx), unknown systems last alphabetically.
	got := dumpSystemsList([]string{"md,gb", "gbc,GB", "msx", "fc,sfc", "zz,aa"})
	want := []string{"gb", "gbc", "fc", "sfc", "md", "msx", "aa", "zz"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("dumpSystemsList = %v, want %v", got, want)
	}
	// Empty and blank entries are skipped.
	if got := dumpSystemsList([]string{"", "  ", "gb,,gbc"}); !reflect.DeepEqual(got, []string{"gb", "gbc"}) {
		t.Errorf("dumpSystemsList blanks = %v", got)
	}
	if got := dumpSystemsList(nil); len(got) != 0 {
		t.Errorf("dumpSystemsList nil = %v, want empty", got)
	}
}

func TestDumpSystemLabel(t *testing.T) {
	cases := map[string]string{
		"gb": "ゲームボーイ", "gbc": "ゲームボーイカラー",
		"fc": "ファミコン", "sfc": "スーパーファミコン",
		"md": "メガドライブ", "msx": "MSX",
		"GB": "ゲームボーイ", // case-insensitive
		"zz": "zz",     // unknown codes are shown as-is
	}
	for code, want := range cases {
		if got := dumpSystemLabel(code); got != want {
			t.Errorf("dumpSystemLabel(%q) = %q, want %q", code, got, want)
		}
	}
}

func TestDumpIsGBSystem(t *testing.T) {
	cases := map[string]bool{
		"gb": true, "gbc": true,
		"GB": true, "GBC": true, // case-insensitive
		" gb ": true, // trimmed
		"fc":   false, "sfc": false, "md": false, "msx": false,
		"": false, "zz": false,
	}
	for code, want := range cases {
		if got := dumpIsGBSystem(code); got != want {
			t.Errorf("dumpIsGBSystem(%q) = %v, want %v", code, got, want)
		}
	}
}

func TestGBAConfirmNeeded(t *testing.T) {
	// The dialog is Windows-only (gbacheck_windows.go) and cannot
	// be tested headlessly; what is tested here is the decision:
	// GB/GBC shows it, other systems do not, and the session-only
	// "don't show again" flag suppresses it until restart.
	old := gbaCheckSuppressed
	defer func() { gbaCheckSuppressed = old }()
	gbaCheckSuppressed = false
	for _, sys := range []string{"gb", "gbc", "GB", " gbc "} {
		if !gbaConfirmNeeded(sys) {
			t.Errorf("gbaConfirmNeeded(%q) = false, want true (not suppressed)", sys)
		}
	}
	for _, sys := range []string{"fc", "sfc", "md", "msx", "", "zz"} {
		if gbaConfirmNeeded(sys) {
			t.Errorf("gbaConfirmNeeded(%q) = true, want false (not a GB system)", sys)
		}
	}
	// "Don't show again" (this session only): every system is
	// suppressed, including GB/GBC.
	gbaCheckSuppressed = true
	for _, sys := range []string{"gb", "gbc", "fc", "md"} {
		if gbaConfirmNeeded(sys) {
			t.Errorf("gbaConfirmNeeded(%q) = true, want false (suppressed this session)", sys)
		}
	}
}

func TestDumpPluginRunROMSystem(t *testing.T) {
	// ROM dump with a selected system: the selection reaches the
	// plugin as DumperCart.system. The fake records the cart before
	// refusing a system it does not serve, so "md" is recorded even
	// though the dump then fails with E_UNSUPPORTED.
	call := newFakeDumperCaller()
	sink, _ := runPluginSystem(t, call, testPlugin(true), "fake:ok", dumpKindROM, 0, "", "", nil, nil, "md")
	if len(call.carts) != 1 || call.carts[0].system != "md" {
		t.Fatalf("ROM carts = %+v, want one cart with system md", call.carts)
	}
	if sink.doneErr == nil || !strings.Contains(sink.doneErr.Error(), "対応していません") {
		t.Errorf("ROM doneErr = %v, want unsupported complaint", sink.doneErr)
	}
	// "gbc" is served by the fake: the dump succeeds and the cart
	// carries the selection.
	call = newFakeDumperCaller()
	sink, _ = runPluginSystem(t, call, testPlugin(true), "fake:ok", dumpKindROM, 0, "", "", nil, nil, "gbc")
	if len(call.carts) != 1 || call.carts[0].system != "gbc" {
		t.Fatalf("ROM carts = %+v, want one cart with system gbc", call.carts)
	}
	if sink.doneErr != nil {
		t.Errorf("ROM doneErr = %v, want nil", sink.doneErr)
	}
	// No selection: the old behaviour (system "gb").
	call = newFakeDumperCaller()
	sink, _ = runPluginSystem(t, call, testPlugin(true), "fake:ok", dumpKindROM, 0, "", "", nil, nil, "")
	if len(call.carts) != 1 || call.carts[0].system != "gb" {
		t.Fatalf("ROM carts = %+v, want one cart with system gb", call.carts)
	}
	if sink.doneErr != nil {
		t.Errorf("ROM doneErr = %v, want nil", sink.doneErr)
	}
}

func TestDumpPluginRunSaveSystem(t *testing.T) {
	dir := t.TempDir()
	// A selected system that does NOT match the loaded ROM is
	// ignored for save dumps: the save belongs to the loaded game.
	header := makeSaveHeader(0x03, 0x00, 0x02) // MBC1, 8 KB RAM
	call := newFakeDumperCaller()
	dest := filepath.Join(dir, "GAME.sav")
	sink, _ := runPluginSystem(t, call, testPlugin(true), "fake:ok", dumpKindSave, 0x2000, filepath.Join(dir, "GAME.gb"), dest, header, nil, "md")
	if len(call.carts) != 1 || call.carts[0].system != "gb" {
		t.Fatalf("save carts = %+v, want one cart with system gb", call.carts)
	}
	if sink.doneErr != nil {
		t.Errorf("save doneErr = %v, want nil", sink.doneErr)
	}
	// A selected system that matches the loaded ROM is used: a CGB
	// ROM with "gbc" selected dumps as gbc.
	hc := makeSaveHeader(0x03, 0x00, 0x02)
	hc[0x143] = 0x80
	call = newFakeDumperCaller()
	sink, _ = runPluginSystem(t, call, testPlugin(true), "fake:ok", dumpKindSave, 0x2000, filepath.Join(dir, "GAME.gb"), dest, hc, nil, "gbc")
	if len(call.carts) != 1 || call.carts[0].system != "gbc" {
		t.Fatalf("save carts = %+v, want one cart with system gbc", call.carts)
	}
	if sink.doneErr != nil {
		t.Errorf("save doneErr = %v, want nil", sink.doneErr)
	}
}

func TestDumpPluginRunRestoreSystem(t *testing.T) {
	dir := t.TempDir()
	// A selected system that does NOT match the loaded ROM is
	// ignored for restores too: every call (backup, restore,
	// verify) uses the loaded ROM's system.
	header := makeSaveHeader(0x03, 0x00, 0x02) // MBC1, 8 KB RAM
	call := newFakeDumperCaller()
	dest := filepath.Join(dir, "GAME.sav")
	save := bytes.Repeat([]byte{0x11}, 0x2000)
	sink, _ := runPluginSystem(t, call, testPlugin(true), "fake:ok", dumpKindRestore, len(save), filepath.Join(dir, "GAME.gb"), dest, header, save, "md")
	if len(call.carts) != 3 {
		t.Fatalf("restore carts = %d, want 3 (backup, restore, verify)", len(call.carts))
	}
	for _, c := range call.carts {
		if c.system != "gb" {
			t.Fatalf("restore carts = %+v, want all with system gb", call.carts)
		}
	}
	if sink.doneErr != nil {
		t.Errorf("restore doneErr = %v, want nil", sink.doneErr)
	}
}

// ------------------------------------------------------------------
// dumperCallBuf retry

func TestDumperCallBuf(t *testing.T) {
	// Success on the first try.
	got, err := dumperCallBuf(8, func(buf []byte) (int, error) {
		copy(buf, []byte{1, 2, 3})
		return 3, nil
	})
	if err != nil || !bytes.Equal(got, []byte{1, 2, 3}) {
		t.Errorf("callBuf ok = %v, %v", got, err)
	}
	// TOO_SMALL once, then success with the bigger buffer.
	calls := 0
	got, err = dumperCallBuf(4, func(buf []byte) (int, error) {
		calls++
		if len(buf) < 10 {
			return 0, &dumperTooSmallError{need: 10}
		}
		copy(buf, bytes.Repeat([]byte{0xA5}, 10))
		return 10, nil
	})
	if err != nil || len(got) != 10 || calls != 2 {
		t.Errorf("callBuf retry = %d bytes, %v, calls %d", len(got), err, calls)
	}
	// TOO_SMALL forever (fake:small answers cap+1): stops after the
	// limit instead of looping.
	calls = 0
	_, err = dumperCallBuf(4, func(buf []byte) (int, error) {
		calls++
		return 0, &dumperTooSmallError{need: uint32(len(buf) + 1)}
	})
	if err == nil {
		t.Fatal("callBuf small-forever should fail")
	}
	if calls != 1+dumperMaxBufRetries {
		t.Errorf("callBuf small-forever calls = %d, want %d", calls, 1+dumperMaxBufRetries)
	}
	// A need that does not grow the buffer is a plugin bug: fail now.
	_, err = dumperCallBuf(16, func(buf []byte) (int, error) {
		return 0, &dumperTooSmallError{need: 8}
	})
	if err == nil || !strings.Contains(err.Error(), "正しい大きさ") {
		t.Errorf("callBuf shrinking need = %v", err)
	}
	// An absurd need is refused without allocating.
	_, err = dumperCallBuf(16, func(buf []byte) (int, error) {
		return 0, &dumperTooSmallError{need: 1 << 30}
	})
	if err == nil || !strings.Contains(err.Error(), "大きすぎる") {
		t.Errorf("callBuf huge need = %v", err)
	}
	// A non-TOO_SMALL error passes through untouched.
	want := errors.New("boom")
	_, err = dumperCallBuf(16, func(buf []byte) (int, error) { return 0, want })
	if err != want {
		t.Errorf("callBuf other error = %v, want %v", err, want)
	}
}

// ------------------------------------------------------------------
// ROM dumps

func TestDumpPluginRunROMOK(t *testing.T) {
	call := newFakeDumperCaller()
	sink, _ := runPlugin(t, call, testPlugin(true), "fake:ok", dumpKindROM, 0, "", "", nil, nil)
	if sink.doneErr != nil {
		t.Fatalf("ROM dump failed: %v", sink.doneErr)
	}
	if !sink.doneCalled {
		t.Fatal("setDone not called")
	}
	rom, err := os.ReadFile(sink.donePath)
	if err != nil {
		t.Fatalf("saved ROM not readable: %v", err)
	}
	if err := validateGBHeader(rom); err != nil {
		t.Fatalf("saved ROM header invalid: %v", err)
	}
	if len(rom) != 32*1024 {
		t.Fatalf("saved ROM = %d bytes, want 32768", len(rom))
	}
	if sink.doneTitle != "FAKEDUMPER" {
		t.Errorf("title = %q, want FAKEDUMPER", sink.doneTitle)
	}
	assertCalls(t, call, 1, "open", "dumpRom", "close")
}

func TestDumpPluginRunROMBadROM(t *testing.T) {
	call := newFakeDumperCaller()
	sink, _ := runPlugin(t, call, testPlugin(true), "fake:badrom", dumpKindROM, 0, "", "", nil, nil)
	if sink.doneErr == nil {
		t.Fatal("bad ROM should fail")
	}
	if !strings.Contains(sink.doneErr.Error(), "読み取れませんでした") {
		t.Errorf("bad ROM error = %v, want read failure", sink.doneErr)
	}
	if sink.donePath != "" {
		t.Errorf("bad ROM should not be saved, got path %q", sink.donePath)
	}
	assertCalls(t, call, 1, "open", "dumpRom", "close")
}

func TestDumpPluginRunROMSmall(t *testing.T) {
	call := newFakeDumperCaller()
	sink, _ := runPlugin(t, call, testPlugin(true), "fake:small", dumpKindROM, 0, "", "", nil, nil)
	if sink.doneErr == nil {
		t.Fatal("small ROM should fail after retries")
	}
	// 1 open + 5 dumpRom attempts (initial + 4 retries) + 1 close.
	romCalls := 0
	for _, c := range call.calls {
		if c == "dumpRom" {
			romCalls++
		}
	}
	if romCalls != 1+dumperMaxBufRetries {
		t.Errorf("dumpRom calls = %d, want %d", romCalls, 1+dumperMaxBufRetries)
	}
}

func TestDumpPluginRunROMNoDevice(t *testing.T) {
	call := newFakeDumperCaller()
	sink, _ := runPlugin(t, call, testPlugin(true), "fake:nodevice", dumpKindROM, 0, "", "", nil, nil)
	if sink.doneErr == nil {
		t.Fatal("no-device should fail")
	}
	if !strings.Contains(sink.doneErr.Error(), "見つかりません") {
		t.Errorf("no-device error = %v", sink.doneErr)
	}
	assertCalls(t, call, 0, "open")
}

// ------------------------------------------------------------------
// Save dumps

func TestDumpPluginRunSaveOK(t *testing.T) {
	header := makeSaveHeader(0x03, 0x00, 0x02) // MBC1, 8 KB RAM
	call := newFakeDumperCaller()
	dir := t.TempDir()
	dest := filepath.Join(dir, "GAME.sav")
	sink, _ := runPlugin(t, call, testPlugin(true), "fake:ok", dumpKindSave, 0x2000, filepath.Join(dir, "GAME.gb"), dest, header, nil)
	if sink.doneErr != nil {
		t.Fatalf("save dump failed: %v", sink.doneErr)
	}
	if len(sink.pendingSave) != 0x2000 {
		t.Fatalf("pending save = %d bytes, want 8192", len(sink.pendingSave))
	}
	if sink.pendingDest != dest {
		t.Errorf("pending dest = %q, want %q", sink.pendingDest, dest)
	}
	// The fake cart's bytes (0x5A ^ i) round-trip.
	want := make([]byte, 0x2000)
	for i := range want {
		want[i] = byte(0x5A ^ i)
	}
	if !bytes.Equal(sink.pendingSave, want) {
		t.Fatal("pending save bytes differ from the fake cart")
	}
	assertCalls(t, call, 1, "open", "dumpSave", "close")
}

func TestDumpPluginRunSaveRTC(t *testing.T) {
	header := makeSaveHeader(0x10, 0x05, 0x03) // MBC3+TIMER, 32 KB RAM
	call := newFakeDumperCaller()
	dir := t.TempDir()
	dest := filepath.Join(dir, "POKEMON.sav")
	sink, _ := runPlugin(t, call, testPlugin(true), "fake:ok", dumpKindSave, 0x8000, filepath.Join(dir, "POKEMON.gbc"), dest, header, nil)
	if sink.doneErr != nil {
		t.Fatalf("RTC save dump failed: %v", sink.doneErr)
	}
	if len(sink.pendingSave) != 0x8000+dumpRTCTrailerSize {
		t.Fatalf("pending save = %d bytes, want %d", len(sink.pendingSave), 0x8000+dumpRTCTrailerSize)
	}
	tr := sink.pendingSave[0x8000:]
	for i, want := range []uint32{45, 59, 23, 0x2C, 0x01} {
		if got := binary.LittleEndian.Uint32(tr[i*4:]); got != want {
			t.Fatalf("trailer rtc[%d] = %02X, want %02X", i, got, want)
		}
		if got := binary.LittleEndian.Uint32(tr[20+i*4:]); got != want {
			t.Fatalf("trailer rtcL[%d] = %02X, want %02X", i, got, want)
		}
	}
	rt := int64(binary.LittleEndian.Uint32(tr[40:])) | int64(binary.LittleEndian.Uint32(tr[44:]))<<32
	now := time.Now().Unix()
	if rt < now-5 || rt > now+5 {
		t.Fatalf("trailer rtcTime = %d, want near %d", rt, now)
	}
	assertCalls(t, call, 1, "open", "dumpSave", "dumpClock", "close")
}

func TestDumpPluginRunSaveClockHuC3TAMA5(t *testing.T) {
	for _, tc := range []struct {
		name       string
		cartType   byte
		ramCode    byte
		saveSize   int
		trailerLen int
	}{
		{"HuC3", 0xFE, 0x02, 0x2000, dumpHuC3TrailerSize},
		{"TAMA5", 0xFD, 0x00, 32, dumpTAMA5TrailerSize},
	} {
		header := makeSaveHeader(tc.cartType, 0x00, tc.ramCode)
		call := newFakeDumperCaller()
		dir := t.TempDir()
		dest := filepath.Join(dir, "GAME.sav")
		sink, _ := runPlugin(t, call, testPlugin(true), "fake:ok", dumpKindSave, tc.saveSize, filepath.Join(dir, "GAME.gb"), dest, header, nil)
		if sink.doneErr != nil {
			t.Fatalf("%s save dump failed: %v", tc.name, sink.doneErr)
		}
		if len(sink.pendingSave) != tc.saveSize+tc.trailerLen {
			t.Fatalf("%s pending save = %d bytes, want %d", tc.name, len(sink.pendingSave), tc.saveSize+tc.trailerLen)
		}
		assertCalls(t, call, 1, "open", "dumpSave", "dumpClock", "close")
	}
}

func TestDumpPluginRunSaveRTCFail(t *testing.T) {
	// The clock fails (fake:rtcfail): the save is still written,
	// without the trailer — a failed clock dump is not fatal.
	header := makeSaveHeader(0x10, 0x05, 0x03)
	call := newFakeDumperCaller()
	dir := t.TempDir()
	dest := filepath.Join(dir, "POKEMON.sav")
	sink, _ := runPlugin(t, call, testPlugin(true), "fake:rtcfail", dumpKindSave, 0x8000, filepath.Join(dir, "POKEMON.gbc"), dest, header, nil)
	if sink.doneErr != nil {
		t.Fatalf("RTC-fail save dump failed: %v", sink.doneErr)
	}
	if len(sink.pendingSave) != 0x8000 {
		t.Fatalf("pending save = %d bytes, want 8192*4 (no trailer)", len(sink.pendingSave))
	}
	assertCalls(t, call, 1, "open", "dumpSave", "dumpClock", "close")
}

func TestDumpPluginRunSaveShortNoClock(t *testing.T) {
	// A short-table plugin has no clock function: an MBC3 cart's
	// save is written without a trailer, and dumpClock is never
	// called.
	header := makeSaveHeader(0x10, 0x05, 0x03)
	call := newFakeDumperCaller()
	dir := t.TempDir()
	dest := filepath.Join(dir, "POKEMON.sav")
	sink, _ := runPlugin(t, call, testPlugin(false), "fake:ok", dumpKindSave, 0x8000, filepath.Join(dir, "POKEMON.gbc"), dest, header, nil)
	if sink.doneErr != nil {
		t.Fatalf("short-plugin save dump failed: %v", sink.doneErr)
	}
	if len(sink.pendingSave) != 0x8000 {
		t.Fatalf("pending save = %d bytes, want 32768 (no trailer)", len(sink.pendingSave))
	}
	assertCalls(t, call, 1, "open", "dumpSave", "close")
}

func TestDumpPluginRunSaveMBC7(t *testing.T) {
	header := makeSaveHeader(0x22, 0x00, 0x00) // MBC7, header says 512
	call := newFakeDumperCaller()
	dir := t.TempDir()
	dest := filepath.Join(dir, "KIRBY.sav")
	sink, _ := runPlugin(t, call, testPlugin(true), "fake:mbc7", dumpKindSave, 512, filepath.Join(dir, "KIRBY.gbc"), dest, header, nil)
	if sink.doneErr != nil {
		t.Fatalf("MBC7 save dump failed: %v", sink.doneErr)
	}
	if len(sink.pendingSave) != 256 {
		t.Fatalf("pending save = %d bytes, want 256", len(sink.pendingSave))
	}
	assertCalls(t, call, 1, "open", "dumpSave", "close")
}

func TestDumpPluginRunSaveSmall(t *testing.T) {
	header := makeSaveHeader(0x03, 0x00, 0x02)
	call := newFakeDumperCaller()
	dir := t.TempDir()
	dest := filepath.Join(dir, "GAME.sav")
	sink, _ := runPlugin(t, call, testPlugin(true), "fake:small", dumpKindSave, 0x2000, filepath.Join(dir, "GAME.gb"), dest, header, nil)
	if sink.doneErr == nil {
		t.Fatal("small save should fail after retries")
	}
	if sink.pendingSave != nil {
		t.Error("small save should not hand over a pending save")
	}
	saveCalls := 0
	for _, c := range call.calls {
		if c == "dumpSave" {
			saveCalls++
		}
	}
	if saveCalls != 1+dumperMaxBufRetries {
		t.Errorf("dumpSave calls = %d, want %d", saveCalls, 1+dumperMaxBufRetries)
	}
}

func TestDumpPluginRunSaveCancel(t *testing.T) {
	header := makeSaveHeader(0x03, 0x00, 0x02)
	call := newFakeDumperCaller()
	dir := t.TempDir()
	dest := filepath.Join(dir, "GAME.sav")
	sink := &recDumperSink{}
	rc := testRunCtx(t, sink, t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancelled before the session starts
	dumpPluginRun(ctx, call, testPlugin(true), "fake:cancel", dumpKindSave, 0x2000, filepath.Join(dir, "GAME.gb"), dest, header, nil, nil, rc)
	if !errors.Is(sink.doneErr, errDumpCancelled) {
		t.Fatalf("cancel error = %v, want errDumpCancelled", sink.doneErr)
	}
	if sink.pendingSave != nil {
		t.Error("cancelled save should not hand over a pending save")
	}
}

func TestDumpPluginRunSaveNoSave(t *testing.T) {
	header := makeSaveHeader(0x03, 0x00, 0x02)
	call := newFakeDumperCaller()
	dir := t.TempDir()
	dest := filepath.Join(dir, "GAME.sav")
	sink, _ := runPlugin(t, call, testPlugin(true), "fake:nosave", dumpKindSave, 0x2000, filepath.Join(dir, "GAME.gb"), dest, header, nil)
	if sink.doneErr == nil {
		t.Fatal("no-save should fail")
	}
	if !strings.Contains(sink.doneErr.Error(), "セーブデータ") {
		t.Errorf("no-save error = %v", sink.doneErr)
	}
}

// ------------------------------------------------------------------
// Restores

func TestDumpPluginRunRestoreOK(t *testing.T) {
	header := makeSaveHeader(0x03, 0x00, 0x02) // MBC1, 8 KB RAM
	call := newFakeDumperCaller()
	dir := t.TempDir()
	dest := filepath.Join(dir, "GAME.sav")
	save := bytes.Repeat([]byte{0x11}, 0x2000)
	sink, _ := runPlugin(t, call, testPlugin(true), "fake:ok", dumpKindRestore, len(save), filepath.Join(dir, "GAME.gb"), dest, header, save)
	if sink.doneErr != nil {
		t.Fatalf("restore failed: %v", sink.doneErr)
	}
	if !sink.verified {
		t.Error("restore should be verified")
	}
	// The backup is the fake cart's original save (0x5A ^ i).
	bak, err := os.ReadFile(dest + ".bak")
	if err != nil {
		t.Fatalf("backup not written: %v", err)
	}
	wantBak := make([]byte, 0x2000)
	for i := range wantBak {
		wantBak[i] = byte(0x5A ^ i)
	}
	if !bytes.Equal(bak, wantBak) {
		t.Fatal("backup bytes differ from the fake cart's original save")
	}
	// The fake cart now holds the restored save.
	if !bytes.Equal(call.cartData[:0x2000], save) {
		t.Fatal("fake cart does not hold the restored save")
	}
	// No .verify file on success.
	if _, err := os.Stat(dest + ".verify"); !os.IsNotExist(err) {
		t.Error(".verify should not exist after a verified restore")
	}
	assertCalls(t, call, 1, "open", "dumpSave", "restoreSave", "dumpSave", "close")
}

func TestDumpPluginRunRestoreVerifyBad(t *testing.T) {
	header := makeSaveHeader(0x03, 0x00, 0x02)
	call := newFakeDumperCaller()
	dir := t.TempDir()
	dest := filepath.Join(dir, "GAME.sav")
	save := bytes.Repeat([]byte{0x22}, 0x2000)
	sink, _ := runPlugin(t, call, testPlugin(true), "fake:verifybad", dumpKindRestore, len(save), filepath.Join(dir, "GAME.gb"), dest, header, save)
	if sink.doneErr == nil {
		t.Fatal("verify-bad restore should fail")
	}
	if sink.verified {
		t.Error("verify-bad restore should not be verified")
	}
	if !strings.Contains(sink.doneErr.Error(), "不一致") {
		t.Errorf("verify-bad error = %v, want mismatch complaint", sink.doneErr)
	}
	// The re-dumped bytes stay as .verify for inspection.
	verify, err := os.ReadFile(dest + ".verify")
	if err != nil {
		t.Fatalf(".verify not written: %v", err)
	}
	if len(verify) != 0x2000 || bytes.Equal(verify, save) {
		t.Fatalf(".verify = %d bytes, should differ from the sent save", len(verify))
	}
	// The flipped byte is at n/2.
	if verify[0x1000] == save[0x1000] {
		t.Error(".verify should differ at the flipped byte")
	}
	assertCalls(t, call, 1, "open", "dumpSave", "restoreSave", "dumpSave", "close")
}

func TestDumpPluginRunRestoreMBC7(t *testing.T) {
	header := makeSaveHeader(0x22, 0x00, 0x00) // MBC7
	call := newFakeDumperCaller()
	dir := t.TempDir()
	dest := filepath.Join(dir, "KIRBY.sav")
	save := bytes.Repeat([]byte{0x33}, 512)
	sink, _ := runPlugin(t, call, testPlugin(true), "fake:mbc7", dumpKindRestore, len(save), filepath.Join(dir, "KIRBY.gbc"), dest, header, save)
	if sink.doneErr != nil {
		t.Fatalf("MBC7 restore failed: %v", sink.doneErr)
	}
	if !sink.verified {
		t.Error("MBC7 restore should be verified")
	}
	// The restore wrote 256 bytes; the verify compares those 256.
	if !bytes.Equal(call.cartData[:256], save[:256]) {
		t.Fatal("fake cart does not hold the first 256 restored bytes")
	}
	assertCalls(t, call, 1, "open", "dumpSave", "restoreSave", "dumpSave", "close")
}

func TestDumpPluginRunRestoreBackupFail(t *testing.T) {
	// The backup dump fails (no cart): the restore never starts,
	// and no .bak is written.
	header := makeSaveHeader(0x03, 0x00, 0x02)
	call := newFakeDumperCaller()
	dir := t.TempDir()
	dest := filepath.Join(dir, "GAME.sav")
	save := bytes.Repeat([]byte{0x44}, 0x2000)
	sink, _ := runPlugin(t, call, testPlugin(true), "fake:nocart", dumpKindRestore, len(save), filepath.Join(dir, "GAME.gb"), dest, header, save)
	if sink.doneErr == nil {
		t.Fatal("backup-fail restore should fail")
	}
	if !strings.Contains(sink.doneErr.Error(), "退避") {
		t.Errorf("backup-fail error = %v, want retreat complaint", sink.doneErr)
	}
	if _, err := os.Stat(dest + ".bak"); !os.IsNotExist(err) {
		t.Error(".bak should not exist when the backup fails")
	}
	// restoreSave is never called.
	for _, c := range call.calls {
		if c == "restoreSave" {
			t.Error("restoreSave should not run when the backup fails")
		}
	}
}

func TestDumpPluginRunRestoreUnsupportedSystem(t *testing.T) {
	// The cart's system is not in the plugin's systems: every call
	// refuses with E_UNSUPPORTED (the fake checks it like the C
	// fake). The driver reports the log line.
	call := newFakeDumperCaller()
	// Drive the ROM driver with a cart whose system the fake does
	// not serve: build the call by hand (dumpPluginRun always uses
	// "gb"/"gbc", so reach the check through the caller directly).
	sink := &recDumperSink{}
	host := newDumperHost(context.Background(), sink)
	sess, err := call.open(host, "fake:ok")
	if err != nil {
		t.Fatalf("open failed: %v", err)
	}
	_, err = call.dumpRom(host, sess, dumperCartArg{system: "md"}, make([]byte, 1024))
	if err == nil || !strings.Contains(err.Error(), "対応していません") {
		t.Errorf("md system error = %v, want unsupported complaint", err)
	}
	call.close(sess)
}
