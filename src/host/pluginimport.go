// Network-import check for plugin DLLs (0.8.6).
//
// A plugin DLL runs as native code inside MusashiGB, so a DLL that
// talks to the network could do things the user never asked for.
// Before loading any extension DLL (cart_*.dll, dumper_*.dll,
// filter_*.dll), the host reads its import tables and refuses DLLs
// that link a network library (ws2_32, wininet, ...).
// Dumper plugins legitimately use kernel32 (COM ports), so the
// check is network DLLs only — never "no imports at all".
//
// Both tables are read: the normal import directory (data directory
// 1) and the delay-load import directory (13). Only the library
// NAMES are read, so a DLL that imports a network function by
// ordinal (no function name) is still caught.
//
// Note: debug/pe's ImportedLibraries is an unimplemented stub, and
// ImportedSymbols skips ordinal imports and never reads delay-load
// imports — so this reads the descriptors itself (Claude, 0.8.6
// review: a DLL importing ws2_32 only by ordinal, or delay-loading
// it, passed the ImportedSymbols check).
//
// Honest limit: this only sees imports in the tables. A DLL that
// looks functions up at runtime (LoadLibrary / GetProcAddress)
// cannot be caught this way. The real protection stays "only install
// DLLs from trusted authors" (README); this check is auxiliary.
// The check is pure Go (debug/pe, no Windows APIs), so it runs on
// any OS and is tested on Linux.

package main

import (
	"debug/pe"
	"encoding/binary"
	"errors"
	"strings"
)

// pluginNetworkDLLs are the import names that refuse a plugin DLL.
// Compared case-insensitively, with or without the ".dll" suffix.
var pluginNetworkDLLs = []string{
	"ws2_32.dll",
	"wsock32.dll",
	"wininet.dll",
	"winhttp.dll",
	"urlmon.dll",
}

// dllNetworkImport returns the network DLL a plugin file imports,
// or "" when it imports none of them. A parse error (not a PE file,
// unreadable) is returned as err; the caller then lets the normal
// load path report the problem instead of refusing on a guess.
func dllNetworkImport(path string) (string, error) {
	libs, err := dllImportedLibraries(path)
	if err != nil {
		return "", err
	}
	for _, lib := range libs {
		lower := strings.ToLower(lib)
		for _, net := range pluginNetworkDLLs {
			if lower == net || lower == strings.TrimSuffix(net, ".dll") {
				return lib, nil
			}
		}
	}
	return "", nil
}

// dllImportedLibraries lists the library names in a PE file's import
// directory and delay-load import directory.
func dllImportedLibraries(path string) ([]string, error) {
	f, err := pe.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var dirs []pe.DataDirectory
	switch oh := f.OptionalHeader.(type) {
	case *pe.OptionalHeader64:
		dirs = oh.DataDirectory[:oh.NumberOfRvaAndSizes]
	case *pe.OptionalHeader32:
		dirs = oh.DataDirectory[:oh.NumberOfRvaAndSizes]
	default:
		return nil, errors.New("no optional header")
	}
	var libs []string
	// Import directory: 20-byte descriptors, Name RVA at +12, ends
	// with an all-zero descriptor.
	if len(dirs) > 1 && dirs[1].VirtualAddress != 0 {
		names, err := peDescriptorNames(f, dirs[1].VirtualAddress, 20, 12)
		if err != nil {
			return nil, err
		}
		libs = append(libs, names...)
	}
	// Delay-load directory: 32-byte descriptors, DllNameRVA at +4.
	if len(dirs) > 13 && dirs[13].VirtualAddress != 0 {
		names, err := peDescriptorNames(f, dirs[13].VirtualAddress, 32, 4)
		if err != nil {
			return nil, err
		}
		libs = append(libs, names...)
	}
	return libs, nil
}

// peDescriptorNames walks a descriptor table at rva (each entry
// size bytes, the library-name RVA at nameOff) until an all-zero
// entry, and returns the names. Bounded so a broken file cannot loop.
func peDescriptorNames(f *pe.File, rva uint32, size, nameOff int) ([]string, error) {
	var out []string
	for i := 0; i < 4096; i++ {
		d, err := peRead(f, rva+uint32(i*size), size)
		if err != nil {
			return nil, err
		}
		zero := true
		for _, b := range d {
			if b != 0 {
				zero = false
				break
			}
		}
		if zero {
			return out, nil
		}
		nameRVA := binary.LittleEndian.Uint32(d[nameOff:])
		name, err := peString(f, nameRVA)
		if err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return nil, errors.New("import table too long")
}

// peRead reads n bytes at an RVA from the section that holds it.
func peRead(f *pe.File, rva uint32, n int) ([]byte, error) {
	for _, s := range f.Sections {
		size := s.VirtualSize
		if s.Size > size {
			size = s.Size
		}
		if rva >= s.VirtualAddress && uint64(rva)+uint64(n) <= uint64(s.VirtualAddress)+uint64(size) {
			data, err := s.Data()
			if err != nil {
				return nil, err
			}
			off := int(rva - s.VirtualAddress)
			out := make([]byte, n)
			if off < len(data) {
				copy(out, data[off:]) // past the raw data the section is zero-filled
			}
			return out, nil
		}
	}
	return nil, errors.New("RVA outside sections")
}

// peString reads a NUL-terminated ASCII name at an RVA (max 256).
func peString(f *pe.File, rva uint32) (string, error) {
	var b []byte
	for i := uint32(0); i < 256; i++ {
		c, err := peRead(f, rva+i, 1)
		if err != nil {
			return "", err
		}
		if c[0] == 0 {
			return string(b), nil
		}
		b = append(b, c[0])
	}
	return "", errors.New("import name too long")
}
