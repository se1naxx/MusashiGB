//go:build windows

package main

import (
	"fmt"
	"strings"
	"syscall"
	"unsafe"
)

// Plugin is an emulation core DLL in the plugins folder. See sdk/emu_plugin.h.
type Plugin struct {
	Path  string
	Name  string
	Exts  []string
	dll   *syscall.DLL
	procs map[string]*syscall.Proc
}

var pluginFuncs = []string{
	"emu_api_version", "emu_name", "emu_extensions", "emu_width", "emu_height", "emu_fps_milli",
	"emu_load_rom", "emu_reset", "emu_set_input", "emu_set_time", "emu_run_frame",
	"emu_set_palette", "emu_framebuffer", "emu_set_audio_rate", "emu_audio_read", "emu_set_sgb_palette",
	"emu_sram_size", "emu_sram_save", "emu_sram_load", "emu_sram_dirty",
	"emu_sram_min_size", // a save shorter than this is cut off; optional
	"emu_state_size", "emu_state_save", "emu_state_load", "emu_rom_title", "emu_set_option", "emu_is_color", "emu_load_bootrom",
	"emu_core_version", "emu_rumble_active", "emu_link_enable", "emu_run_slice", "emu_link_peek", "emu_link_set_in", "emu_link_receive",
	"emu_debug_pc", "emu_debug_read", "emu_debug_read_raw", "emu_serial_log",
	"emu_video_copy", // the picture's material in one copy (ToolHost.video_watch), optional
	"emu_debug_regs", "emu_debug_sp", "emu_debug_cpu", "emu_debug_apu",
	"emu_debug_stop", "emu_debug_bp_set", "emu_debug_bp_clear",
	"emu_debug_wp_set", "emu_debug_wp_clear", "emu_debug_step",
	"emu_set_ir",
	"emu_ir_in", "emu_ir_out", "emu_ir_run", // cartridge IR port (HuC1/HuC3), optional
	"emu_cgb_ir_in", "emu_cgb_ir_out", "emu_cgb_ir_run", // CGB console IR port ($FF56) raw light, optional
	// PPU register write trace (0.8.7, fix8): the core records
	// LCDC/STAT/SCY/SCX/WY/WX writes in a ring buffer. Optional
	// like the cart API: a core without them has no trace support
	// (Call returns 0, Has reports false).
	"emu_ppu_trace_enable", "emu_ppu_trace_drain", "emu_ppu_trace_dropped",
	"emu_sgb_active", "emu_sgb_hw", "emu_sgb_icon_en", "emu_sgb_pal_pri", "emu_sgb_menu_palette", "emu_sgb_restore_game_palette", // SGB menu
	"emu_sgb_border_empty",                               // 0.8.7 fix15: empty-border SGB crop
	"emu_set_sgb_border_mode", "emu_get_sgb_border_mode", // fix25 (0.8.7.2): SGB border source (game / original)
	// Cartridge extensions (cart API v1, 0.8.1). Optional: a core
	// without them simply has no extension support (Call returns 0
	// for a missing export, Has reports false).
	"emu_cart_api_version", "emu_cart_builtin", "emu_cart_attach", "emu_cart_input",
	"emu_cart_attach_claimed", "emu_cart_set_map", // GB Memory claim + map (2026-12-18)
}

var requiredFuncs = []string{"emu_name", "emu_extensions", "emu_width", "emu_height", "emu_load_rom", "emu_run_frame", "emu_framebuffer"}

func (p *Plugin) Has(name string) bool { return p.procs[name] != nil }

func (p *Plugin) Call(name string, args ...uintptr) uintptr {
	pr := p.procs[name]
	if pr == nil {
		return 0
	}
	switch name {
	case "emu_load_rom", "emu_reset", "emu_state_load":
		videos.game.Add(1) // the picture does not go on from the last one
	}
	r, _, _ := pr.Call(args...)
	return r
}

func cstr(ptr uintptr) string {
	if ptr == 0 {
		return ""
	}
	var b []byte
	for i := 0; i < 4096; i++ {
		c := *(*byte)(unsafe.Pointer(ptr + uintptr(i)))
		if c == 0 {
			break
		}
		b = append(b, c)
	}
	return string(b)
}

// openPlugin loads one plugin DLL. The same DLL can be opened twice under a different file
// name (a temporary copy) to get a second, independent emulator instance for link play.
func openPlugin(f string) (*Plugin, error) {
	dll, err := syscall.LoadDLL(f)
	if err != nil {
		return nil, err
	}
	p := &Plugin{Path: f, dll: dll, procs: map[string]*syscall.Proc{}}
	for _, n := range pluginFuncs {
		if pr, err := dll.FindProc(n); err == nil {
			p.procs[n] = pr
		}
	}
	ok := p.Has("emu_api_version") && p.Call("emu_api_version") == 1
	for _, n := range requiredFuncs {
		if !p.Has(n) {
			ok = false
		}
	}
	if !ok {
		dll.Release()
		return nil, fmt.Errorf("%s", L("MusashiGBプラグインAPI v1ではありません"))
	}
	p.Name = cstr(p.Call("emu_name"))
	for _, e := range strings.Split(cstr(p.Call("emu_extensions")), ";") {
		e = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(e, ".")))
		if e != "" {
			p.Exts = append(p.Exts, e)
		}
	}
	return p, nil
}

func (p *Plugin) Release() {
	if p.dll != nil {
		p.dll.Release()
		p.dll = nil
	}
}

func loadPlugins(dir string) ([]*Plugin, []string) {
	// Cartridge and dumper extension DLLs (cart_*.dll /
	// dumper_*.dll) are not emulation cores: they are loaded by
	// loadCartExts (cart API v1) and loadDumperPlugins (dumper
	// API v1), so skip them here instead of logging a "not a
	// plugin" error for each one on every startup. The match is
	// case-insensitive (isExtensionDLLName): Windows file names
	// are case-insensitive, so Dumper_Fake.DLL is a dumper
	// plugin too. A refused extension (bad version, missing
	// export, not a DLL at all) is still skipped here — its
	// loader logs the reason — so a stray DLL never breaks the
	// host (robustness, 0.8.3). muppi.dll is a tool:
	// loadMuppiTool loads it.
	skip := func(name string) bool {
		return isExtensionDLLName(name) || isMuppiDLLName(name)
	}
	return loadPluginDLLsSkip(dir, "", skip, openPlugin)
}

func pluginFor(plugins []*Plugin, ext string) *Plugin {
	ext = strings.ToLower(strings.TrimPrefix(ext, "."))
	for _, p := range plugins {
		for _, e := range p.Exts {
			if e == ext {
				return p
			}
		}
	}
	return nil
}
