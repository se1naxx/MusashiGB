/* probe_testris.c — TESTRIS verdict reader (compat sweep, temporary probe).
 * Runs a TESTRIS ROM for N frames, then decodes both BG tilemaps ($9800,
 * $9C00) as ASCII (tile = ASCII-32) and counts PASS/FAIL. The status is
 * shown in the Window layer; both maps are dumped so either is caught.
 * Usage: probe_testris <rom> <frames>
 */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include "../core/gb.c"

static void dump_map(const char *label, int base) {
    printf("--- %s ($%04X) ---\n", label, 0x8000 + base);
    int npass = 0, nfail = 0;
    for (int y = 0; y < 32; y++) {
        char line[33];
        for (int x = 0; x < 32; x++) {
            uint8_t t = g.vram[base + y * 32 + x];
            int c = (int)t + 32;
            line[x] = (c >= 32 && c < 127) ? (char)c : '.';
        }
        line[32] = 0;
        printf("%s\n", line);
        /* count PASS / FAIL in this row */
        for (int x = 0; x + 4 <= 32; x++) {
            if (strncmp(line + x, "PASS", 4) == 0) npass++;
            if (strncmp(line + x, "FAIL", 4) == 0) nfail++;
        }
    }
    printf("%s: PASS=%d FAIL=%d\n", label, npass, nfail);
}

int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    FILE *f = fopen(argv[1], "rb");
    if (!f) { fprintf(stderr, "cannot open %s\n", argv[1]); return 2; }
    size_t n = fread(buf, 1, sizeof buf, f); fclose(f);
    int maxframes = atoi(argv[2]);
    emu_set_option("boot_anim", 0);
    emu_load_rom(buf, (uint32_t)n);
    emu_set_time(1700000000);
    for (int fr = 0; fr < maxframes; fr++) emu_run_frame();
    printf("frames=%d\n", maxframes);
    dump_map("BG $9800", 0x1800);
    dump_map("BG $9C00", 0x1C00);
    return 0;
}
