/* Probe: cart API v1 (0.7.2) core side — attach validation + builtin map.
 * Covers:
 *   1. emu_cart_api_version() == 1
 *   2. emu_cart_builtin(): built-in types -> 1, others -> 0 (0x22 MBC7 -> 0)
 *   3. emu_cart_attach(): NULL detaches; wrong apiVersion refused;
 *      structSize too small refused; required-only table accepted;
 *      any required function NULL refused; optional NULL accepted;
 *      EMU_CART_HAS results cached in cartExtHas at attach time.
 *   4. Fake-extension end-to-end: attach, load a synthetic 0x22 ROM,
 *      g.mbc == 7, init called (resetOnly 0 on load, 1 on reset),
 *      cartWrite/cartRamRead/cartRamWrite delegate, sram_size/save/load
 *      delegate, input forwards, rumble returns the extension value,
 *      the debugger read uses ramPeek, tick gets normal-speed T-cycles.
 *   5. No-extension 0x22 ROM: loads as ROM-only (g.mbc == 0) and runs
 *      frames without crashing.
 * Usage: ./probe_cart_attach (no arguments, no ROM needed).
 * Expected: all checks PASS.
 */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include "../core/gb.c"

static int fails = 0;
static int total = 0;
#define CHECK(name, cond) do { \
    total++; \
    if (!(cond)) { printf("FAIL: %s\n", name); fails++; } \
    else { printf("PASS: %s\n", name); } \
} while (0)

/* ---- fake extension: counts calls, returns sentinels ---- */
static int fakeInitCalls, fakeInitResetOnly;
static int fakeWriteCalls; static uint16_t fakeWriteA; static uint8_t fakeWriteV;
static int fakeRamReadCalls; static uint8_t fakeRamReadRv;
static int fakeRamWriteCalls;
static int fakeTickCalls; static int64_t fakeTickSum;
static int fakeInputCalls; static int fakeInputKind, fakeInputX, fakeInputY;
static int fakeRumbleCalls;
static void fakeInit(EmuCartCtx *c, int resetOnly) {
    fakeInitCalls++; fakeInitResetOnly = resetOnly;
    c->setBanks(0, 0x4000); /* bank 0 low, bank 1 high */
    c->setDirty();
}
static void fakeWrite(EmuCartCtx *c, uint16_t a, uint8_t v) {
    (void)c; fakeWriteCalls++; fakeWriteA = a; fakeWriteV = v;
}
static uint8_t fakeRamRead(EmuCartCtx *c, uint16_t a) {
    (void)c; (void)a; fakeRamReadCalls++; return fakeRamReadRv;
}
static void fakeRamWrite(EmuCartCtx *c, uint16_t a, uint8_t v) {
    (void)c; (void)a; (void)v; fakeRamWriteCalls++;
}
static uint32_t fakeSramSize(EmuCartCtx *c) { (void)c; return 256; }
static uint32_t fakeSramSave(EmuCartCtx *c, uint8_t *buf, uint32_t max) {
    (void)c; if (max < 256) return 0; memset(buf, 0xA5, 256); return 256;
}
static int fakeSramLoad(EmuCartCtx *c, const uint8_t *buf, uint32_t size) {
    (void)c; (void)buf; (void)size; return 1;
}
static uint8_t fakeRamPeek(EmuCartCtx *c, uint16_t a) {
    (void)c; (void)a; return 0x5A;
}
static void fakeTick(EmuCartCtx *c, int tcycles) {
    (void)c; fakeTickCalls++; fakeTickSum += tcycles;
}
static void fakeInput(EmuCartCtx *c, int kind, int x, int y) {
    (void)c; fakeInputCalls++; fakeInputKind = kind; fakeInputX = x; fakeInputY = y;
}
static int fakeRumble(EmuCartCtx *c) { (void)c; fakeRumbleCalls++; return 1; }

static EmuCartApi fakeFull = {
    EMU_CART_API_VERSION, (uint32_t)sizeof(EmuCartApi),
    fakeInit, fakeWrite, fakeRamRead, fakeRamWrite,
    fakeSramSize, fakeSramSave, fakeSramLoad,
    fakeRamPeek, fakeTick, fakeInput, fakeRumble
};

/* synthetic 0x22 (MBC7) ROM: 32 KiB, RAM size 0x03, code = JR -2 loop. */
static uint8_t rom22[0x8000];
static void buildRom22(void) {
    memset(rom22, 0, sizeof rom22);
    rom22[0x147] = 0x22; /* MBC7 */
    rom22[0x148] = 0x00; /* 32 KiB ROM */
    rom22[0x149] = 0x03; /* 32 KiB RAM */
    int chk = 0;
    for (int i = 0x134; i <= 0x14C; i++) chk = chk - rom22[i] - 1;
    rom22[0x14D] = (uint8_t)(chk & 0xFF);
    rom22[0x150] = 0x18; rom22[0x151] = 0xFE; /* JR -2 */
}

