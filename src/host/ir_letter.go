package main

import "errors"

// Handing a KISS MAIL letter to the game in this window (2026-12-23,
// Rico: "take Hotaru's data into the emulated ROM").
//
// Hotaru receives a letter from a real Game Boy. USB is too slow to
// relay the light itself, so the letter waits in Hotaru and this code
// then plays the sending Game Boy: it holds a new conversation with
// the emulated cartridge over the core's cartridge IR port
// (emu_ir_run). The game sees ordinary light and does the rest itself;
// nothing is written into its memory from outside.
//
// The conversation takes about 0.6 s of game time. It is run in one go
// between two frames, so the caller can put the game back as it was
// when the letter does not get through.

const (
	irLetterSize = 153 // title 17 + 8 lines of 17 characters
	irNameSize   = 10  // 0 or 1, then "KISS-MAIL"
)

var (
	errIRNotWaiting = errors.New("the game is not waiting for a letter")
	errIRNotMail    = errors.New("the game is not in KISS MAIL")
	errIRBroken     = errors.New("the conversation broke off")
	errIRStopped    = errors.New("the core stopped")
)

// Light lengths in microseconds. The game counts light + dark in steps
// of about 8.6 us: 15 or more is a 1, 26 or more is a separator. The
// first group follows from that; the waits below were chosen by trial
// and are the same as in Hotaru's Uno sketch.
const (
	irOn   = 50
	irZero = 58
	irOne  = 145
	irEnd  = 260
	irMid  = 140 // 0 = 110, 1 = 171, separator = 291 as the game sends them
	irSync = 230
	irGap  = 205

	irTurn  = 150
	irTail  = 200
	irNod   = 220
	irReady = 250
	irNext  = 400
	irReply = 2300 // the game waits this long for an answer
	irAgain = 2600

	irSteady = 6 // answers in a row before the conversation goes on
	// Calls without that before giving up. The game answers within a
	// few calls when it waits; this is about one second of game time.
	irCalls = 120
	// Unanswered calls after the end that prove the game has finished
	// (it answers at least every other one while it waits).
	irEndCalls = 8
	// A KISS MAIL sender gives four orders.
	irMaxOrders = 6
)

// irWire is one end of the infrared light: led is ours, seen is the
// game's. Time only passes while the core runs.
type irWire struct {
	run  func(maxT, light int) (elapsed, out int)
	led  int
	seen int
	now  int64 // T-cycles
	idle int
	dead bool // the core no longer moves (debugger stop)
	nod  bool // the game's light was on since this was cleared
	lost bool // a byte went out without the game's nod
}

func irT(us int) int64 { return int64(us) * 4194304 / 1000000 }

func (w *irWire) step(max int64) {
	el, out := w.run(int(max), w.led)
	w.now += int64(el)
	w.seen = out
	if out != 0 {
		w.nod = true
	}
	if el > 0 {
		w.idle = 0
	} else if w.idle++; w.idle > 8 {
		w.dead = true
	}
}

func (w *irWire) wait(us int) {
	for end := w.now + irT(us); w.now < end && !w.dead; {
		w.step(end - w.now)
	}
}

func (w *irWire) waitFor(want, us int) bool {
	for end := w.now + irT(us); w.seen != want; {
		if w.now >= end || w.dead {
			return false
		}
		w.step(end - w.now)
	}
	return true
}

func (w *irWire) light(us int) { w.led = 1; w.wait(us); w.led = 0 }

func (w *irWire) pulse(dark int) { w.light(irOn); w.wait(dark) }

func (w *irWire) bits(v byte) {
	for i := 0; i < 8; i, v = i+1, v<<1 {
		if v&0x80 != 0 {
			w.pulse(irOne)
		} else {
			w.pulse(irZero)
		}
	}
}

// us since t (T-cycles), and the new t.
func (w *irWire) since(t *int64) int {
	d := (w.now - *t) * 1000000 / 4194304
	*t = w.now
	return int(d)
}

// ---- greeting: whole bytes, not acknowledged one by one ----

