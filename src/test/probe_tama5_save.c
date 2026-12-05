/* TAMA5 save-fix probe: 32-byte internal RAM save/load roundtrip and
 * reset preservation. Usage: probe_tama5_save <tama5-rom>
 * Steps: write a pattern via the TAMA5 protocol -> emu_sram_save ->
 * corrupt g.ram -> emu_sram_load -> verify match (via g.ram and via the
 * TAMA5 read protocol) -> emu_reset -> verify the data survives.
 * Expected: all checks PASS. .sav is 32 bytes only (no RTC trailer). */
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

/* write one byte to the 32-byte internal RAM via the TAMA5 protocol.
   Address is 5 bits: regs[0x06] bit 0 = address bit 4, regs[0x07] = bits 3-0. */
static void tama5_write_ram(int addr, int val) {
    tama5_set(0x04, val & 0x0F);
    tama5_set(0x05, (val >> 4) & 0x0F);
    tama5_set(0x06, (addr >> 4) & 1);  /* cmd 000 (write), addr bit 4 */
    tama5_set(0x07, addr & 0x0F);
}

/* read one byte from the 32-byte internal RAM via the TAMA5 protocol */
static int tama5_read_ram(int addr) {
    tama5_set(0x06, 0x02 | ((addr >> 4) & 1)); /* cmd 001 (read), addr bit 4 */
    tama5_set(0x07, addr & 0x0F);
    busWrite(0xA001, 0x0C);
    int lo = busRead(0xA000) & 0x0F;
    busWrite(0xA001, 0x0D);
    int hi = busRead(0xA000) & 0x0F;
    return (hi << 4) | lo;
}

int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    static uint8_t sav[256];
    FILE *f = fopen(argv[1], "rb");
    if (!f) { fprintf(stderr, "no rom\n"); return 1; }
    size_t n = fread(buf, 1, sizeof buf, f); fclose(f);
    emu_set_option("boot_anim", 0);
    emu_load_rom(buf, (uint32_t)n);

    /* .sav shape: 32 bytes only, no RTC trailer (TAMA5 has no RTC) */
    CHECK("battery==1", g.battery == 1);
    CHECK("ramSize==32", g.ramSize == 32);
    CHECK("hasRtc==0", g.hasRtc == 0);
    CHECK("sram_size==32", emu_sram_size() == 32);

    /* write a distinctive pattern to all 32 bytes via the protocol */
    uint8_t pat[32];
    for (int i = 0; i < 32; i++) pat[i] = (uint8_t)((0x5A + i * 13) & 0xFF);
    for (int i = 0; i < 32; i++) tama5_write_ram(i, pat[i]);
    { int ok = 1; for (int i = 0; i < 32; i++) if (g.ram[i] != pat[i]) ok = 0;
      CHECK("g.ram matches pattern", ok); }

    /* save: must return exactly 32 bytes, contents must match */
    memset(sav, 0xCC, sizeof sav);
    uint32_t sn = emu_sram_save(sav, sizeof sav);
    CHECK("save returns 32", sn == 32);
    CHECK("saved bytes match", memcmp(sav, pat, 32) == 0);

    /* corrupt g.ram (fresh load), then load the save back */
    memset(g.ram, 0x00, 32);
    CHECK("corrupted", g.ram[0] == 0x00 && g.ram[31] == 0x00);
    int lr = emu_sram_load(sav, sn);
    CHECK("load returns 1", lr == 1);
    CHECK("g.ram restored", memcmp(g.ram, pat, 32) == 0);

    /* read back through the TAMA5 protocol (what the game sees) */
    { int ok = 1; for (int i = 0; i < 32; i++) if (tama5_read_ram(i) != pat[i]) ok = 0;
      CHECK("protocol read matches", ok); }

    /* reset must preserve the save data (emu_reset keeps g.ram) */
    emu_reset();
    CHECK("reset keeps g.ram", memcmp(g.ram, pat, 32) == 0);
    CHECK("reset keeps sram_size", emu_sram_size() == 32);
    { int ok = 1; for (int i = 0; i < 32; i++) if (tama5_read_ram(i) != pat[i]) ok = 0;
      CHECK("reset protocol read", ok); }
    /* a save taken after reset still holds the same 32 bytes */
    memset(sav, 0xCC, sizeof sav);
    sn = emu_sram_save(sav, sizeof sav);
    CHECK("save after reset 32", sn == 32 && memcmp(sav, pat, 32) == 0);

    /* sram_dirty flag: set by a RAM write, cleared by save/load.
       NB: emu_sram_dirty() clears the flag when called, so capture the
       value first; the CHECK macro evaluates its condition twice. */
    tama5_write_ram(0, 0x11);
    int d1 = emu_sram_dirty();
    CHECK("dirty after write", d1 == 1);
    int d2 = emu_sram_dirty();
    CHECK("dirty cleared", d2 == 0);

    printf(fails ? "TAMA5 SAVE PROBE: %d FAILURES\n" : "TAMA5 SAVE PROBE: ALL PASS\n", fails);
    return fails != 0;
}
