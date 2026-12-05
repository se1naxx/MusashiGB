/* HuC1 probe: synthetic 1 MB / 64-bank ROM + 32 KiB / 4-bank RAM cart
 * (same shape as Pokemon Card GB JP). No real ROM needed: the ROM image
 * is built in memory, each bank filled with its own bank number, then
 * emu_load_rom. Usage: ./probe_huc1 (no arguments).
 * Covers the same 4 areas as Claude's 17-item HuC1 test:
 *   1. ROM bank 0-63 switching (bank 0 written -> bank 0 visible, 0 stays 0)
 *   2. RAM 4 banks read/write
 *   3. $0E -> IR mode returns $C0
 *   4. .sav save/load roundtrip
 * plus: $6000-7FFF writes ignored, $0A/$00 stay in RAM mode, IR TX state.
 * Expected: all checks PASS. */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include "../core/gb.c"

static int fails = 0;
static int total = 0;
#define CHECK(name, cond) do { \
    total++; \
    printf("%-34s %s\n", (name), (cond) ? "PASS" : "FAIL"); \
    if (!(cond)) fails++; \
} while (0)

/* build a synthetic HuC1 ROM: 1 MB, 64 banks; bank N filled with byte N.
   Header: $0147 = 0xFF (HuC1), $0148 = 0x06 (1 MB), $0149 = 0x03 (32 KiB RAM).
   The header is written after the fill so bank 0's marker byte (rom[0])
   stays 0x00. Header/global checksums are computed for realism. */
static uint8_t *build_rom(void) {
    static uint8_t romimg[0x100000];
    for (int b = 0; b < 64; b++)
        memset(romimg + (size_t)b * 0x4000, (uint8_t)b, 0x4000);
    /* entry point */
    romimg[0x100] = 0x00; romimg[0x101] = 0xC3; romimg[0x102] = 0x50; romimg[0x103] = 0x01;
    memcpy(romimg + 0x134, "HUC1TEST", 8);
    romimg[0x147] = 0xFF; /* HuC1 */
    romimg[0x148] = 0x06; /* 1 MB ROM */
    romimg[0x149] = 0x03; /* 32 KiB RAM */
    romimg[0x14A] = 0x01;
    romimg[0x14B] = 0x33;
    /* header checksum: chk = 0; for $0134..$014C: chk = chk - rom[i] - 1 */
    int chk = 0;
    for (int i = 0x134; i <= 0x14C; i++) chk = chk - romimg[i] - 1;
    romimg[0x14D] = (uint8_t)(chk & 0xFF);
    /* global checksum: sum of all bytes except $014E/$014F */
    uint32_t sum = 0;
    for (int i = 0; i < 0x100000; i++) if (i != 0x14E && i != 0x14F) sum += romimg[i];
    romimg[0x14E] = (uint8_t)(sum >> 8);
    romimg[0x14F] = (uint8_t)(sum & 0xFF);
    return romimg;
}

