package main

import (
	"fmt"
	"os"
	"testing"
)

func TestSGBMenuKeys(t *testing.T) {
	var m sgbMenu
	m.step(btnA)
	m.toggle()
	if !m.open || m.pass(btnA|btnUp) != 0 {
		t.Fatal("an open menu keeps 1P's buttons")
	}
	if m.step(btnA) != 0 || !m.open {
		t.Fatal("A was down before the menu opened")
	}
	if m.step(0); m.step(btnDown) != 1 || m.step(btnDown) != 0 {
		t.Fatal("one press, one step")
	}
	if m.step(0); m.step(btnUp) != -1 {
		t.Fatal("up")
	}
	if m.step(btnLeft); m.tab != sgbTabClose {
		t.Fatal("left goes round")
	}
	if m.step(0); m.step(btnRight) != 0 || m.tab != 0 {
		t.Fatal("right goes round")
	}
	m.step(0)
	m.step(btnB)
	if m.open || m.pass(btnB|btnUp) != btnUp {
		t.Fatal("B closes and must not reach the game")
	}
	m.step(0)
	m.step(btnB)
	if m.pass(btnB) != btnB {
		t.Fatal("B pressed again belongs to the game")
	}
	if sgbSwapAB(btnA|btnUp) != btnB|btnUp || sgbSwapAB(btnB) != btnA || sgbSwapAB(btnA|btnB) != btnA|btnB {
		t.Fatal("swap")
	}
	if sgbCycle(0, -1, 6) != 5 || sgbCycle(5, 1, 6) != 0 {
		t.Fatal("cycle")
	}
	if sgbExtra([4]int{4, 5, -1, 7}, func(s int) bool { return s != 5 }) != 0b1001 {
		t.Fatal("extra")
	}
}

// Every text must have its letters and fit, in both languages.
func TestSGBMenuTexts(t *testing.T) {
	check := func(s string, width int) {
		for _, x := range []string{s, sgbEnglish[s]} {
			if x == "" {
				t.Errorf("%q: no translation", s)
			}
			for _, r := range x {
				if _, ok := sgbFont[r]; !ok {
					t.Errorf("%q: no letter %q", x, r)
				}
			}
			if w := sgbTextWidth(x); w > width {
				t.Errorf("%q: %d wide, room for %d", x, w, width)
			}
		}
	}
	for _, s := range sgbTabNames {
		check(s, 45)
	}
	for _, p := range palettes {
		sgbEnglish[p.Name] = p.Name // in i18n.go
		check(p.Name, 120)
	}
	for _, s := range []string{sgbTextGameColor, sgbTextGameFrame, sgbTextOurFrame, sgbTextABSame, sgbTextABSwap, sgbTextClose, sgbTextRefused} {
		check(s, 160)
	}
	check(sgbTextHint, 200)
}

func TestSGBMenuDraw(t *testing.T) {
	id := func(s string) string { return s }
	en := func(s string) string { return sgbEnglish[s] }
	for n, d := range []struct {
		tab    int
		value  string
		swatch []uint32
		tr     func(string) string
	}{{0, palettes[1].Name, palettes[1].Colors[:], id}, {1, sgbTextOurFrame, nil, id}, {2, sgbTextABSwap, nil, id}, {1, sgbEnglish[sgbTextGameFrame], nil, en}} {
		pix := make([]uint32, sgbW*sgbH)
		for i := range pix {
			pix[i] = 0x305038
		}
		sgbDraw(pix, d.tab, d.value, d.swatch, d.tr)
		if pix[0] != 0x305038 || pix[123*sgbW+100] != 0x305038 || pix[125*sgbW+100] == 0x305038 {
			t.Fatal("the panel covers the lower part only")
		}
		if dir := os.Getenv("SGBMENU_PPM"); dir != "" {
			b := []byte(fmt.Sprintf("P6 %d %d 255\n", sgbW, sgbH))
			for _, c := range pix {
				b = append(b, byte(c>>16), byte(c>>8), byte(c))
			}
			os.WriteFile(fmt.Sprintf("%s/m%d.ppm", dir, n), b, 0o644)
		}
	}
}
