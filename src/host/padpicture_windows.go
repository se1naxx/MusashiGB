//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

// The picture of the controller in the input settings dialog. The
// drawing is our own: no maker's shape, name or colors. Brown and white
// buttons reach the game; the grey ones (L, R, X, Y) belong to the SGB.

const (
	padDlgW  = 560
	padPicX  = 12
	padPicY  = 88
	padBrown = 0x3A5C96 // BGR
)

type padSpot struct {
	row        int // row of the dialog (padRowBit)
	x, y, w, h int // in the picture
	round      int
}

var padSpots = []padSpot{
	{8, 74, 0, 116, 26, 12}, {9, 346, 0, 116, 26, 12},
	{0, 88, 42, 46, 30, 6}, {1, 88, 110, 46, 30, 6}, {2, 40, 76, 46, 30, 6}, {3, 136, 76, 46, 30, 6},
	{7, 206, 102, 60, 24, 10}, {6, 274, 102, 60, 24, 10},
	{10, 408, 36, 36, 36, 36}, {11, 370, 73, 36, 36, 36}, {4, 446, 73, 36, 36, 36}, {5, 408, 110, 36, 36, 36},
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
	return RECT{padPicX, padPicY, padDlgW - 12, padPicY + 164}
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
	font, _, _ := pGetStockObject.Call(17) // DEFAULT_GUI_FONT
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
	_, ok := padSelectedDevice()
	sgb := sgbSelected()
	const line, dim = 0xA09696, 0xD8D8D8
	body := func() { shape(14, 23, 508, 136, 130, 0xE8E2E2, line, 1) }
	for i, s := range padSpots {
		if i == 2 {
			body() // over the lower edge of L and R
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
		t := syscall.StringToUTF16(padRowName(s.row))
		var size struct{ cx, cy int32 }
		pGetTextExtentPoint32W.Call(dc, uintptr(unsafe.Pointer(&t[0])), uintptr(len(t)-1), uintptr(unsafe.Pointer(&size)))
		pSetTextColor.Call(dc, uintptr(text))
		pTextOutW.Call(dc, uintptr(padPicX+s.x+(s.w-int(size.cx))/2), uintptr(padPicY+s.y+(s.h-int(size.cy))/2), uintptr(unsafe.Pointer(&t[0])), uintptr(len(t)-1))
	}
}
