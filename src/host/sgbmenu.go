package main

// The SGB menu: a panel over the lower part of the 256x224 picture,
// opened with L+R as on a Super Famicom. The names and the four tiles
// are our own (リコ and レコ, 2026-12-26). This file is the drawing and the
// keys and knows nothing of Windows; sgbmenu_windows.go does what is
// chosen. The game keeps running; only 1P's buttons stay in the menu.

const (
	sgbW, sgbH = 256, 224

	sgbTabColor = 0
	sgbTabFrame = 1
	sgbTabAB    = 2
	sgbTabClose = 3
	sgbTabs     = 4
)

var sgbTabNames = [sgbTabs]string{"色", "フレーム", "ボタン", "とじる"}

const (
	sgbTextGameColor = "ゲームの色"
	sgbTextGameFrame = "ゲームのボーダー"
	sgbTextOurFrame  = "オリジナルのボーダー"
	sgbTextABSame    = "そのまま"
	sgbTextABSwap    = "AとBを入れかえる"
	sgbTextClose     = "ゲームにもどる"
	sgbTextRefused   = "このゲームではかえられません"
	sgbTextHint      = "←→：えらぶ　↑↓：かえる　B：とじる"
)

// The words of the menu in English (the others are in i18n.go).
var sgbEnglish = map[string]string{
	"色":              "Color",
	"フレーム":           "Frame",
	"ボタン":            "Buttons",
	"とじる":            "Close",
	sgbTextGameColor: "The game's colors",
	sgbTextABSame:    "As they are",
	sgbTextABSwap:    "Swap A and B",
	sgbTextClose:     "Back to the game",
	sgbTextRefused:   "This game does not allow it",
	sgbTextHint:      "←→:Choose  ↑↓:Change  B:Close",
	sgbTextGameFrame: "The game's border",
	sgbTextOurFrame:  "Original border",
}

type sgbMenu struct {
	open bool
	tab  int
	prev uint32 // buttons of the last frame
	hold uint32 // still down from the menu: the game must not see them
}

// step takes 1P's buttons once per frame. change is -1 or +1 for the
// value of the current tab, 0 for none.
func (m *sgbMenu) step(keys uint32) (change int) {
	down := keys &^ m.prev
	m.prev = keys
	m.hold &= keys
	if !m.open {
		return 0
	}
	switch {
	case down&btnLeft != 0:
		m.tab = (m.tab + sgbTabs - 1) % sgbTabs
	case down&btnRight != 0:
		m.tab = (m.tab + 1) % sgbTabs
	case down&btnUp != 0:
		change = -1
	case down&btnDown != 0:
		change = 1
	case down&btnB != 0, down&btnA != 0 && m.tab == sgbTabClose:
		m.toggle()
	}
	return change
}

func (m *sgbMenu) toggle() {
	m.open = !m.open
	m.tab = 0
	m.hold = m.prev
}

// pass is what the game may see of 1P's buttons.
func (m *sgbMenu) pass(keys uint32) uint32 {
	if m.open {
		return 0
	}
	return keys &^ m.hold
}

// sgbSwapAB: the "ボタン" setting.
func sgbSwapAB(k uint32) uint32 {
	return k&^(btnA|btnB) | k&btnA<<1 | k&btnB>>1
}

// sgbCycle moves a value of n choices, round and round.
func sgbCycle(v, change, n int) int { return ((v+change)%n + n) % n }

// sgbExtra reads L, R, X, Y (bits 0-3) with a mapping.
func sgbExtra(m [4]int, active func(src int) bool) uint32 {
	var k uint32
	for i, src := range m {
		if src >= 0 && active(src) {
			k |= 1 << i
		}
	}
	return k
}

const (
	sgbL = 1 << 0
	sgbR = 1 << 1
	sgbX = 1 << 2
)

const (
	sgbInk   = 0x282038
	sgbCream = 0xF8F0D8
	sgbGold  = 0xF8C040
	sgbRed   = 0xD84848
	sgbLine  = 0xC8B088
	sgbSub   = 0x887878
	sgbShade = 0x0C1028
	sgbTile  = 0xECE0C4
	sgbLight = 0xFFFCF0
	sgbGreen = 0x60A060
)

var sgbPaw = []string{"..#..#..", ".##..##.", ".#....#.", "#......#", "#..##..#", "..####..", ".######.", "..####.."}
var sgbArrow = []string{"...#...", "..###..", ".#####.", "#######"}

type sgbCanvas []uint32

