// Cartridge extensions (cart API v1, 0.8.1).
//
// The host loads plugins/cart_*.dll at startup and hands a matching
// extension's function table to the core (emu_cart_attach) before
// emu_load_rom. The core never loads DLLs itself. Built-in cartridge
// types always win: the host asks emu_cart_builtin first and only
// attaches an extension for a type the core does not handle.
//
// This file is the platform-independent part (registry, version and
// attach decisions) so it is exercised on any OS; the actual DLL
// loading is in cart_windows.go (Windows) and cart_unix.go (stub).

package main

import (
	"encoding/binary"
	"fmt"
)

// emuCartAPIVersion is the cart API version this host speaks
// (sdk/emu_cart.h EMU_CART_API_VERSION). An extension whose
// cart_api_version() differs is not loaded.
const emuCartAPIVersion = 1

// emuCartInputTilt is the input kind for tilt (sdk/emu_cart.h
// EMU_CART_INPUT_TILT). x and y are milli-g, 0 = level.
const emuCartInputTilt = 1

// cartCore is the minimal core interface the extension host needs.
// *Plugin implements it; tests use a fake.
type cartCore interface {
	Has(name string) bool
	Call(name string, args ...uintptr) uintptr
}

// cartExt is one loaded cartridge extension DLL.
type cartExt struct {
	name    string // file base name, e.g. "cart_mbc7.dll"
	path    string
	version uint32                   // cart_api_version()
	api     uintptr                  // pointer to the EmuCartApi table (cart_api())
	handles func(cartType byte) bool // cart_handles(type)
}

// cartExtFor returns the first extension (in load order, i.e. file
// name order) that handles a cartridge type, or nil.
func cartExtFor(exts []*cartExt, cartType byte) *cartExt {
	for _, e := range exts {
		if e != nil && e.handles != nil && e.handles(cartType) {
			return e
		}
	}
	return nil
}

// cartTypeOf reads the cartridge type (header $0147) from ROM data.
// For an MMM01 multi-game cart the header at the start is the first
// game's (MBC1-looking); the cartridge's own header is the menu's, in
// the last 32 KB (Pan Docs). When that header is an MMM01 header with
// the Nintendo logo and a correct checksum, its type is returned, so
// the cart_mmm01 extension is attached (the core makes the same choice
// in cartInit). Same test as gbROMSizeForDump.
func cartTypeOf(data []byte) (byte, bool) {
	if len(data) <= 0x147 {
		return 0, false
	}
	if t, ok := mmm01MenuType(data); ok {
		return t, true
	}
	return data[0x147], true
}

// mmm01MenuType returns the menu header's cartridge type ($0B-$0D)
// when the last 32 KB holds a valid MMM01 header.
func mmm01MenuType(data []byte) (byte, bool) {
	const menuSize = 32 * 1024
	if len(data) < menuSize+0x150 {
		return 0, false
	}
	menu := len(data) - menuSize
	t := data[menu+0x147]
	if t < 0x0B || t > 0x0D {
		return 0, false
	}
	for i, b := range gbNintendoLogo {
		if data[menu+0x104+i] != b {
			return 0, false
		}
	}
	if gbHeaderChecksum(data[menu:]) != data[menu+0x14D] {
		return 0, false
	}
	return t, true
}

// cartAttach attaches an extension's table to a core. It returns false
// (and attaches nothing) when the core predates the cart API, when the
// core's API version differs from the extension's, or when the core
// refuses the table. The reason string is for the log.
func cartAttach(core cartCore, ext *cartExt) (bool, string) {
	if core == nil || ext == nil {
		return false, "no extension"
	}
	if !core.Has("emu_cart_attach") {
		return false, "core has no cart API"
	}
	if core.Has("emu_cart_api_version") {
		if v := uint32(core.Call("emu_cart_api_version")); v != ext.version {
			return false, "version mismatch"
		}
	}
	if core.Call("emu_cart_attach", ext.api) == 0 {
		return false, "core refused the table"
	}
	return true, ""
}

