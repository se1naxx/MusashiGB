//go:build windows

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Tests for the dumper plugin Windows caller (dumper_windows.go)
// against the real fake DLLs. These run on Windows only: the caller
// calls the DLLs through SyscallN. The platform-independent drivers
// are covered on Linux (dumper_plugin_test.go) with a fake caller
// that mirrors the same DLLs.
//
// Each test copies its DLL to a fresh temp dir under a unique name,
// so Windows loads a fresh module — and a fresh fake cart[] — per
// test. Loading the same path twice would share the module (and the
// cart) across tests.

// loadTestDumperDLL copies a testdata dumper DLL to a fresh temp
// dir and loads it. It fails the test on any error.
func loadTestDumperDLL(t *testing.T, src string) *dumperPlugin {
	t.Helper()
	dir := t.TempDir()
	b, err := os.ReadFile(filepath.Join("testdata", "dumper", src))
	if err != nil {
		t.Fatalf("read %s: %v", src, err)
	}
	dst := filepath.Join(dir, "dumper_test_"+src)
	if err := os.WriteFile(dst, b, 0644); err != nil {
		t.Fatalf("write %s: %v", dst, err)
	}
	p, err := loadDumperPluginDLL(dst)
	if err != nil {
		t.Fatalf("load %s: %v", src, err)
	}
	return p
}

// runWindowsPlugin drives dumpPluginRun synchronously with the real
// Windows caller for plugin p and returns the recording sink.
func runWindowsPlugin(t *testing.T, p *dumperPlugin, port string, kind dumpKind, expectedSize int, romPath, destPath string, header []byte, restoreData []byte) *recDumperSink {
	t.Helper()
	sink := &recDumperSink{}
	rc := testRunCtx(t, sink, t.TempDir())
	call := newDumperWindowsCaller(p)
	dumpPluginRun(context.Background(), call, p, port, kind, expectedSize, romPath, destPath, header, restoreData, nil, rc)
	return sink
}

// useFakeDumperLogoHash swaps the expected logo-area hash to the
// generated pattern the fake DLLs return (dumper_fake.c f_dump_rom:
// byte i*37+11), so dumpPluginRun's own validateGBHeader accepts
// the fake ROM. No copy of the real logo is involved. The returned
// func restores the real hash; call it (or defer it) before any
// validateGBHeader on a ROM whose logo area has been filled from
// the bundled check ROM.
func useFakeDumperLogoHash(t *testing.T) func() {
	t.Helper()
	pattern := make([]byte, 48)
	for i := range pattern {
		pattern[i] = byte(i*37 + 11)
	}
	sum := sha256.Sum256(pattern)
	old := gbLogoSHA256
	gbLogoSHA256 = hex.EncodeToString(sum[:])
	restored := false
	return func() {
		if !restored {
			gbLogoSHA256 = old
			restored = true
		}
	}
}

func TestDumpPluginWindowsCallerROM(t *testing.T) {
	restoreLogoHash := useFakeDumperLogoHash(t)
	defer restoreLogoHash()
	p := loadTestDumperDLL(t, "dumper_fake.dll")
	sink := runWindowsPlugin(t, p, "fake:ok", dumpKindROM, 0, "", "", nil, nil)
	if sink.doneErr != nil {
		t.Fatalf("ROM dump failed: %v", sink.doneErr)
	}
	rom, err := os.ReadFile(sink.donePath)
	if err != nil {
		t.Fatalf("saved ROM not readable: %v", err)
	}
	// The fake DLL returns a generated logo-area pattern, which the
	// real SHA-256 check rejects. Fill the area from the bundled
	// check ROM (the header checksum does not cover the logo) and
	// validate against the real hash.
	restoreLogoHash()
	fillTestLogoArea(rom)
	if err := validateGBHeader(rom); err != nil {
		t.Fatalf("saved ROM header invalid: %v", err)
	}
	if len(rom) != 32*1024 {
		t.Fatalf("saved ROM = %d bytes, want 32768", len(rom))
	}
	if sink.doneTitle != "FAKEDUMPER" {
		t.Errorf("title = %q, want FAKEDUMPER", sink.doneTitle)
	}
}

