package main

import "testing"

// dumpLayoutInvariants checks the guarantees dumpCalcWindowLayout
// promises: every control fits its text, the combo fits its longest
// item (capped at 320), the status line is two lines tall with the
// bar, log label, log and buttons chained below it, the button row
// fits with a scaled 4 px gap and a scaled 12 px right margin, and
// the content controls span to the scaled 12 px from the right edge.
func dumpLayoutInvariants(t *testing.T, dpi, fontH int, lay dumpWinLayout, labelTextW int, btnTextW [5]int, refreshTextW, comboTextW int) {
	t.Helper()
	sc := func(v int) int { return (v*dpi + 48) / 96 }
	margin, gap := sc(12), sc(4)
	if lay.Label.W < labelTextW+sc(8) {
		t.Errorf("label width %d < text %d + %d", lay.Label.W, labelTextW, sc(8))
	}
	if lay.Refresh.W < refreshTextW+sc(20) {
		t.Errorf("refresh width %d < text %d + %d", lay.Refresh.W, refreshTextW, sc(20))
	}
	comboMin := sc(170)
	if w := comboTextW + sc(28); w > comboMin {
		comboMin = w
	}
	if comboMin > sc(320) {
		comboMin = sc(320)
	}
	if lay.Combo.W != comboMin {
		t.Errorf("combo width %d != %d (longest item %d + %d, cap %d)", lay.Combo.W, comboMin, comboTextW, sc(28), sc(320))
	}
	statusH := sc(34)
	if h := 2*fontH + sc(4); h > statusH {
		statusH = h
	}
	if lay.Status.H != statusH {
		t.Errorf("status height %d != %d (two lines)", lay.Status.H, statusH)
	}
	if lay.Bar.Y != lay.Status.Y+lay.Status.H+sc(4) {
		t.Errorf("bar y %d != status bottom %d + %d", lay.Bar.Y, lay.Status.Y+lay.Status.H, sc(4))
	}
	if lay.LogLabel.Y != lay.Bar.Y+sc(22)+sc(6) {
		t.Errorf("log label y %d != bar bottom %d + %d", lay.LogLabel.Y, lay.Bar.Y+sc(22), sc(6))
	}
	if lay.Log.Y != lay.LogLabel.Y+sc(16)+sc(2) {
		t.Errorf("log y %d != log label bottom %d + %d", lay.Log.Y, lay.LogLabel.Y+sc(16), sc(2))
	}
	if lay.Buttons[0].Y != lay.Log.Y+sc(66)+sc(12) {
		t.Errorf("button y %d != log bottom %d + %d", lay.Buttons[0].Y, lay.Log.Y+sc(66), sc(12))
	}
	for i := 0; i < 5; i++ {
		b := lay.Buttons[i]
		if b.W < btnTextW[i]+sc(20) {
			t.Errorf("button %d width %d < text %d + %d", i, b.W, btnTextW[i], sc(20))
		}
		if i > 0 {
			prev := lay.Buttons[i-1]
			if b.X != prev.X+prev.W+gap {
				t.Errorf("button %d x %d != prev right %d + %d", i, b.X, prev.X+prev.W, gap)
			}
		}
	}
	last := lay.Buttons[4]
	if last.X+last.W+margin > lay.ClientW {
		t.Errorf("button row right %d + %d > client width %d", last.X+last.W, margin, lay.ClientW)
	}
	if lay.Refresh.X+lay.Refresh.W+margin > lay.ClientW {
		t.Errorf("top row right %d + %d > client width %d", lay.Refresh.X+lay.Refresh.W, margin, lay.ClientW)
	}
	for name, r := range map[string]dumpWinRect{
		"status": lay.Status, "bar": lay.Bar, "logLabel": lay.LogLabel, "log": lay.Log,
	} {
		if r.X+r.W+margin != lay.ClientW {
			t.Errorf("%s right %d + %d != client width %d", name, r.X+r.W, margin, lay.ClientW)
		}
	}
	if lay.ClientH < lay.Buttons[0].Y+lay.Buttons[0].H+sc(10) {
		t.Errorf("client height %d < buttons bottom + %d", lay.ClientH, sc(10))
	}
}

func TestDumpCalcWindowLayoutDesign(t *testing.T) {
	// 96 DPI, zero text widths: the 416x242 design (pre-0.8.5
	// 416x228 plus 14 px for the status line's second row).
	lay := dumpCalcWindowLayout(96, 0, 0, [5]int{}, 0, 0)
	if lay.ClientW != 416 || lay.ClientH != 242 {
		t.Fatalf("client %dx%d, want 416x242", lay.ClientW, lay.ClientH)
	}
	want := [5]dumpWinRect{
		{12, 206, 78, 26}, {94, 206, 86, 26}, {184, 206, 72, 26},
		{260, 206, 62, 26}, {326, 206, 78, 26},
	}
	for i, w := range want {
		if lay.Buttons[i] != w {
			t.Errorf("button %d = %+v, want %+v", i, lay.Buttons[i], w)
		}
	}
	if lay.Label != (dumpWinRect{12, 14, 70, 20}) {
		t.Errorf("label = %+v, want {12 14 70 20}", lay.Label)
	}
	if lay.Combo != (dumpWinRect{86, 12, 170, 200}) {
		t.Errorf("combo = %+v, want {86 12 170 200}", lay.Combo)
	}
	if lay.Refresh != (dumpWinRect{264, 11, 64, 24}) {
		t.Errorf("refresh = %+v, want {264 11 64 24}", lay.Refresh)
	}
	if lay.Status != (dumpWinRect{12, 44, 392, 34}) {
		t.Errorf("status = %+v, want {12 44 392 34}", lay.Status)
	}
	if lay.Bar != (dumpWinRect{12, 82, 392, 22}) {
		t.Errorf("bar = %+v, want {12 82 392 22}", lay.Bar)
	}
	if lay.LogLabel != (dumpWinRect{12, 110, 392, 16}) {
		t.Errorf("log label = %+v, want {12 110 392 16}", lay.LogLabel)
	}
	if lay.Log != (dumpWinRect{12, 128, 392, 66}) {
		t.Errorf("log = %+v, want {12 128 392 66}", lay.Log)
	}
	dumpLayoutInvariants(t, 96, 0, lay, 0, [5]int{}, 0, 0)
}

