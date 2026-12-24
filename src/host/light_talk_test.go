package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// fakeGame is a made-up game: it turns its light on after some time and
// then follows the light it sees. Its whole state is two numbers.
type fakeGame struct {
	t, on     int // time since the start, when the light goes on
	mark      byte
	pausedNow bool
	code      int32
	freed     int
	backups   []string
	backupErr error
	dir       string
	stuck     bool
}

func (g *fakeGame) core() *lightCore {
	return &lightCore{
		ready: func(int) int32 { return g.code },
		run: func(_, maxT, light int) (int, int) {
			if g.stuck {
				return 0, 0
			}
			if light != 0 {
				g.mark++ // a talk that reaches the game changes it
			}
			if g.t < g.on && g.t+maxT >= g.on {
				d := g.on - g.t
				g.t = g.on
				return d, 1
			}
			g.t += maxT
			out := 0
			if g.t >= g.on {
				out = 1
			}
			return maxT, out
		},
		free: func(int) { g.freed++ },
		save: func() []byte {
			return []byte{byte(g.t), byte(g.t >> 8), byte(g.t >> 16), g.mark}
		},
		load: func(b []byte) {
			g.t, g.mark = int(b[0])|int(b[1])<<8|int(b[2])<<16, b[3]
		},
		letgo: func() {},
		backup: func() (string, error) {
			if g.backupErr != nil {
				return "", g.backupErr
			}
			p := filepath.Join(g.dir, "b")
			g.backups = append(g.backups, p)
			return p, os.WriteFile(p, []byte("x"), 0644)
		},
		quiet:  func() {},
		pause:  func(on bool) { g.pausedNow = on },
		paused: func() bool { return g.pausedNow },
		log:    func(string, ...interface{}) {},
	}
}

func lightDeskForTest() *lightDesk { return &lightDesk{busy: new(int32)} }

// lightLoop is the main loop: it runs until the answer is there.
func lightLoop(d *lightDesk, g *fakeGame, r *lightReq) int32 {
	got := make(chan int32, 1)
	go func() { got <- d.ask(r, 2*time.Second) }()
	c := g.core()
	for {
		select {
		case code := <-got:
			return code
		default:
		}
		d.tick(c, time.Now())
		if !g.pausedNow && !d.frame(c, time.Now()) {
			g.t += lightFrameT
		}
		time.Sleep(time.Millisecond)
	}
}

func lightAnswer(say int32) func(*lightLine) int32 {
	return func(l *lightLine) int32 {
		if _, out := l.run(0, 0); out == 0 {
			return -100 // the talk must begin with the light on
		}
		l.run(1000, 1)
		return say
	}
}

func lightTestReq(say int32) *lightReq {
	return &lightReq{port: lightCGB, arm: 10 * time.Second, limit: time.Second, hold: time.Minute, talk: lightAnswer(say)}
}

func TestLightTalkAnswers(t *testing.T) {
	for _, c := range []struct {
		say, want int32
		changed   bool
		backup    bool
	}{
		{lightCommit, lightCommit, true, true},
		{lightRead, lightRead, false, false},
		{-3, lightBroken, false, false},
		{7, lightBroken, false, false},
	} {
		g := &fakeGame{on: 5*lightFrameT + 123, dir: t.TempDir()}
		d := lightDeskForTest()
		if got := lightLoop(d, g, lightTestReq(c.say)); got != c.want {
			t.Errorf("said %d: answer %d, want %d", c.say, got, c.want)
		}
		if changed := g.mark != 0; changed != c.changed {
			t.Errorf("said %d: game changed = %v", c.say, changed)
		}
		_, err := os.Stat(filepath.Join(g.dir, "b"))
		if (err == nil) != c.backup || len(g.backups) != 1 {
			t.Errorf("said %d: backup kept = %v, made %d", c.say, err == nil, len(g.backups))
		}
		if g.freed == 0 || g.pausedNow || d.waiting() {
			t.Errorf("said %d: not left clean", c.say)
		}
	}
}

func TestLightHoldAndResume(t *testing.T) {
	g := &fakeGame{on: 3*lightFrameT + 77, dir: t.TempDir()}
	d := lightDeskForTest()
	if c := lightLoop(d, g, lightTestReq(lightHold)); c != lightHold {
		t.Fatal("hold:", c)
	}
	if !g.pausedNow || !d.waiting() || g.mark != 0 || g.t != g.on {
		t.Fatal("not held where the light went on:", g.pausedNow, g.mark, g.t)
	}
	// A new talk does not push the held one away.
	if c := lightLoop(d, g, lightTestReq(lightCommit)); c != lightBusy {
		t.Error("new talk while held:", c)
	}
	r := lightTestReq(lightCommit)
	r.resume = true
	if c := lightLoop(d, g, r); c != lightCommit || g.pausedNow || g.mark == 0 {
		t.Error("resume:", c, g.pausedNow, g.mark)
	}
	// Nothing is held any more.
	r = lightTestReq(lightCommit)
	r.resume = true
	if c := lightLoop(d, g, r); c != lightChanged {
		t.Error("resume without hold:", c)
	}
}

