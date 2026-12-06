/* Probe: $FF56 (CGB IR port / RP) readback unit test.
 * Spec (Claude's prototype):
 *  - bits 0,6,7 echo the last written value
 *  - bits 2-5 always 1
 *  - bit 1 is 0 only when read enabled (written bits 6,7 both 1) AND light present
 *  - no light + write $00 -> read $3E
 *  - light blinks at 38kHz, ~30% duty (core-side, from g.cycles)
 * Usage: probe_ir <cgb-rom> <dmg-rom>
 */
#include <stdio.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include "../core/gb.c"

static int fails = 0;
#define CHECK(cond, ...) do { \
    if (!(cond)) { printf("FAIL: "); printf(__VA_ARGS__); printf("\n"); fails++; } \
    else { printf("PASS: "); printf(__VA_ARGS__); printf("\n"); } \
} while (0)

static int load_rom(const char *path, int hw) {
    static uint8_t buf[0x800000];
    FILE *f = fopen(path, "rb");
    if (!f) { printf("cannot open %s\n", path); return 0; }
    size_t n = fread(buf, 1, sizeof buf, f);
    fclose(f);
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", hw);
    if (!emu_load_rom(buf, (uint32_t)n)) { printf("load failed: %s\n", path); return 0; }
    return 1;
}

int main(int argc, char **argv) {
    if (argc < 3) { printf("usage: probe_ir <cgb-rom> <dmg-rom>\n"); return 1; }

    /* --- CGB mode (Chee Chai Alien) --- */
    if (!load_rom(argv[1], 0)) return 1;
    printf("CGB mode: cgb=%d\n", g.cgb);
    CHECK(g.cgb == 1, "CGB mode on");

    /* 1. no light + write $00 -> read $3E */
    emu_set_ir(0);
    ioWrite(0xFF56, 0x00);
    uint8_t r = ioRead(0xFF56);
    CHECK(r == 0x3E, "write $00, no light -> read $%02X (expect $3E)", r);

    /* 2. bits 0,6,7 echo the written value; bits 2-5 always 1 */
    struct { uint8_t w, expect_masked; } echo_tests[] = {
        { 0xC1, 0xFF }, /* bits 0,6,7 = 1 -> base bits 0,6,7 = 1, bits 1-5 = 1 */
        { 0x41, 0x7F }, /* bit 0=1, 6=1, 7=0 */
        { 0x80, 0xBE }, /* bit 0=0, 6=0, 7=1 */
        { 0x01, 0x3F }, /* bit 0=1, 6=0, 7=0 */
        { 0xFF, 0xFF }, /* all 1 */
    };
    for (int i = 0; i < 5; i++) {
        ioWrite(0xFF56, echo_tests[i].w);
        /* bit 1 may be 0 if light is on and read enabled; no light here, so bit 1 = 1 */
        r = ioRead(0xFF56);
        CHECK(r == echo_tests[i].expect_masked,
              "write $%02X -> read $%02X (expect $%02X)", echo_tests[i].w, r, echo_tests[i].expect_masked);
        CHECK((r & 0x3C) == 0x3C, "write $%02X -> bits 2-5 all 1 (read $%02X)", echo_tests[i].w, r);
    }

    /* 3. bit 1: read not enabled (bit 6 or 7 = 0) + light on -> bit 1 stays 1 */
    emu_set_ir(1);
    ioWrite(0xFF56, 0x80); /* bit 6=0, bit 7=1 */
    r = ioRead(0xFF56);
    CHECK((r & 0x02) != 0, "write $80, light on -> bit1=1 (read $%02X)", r);
    ioWrite(0xFF56, 0x40); /* bit 6=1, bit 7=0 */
    r = ioRead(0xFF56);
    CHECK((r & 0x02) != 0, "write $40, light on -> bit1=1 (read $%02X)", r);

    /* 4. bit 1: read enabled ($C0) + no light -> bit 1 = 1 */
    emu_set_ir(0);
    ioWrite(0xFF56, 0xC0);
    r = ioRead(0xFF56);
    CHECK((r & 0x02) != 0, "write $C0, no light -> bit1=1 (read $%02X)", r);

    /* 5. bit 1: read enabled ($C0) + light on -> bit 1 = 0 about 30% of reads (38kHz blink).
       Sample across frames so the blink phase advances. */
    emu_set_ir(1);
    ioWrite(0xFF56, 0xC0);
    int lit = 0, total = 0;
    for (int fr = 0; fr < 600; fr++) {
        emu_set_input(0);
        emu_run_frame();
        /* sample 4 times per frame, a few cycles apart */
        for (int s = 0; s < 4; s++) {
            r = ioRead(0xFF56);
            total++;
            if ((r & 0x02) == 0) lit++;
        }
    }
    int pct = total ? (lit * 100 / total) : 0;
    printf("light sampling: %d/%d reads saw light (%d%%)\n", lit, total, pct);
    CHECK(lit > 0, "light seen at least once (bit1=0)");
    CHECK(pct >= 15 && pct <= 45, "light ratio ~30%% (got %d%%)", pct);

    /* 6. light off again -> bit 1 back to 1 */
    emu_set_ir(0);
    ioWrite(0xFF56, 0xC0);
    r = ioRead(0xFF56);
    CHECK((r & 0x02) != 0, "light off again -> bit1=1 (read $%02X)", r);

    /* --- DMG mode: $FF56 reads $FF (unchanged) ---
       the test ROM is CGB-enhanced, so force DMG hardware (2) to get DMG mode. */
    if (!load_rom(argv[2], 2)) return 1;
    printf("DMG mode: cgb=%d\n", g.cgb);
    CHECK(g.cgb == 0, "DMG mode on");
    ioWrite(0xFF56, 0xC0);
    r = ioRead(0xFF56);
    CHECK(r == 0xFF, "DMG mode: write $C0, read $%02X (expect $FF)", r);

    printf(fails ? "RESULT: %d FAILs\n" : "RESULT: ALL PASS\n", fails);
    return fails ? 1 : 0;
}