func TestDumpPluginWindowsCallerSaveRTC(t *testing.T) {
	p := loadTestDumperDLL(t, "dumper_fake.dll")
	header := makeSaveHeader(0x10, 0x05, 0x03) // MBC3+TIMER, 32 KB RAM
	dir := t.TempDir()
	dest := filepath.Join(dir, "POKEMON.sav")
	sink := runWindowsPlugin(t, p, "fake:ok", dumpKindSave, 0x8000, filepath.Join(dir, "POKEMON.gbc"), dest, header, nil)
	if sink.doneErr != nil {
		t.Fatalf("RTC save dump failed: %v", sink.doneErr)
	}
	if len(sink.pendingSave) != 0x8000+dumpRTCTrailerSize {
		t.Fatalf("pending save = %d bytes, want %d", len(sink.pendingSave), 0x8000+dumpRTCTrailerSize)
	}
	// The trailer's clock is the fake's {45, 59, 23, 0x2C, 0x01}.
	tr := sink.pendingSave[0x8000:]
	for i, want := range []uint32{45, 59, 23, 0x2C, 0x01} {
		if got := uint32(tr[i*4]); got != want {
			t.Fatalf("trailer rtc[%d] = %02X, want %02X", i, got, want)
		}
	}
}

func TestDumpPluginWindowsCallerSaveMBC7(t *testing.T) {
	p := loadTestDumperDLL(t, "dumper_fake.dll")
	header := makeSaveHeader(0x22, 0x00, 0x00) // MBC7
	dir := t.TempDir()
	dest := filepath.Join(dir, "KIRBY.sav")
	sink := runWindowsPlugin(t, p, "fake:mbc7", dumpKindSave, 512, filepath.Join(dir, "KIRBY.gbc"), dest, header, nil)
	if sink.doneErr != nil {
		t.Fatalf("MBC7 save dump failed: %v", sink.doneErr)
	}
	if len(sink.pendingSave) != 256 {
		t.Fatalf("pending save = %d bytes, want 256", len(sink.pendingSave))
	}
}

func TestDumpPluginWindowsCallerRestore(t *testing.T) {
	p := loadTestDumperDLL(t, "dumper_fake.dll")
	header := makeSaveHeader(0x03, 0x00, 0x02) // MBC1, 8 KB RAM
	dir := t.TempDir()
	dest := filepath.Join(dir, "GAME.sav")
	save := bytes.Repeat([]byte{0x11}, 0x2000)
	sink := runWindowsPlugin(t, p, "fake:ok", dumpKindRestore, len(save), filepath.Join(dir, "GAME.gb"), dest, header, save)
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
	// A second dump returns the restored save (the cart[] in the
	// DLL now holds it).
	sink2 := runWindowsPlugin(t, p, "fake:ok", dumpKindSave, 0x2000, filepath.Join(dir, "GAME.gb"), dest, header, nil)
	if sink2.doneErr != nil {
		t.Fatalf("re-dump after restore failed: %v", sink2.doneErr)
	}
	if !bytes.Equal(sink2.pendingSave, save) {
		t.Fatal("re-dumped save differs from the restored save")
	}
}

func TestDumpPluginWindowsCallerCancel(t *testing.T) {
	p := loadTestDumperDLL(t, "dumper_fake.dll")
	header := makeSaveHeader(0x03, 0x00, 0x02)
	dir := t.TempDir()
	dest := filepath.Join(dir, "GAME.sav")
	sink := &recDumperSink{}
	rc := testRunCtx(t, sink, t.TempDir())
	call := newDumperWindowsCaller(p)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancelled before the session starts
	dumpPluginRun(ctx, call, p, "fake:cancel", dumpKindSave, 0x2000, filepath.Join(dir, "GAME.gb"), dest, header, nil, nil, rc)
	if sink.doneErr == nil || !strings.Contains(sink.doneErr.Error(), "中止") {
		t.Fatalf("cancel error = %v, want a cancel complaint", sink.doneErr)
	}
}

func TestDumpPluginWindowsCallerSmall(t *testing.T) {
	// fake:small answers TOO_SMALL with cap+1 every time: the
	// driver must stop after the retry limit, not loop forever.
	p := loadTestDumperDLL(t, "dumper_fake.dll")
	sink := runWindowsPlugin(t, p, "fake:small", dumpKindROM, 0, "", "", nil, nil)
	if sink.doneErr == nil {
		t.Fatal("small ROM should fail after retries")
	}
	if !strings.Contains(sink.doneErr.Error(), "足りません") {
		t.Errorf("small ROM error = %v, want too-small complaint", sink.doneErr)
	}
}

