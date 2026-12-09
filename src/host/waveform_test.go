package main

import "testing"

// The waveform ring is pure logic (waveform_ring.go has no build
// tag), so these tests run on Linux. The Windows UI (waveform.go) is
// covered by the manual checklist in the Stage 1 work record; the
// runtime waveform check is リコ's Windows check.

func TestWaveRingOrder(t *testing.T) {
	r := newWaveRing(8)
	r.push([]int16{1, -1, 2, -2, 3, -3})
	if got := r.frames(); got != 3 {
		t.Fatalf("frames = %d, want 3", got)
	}
	got := r.latest(3)
	want := []int16{1, -1, 2, -2, 3, -3}
	if len(got) != len(want) {
		t.Fatalf("latest len = %d, want %d", len(got), len(want))
	}
	for i, v := range want {
		if got[i] != v {
			t.Fatalf("latest[%d] = %d, want %d", i, got[i], v)
		}
	}
}

func TestWaveRingOverflowDropsOldest(t *testing.T) {
	r := newWaveRing(4)
	r.push([]int16{1, 1, 2, 2, 3, 3, 4, 4}) // fill: 4 frames
	if got := r.droppedCount(); got != 0 {
		t.Fatalf("dropped after fill = %d, want 0", got)
	}
	r.push([]int16{5, 5, 6, 6}) // overwrites frames 1, 2
	if got := r.droppedCount(); got != 2 {
		t.Fatalf("dropped = %d, want 2", got)
	}
	got := r.latest(4)
	want := []int16{3, 3, 4, 4, 5, 5, 6, 6}
	for i, v := range want {
		if got[i] != v {
			t.Fatalf("latest[%d] = %d, want %d", i, got[i], v)
		}
	}
}

// push must not modify its input: the audio path hands us the same
// slice it just queued to waveOut, and changing it would change what
// the user hears. This is the unit-test half of "waveform display
// must not change the audio sample stream"; the other half is the
// code path itself (wavePush copies, never writes back).
func TestWaveRingPushDoesNotModifyInput(t *testing.T) {
	r := newWaveRing(16)
	in := []int16{100, -100, 200, -200, 300, -300}
	orig := append([]int16(nil), in...)
	r.push(in)
	for i, v := range orig {
		if in[i] != v {
			t.Fatalf("input[%d] changed to %d, want %d", i, in[i], v)
		}
	}
}

func TestWaveRingClear(t *testing.T) {
	r := newWaveRing(4)
	r.push([]int16{1, 1, 2, 2, 3, 3, 4, 4, 5, 5})
	r.clear()
	if got := r.frames(); got != 0 {
		t.Fatalf("frames after clear = %d, want 0", got)
	}
	if got := r.droppedCount(); got != 0 {
		t.Fatalf("dropped after clear = %d, want 0", got)
	}
	if got := r.latest(4); len(got) != 0 {
		t.Fatalf("latest after clear len = %d, want 0", len(got))
	}
}

func TestWaveRingPartialOverflow(t *testing.T) {
	r := newWaveRing(4)
	r.push([]int16{1, 1, 2, 2, 3, 3}) // 3 of 4 slots
	r.push([]int16{4, 4, 5, 5, 6, 6}) // 3 more: only 2 overwrite
	if got := r.droppedCount(); got != 2 {
		t.Fatalf("dropped = %d, want 2", got)
	}
	got := r.latest(4)
	want := []int16{3, 3, 4, 4, 5, 5, 6, 6}
	for i, v := range want {
		if got[i] != v {
			t.Fatalf("latest[%d] = %d, want %d", i, got[i], v)
		}
	}
}

func TestWaveSpanFrames(t *testing.T) {
	cases := []struct {
		ms, want int
	}{
		{10, 480},
		{50, 2400},
		{100, 4800},
		{500, 24000},
		{1000, 48000},
	}
	for _, c := range cases {
		if got := waveSpanFrames(c.ms); got != c.want {
			t.Fatalf("waveSpanFrames(%d) = %d, want %d", c.ms, got, c.want)
		}
	}
	if got := waveSpanFrames(waveSpans[2].ms); got != 4800 {
		t.Fatalf("default span (index 2) = %d frames, want 4800 (100ms)", got)
	}
}

func TestWaveDecimateMinMax(t *testing.T) {
	// L channel: square wave 0 / 1000 alternating in pairs; R: ramp.
	frames := []int16{
		0, 0, 1000, 10, 0, 20, 1000, 30,
		0, 40, 1000, 50, 0, 60, 1000, 70,
	}
	cols := waveDecimate(frames, 0, 2)
	if len(cols) != 2 {
		t.Fatalf("cols = %d, want 2", len(cols))
	}
	// Each column covers 4 frames: L has both 0 and 1000 in each.
	for i, c := range cols {
		if c.min != 0 || c.max != 1000 {
			t.Fatalf("col %d = {%d,%d}, want {0,1000}", i, c.min, c.max)
		}
	}
	colsR := waveDecimate(frames, 1, 2)
	if colsR[0].min != 0 || colsR[0].max != 30 {
		t.Fatalf("R col 0 = {%d,%d}, want {0,30}", colsR[0].min, colsR[0].max)
	}
	if colsR[1].min != 40 || colsR[1].max != 70 {
		t.Fatalf("R col 1 = {%d,%d}, want {40,70}", colsR[1].min, colsR[1].max)
	}
}

func TestWaveDecimateNarrowSpan(t *testing.T) {
	// Fewer frames than columns: no column may be empty.
	frames := []int16{500, -500, -1000, 1000}
	cols := waveDecimate(frames, 0, 8)
	if len(cols) != 8 {
		t.Fatalf("cols = %d, want 8", len(cols))
	}
	// Column 0 covers frame 0 (500), column 4 covers frame 1 (-1000).
	if cols[0].min != 500 || cols[0].max != 500 {
		t.Fatalf("col 0 = {%d,%d}, want {500,500}", cols[0].min, cols[0].max)
	}
	if cols[4].min != -1000 || cols[4].max != -1000 {
		t.Fatalf("col 4 = {%d,%d}, want {-1000,-1000}", cols[4].min, cols[4].max)
	}
}

func TestWaveDecimateEmpty(t *testing.T) {
	cols := waveDecimate(nil, 0, 4)
	for i, c := range cols {
		if c.min != 0 || c.max != 0 {
			t.Fatalf("col %d = {%d,%d}, want {0,0}", i, c.min, c.max)
		}
	}
}
