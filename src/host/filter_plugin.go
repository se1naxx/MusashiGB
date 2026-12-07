// Filter plugins (filter API v1, 0.8.6) — sdk/filter_plugin.h.
//
// The host loads plugins/filter_*.dll at startup and offers each
// plugin's variants in the View > Filter menu, after the five
// built-in software filters. The DLL only computes pixels: it
// receives palette- and colour-corrected RGB, expands it by an
// integer scale k, and returns it; the host keeps the final GDI
// stretch to the window size.
//
// This file is the platform-independent part (selection, scale
// choice, config parsing, menu list, system matching) so it is
// exercised on any OS. The Windows-only wiring (DLL loading,
// SyscallN calls, sessions) is in filter_windows.go, and the
// non-Windows loader stub is in filter_unix.go.

package main

import (
	"strconv"
	"strings"
)

// filterAPIVersion is the filter API version this host speaks
// (sdk/filter_plugin.h FILTER_API_VERSION). A DLL whose
// filter_api_version() differs is not loaded.
const filterAPIVersion = 1

// Filter capabilities (sdk/filter_plugin.h FILTER_CAP_*).
const (
	filterCapHistory = 0x01 // the plugin remembers the previous frame (ghosting etc.)
	filterCapNoGhost = 0x02 // stop the host's ghosting while this filter runs
	filterCapSmooth  = 0x04 // the final GDI stretch should be HALFTONE (smooth)
)

// Screen systems (sdk/filter_plugin.h FILTER_SYS_*).
const (
	filterSysDMG = 1
	filterSysCGB = 2
	filterSysSGB = 3
)

// filterPlugin is one loaded filter plugin DLL.
type filterPlugin struct {
	name        string // file base name, e.g. "filter_lcd.dll"
	path        string // full DLL path
	version     uint32 // filter_api_version()
	dispName    string // filter_info()->name, e.g. "液晶"
	dispVersion string // filter_info()->version, e.g. "1.0"
	caps        uint32 // FILTER_CAP_*
	systems     uint32 // FILTER_SYS_BIT(...) sum
	scales      uint32 // bit k = k× (k is 1..8)
	variants    []string
	funcs       [5]bool // open/close/apply/reset/batteryLevel present (FILTER_HAS)
	api         uintptr // FilterApi table pointer (Windows only)
}

// filterChoice is the currently selected filter: either one of the
// five built-ins (builtin 0..FilterCount-1, plugin nil) or one
// variant of a loaded plugin (builtin -1).
type filterChoice struct {
	builtin int // >= 0: built-in filter index; -1: plugin filter
	plugin  *filterPlugin
	variant int
}

// filterIsBuiltin reports whether the choice is a built-in filter.
func (c filterChoice) filterIsBuiltin() bool { return c.plugin == nil }

// filterLabel is the menu/OSD label for a choice ("なし（くっきりドット）"
// for a built-in, "液晶：自動" for a plugin variant).
func filterLabel(c filterChoice) string {
	if c.plugin == nil {
		if c.builtin >= 0 && c.builtin < len(filterNames) {
			return filterNames[c.builtin]
		}
		return filterNames[FilterNearest]
	}
	return filterMenuLabel(c.plugin.dispName, c.plugin.variants[c.variant])
}

// filterMenuLabel builds one plugin menu item label ("名前：種類").
func filterMenuLabel(name, variant string) string {
	if variant == "" {
		return name
	}
	return name + "：" + variant
}

// filterMenuItem is one plugin variant as it appears in the menu
// (built-ins keep their own idFilterBase+i range).
type filterMenuItem struct {
	plugin  *filterPlugin
	variant int
	label   string
}

// filterMenuItems builds the flat plugin menu list in load order:
// each plugin's variants in order, after the five built-ins.
func filterMenuItems(plugins []*filterPlugin) []filterMenuItem {
	var out []filterMenuItem
	for _, p := range plugins {
		for i, v := range p.variants {
			out = append(out, filterMenuItem{plugin: p, variant: i, label: filterMenuLabel(p.dispName, v)})
		}
	}
	return out
}

// filterChooseScale picks the scale for a plugin from the k the
// window size gives (same k as the built-in filters: destH/src.H,
// +1 when not exact, clamped 2..8 — see filterScaleK). When k is
// not in the plugin's scales, the nearest smaller scale wins; when
// there is none, the nearest larger one; when the plugin supports
// no scale at all, ok is false and the host falls back to "なし".
func filterChooseScale(scales uint32, k int) (scale int, ok bool) {
	if k < 1 {
		k = 1
	}
	if k > 8 {
		k = 8
	}
	if scales&(1<<uint(k)) != 0 {
		return k, true
	}
	for s := k - 1; s >= 1; s-- {
		if scales&(1<<uint(s)) != 0 {
			return s, true
		}
	}
	for s := k + 1; s <= 8; s++ {
		if scales&(1<<uint(s)) != 0 {
			return s, true
		}
	}
	return 0, false
}

// filterScaleK is the scale the window size gives (the built-in
// applyFilter's k): destH/src.H, +1 when not exact, clamped 2..8.
func filterScaleK(destH, srcH int) int {
	if srcH <= 0 {
		return 2
	}
	k := destH / srcH
	if destH%srcH != 0 {
		k++
	}
	if k < 2 {
		k = 2
	}
	if k > 8 {
		k = 8
	}
	return k
}

// filterSystemFor maps a frame to its screen system: 256x224 is the
// Super Game Boy (SNES output), otherwise colour cores are CGB and
// the rest are DMG.
func filterSystemFor(w, h int, isColor bool) int {
	if w == 256 && h == 224 {
		return filterSysSGB
	}
	if isColor {
		return filterSysCGB
	}
	return filterSysDMG
}

