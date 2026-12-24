//go:build windows

package main

import (
	"fmt"
	"os"
	"time"
	"unsafe"
)

// letterLight is where emu_ir_run stores the game's light. A package
// variable: its address stays valid during the call.
var letterLight int32

// letterCarry answers one request of a tool. Main thread, between two
// frames.
func letterCarry(r *letterReq) int32 {
	if r.take {
		letter, code := letterTakeFrom(app.core)
		logf("letter: taken from the game: %d", code)
		if code == letterOK {
			r.data = letter
			showOSD(L("赤外線の手紙をゲームから受け取りました"))
		}
		return code
	}
	code := letterDeliverTo(app.core, r.data)
	logf("letter: handed to the game: %d", code)
	if code == letterOK {
		showOSD(L("赤外線の手紙をゲームに渡しました"))
	}
	return code
}

// letterReady tells whether the running game can use the IR port now.
func letterReady(p *Plugin) int32 {
	if p == nil {
		return letterNoGame
	}
	if app.p2 != nil || app.paused {
		return letterBusy
	}
	if !p.Has("emu_ir_run") || !p.Has("emu_debug_read") || !p.Has("emu_state_save") || !p.Has("emu_state_load") {
		return letterNoIR
	}
	// Cartridge type in the header: HuC3 = FE, HuC1 = FF.
	if t := byte(p.Call("emu_debug_read", 0x147)); t != 0xFE && t != 0xFF {
		return letterNoIR
	}
	return letterOK
}

// letterTalk runs one conversation. When it fails, the whole game (the
// save state: CPU, memory, cartridge RAM) is put back as it was before.
func letterTalk(p *Plugin, talk func(run func(maxT, light int) (int, int)) error) int32 {
	before, bad := coreStateBytes(p)
	if bad != "" {
		return letterBusy
	}
	p.Call("emu_set_input", 0)
	err := talk(func(maxT, light int) (int, int) {
		el := p.Call("emu_ir_run", uintptr(maxT), uintptr(light), uintptr(unsafe.Pointer(&letterLight)))
		return int(int32(el)), int(letterLight)
	})
	if p.Has("emu_ir_in") {
		p.Call("emu_ir_in", 0)
	}
	if err != nil {
		logf("letter: %v", err)
		p.Call("emu_state_load", uintptr(unsafe.Pointer(&before[0])), uintptr(len(before)))
	}
	letterDropAudio(p)
	switch err {
	case nil:
		return letterOK
	case errIRNotWaiting, errIRNotMail:
		return letterNotWaiting
	}
	return letterBroken
}

func letterDeliverTo(p *Plugin, data []byte) int32 {
	if code := letterReady(p); code != letterOK {
		return code
	}
	bak, err := letterBackup(p, savePath(), time.Now())
	if err != nil {
		logf("letter: backup failed: %v", err)
		return letterNoBackup
	}
	code := letterTalk(p, func(run func(maxT, light int) (int, int)) error {
		return irSendLetter(run, data)
	})
	if code != letterOK && bak != "" {
		os.Remove(bak) // nothing changed
	}
	return code
}

// letterTakeFrom receives the letter the game is sending. No backup:
// sending a letter does not change the save data of the cartridge
// (checked with the real core and Robopon, 120 letters).
func letterTakeFrom(p *Plugin) ([]byte, int32) {
	if code := letterReady(p); code != letterOK {
		return nil, code
	}
	var letter []byte
	code := letterTalk(p, func(run func(maxT, light int) (int, int)) (err error) {
		letter, err = irTakeLetter(run)
		return err
	})
	return letter, code
}

// letterDropAudio throws away the sound of the conversation (about
// 0.6 s made in one moment); it would be heard late otherwise.
func letterDropAudio(p *Plugin) {
	if len(app.audioBuf) == 0 {
		return
	}
	for i := 0; i < 64; i++ {
		if int32(p.Call("emu_audio_read", uintptr(unsafe.Pointer(&app.audioBuf[0])), 8192)) <= 0 {
			return
		}
	}
}

// letterBackup writes the save data as it is in the core now (the .sav
// file can be older) next to the .sav, under a name that does not
// exist yet. "" without error: the cartridge has no save data.
func letterBackup(p *Plugin, sav string, now time.Time) (string, error) {
	return coreSaveBackup(p, sav, "letter", now)
}

func coreSaveBackup(p *Plugin, sav, what string, now time.Time) (string, error) {
	n := p.Call("emu_sram_size")
	if n == 0 {
		return "", nil
	}
	buf := make([]byte, n)
	if p.Call("emu_sram_save", uintptr(unsafe.Pointer(&buf[0])), n) == 0 {
		return "", fmt.Errorf("emu_sram_save failed")
	}
	return writeSaveBackup(sav, what, buf, now)
}
