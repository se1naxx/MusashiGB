// Plugin info screen (0.8.3).
//
// The "プラグイン情報..." menu item shows every plugin in one message
// box, in four sections: game console (cores), cartridge extensions,
// dumpers, and DLLs that were not loaded (with their reasons). Before
// 0.8.3 it showed only the one core whose menu item was clicked, so
// cart_mbc7.dll and dumper_cheapdumperjp.dll were invisible from the
// screen even though they were loaded.
//
// The builder takes plain data (no Windows types) so it is testable
// on Linux; the menu handler (main.go, Windows) converts the live
// registries into it (pluginInfoFrom) and supplies the translated
// labels (pluginInfoLabelsCurrent, using L()). The builder itself
// never calls L() — L() lives in the Windows-only i18n.go.

package main

import (
	"fmt"
	"strings"
)

// pluginInfoCore is one loaded emulation core for the info screen.
type pluginInfoCore struct {
	name    string // emu_name(), e.g. "Game Boy / Game Boy Color"
	version string // emu_core_version(), e.g. "0.8.2" ("" when unknown)
	path    string // full DLL path
	exts    []string
}

// pluginInfoCart is one loaded cartridge extension for the info screen.
type pluginInfoCart struct {
	name     string // file base name, e.g. "cart_mbc7.dll"
	types    []byte // cartridge types ($0147) it handles, e.g. {0x22}
	attached bool   // attached to the current game (app.cartExt)
}

// pluginInfoDumper is one loaded dumper plugin for the info screen.
type pluginInfoDumper struct {
	name        string // file base name, e.g. "dumper_cheapdumperjp.dll"
	dispName    string // dumper_info()->name, e.g. "CheapDumperJP"
	dispVersion string // dumper_info()->version, e.g. "1.1"
	systems     string // dumper_info()->systems, e.g. "gb,gbc"
}

// pluginInfoFilter is one loaded filter plugin for the info screen.
type pluginInfoFilter struct {
	name        string // file base name, e.g. "filter_lcd.dll"
	dispName    string // filter_info()->name, e.g. "液晶"
	dispVersion string // filter_info()->version, e.g. "1.0"
	systems     string // "DMG, CGB" (from the systems bitmask)
}

// pluginInfoLabels are the translated words the builder uses. The
// Windows handler fills them from L(); tests pass literals.
type pluginInfoLabels struct {
	console  string // "ゲーム機" / "Game console"
	cart     string // "カート" / "Cartridge"
	dumper   string // "吸い出し機" / "Dumper"
	filter   string // "フィルター" / "Filter"
	refused  string // "読み込まなかったもの" / "Not loaded"
	none     string // "なし" / "None"
	file     string // "ファイル:" / "File:"
	exts     string // "対応拡張子:" / "Extensions:"
	attached string // "← 今のゲームで使用中" / "← in use by the current game"
}

// pluginInfoSystems formats a systems string ("gb,gbc") for display
// ("gb, gbc").
func pluginInfoSystems(systems string) string {
	var parts []string
	for _, s := range strings.Split(systems, ",") {
		if s = strings.TrimSpace(s); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, ", ")
}

// pluginInfoText builds the five-section plugin info text. Empty
// sections show the labels.none word. refused holds one "file:
// reason" line per DLL that was not loaded (from the four loaders'
// errs).
func pluginInfoText(lb pluginInfoLabels, cores []pluginInfoCore, carts []pluginInfoCart, dumpers []pluginInfoDumper, filters []pluginInfoFilter, refused []string) string {
	var b strings.Builder
	// ゲーム機
	b.WriteString(lb.console + "\n")
	if len(cores) == 0 {
		b.WriteString("  " + lb.none + "\n")
	}
	for _, c := range cores {
		title := c.name
		if c.version != "" {
			title += " " + c.version
		}
		b.WriteString("  " + title + "\n")
		b.WriteString("  " + lb.file + " " + c.path + "\n")
		b.WriteString("  " + lb.exts + " " + strings.Join(c.exts, ", ") + "\n")
	}
	// カート
	b.WriteString("\n" + lb.cart + "\n")
	if len(carts) == 0 {
		b.WriteString("  " + lb.none + "\n")
	}
	for _, c := range carts {
		var types []string
		for _, t := range c.types {
			types = append(types, fmt.Sprintf("$%02X", t))
		}
		line := "  " + c.name
		if len(types) > 0 {
			line += "  " + strings.Join(types, ", ")
		}
		if c.attached {
			line += "  " + lb.attached
		}
		b.WriteString(line + "\n")
	}
	// 吸い出し機
	b.WriteString("\n" + lb.dumper + "\n")
	if len(dumpers) == 0 {
		b.WriteString("  " + lb.none + "\n")
	}
	for _, d := range dumpers {
		line := "  " + d.name + "  " + d.dispName
		if d.dispVersion != "" {
			line += " " + d.dispVersion
		}
		if sys := pluginInfoSystems(d.systems); sys != "" {
			line += " (" + sys + ")"
		}
		b.WriteString(line + "\n")
	}
	// フィルター
	b.WriteString("\n" + lb.filter + "\n")
	if len(filters) == 0 {
		b.WriteString("  " + lb.none + "\n")
	}
	for _, f := range filters {
		line := "  " + f.name + "  " + f.dispName
		if f.dispVersion != "" {
			line += " " + f.dispVersion
		}
		if f.systems != "" {
			line += " (" + f.systems + ")"
		}
		b.WriteString(line + "\n")
	}
	// 読み込まなかったもの
	b.WriteString("\n" + lb.refused + "\n")
	if len(refused) == 0 {
		b.WriteString("  " + lb.none + "\n")
	}
	for _, r := range refused {
		b.WriteString("  " + r + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}
