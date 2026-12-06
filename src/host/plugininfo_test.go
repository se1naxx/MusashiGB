package main

import (
	"strings"
	"testing"
)

var pluginInfoLabelsJP = pluginInfoLabels{
	console: "ゲーム機", cart: "カート", dumper: "吸い出し機", filter: "フィルター",
	refused: "読み込まなかったもの", none: "なし",
	file: "ファイル:", exts: "対応拡張子:", attached: "← 今のゲームで使用中",
}

var pluginInfoLabelsEN = pluginInfoLabels{
	console: "Game console", cart: "Cartridge", dumper: "Dumper", filter: "Filter",
	refused: "Not loaded", none: "None",
	file: "File:", exts: "Extensions:", attached: "← in use by the current game",
}

func TestPluginInfoTextFull(t *testing.T) {
	text := pluginInfoText(pluginInfoLabelsJP,
		[]pluginInfoCore{{name: "Game Boy / Game Boy Color", version: "0.8.2", path: `C:\MusashiGB\plugins\gb.dll`, exts: []string{"gb", "gbc", "dmg", "sgb"}}},
		[]pluginInfoCart{
			{name: "cart_mbc7.dll", types: []byte{0x22}, attached: true},
			{name: "cart_template.dll", types: []byte{0xEE}},
		},
		[]pluginInfoDumper{
			{name: "dumper_cheapdumperjp.dll", dispName: "CheapDumperJP", dispVersion: "1.1", systems: "gb,gbc"},
			{name: "dumper_fake_md.dll", dispName: "FakeDumperMD", dispVersion: "1.1", systems: "md"},
		},
		[]pluginInfoFilter{
			{name: "filter_lcd.dll", dispName: "液晶", dispVersion: "1.0", systems: "DMG, CGB"},
		},
		[]string{"dumper_fake_badver.dll: API v2 (host is v1)", "dumper_fake_junk.dll: not a DLL"},
	)
	// Five sections, in order.
	sections := []string{"ゲーム機", "カート", "吸い出し機", "フィルター", "読み込まなかったもの"}
	last := -1
	for _, s := range sections {
		i := strings.Index(text, s)
		if i < 0 {
			t.Fatalf("section %q missing in:\n%s", s, text)
		}
		if i < last {
			t.Fatalf("section %q out of order in:\n%s", s, text)
		}
		last = i
	}
	// Core: name + version, file, extensions.
	for _, want := range []string{
		"Game Boy / Game Boy Color 0.8.2",
		`ファイル: C:\MusashiGB\plugins\gb.dll`,
		"対応拡張子: gb, gbc, dmg, sgb",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	// Carts: types as $XX; the attached mark only on the attached one.
	if !strings.Contains(text, "cart_mbc7.dll  $22  ← 今のゲームで使用中") {
		t.Errorf("attached cart line missing in:\n%s", text)
	}
	if !strings.Contains(text, "cart_template.dll  $EE") {
		t.Errorf("template cart line missing in:\n%s", text)
	}
	if strings.Contains(text, "cart_template.dll  $EE  ←") {
		t.Errorf("unattached cart must not carry the mark in:\n%s", text)
	}
	// Dumpers: name, version, systems with ", ".
	if !strings.Contains(text, "dumper_cheapdumperjp.dll  CheapDumperJP 1.1 (gb, gbc)") {
		t.Errorf("dumper line missing in:\n%s", text)
	}
	if !strings.Contains(text, "dumper_fake_md.dll  FakeDumperMD 1.1 (md)") {
		t.Errorf("md dumper line missing in:\n%s", text)
	}
	// Filters: name, version, systems.
	if !strings.Contains(text, "filter_lcd.dll  液晶 1.0 (DMG, CGB)") {
		t.Errorf("filter line missing in:\n%s", text)
	}
	// Refused: name + reason, one line each.
	for _, want := range []string{
		"dumper_fake_badver.dll: API v2 (host is v1)",
		"dumper_fake_junk.dll: not a DLL",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing refused line %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "読み込まなかったもの\n  なし") {
		t.Errorf("refused section must not say none when there are refused DLLs:\n%s", text)
	}
}

func TestPluginInfoTextEmpty(t *testing.T) {
	text := pluginInfoText(pluginInfoLabelsJP, nil, nil, nil, nil, nil)
	for _, s := range []string{"ゲーム機", "カート", "吸い出し機", "フィルター", "読み込まなかったもの"} {
		if !strings.Contains(text, s) {
			t.Errorf("section %q missing in:\n%s", s, text)
		}
	}
	if n := strings.Count(text, "なし"); n != 5 {
		t.Errorf("want 5 empty sections (なし x5), got %d in:\n%s", n, text)
	}
}

func TestPluginInfoTextEnglish(t *testing.T) {
	text := pluginInfoText(pluginInfoLabelsEN,
		[]pluginInfoCore{{name: "Game Boy / Game Boy Color", version: "0.8.2", path: `C:\MusashiGB\plugins\gb.dll`, exts: []string{"gb", "gbc"}}},
		[]pluginInfoCart{{name: "cart_mbc7.dll", types: []byte{0x22}, attached: true}},
		[]pluginInfoDumper{{name: "dumper_cheapdumperjp.dll", dispName: "CheapDumperJP", dispVersion: "1.1", systems: "gb,gbc"}},
		[]pluginInfoFilter{{name: "filter_lcd.dll", dispName: "液晶", dispVersion: "1.0", systems: "DMG, CGB"}},
		nil,
	)
	for _, want := range []string{
		"Game console",
		"Cartridge",
		"Dumper",
		"Filter",
		"Not loaded",
		"File: ",
		"Extensions: gb, gbc",
		"cart_mbc7.dll  $22  ← in use by the current game",
		"dumper_cheapdumperjp.dll  CheapDumperJP 1.1 (gb, gbc)",
		"filter_lcd.dll  液晶 1.0 (DMG, CGB)",
		"Not loaded\n  None",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	for _, jp := range []string{"ゲーム機", "カート", "吸い出し機", "フィルター", "読み込まなかったもの", "なし", "ファイル:", "対応拡張子:", "使用中"} {
		if strings.Contains(text, jp) {
			t.Errorf("Japanese %q leaked into English text:\n%s", jp, text)
		}
	}
}

func TestPluginInfoSystems(t *testing.T) {
	if got := pluginInfoSystems("gb,gbc"); got != "gb, gbc" {
		t.Errorf("pluginInfoSystems(%q) = %q, want %q", "gb,gbc", got, "gb, gbc")
	}
	if got := pluginInfoSystems("md"); got != "md" {
		t.Errorf("pluginInfoSystems(%q) = %q, want %q", "md", got, "md")
	}
	if got := pluginInfoSystems(""); got != "" {
		t.Errorf("pluginInfoSystems(%q) = %q, want empty", "", got)
	}
}
