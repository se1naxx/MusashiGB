//go:build windows

package main

import (
	"sync/atomic"
	"unsafe"
)

const (
	audioRate    = 48000
	audioBufs    = 12
	audioBufLen  = 4096 // stereo frames per buffer (max)
	whdrDone     = 0x01
	whdrPrepared = 0x02
	whdrInQueue  = 0x10
)

type Audio struct {
	hwo  uintptr
	hdrs [audioBufs]WAVEHDR
	data [audioBufs][]int16
	next int
	ok   bool
}

func openAudio() *Audio {
	a := &Audio{}
	wfx := WAVEFORMATEX{
		WFormatTag: 1, NChannels: 2, NSamplesPerSec: audioRate,
		NAvgBytesPerSec: audioRate * 4, NBlockAlign: 4, WBitsPerSample: 16,
	}
	const waveMapper = 0xFFFFFFFF
	r, _, _ := pWaveOutOpen.Call(uintptr(unsafe.Pointer(&a.hwo)), waveMapper, uintptr(unsafe.Pointer(&wfx)), 0, 0, 0)
	if r != 0 {
		return a
	}
	for i := range a.data {
		a.data[i] = make([]int16, audioBufLen*2)
	}
	a.ok = true
	return a
}

func (a *Audio) flags(i int) uint32 {
	return atomic.LoadUint32(&a.hdrs[i].DwFlags)
}

// Queued returns how many buffers are waiting to be played.
func (a *Audio) Queued() int {
	if !a.ok {
		return 3
	}
	n := 0
	for i := range a.hdrs {
		if a.flags(i)&whdrInQueue != 0 {
			n++
		}
	}
	return n
}

// Push queues one chunk of interleaved stereo samples. Drops it if the queue is full.
func (a *Audio) Push(samples []int16, volume int) {
	if !a.ok || len(samples) == 0 {
		return
	}
	i := a.next
	h := &a.hdrs[i]
	if a.flags(i)&whdrInQueue != 0 {
		return // queue full: drop to keep latency bounded
	}
	if a.flags(i)&whdrPrepared != 0 {
		pWaveOutUnprepareHeader.Call(a.hwo, uintptr(unsafe.Pointer(h)), unsafe.Sizeof(*h))
	}
	n := len(samples)
	if n > audioBufLen*2 {
		n = audioBufLen * 2
	}
	buf := a.data[i]
	for j := 0; j < n; j++ {
		buf[j] = int16(int(samples[j]) * volume / 100)
	}
	ears.sound(buf[:n]) // everything that MusashiGB plays goes through here
	*h = WAVEHDR{LpData: uintptr(unsafe.Pointer(&buf[0])), DwBufferLength: uint32(n * 2)}
	pWaveOutPrepareHeader.Call(a.hwo, uintptr(unsafe.Pointer(h)), unsafe.Sizeof(*h))
	pWaveOutWrite.Call(a.hwo, uintptr(unsafe.Pointer(h)), unsafe.Sizeof(*h))
	a.next = (i + 1) % audioBufs
}

func (a *Audio) Close() {
	if !a.ok {
		return
	}
	pWaveOutReset.Call(a.hwo)
	for i := range a.hdrs {
		if a.flags(i)&whdrPrepared != 0 {
			pWaveOutUnprepareHeader.Call(a.hwo, uintptr(unsafe.Pointer(&a.hdrs[i])), unsafe.Sizeof(a.hdrs[i]))
		}
	}
	pWaveOutClose.Call(a.hwo)
	a.ok = false
}
