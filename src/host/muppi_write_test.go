package main

import (
	"context"
	"testing"
)

// fakeFlashCaller is a 1 MiB GB Memory image, all FF except where a
// test plants bytes. writeFlash only writes erased pages.
type fakeFlashCaller struct {
	flash  []byte
	writes int
}

func newFakeFlashCaller() *fakeFlashCaller {
	f := &fakeFlashCaller{flash: make([]byte, muppiWEnd)}
	for i := range f.flash {
		f.flash[i] = 0xFF
	}
	return f
}
func (f *fakeFlashCaller) open(h *dumperHost, port string) (dumperSession, error) {
	return 1, nil
}
func (f *fakeFlashCaller) close(s dumperSession) {}
func (f *fakeFlashCaller) dumpRom(h *dumperHost, s dumperSession, cart dumperCartArg, buf []byte) (int, error) {
	if len(buf) < len(f.flash) {
		return 0, &dumperTooSmallError{need: uint32(len(f.flash))}
	}
	copy(buf, f.flash)
	return len(f.flash), nil
}
func (f *fakeFlashCaller) dumpSave(h *dumperHost, s dumperSession, cart dumperCartArg, buf []byte) (int, error) {
	return 0, dumperErrText(dumperEUnsupported, "")
}
func (f *fakeFlashCaller) dumpClock(h *dumperHost, s dumperSession, cart dumperCartArg, buf []byte) (int, error) {
	return 0, dumperErrText(dumperEUnsupported, "")
}
func (f *fakeFlashCaller) restoreSave(h *dumperHost, s dumperSession, cart dumperCartArg, data []byte) (int, error) {
	return 0, dumperErrText(dumperEUnsupported, "")
}
func (f *fakeFlashCaller) writeFlash(h *dumperHost, s dumperSession, cart dumperCartArg, start uint32, data []byte) (int, error) {
	f.writes++
	copy(f.flash[start:], data)
	return len(data), nil
}
func (f *fakeFlashCaller) dumpMap(h *dumperHost, s dumperSession, cart dumperCartArg, buf []byte) (int, error) {
	if len(buf) < 256 {
		return 0, &dumperTooSmallError{need: 256}
	}
	for i := 0; i < 256; i++ {
		buf[i] = 0xFF
	}
	return 256, nil
}
func (f *fakeFlashCaller) writeMap(h *dumperHost, s dumperSession, cart dumperCartArg, data []byte) (int, error) {
	return 0, dumperErrText(dumperEUnsupported, "")
}

func testPlan() *muppiWritePlan {
	data := make([]byte, 256)
	for i := range data {
		data[i] = byte(i)
	}
	return &muppiWritePlan{version: 1, structSize: 48, flashStart: 0x60000,
		flashLen: 256, data: data, firstBlock: 3, blockCount: 1, title: "TEST"}
}

func flashPlugin() *dumperPlugin {
	p := &dumperPlugin{caps: dumperCapROM | dumperCapFlash | dumperCapMap}
	p.funcs[2], p.funcs[6], p.funcs[7] = true, true, true
	return p
}

func TestMuppiWriteW1(t *testing.T) {
	host := newDumperHost(context.Background(), &recDumperSink{})
	f := newFakeFlashCaller()
	if err := muppiWriteW1(f, flashPlugin(), 1, host, testPlan()); err != nil {
		t.Fatal(err)
	}
	if f.writes != 1 {
		t.Errorf("writes = %d, want 1", f.writes)
	}
	// Second run: already same, must not write again.
	if err := muppiWriteW1(f, flashPlugin(), 1, host, testPlan()); err != nil {
		t.Fatal(err)
	}
	if f.writes != 1 {
		t.Errorf("writes after same = %d, want 1", f.writes)
	}
}

func TestMuppiWriteW1ConflictWritesNothing(t *testing.T) {
	host := newDumperHost(context.Background(), &recDumperSink{})
	f := newFakeFlashCaller()
	f.flash[0x60000] = 0x00 // occupied, not erased, not equal
	if err := muppiWriteW1(f, flashPlugin(), 1, host, testPlan()); err == nil {
		t.Fatal("want conflict error")
	}
	if f.writes != 0 {
		t.Errorf("writes = %d, want 0", f.writes)
	}
}

func TestValidateMuppiW1Refuses(t *testing.T) {
	for name, mut := range map[string]func(*muppiWritePlan){
		"map flag":    func(p *muppiWritePlan) { p.flags = muppiWHasMap },
		"below min":   func(p *muppiWritePlan) { p.flashStart = 0x40000; p.firstBlock = 2 },
		"unaligned":   func(p *muppiWritePlan) { p.flashStart++ },
		"block wrong": func(p *muppiWritePlan) { p.blockCount = 2 },
		"len wrong":   func(p *muppiWritePlan) { p.data = p.data[:128] },
	} {
		p := testPlan()
		mut(p)
		if err := validateMuppiW1(p); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
}

func TestDumperFuncsPresentAppended(t *testing.T) {
	old := dumperFuncsPresent(56) // pre-2026-12-18 table
	if old[6] || old[7] || old[8] {
		t.Errorf("old table funcs = %v, want appended absent", old)
	}
	full := dumperFuncsPresent(80)
	for i, ok := range full {
		if !ok {
			t.Errorf("full funcs[%d] = false", i)
		}
	}
}
