//go:build !windows

package main

// loadCartExts is a stub on non-Windows hosts: cartridge extension
// DLLs are Windows-only, so there are no extensions to load. The pure
// registry/attach logic (cart.go) and the tilt conversion (tilt.go) are
// still exercised by tests on any OS.
func loadCartExts(dir string) ([]*cartExt, []string) {
	return nil, nil
}
