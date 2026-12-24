/* MMM01 whole-cart dump: the core reads the cartridge type from the menu
   header in the last 32 KB (Pan Docs), so an attached cart extension for
   $0B-$0D owns the cartridge instead of the first game's MBC1 header.
   Build: cc -O1 -w -DGBC='"path/to/gb.c"' -o mmm01_type_test mmm01_type_test.c */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#ifndef GBC
#define GBC "../core/gb.c"
#endif
#include GBC
#include "probe_rom.h"

static int fails, checks;
#define CHECK(c, ...) do { checks++; if (!(c)) { fails++; printf("FAIL line %d: ", __LINE__); printf(__VA_ARGS__); printf("\n"); } } while (0)

static int inits;
static void fInit(EmuCartCtx *c, int r) { (void)c; (void)r; inits++; }
static void fWrite(EmuCartCtx *c, uint16_t a, uint8_t v) { (void)c; (void)a; (void)v; }
static uint8_t fRamRead(EmuCartCtx *c, uint16_t a) { (void)c; (void)a; return 0xFF; }
static void fRamWrite(EmuCartCtx *c, uint16_t a, uint8_t v) { (void)c; (void)a; (void)v; }
static uint32_t fSize(EmuCartCtx *c) { (void)c; return 0x2000; }
static uint32_t fSave(EmuCartCtx *c, uint8_t *b, uint32_t m) { (void)c; (void)b; (void)m; return 0; }
static int fLoad(EmuCartCtx *c, const uint8_t *b, uint32_t s) { (void)c; (void)b; (void)s; return 1; }


static void header(uint8_t *h, uint8_t type) {
    probe_fill_logo_area(h);
    h[0x147] = type;
    probe_fix_header_checksum(h);
}

int main(void) {
    static uint8_t r[0x100000];
    EmuCartApi api;
    memset(&api, 0, sizeof api);
    api.apiVersion = EMU_CART_API_VERSION; api.structSize = sizeof api;
    api.init = fInit; api.write = fWrite; api.ramRead = fRamRead; api.ramWrite = fRamWrite;
    api.sramSize = fSize; api.sramSave = fSave; api.sramLoad = fLoad;

    header(r, 0x01);                        /* first game: MBC1 */
    header(r + sizeof r - 0x8000, 0x0D);    /* menu: MMM01+RAM+BATTERY */
    CHECK(emu_cart_attach(&api), "attach");
    CHECK(emu_load_rom(r, sizeof r), "load");
    CHECK(g.mbc == MBC_EXT && inits > 0, "MMM01 menu header: extension owns the cart (mbc=%d)", g.mbc);

    r[sizeof r - 0x8000 + 0x104] ^= 1;      /* menu logo area differs from the start header's: the start header wins (same as the host) */
    inits = 0;
    CHECK(emu_load_rom(r, sizeof r), "load logo");
    CHECK(g.mbc == 1 && inits == 0, "mismatched menu logo: MBC1 (mbc=%d)", g.mbc);
    r[sizeof r - 0x8000 + 0x104] ^= 1;

    memset(r + 0x104, 0, 48);               /* both logo areas blank: they match but are not trusted */
    memset(r + sizeof r - 0x8000 + 0x104, 0, 48);
    inits = 0;
    CHECK(emu_load_rom(r, sizeof r), "load blank logo");
    CHECK(g.mbc == 1 && inits == 0, "blank logo areas: MBC1 (mbc=%d)", g.mbc);
    probe_fill_logo_area(r);
    probe_fill_logo_area(r + sizeof r - 0x8000);

    r[sizeof r - 0x8000 + 0x14D] ^= 1;      /* bad menu checksum: the start header wins */
    inits = 0;
    CHECK(emu_load_rom(r, sizeof r), "load 2");
    CHECK(g.mbc == 1 && inits == 0, "bad menu checksum: MBC1 (mbc=%d)", g.mbc);

    printf("MMM01 TYPE TEST: %d of %d %s\n", fails ? fails : checks, checks, fails ? "FAILED" : "PASS");
    return fails ? 1 : 0;
}
