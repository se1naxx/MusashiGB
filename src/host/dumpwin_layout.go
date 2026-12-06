// Dump window layout (0.8.5).
//
// The dump window's controls used to have fixed pixel sizes (client
// 416x228, label 70, buttons 78/86/72/62/78). On Rico's machine the UI
// font is wider than the design-time font, so the "COM port:" label
// lost its tail and four of the five buttons lost their first/last
// characters. Widening the fixed values once is not enough: the same
// clipping returns on a machine with a wider font or a larger display
// scale (125%/150%).
//
// The layout is therefore computed from two inputs:
//
//   - the display DPI (the process is system-DPI-aware, see
//     main.go SetProcessDPIAware, so coordinates are physical pixels
//     at the system DPI; design values are for 96 DPI and are scaled
//     by dpi/96), and
//   - the measured text widths of the label and the buttons
//     (GetTextExtentPoint32W with the very font the controls render
//     in, see dumpwin.go dumpMeasureDumpTexts), each control getting
//     its measured width plus a horizontal margin.
//
// This file holds only the arithmetic, with no build tag, so it is
// testable on Linux (dumpwin_layout_test.go). dumpwin.go (windows)
// supplies the real DPI and the real measurements.

package main

// dumpWinRect is one control's rectangle in client coordinates.
type dumpWinRect struct{ X, Y, W, H int }

// dumpWinLayout is the dump window's control layout. Buttons are in
// display order: ROM dump, save dump, save restore, Cancel, Close.
type dumpWinLayout struct {
	ClientW, ClientH int
	Label            dumpWinRect
	Combo            dumpWinRect
	Refresh          dumpWinRect
	Status           dumpWinRect
	Bar              dumpWinRect
	LogLabel         dumpWinRect
	Log              dumpWinRect
	Buttons          [5]dumpWinRect
}

// dumpBtnDesignW is the 96-DPI design width of each button.
var dumpBtnDesignW = [5]int{78, 86, 72, 62, 78}

// dumpCalcWindowLayout computes the dump window layout.
//
// dpi is the display DPI (96 = 100%). fontH is the text height of
// the window font (GetTextMetricsW TmHeight). labelTextW is the
// measured width of the "COM port:" label, btnTextW the measured
// widths of the five buttons, refreshTextW the measured width of the
// Refresh button, comboTextW the measured width of the combo box's
// longest item ("COM3 — USB-SERIAL CH340", dumpDisplay). All widths
// are in physical pixels, measured with the window font at the same
// DPI.
//
// Invariants the caller can rely on (paddings, gaps and margins are
// 96-DPI design values, scaled by dpi/96 like everything else):
//   - every button is at least its text width + 20,
//   - the label is at least its text width + 8,
//   - the Refresh button is at least its text width + 20,
//   - the combo is at least its longest item's text width + 28
//     (room for the drop-down arrow), capped at 320,
//   - the status line is two lines tall (a long message wraps
//     instead of clipping its second line),
//   - the button row fits with a 4 px gap and a 12 px right margin,
//   - the content controls (status, bar, log) span to 12 px from the
//     right edge,
//   - at 96 DPI with zero text widths the layout is the 416x242
//     design (the pre-0.8.5 416x228 plus 14 px for the status
//     line's second row), so nothing moves for the common case.
func dumpCalcWindowLayout(dpi, fontH, labelTextW int, btnTextW [5]int, refreshTextW, comboTextW int) dumpWinLayout {
	if dpi <= 0 {
		dpi = 96
	}
	// Scale a 96-DPI design value to the current DPI, rounding half up.
	sc := func(v int) int { return (v*dpi + 48) / 96 }
	// Button/label heights grow with the font so the text never
	// touches the control edges vertically either.
	btnH := sc(26)
	if h := fontH + 12; h > btnH {
		btnH = h
	}
	labelH := sc(20)
	if h := fontH + 4; h > labelH {
		labelH = h
	}
	refreshH := sc(24)
	if h := fontH + 10; h > refreshH {
		refreshH = h
	}

	// Margins and gaps are design values too, so they scale with the
	// DPI; the paddings added to measured text widths scale as well
	// (the measured widths themselves are already DPI-correct,
	// because the font is created at the current DPI).
	const (
		margin   = 12 // scaled below
		gap      = 4
		comboGap = 8
	)
	m := sc(margin)
	g := sc(gap)
	cg := sc(comboGap)
	labelPad := sc(8)
	btnPad := sc(20)
	var lay dumpWinLayout

	// Top row: label + combo + Refresh.
	labelW := sc(70)
	if w := labelTextW + labelPad; w > labelW {
		labelW = w
	}
	lay.Label = dumpWinRect{X: m, Y: sc(14), W: labelW, H: labelH}
	comboX := m + labelW + g
	// The combo is wide enough for its longest item plus room for
	// the drop-down arrow, capped so a very long friendly name
	// cannot blow the window up. The COM number is first in the
	// display text (dumpDisplay), so even a capped combo keeps the
	// number visible.
	comboW := sc(170)
	if w := comboTextW + sc(28); w > comboW {
		comboW = w
	}
	if comboW > sc(320) {
		comboW = sc(320)
	}
	lay.Combo = dumpWinRect{X: comboX, Y: sc(12), W: comboW, H: sc(200)}
	refreshX := comboX + lay.Combo.W + cg
	refreshW := sc(64)
	if w := refreshTextW + btnPad; w > refreshW {
		refreshW = w
	}
	lay.Refresh = dumpWinRect{X: refreshX, Y: sc(11), W: refreshW, H: refreshH}
	topRight := refreshX + refreshW

	// The status line is two lines tall: a long message wraps onto
	// a second line instead of clipping. Everything below shifts
	// down by the same amount, so the chain is computed from the
	// status height rather than fixed y values (the old design had
	// status 44/20, bar 68, log label 96, log 114, buttons 192).
	statusH := sc(34)
	if h := 2*fontH + sc(4); h > statusH {
		statusH = h
	}
	statusY := sc(44)
	barY := statusY + statusH + sc(4)
	logLabelY := barY + sc(22) + sc(6)
	logY := logLabelY + sc(16) + sc(2)
	btnY := logY + sc(66) + sc(12)

	// Button row: widths from the larger of the design width and the
	// measured text width + padding, laid out left to right.
	x := m
	for i := 0; i < 5; i++ {
		w := sc(dumpBtnDesignW[i])
		if mw := btnTextW[i] + btnPad; mw > w {
			w = mw
		}
		lay.Buttons[i] = dumpWinRect{X: x, Y: btnY, W: w, H: btnH}
		x += w + g
	}
	btnRight := x - g

	// Client size covers the wider of the top row and the button row,
	// plus the right margin. The bottom margin is 10 px at 96 DPI.
	lay.ClientW = topRight
	if btnRight > lay.ClientW {
		lay.ClientW = btnRight
	}
	lay.ClientW += m
	lay.ClientH = btnY + btnH + sc(10)

	// Content controls span the full width minus the side margins.
	contentW := lay.ClientW - 2*m
	lay.Status = dumpWinRect{X: m, Y: statusY, W: contentW, H: statusH}
	lay.Bar = dumpWinRect{X: m, Y: barY, W: contentW, H: sc(22)}
	lay.LogLabel = dumpWinRect{X: m, Y: logLabelY, W: contentW, H: sc(16)}
	lay.Log = dumpWinRect{X: m, Y: logY, W: contentW, H: sc(66)}
	return lay
}