func TestDumpCalcWindowLayoutWideFont(t *testing.T) {
	// Japanese strings measured with a wide UI font (roughly the
	// widths that clipped on Rico's machine: "COM ポート:" ~95 px,
	// "セーブ書き戻し" ~110 px, other buttons ~85-95 px; the combo's
	// longest item "COM3 — USB-SERIAL CH340" ~200 px).
	btns := [5]int{85, 95, 110, 70, 55}
	for _, dpi := range []int{96, 120, 144, 192} {
		lay := dumpCalcWindowLayout(dpi, 15*dpi/96, 95*dpi/96, btns, 50*dpi/96, 200*dpi/96)
		dumpLayoutInvariants(t, dpi, 15*dpi/96, lay, 95*dpi/96, btns, 50*dpi/96, 200*dpi/96)
		if lay.ClientW <= 416 && dpi == 96 {
			t.Errorf("dpi 96 wide font: client width %d should exceed 416", lay.ClientW)
		}
	}
}

func TestDumpCalcWindowLayoutEnglish(t *testing.T) {
	// English strings (i18n.go): "COM port:", "Dump ROM",
	// "Dump save", "Restore save", "Cancel", "Close", "Refresh".
	// "Restore save" is the longest button text; the combo's longest
	// item "COM3 — USB-SERIAL CH340" is ~150 px.
	btns := [5]int{70, 75, 95, 55, 45}
	for _, dpi := range []int{96, 120, 144, 192} {
		lay := dumpCalcWindowLayout(dpi, 15*dpi/96, 60*dpi/96, btns, 55*dpi/96, 150*dpi/96)
		dumpLayoutInvariants(t, dpi, 15*dpi/96, lay, 60*dpi/96, btns, 55*dpi/96, 150*dpi/96)
	}
}

func TestDumpCalcWindowLayoutCombo(t *testing.T) {
	// Combo width: longest item + 28 (drop-down arrow), design
	// minimum 170, cap 320 (all 96 DPI).
	if lay := dumpCalcWindowLayout(96, 0, 0, [5]int{}, 0, 0); lay.Combo.W != 170 {
		t.Errorf("no ports: combo width %d, want 170", lay.Combo.W)
	}
	if lay := dumpCalcWindowLayout(96, 0, 0, [5]int{}, 0, 200); lay.Combo.W != 228 {
		t.Errorf("200 px item: combo width %d, want 228", lay.Combo.W)
	}
	if lay := dumpCalcWindowLayout(96, 0, 0, [5]int{}, 0, 1000); lay.Combo.W != 320 {
		t.Errorf("1000 px item: combo width %d, want 320 (cap)", lay.Combo.W)
	}
	// The cap scales with DPI (150% -> 480).
	if lay := dumpCalcWindowLayout(144, 0, 0, [5]int{}, 0, 1000); lay.Combo.W != 480 {
		t.Errorf("144 DPI 1000 px item: combo width %d, want 480 (cap)", lay.Combo.W)
	}
}

func TestDumpCalcWindowLayoutDPI(t *testing.T) {
	// Pure scaling: at 144 DPI (150%) every design value is 1.5x.
	// Client height is 242 at 96 DPI (status line's second row).
	lay := dumpCalcWindowLayout(144, 0, 0, [5]int{}, 0, 0)
	if lay.ClientW != 624 || lay.ClientH != 363 {
		t.Errorf("144 DPI client %dx%d, want 624x363", lay.ClientW, lay.ClientH)
	}
	if lay.Buttons[0] != (dumpWinRect{18, 309, 117, 39}) {
		t.Errorf("144 DPI button 0 = %+v, want {18 309 117 39}", lay.Buttons[0])
	}
	if lay.Label.W != 105 || lay.Combo.W != 255 {
		t.Errorf("144 DPI label %d combo %d, want 105/255", lay.Label.W, lay.Combo.W)
	}
	// A tall font grows the buttons, the status line (two lines)
	// and the client height. fontH 30: buttons 42, status 64,
	// buttons y 236, client 288.
	tall := dumpCalcWindowLayout(96, 30, 0, [5]int{}, 0, 0)
	if tall.Buttons[0].H != 42 || tall.ClientH != 236+42+10 {
		t.Errorf("tall font buttons h %d client h %d, want 42/288", tall.Buttons[0].H, tall.ClientH)
	}
	if tall.Status.H != 64 {
		t.Errorf("tall font status h %d, want 64", tall.Status.H)
	}
}
