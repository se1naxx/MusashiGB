/* Debug probe: dump SGB freeze-buffer state after running sgb_mask.gb. */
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
    int frames = argc > 2 ? atoi(argv[2]) : 120;
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", 0);
    emu_load_rom(buf, (uint32_t)n);
    emu_set_input(0);
    /* trace the first 6 frames: PC, LY, mask, freeze buffer at (100,40) */
    for (int fr = 0; fr < 6; fr++) {
        emu_run_frame();
        printf("after frame %d: PC=%04X LY=%d mask=%d freeze(100,40)=%06X freeze(8,8)=%06X disp(100,40) shade=%d\n",
            fr, emu_debug_pc(), g.ly, sgbMask,
            sgbFreezeFb[40 * 160 + 100] & 0xFFFFFF,
            sgbFreezeFb[8 * 160 + 8] & 0xFFFFFF,
            g.disp[40 * 160 + 100] & 3);
    }
    for (int fr = 6; fr < frames; fr++) emu_run_frame();
    printf("final: PC=%04X mask=%d pal0: %04X %04X %04X %04X\n",
        emu_debug_pc(), sgbMask,
        sgbPal[0][0], sgbPal[0][1], sgbPal[0][2], sgbPal[0][3]);
    printf("attr row5: ");
    for (int x = 0; x < 20; x++) printf("%d", sgbAttr[5 * 20 + x] & 3);
    printf("\nfreeze row5 shades (from sgbFreezeFb, approx): ");
    for (int x = 0; x < 20; x++) {
        uint32_t c = sgbFreezeFb[40 * 160 + x * 8 + 4] & 0xFFFFFF;
        printf("%c", c == 0xFFFFFF ? '0' : c == 0xFF0000 ? '1' : c == 0x00FF00 ? '2' : c == 0x0000FF ? '3' : '?');
    }
    printf("\ndisp row5 shades: ");
    for (int x = 0; x < 20; x++) printf("%d", g.disp[40 * 160 + x * 8 + 4] & 3);
    printf("\n");
    return 0;
}
