//go:build !windows

package main

type toolSys struct{}

// Non-Windows stub: tool plugins are Windows DLLs.
func loadToolPlugins(dir string) ([]*toolPlugin, []string) {
	return nil, nil
}

func toolCloseAll() {}

func toolWake() {}
