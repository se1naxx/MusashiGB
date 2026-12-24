package main

import (
	"bytes"
	"os"
	"sync/atomic"
	"time"
)

// A tool talks infrared with the game in this window (ToolHost.talk_light,
// 2026-12-24). The rules of each game live in the tool, so a new game
// does not need a new MusashiGB. The contract is sdk/tool_plugin.h.
//
// The tool's thread asks (lightDesk.ask) and waits. The main thread
// does the work between two frames:
//
//	waiting -> armed -> talking -> answered
//	                 \-> cancelled
//
// Armed: frames run through the core's "run until the light changes"
// port, so the talk begins at the very moment the game turns its light
// on. Held: the game was read, put back as it was, and stays paused
// until the tool comes back with the other side's data.

const (
	lightCart = 1 // cartridge port (HuC-1 / HuC-3)
	lightCGB  = 2 // console port ($FF56)
)

// Answers. 0 and up are the tool's own (what its talk function said).
const (
	lightRead   = 0 // put back as it was
	lightCommit = 1 // keep the result
	lightHold   = 2 // put back, stay paused, wait for the next talk

	lightFormat    = -1
	lightNoGame    = -2
	lightNoIR      = -3
	lightNoLight   = -4 // armed, but the game showed no light in time
	lightBroken    = -5 // the talk failed; put back as it was
	lightBusy      = -6
	lightTimeout   = -7 // the main loop did not take it
	lightNoBackup  = -8
	lightCancelled = -9
	lightChanged   = -10 // the held game is gone or was changed
)

const (
	lightArmMax  = 60 * time.Second
	lightTalkMax = 10 * time.Second // game time
	lightHoldMax = 180 * time.Second

	lightFrameT = 70224   // T-cycles in one frame
	lightHz     = 4194304 // T-cycles in one second
)

type lightReq struct {
	port   int
	resume bool
	arm    time.Duration // 0: talk at once
	limit  time.Duration
	hold   time.Duration
	talk   func(*lightLine) int32
	state  int32
	stop   chan struct{}
	done   chan int32
}

// lightCore is the running game as the talk needs it.
type lightCore struct {
	ready  func(port int) int32
	run    func(port, maxT, light int) (elapsed, out int)
	free   func(port int) // no light from outside any more
	save   func() []byte
	load   func([]byte)
	letgo  func() // no button is held during a talk
	backup func() (string, error)
	quiet  func() // throw away the sound of the talk
	pause  func(bool)
	paused func() bool
	log    func(string, ...interface{})
}

// lightLine is what the talk function sees.
type lightLine struct {
	core *lightCore
	port int
	left int64 // T-cycles until the limit
	idle int
	dead bool
}

// run shows light and advances until the game's light changes or maxT
// passed. maxT 0 only looks. -1: over the limit or stopped.
func (l *lightLine) run(maxT, light int) (int, int) {
	if l.dead || maxT < 0 {
		return -1, 0
	}
	if l.left <= 0 {
		l.dead = true
		return -1, 0
	}
	if int64(maxT) > l.left {
		maxT = int(l.left)
	}
	if light != 0 {
		light = 1
	}
	el, out := l.core.run(l.port, maxT, light)
	l.left -= int64(el)
	if el > 0 || maxT == 0 {
		l.idle = 0
	} else if l.idle++; l.idle > 8 { // debugger stop
		l.dead = true
		return -1, out
	}
	return el, out
}

type lightDesk struct {
	busy    *int32 // shared with the letters: one at a time
	pending atomic.Pointer[lightReq]
	current atomic.Pointer[lightReq]
	release int32 // cancel asked while a game is held
	closed  int32

	// main thread only
	armed *lightReq
	held  struct {
		on    bool
		port  int
		state []byte
		until time.Time
	}
}

var lights = lightDesk{busy: &letters.busy}

// ask is called on a thread of the tool and returns with the answer.
func (d *lightDesk) ask(r *lightReq, take time.Duration) int32 {
	if (r.port != lightCart && r.port != lightCGB) || r.talk == nil ||
		r.arm < 0 || r.arm > lightArmMax || r.limit <= 0 || r.limit > lightTalkMax ||
		r.hold < 0 || r.hold > lightHoldMax {
		return lightFormat
	}
	if !atomic.CompareAndSwapInt32(d.busy, 0, 1) {
		return lightBusy
	}
	defer atomic.StoreInt32(d.busy, 0)
	if atomic.LoadInt32(&d.closed) != 0 {
		return lightBusy
	}
	r.stop = make(chan struct{}, 1)
	r.done = make(chan int32, 1)
	d.current.Store(r)
	defer d.current.Store(nil)
	if atomic.LoadInt32(&d.closed) != 0 { // closed in between
		return lightBusy
	}
	d.pending.Store(r)
	give := func(why int32) int32 {
		for {
			s := atomic.LoadInt32(&r.state)
			if s == lightTalking {
				return <-r.done // already talking: the real answer
			}
			if atomic.CompareAndSwapInt32(&r.state, s, lightDropped) {
				d.pending.CompareAndSwap(r, nil)
				return why
			}
		}
	}
	late := time.NewTimer(take)
	defer late.Stop()
	select {
	case c := <-r.done:
		return c
	case <-r.stop:
		return give(lightCancelled)
	case <-late.C:
	}
	if atomic.CompareAndSwapInt32(&r.state, lightWaiting, lightDropped) {
		d.pending.CompareAndSwap(r, nil)
		return lightTimeout
	}
	late.Reset(r.arm)
	select {
	case c := <-r.done:
		return c
	case <-r.stop:
		return give(lightCancelled)
	case <-late.C:
		return give(lightNoLight)
	}
}

