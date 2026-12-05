/* Stage 3 SGB border probe: run an SGB test ROM and check
 * emu_framebuffer() RGB values at full-frame coordinates.
 * usage: probe_sgb_border <rom> <hw: 0=AUTO 4=SGB> <frames> <x,y,expected>...
 *   expected is a hex RGB32 value (e.g. FF0000).
 * Exits 0 when all points match, 1 otherwise. */
#include <stdio.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include "../core/gb.c"

int main(int argc, char **argv) {
    if (argc < 4) {
        printf("usage: probe_sgb_border <rom> <hw> <frames> <x,y,expected>...\n");
        return 1;
    }
    static uint8_t buf[0x800000];
    FILE *f = fopen(argv[1], "rb");
    if (!f) { printf("cannot open %s\n", argv[1]); return 1; }
    size_t n = fread(buf, 1, sizeof buf, f);
    fclose(f);
    int hw = atoi(argv[2]);
    int maxframes = atoi(argv[3]);
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", hw);
    emu_load_rom(buf, (uint32_t)n);
    for (int fr = 0; fr < maxframes; fr++) emu_run_frame();
    int w = emu_width(), h = emu_height();
    printf("PC=%04X halted=%d sgb_dbg=%08X size=%dx%d\n", emu_debug_pc(),
        (emu_debug_cpu() >> 1) & 1, emu_debug_sgb(), w, h);
    printf("border pal4: %04X %04X %04X %04X %04X %04X %04X %04X\n",
        sgbBorderPal[0][0], sgbBorderPal[0][1], sgbBorderPal[0][2], sgbBorderPal[0][3],
        sgbBorderPal[0][4], sgbBorderPal[0][5], sgbBorderPal[0][6], sgbBorderPal[0][7]);
    printf("border pal5: %04X %04X %04X\n",
        sgbBorderPal[1][0], sgbBorderPal[1][1], sgbBorderPal[1][2]);
    printf("border pal6: %04X %04X %04X %04X\n",
        sgbBorderPal[2][0], sgbBorderPal[2][1], sgbBorderPal[2][2], sgbBorderPal[2][3]);
    printf("map row0: %04X %04X %04X %04X %04X %04X %04X\n",
        sgbBorderMap[0], sgbBorderMap[1], sgbBorderMap[2], sgbBorderMap[3],
        sgbBorderMap[4], sgbBorderMap[5], sgbBorderMap[6]);
    printf("map (0,1),(1,1),(31,27): %04X %04X %04X\n",
        sgbBorderMap[32], sgbBorderMap[33], sgbBorderMap[27 * 32 + 31]);
    const uint32_t *fb = emu_framebuffer();
    int bad = 0;
    for (int i = 4; i < argc; i++) {
        int x, y;
        unsigned exp;
        if (sscanf(argv[i], "%d,%d,%x", &x, &y, &exp) != 3) {
            printf("bad point spec: %s\n", argv[i]);
            bad = 1;
            continue;
        }
        uint32_t got = fb[y * w + x] & 0xFFFFFF;
        printf("(%3d,%3d) got=%06X exp=%06X %s\n", x, y, got, exp,
            got == exp ? "OK" : "FAIL");
        if (got != exp) bad = 1;
    }
    printf(bad ? "RESULT: FAIL\n" : "RESULT: PASS\n");
    return bad;
}
