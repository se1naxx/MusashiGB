/* Probe: MBC1M banking (Bomberman Collection white-screen investigation).
 * Builds a synthetic 1 MB MBC1M ROM in memory (MBC1 header, the same
 * logo-area pattern at 0x104 and at 0x40104 so mbc1m=1, a marker at
 * the start of each 16 KB bank), loads it, and checks the multicart
 * banking against real hardware behaviour (Mooneye multicart_rom_8Mb,
 * verified on a genuine MBC1B1 chip, and Pan Docs):
 *   The 00->01 translation applies to the FULL 5-bit bank1 register
 *   (Pan Docs: "the full 5 bit register is still used for 00->01
 *   translation"), and only then are the low 4 bits used for banking.
 *   So bank1=0 maps to 1, and bank1=16 (low 4 bits 0) is how a real
 *   multicart selects bank 0x10 / 0x20 / 0x30:
 *   bank1=0,  bank2=0 -> bank 0x01
 *   bank1=0,  bank2=1 -> bank 0x11
 *   bank1=16, bank2=0 -> bank 0x00
 *   bank1=16, bank2=1 -> bank 0x10 (second game's first bank)
 *   bank1=16, bank2=3 -> bank 0x30 (fourth game's first bank)
 *   bank1=5,  bank2=2 -> bank 0x25
 *   bank1=0x0F,bank2=1 -> bank 0x1F
 * Also checks mode 1 (game select): the 0000-3FFF area maps to
 * bank2<<4 (0x00/0x10/0x20/0x30).
 * And a plain 512 KB MBC1 ROM (no second logo area, mbc1m=0):
 * writing bank1=0 must still map bank 1 (the classic 0 -> 1 fixup).
 * Usage: ./probe_mbc1m_bank0
 * Exit 0 = all checks PASS, 1 = any FAIL.
 */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include "../core/gb.c"
#include "probe_rom.h"

static int npass, nfail;
#define CHECK(c, ...) do { \
    if (c) { npass++; printf("PASS: "); printf(__VA_ARGS__); printf("\n"); } \
    else { nfail++; printf("FAIL: "); printf(__VA_ARGS__); printf("\n"); } \
} while (0)


/* Build a synthetic MBC1 ROM of romBanks 16 KB banks. If mbc1m, put
   the same logo-area pattern at 0x40104 too (second game's header).
   Every bank gets a distinct marker byte at its start (the bank
   number). */
static uint8_t *makeRom(int romBanks, int mbc1m, uint32_t *outSize) {
    uint32_t size = (uint32_t)romBanks * 0x4000u;
    uint8_t *r = (uint8_t *)calloc(1, size);
    if (!r) return NULL;
    probe_fill_logo_area(r);
    if (mbc1m) probe_fill_logo_area(r + 0x40000);
    r[0x147] = 0x03; /* MBC1+RAM+BATTERY */
    r[0x148] = romBanks == 64 ? 0x06 : 0x05; /* 1 MB / 512 KB */
    r[0x149] = 0x02; /* 8 KB RAM */
    /* Header checksum (Pan Docs): chk = 0; for 0x134..0x14C: chk -= rom[i]+1 */
    probe_fix_header_checksum(r);
    for (int b = 0; b < romBanks; b++) r[(uint32_t)b * 0x4000u] = (uint8_t)b;
    *outSize = size;
    return r;
}

/* Select banks the way a multicart game does (MBC1 registers) and
   return the bank number mapped at 0x4000, read through the bus. */
static int selectAndRead(int b1, int b2) {
    busWrite(0x2000, (uint8_t)b1);
    busWrite(0x4000, (uint8_t)b2);
    int hi = (int)(g.hi / 0x4000u);
    int rd = emu_debug_read(0x4000);
    if (hi != rd) printf("  (note: g.hi bank %02X but bus read %02X)\n", hi, rd);
    return rd;
}

/* Select banks and return the bank number mapped at 0x0000 (lo area).
   Uses g.lo directly: a bus read at 0x0000 would return the boot stub
   while bootMode is still active (the probe never runs the CPU past
   boot), so it cannot observe the cartridge mapping there. */
static int selectAndReadLo(int b1, int b2) {
    busWrite(0x2000, (uint8_t)b1);
    busWrite(0x4000, (uint8_t)b2);
    return (int)(g.lo / 0x4000u);
}