func (w *irWire) sendHello(v byte) {
	w.wait(irTurn)
	w.bits(v)
	w.pulse(irEnd)
	w.pulse(0)
}

func (w *irWire) readHello(first int) int {
	if !w.waitFor(1, first) || !w.waitFor(0, 400) {
		return -1
	}
	e, n, v := w.now, 0, 0
	for {
		if !w.waitFor(1, 400) || !w.waitFor(0, 200) {
			return -1
		}
		p := w.since(&e)
		if p >= irSync {
			if n >= 8 {
				return v & 0xFF
			}
			return -1
		}
		if n++; n > 9 {
			return -1
		}
		v <<= 1
		if p >= irMid {
			v |= 1
		}
	}
}

// call greets the game until it answers steadily: AA -> 55, C3 -> 3C.
func (w *irWire) call() bool {
	ok := 0
	for i := 0; i < irCalls && !w.dead; i++ {
		w.sendHello(0xAA)
		if w.readHello(irReply) != 0x55 {
			continue // the game answers every other call
		}
		if ok++; ok < irSteady {
			w.wait(irAgain)
			continue
		}
		w.sendHello(0xC3)
		if w.readHello(irReply) == 0x3C {
			return true
		}
	}
	return false
}

// answer is the other side of call, for the reply to a question.
func (w *irWire) answer() bool {
	for i := 0; i < irCalls && !w.dead; i++ {
		if w.readHello(6000) != 0xAA {
			continue
		}
		w.sendHello(0x55)
		if w.readHello(3000) != 0xC3 {
			continue
		}
		w.sendHello(0x3C)
		w.wait(irTail)
		return true
	}
	return false
}

// ---- contents: every byte is acknowledged with a light ----

func (w *irWire) sendByte(v byte) {
	if w.lost {
		return
	}
	w.nod = false
	w.light(irNod)
	w.wait(irReady)
	if !w.nod {
		w.lost = true // the game has given up; it says so on its screen
		return
	}
	w.bits(v)
	w.pulse(0)
	w.wait(irNext)
}

func (w *irWire) readByte() int {
	if !w.waitFor(1, 6000) {
		return -1
	}
	w.light(irNod)
	if !w.waitFor(0, 1000) {
		return -1
	}
	e, n, v, first := w.now, 0, 0, 1500
	for w.waitFor(1, first) && w.waitFor(0, 110) {
		p := w.since(&e)
		if n > 0 && p >= irGap {
			return -1 // one light was missed
		}
		v <<= 1
		if p >= irMid {
			v |= 1
		}
		n, first = n+1, 260
	}
	if n < 8 || n > 9 {
		return -1
	}
	return v & 0xFF
}

// sendSum sends b and the byte that makes the sum 0, and returns it.
func (w *irWire) sendSum(b []byte) byte {
	var s byte
	for _, c := range b {
		w.sendByte(c)
		s += c
	}
	w.sendByte(-s)
	return -s
}

func (w *irWire) readSum(n int) []byte {
	b, s := make([]byte, 0, n), byte(0)
	for i := 0; i <= n; i++ {
		c := w.readByte()
		if c < 0 {
			return nil
		}
		b, s = append(b, byte(c)), s+byte(c)
	}
	if s != 0 {
		return nil
	}
	return b[:n]
}

func (w *irWire) order(o [8]byte) {
	w.sendByte('H')
	w.sendByte('u')
	w.sendSum(o[:])
}

// The four orders of a KISS MAIL sender (F A L H E D C B), as the game
// itself sends them. 08 asks for bytes, 0B hands bytes over, 00 ends.
// The first one reads the name from the place the second one writes
// to: when "KISS-MAIL" is there, the other side is laid out the same.
var irOrders = [4][8]byte{
	{0x30, 0x08, 0xD5, 0xC6, 0x00, 0xC4, irNameSize, 0},
	{0x30, 0x0B, 0x00, 0xC4, 0xD5, 0xC6, irNameSize, 0},
	{0x30, 0x0B, 0x00, 0xC6, 0x00, 0xC6, irLetterSize, 0x8B},
	{0x30, 0x00, 0x00, 0xC6, 0x00, 0xC6, irLetterSize, 0x8B},
}