int main(void) {
    static uint8_t sav[0x8000 + 64];
    emu_set_option("boot_anim", 0);
    emu_load_rom(build_rom(), 0x100000);

    /* ---- identification ---- */
    CHECK("mbc==9 (HuC1)", g.mbc == 9);
    CHECK("battery==1", g.battery == 1);
    CHECK("hasRtc==0", g.hasRtc == 0);
    CHECK("romBanks==64", g.romBanks == 64);
    CHECK("ramSize==0x8000", g.ramSize == 0x8000);
    CHECK("ramEn==1 (always)", g.ramEn == 1);
    CHECK("sizeof(GB)==274808", sizeof(GB) == 274808);
    CHECK("state_size==274808", emu_state_size() == 274808);

    /* ---- ROM bank switching (read $4000 = first byte of the window) ---- */
    CHECK("initial bank 1", busRead(0x4000) == 0x01);
    busWrite(0x2000, 0x00);
    CHECK("bank 0 stays 0", busRead(0x4000) == 0x00);
    busWrite(0x2000, 0x02);
    CHECK("bank 2", busRead(0x4000) == 0x02);
    busWrite(0x2000, 0x3F);
    CHECK("bank 63", busRead(0x4000) == 0x3F);
    busWrite(0x2000, 0x40); /* 64 -> wraps to 0 (64 % 64) */
    CHECK("bank 64 wraps to 0", busRead(0x4000) == 0x00);
    busWrite(0x2000, 0xFF); /* 255 -> wraps to 63 (255 % 64) */
    CHECK("bank 255 wraps to 63", busRead(0x4000) == 0x3F);
    /* $6000-7FFF writes are ignored: bank must not change */
    busWrite(0x2000, 0x05);
    busWrite(0x6000, 0x00);
    CHECK("$6000 write ignored", busRead(0x4000) == 0x05);
    busWrite(0x6000, 0x3F);
    CHECK("$6000 write ignored 2", busRead(0x4000) == 0x05);
    busWrite(0x2000, 0x01); /* back to bank 1 */

    /* ---- RAM banks (4 x 8 KiB) ---- */
    /* write a distinct marker to each RAM bank at $A000 */
    for (int b = 0; b < 4; b++) {
        busWrite(0x4000, (uint8_t)b);
        busWrite(0xA000, (uint8_t)(0xA0 + b));
    }
    { int ok = 1;
      for (int b = 0; b < 4; b++) {
          busWrite(0x4000, (uint8_t)b);
          if (busRead(0xA000) != (uint8_t)(0xA0 + b)) ok = 0;
      }
      CHECK("RAM 4 banks isolated", ok); }
    /* RAM bank masking: bank 4 wraps to 0, bank 7 wraps to 3 */
    busWrite(0x4000, 0x04);
    CHECK("RAM bank 4 wraps to 0", busRead(0xA000) == 0xA0);
    busWrite(0x4000, 0x07);
    CHECK("RAM bank 7 wraps to 3", busRead(0xA000) == 0xA3);
    busWrite(0x4000, 0x00);

    /* ---- RAM/IR mode switching ---- */
    busWrite(0x0000, 0x0E); /* IR mode */
    CHECK("IR mode: read $A000==0xC0", busRead(0xA000) == 0xC0);
    CHECK("IR mode: huc1_ir==1", g.huc1_ir == 1);
    busWrite(0xA000, 0x01); /* IR transmitter on */
    CHECK("IR TX on", g.huc1_ir_tx == 1);
    busWrite(0xA000, 0x00); /* IR transmitter off */
    CHECK("IR TX off", g.huc1_ir_tx == 0);
    /* IR writes must not touch the RAM (bank 0 marker intact) */
    busWrite(0x0000, 0x00); /* back to RAM mode */
    CHECK("RAM mode after 0x00", g.huc1_ir == 0);
    CHECK("RAM intact after IR", busRead(0xA000) == 0xA0);
    /* 0x0A (the MBC RAM-enable value) is RAM mode, not a disable */
    busWrite(0x0000, 0x0A);
    CHECK("0x0A -> RAM mode", g.huc1_ir == 0);
    CHECK("RAM works after 0x0A", busRead(0xA000) == 0xA0);
    busWrite(0xA000, 0x5A);
    CHECK("RAM write after 0x0A", busRead(0xA000) == 0x5A);
    busWrite(0xA000, 0xA0); /* restore marker */

    /* ---- .sav save/load roundtrip ---- */
    CHECK("sram_size==32768", emu_sram_size() == 32768);
    /* distinct pattern per RAM bank, offset 0x100 for the check */
    for (int b = 0; b < 4; b++) {
        busWrite(0x4000, (uint8_t)b);
        busWrite(0xA100, (uint8_t)(0x30 + b * 7));
    }
    memset(sav, 0xCC, sizeof sav);
    uint32_t sn = emu_sram_save(sav, sizeof sav);
    CHECK("save returns 32768", sn == 32768);
    /* corrupt the RAM, then load back */
    for (int b = 0; b < 4; b++) {
        busWrite(0x4000, (uint8_t)b);
        busWrite(0xA100, 0x00);
    }
    int lr = emu_sram_load(sav, sn);
    CHECK("load returns 1", lr == 1);
    { int ok = 1;
      for (int b = 0; b < 4; b++) {
          busWrite(0x4000, (uint8_t)b);
          if (busRead(0xA100) != (uint8_t)(0x30 + b * 7)) ok = 0;
          if (busRead(0xA000) != (uint8_t)(0xA0 + b)) ok = 0;
      }
      CHECK("RAM banks restored", ok); }
    /* reset keeps the RAM (emu_reset preserves g.ram) */
    emu_reset();
    CHECK("reset keeps mbc==9", g.mbc == 9);
    CHECK("reset keeps ramEn==1", g.ramEn == 1);
    { int ok = 1;
      for (int b = 0; b < 4; b++) {
          busWrite(0x4000, (uint8_t)b);
          if (busRead(0xA100) != (uint8_t)(0x30 + b * 7)) ok = 0;
      }
      CHECK("reset keeps RAM", ok); }

    if (fails) printf("HUC1 PROBE: %d/%d FAILURES\n", fails, total);
    else printf("HUC1 PROBE: ALL %d PASS\n", total);
    return fails != 0;
}
