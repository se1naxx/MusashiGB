//go:build windows

package main

import (
	"sync"
	"time"
)

// Mobile Adapter GB (リコラジ) host side, 2027-01-01 test
// integration. The adapter itself is mobile.go; this file is the
// menu toggle and the news prefetch. The fetch runs in a goroutine
// when the adapter is turned on, so the emulation loop never blocks
// on the network; the game only ever sees the cached body.

type mobileNewsCache struct {
	mu   sync.Mutex
	body []byte
	err  error
	done bool
}

func (c *mobileNewsCache) fetch() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.done {
		return nil, errMobileNewsPending
	}
	return c.body, c.err
}

type mobilePendingError struct{}

func (mobilePendingError) Error() string { return "news fetch still running" }

var errMobileNewsPending = mobilePendingError{}

func toggleMobile() {
	if app.mobile != nil {
		stopMobile()
		showOSD(L("モバイルGBアダプタ（リコラジ）を外しました"))
		return
	}
	if app.core == nil {
		msgBox(app.hwnd, L("先にROMを開いてください。"), appName, MB_ICONINFORMATION)
		return
	}
	if app.p2 != nil {
		msgBox(app.hwnd, L("通信プレイ中はモバイルGBアダプタを使えません。"), appName, MB_ICONINFORMATION)
		return
	}
	if app.cfg.Hardware == hwSGB {
		msgBox(app.hwnd, L(linkTextNoSGB), appName, MB_ICONINFORMATION)
		return
	}
	if !app.core.Has("emu_run_slice") {
		msgBox(app.hwnd, L("このプラグインはモバイルGBアダプタに対応していません。"), appName, MB_ICONERROR)
		return
	}
	cache := &mobileNewsCache{}
	go func() {
		body, err := mobileFetchNews(time.Now())
		cache.mu.Lock()
		cache.body, cache.err, cache.done = body, err, true
		cache.mu.Unlock()
		if err != nil {
			logf("mobile: news prefetch failed: %v", err)
		}
	}()
	app.mobile = newMobileAdapter(cache.fetch, logf)
	app.core.Call("emu_link_enable", 1)
	logf("mobile adapter attached (rikoraji, words only)")
	showOSD(L("モバイルGBアダプタ（リコラジ）をつなぎました"))
	refreshMenuChecks()
}

func stopMobile() {
	if app.mobile == nil {
		return
	}
	app.mobile = nil
	if app.core != nil {
		app.core.Call("emu_link_enable", 0)
	}
	logf("mobile adapter detached")
	refreshMenuChecks()
}

// mobileReset restarts the adapter state with the game (emu_reset
// forgets the link byte; the adapter must forget its packet too).
func mobileReset() {
	if app.mobile == nil || app.core == nil {
		return
	}
	fetch, log := app.mobile.fetch, app.mobile.logf
	app.mobile = newMobileAdapter(fetch, log)
	app.core.Call("emu_link_enable", 1)
}

// mobileRunFrame runs one frame in 64T slices, feeding the adapter
// every byte the game starts sending (harness run_frames shape).
func mobileRunFrame() {
	p := app.core
	for t := 0; t < 70224; t += linkSlice {
		r := int(p.Call("emu_run_slice", linkSlice))
		if r&1 != 0 {
			p.Call("emu_link_set_in", uintptr(app.mobile.feed(byte(r>>8))))
		}
	}
}