func (w *irWire) give(o [8]byte, data []byte) error {
	if !w.call() {
		return errIRBroken
	}
	w.order(o)
	if s := w.sendSum(data); w.readByte() != int(s) {
		return errIRBroken
	}
	return nil
}

// irSendLetter hands one letter to the game. run is emu_ir_run.
func irSendLetter(run func(maxT, light int) (elapsed, out int), letter []byte) error {
	if len(letter) != irLetterSize {
		return errIRBroken
	}
	w := &irWire{run: run}
	err := w.sendLetter(letter)
	if w.dead {
		return errIRStopped
	}
	return err
}

func (w *irWire) sendLetter(letter []byte) error {
	if !w.call() {
		return errIRNotWaiting
	}
	w.order(irOrders[0])
	if !w.answer() {
		return errIRNotMail
	}
	who := w.readSum(irNameSize)
	if who == nil {
		return errIRBroken
	}
	if string(who[1:]) != "KISS-MAIL" {
		return errIRNotMail
	}
	if err := w.give(irOrders[1], []byte("\x01KISS-MAIL")); err != nil {
		return err
	}
	if err := w.give(irOrders[2], letter); err != nil {
		return err
	}
	if !w.call() {
		return errIRBroken
	}
	w.order(irOrders[3])
	if w.lost {
		return errIRBroken
	}
	// The game has checked the letter already (the answer in give).
	// Now see that it has really ended: a game that missed the last
	// order goes back to waiting and still answers a call.
	w.wait(irAgain)
	for i := 0; i < irEndCalls && !w.dead; i++ {
		w.sendHello(0xAA)
		if w.readHello(irReply) == 0x55 {
			return errIRBroken
		}
	}
	return nil
}

// irTakeLetter is the other direction: the game in this window sends
// (KISS MAIL, "そうしんする") and we play the Game Boy that receives.
// Nothing is changed in the game: it ends its own sending normally.
func irTakeLetter(run func(maxT, light int) (elapsed, out int)) ([]byte, error) {
	w := &irWire{run: run}
	letter, err := w.takeLetter()
	if w.dead {
		return nil, errIRStopped
	}
	return letter, err
}

func (w *irWire) takeLetter() ([]byte, error) {
	var letter []byte
	named := false
	broken := errIRNotWaiting // until the first answer
	for step := 0; step < irMaxOrders; step++ {
		if !w.answer() {
			return nil, broken
		}
		broken = errIRBroken
		if w.readByte() != 'H' || w.readByte() != 'u' {
			return nil, errIRNotMail // another start mark (GB Link says IR)
		}
		o := w.readSum(8)
		if o == nil {
			return nil, errIRBroken
		}
		n := int(o[6])
		switch {
		case o[1] == 0x00: // end
			if letter == nil {
				return nil, errIRNotMail
			}
			w.wait(5000)
			return letter, nil
		case o[1] == 0x08 && n == irNameSize: // "what are you running?"
			if !w.call() {
				return nil, errIRBroken
			}
			w.sendSum([]byte("\x00KISS-MAIL"))
			if w.lost {
				return nil, errIRBroken
			}
		case o[1] == 0x0B && (n == irNameSize || n == irLetterSize):
			b := w.readSum(n)
			if b == nil {
				return nil, errIRBroken
			}
			if n == irNameSize {
				if string(b[1:]) != "KISS-MAIL" {
					return nil, errIRNotMail
				}
				named = true
			} else if !named {
				return nil, errIRNotMail
			} else {
				letter = b
			}
			var s byte
			for _, c := range b {
				s += c
			}
			w.sendByte(-s) // "it adds up"
			if w.lost {
				return nil, errIRBroken
			}
		default:
			return nil, errIRNotMail // a file from the KISS menu, for example
		}
	}
	return nil, errIRBroken
}
