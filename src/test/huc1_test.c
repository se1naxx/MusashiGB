/* HuC1 unit test (header $0147 = $FF), driven through the cartridge bus.
   Build: cc -O1 -w -DGBC='"path/to/gb.c"' -o huc1_test huc1_test.c
   Spec: gb-docs-ja cartridge/mbc/huc1.md, plus the agreed choices
   (bank 0 stays 0, RAM always accessible in RAM mode, IR reads $C0, $6000 ignored). */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#ifndef GBC
#define GBC "../gb.c"
#endif
#include GBC

static int fails, checks;
#define CHECK(c, ...) do { checks++; if (!(c)) { fails++; printf("FAIL line %d: ", __LINE__); printf(__VA_ARGS__); printf("\n"); } } while (0)

int main(void) {
    /* 1 MB ROM (64 banks), 32 KB RAM (4 banks) — same shape as Pokemon Card GB */
    static uint8_t r[0x100000];
    for (int b = 0; b < 64; b++) { r[b * 0x4000 + 0x200] = (uint8_t)b; r[b * 0x4000 + 0x201] = (uint8_t)(b ^ 0x5A); }
    r[0x147] = 0xFF; r[0x148] = 5; r[0x149] = 3;
    CHECK(emu_load_rom(r, sizeof r), "load");
    CHECK(emu_sram_size() == 0x8000, "sram size %u (want 32768)", emu_sram_size());

    /* ROM banks 0..63 at $4000, bank 0 stays 0 */
    int bad = 0;
    for (int b = 63; b >= 0; b--) {
        busWrite(0x2000, (uint8_t)b);
        if (busRead(0x4200) != b || busRead(0x4201) != (uint8_t)(b ^ 0x5A)) { if (bad++ < 4) printf("  bank %d -> %02X\n", b, busRead(0x4200)); }
    }
    CHECK(bad == 0, "ROM banking: %d of 64 banks wrong", bad);
    busWrite(0x2000, 0); CHECK(busRead(0x4200) == 0, "bank 0 write shows bank %d (want 0)", busRead(0x4200));
    busWrite(0x2000, 64 + 5); CHECK(busRead(0x4200) == 5, "bank 69 should wrap to 5, got %d", busRead(0x4200));
    CHECK(busRead(0x0200) == 0, "$0000-3FFF must stay bank 0");
    busWrite(0x6000, 1); busWrite(0x2000, 0x21);
    CHECK(busRead(0x4200) == 0x21 && busRead(0x0200) == 0, "$6000 write must be ignored");

    /* RAM: 4 banks, readable without $0A, distinct contents */
    busWrite(0x0000, 0x00);                       /* RAM mode (anything but $0E) */
    for (int b = 0; b < 4; b++) { busWrite(0x4000, (uint8_t)b); busWrite(0xA000, (uint8_t)(0x10 + b)); busWrite(0xBFFF, (uint8_t)(0x80 + b)); }
    bad = 0;
    for (int b = 0; b < 4; b++) { busWrite(0x4000, (uint8_t)b); if (busRead(0xA000) != 0x10 + b || busRead(0xBFFF) != 0x80 + b) bad++; }
    CHECK(bad == 0, "RAM banks: %d of 4 wrong", bad);
    busWrite(0x0000, 0x0A); busWrite(0x4000, 2);
    CHECK(busRead(0xA000) == 0x12, "RAM after $0A: %02X", busRead(0xA000));

    /* IR mode */
    busWrite(0x0000, 0x0E);
    CHECK(busRead(0xA000) == 0xC0, "IR read %02X (want C0)", busRead(0xA000));
    busWrite(0xA000, 0x01);                       /* transmitter on: must not touch RAM */
    CHECK(busRead(0xA000) == 0xC0, "IR read after LED on %02X", busRead(0xA000));
    busWrite(0x0000, 0x00);
    CHECK(busRead(0xA000) == 0x12, "IR write leaked into RAM: %02X", busRead(0xA000));

    /* .sav round trip */
    static uint8_t sav[0x8000 + 64];
    uint32_t n = emu_sram_save(sav, sizeof sav);
    CHECK(n == 0x8000, "save size %u", n);
    CHECK(sav[2 * 0x2000] == 0x12 && sav[3 * 0x2000 + 0x1FFF] == 0x83, "save layout (bank b at b*0x2000)");
    CHECK(emu_load_rom(r, sizeof r), "reload");
    CHECK(emu_sram_load(sav, n), "sram load");
    busWrite(0x0000, 0x00); busWrite(0x4000, 3);
    CHECK(busRead(0xBFFF) == 0x83, "after .sav load: %02X", busRead(0xBFFF));

    printf("HuC1: %d/%d checks passed\n", checks - fails, checks);
    return fails != 0;
}
