package main

import (
	"bytes"
	"testing"
)

// irPeer is a made-up receiving game (no ROM): it speaks the receiver's
// side with the same light code, on its own goroutine. Time moves only
// inside run, like in the core.
type irPeer struct {
	ask   chan [2]int // maxT, led
	reply chan [2]int // elapsed, light
	quit  chan struct{}
	req   [2]int
	spent int
	light int
}

func newIRPeer(game func(w *irWire)) *irPeer {
	p := &irPeer{ask: make(chan [2]int), reply: make(chan [2]int), quit: make(chan struct{})}
	w := &irWire{run: func(maxT, led int) (int, int) {
		select {
		case p.ask <- [2]int{maxT, led}:
		case <-p.quit:
			select {} // the test is over
		}
		r := <-p.reply
		return r[0], r[1]
	}}
	go func() {
		game(w)
		w.led = 0
		for {
			w.wait(100000)
		}
	}()
	p.req = <-p.ask
	return p
}

func (p *irPeer) resume() {
	p.reply <- [2]int{p.spent, p.light}
	p.spent, p.req = 0, <-p.ask
}

func (p *irPeer) run(maxT, light int) (int, int) {
	led, t := p.req[1], 0
	if light != p.light {
		p.light = light
		p.resume()
	}
	for t < maxT && p.req[1] == led {
		d := p.req[0] - p.spent
		if d > maxT-t {
			d = maxT - t
		}
		p.spent, t = p.spent+d, t+d
		if p.spent >= p.req[0] {
			p.resume()
		}
	}
	return t, p.req[1]
}

// irGame receives like KISS MAIL does. got is filled when it has ended.
func irGame(name string, drop int, got *[]byte) func(w *irWire) {
	return func(w *irWire) {
		var letter []byte
		for {
			if !w.answer() {
				return
			}
			if w.readByte() != 'H' || w.readByte() != 'u' {
				return
			}
			o := w.readSum(8)
			if o == nil {
				return
			}
			switch o[1] {
			case 0x08:
				if !w.call() {
					return
				}
				w.sendSum([]byte(name))
			case 0x0B:
				n := int(o[6])
				if drop > 0 && n == irLetterSize {
					n = drop // gives up in the middle
				}
				b := make([]byte, 0, n)
				var s byte
				for i := 0; i <= int(o[6]); i++ {
					if i == n && n != int(o[6]) {
						return
					}
					c := w.readByte()
					if c < 0 {
						return
					}
					b, s = append(b, byte(c)), s+byte(c)
				}
				if s != 0 {
					return
				}
				w.sendByte(b[len(b)-1])
				if n == irLetterSize {
					letter = b[:n]
				}
			case 0x00:
				*got = letter
				return
			}
		}
	}
}

func irTestLetter() []byte {
	b := make([]byte, irLetterSize)
	for i := range b {
		b[i] = byte(i*37 + 11)
	}
	return b
}

func TestIRSendLetter(t *testing.T) {
	var got []byte
	p := newIRPeer(irGame("\x00KISS-MAIL", 0, &got))
	if err := irSendLetter(p.run, irTestLetter()); err != nil {
		t.Fatal(err)
	}
	close(p.quit)
	if !bytes.Equal(got, irTestLetter()) {
		t.Errorf("the letter changed on the way: % X", got)
	}
}

func TestIRSendLetterRefused(t *testing.T) {
	var got []byte
	for _, c := range []struct {
		what string
		game func(w *irWire)
		want error
	}{
		{"nobody answers", func(w *irWire) {}, errIRNotWaiting},
		{"another program", irGame("\x00KISS-GAME", 0, &got), errIRNotMail},
		{"gives up in the middle", irGame("\x00KISS-MAIL", 70, &got), errIRBroken},
	} {
		p := newIRPeer(c.game)
		if err := irSendLetter(p.run, irTestLetter()); err != c.want {
			t.Errorf("%s: %v, want %v", c.what, err, c.want)
		}
		close(p.quit)
	}
	if got != nil {
		t.Error("a refused letter must not arrive")
	}
}

// A core stopped by the debugger returns 0 at once; that must end.
func TestIRSendLetterStopped(t *testing.T) {
	if err := irSendLetter(func(int, int) (int, int) { return 0, 0 }, irTestLetter()); err != errIRStopped {
		t.Error(err)
	}
}

// irSender sends like KISS MAIL does ("そうしんする").
func irSender(name string, letter []byte, stopAt int) func(w *irWire) {
	return func(w *irWire) {
		if !w.call() {
			return
		}
		w.order(irOrders[0])
		if !w.answer() || w.readSum(irNameSize) == nil {
			return
		}
		if w.give(irOrders[1], []byte(name)) != nil {
			return
		}
		if stopAt > 0 {
			if w.call() {
				w.order(irOrders[2])
				for _, c := range letter[:stopAt] {
					w.sendByte(c)
				}
			}
			return
		}
		if w.give(irOrders[2], letter) == nil && w.call() {
			w.order(irOrders[3])
		}
	}
}

func TestIRTakeLetter(t *testing.T) {
	for _, c := range []struct {
		what string
		game func(w *irWire)
		want error
	}{
		{"a letter", irSender("\x01KISS-MAIL", irTestLetter(), 0), nil},
		{"nobody sends", func(w *irWire) {}, errIRNotWaiting},
		{"another program", irSender("\x01KISS-GAME", irTestLetter(), 0), errIRNotMail},
		{"gives up in the middle", irSender("\x01KISS-MAIL", irTestLetter(), 70), errIRBroken},
		{"another start mark", func(w *irWire) {
			if w.call() {
				w.sendByte('I')
				w.sendByte('R')
			}
		}, errIRNotMail},
	} {
		p := newIRPeer(c.game)
		got, err := irTakeLetter(p.run)
		close(p.quit)
		if err != c.want {
			t.Errorf("%s: %v, want %v", c.what, err, c.want)
		}
		if (err == nil) != bytes.Equal(got, irTestLetter()) || (err != nil && got != nil) {
			t.Errorf("%s: wrong letter", c.what)
		}
	}
	if _, err := irTakeLetter(func(int, int) (int, int) { return 0, 0 }); err != errIRStopped {
		t.Error(err)
	}
}
