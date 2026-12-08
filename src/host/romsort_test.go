package main

import (
	"sort"
	"testing"
)

// fix33: sidebar sort — digits, then letters (case-insensitive),
// then Japanese (hiragana, katakana, kanji).
func TestRomSortLess(t *testing.T) {
	// Full order check on the example names from the task.
	names := []string{"漢字.gb", "アtest.gb", "ZTest.gb", "あtest.gb", "ATest.gb", "1test.gb"}
	want := []string{"1test.gb", "ATest.gb", "ZTest.gb", "あtest.gb", "アtest.gb", "漢字.gb"}
	sort.Slice(names, func(i, j int) bool { return romSortLess(names[i], names[j]) })
	for i, w := range want {
		if names[i] != w {
			t.Fatalf("sorted[%d] = %q, want %q (full order %q)", i, names[i], w, names)
		}
	}
	cases := []struct{ a, b string }{
		{"1test.gb", "ATest.gb"},  // digit before letter
		{"9.gb", "a.gb"},          // digit before letter
		{"ATest.gb", "ZTest.gb"},  // letter order
		{"apple.gb", "Banana.gb"}, // case-insensitive
		{"Apple.gb", "banana.gb"}, // case-insensitive
		{"あtest.gb", "アtest.gb"},  // hiragana before katakana
		{"アtest.gb", "漢字.gb"},     // katakana before kanji
		{"ZTest.gb", "あtest.gb"},  // letter before Japanese
		{"a.gb", "a2.gb"},         // strict prefix first
		{"a10.gb", "a2.gb"},       // plain order inside the class ('1' < '2')
	}
	for _, c := range cases {
		if !romSortLess(c.a, c.b) {
			t.Errorf("romSortLess(%q, %q) = false, want true", c.a, c.b)
		}
		if romSortLess(c.b, c.a) {
			t.Errorf("romSortLess(%q, %q) = true, want false", c.b, c.a)
		}
	}
}

// fix33: page count and page ranges.
func TestRomSidePageCount(t *testing.T) {
	cases := []struct{ total, size, want int }{
		{0, 20, 1}, // no ROMs: one empty page
		{1, 20, 1},
		{16, 20, 1}, // リコ's 16 ROMs fit on one page
		{20, 20, 1},
		{21, 20, 2},
		{40, 20, 2},
		{1500, 20, 75}, // 1500 dummy ROMs at 20 per page
		{1500, 25, 60},
		{5, 0, 5}, // size 0 clamps to 1
	}
	for _, c := range cases {
		if got := romSidePageCount(c.total, c.size); got != c.want {
			t.Errorf("romSidePageCount(%d, %d) = %d, want %d", c.total, c.size, got, c.want)
		}
	}
}

// fix33: a rebuild is deferred only while a game runs; with no
// game loaded, or while paused, it runs immediately.
func TestRomSidebarDeferRebuild(t *testing.T) {
	cases := []struct {
		loaded, paused, want bool
	}{
		{false, false, false}, // no game: rebuild now
		{false, true, false},  // no game, paused: rebuild now
		{true, true, false},   // paused game: rebuild now
		{true, false, true},   // running game: defer
	}
	for _, c := range cases {
		if got := romSidebarDeferRebuild(c.loaded, c.paused); got != c.want {
			t.Errorf("romSidebarDeferRebuild(loaded=%v, paused=%v) = %v, want %v",
				c.loaded, c.paused, got, c.want)
		}
	}
}

func TestRomSidePageRange(t *testing.T) {
	cases := []struct {
		page, size, total  int
		wantStart, wantEnd int
	}{
		{0, 20, 16, 0, 16},         // single page, all items
		{0, 20, 1500, 0, 20},       // first page
		{1, 20, 1500, 20, 40},      // second page
		{74, 20, 1500, 1480, 1500}, // last page, partial
		{99, 20, 1500, 1480, 1500}, // page past the end clamps to last
		{-1, 20, 1500, 0, 20},      // negative page clamps to first
		{0, 20, 0, 0, 0},           // no items
	}
	for _, c := range cases {
		s, e := romSidePageRange(c.page, c.size, c.total)
		if s != c.wantStart || e != c.wantEnd {
			t.Errorf("romSidePageRange(%d, %d, %d) = (%d, %d), want (%d, %d)",
				c.page, c.size, c.total, s, e, c.wantStart, c.wantEnd)
		}
	}
}
