package main

import (
	"bytes"
	"encoding/binary"
	"math/rand"
	"sync"
	"testing"
)

type videoGot struct{ size, flags, game, seq, first, lost, left uint32 }

func takeVideo(t *testing.T, v *videoWatcher, owner any) (videoGot, []byte, int32) {
	t.Helper()
	b := make([]byte, videoSize)
	code := v.next(owner, b)
	u := func(i int) uint32 { return binary.LittleEndian.Uint32(b[i*4:]) }
	return videoGot{u(0), u(1), u(2), u(3), u(4), u(5), u(6)}, b, code
}

func marked(b []byte, at, i int) bool { return b[videoHead+at+i/8]>>(i%8)&1 != 0 }

func countMarks(b []byte) (n int) {
	for _, x := range b[videoHead : videoHead+videoMarkSize] {
		for ; x != 0; x &= x - 1 {
			n++
		}
	}
	return
}

func TestVideoWatchOwner(t *testing.T) {
	var v videoWatcher
	pic := make([]byte, videoCoreSize)
	v.frame(pic, 0, false) // nobody watches
	if v.ring != nil || v.prev != nil || v.on.Load() {
		t.Fatal("recorded without a watcher")
	}
	if _, b, c := takeVideo(t, &v, "a"); c != videoOff || !bytes.Equal(b, make([]byte, videoSize)) {
		t.Fatal("off", c)
	}
	if v.start("a") != 0 || v.start("b") != videoBusy {
		t.Fatal("owner")
	}
	if _, _, c := takeVideo(t, &v, "a"); c != videoEmpty {
		t.Fatal("empty", c)
	}
	v.none(videoOldCore)
	if _, b, c := takeVideo(t, &v, "a"); c != videoOldCore || b[0] != 0 {
		t.Fatal("old core", c)
	}
	for i := range pic {
		pic[i] = 0xAB
	}
	v.frame(pic, 0, false)
	v.stop("b") // not its record
	if _, _, c := takeVideo(t, &v, "b"); c != videoOff {
		t.Fatal("another tool took it", c)
	}
	ring, prev := v.ring, v.prev
	v.stop("a")
	for i := range ring {
		if ring[i] != (videoShot{}) {
			t.Fatal("not cleared")
		}
	}
	if *prev != (videoShot{}) || v.ring != nil || v.on.Load() {
		t.Fatal("not cleared")
	}
}

func TestVideoWatchMarks(t *testing.T) {
	var v videoWatcher
	v.start("a")
	pic := make([]byte, videoCoreSize)
	v.frame(pic, videoColor, false)
	g, b, c := takeVideo(t, &v, "a")
	if c != 0 || g.size != videoSize || g.flags != videoColor|videoFirst|videoCompare || g.seq != g.first || countMarks(b) != 0 {
		t.Fatalf("%d %+v", c, g)
	}
	pic[383*16+15] = 1         // the last tile of bank 0
	pic[videoBank+5*16] = 1    // tile 5 of bank 1
	pic[videoMapAt+1024+7] = 1 // second map, cell 7
	pic[videoBank+videoMapAt] = 1
	pic[0x4000] = 9 // a sprite moves: no mark
	v.frame(pic, videoColor, false)
	g, b, _ = takeVideo(t, &v, "a")
	if countMarks(b) != 4 || !marked(b, 0, 383) || !marked(b, 0, 384+5) ||
		!marked(b, videoTileBits, 1024+7) || !marked(b, videoTileBits+videoCellBits, 0) {
		t.Fatalf("marks %d", countMarks(b))
	}
	if g.flags&videoFirst != 0 || !bytes.Equal(b[videoHead+videoMarkSize:], pic) {
		t.Fatalf("%+v", g)
	}
	// Stopped: only a change is recorded, and the stop itself.
	v.frame(pic, videoColor|videoStopped, true)
	v.frame(pic, videoColor|videoStopped, true)
	if g, _, c = takeVideo(t, &v, "a"); c != 0 || g.flags&videoStopped == 0 || g.left != 0 {
		t.Fatalf("stop %d %+v", c, g)
	}
	// A reset: what waits is cleared, nothing is compared across it.
	v.frame(pic, 0, false)
	v.game.Add(1)
	pic[0] = 77
	v.frame(pic, 0, false)
	g, b, _ = takeVideo(t, &v, "a")
	if g.game != 1 || g.flags&videoFirst == 0 || g.left != 0 || countMarks(b) != 0 {
		t.Fatalf("reset %+v", g)
	}
	// The game is closed.
	v.frame(pic, 0, false)
	v.none(videoNoGame)
	if _, _, c = takeVideo(t, &v, "a"); c != videoNoGame {
		t.Fatal("closed", c)
	}
}

