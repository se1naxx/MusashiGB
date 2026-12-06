//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPluginInfoFromRealDLLs loads the real test-double DLLs (the v4
// fake dumper plugins + the cart template) and checks the four
// sections of the plugin info screen. It runs on Windows only: the
// loaders call the DLLs. The pure text builder is covered on Linux
// (plugininfo_test.go).
func TestPluginInfoFromRealDLLs(t *testing.T) {
	dir := t.TempDir()
	copy := func(src, dst string) {
		t.Helper()
		b, err := os.ReadFile(src)
		if err != nil {
			t.Fatalf("read %s: %v", src, err)
		}
		if err := os.WriteFile(filepath.Join(dir, dst), b, 0644); err != nil {
			t.Fatalf("write %s: %v", dst, err)
		}
	}
	// All seven dumper test doubles (v4).
	for _, f := range []string{
		"dumper_fake.dll", "dumper_fake_badver.dll", "dumper_fake_short.dll",
		"dumper_fake_md.dll", "dumper_fake_oldinfo.dll",
		"dumper_fake_noexport.dll", "dumper_fake_junk.dll",
	} {
		copy(filepath.Join("testdata", "dumper", f), f)
	}
	// The cart template (handles $EE) as the cart extension.
	copy(filepath.Join("..", "..", "sdk", "cart_template", "cart_template.dll"), "cart_template.dll")

	dumpers, dumperErrs := loadDumperPlugins(dir)
	if len(dumpers) != 3 {
		t.Fatalf("want 3 loaded dumper plugins (fake, short, md), got %d (%v), errs %v", len(dumpers), dumpers, dumperErrs)
	}
	if len(dumperErrs) != 4 {
		t.Fatalf("want 4 refused dumper DLLs (badver, oldinfo, noexport, junk), got %d: %v", len(dumperErrs), dumperErrs)
	}
	// The md plugin loads (it is a valid v4 DLL) — it is the menu
	// filter, not the loader, that hides it for Game Boy games.
	if md := dumperPluginByName(dumpers, "dumper_fake_md.dll"); md == nil || md.systems != "md" || md.dispName != "FakeDumperMD" {
		t.Errorf("md plugin not loaded as expected: %+v", md)
	}
	// The short-table plugin loads with only ROM + save.
	if short := dumperPluginByName(dumpers, "dumper_fake_short.dll"); short == nil {
		t.Errorf("short plugin not loaded")
	} else {
		rom, save, restore, port := dumperPluginButtons(short)
		if !rom || !save || restore || !port {
			t.Errorf("short plugin buttons = rom %v save %v restore %v port %v, want true true false true", rom, save, restore, port)
		}
	}

	carts, cartErrs := loadCartExts(dir)
	if len(carts) != 1 || len(cartErrs) != 0 {
		t.Fatalf("want 1 loaded cart extension, 0 errs, got %d carts, errs %v", len(carts), cartErrs)
	}
	if got := cartExtTypes(carts[0]); len(got) != 1 || got[0] != 0xEE {
		t.Errorf("cart template types = %v, want [$EE]", got)
	}

	// The attached mark: the template is the current game's extension.
	text := pluginInfoFrom(nil, carts, carts[0], dumpers, nil, nil, cartErrs, dumperErrs, nil)
	for _, want := range []string{
		"ゲーム機", "カート", "吸い出し機", "フィルター", "読み込まなかったもの",
		"ゲーム機\n  なし",
		"フィルター\n  なし",
		"cart_template.dll  $EE  ← 今のゲームで使用中",
		"dumper_fake.dll  FakeDumper 1.1 (gb, gbc)",
		"dumper_fake_short.dll  FakeDumper 1.1 (gb, gbc)",
		"dumper_fake_md.dll  FakeDumperMD 1.1 (md)",
		"dumper_fake_badver.dll:",
		"dumper_fake_oldinfo.dll:",
		"dumper_fake_noexport.dll:",
		"dumper_fake_junk.dll:",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	// Every refused DLL gets its reason on the same line.
	for _, e := range dumperErrs {
		if !strings.Contains(text, e) {
			t.Errorf("refused line %q missing in:\n%s", e, text)
		}
	}
}

// TestLoadPluginsSkipsExtensions checks that the core loader
// (loadPlugins) does not log an error for extension DLLs
// (cart_/dumper_-prefixed, any case). The predicate itself is covered
// on Linux (TestIsExtensionDLLName); this runs the real loader.
func TestLoadPluginsSkipsExtensions(t *testing.T) {
	dir := t.TempDir()
	// The cart template as-is.
	b, err := os.ReadFile(filepath.Join("..", "..", "sdk", "cart_template", "cart_template.dll"))
	if err != nil {
		t.Fatalf("read cart_template.dll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cart_template.dll"), b, 0644); err != nil {
		t.Fatalf("write cart_template.dll: %v", err)
	}
	// The dumper fake ONLY under an uppercase name (Windows file
	// names are case-insensitive, so this must still be skipped as a
	// dumper plugin — writing both cases would collapse to one file
	// on NTFS, so only the uppercase name is placed).
	b, err = os.ReadFile(filepath.Join("testdata", "dumper", "dumper_fake.dll"))
	if err != nil {
		t.Fatalf("read dumper_fake.dll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Dumper_Fake.DLL"), b, 0644); err != nil {
		t.Fatalf("write Dumper_Fake.DLL: %v", err)
	}

	plugins, errs := loadPlugins(dir)
	if len(plugins) != 0 {
		t.Errorf("want no core plugins loaded from extension DLLs, got %d", len(plugins))
	}
	if len(errs) != 0 {
		t.Errorf("want no errors from extension DLLs, got %v", errs)
	}
}

// TestLoadCartExtsUppercaseName checks that a cart extension is
// found even when its file name has uppercase letters (0.8.5): Go's
// filepath.Glob is case-sensitive even on Windows, so the old
// Glob("cart_*.dll") missed CART_X.dll entirely.
func TestLoadCartExtsUppercaseName(t *testing.T) {
	dir := t.TempDir()
	b, err := os.ReadFile(filepath.Join("..", "..", "sdk", "cart_template", "cart_template.dll"))
	if err != nil {
		t.Fatalf("read cart_template.dll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "CART_X.dll"), b, 0644); err != nil {
		t.Fatalf("write CART_X.dll: %v", err)
	}
	carts, errs := loadCartExts(dir)
	if len(errs) != 0 {
		t.Fatalf("loadCartExts errs = %v, want none", errs)
	}
	if len(carts) != 1 {
		t.Fatalf("want 1 cart extension, got %d", len(carts))
	}
	if got := cartExtTypes(carts[0]); len(got) != 1 || got[0] != 0xEE {
		t.Errorf("CART_X.dll types = %v, want [$EE]", got)
	}
}
