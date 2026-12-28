package main

import (
	"math"
	"math/rand"
	"testing"
)

func square(n, period, amp int) []int16 {
	s := make([]int16, n*2)
	for i := 0; i < n; i++ {
		v := amp
		if i/(period/2)%2 == 1 {
			v = -amp
		}
		s[2*i], s[2*i+1] = int16(v), int16(v)
	}
	return s
}

func peakOf(s []int16) int {
	p := 0
	for _, v := range s {
		p = max(p, int(v), -int(v))
	}
	return p
}

func TestEarGuardQuietSoundIsUntouched(t *testing.T) {
	var g earGuard
	x := &toolPlugin{}
	g.set(x, true, -200) // 3276
	in := square(audioHz, 100, 3000)
	out := append([]int16(nil), in...)
	g.sound(out)
	for i := earFade * 2; i < len(out); i++ {
		if d := int(out[i]) - int(in[i-earLook*2]); d < -1 || d > 1 {
			t.Fatalf("sample %d: %d, want %d", i, out[i], in[i-earLook*2])
		}
	}
	if _, _, down, _ := g.state(x); down != 0 {
		t.Fatalf("turned down by %d", down)
	}
}

// Nothing may come out over the line, whatever goes in and however it is cut.
func TestEarGuardLine(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for _, line := range []int32{-600, -400, -200, -60, 0} {
		var g earGuard
		x := &toolPlugin{}
		g.set(x, true, line)
		top := int(32767 * math.Pow(10, float64(line)/200))
		g.sound(square(earLook, 100, 0)) // the first 5 ms go over from the sound as it was
		for k := 0; k < 400; k++ {
			s := square(1+rng.Intn(1200), 2+rng.Intn(300), rng.Intn(32768))
			if k%5 == 0 {
				for i := range s {
					s[i] = int16(rng.Intn(65536) - 32768)
				}
			}
			g.sound(s)
			if p := peakOf(s); p > top {
				t.Fatalf("line %d: %d came out, the line is %d", line, p, top)
			}
		}
	}
}

// The shape stays: a loud square wave comes out as a square wave, and the
// gain never moves fast enough to make a click.
func TestEarGuardShape(t *testing.T) {
	var g earGuard
	g.set(&toolPlugin{}, true, -200)
	s := append(square(audioHz/2, 100, 2000), square(audioHz, 100, 30000)...)
	in := append([]int16(nil), s...)
	g.sound(s)
	last := -1.0
	for i := earFade; i < len(s)/2; i++ {
		x := float64(in[2*(i-earLook)])
		k := float64(s[2*i]) / x
		if last >= 0 && math.Abs(k-last) > 1.0/earLook+0.001 {
			t.Fatalf("frame %d: the gain jumped from %.4f to %.4f", i, last, k)
		}
		last = k
	}
	// Two turns of the wave a second later are flat on top.
	at := len(s) - 2*200
	for i := at; i < len(s); i += 2 {
		if p := max(int(s[i]), -int(s[i])); p < 3270 || p > 3276 {
			t.Fatalf("not flat: %d", s[i])
		}
	}
}

func TestEarGuardComesBack(t *testing.T) {
	var g earGuard
	x := &toolPlugin{}
	g.set(x, true, -200)
	g.sound(square(audioHz/10, 100, 32767)) // 20 dB down
	g.state(x)
	level := func(sec float64) int {
		s := square(int(sec*audioHz), 100, 1000)
		g.sound(s)
		return peakOf(s[len(s)-400:])
	}
	if v := level(0.4); v > 110 {
		t.Fatalf("came back too soon: %d", v)
	}
	if v := level(1.1); v < 190 || v > 215 { // 1 s after the hold: 6 dB
		t.Fatalf("after a second: %d", v)
	}
	if v := level(3); v < 998 {
		t.Fatalf("not back: %d", v)
	}
}

func TestEarGuardOwner(t *testing.T) {
	var g earGuard
	x, y := &toolPlugin{}, &toolPlugin{}
	s := square(1000, 100, 20000)
	g.sound(s)
	if peakOf(s) != 20000 {
		t.Fatal("changed with nobody there")
	}
	if g.set(x, true, 1) != earParam || g.set(x, true, -601) != earParam {
		t.Fatal("range")
	}
	// Looking counts the sound but holds nothing.
	if in, out, down, c := g.state(y); in != -43 || out != in || down != 0 || c != 0 {
		t.Fatal(in, out, down, c)
	}
	if g.set(x, true, -200) != 0 || g.set(y, true, -200) != earOwned {
		t.Fatal("owner")
	}
	if _, _, _, c := g.state(y); c != earOwned {
		t.Fatal("another tool's state")
	}
	g.set(y, false, 0)
	g.sound(square(earFade, 100, 0))
	g.state(x)
	g.sound(square(2000, 100, 20000))
	if in, out, down, _ := g.state(x); in != -43 || out > -200 || down < 150 || down > 160 {
		t.Fatal(in, out, down)
	}
	g.set(x, false, 0) // off lets go of it
	if g.set(y, true, -200) != 0 {
		t.Fatal("still held")
	}
	g.stop(y)
	if g.set(x, true, -200) != 0 {
		t.Fatal("still held after the window closed")
	}
}

// down is what was really done to the sound, not where it is going.
func TestEarGuardDown(t *testing.T) {
	var g earGuard
	x := &toolPlugin{}
	g.set(x, true, -200)
	g.sound(square(earFade, 100, 100))
	g.state(x)
	g.sound(square(earLook/2, 100, 32767))                   // half way down
	if _, _, down, _ := g.state(x); down < 40 || down > 70 { // half of the way to 0.1 is 0.55: 5.2 dB
		t.Fatal(down)
	}
}

// Turning it on and off fades: no jump, and nothing over the line.
func TestEarGuardSwitch(t *testing.T) {
	for _, loud := range []int{3000, 20000, 32767} { // the line is 3276
		testEarGuardSwitch(t, loud)
	}
}

func testEarGuardSwitch(t *testing.T, loud int) {
	g := earGuard{fade: earFade}
	x := &toolPlugin{}
	flat := func(n int) []int16 { // the worst case: any jump shows
		s := make([]int16, 2*n)
		for i := range s {
			s[i] = int16(loud)
		}
		return s
	}
	var all []int16
	step := func(n int) { s := flat(n); g.sound(s); all = append(all, s...) }
	step(500)
	g.set(x, true, -200)
	step(3000)
	g.set(x, false, 0)
	step(3000)
	for i := 2; i < len(all); i += 2 {
		if d := int(all[i]) - int(all[i-2]); d > 2*loud/earLook+2 || d < -2*loud/earLook-2 {
			t.Fatalf("%d: a jump of %d at %d", loud, d, i/2)
		}
	}
	if all[len(all)-1] != int16(loud) {
		t.Fatal("not back to the live sound")
	}
}