// A tile changes for one frame only and goes back, while the tool is
// late by far more than the ring holds. The mark must arrive.
func TestVideoWatchLate(t *testing.T) {
	var v videoWatcher
	v.start("a")
	pic := make([]byte, videoCoreSize)
	const frames = 1000
	for f := 1; f <= frames; f++ {
		pic[100*16] = 0
		if f == 300 {
			pic[100*16] = 0xFF
		}
		v.frame(pic, 0, false)
	}
	g, b, _ := takeVideo(t, &v, "a")
	if g.first != 1 || g.seq != frames-videoKeep+1 || g.lost != frames-videoKeep || g.left != videoKeep-1 {
		t.Fatalf("%+v", g)
	}
	if !marked(b, 0, 100) || countMarks(b) != 1 {
		t.Fatal("the change was lost")
	}
	for i := g.seq + 1; i <= frames; i++ {
		g, b, _ = takeVideo(t, &v, "a")
		if g.seq != i || g.first != i || g.lost != 0 || countMarks(b) != 0 {
			t.Fatalf("%d %+v", i, g)
		}
	}
}

// Random changes and a tool that comes at random: every change is
// marked in the range it happened in, and every frame is accounted for.
func TestVideoWatchRandom(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	var v videoWatcher
	v.start("a")
	pic := make([]byte, videoCoreSize)
	v.frame(pic, 0, false)
	changed := map[uint32][]int{}
	seq, last := uint32(1), uint32(0)
	drain := func() {
		for {
			g, b, c := takeVideo(t, &v, "a")
			if c != 0 {
				return
			}
			if g.first != last+1 || g.lost != g.seq-g.first {
				t.Fatalf("a gap: last %d %+v", last, g)
			}
			want := map[int]bool{}
			for s := g.first; s <= g.seq; s++ {
				for _, i := range changed[s] {
					want[i] = true
				}
			}
			for i := range want {
				if !marked(b, 0, i) {
					t.Fatalf("tile %d in %d..%d has no mark", i, g.first, g.seq)
				}
			}
			if countMarks(b) != len(want) {
				t.Fatalf("%d marks for %d changes", countMarks(b), len(want))
			}
			last = g.seq
		}
	}
	for range 5000 {
		seq++
		for range r.Intn(3) {
			i := r.Intn(2 * videoTiles)
			p := i/videoTiles*videoBank + i%videoTiles*16 + r.Intn(16)
			if !hasPicture(changed[seq], i) {
				pic[p]++
				changed[seq] = append(changed[seq], i)
			}
		}
		v.frame(pic, 0, false)
		if r.Intn(90) == 0 {
			drain()
		}
	}
	drain()
	if last != seq {
		t.Fatal("the end is missing", last, seq)
	}
}

func hasPicture(l []int, x int) bool {
	for _, y := range l {
		if x == y {
			return true
		}
	}
	return false
}

func TestVideoWatchThreads(t *testing.T) {
	var v videoWatcher
	v.start("a")
	pic := make([]byte, videoCoreSize)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 3000; i++ {
			pic[i%videoCoreSize]++
			v.frame(pic, 0, false)
		}
	}()
	b, last := make([]byte, videoSize), uint32(0)
	for last < 3000 {
		if v.next("a", b) == 0 {
			if first := binary.LittleEndian.Uint32(b[16:]); first != last+1 {
				t.Fatalf("a gap after %d: %d", last, first)
			}
			last = binary.LittleEndian.Uint32(b[12:])
		}
	}
	wg.Wait()
}

func TestVideoPut(t *testing.T) {
	if videoSizeV1 > videoSize {
		t.Fatal("ToolVideo got shorter")
	}
	s := videoShot{flags: 5}
	mem := bytes.Repeat([]byte{0xEE}, videoSize+32)
	s.put(mem[:videoSizeV1], 3)
	if binary.LittleEndian.Uint32(mem) != videoSizeV1 || mem[24] != 3 || mem[videoSizeV1] != 0xEE {
		t.Fatal("an old tool")
	}
	s.put(mem, 0) // a later tool: the size tells what was written
	if binary.LittleEndian.Uint32(mem) != videoSize || mem[videoSize] != 0xEE {
		t.Fatal("a later tool")
	}
}

func BenchmarkVideoFrame(b *testing.B) {
	var v videoWatcher
	v.start("a")
	pic := make([]byte, videoCoreSize)
	for i := range b.N {
		pic[i%videoBank]++
		v.frame(pic, 0, false)
	}
}
