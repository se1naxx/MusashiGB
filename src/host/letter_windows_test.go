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
	if n := unsafe.Sizeof(toolHostC{}); n != 32 {
		t.Fatalf("toolHostC is %d bytes, sdk/tool_plugin.h has 32", n)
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
	letters.tick(func(b []byte) int32 {
		if string(b) != string(irTestLetter()) {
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
}
