/* probe_sgb_fb.c — render the SGB framebuffer and sample border pixels.
 * usage: probe_sgb_fb <rom> <frames> <x,y>...
 * Runs in SGB mode (no buttons). Prints RGB32 at each (x,y) in the
 * 256x224 SGB frame. Border is outside the central 160x144 at (48,40).
 */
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
    int maxframes = argc > 2 ? atoi(argv[2]) : 200;
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", 4); /* SGB */
    emu_load_rom(buf, (uint32_t)n);
    for (int fr = 0; fr < maxframes; fr++) emu_run_frame();
    const uint32_t *fb = emu_framebuffer();
    int w = emu_width();
    printf("width=%d sgb_dbg=%08X\n", w, emu_debug_sgb());
    for (int i = 3; i < argc; i++) {
        int x, y;
        if (sscanf(argv[i], "%d,%d", &x, &y) != 2) continue;
        uint32_t c = fb[y * w + x] & 0xFFFFFF;
        printf("(%3d,%3d) #%06X\n", x, y, c);
    }
    /* border palette dump */
    for (int p = 0; p < 3; p++) {
        printf("borderPal[%d]:", p);
        for (int c = 0; c < 16; c++) printf(" %04X", sgbBorderPal[p][c]);
        printf("\n");
    }
    /* border map first 2 rows */
    printf("borderMap row0: ");
    for (int i = 0; i < 32; i++) printf("%04X ", sgbBorderMap[i]);
    printf("\nborderMap row1: ");
    for (int i = 0; i < 32; i++) printf("%04X ", sgbBorderMap[32 + i]);
    printf("\n");
    return 0;
}
