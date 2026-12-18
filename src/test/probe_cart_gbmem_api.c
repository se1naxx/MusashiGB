/* Probe: cart API GB Memory additions (2026-12-18) core side.
 * Covers: emu_cart_attach_claimed owns a built-in header type ($19)
 * while plain emu_cart_attach is ignored for it; emu_cart_set_map
 * forwards to setMap; romRead overrides $0100-$01FF on the CPU and
 * debugger paths; wantReset restarts at $0100 keeping ctx->state
 * and ctx->ram (chip reset), while a user emu_reset clears the
 * state. Synthetic ROM only, no cartridge data.
 * Usage: ./probe_cart_gbmem_api. Expected: all checks PASS. */
#include <stdio.h>
#include <string.h>
#include <stdint.h>
#include "../core/gb.c"

static int fails = 0, total = 0;
#define CHECK(name, cond) do { total++; \
    if (!(cond)) { printf("FAIL: %s\n", name); fails++; } \
    else printf("PASS: %s\n", name); } while (0)

/* fake GB Memory-ish extension: state[0]=entry, state[1]=map byte,
   state[2]=reset request, state[3]=init count */
static void fInit(EmuCartCtx *c, int resetOnly) {
    (void)resetOnly; c->state[3]++; c->setBanks(0, 0x4000);
}
static void fWrite(EmuCartCtx *c, uint16_t a, uint8_t v) {
    if (a == 0x013F && v == 0xA5) { c->state[0] = 2; c->state[2] = 1; }
}
static uint8_t fRamRead(EmuCartCtx *c, uint16_t a) { (void)a; return c->ram[0]; }
static void fRamWrite(EmuCartCtx *c, uint16_t a, uint8_t v) { (void)a; c->ram[0] = v; c->setDirty(); }
static uint32_t fSramSize(EmuCartCtx *c) { (void)c; return 0x20000; }
static uint32_t fSramSave(EmuCartCtx *c, uint8_t *b, uint32_t m) { (void)c; (void)b; (void)m; return 0; }
static int fSramLoad(EmuCartCtx *c, const uint8_t *b, uint32_t n) { (void)c; (void)b; (void)n; return 1; }
static int fWantReset(EmuCartCtx *c) {
    if (!c->state[2]) return 0;
    c->state[2] = 0; return 1; /* once per request */
}
static void fSetMap(EmuCartCtx *c, const uint8_t *map, uint32_t n) {
    if (n > 3) c->state[1] = map[3];
}
static int fRomRead(EmuCartCtx *c, uint16_t a) {
    (void)c; return a == 0x0120 ? 0x21 : -1;
}
static const EmuCartApi fakeApi = {
    EMU_CART_API_VERSION, sizeof(EmuCartApi),
    fInit, fWrite, fRamRead, fRamWrite, fSramSize, fSramSave, fSramLoad,
    0, 0, 0, 0, fWantReset, fSetMap, fRomRead
};

static uint8_t romBuf[0x100000];
static void makeRom(void) {
    memset(romBuf, 0, sizeof romBuf);
    romBuf[0x100] = 0x00; romBuf[0x101] = 0xC3; /* NOP; JP $0150 */
    romBuf[0x102] = 0x50; romBuf[0x103] = 0x01;
    romBuf[0x147] = 0x19; romBuf[0x148] = 0x02; /* menu header: MBC5, 128 KiB */
    romBuf[0x150] = 0x18; romBuf[0x151] = 0xFE; /* JR -2 */
}

int main(void) {
    makeRom();
    bootAnim = 0;
    /* plain attach: built-in $19 wins, extension ignored */
    CHECK("plain attach accepted", emu_cart_attach(&fakeApi) == 1);
    CHECK("load (plain)", emu_load_rom(romBuf, sizeof romBuf) == 1);
    CHECK("plain attach ignored for built-in", g.mbc == 5);
    /* claimed attach: extension owns the cartridge */
    CHECK("claimed attach accepted", emu_cart_attach_claimed(&fakeApi) == 1);
    CHECK("load (claimed)", emu_load_rom(romBuf, sizeof romBuf) == 1);
    CHECK("claimed owns built-in type", g.mbc == MBC_EXT);
    CHECK("sram size from extension", emu_sram_size() == 0x20000);
    /* setMap forwards */
    { uint8_t map[256]; memset(map, 0, sizeof map); map[3] = 0x5A;
      emu_cart_set_map(map, sizeof map); }
    CHECK("setMap forwarded", g.reserved[sizeof g.reserved - EMU_CART_STATE_SIZE + 1] == 0x5A);
    /* romRead override on CPU + debugger paths */
    CHECK("romRead CPU path", busRead(0x0120) == 0x21);
    CHECK("romRead debugger path", rawRead(0x0120) == 0x21);
    CHECK("romRead -1 falls through", busRead(0x0121) == romBuf[0x121]);
    /* chip reset: write the command, run, entry+ram survive, pc restarts */
    g.ram[0] = 0x77;
    busWrite(0x013F, 0xA5);
    for (int i = 0; i < 10; i++) step();
    CHECK("wantReset kept entry", g.reserved[sizeof g.reserved - EMU_CART_STATE_SIZE] == 2);
    CHECK("wantReset kept ram", g.ram[0] == 0x77);
    CHECK("wantReset restarted into game code", g.pc >= 0x0100 && g.pc <= 0x0152);
    /* user reset clears the extension state (back to menu) */
    emu_reset();
    CHECK("user reset clears state", g.reserved[sizeof g.reserved - EMU_CART_STATE_SIZE] == 0);
    CHECK("user reset keeps extension", g.mbc == MBC_EXT);
    /* detach */
    CHECK("detach", emu_cart_attach(0) == 1);
    CHECK("load after detach is MBC5", emu_load_rom(romBuf, sizeof romBuf) == 1 && g.mbc == 5);
    printf("%d/%d checks passed\n", total - fails, total);
    return fails != 0;
}
