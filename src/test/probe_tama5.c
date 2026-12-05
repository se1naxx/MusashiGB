/* TAMA5 step 1 probe: register protocol, bank switching, 32-byte internal
 * RAM roundtrip, unknown-command record. Save fix: the 32-byte internal RAM
 * lives in g.ram[0..31] (battery-backed via emu_sram_size/save/load).
 * Usage: probe_tama5 <tama5-rom>
 * Drives busRead/busWrite directly; the CPU does not step.
 * Expected: all checks PASS. */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include "../core/gb.c"

static int fails = 0;
#define CHECK(name, cond) do { \
    printf("%-28s %s\n", (name), (cond) ? "PASS" : "FAIL"); \
    if (!(cond)) fails++; \
} while (0)

/* write a TAMA5 register: select via $A001, then store via $A000 */
static void tama5_set(int reg, int val) {
    busWrite(0xA001, (uint8_t)reg);
    busWrite(0xA000, (uint8_t)val);
}

int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    FILE *f = fopen(argv[1], "rb");
    if (!f) { fprintf(stderr, "no rom\n"); return 1; }
    size_t n = fread(buf, 1, sizeof buf, f); fclose(f);
    emu_set_option("boot_anim", 0);
    emu_load_rom(buf, (uint32_t)n);

    CHECK("mbc==8 (TAMA5)", g.mbc == MBC_TAMA5);
    CHECK("rom_bank init 1", g.tama5_rom_bank == 1);
    CHECK("resp init 0xFF", g.tama5_resp == 0xFF);
    CHECK("unk init 0xFF", g.tama5_unk == 0xFF);
    CHECK("read $A000 after reset 0xFF", busRead(0xA000) == 0xFF);

    /* save fix: battery-backed 32-byte internal RAM in g.ram[0..31] */
    CHECK("battery==1", g.battery == 1);
    CHECK("ramSize==32", g.ramSize == 32);
    CHECK("hasRtc==0", g.hasRtc == 0);
    CHECK("sram_size==32", emu_sram_size() == 32);
    { int allff = 1; for (int i = 0; i < 32; i++) if (g.ram[i] != 0xFF) allff = 0;
      CHECK("ram[0..31] init $FF", allff); }

    /* ready handshake: select 0x0A, read anywhere in $A000-$BFFF */
    busWrite(0xA001, 0x0A);
    CHECK("ready $A000 == 0xF1", busRead(0xA000) == 0xF1);
    CHECK("ready $BFFF == 0xF1", busRead(0xBFFF) == 0xF1);
    CHECK("ready $A123 == 0xF1", busRead(0xA123) == 0xF1);

    /* ROM banking: $0000-$3FFF fixed bank 0, $4000-$7FFF switchable */
    CHECK("bank0 fixed $0000", busRead(0x0000) == buf[0x0000]);
    CHECK("bank1 $4000", busRead(0x4000) == buf[0x4000]);
    tama5_set(0x00, 0x02); tama5_set(0x01, 0x00);
    CHECK("bank 2 selected", g.tama5_rom_bank == 2);
    CHECK("bank2 $4000", busRead(0x4000) == buf[0x8000]);
    CHECK("bank0 still $0000", busRead(0x0000) == buf[0x0000]);
    tama5_set(0x00, 0x0F); tama5_set(0x01, 0x01);
    CHECK("bank 31 selected", g.tama5_rom_bank == 31);
    CHECK("bank31 $4000", busRead(0x4000) == buf[31 * 0x4000]);
    tama5_set(0x00, 0x00); tama5_set(0x01, 0x00);
    CHECK("bank 0 (no fixup)", g.tama5_rom_bank == 0);
    CHECK("bank0 $4000", busRead(0x4000) == buf[0x0000]);

    /* cartWrite (ROM-area write) must not change the bank */
    tama5_set(0x00, 0x02); tama5_set(0x01, 0x00);
    busWrite(0x2000, 0x07);
    CHECK("ROM write ignored", g.tama5_rom_bank == 2 && busRead(0x4000) == buf[0x8000]);

    /* 32-byte internal RAM: write 0xAB to address 5, read it back.
       The live copy is g.ram[0..31] (tama5_ram is unused spare). */
    tama5_set(0x04, 0x0B); tama5_set(0x05, 0x0A);
    tama5_set(0x06, 0x00); tama5_set(0x07, 0x05); /* cmd 000, addr 5: write */
    CHECK("ram[5]==0xAB", g.ram[5] == 0xAB);
    tama5_set(0x06, 0x02); tama5_set(0x07, 0x05); /* cmd 001, addr 5: read */
    CHECK("data==0xAB", g.tama5_data == 0xAB);
    busWrite(0xA001, 0x0C);
    CHECK("read 0x0C == 0xFB", busRead(0xA000) == 0xFB);
    busWrite(0xA001, 0x0D);
    CHECK("read 0x0D == 0xFA", busRead(0xA000) == 0xFA);

    /* unknown (RTC) command: recorded, ignored, no crash */
    tama5_set(0x06, 0x04); tama5_set(0x07, 0x00); /* cmd 010 */
    CHECK("unk recorded 0x40", g.tama5_unk == 0x40);
    CHECK("data unchanged", g.tama5_data == 0xAB);

    /* reset restores initial state, but the save data in g.ram survives */
    emu_reset();
    CHECK("reset mbc==8", g.mbc == MBC_TAMA5);
    CHECK("reset rom_bank 1", g.tama5_rom_bank == 1);
    CHECK("reset resp 0xFF", g.tama5_resp == 0xFF);
    CHECK("reset read 0xFF", busRead(0xA000) == 0xFF);
    CHECK("reset keeps ram[5]", g.ram[5] == 0xAB);
    CHECK("reset keeps sram_size", emu_sram_size() == 32);

    printf(fails ? "TAMA5 PROBE: %d FAILURES\n" : "TAMA5 PROBE: ALL PASS\n", fails);
    return fails != 0;
}