func TestDumpPluginWindowsCallerShort(t *testing.T) {
	defer useFakeDumperLogoHash(t)()
	// The short-table DLL loads and dumps ROM + save. It has no
	// clock or restore function, so the dialog must not offer them
	// and the driver must never call them.
	p := loadTestDumperDLL(t, "dumper_fake_short.dll")
	if p.funcs != [10]bool{true, true, true, true, false, false} {
		t.Fatalf("short funcs = %v", p.funcs)
	}
	rom, save, restore, port := dumperPluginButtons(p)
	if !rom || !save || restore || !port {
		t.Fatalf("short buttons = %v %v %v %v, want true true false true", rom, save, restore, port)
	}
	sink := runWindowsPlugin(t, p, "fake:ok", dumpKindROM, 0, "", "", nil, nil)
	if sink.doneErr != nil {
		t.Fatalf("short ROM dump failed: %v", sink.doneErr)
	}
	header := makeSaveHeader(0x03, 0x00, 0x02)
	dir := t.TempDir()
	dest := filepath.Join(dir, "GAME.sav")
	sink = runWindowsPlugin(t, p, "fake:ok", dumpKindSave, 0x2000, filepath.Join(dir, "GAME.gb"), dest, header, nil)
	if sink.doneErr != nil {
		t.Fatalf("short save dump failed: %v", sink.doneErr)
	}
	if len(sink.pendingSave) != 0x2000 {
		t.Fatalf("short pending save = %d bytes, want 8192", len(sink.pendingSave))
	}
}

func TestDumpPluginWindowsCallerMD(t *testing.T) {
	// The md plugin loads (it is a valid v4 DLL) but serves no
	// Game Boy system: the menu filter hides it, and the DLL itself
	// refuses a Game Boy cart with E_UNSUPPORTED.
	p := loadTestDumperDLL(t, "dumper_fake_md.dll")
	if p.systems != "md" || p.dispName != "FakeDumperMD" {
		t.Fatalf("md plugin = systems %q name %q, want md / FakeDumperMD", p.systems, p.dispName)
	}
	if dumperPluginServesSystem(p, "gb") || dumperPluginServesSystem(p, "gbc") {
		t.Error("md plugin should not serve gb/gbc")
	}
	header := makeSaveHeader(0x03, 0x00, 0x02)
	dir := t.TempDir()
	dest := filepath.Join(dir, "GAME.sav")
	sink := runWindowsPlugin(t, p, "fake:ok", dumpKindSave, 0x2000, filepath.Join(dir, "GAME.gb"), dest, header, nil)
	if sink.doneErr == nil || !strings.Contains(sink.doneErr.Error(), "対応していません") {
		t.Fatalf("md save error = %v, want unsupported complaint", sink.doneErr)
	}
}

func TestDumpPluginWindowsCallerRefused(t *testing.T) {
	// The four mismatched DLLs are refused at load with a reason.
	// None may crash the host or break the other loaders.
	for _, src := range []string{
		"dumper_fake_badver.dll", "dumper_fake_oldinfo.dll",
		"dumper_fake_noexport.dll", "dumper_fake_junk.dll",
	} {
		dir := t.TempDir()
		b, err := os.ReadFile(filepath.Join("testdata", "dumper", src))
		if err != nil {
			t.Fatalf("read %s: %v", src, err)
		}
		dst := filepath.Join(dir, src)
		if err := os.WriteFile(dst, b, 0644); err != nil {
			t.Fatalf("write %s: %v", src, err)
		}
		if _, err := loadDumperPluginDLL(dst); err == nil {
			t.Errorf("%s should be refused", src)
		} else {
			t.Logf("%s refused: %v", src, err)
		}
	}
	// After the refusals the good DLL still loads.
	p := loadTestDumperDLL(t, "dumper_fake.dll")
	if p.dispName != "FakeDumper" {
		t.Errorf("fake plugin name = %q, want FakeDumper", p.dispName)
	}
}