int main(void) {
    printf("MBC1M bank-0 probe\n");

    /* --- MBC1M (1 MB, logo area at 0x40104) --- */
    uint32_t size;
    uint8_t *r = makeRom(64, 1, &size);
    if (!r) { printf("FAIL: out of memory\n"); return 1; }
    CHECK(emu_load_rom(r, size) == 1, "MBC1M ROM loads");
    CHECK(g.mbc == 1, "mbc == 1 (got %d)", g.mbc);
    CHECK(g.mbc1m == 1, "mbc1m == 1 (got %d)", g.mbc1m);
    CHECK(g.romBanks == 64, "romBanks == 64 (got %d)", g.romBanks);
    /* 00->01 translation on the full 5-bit bank1 register (Mooneye rows
       1/3/5/7: bank1=0 maps to 1). */
    CHECK(selectAndRead(0, 0) == 0x01, "bank1=0 bank2=0 -> bank 0x01 (00->01)");
    CHECK(selectAndRead(0, 1) == 0x11, "bank1=0 bank2=1 -> bank 0x11 (00->01)");
    CHECK(selectAndRead(0, 3) == 0x31, "bank1=0 bank2=3 -> bank 0x31 (00->01)");
    /* bank1=16 has low 4 bits 0: this is how a real multicart selects
       the first bank of a game (Mooneye rows 2/4/6/8). */
    CHECK(selectAndRead(16, 0) == 0x00, "bank1=16 bank2=0 -> bank 0x00");
    CHECK(selectAndRead(16, 1) == 0x10, "bank1=16 bank2=1 -> bank 0x10 (second game)");
    CHECK(selectAndRead(16, 3) == 0x30, "bank1=16 bank2=3 -> bank 0x30 (fourth game)");
    CHECK(selectAndRead(5, 2) == 0x25, "bank1=5 bank2=2 -> bank 0x25");
    CHECK(selectAndRead(1, 1) == 0x11, "bank1=1 bank2=1 -> bank 0x11");
    CHECK(selectAndRead(0x0F, 1) == 0x1F, "bank1=0x0F bank2=1 -> bank 0x1F");
    CHECK(selectAndRead(0x1F, 1) == 0x1F, "bank1=0x1F bank2=1 -> bank 0x1F (top bit ignored)");
    /* Mode 1 (game select): 0000-3FFF maps to bank2<<4. */
    busWrite(0x6000, 0x01); /* mode 1 */
    CHECK(selectAndReadLo(1, 0) == 0x00, "mode1: bank2=0 -> lo bank 0x00");
    CHECK(selectAndReadLo(1, 1) == 0x10, "mode1: bank2=1 -> lo bank 0x10");
    CHECK(selectAndReadLo(1, 2) == 0x20, "mode1: bank2=2 -> lo bank 0x20");
    CHECK(selectAndReadLo(1, 3) == 0x30, "mode1: bank2=3 -> lo bank 0x30");
    busWrite(0x6000, 0x00); /* back to mode 0 */
    free(r);

    /* --- plain MBC1 (512 KB, no logo area at 0x40104) --- */
    r = makeRom(32, 0, &size);
    if (!r) { printf("FAIL: out of memory\n"); return 1; }
    CHECK(emu_load_rom(r, size) == 1, "plain MBC1 ROM loads");
    CHECK(g.mbc == 1, "mbc == 1 (got %d)", g.mbc);
    CHECK(g.mbc1m == 0, "mbc1m == 0 (got %d)", g.mbc1m);
    CHECK(selectAndRead(0, 0) == 0x01, "plain MBC1: bank1=0 -> bank 1 (0->1 fixup kept)");
    CHECK(selectAndRead(5, 0) == 0x05, "plain MBC1: bank1=5 -> bank 5");
    CHECK(selectAndRead(0, 1) == 0x01, "plain MBC1: bank1=0 bank2=1 -> bank 0x21 wraps to 1 (32 banks)");
    free(r);

    /* --- detection edge cases --- */
    /* 1 MB but the logo area at 0x40104 differs: not a multicart. */
    r = makeRom(64, 1, &size);
    if (!r) { printf("FAIL: out of memory\n"); return 1; }
    r[0x40104] ^= 0xFF; /* corrupt one logo-area byte in the second game */
    CHECK(emu_load_rom(r, size) == 1, "1 MB ROM with mismatched logo area loads");
    CHECK(g.mbc1m == 0, "mismatched logo area at 0x40104 -> mbc1m == 0 (plain MBC1)");
    free(r);
    /* 1 MB with both logo areas blank: they match but are not a
       multicart marker. */
    r = makeRom(64, 1, &size);
    if (!r) { printf("FAIL: out of memory\n"); return 1; }
    memset(r + 0x104, 0, 48);
    memset(r + 0x40104, 0, 48);
    CHECK(emu_load_rom(r, size) == 1, "1 MB ROM with blank logo areas loads");
    CHECK(g.mbc1m == 0, "blank logo areas -> mbc1m == 0 (plain MBC1)");
    free(r);
    /* 2 MB ROM with a logo area at 0x40104: not 1 MB, so not a multicart. */
    r = makeRom(128, 1, &size);
    if (!r) { printf("FAIL: out of memory\n"); return 1; }
    CHECK(emu_load_rom(r, size) == 1, "2 MB ROM loads");
    CHECK(g.romBanks == 128, "romBanks == 128 (got %d)", g.romBanks);
    CHECK(g.mbc1m == 0, "2 MB ROM -> mbc1m == 0 (detection is 1 MB only)");
    free(r);
    /* 1 MB ROM whose header claims 512 KB ($0148=0x05): detection uses
       the file size, so it is still a multicart. */
    r = makeRom(64, 1, &size);
    if (!r) { printf("FAIL: out of memory\n"); return 1; }
    r[0x148] = 0x05;
    CHECK(emu_load_rom(r, size) == 1, "1 MB ROM with $0148=512 KB loads");
    CHECK(g.mbc1m == 1, "file size 1 MB -> mbc1m == 1 even if $0148 says 512 KB");
    free(r);

    printf("%d PASS, %d FAIL\n", npass, nfail);
    return nfail ? 1 : 0;
}
