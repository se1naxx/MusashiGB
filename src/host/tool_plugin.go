package main

import (
	"path/filepath"
	"strings"
	"unicode"
)

// Tool plugins (tool API v1, 2026-12-23, Rico: one common rule for
// tools, first used by Hotaru). A tool is not an emulation core: it
// is a DLL with its own window, opened from the Plugins menu. The
// contract is sdk/tool_plugin.h. plugins/muppi.dll is older than this
// API and keeps its own loader (muppi_tool_windows.go).

const toolAPIVersion = 1

// toolMenuCap keeps the menu ids of tools (idToolBase+i) below the
// next fixed id (idPluginDir).
const toolMenuCap = 16

// toolPlugin is one loaded plugins/tool_*.dll.
type toolPlugin struct {
	name    string // file name (tool_hotaru.dll)
	path    string
	nameJa  string
	nameEn  string
	version string
	menuJa  string
	menuEn  string
	open    int32 // 1 while the tool's window is open
	toolSys       // DLL handle and open function (Windows)
}

// toolText makes a string from a DLL safe to show on one line: no
// control or invisible formatting characters (a tab would start the
// shortcut column of a menu), no broken UTF-8, and at most max
// characters.
func toolText(s string, max int) string {
	var out []rune
	for _, r := range strings.ToValidUTF8(s, "") {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		out = append(out, r)
	}
	if len(out) > max {
		out = append(out[:max-1], '…')
	}
	return strings.TrimSpace(string(out))
}

// Lengths that fit the Plugins menu and the plugin info screen.
const (
	toolNameMax    = 24
	toolVersionMax = 16
	toolMenuMax    = 40
)

// toolMayWake says whether a tool may open its window by itself when
// MusashiGB starts (tool_wants_open). Only Rosie, who guards the ears and
// is of no use when forgotten; no other tool should show a window or open
// a port unasked. A longer list is Riko's decision (2026-12-27).
func toolMayWake(file string) bool {
	return strings.EqualFold(file, "tool_rosie.dll")
}

// toolIsIR says whether a tool is Hotaru, the infrared tool. It is
// listed in the Communication menu instead of the Plugins menu
// (リコ, 2027-01-01); the other tools stay under Plugins.
func toolIsIR(file string) bool {
	return strings.EqualFold(file, "tool_hotaru.dll")
}

// dispName is the tool's name in the given language (cfg.Lang == 1 is
// English). A missing name falls back to the other language, then to
// the file name, so a menu line is never empty.
func (t *toolPlugin) dispName(en bool) string {
	return firstText(en, t.nameJa, t.nameEn, filepath.Base(t.name))
}

// menuText is the tool's line in the Plugins menu. "&" is doubled:
// a single one would underline the next letter instead of showing.
func (t *toolPlugin) menuText(en bool) string {
	return strings.ReplaceAll(firstText(en, t.menuJa, t.menuEn, t.dispName(en)), "&", "&&")
}

func firstText(en bool, ja, english, fallback string) string {
	if en {
		ja, english = english, ja
	}
	for _, s := range []string{ja, english} {
		if s != "" {
			return s
		}
	}
	return fallback
}

// toolInfoText is the tools section of the plugin info screen: one
// line for each tool, Muppi first, then the refused ones. It returns
// "" when there is nothing to show.
func toolInfoText(head, headRefused string, lines, refused []string) string {
	s := ""
	if len(lines) > 0 {
		s += "\n\n" + head
		for _, l := range lines {
			s += "\n  " + l
		}
	}
	if len(refused) > 0 {
		s += "\n\n" + headRefused
		for _, l := range refused {
			s += "\n  " + l
		}
	}
	return s
}