const (
	lightWaiting int32 = iota
	lightArmed
	lightTalking
	lightDropped
)

// cancel ends the arming or the hold. Any thread.
func (d *lightDesk) cancel() {
	atomic.StoreInt32(&d.release, 1)
	if r := d.current.Load(); r != nil {
		select {
		case r.stop <- struct{}{}:
		default:
		}
	}
}

// close refuses new talks (host exit).
func (d *lightDesk) close() {
	atomic.StoreInt32(&d.closed, 1)
	d.cancel()
}

// tick runs on the main thread in every round of the main loop.
func (d *lightDesk) tick(c *lightCore, now time.Time) {
	release := atomic.SwapInt32(&d.release, 0) != 0
	if d.held.on {
		switch {
		case !c.paused(): // the user went on, or opened another game
			d.letGo()
		case release || now.After(d.held.until):
			d.letGo()
			c.pause(false)
		}
	}
	if a := d.armed; a != nil && atomic.LoadInt32(&a.state) != lightArmed {
		d.armed = nil
		c.free(a.port)
	}
	r := d.pending.Swap(nil)
	if r == nil {
		return
	}
	if r.resume {
		if !d.take(r) {
			return
		}
		same := d.held.on && d.held.port == r.port && bytes.Equal(c.save(), d.held.state)
		if d.held.on {
			d.letGo()
			if !same {
				c.pause(false)
			}
		}
		if !same {
			r.done <- lightChanged
			return
		}
		c.pause(false)
		d.talk(r, c, now)
		return
	}
	code := int32(lightBusy)
	if !d.held.on {
		code = c.ready(r.port)
	}
	if code != 0 || r.arm == 0 {
		if d.take(r) {
			if code != 0 {
				r.done <- code
			} else {
				d.talk(r, c, now)
			}
		}
		return
	}
	if atomic.CompareAndSwapInt32(&r.state, lightWaiting, lightArmed) {
		d.armed = r
	}
}

func (d *lightDesk) take(r *lightReq) bool {
	return atomic.CompareAndSwapInt32(&r.state, lightWaiting, lightTalking) ||
		atomic.CompareAndSwapInt32(&r.state, lightArmed, lightTalking)
}

func (d *lightDesk) letGo() {
	d.held.on, d.held.state = false, nil
}

// frame runs one frame in place of emu_run_frame while a talk is
// armed; false when none is. The frame ends early with a talk.
func (d *lightDesk) frame(c *lightCore, now time.Time) bool {
	r := d.armed
	if r == nil || atomic.LoadInt32(&r.state) != lightArmed {
		return false
	}
	if code := c.ready(r.port); code != 0 { // the game was changed
		d.armed = nil
		if d.take(r) {
			r.done <- code
		}
		return false
	}
	for t, idle := 0, 0; t < lightFrameT; {
		el, out := c.run(r.port, lightFrameT-t, 0)
		if out != 0 {
			d.armed = nil
			if d.take(r) {
				d.talk(r, c, now)
			} else {
				c.free(r.port)
			}
			break
		}
		if t += el; el > 0 {
			idle = 0
		} else if idle++; idle > 8 { // debugger stop: the caller sees it
			break
		}
	}
	return true
}

// talk has the whole conversation in one go. Only lightCommit keeps
// what it did to the game.
func (d *lightDesk) talk(r *lightReq, c *lightCore, now time.Time) {
	code := int32(lightBroken)
	defer func() { r.done <- code }()
	before := c.save()
	if before == nil {
		code = lightBusy
		c.free(r.port)
		return
	}
	bak, err := c.backup()
	if err != nil {
		c.log("light: backup failed: %v", err)
		code = lightNoBackup
		c.free(r.port)
		return
	}
	line := &lightLine{core: c, port: r.port, left: int64(r.limit) * lightHz / int64(time.Second)}
	c.letgo()
	said := r.talk(line)
	c.free(r.port)
	if !line.dead && (said == lightRead || said == lightCommit || said == lightHold) {
		code = said
	}
	if code == lightHold && atomic.LoadInt32(&d.release) != 0 {
		code = lightCancelled // stopped during the talk: do not hold
	}
	c.log("light: port %d, the tool said %d, answer %d", r.port, said, code)
	if code != lightCommit {
		c.load(before)
		if bak != "" {
			os.Remove(bak) // nothing changed
		}
	}
	c.quiet()
	if code == lightHold {
		d.held.on, d.held.port, d.held.until = true, r.port, now.Add(r.hold)
		d.held.state = c.save() // after load: a clock may have moved
		c.pause(true)
	}
}

// waiting tells whether Esc should end a talk (armed or held).
func (d *lightDesk) waiting() bool { return d.held.on || d.armed != nil }