// cartDetach removes any attached table from a core (NULL detaches).
func cartDetach(core cartCore) {
	if core == nil || !core.Has("emu_cart_attach") {
		return
	}
	core.Call("emu_cart_attach", 0)
}

// attachCartExtForROM attaches the extension for a ROM's cartridge type
// to a core, before emu_load_rom. exts is the loaded extension registry
// (in load order). It returns the attached extension and a log note
// ("" when there is nothing worth logging).
//
// It is called on EVERY ROM open, and it ALWAYS settles the attachment:
// either the handling extension is attached, or emu_cart_attach(NULL)
// detaches any previously attached one. This matters because the core
// applies an attached extension to EVERY non-built-in type: leaving the
// MBC7 DLL attached while opening a Pocket Camera ROM (0xFC) would make
// the camera run as MBC7. Detaching here (not only in closeROM) makes
// the invariant hold even if a future load path skips closeROM.
// (Claude's caution 1, 2026-12-05: attach a DLL only for a ROM of a
// type it handles; on every open, find the handling DLL, attach it if
// there is one, detach otherwise. Never leave one attached.)
func attachCartExtForROM(core cartCore, exts []*cartExt, data []byte) (*cartExt, string) {
	if core == nil {
		return nil, ""
	}
	t, ok := cartTypeOf(data)
	if !ok {
		cartDetach(core) // no header type to match: leave nothing attached
		return nil, ""
	}
	if core.Has("emu_cart_builtin") && core.Call("emu_cart_builtin", uintptr(t)) != 0 {
		cartDetach(core) // built-in wins: leave nothing attached
		return nil, ""
	}
	ext := cartExtFor(exts, t)
	if ext == nil {
		cartDetach(core) // no extension handles this type: leave nothing attached
		return nil, ""
	}
	if ok, why := cartAttach(core, ext); !ok {
		cartDetach(core) // refused: leave nothing attached
		return nil, fmt.Sprintf("cart: %s not attached for type $%02X (%s)", ext.name, t, why)
	}
	return ext, fmt.Sprintf("cart: %s attached for type $%02X", ext.name, t)
}

// ------------------------------------------------------------------ states

// cartMBCExternal is the core's mapper id for an extension cartridge
// (gb.c MBC_EXT, g.mbc == 7). A state whose g.mbc is this value was
// saved while an extension was attached.
const cartMBCExternal = 7

// stateMBCOffset is the byte offset of g.mbc in a state file. A state
// file is the raw GB struct (274904 bytes; emu_state_save memcpy's the
// whole struct), and offsetof(GB, mbc) in src/core/gb.c is 141920
// (verified with a C probe, 2026-12-05). The offset is stable as long
// as no field is added before mbc in the struct — new core fields are
// carved from reserved[], at the end — but re-verify it if gb.c's GB
// struct layout changes.
const stateMBCOffset = 141920

// stateMagic is the state file magic ("TGBS", gb.c STATE_MAGIC), the
// first 4 bytes of a state file.
const stateMagic = 0x53424754

// oldStateSizes are the save-state sizes of older formats that the
// core converts on load (see convertOldState in src/core/gb.c):
// 274840 = v0.8.8, 274888 = 0.8.9a candidate. g.mbc sits before the
// APU channel array, so its offset is the same in all three layouts.
var oldStateSizes = map[int]bool{274840: true, 274888: true}

func isOldStateSize(n int) bool { return oldStateSizes[n] }

// stateMBC reads the cartridge mapper id (g.mbc) stored in a state
// file. size is the core's current state size (emu_state_size); the
// buffer must be that long, or a known older format the core converts,
// and start with the state magic, so a garbage file is never mistaken
// for an extension state. It returns false when the buffer is not a
// plausible state.
func stateMBC(b []byte, size uintptr) (int, bool) {
	if size == 0 || (len(b) != int(size) && !isOldStateSize(len(b))) {
		return 0, false
	}
	if len(b) < stateMBCOffset+4 {
		return 0, false
	}
	if binary.LittleEndian.Uint32(b[0:4]) != stateMagic {
		return 0, false
	}
	return int(int32(binary.LittleEndian.Uint32(b[stateMBCOffset:]))), true
}