func TestLightHoldEnds(t *testing.T) {
	for name, end := range map[string]func(*lightDesk, *fakeGame){
		"cancel":  func(d *lightDesk, g *fakeGame) { d.cancel() },
		"user":    func(d *lightDesk, g *fakeGame) { g.pausedNow = false },
		"time":    func(d *lightDesk, g *fakeGame) { d.held.until = time.Now().Add(-time.Second) },
		"changed": func(d *lightDesk, g *fakeGame) { g.mark = 9 },
	} {
		g := &fakeGame{on: 1000, dir: t.TempDir()}
		d := lightDeskForTest()
		if c := lightLoop(d, g, lightTestReq(lightHold)); c != lightHold {
			t.Fatal(name, c)
		}
		end(d, g)
		mark := g.mark
		r := lightTestReq(lightCommit)
		r.resume = true
		if c := lightLoop(d, g, r); c != lightChanged || g.pausedNow || g.mark != mark {
			t.Errorf("%s: answer %d, paused %v", name, c, g.pausedNow)
		}
	}
}

// A cancel that comes during the talk must not leave a hold behind the
// tool's back: the answer says so. A finished exchange stays.
func TestLightCancelDuringTalk(t *testing.T) {
	for _, c := range []struct{ say, want int32 }{
		{lightHold, lightCancelled},
		{lightCommit, lightCommit},
		{lightRead, lightRead},
	} {
		g := &fakeGame{on: 1000, dir: t.TempDir()}
		d := lightDeskForTest()
		r := lightTestReq(0)
		r.talk = func(l *lightLine) int32 {
			l.run(1000, 1)
			d.cancel()
			return c.say
		}
		if got := lightLoop(d, g, r); got != c.want || g.pausedNow || d.held.on {
			t.Errorf("said %d: answer %d, paused %v", c.say, got, g.pausedNow)
		}
		if kept := g.mark != 0; kept != (c.want == lightCommit) {
			t.Errorf("said %d: game changed = %v", c.say, kept)
		}
		// The next talk is not touched by the old cancel.
		if got := lightLoop(d, g, lightTestReq(lightHold)); got != lightHold || !g.pausedNow {
			t.Errorf("after %d: answer %d", c.say, got)
		}
	}
}

func TestLightRefused(t *testing.T) {
	never := func(*lightLine) int32 { t.Error("must not talk"); return lightCommit }
	g := &fakeGame{on: 1 << 40, dir: t.TempDir()}
	d := lightDeskForTest()

	for _, bad := range []*lightReq{
		{port: 3, limit: time.Second, talk: never},
		{port: lightCGB, limit: time.Second},
		{port: lightCGB, talk: never},
		{port: lightCGB, limit: lightTalkMax + 1, talk: never},
		{port: lightCGB, limit: time.Second, arm: lightArmMax + 1, talk: never},
		{port: lightCGB, limit: time.Second, hold: lightHoldMax + 1, talk: never},
	} {
		if c := d.ask(bad, time.Second); c != lightFormat {
			t.Error("format:", c)
		}
	}
	// No light in time.
	if c := lightLoop(d, g, &lightReq{port: lightCGB, arm: 20 * time.Millisecond, limit: time.Second, talk: never}); c != lightNoLight {
		t.Error("no light:", c)
	}
	d.tick(g.core(), time.Now())
	if d.waiting() {
		t.Error("still armed")
	}
	// The main loop does not run.
	if c := d.ask(&lightReq{port: lightCGB, arm: time.Second, limit: time.Second, talk: never}, 5*time.Millisecond); c != lightTimeout {
		t.Error("timeout:", c)
	}
	d.tick(g.core(), time.Now())
	// Cancelled while armed.
	time.AfterFunc(30*time.Millisecond, d.cancel)
	if c := lightLoop(d, g, &lightReq{port: lightCGB, arm: 10 * time.Second, limit: time.Second, talk: never}); c != lightCancelled {
		t.Error("cancel:", c)
	}
	d.tick(g.core(), time.Now())
	// The game cannot do it now.
	g.code = lightNoIR
	if c := lightLoop(d, g, &lightReq{port: lightCGB, arm: time.Second, limit: time.Second, talk: never}); c != lightNoIR {
		t.Error("not ready:", c)
	}
	g.code = 0
	g.backupErr = errors.New("full")
	g.on = 0
	if c := lightLoop(d, g, &lightReq{port: lightCGB, limit: time.Second, talk: never}); c != lightNoBackup {
		t.Error("backup:", c)
	}
	d.close()
	if c := d.ask(&lightReq{port: lightCGB, limit: time.Second, talk: never}, time.Second); c != lightBusy {
		t.Error("closed:", c)
	}
}

// Even a tool that says "commit" after the limit does not win.
func TestLightLimit(t *testing.T) {
	for _, stuck := range []bool{false, true} {
		g := &fakeGame{on: 1000, dir: t.TempDir()}
		d := lightDeskForTest()
		r := lightTestReq(0)
		r.limit = 100 * time.Millisecond
		r.talk = func(l *lightLine) int32 {
			g.stuck = stuck
			for i := 0; ; i++ {
				if el, _ := l.run(50000, 1); el < 0 {
					return lightCommit
				}
				if i > 1000 {
					t.Error("no limit")
					return lightCommit
				}
			}
		}
		if c := lightLoop(d, g, r); c != lightBroken || g.mark != 0 {
			t.Error("answer:", c, "mark", g.mark)
		}
	}
}
