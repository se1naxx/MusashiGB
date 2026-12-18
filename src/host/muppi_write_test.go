package main

import (
	"context"
	"testing"
)

// fakeFlashCaller is a 1 MiB GB Memory image, all FF except where a
// test plants bytes. writeFlash only writes erased pages.
type fakeFlashCaller struct {
	flash     []byte
	sav       []byte
	writes    int
	mapData   []byte
	mapWrites int
	rewrites  int
}

func newFakeFlashCaller() *fakeFlashCaller {
	f := &fakeFlashCaller{flash: make([]byte, muppiWEnd), sav: make([]byte, gbMemorySaveSize)}
	for i := range f.flash {
		f.flash[i] = 0xFF
	}
	for i := range f.sav {
		f.sav[i] = byte(i * 3)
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
	if len(buf) < len(f.sav) {
		return 0, &dumperTooSmallError{need: uint32(len(f.sav))}
	}
	copy(buf, f.sav)
	return len(f.sav), nil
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
	if f.mapData == nil {
		f.mapData = make([]byte, 256)
		for i := range f.mapData {
			f.mapData[i] = 0xFF
		}
	}
	copy(buf, f.mapData)
	return 256, nil
}
func (f *fakeFlashCaller) writeMap(h *dumperHost, s dumperSession, cart dumperCartArg, data []byte) (int, error) {
	if len(data) != muppiWPage { // like Chibi: the map's first 128 bytes only
		return 0, dumperErrText(dumperEUnsupported, "")
	}
	f.mapWrites++
	if f.mapData == nil {
		f.mapData = make([]byte, 256)
		for i := range f.mapData {
			f.mapData[i] = 0xFF
		}
	}
	copy(f.mapData, data)
	return len(data), nil
}
func (f *fakeFlashCaller) rewriteAll(h *dumperHost, s dumperSession, cart dumperCartArg, flash, mapData []byte) (int, error) {
	f.rewrites++
	copy(f.flash, flash)
	if f.mapData == nil {
		f.mapData = make([]byte, 256)
	}
	for i := range f.mapData {
		f.mapData[i] = 0xFF
	}
	copy(f.mapData, mapData)
	return len(flash), nil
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
	p := &dumperPlugin{caps: dumperCapROM | dumperCapSave | dumperCapFlash | dumperCapMap}
	p.funcs[2], p.funcs[3], p.funcs[6], p.funcs[7] = true, true, true, true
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
	w2 := dumperFuncsPresent(80) // 2026-12-18 table, before rewriteAll
	if !w2[8] || w2[9] {
		t.Errorf("2026-12-18 table funcs = %v, want writeMap present and rewriteAll absent", w2)
	}
	full := dumperFuncsPresent(dumperApiSize)
	for i, ok := range full {
		if !ok {
			t.Errorf("full funcs[%d] = false", i)
		}
	}
}

func testW2W3Plan() *muppiWritePlan {
	rec := make([]byte, 512)
	for i := range rec {
		rec[i] = 0xFF
	}
	rec[0], rec[1], rec[2], rec[3], rec[4] = 2, 3, 0, 1, 0 // slot2, block3, 1 block
	return &muppiWritePlan{version: 1, structSize: 72,
		flags: muppiWHasMap | muppiWHasDir, firstBlock: 3, blockCount: 1,
		title: "TETRIS", mapIndex: 2, mapEntry: [3]byte{0x00, 0x0C, 0x00},
		dirSlot: 2, dirRecord: rec}
}

func w2w3Plugin() *dumperPlugin {
	p := &dumperPlugin{caps: dumperCapROM | dumperCapFlash | dumperCapMap | dumperCapMapW}
	p.funcs[2], p.funcs[6], p.funcs[7], p.funcs[8] = true, true, true, true
	return p
}

func TestMuppiWriteW2W3EmptyOnly(t *testing.T) {
	host := newDumperHost(context.Background(), &recDumperSink{})
	f := newFakeFlashCaller()
	plan := testW2W3Plan()
	if err := muppiWriteW2W3(f, w2w3Plugin(), 1, host, plan); err != nil {
		t.Fatal(err)
	}
	if f.writes != 1 || f.mapWrites != 1 {
		t.Errorf("writes=%d mapWrites=%d, want 1/1", f.writes, f.mapWrites)
	}
	// Resume: already registered, must not write again.
	if err := muppiWriteW2W3(f, w2w3Plugin(), 1, host, plan); err != nil {
		t.Fatal(err)
	}
	if f.writes != 1 || f.mapWrites != 1 {
		t.Errorf("after same: writes=%d mapWrites=%d, want 1/1", f.writes, f.mapWrites)
	}
}

func TestMuppiWriteW2W3RefusesUsedSlot(t *testing.T) {
	host := newDumperHost(context.Background(), &recDumperSink{})
	f := newFakeFlashCaller()
	f.flash[muppiDirBase+0x400] = 2 // slot 2 already used, different record
	if err := muppiWriteW2W3(f, w2w3Plugin(), 1, host, testW2W3Plan()); err == nil {
		t.Fatal("used directory slot must be refused")
	}
	if f.writes != 0 || f.mapWrites != 0 {
		t.Errorf("writes=%d mapWrites=%d, want 0/0", f.writes, f.mapWrites)
	}
	// Used map entry likewise.
	f2 := newFakeFlashCaller()
	f2.mapData = make([]byte, 256)
	for i := range f2.mapData {
		f2.mapData[i] = 0xFF
	}
	f2.mapData[6] = 0x00
	if err := muppiWriteW2W3(f2, w2w3Plugin(), 1, host, testW2W3Plan()); err == nil {
		t.Fatal("used map entry must be refused")
	}
	if f2.writes != 0 || f2.mapWrites != 0 {
		t.Errorf("writes=%d mapWrites=%d, want 0/0", f2.writes, f2.mapWrites)
	}
}

func TestValidateMuppiW2W3(t *testing.T) {
	if err := validateMuppiW2W3(testW2W3Plan()); err != nil {
		t.Fatal(err)
	}
	p := testW2W3Plan()
	p.flags = muppiWHasMap // map only: not the combined empty-only form
	if err := validateMuppiW2W3(p); err == nil {
		t.Error("map-only plan must be refused")
	}
	p = testW2W3Plan()
	p.dirSlot = 3
	if err := validateMuppiW2W3(p); err == nil {
		t.Error("slot/index mismatch must be refused")
	}
	p = testW2W3Plan()
	p.firstBlock = 4
	if err := validateMuppiW2W3(p); err == nil {
		t.Error("block mismatch must be refused")
	}
}
