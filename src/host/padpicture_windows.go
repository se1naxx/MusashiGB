//go:build windows

package main

import (
	"fmt"
	"math"
	"syscall"
	"unsafe"
)

// The picture in the input settings dialog: a small handheld with one
// round corner (リコ, 2026-12-26) and a paw. The drawing is our own, with
// no maker's name on it. Brown and white
// buttons reach the game; the grey ones (L, R, X, Y) belong to the SGB.

const (
	padDlgW  = 560
	padPicX  = 12
	padPicY  = 88
	padPicW  = 236
	padPicH  = 372
	padBrown = 0x3A5C96 // BGR
)

type padSpot struct {
	row        int // row of the dialog (padRowBit)
	x, y, w, h int // in the picture
	round      int
}

var padSpots = []padSpot{
	{8, 20, 0, 72, 32, 12}, {9, 144, 0, 72, 32, 12},
	{0, 55, 188, 30, 30, 6}, {1, 55, 248, 30, 30, 6}, {2, 25, 218, 30, 30, 6}, {3, 85, 218, 30, 30, 6},
	{7, 40, 300, 58, 22, 12}, {6, 106, 300, 58, 22, 12},
	{10, 168, 158, 30, 30, 30}, {11, 126, 176, 30, 30, 30}, {4, 180, 204, 36, 36, 36}, {5, 137, 222, 36, 36, 36},
}

var padFont uintptr

// padDlgFont: the window is laid out in pixels, so the font is too.
func padDlgFont() uintptr {
	if padFont == 0 {
		padFont = createFont(-14, FW_NORMAL, SHIFTJIS_CHARSET, 4, 0, "Meiryo UI")
	}
	return padFont
}

// padRowBit: rows 0-7 are the Game Boy functions, 8-11 L, R, X, Y.
func padRowBit(row int) int {
	if row < 8 {
		return bindOrder[row]
	}
	return row
}

func padRowName(row int) string {
	if row < 8 {
		return L(bindNames[bindOrder[row]])
	}
	return [4]string{"L", "R", "X", "Y"}[row-8]
}

func padPictureRect() RECT {
	return RECT{padPicX, padPicY, padPicX + padPicW, padPicY + padPicH}
}

func padPictureChanged() {
	r := padPictureRect()
	pInvalidateRect.Call(app.padWin, uintptr(unsafe.Pointer(&r)), 1)
}

func padPictureHit(x, y int) int {
	for _, s := range padSpots {
		if dx, dy := x-padPicX-s.x, y-padPicY-s.y; dx >= 0 && dy >= 0 && dx < s.w && dy < s.h {
			return s.row
		}
	}
	return -1
}

func padPaint(hwnd uintptr) {
	var ps PAINTSTRUCT
	dc, _, _ := pBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	defer pEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	if dc == 0 {
		return
	}
	font := padDlgFont()
	oldFont, _, _ := pSelectObject.Call(dc, font)
	defer pSelectObject.Call(dc, oldFont)
	pSetBkMode.Call(dc, 1)
	shape := func(x, y, w, h, round, fill, line, width int) {
		br, _, _ := pCreateSolidBrush.Call(uintptr(fill))
		pen, _, _ := pCreatePen.Call(0, uintptr(width), uintptr(line))
		ob, _, _ := pSelectObject.Call(dc, br)
		op, _, _ := pSelectObject.Call(dc, pen)
		x, y = x+padPicX, y+padPicY
		pRoundRect.Call(dc, uintptr(x), uintptr(y), uintptr(x+w), uintptr(y+h), uintptr(round), uintptr(round))
		pSelectObject.Call(dc, ob)
		pSelectObject.Call(dc, op)
		pDeleteObject.Call(br)
		pDeleteObject.Call(pen)
	}
	// body: a polygon, because only the lower right corner is wide.
	body := func(l, t, r, b, small, wide float64, fill, line int) {
		var pts []int32
		for i, c := range [4][3]float64{{r - small, t + small, small}, {r - wide, b - wide, wide}, {l + small, b - small, small}, {l + small, t + small, small}} {
			for k := 0; k <= 16; k++ {
				a := (float64(i-1) + float64(k)/16) * math.Pi / 2
				pts = append(pts, int32(padPicX+c[0]+c[2]*math.Cos(a)+0.5), int32(padPicY+c[1]+c[2]*math.Sin(a)+0.5))
			}
		}
		br, _, _ := pCreateSolidBrush.Call(uintptr(fill))
		pen, _, _ := pCreatePen.Call(0, 1, uintptr(line))
		ob, _, _ := pSelectObject.Call(dc, br)
		op, _, _ := pSelectObject.Call(dc, pen)
		pPolygon.Call(dc, uintptr(unsafe.Pointer(&pts[0])), uintptr(len(pts)/2))
		pSelectObject.Call(dc, ob)
		pSelectObject.Call(dc, op)
		pDeleteObject.Call(br)
		pDeleteObject.Call(pen)
	}
	label := func(s string, x, y, w, h, color int) {
		t := syscall.StringToUTF16(s)
		var size struct{ cx, cy int32 }
		pGetTextExtentPoint32W.Call(dc, uintptr(unsafe.Pointer(&t[0])), uintptr(len(t)-1), uintptr(unsafe.Pointer(&size)))
		pSetTextColor.Call(dc, uintptr(color))
		pTextOutW.Call(dc, uintptr(padPicX+x+(w-int(size.cx))/2), uintptr(padPicY+y+(h-int(size.cy))/2), uintptr(unsafe.Pointer(&t[0])), uintptr(len(t)-1))
	}
	_, ok := padSelectedDevice()
	sgb := sgbSelected()
	const line, dim = 0xA09696, 0xD8D8D8
	for i, s := range padSpots {
		if i == 2 {
			// Over the lower edge of L and R.
			body(8, 24, 228, 370, 12, 58, 0xE8E2E2, line)
			shape(34, 36, 168, 108, 14, 0x74686A, 0x74686A, 1)
			shape(54, 44, 128, 92, 4, 0xB4CCC2, 0x8EA69C, 1)
			label(fmt.Sprintf("%dP", app.padDlgPlayer), 54, 44, 128, 92, 0x4A5A50)
			const paw = 0xCCC2C2
			for _, p := range [][4]int{{178, 338, 20, 16}, {172, 330, 8, 10}, {180, 324, 8, 10}, {189, 324, 8, 10}, {197, 330, 8, 10}} {
				shape(p[0], p[1], p[2], p[3], 16, paw, paw, 1)
			}
		}
		on := ok && (s.row < 8 || sgb)
		fill, text := 0xFCFAFA, 0x1C1818
		switch {
		case !on:
			fill, text = 0xEEEAEA, 0xB4B0B0
		case s.row == 4 || s.row == 5:
			fill, text = padBrown, 0xFFFFFF
		case s.row >= 8:
			fill = 0xCEC6C6
		}
		edge, width := line, 1
		if !on {
			edge = dim
		}
		if app.padBindIdx == padRowBit(s.row) {
			edge, width = 0x1478E2, 3
		}
		shape(s.x, s.y, s.w, s.h, s.round, fill, edge, width)
		h := s.h
		if s.row == 8 || s.row == 9 {
			h = 24 // the rest is behind the body
		}
		name := padRowName(s.row)
		if app.cfg.Lang == 1 && s.row < 4 {
			name = [4]string{"↑", "↓", "←", "→"}[s.row] // the words are too long
		}
		label(name, s.x, s.y, s.w, h, text)
	}
}
