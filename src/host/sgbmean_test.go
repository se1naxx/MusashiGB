package main

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Random buttons and a broken config.ini against the seats and the menu.
func TestSGBMean(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	var m sgbMenu
	pix := make([]uint32, sgbW*sgbH)
	for i := 0; i < 200000; i++ {
		keys := r.Uint32()
		if c := m.step(keys); c < -1 || c > 1 || m.tab < 0 || m.tab >= sgbTabs {
			t.Fatalf("step: change %d, tab %d", c, m.tab)
		}
		if r.Intn(9) == 0 {
			m.toggle()
		}
		if got := m.pass(keys); m.open && got != 0 || got&^keys != 0 {
			t.Fatalf("pass: open %v, %08x of %08x", m.open, got, keys)
		}
		if i%500 == 0 {
			b := make([]rune, r.Intn(300))
			for j := range b {
				b[j] = rune(r.Intn(0x11000))
			}
			sgbDraw(pix, m.tab, string(b), pix[:r.Intn(40)], func(s string) string { return s + string(b) })
		}
	}
	path := filepath.Join(t.TempDir(), "config.ini")
	keys := []string{"pad3", "pad4", "pad3name", "pad4name", "sgbplayers", "sgbswapab", "padmapx", "padmap", "sgbborder"}
	vals := []string{"", ",", ",,,,,,", "-1", "99999999999999999999", "dinput#", "xinput#-5,1,2,3,4", "a,1,2,3", "x,999,-9,2,3", "# x", "\x00\xff", "xinput#1,4,5,6,7"}
	for i := 0; i < 3000; i++ {
		var b strings.Builder
		for j := 0; j < 30; j++ {
			v := vals[r.Intn(len(vals))]
			if r.Intn(3) == 0 {
				v += vals[r.Intn(len(vals))]
			}
			fmt.Fprintf(&b, "%s=%s\n", keys[r.Intn(len(keys))], v)
		}
		os.WriteFile(path, []byte(b.String()), 0o644)
		c := loadConfig(path)
		if m := c.SGBPlayers; m != seatsAuto && m != seatsOff && m != seats2 || c.SGBBorder < 0 || c.SGBBorder > 1 {
			t.Fatalf("accepted: players %d, border %d", m, c.SGBBorder)
		}
		for id, x := range c.PadMapsX {
			for _, s := range x {
				if !padSrcValid(s) {
					t.Fatalf("accepted: %q %v", id, x)
				}
			}
		}
		saveConfig(path, c)
		if d := loadConfig(path); fmt.Sprint(d.PadMapsX) != fmt.Sprint(c.PadMapsX) || d.Pad3 != c.Pad3 || d.Pad4 != c.Pad4 {
			t.Fatalf("a saved config changed:\n%v %q %q\n%v %q %q", c.PadMapsX, c.Pad3, c.Pad4, d.PadMapsX, d.Pad3, d.Pad4)
		}
	}
}
