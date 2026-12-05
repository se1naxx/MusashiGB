/* Stage 2 SGB palette/attribute probe: run an SGB test ROM and check
 * emu_framebuffer() RGB values at given coordinates.
 * usage: probe_sgb_pal <rom> <hw: 0=AUTO 4=SGB> <frames> <x,y,expected>...
 *   expected is a hex RGB32 value (e.g. FF0000).
 * Exits 0 when all points match, 1 otherwise. Also prints the SGB
 * palette state and the attribute map for diagnosis. */
#include <stdio.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include "../core/gb.c"

int main(int argc, char **argv) {
    if (argc < 4) {
        printf("usage: probe_sgb_pal <rom> <hw> <frames> <x,y,expected>...\n");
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
    printf("PC=%04X halted=%d sgb_dbg=%08X\n", emu_debug_pc(),
        (emu_debug_cpu() >> 1) & 1, emu_debug_sgb());
    for (int p = 0; p < 4; p++)
        printf("pal%d: %04X %04X %04X %04X\n", p,
            sgbPal[p][0], sgbPal[p][1], sgbPal[p][2], sgbPal[p][3]);
    printf("attr map (20x18):\n");
    for (int y = 0; y < 18; y++) {
        printf("  ");
        for (int x = 0; x < 20; x++) printf("%d", sgbAttr[y * 20 + x] & 3);
        printf("\n");
    }
    const uint32_t *fb = emu_framebuffer();
    /* Stage 3: in SGB mode the frame is 256x224 and the GB screen sits
       at offset (48,40); the probe points are GB-screen coordinates. */
    int w = emu_width();
    int ox = (w == 256) ? 48 : 0, oy = (w == 256) ? 40 : 0;
    int bad = 0;
    for (int i = 4; i < argc; i++) {
        int x, y;
        unsigned exp;
        if (sscanf(argv[i], "%d,%d,%x", &x, &y, &exp) != 3) {
            printf("bad point spec: %s\n", argv[i]);
            bad = 1;
            continue;
        }
        uint32_t got = fb[(y + oy) * w + (x + ox)] & 0xFFFFFF;
        printf("(%3d,%3d) got=%06X exp=%06X %s\n", x, y, got, exp,
            got == exp ? "OK" : "FAIL");
        if (got != exp) bad = 1;
    }
    printf(bad ? "RESULT: FAIL\n" : "RESULT: PASS\n");
    return bad;
}
