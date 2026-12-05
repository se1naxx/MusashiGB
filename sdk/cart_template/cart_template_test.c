/*
 * cart_template_test.c -- test an extension without MusashiGB: a small fake core that
 * plays the core's side of emu_cart.h (the 64-byte state, the 128 KiB RAM, setBanks,
 * setDirty) and a few checks. Copy it with the template and change the checks.
 *
 * Build and run (any OS with a C compiler):
 *   cc -o cart_template_test cart_template_test.c && ./cart_template_test
 */
#include <stdio.h>
#include <string.h>
#include "cart_template.c"   /* the extension itself, compiled into the test */

static int fails, checks;
#define CHECK(cond, ...) do { checks++; if (!(cond)) { fails++; printf("FAIL line %d: ", __LINE__); printf(__VA_ARGS__); printf("\n"); } } while (0)

/* ---- the fake core ---- */
static uint8_t state[EMU_CART_STATE_SIZE], ram[0x20000], rom[0x40000]; /* 256 KiB ROM = 16 banks */
static uint32_t lo, hi;
static int dirty;
static void fSetBanks(uint32_t l, uint32_t h) { lo = l; hi = h; }
static void fSetDirty(void) { dirty = 1; }
static const EmuCartApi *A;
static EmuCartCtx ctx(void) {
    EmuCartCtx c = { state, ram, sizeof ram, rom, sizeof rom, 0, fSetBanks, fSetDirty };
    return c;
}
/* the CPU bus, as the core routes it */
static void wr(uint16_t a, uint8_t v) {
    EmuCartCtx c = ctx();
    if (a < 0x8000) A->write(&c, a, v);
    else if (a >= 0xA000 && a < 0xC000) A->ramWrite(&c, a, v);
}
static uint8_t rd(uint16_t a) {
    EmuCartCtx c = ctx();
    if (a < 0x4000) return rom[lo + a];
    if (a < 0x8000) return rom[hi + a - 0x4000];
    if (a >= 0xA000 && a < 0xC000) return A->ramRead(&c, a);
    return 0xFF;
}

int main(void) {
    for (int b = 0; b < 16; b++) rom[b * 0x4000 + 0x10] = (uint8_t)(0x40 + b); /* bank marker */
    rom[0x147] = CART_TYPE;

    /* the exports and the table, as the host and core check them */
    CHECK(cart_api_version() == EMU_CART_API_VERSION, "cart_api_version");
    CHECK(cart_handles(CART_TYPE) && !cart_handles(0x01), "cart_handles");
    A = cart_api();
    CHECK(A->apiVersion == EMU_CART_API_VERSION && A->structSize == sizeof(EmuCartApi), "table header");
    CHECK(A->init && A->write && A->ramRead && A->ramWrite && A->sramSize && A->sramSave && A->sramLoad, "required entries");
    CHECK(EMU_CART_HAS(A, ramPeek) && !EMU_CART_HAS(A, tick), "optional entries");

    /* ROM load */
    { EmuCartCtx c = ctx(); A->init(&c, 0); }
    CHECK(rd(0x0010) == 0x40 && rd(0x4010) == 0x41, "after init: bank 0 / bank 1");

    /* ROM banking */
    wr(0x2000, 5);  CHECK(rd(0x4010) == 0x45, "bank 5 -> %02X", rd(0x4010));
    wr(0x2000, 0);  CHECK(rd(0x4010) == 0x40, "bank 0 allowed -> %02X", rd(0x4010));
    wr(0x2000, 18); CHECK(rd(0x4010) == 0x42, "bank 18 wraps to 2 -> %02X", rd(0x4010));

    /* RAM: off by default, banked, marks the save dirty */
    CHECK(rd(0xA000) == 0xFF, "RAM off reads FF");
    wr(0x0000, 0x0A);
    wr(0x4000, 2); dirty = 0; wr(0xA123, 0x77);
    CHECK(dirty && ram[2 * 0x2000 + 0x123] == 0x77, "RAM bank 2 write");
    wr(0x4000, 0); CHECK(rd(0xA123) != 0x77, "RAM bank 0 is different");
    wr(0x4000, 2); CHECK(rd(0xA123) == 0x77, "RAM bank 2 read back");
    { EmuCartCtx c = ctx(); CHECK(A->ramPeek(&c, 0xA123) == 0x77, "peek"); }
    wr(0x0000, 0x00); CHECK(rd(0xA123) == 0xFF, "RAM off again");

    /* save file round trip */
    static uint8_t sav[0x8000];
    { EmuCartCtx c = ctx();
      CHECK(A->sramSize(&c) == RAM_SIZE, "sav size");
      CHECK(A->sramSave(&c, sav, sizeof sav) == RAM_SIZE, "sav save");
      memset(ram, 0, sizeof ram);
      CHECK(A->sramLoad(&c, sav, sizeof sav) == 1 && ram[2 * 0x2000 + 0x123] == 0x77, "sav load"); }

    /* save state: the core saves the 64 state bytes and its own bank offsets (lo/hi) and
       RAM; restoring them must bring the mapper back exactly */
    wr(0x2000, 7); wr(0x0000, 0x0A); wr(0x4000, 2);
    uint8_t st[EMU_CART_STATE_SIZE]; memcpy(st, state, sizeof st);
    uint32_t slo = lo, shi = hi;
    wr(0x2000, 1); wr(0x0000, 0); wr(0x4000, 0);
    memcpy(state, st, sizeof st); lo = slo; hi = shi;
    CHECK(rd(0x4010) == 0x47 && rd(0xA123) == 0x77, "state restores ROM bank, RAM enable, RAM bank");

    /* reset: registers back to power-on, RAM kept */
    { EmuCartCtx c = ctx(); A->init(&c, 1); }
    CHECK(rd(0x4010) == 0x41 && ram[2 * 0x2000 + 0x123] == 0x77, "reset keeps RAM, bank 1");

    printf(fails ? "TEMPLATE TEST: %d of %d FAILED\n" : "TEMPLATE TEST: ALL %d PASS\n", fails ? fails : checks, checks);
    return fails != 0;
}
