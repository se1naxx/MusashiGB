package main

import "testing"

func TestBatteryVolume(t *testing.T) {
	cases := []struct {
		vol, want int
		level     uint32
	}{
		{80, 80, 1000}, // full: unchanged
		{80, 80, 1001}, // over full: clamped to unchanged
		{80, 0, 0},     // dead: silent
		{80, 40, 500},  // half faded: half volume
		{80, 79, 999},  // 80*999/1000 = 79 (integer truncation)
		{100, 50, 500}, // full user volume, half faded
		{0, 0, 1000},   // muted stays muted
		{0, 0, 0},
	}
	for _, c := range cases {
		if got := batteryVolume(c.vol, c.level); got != c.want {
			t.Errorf("batteryVolume(%d, %d) = %d, want %d", c.vol, c.level, got, c.want)
		}
	}
}

func TestBatteryClickDue(t *testing.T) {
	cases := []struct {
		prev, level uint32
		want        bool
	}{
		{1000, 0, true},    // the death moment: click
		{500, 0, true},     // mid-fade to dead: click
		{1, 0, true},       // last step to dead: click
		{0, 0, false},      // already dead: no repeat
		{1000, 500, false}, // fading but alive: no click
		{0, 1000, false},   // back to full (filter switched): no click
		{1000, 1000, false},
	}
	for _, c := range cases {
		if got := batteryClickDue(c.prev, c.level); got != c.want {
			t.Errorf("batteryClickDue(%d, %d) = %v, want %v", c.prev, c.level, got, c.want)
		}
	}
}

func TestBatteryClickSamples(t *testing.T) {
	a := batteryClickSamples()
	if len(a) != batteryClickLen*2 {
		t.Fatalf("click samples = %d, want %d (stereo)", len(a), batteryClickLen*2)
	}
	// Deterministic: two calls give identical samples.
	b := batteryClickSamples()
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("click samples not deterministic at %d: %d != %d", i, a[i], b[i])
		}
	}
	// Stereo: both channels carry the same sample.
	for i := 0; i < batteryClickLen; i++ {
		if a[i*2] != a[i*2+1] {
			t.Fatalf("click sample %d: L=%d R=%d, want equal", i, a[i*2], a[i*2+1])
		}
	}
	// Shape: loud at the start (a pop, not a fade-in), silent by
	// the end. The first sample's amplitude is near full scale
	// (30000 * noise), the tail is under 200.
	maxAbs := 0
	for _, s := range a {
		if s < 0 {
			s = -s
		}
		if int(s) > maxAbs {
			maxAbs = int(s)
		}
	}
	if maxAbs < 15000 {
		t.Errorf("click peak = %d, want > 15000 (a pop, not a whisper)", maxAbs)
	}
	tail := a[len(a)-2]
	if tail < 0 {
		tail = -tail
	}
	if tail >= 200 {
		t.Errorf("click tail |sample| = %d, want < 200 (decayed to silence)", tail)
	}
}