// filterSupportsSystem reports whether a plugin handles a screen
// system (FILTER_SYS_BIT).
func filterSupportsSystem(p *filterPlugin, system int) bool {
	if p == nil || system < 1 || system > 3 {
		return false
	}
	return p.systems&(1<<uint(system)) != 0
}

// filterSystemsText formats a plugin's systems bitmask for the
// plugin info screen ("DMG, CGB").
func filterSystemsText(systems uint32) string {
	var parts []string
	for _, s := range []struct {
		bit  uint32
		name string
	}{
		{1 << filterSysDMG, "DMG"},
		{1 << filterSysCGB, "CGB"},
		{1 << filterSysSGB, "SGB"},
	} {
		if systems&s.bit != 0 {
			parts = append(parts, s.name)
		}
	}
	return strings.Join(parts, ", ")
}

// filterNoGhostActive reports whether the host's ghosting must stop
// for the current frame: the selected filter is a plugin with the
// NO_GHOST cap, and it handles this screen's system. A plugin that
// cannot run on this screen never stops the host ghosting (and the
// menu greys it out).
func filterNoGhostActive(c filterChoice, system int) bool {
	if c.plugin == nil {
		return false
	}
	if c.plugin.caps&filterCapNoGhost == 0 {
		return false
	}
	return filterSupportsSystem(c.plugin, system)
}

// filterLookupPlugin finds a loaded plugin by its config name (the
// file base name without ".dll", lowercased) and variant index.
func filterLookupPlugin(plugins []*filterPlugin, sel string) (*filterPlugin, int, bool) {
	name, variant, ok := filterSplitSel(sel)
	if !ok {
		return nil, 0, false
	}
	for _, p := range plugins {
		base := strings.TrimSuffix(strings.ToLower(p.name), ".dll")
		if base == name {
			if variant < 0 || variant >= len(p.variants) {
				return nil, 0, false
			}
			return p, variant, true
		}
	}
	return nil, 0, false
}

// filterSplitSel splits a plugin selection string ("filter_lcd:0")
// into its DLL base name and variant index.
func filterSplitSel(sel string) (name string, variant int, ok bool) {
	parts := strings.Split(sel, ":")
	if len(parts) < 1 || len(parts) > 2 {
		return "", 0, false
	}
	name = strings.ToLower(strings.TrimSpace(parts[0]))
	if name == "" {
		return "", 0, false
	}
	variant = 0
	if len(parts) == 2 {
		v, err := strconv.Atoi(strings.TrimSpace(parts[1]))
		if err != nil || v < 0 {
			return "", 0, false
		}
		variant = v
	}
	return name, variant, true
}

// filterResolveChoice resolves the configured selection to the
// filter that actually runs: the named plugin variant when the DLL
// is loaded, otherwise the built-in filter index (the fallback).
// The config value itself is left alone, so the plugin selection
// comes back when its DLL reappears.
func filterResolveChoice(builtin int, pluginSel string, plugins []*filterPlugin) filterChoice {
	if pluginSel != "" {
		if p, v, ok := filterLookupPlugin(plugins, pluginSel); ok {
			return filterChoice{builtin: -1, plugin: p, variant: v}
		}
	}
	if builtin < 0 || builtin >= FilterCount {
		builtin = FilterNearest
	}
	return filterChoice{builtin: builtin}
}

// filterParseConfig parses a config.ini filter= value. A plain
// number (0..4) is a built-in filter; "plugin:<name>:<variant>" is
// a plugin filter. Anything else is ignored (ok is false, the
// caller keeps the current values).
func filterParseConfig(v string) (builtin int, pluginSel string, ok bool) {
	v = strings.TrimSpace(v)
	if n, err := strconv.Atoi(v); err == nil {
		if n >= 0 && n < FilterCount {
			return n, "", true
		}
		return 0, "", false
	}
	if strings.HasPrefix(v, "plugin:") {
		rest := strings.TrimPrefix(v, "plugin:")
		if _, _, ok := filterSplitSel(rest); ok {
			return FilterNearest, rest, true
		}
	}
	return 0, "", false
}

// filterFormatConfig formats a selection for config.ini: a plain
// number for a built-in filter, "plugin:<name>:<variant>" for a
// plugin filter.
func filterFormatConfig(builtin int, pluginSel string) string {
	if pluginSel != "" {
		return "plugin:" + pluginSel
	}
	return strconv.Itoa(builtin)
}

// filterSelFor builds the config string for a plugin variant
// ("<dll-base>:<variant>", e.g. "filter_lcd:0").
func filterSelFor(p *filterPlugin, variant int) string {
	return strings.TrimSuffix(strings.ToLower(p.name), ".dll") + ":" + strconv.Itoa(variant)
}

// filterFuncsPresent reports which FilterApi functions exist from
// structSize (FILTER_HAS, sdk/filter_plugin.h). A missing function
// is never called. Offsets in the C FilterApi table (filterApiC in
// filter_windows.go): open 8, close 16, apply 24, reset 32,
// batteryLevel 40 — so a 40-byte table (the original v1) has no
// batteryLevel, and a 48-byte table has it. Pure (no syscalls), so
// it lives here in the platform-independent file and is unit-tested.
func filterFuncsPresent(structSize uint32) [5]bool {
	offs := [5]uint32{8, 16, 24, 32, 40}
	var out [5]bool
	for i, o := range offs {
		out[i] = structSize >= o+8
	}
	return out
}

// changes, the host closes the session and opens a new one
// (close -> open, FilterApi item 4).
type filterSessionKey struct {
	plugin  *filterPlugin
	variant int
	system  int
	w, h    int
	scale   int
}
