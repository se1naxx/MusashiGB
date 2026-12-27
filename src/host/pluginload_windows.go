//go:build windows

package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"syscall"
)

// Shared plugin DLL loading (dedup trial 2026-12-21). The cart,
// dumper and filter loaders each repeated the same three blocks:
// scan plugins/<prefix>*.dll and collect per-file errors, refuse
// network imports before loading, and find the three exported
// functions. What differs per plugin kind — API version wording,
// info/api table checks, the struct built — stays in each loader.
// Error strings are unchanged from the per-kind copies.

// loadPluginDLLs loads every plugins/<prefix>*.dll with load,
// collecting "name: reason" lines for the skipped ones. A skipped
// DLL never stops the host.
func loadPluginDLLs[T any](dir, prefix string, load func(string) (*T, error)) ([]*T, []string) {
	return loadPluginDLLsSkip(dir, prefix, nil, load)
}

// loadPluginDLLsSkip is loadPluginDLLs with a file-name skip
// predicate (the core scan skips extension/tool DLLs, which their
// own loaders handle).
func loadPluginDLLsSkip[T any](dir, prefix string, skip func(string) bool, load func(string) (*T, error)) ([]*T, []string) {
	// dllFilesInDir, not filepath.Glob: Go's Glob is case-sensitive
	// even on Windows, so Glob("cart_*.dll") misses CART_X.dll (0.8.5).
	files := dllFilesInDir(dir, prefix)
	var out []*T
	var errs []string
	for _, f := range files {
		if skip != nil && skip(filepath.Base(f)) {
			continue
		}
		startupMeterStep(f)
		p, err := load(f)
		if err != nil {
			errs = append(errs, filepath.Base(f)+": "+err.Error())
			continue
		}
		out = append(out, p)
	}
	return out, errs
}

// openPluginDLL refuses network imports, loads the DLL and finds
// the named exports, in that order. On any failure the DLL is
// released and the error is the one the per-kind loaders returned
// ("uses network DLL %s", the LoadDLL error, or "no <name>").
// A file debug/pe cannot read is left to the normal load path,
// which reports it (pluginimport.go).
func openPluginDLL(path string, names ...string) (*syscall.DLL, []*syscall.Proc, error) {
	if lib, err := dllNetworkImport(path); err == nil && lib != "" {
		return nil, nil, fmt.Errorf("uses network DLL %s", lib)
	}
	dll, err := syscall.LoadDLL(path)
	if err != nil {
		return nil, nil, err
	}
	procs := make([]*syscall.Proc, len(names))
	for i, name := range names {
		proc, err := dll.FindProc(name)
		if err != nil {
			dll.Release()
			return nil, nil, fmt.Errorf("no %s", name)
		}
		procs[i] = proc
	}
	return dll, procs, nil
}

// pluginFail releases the DLL and returns the formatted error, the
// fail closure each loader defined for its own return type.
func pluginFail[T any](dll *syscall.DLL, format string, args ...interface{}) (*T, error) {
	dll.Release()
	return nil, fmt.Errorf(format, args...)
}

// pluginDispName is the display name a plugin reported, or its
// file name without the extension when it reported none.
func pluginDispName(disp, fileName string) string {
	if disp == "" {
		return strings.TrimSuffix(fileName, filepath.Ext(fileName))
	}
	return disp
}
