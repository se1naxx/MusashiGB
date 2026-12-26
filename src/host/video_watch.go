package main

import (
	"encoding/binary"
	"sync"
	"sync/atomic"
)

// A tool watches what the picture is made of (ToolHost.video_watch and
// video_next): tiles, maps, sprites, colors and the screen registers.
//
// The main thread records right after every frame it runs, so a slow PC
// slows the game and the record together: no frame runs without being
// recorded. The tool takes the records when it has time. When it is
// late, the oldest pictures are dropped, but what changed in them is
// added to the next record, with the number of dropped frames.
//
// Nothing is recorded while no tool watches.

const (
	videoParam   = -1
	videoNoGame  = -2
	videoOldCore = -3
	videoEmpty   = -4
	videoOff     = -5
	videoBusy    = -6

	videoColor   = 1
	videoStopped = 2
	videoLink    = 4
	videoFirst   = 8
	videoCompare = 16

	videoCoreSize = 0x412C // EMU_VIDEO_SIZE (sdk/emu_plugin.h)
	videoTiles    = 384    // in one bank
	videoCells    = 2048   // two maps of 32 x 32
	videoMapAt    = videoTiles * 16
	videoBank     = 0x2000
	videoTileBits = 2 * videoTiles / 8
	videoCellBits = videoCells / 8
	videoMarkSize = videoTileBits + 2*videoCellBits
	videoHead     = 32 // eight uint32, see put
	videoSize     = videoHead + videoMarkSize + videoCoreSize
	videoSizeV1   = 0x43AC // the first ToolVideo: a tool always has room for this

	videoKeep = 60 // pictures that wait for the tool
)

type videoShot struct {
	flags, game uint32
	seq, first  uint32 // the marks are what changed in the frames first..seq
	lost        uint32 // pictures dropped just before this one
	marks       [videoMarkSize]byte
	data        [videoCoreSize]byte
}

type videoWatcher struct {
	game atomic.Uint32 // goes up when a ROM or a state is loaded, and on a reset (Plugin.Call)
	on   atomic.Bool   // the main thread looks at this first: no cost while nobody watches

	mu      sync.Mutex
	owner   any
	idle    int32 // why there is nothing to take: videoEmpty, videoNoGame, videoOldCore
	seq     uint32
	ring    []videoShot
	head, n int
	prev    *videoShot // the last record, kept apart from the ring
}

var videos videoWatcher

// start begins the record for one tool. Again by the same tool: from
// the beginning.
func (v *videoWatcher) start(owner any) int32 {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.owner != nil && v.owner != owner {
		return videoBusy
	}
	v.wipe()
	if v.ring == nil {
		v.ring = make([]videoShot, videoKeep)
	}
	v.owner, v.idle = owner, videoEmpty
	v.on.Store(true)
	return 0
}

// stop ends the record and clears it. Only the tool that watches can.
func (v *videoWatcher) stop(owner any) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.owner == nil || v.owner != owner {
		return
	}
	v.on.Store(false)
	v.wipe()
	v.owner, v.ring = nil, nil
}

func (v *videoWatcher) wipe() {
	clear(v.ring)
	v.head, v.n = 0, 0
	if v.prev != nil {
		*v.prev = videoShot{}
		v.prev = nil
	}
}

// none says why there are no records now. Main thread.
func (v *videoWatcher) none(why int32) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if why == videoNoGame {
		v.wipe() // the game was closed
	}
	v.idle = why
}

// frame records one frame. data has videoCoreSize bytes. With onlyNew a
// record equal to the last one is left out (the game is stopped).
func (v *videoWatcher) frame(data []byte, flags uint32, onlyNew bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.owner == nil || len(data) != videoCoreSize {
		return
	}
	v.idle = videoEmpty
	game := v.game.Load()
	if v.prev != nil && v.prev.game != game {
		v.wipe() // never mixed with what was before
	}
	if onlyNew && v.prev != nil && v.prev.flags == flags && string(v.prev.data[:]) == string(data) {
		return
	}
	v.seq++
	if v.n == len(v.ring) {
		old := &v.ring[v.head]
		v.head = (v.head + 1) % len(v.ring)
		v.n--
		next := &v.ring[v.head]
		next.first = old.first
		next.lost += old.lost + 1
		next.flags |= old.flags & videoFirst
		for i, b := range old.marks {
			next.marks[i] |= b
		}
	}
	s := &v.ring[(v.head+v.n)%len(v.ring)]
	v.n++
	*s = videoShot{flags: flags | videoCompare, game: game, seq: v.seq, first: v.seq}
	copy(s.data[:], data)
	if v.prev == nil {
		s.flags |= videoFirst
		v.prev = new(videoShot)
	} else {
		videoMark(&s.marks, v.prev.data[:], data)
	}
	v.prev.game, v.prev.flags = game, flags
	copy(v.prev.data[:], data)
}

// videoMark sets a bit for each tile (two banks of 384), each map cell
// and each cell attribute (color mode, bank 1) that differs.
func videoMark(m *[videoMarkSize]byte, a, b []byte) {
	for bank := range 2 {
		at := bank * videoBank
		for t := range videoTiles {
			p := at + t*16
			if string(a[p:p+16]) != string(b[p:p+16]) {
				i := bank*videoTiles + t
				m[i/8] |= 1 << (i % 8)
			}
		}
		at += videoMapAt
		bits := m[videoTileBits+bank*videoCellBits:]
		for c := range videoCells {
			if a[at+c] != b[at+c] {
				bits[c/8] |= 1 << (c % 8)
			}
		}
	}
}

// next gives the oldest record to the tool that watches.
func (v *videoWatcher) next(owner any, to []byte) int32 {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.owner == nil || v.owner != owner {
		return videoOff
	}
	if v.n == 0 {
		return v.idle
	}
	s := &v.ring[v.head]
	s.put(to, uint32(v.n-1))
	*s = videoShot{}
	v.head = (v.head + 1) % len(v.ring)
	v.n--
	return 0
}

// put writes the record into the tool's ToolVideo, as much as the tool
// has room for: a tool built with a shorter ToolVideo keeps working.
func (s *videoShot) put(to []byte, left uint32) {
	n := min(len(to), videoSize)
	for i, x := range [8]uint32{uint32(n), s.flags, s.game, s.seq, s.first, s.lost, left, 0} {
		binary.LittleEndian.PutUint32(to[i*4:], x)
	}
	copy(to[videoHead:n], s.marks[:])
	copy(to[videoHead+videoMarkSize:n], s.data[:])
}
