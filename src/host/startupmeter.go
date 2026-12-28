package main

import (
	"path/filepath"
	"strings"
	"time"
)

// Startup meter (Riko's idea, 2026-12-26). Every plugin DLL is loaded
// before the main window exists. The first load of a new DLL can take
// 2 to 4 seconds each (measured from her logs), and until now nothing at
// all was on screen meanwhile. This file is the part without windows;
// startupmeter_windows.go draws it.

const (
	// a start quicker than this shows no meter: it would only flicker
	startupMeterDelay = 300 * time.Millisecond
	// one file taking longer than this gets the "please wait" line
	startupMeterSlow = 1500 * time.Millisecond
	// more files than this are drawn as one bar instead of cells
	startupMeterMaxCells = 16
)

// startupMeterKind says what a plugin file is, from its name only: the
// file has not been opened yet. The text is an L() key.
func startupMeterKind(file string) string {
	n := strings.ToLower(filepath.Base(file))
	switch {
	case strings.HasPrefix(n, "cart_"):
		return "カートリッジ拡張"
	case strings.HasPrefix(n, "dumper_"):
		return "吸い出しプラグイン"
	case strings.HasPrefix(n, "filter_"):
		return "フィルタープラグイン"
	case strings.HasPrefix(n, "tool_"):
		return "仲間のプラグイン"
	case strings.HasPrefix(n, "muppi"):
		return "ムッピー"
	}
	return "エミュレーションプラグイン"
}

// startupMeterCells returns how many cells the meter has and how many are
// full, for `done` finished files out of `total`. The cell after the full
// ones is the one being read.
func startupMeterCells(done, total int) (cells, full int) {
	if total < 1 {
		total = 1
	}
	if done < 0 {
		done = 0
	}
	if done > total {
		done = total
	}
	if total <= startupMeterMaxCells {
		return total, done
	}
	return startupMeterMaxCells, done * startupMeterMaxCells / total
}