func (c sgbCanvas) rect(x, y, w, h int, color uint32) {
	for j := max(y, 0); j < min(y+h, sgbH); j++ {
		for i := max(x, 0); i < min(x+w, sgbW); i++ {
			c[j*sgbW+i] = color
		}
	}
}

func (c sgbCanvas) box(x, y, w, h int, fill, edge uint32) {
	c.rect(x, y, w, h, edge)
	c.rect(x+1, y+1, w-2, h-2, fill)
}

func (c sgbCanvas) art(x, y int, rows []string, color uint32, flip bool) {
	for j, r := range rows {
		if flip {
			r = rows[len(rows)-1-j]
		}
		for i := range r {
			if r[i] == '#' {
				c.rect(x+i, y+j, 1, 1, color)
			}
		}
	}
}

func (c sgbCanvas) ball(x, y int, color uint32, s string) {
	c.rect(x+2, y, 7, 11, sgbInk)
	c.rect(x, y+2, 11, 7, sgbInk)
	c.rect(x+1, y+1, 9, 9, sgbInk)
	c.rect(x+2, y+1, 7, 9, color)
	c.rect(x+1, y+2, 9, 7, color)
	c.text(x+4, y+2, s, sgbLight)
}

func sgbTextWidth(s string) int {
	w := 0
	for _, r := range s {
		w += 8
		if r < 0x80 {
			w -= 4
		}
	}
	return w
}

func (c sgbCanvas) text(x, y int, s string, color uint32) {
	for _, r := range s {
		for j, b := range sgbFont[r] {
			for i := 0; i < 8; i++ {
				if b&(0x80>>i) != 0 {
					c.rect(x+i, y+j, 1, 1, color)
				}
			}
		}
		x += 8
		if r < 0x80 {
			x -= 4
		}
	}
}

func (c sgbCanvas) center(x, y, w int, s string, color uint32) {
	c.text(x+(w-sgbTextWidth(s))/2, y, s, color)
}

// sgbDraw paints the menu over a 256x224 picture. value is the choice of
// the current tab, swatch its colors (nil = none), tr the translation.
func sgbDraw(pix []uint32, tab int, value string, swatch []uint32, tr func(string) string) {
	const x0, y0, w, h = 16, 124, 224, 92
	c := sgbCanvas(pix)
	c.rect(x0+3, y0+3, w, h, sgbShade)
	c.box(x0, y0, w, h, sgbGold, sgbInk)
	c.box(x0+3, y0+3, w-6, h-6, sgbCream, sgbInk)
	for t := 0; t < sgbTabs; t++ {
		x, y, fill, edge, ink := x0+12+t*51, y0+10, uint32(sgbTile), uint32(sgbLine), uint32(sgbInk)
		if t == tab {
			fill, edge, ink = sgbLight, sgbRed, sgbRed
			c.rect(x-1, y-1, 49, 38, sgbRed)
		}
		c.box(x, y, 47, 36, fill, edge)
		ix, iy := x+15, y+5
		switch t {
		case sgbTabColor:
			for i, s := range []uint32{0xF8E8C8, 0xE8A058, 0xA84840, 0x382030} {
				c.box(ix+i%2*9, iy+i/2*9, 8, 8, s, sgbInk)
			}
		case sgbTabFrame:
			c.box(ix-1, iy, 20, 17, sgbGreen, sgbInk)
			c.box(ix+3, iy+3, 12, 11, 0xFFFFFF, sgbInk)
			c.art(ix+5, iy+5, sgbPaw, sgbGreen, false)
		case sgbTabAB:
			c.ball(ix+9, iy-1, sgbRed, "A")
			c.ball(ix-3, iy+6, 0xF0B030, "B")
		case sgbTabClose:
			for i := 0; i < 12; i++ {
				c.rect(ix+3+i, iy+2+i, 2, 2, sgbInk)
				c.rect(ix+3+i, iy+13-i, 2, 2, sgbInk)
			}
		}
		c.center(x, y+25, 47, tr(sgbTabNames[t]), ink)
	}
	const ry = y0 + 52
	c.box(x0+12, ry, w-24, 20, sgbLight, sgbLine)
	if tab != sgbTabClose {
		c.art(x0+18, ry+4, sgbArrow, sgbRed, false)
		c.art(x0+18, ry+12, sgbArrow, sgbRed, true)
	}
	if swatch != nil {
		c.text(x0+32, ry+6, value, sgbInk)
		for i, s := range swatch {
			c.box(x0+w-68+i*13, ry+4, 12, 12, s, sgbInk)
		}
	} else {
		c.center(x0, ry+6, w, value, sgbInk)
	}
	c.center(x0, y0+h-15, w, tr(sgbTextHint), sgbSub)
}
