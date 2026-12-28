package main

import "testing"

func TestStartupMeterCells(t *testing.T) {
	for _, c := range []struct{ done, total, cells, full int }{
		{0, 4, 4, 0}, {3, 4, 4, 3}, {4, 4, 4, 4},
		{9, 4, 4, 4}, {-1, 4, 4, 0}, {0, 0, 1, 0},
		{16, 16, 16, 16}, {0, 40, 16, 0}, {39, 40, 16, 15}, {40, 40, 16, 16},
	} {
		if cells, full := startupMeterCells(c.done, c.total); cells != c.cells || full != c.full {
			t.Errorf("%d/%d: got %d cells %d full, want %d %d", c.done, c.total, cells, full, c.cells, c.full)
		}
	}
}

func TestStartupMeterKind(t *testing.T) {
	for f, want := range map[string]string{
		"gb.dll": "エミュレーションプラグイン", "plugins/CART_X.DLL": "カートリッジ拡張",
		"dumper_a.dll": "吸い出しプラグイン", "filter_a.dll": "フィルタープラグイン",
		"tool_a.dll": "仲間のプラグイン", "muppi.dll": "ムッピー",
	} {
		if got := startupMeterKind(f); got != want {
			t.Errorf("%s: %s, want %s", f, got, want)
		}
	}
}
