package main

import (
	"archive/zip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// The games a tool may offer (ToolHost.list_games, 2026-12-24, Rico:
// Hotaru lists only infrared games the user has). A tool gets the 80
// header bytes that tell a game apart, never a file name or the ROM.

const (
	gameHeaderAt   = 0x100
	gameHeaderSize = 0x50
)

type gameHeader [gameHeaderSize]byte

type gameSeen struct {
	size int64
	mod  time.Time
	head gameHeader
	ok   bool
}

// gameDesk remembers what was read. Reading happens on its own
// goroutine, so a slow folder never stops the tool's window.
type gameDesk struct {
	mu      sync.Mutex
	seen    map[string]gameSeen
	order   []string
	reading bool
	last    time.Time
	running string
}

var games gameDesk

// gameListFresh: a call this soon after the last reading does not look
// at the folder again (a tool asks in a loop while more is coming).
const gameListFresh = 2 * time.Second

// setRunning is called on the main thread; "" when no game is open.
func (d *gameDesk) setRunning(path string) {
	d.mu.Lock()
	d.running = path
	d.mu.Unlock()
}

// list returns at most max headers, the running game first, and
// whether more may come. paths gives the user's list; it is called on
// the reading goroutine.
func (d *gameDesk) list(max int, paths func() []string) (out []gameHeader, first, more bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, known := d.seen[d.running]
	if !d.reading && (time.Since(d.last) > gameListFresh || d.running != "" && !known) {
		d.reading = true
		go d.read(d.running, paths)
	}
	if s, ok := d.seen[d.running]; d.running != "" && ok && s.ok && max > 0 {
		out, first = append(out, s.head), true
	}
	for _, p := range d.order {
		if s := d.seen[p]; s.ok && p != d.running && len(out) < max {
			out = append(out, s.head)
		}
	}
	return out, first, d.reading
}

func (d *gameDesk) read(running string, paths func() []string) {
	defer func() {
		d.mu.Lock()
		d.reading, d.last = false, time.Now()
		d.mu.Unlock()
	}()
	if running != "" {
		d.look(running)
	}
	list := paths()
	d.mu.Lock()
	d.order = list
	d.mu.Unlock()
	for _, p := range list {
		d.look(p)
	}
}

// look reads one header unless the file is the same as last time.
func (d *gameDesk) look(path string) {
	st, err := os.Stat(path)
	if err != nil {
		d.mu.Lock()
		delete(d.seen, path)
		d.mu.Unlock()
		return
	}
	d.mu.Lock()
	old, ok := d.seen[path]
	d.mu.Unlock()
	if ok && old.size == st.Size() && old.mod.Equal(st.ModTime()) {
		return
	}
	s := gameSeen{size: st.Size(), mod: st.ModTime()}
	s.head, err = readGameHeader(path)
	s.ok = err == nil
	d.mu.Lock()
	if d.seen == nil {
		d.seen = map[string]gameSeen{}
	}
	d.seen[path] = s
	d.mu.Unlock()
}

func readGameHeader(path string) (h gameHeader, err error) {
	var r io.Reader
	if strings.EqualFold(filepath.Ext(path), ".zip") {
		z, err := zip.OpenReader(path)
		if err != nil {
			return h, err
		}
		defer z.Close()
		for _, f := range z.File {
			if e := strings.ToLower(filepath.Ext(f.Name)); e != ".gb" && e != ".gbc" {
				continue
			}
			rc, err := f.Open()
			if err != nil {
				return h, err
			}
			defer rc.Close()
			r = rc
			break
		}
		if r == nil {
			return h, os.ErrNotExist
		}
	} else {
		f, err := os.Open(path)
		if err != nil {
			return h, err
		}
		defer f.Close()
		r = f
	}
	var b [gameHeaderAt + gameHeaderSize]byte
	if _, err = io.ReadFull(r, b[:]); err != nil {
		return h, err
	}
	copy(h[:], b[gameHeaderAt:])
	return h, nil
}
