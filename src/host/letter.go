package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

// The way between a tool's window and the running game (ToolHost
// send_kiss_mail_letter and take_kiss_mail_letter, 2026-12-23). The
// tool calls from its own thread; the core belongs to the main thread.
// So the call leaves one request here and the main loop picks it up
// between two frames (letters.tick), has the whole conversation in one
// go (ir_letter.go) and answers.

// Answers of both calls (sdk/tool_plugin.h).
const (
	letterOK         = 0
	letterFormat     = -1 // not a letter: the game was not touched
	letterNoGame     = -2
	letterNoIR       = -3
	letterNotWaiting = -4
	letterBroken     = -5 // the game was put back as it was
	letterBusy       = -6
	letterTimeout    = -7 // the main loop did not take it; cancelled
	letterNoBackup   = -8
)

// letterWait is how long a call waits for the main loop to take the
// letter (an open menu or dialog stops the loop). Once taken, it is
// always finished.
const letterWait = 3 * time.Second

const (
	letterWaiting int32 = iota
	letterTaken
	letterCancelled
)

type letterReq struct {
	take  bool   // the game sends, the tool receives
	data  []byte // send: the letter. take: filled when the answer is letterOK
	state int32
	done  chan int32
}

// letterDesk holds at most one request.
type letterDesk struct {
	busy    int32
	pending atomic.Pointer[letterReq]
	closing chan struct{}
	closed  int32
}

var letters = letterDesk{closing: make(chan struct{})}

// send is called on the tool's thread.
func (d *letterDesk) send(data []byte, wait time.Duration) int32 {
	if len(data) != irLetterSize {
		return letterFormat
	}
	return d.ask(&letterReq{data: append([]byte(nil), data...)}, wait)
}

// take is called on the tool's thread. The letter is nil unless the
// answer is letterOK.
func (d *letterDesk) take(wait time.Duration) ([]byte, int32) {
	r := &letterReq{take: true}
	code := d.ask(r, wait)
	if code == letterOK && len(r.data) != irLetterSize {
		code = letterBroken
	}
	if code != letterOK {
		return nil, code
	}
	return r.data, code
}

func (d *letterDesk) ask(r *letterReq, wait time.Duration) int32 {
	if !atomic.CompareAndSwapInt32(&d.busy, 0, 1) {
		return letterBusy
	}
	defer atomic.StoreInt32(&d.busy, 0)
	if atomic.LoadInt32(&d.closed) != 0 {
		return letterBusy
	}
	r.done = make(chan int32, 1)
	d.pending.Store(r)
	late := time.NewTimer(wait)
	defer late.Stop()
	why := int32(letterTimeout)
	select {
	case code := <-r.done:
		return code
	case <-late.C:
	case <-d.closing:
		why = letterBusy
	}
	if atomic.CompareAndSwapInt32(&r.state, letterWaiting, letterCancelled) {
		d.pending.CompareAndSwap(r, nil)
		return why
	}
	return <-r.done // already taken: wait for the real answer
}

// tick runs on the main thread. A cancelled request is never carried
// out later.
func (d *letterDesk) tick(carry func(*letterReq) int32) {
	r := d.pending.Swap(nil)
	if r == nil || !atomic.CompareAndSwapInt32(&r.state, letterWaiting, letterTaken) {
		return
	}
	code := int32(letterBroken)
	defer func() { r.done <- code }()
	code = carry(r)
}

// close cancels a waiting call and refuses new ones (host exit).
func (d *letterDesk) close() {
	if atomic.CompareAndSwapInt32(&d.closed, 0, 1) {
		close(d.closing)
	}
}

// letterWriteBackup writes data next to the .sav file sav, under a name
// that does not exist yet.
func letterWriteBackup(sav string, data []byte, now time.Time) (string, error) {
	return writeSaveBackup(sav, "letter", data, now)
}

// writeSaveBackup: what names the reason (".before-<what>-").
func writeSaveBackup(sav, what string, data []byte, now time.Time) (string, error) {
	if err := os.MkdirAll(filepath.Dir(sav), 0755); err != nil {
		return "", err
	}
	base := strings.TrimSuffix(sav, ".sav") + ".before-" + what + "-" + now.Format("20060102-150405")
	for i := 1; i < 100; i++ {
		path := base + ".sav.bak"
		if i > 1 {
			path = fmt.Sprintf("%s-%d.sav.bak", base, i)
		}
		// O_EXCL: never write over an older backup.
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = f.Write(data)
		if e := f.Sync(); err == nil {
			err = e
		}
		if e := f.Close(); err == nil {
			err = e
		}
		if err != nil {
			os.Remove(path)
			return "", err
		}
		return path, nil
	}
	return "", fmt.Errorf("too many backups at %s", base)
}
