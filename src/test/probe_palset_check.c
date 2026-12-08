/* probe_palset_check.c — fix28: dump sgbPal after PAL_SET and sample
 * game-area framebuffer pixels. usage: probe_palset_check <rom> <frames>
 * Runs in SGB mode (no buttons). */
#include <stdio.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include "../core/gb.c"

int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    FILE *f = fopen(argv[1], "rb");
    if (!f) { printf("cannot open %s\n", argv[1]); return 1; }
    size_t n = fread(buf, 1, sizeof buf, f);
    fclose(f);
    int maxframes = argc > 2 ? atoi(argv[2]) : 600;
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", 4); /* SGB */
    emu_load_rom(buf, (uint32_t)n);
    for (int fr = 0; fr < maxframes; fr++) emu_run_frame();
    printf("sgb_dbg=%08X\n", emu_debug_sgb());
    for (int p = 0; p < 4; p++) {
        printf("sgbPal[%d]:", p);
        for (int c = 0; c < 4; c++) printf(" %04X", sgbPal[p][c]);
        printf("\n");
    }
    const uint32_t *fb = emu_framebuffer();
    int w = emu_width();
    printf("width=%d\n", w);
    /* sample game-area pixels (game at offset 48,40 in 256x224) */
    int pts[][2] = {{48, 40}, {128, 112}, {100, 60}, {160, 100}, {60, 150}};
    for (int i = 0; i < 5; i++) {
        int x = pts[i][0], y = pts[i][1];
        printf("(%3d,%3d) #%06X\n", x, y, fb[y * w + x] & 0xFFFFFF);
    }
    return 0;
}