int main(void) {
    /* 1. API version */
    CHECK("api_version == 1", emu_cart_api_version() == 1);

    /* 2. builtin map */
    CHECK("builtin 0x00 ROM == 1", emu_cart_builtin(0x00) == 1);
    CHECK("builtin 0x01 MBC1 == 1", emu_cart_builtin(0x01) == 1);
    CHECK("builtin 0x03 MBC1 == 1", emu_cart_builtin(0x03) == 1);
    CHECK("builtin 0x05 MBC2 == 1", emu_cart_builtin(0x05) == 1);
    CHECK("builtin 0x08 ROM+RAM == 1", emu_cart_builtin(0x08) == 1);
    CHECK("builtin 0x09 ROM+RAM+BAT == 1", emu_cart_builtin(0x09) == 1);
    CHECK("builtin 0x0F MBC3 == 1", emu_cart_builtin(0x0F) == 1);
    CHECK("builtin 0x10 MBC3+TIMER == 1", emu_cart_builtin(0x10) == 1);
    CHECK("builtin 0x13 MBC3 == 1", emu_cart_builtin(0x13) == 1);
    CHECK("builtin 0x19 MBC5 == 1", emu_cart_builtin(0x19) == 1);
    CHECK("builtin 0x1E MBC5+RUMBLE == 1", emu_cart_builtin(0x1E) == 1);
    CHECK("builtin 0xFD TAMA5 == 1", emu_cart_builtin(0xFD) == 1);
    CHECK("builtin 0xFE HuC3 == 1", emu_cart_builtin(0xFE) == 1);
    CHECK("builtin 0xFF HuC1 == 1", emu_cart_builtin(0xFF) == 1);
    CHECK("builtin 0x22 MBC7 == 0", emu_cart_builtin(0x22) == 0);
    CHECK("builtin 0x0B MMM01 == 0", emu_cart_builtin(0x0B) == 0);
    CHECK("builtin 0x15 MBC4 == 0", emu_cart_builtin(0x15) == 0);
    CHECK("builtin 0x20 MBC6 == 0", emu_cart_builtin(0x20) == 0);
    CHECK("builtin 0xFC PocketCamera == 0", emu_cart_builtin(0xFC) == 0);

    /* 3. attach validation */
    CHECK("attach NULL detaches (returns 1)", emu_cart_attach(NULL) == 1);
    CHECK("attach full table == 1", emu_cart_attach(&fakeFull) == 1);
    CHECK("cached flags: full table has all 4 bits",
          cartExtHas == (CART_HAS_RAMPEEK | CART_HAS_TICK | CART_HAS_INPUT | CART_HAS_RUMBLE));
    EmuCartApi badVer = fakeFull; badVer.apiVersion = 2;
    CHECK("attach apiVersion 2 refused (0)", emu_cart_attach(&badVer) == 0);
    EmuCartApi smallSz = fakeFull; smallSz.structSize = (uint32_t)offsetof(EmuCartApi, sramLoad);
    CHECK("attach structSize too small refused (0)", emu_cart_attach(&smallSz) == 0);
    EmuCartApi reqOnly = fakeFull;
    reqOnly.structSize = (uint32_t)offsetof(EmuCartApi, ramPeek);
    reqOnly.ramPeek = NULL; reqOnly.tick = NULL; reqOnly.input = NULL; reqOnly.rumble = NULL;
    CHECK("attach required-only table == 1", emu_cart_attach(&reqOnly) == 1);
    CHECK("cached flags: required-only table has no bits", cartExtHas == 0);
    EmuCartApi noInit = fakeFull; noInit.init = NULL;
    CHECK("attach init NULL refused (0)", emu_cart_attach(&noInit) == 0);
    EmuCartApi noWrite = fakeFull; noWrite.write = NULL;
    CHECK("attach write NULL refused (0)", emu_cart_attach(&noWrite) == 0);
    EmuCartApi noRamRead = fakeFull; noRamRead.ramRead = NULL;
    CHECK("attach ramRead NULL refused (0)", emu_cart_attach(&noRamRead) == 0);
    EmuCartApi noRamWrite = fakeFull; noRamWrite.ramWrite = NULL;
    CHECK("attach ramWrite NULL refused (0)", emu_cart_attach(&noRamWrite) == 0);
    EmuCartApi noSramSize = fakeFull; noSramSize.sramSize = NULL;
    CHECK("attach sramSize NULL refused (0)", emu_cart_attach(&noSramSize) == 0);
    EmuCartApi noSramSave = fakeFull; noSramSave.sramSave = NULL;
    CHECK("attach sramSave NULL refused (0)", emu_cart_attach(&noSramSave) == 0);
    EmuCartApi noSramLoad = fakeFull; noSramLoad.sramLoad = NULL;
    CHECK("attach sramLoad NULL refused (0)", emu_cart_attach(&noSramLoad) == 0);
    EmuCartApi optNull = fakeFull;
    optNull.ramPeek = NULL; optNull.tick = NULL; optNull.input = NULL; optNull.rumble = NULL;
    CHECK("attach optional NULLs accepted (1)", emu_cart_attach(&optNull) == 1);
    EmuCartApi zeroSz = fakeFull; zeroSz.structSize = 0;
    CHECK("attach structSize 0 refused (0)", emu_cart_attach(&zeroSz) == 0);
    /* a failed attach leaves the previous table in place */
    CHECK("attach full again == 1", emu_cart_attach(&fakeFull) == 1);
    CHECK("failed attach keeps previous table",
          emu_cart_attach(&badVer) == 0 && cartExt == &fakeFull &&
          cartExtHas == (CART_HAS_RAMPEEK | CART_HAS_TICK | CART_HAS_INPUT | CART_HAS_RUMBLE));

    /* 4. fake-extension end-to-end */
    buildRom22();
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", 0);
    fakeInitCalls = 0;
    CHECK("load synthetic 0x22 ROM", emu_load_rom(rom22, (uint32_t)sizeof rom22) == 1);
    CHECK("g.mbc == 7 after load with extension", g.mbc == MBC_EXT);
    CHECK("ext init called on load (resetOnly 0)", fakeInitCalls == 1 && fakeInitResetOnly == 0);
    CHECK("ext setBanks applied (lo 0, hi 0x4000)", g.lo == 0 && g.hi == 0x4000);
    CHECK("g.ramSize from ext sramSize (256)", g.ramSize == 256);
    CHECK("g.battery from ext (1)", g.battery == 1);
    fakeWriteCalls = 0;
    cartWrite(0x2000, 0x05);
    CHECK("cartWrite delegates to ext", fakeWriteCalls == 1 && fakeWriteA == 0x2000 && fakeWriteV == 0x05);
    fakeRamReadCalls = 0; fakeRamReadRv = 0x77;
    CHECK("cartRamRead delegates to ext", cartRamRead(0xA123) == 0x77 && fakeRamReadCalls == 1);
    fakeRamWriteCalls = 0;
    cartRamWrite(0xA000, 0xAB);
    CHECK("cartRamWrite delegates to ext", fakeRamWriteCalls == 1);
    CHECK("emu_sram_size delegates to ext (256)", emu_sram_size() == 256);
    uint8_t savbuf[512];
    CHECK("emu_sram_save delegates to ext", emu_sram_save(savbuf, sizeof savbuf) == 256 && savbuf[0] == 0xA5);
    CHECK("emu_sram_load delegates to ext", emu_sram_load(savbuf, 256) == 1);
    fakeInputCalls = 0;
    emu_cart_input(EMU_CART_INPUT_TILT, 100, -200);
    CHECK("emu_cart_input forwards to ext",
          fakeInputCalls == 1 && fakeInputKind == EMU_CART_INPUT_TILT && fakeInputX == 100 && fakeInputY == -200);
    fakeRumbleCalls = 0;
    CHECK("emu_rumble_active returns ext value (1)", emu_rumble_active() == 1 && fakeRumbleCalls == 1);
    CHECK("debugger rawRead uses ramPeek (0x5A)", emu_debug_read_raw(0xA000) == 0x5A);
    /* tick: run one frame, the fake tick must see normal-speed T-cycles */
    fakeTickCalls = 0; fakeTickSum = 0;
    uint64_t cyc0 = g.cycles;
    emu_run_frame();
    uint64_t dcyc = g.cycles - cyc0;
    CHECK("tick called during a frame", fakeTickCalls > 0);
    CHECK("tick sum == cycles advanced (normal-speed)", fakeTickSum == (int64_t)dcyc);
    /* reset calls init with resetOnly = 1 */
    fakeInitCalls = 0;
    emu_reset();
    CHECK("ext init called on reset (resetOnly 1)", fakeInitCalls == 1 && fakeInitResetOnly == 1);
    CHECK("g.mbc still 7 after reset", g.mbc == MBC_EXT);
    /* detach: the extension stops being used */
    CHECK("detach returns 1", emu_cart_attach(NULL) == 1);
    CHECK("cached flags cleared on detach", cartExtHas == 0);
    fakeWriteCalls = 0;
    cartWrite(0x2000, 0x05);
    CHECK("cartWrite no longer delegates after detach", fakeWriteCalls == 0);

    /* 5. no-extension 0x22 ROM: ROM-only, runs without crashing */
    CHECK("load synthetic 0x22 ROM without extension", emu_load_rom(rom22, (uint32_t)sizeof rom22) == 1);
    CHECK("g.mbc == 0 (ROM-only) without extension", g.mbc == 0);
    CHECK("emu_cart_builtin(0x22) still 0", emu_cart_builtin(0x22) == 0);
    uint64_t cyc1 = g.cycles;
    emu_run_frame(); emu_run_frame(); emu_run_frame();
    CHECK("3 frames run without crashing", g.cycles > cyc1);
    CHECK("no extension rumble without extension", emu_rumble_active() == 0);

    printf("%d/%d checks passed\n", total - fails, total);
    return fails ? 1 : 0;
}
