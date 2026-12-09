// APU waveform display, Stage 1 (2026-12-09): pure ring-buffer and
// decimation logic. No build tag, so `go test` runs it on Linux.
//
// The ring is a scrolling history, not a drain queue: the display
// always shows the most recent span of samples, and older samples are
// overwritten. Overwritten samples are counted as "dropped" and shown
// in the window's status line, so a full ring is reported honestly
// instead of silently discarding data.
//
// Threading: the producer (wavePush, called from emulateFrame /
// emulateLinked) and the consumer (waveRefresh / WM_PAINT) both run
// on the main/UI thread, so no lock is needed here. Stage 2's core
// ring is different: apuTick() and the host drain run on different
// sides of the plugin boundary, so Stage 2 must be a fixed-capacity
// SPSC ring (see the design doc, §Stage 2). Do not copy this
// single-threaded ring into the core.

package main

// waveRingCapFrames is the history length: 48000 stereo frames at
// 48kHz = 1 second. The widest time axis (1s) fits exactly.
const waveRingCapFrames = 48000

// waveRing is a circular buffer of interleaved stereo int16 samples.
type waveRing struct {
	buf     []int16 // interleaved L/R, cap*2 entries
	cap     int     // capacity in frames
	wpos    uint64  // total frames ever written
	dropped uint64  // frames overwritten before being displayed
}

func newWaveRing(capFrames int) *waveRing {
	if capFrames <= 0 {
		capFrames = waveRingCapFrames
	}
	return &waveRing{buf: make([]int16, capFrames*2), cap: capFrames}
}

// push appends interleaved stereo samples. The input slice is only
// read, never modified: the audio path hands us the same slice it
// just queued to waveOut, and changing it would change what the
// user hears. Frames that overwrite older, not-yet-displayed frames
// are counted in dropped.
func (r *waveRing) push(samples []int16) {
	n := len(samples) / 2
	if n <= 0 {
		return
	}
	present := r.wpos
	if present > uint64(r.cap) {
		present = uint64(r.cap)
	}
	if lost := int64(present) + int64(n) - int64(r.cap); lost > 0 {
		r.dropped += uint64(lost)
	}
	for i := 0; i < n; i++ {
		idx := (r.wpos + uint64(i)) % uint64(r.cap)
		r.buf[idx*2] = samples[i*2]
		r.buf[idx*2+1] = samples[i*2+1]
	}
	r.wpos += uint64(n)
}

// frames returns how many frames are currently held (<= cap).
func (r *waveRing) frames() int {
	if r.wpos > uint64(r.cap) {
		return r.cap
	}
	return int(r.wpos)
}

// droppedCount reports how many frames were overwritten while the
// ring was full.
func (r *waveRing) droppedCount() uint64 { return r.dropped }

// latest returns a copy of the most recent n frames (or fewer, when
// the ring holds less). The copy is interleaved stereo, oldest first.
func (r *waveRing) latest(n int) []int16 {
	m := r.frames()
	if n < m {
		m = n
	}
	if m <= 0 {
		return nil
	}
	out := make([]int16, m*2)
	start := r.wpos - uint64(m)
	for i := 0; i < m; i++ {
		idx := (start + uint64(i)) % uint64(r.cap)
		out[i*2] = r.buf[idx*2]
		out[i*2+1] = r.buf[idx*2+1]
	}
	return out
}

// clear discards the history (new ROM / state load: the old game's
// waveform must not linger into the new game).
func (r *waveRing) clear() {
	r.wpos = 0
	r.dropped = 0
}

// waveSpan describes one time-axis setting: the label shown in the
// combo box and the span in milliseconds.
type waveSpan struct {
	label string
	ms    int
}

var waveSpans = []waveSpan{
	{"10ms", 10},
	{"50ms", 50},
	{"100ms", 100},
	{"500ms", 500},
	{"1s", 1000},
}

// waveSpanFrames converts a time-axis setting to a frame count at
// 48kHz. The default (index 2, 100ms) is what リコ chose.
func waveSpanFrames(ms int) int { return 48000 * ms / 1000 }

// waveCol is one display column: the minimum and maximum sample in
// that column. Min/max (not the average) is used so a square wave's
// corners are not rounded off when several samples share a pixel.
type waveCol struct {
	min, max int16
}

// waveDecimate reduces interleaved stereo frames to one min/max pair
// per display column for one channel (0 = L, 1 = R). A column covers
// span/width frames; when a column has no frame (span < width) the
// nearest sample is used so no column is ever empty.
func waveDecimate(frames []int16, ch, width int) []waveCol {
	out := make([]waveCol, width)
	span := len(frames) / 2
	if span <= 0 || width <= 0 {
		return out
	}
	for x := 0; x < width; x++ {
		lo := x * span / width
		hi := (x+1)*span/width - 1
		if hi < lo {
			hi = lo
		}
		if hi >= span {
			hi = span - 1
		}
		mn, mx := frames[lo*2+ch], frames[lo*2+ch]
		for i := lo + 1; i <= hi; i++ {
			v := frames[i*2+ch]
			if v < mn {
				mn = v
			}
			if v > mx {
				mx = v
			}
		}
		out[x] = waveCol{min: mn, max: mx}
	}
	return out
}
