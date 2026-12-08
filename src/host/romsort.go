// Pure helpers for the ROM sidebar (0.8.7 fix33).
//
// This file has no build tag on purpose: the helpers are pure Go
// (no Win32 calls), so they are unit-tested on Linux as well as
// built for Windows. The Win32 sidebar code lives in romsidebar.go.

package main

import "strings"

// romSortGroup orders a rune for the sidebar sort: digits first,
// then letters, then everything else (Japanese kana/kanji, symbols,
// ...). Inside the "everything else" group, rune order puts
// hiragana before katakana before kanji (UTF-8 order matches
// code-point order), which is the order リコ asked for.
func romSortGroup(r rune) int {
	switch {
	case r >= '0' && r <= '9':
		return 0
	case (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z'):
		return 1
	default:
		return 2
	}
}

// romSortLess reports whether ROM label a sorts before label b:
// ROMs starting with a digit first, then ROMs starting with a
// letter (case-insensitive), then ROMs starting with anything else
// (Japanese, ...). Inside one class the comparison is plain
// case-insensitive rune order, so hiragana sorts before katakana
// before kanji (UTF-8 order matches code-point order).
func romSortLess(a, b string) bool {
	ar := []rune(strings.ToLower(a))
	br := []rune(strings.ToLower(b))
	ga, gb := 2, 2
	if len(ar) > 0 {
		ga = romSortGroup(ar[0])
	}
	if len(br) > 0 {
		gb = romSortGroup(br[0])
	}
	if ga != gb {
		return ga < gb
	}
	for i := 0; i < len(ar) && i < len(br); i++ {
		if ar[i] != br[i] {
			return ar[i] < br[i]
		}
	}
	return len(ar) < len(br)
}

// romSidePageCount returns how many pages total items need at size
// items per page. At least 1 page, even with no items (the pager
// then shows "1 / 1" with both arrows disabled).
func romSidePageCount(total, size int) int {
	if size < 1 {
		size = 1
	}
	if total <= 0 {
		return 1
	}
	return (total + size - 1) / size
}

// romSidebarDeferRebuild reports whether a sidebar list rebuild
// (re-scan and re-sort) must be deferred: only while a game is
// running. With no game loaded, or while paused, rebuilding is safe.
func romSidebarDeferRebuild(coreLoaded, paused bool) bool {
	return coreLoaded && !paused
}

// romSidePageRange returns the [start, end) slice of the full list
// shown on the given page (page is 0-based, clamped into range).
func romSidePageRange(page, size, total int) (start, end int) {
	pages := romSidePageCount(total, size)
	if page < 0 {
		page = 0
	}
	if page >= pages {
		page = pages - 1
	}
	start = page * size
	end = start + size
	if end > total {
		end = total
	}
	if start > end {
		start = end
	}
	return start, end
}