func TestDumpPluginWindowsCallerTwoDLLs(t *testing.T) {
	defer useFakeDumperLogoHash(t)()
	// Two valid plugins (fake + md) load side by side and the fake
	// still dumps correctly — a refused or foreign plugin must not
	// disturb the others.
	dir := t.TempDir()
	for _, src := range []string{"dumper_fake.dll", "dumper_fake_md.dll"} {
		b, err := os.ReadFile(filepath.Join("testdata", "dumper", src))
		if err != nil {
			t.Fatalf("read %s: %v", src, err)
		}
		if err := os.WriteFile(filepath.Join(dir, src), b, 0644); err != nil {
			t.Fatalf("write %s: %v", src, err)
		}
	}
	dumpers, errs := loadDumperPlugins(dir)
	if len(dumpers) != 2 || len(errs) != 0 {
		t.Fatalf("want 2 loaded, 0 refused, got %d loaded, errs %v", len(dumpers), errs)
	}
	fake := dumperPluginByName(dumpers, "dumper_fake.dll")
	if fake == nil {
		t.Fatal("fake plugin not found after loading two DLLs")
	}
	sink := runWindowsPlugin(t, fake, "fake:ok", dumpKindROM, 0, "", "", nil, nil)
	if sink.doneErr != nil {
		t.Fatalf("ROM dump with two DLLs loaded failed: %v", sink.doneErr)
	}
	if sink.doneTitle != "FAKEDUMPER" {
		t.Errorf("title = %q, want FAKEDUMPER", sink.doneTitle)
	}
}

func TestDumpPluginWindowsCallerCheapDumperJP(t *testing.T) {
	// The real CheapDumperJP 1.1 DLL (v4) loads with the right name,
	// version, caps and systems. It talks to hardware, so no dump
	// is attempted here — the real-hardware comparison is リコ's
	// check (see tests/release_v083.md).
	p := loadTestDumperDLL(t, "dumper_cheapdumperjp.dll")
	if p.dispName != "CheapDumperJP" || p.dispVersion != "1.1" {
		t.Errorf("CheapDumperJP = %q %q, want CheapDumperJP 1.1", p.dispName, p.dispVersion)
	}
	if p.systems != "gb,gbc" || !p.hasSystems {
		t.Errorf("CheapDumperJP systems = %q (has %v), want gb,gbc", p.systems, p.hasSystems)
	}
	wantCaps := uint32(dumperCapROM | dumperCapSave | dumperCapClock | dumperCapRestore | dumperCapPort)
	if p.caps != wantCaps {
		t.Errorf("CheapDumperJP caps = %05b, want %05b", p.caps, wantCaps)
	}
	if p.funcs != [10]bool{true, true, true, true, true, true} {
		t.Errorf("CheapDumperJP funcs = %v, want all present", p.funcs)
	}
	// With no device on the port, open fails cleanly (no crash,
	// no hang): the DLL reports E_NO_DEVICE.
	sink := runWindowsPlugin(t, p, "COM99", dumpKindROM, 0, "", "", nil, nil)
	if sink.doneErr == nil {
		t.Fatal("CheapDumperJP on COM99 should fail with no device")
	}
	t.Logf("CheapDumperJP COM99: %v", sink.doneErr)
}

// TestLoadDumperPluginsUppercaseName checks that a dumper plugin is
// found even when its file name has uppercase letters (0.8.5): Go's
// filepath.Glob is case-sensitive even on Windows, so the old
// Glob("dumper_*.dll") missed Dumper_Fake.DLL entirely — it never
// appeared in the menu or in the plugin info's skipped list.
func TestLoadDumperPluginsUppercaseName(t *testing.T) {
	dir := t.TempDir()
	b, err := os.ReadFile(filepath.Join("testdata", "dumper", "dumper_fake.dll"))
	if err != nil {
		t.Fatalf("read dumper_fake.dll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Dumper_Fake.DLL"), b, 0644); err != nil {
		t.Fatalf("write Dumper_Fake.DLL: %v", err)
	}
	dumpers, errs := loadDumperPlugins(dir)
	if len(errs) != 0 {
		t.Fatalf("loadDumperPlugins errs = %v, want none", errs)
	}
	if len(dumpers) != 1 {
		t.Fatalf("want 1 dumper plugin, got %d", len(dumpers))
	}
	if p := dumperPluginByName(dumpers, "Dumper_Fake.DLL"); p == nil || p.dispName != "FakeDumper" {
		t.Errorf("Dumper_Fake.DLL not loaded as FakeDumper: %+v", dumpers)
	}
}
