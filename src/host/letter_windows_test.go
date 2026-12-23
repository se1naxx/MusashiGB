//go:build windows

package main

import (
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// The way a tool calls: through the C function pointer in ToolHost.
func TestToolSendLetterCallback(t *testing.T) {
	if n := unsafe.Sizeof(toolHostC{}); n != 40 {
		t.Fatalf("toolHostC is %d bytes, sdk/tool_plugin.h has 40", n)
	}
	call := func(p unsafe.Pointer, size uintptr) int32 {
		r, _, _ := syscall.SyscallN(toolSendLetter(), uintptr(p), size)
		return int32(r)
	}
	letter := irTestLetter()
	if c := call(nil, irLetterSize); c != letterFormat {
		t.Error("NULL:", c)
	}
	if c := call(unsafe.Pointer(&letter[0]), 10); c != letterFormat {
		t.Error("size 10:", c)
	}
	got := make(chan int32, 1)
	go func() { got <- call(unsafe.Pointer(&letter[0]), irLetterSize) }()
	for letters.pending.Load() == nil {
		time.Sleep(time.Millisecond)
	}
	letters.tick(func(r *letterReq) int32 {
		if r.take || string(r.data) != string(irTestLetter()) {
			t.Error("the letter changed")
		}
		return letterNotWaiting
	})
	if c := <-got; c != letterNotWaiting {
		t.Error("answer:", c)
	}
	// No game is open.
	if c := letterDeliverTo(nil, letter); c != letterNoGame {
		t.Error("no game:", c)
	}

	take := func(p unsafe.Pointer, size uintptr) int32 {
		r, _, _ := syscall.SyscallN(toolTakeLetter(), uintptr(p), size)
		return int32(r)
	}
	if c := take(nil, irLetterSize); c != letterFormat {
		t.Error("take NULL:", c)
	}
	buf := make([]byte, irLetterSize)
	for _, want := range []int32{letterNotWaiting, letterOK} {
		go func() { got <- take(unsafe.Pointer(&buf[0]), irLetterSize) }()
		for letters.pending.Load() == nil {
			time.Sleep(time.Millisecond)
		}
		letters.tick(func(r *letterReq) int32 { r.data = irTestLetter(); return want })
		if c := <-got; c != want {
			t.Error("take:", c, "want", want)
		}
		if same := string(buf) == string(irTestLetter()); same != (want == letterOK) {
			t.Error("the buffer must be written only with OK:", want)
		}
	}
}
