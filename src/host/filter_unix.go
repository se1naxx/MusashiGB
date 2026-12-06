//go:build !windows

package main

// Non-Windows stub: filter plugins are Windows DLLs.
func loadFilterPlugins(dir string) ([]*filterPlugin, []string) {
	return nil, nil
}
