//go:build !windows

package main

// loadDumperPlugins is a stub on non-Windows hosts: dumper plugin
// DLLs are Windows-only, so there are no plugins to load. The pure
// registry/version/table logic (dumper_plugin.go) is still exercised
// by tests on any OS.
func loadDumperPlugins(dir string) ([]*dumperPlugin, []string) {
	return nil, nil
}
