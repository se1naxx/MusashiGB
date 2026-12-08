/* probe_sgb_vram.c — dump VRAM around PCT_TRN for a ROM.
 * usage: probe_sgb_vram <rom> <frames>
 * Runs in SGB mode (no buttons). When a PCT_TRN ($14) completes,
 * dumps: vbk, VRAM bank0 $000-$040 (map head), $800-$820 (pal head),
 * VRAM bank1 $000-$040, and the border map/pal non-zero counts.
 * Also prints a final full-VRAM scan for map-like data.
 */
#include <stdio.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include "../core/gb.c"

static int nz(const void *p, size_t n) {
    const uint8_t *b = (const uint8_t *)p;
    int c = 0;
    for (size_t i = 0; i < n; i++) if (b[i]) c++;
    return c;
}

int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    FILE *f = fopen(argv[1], "rb");
    if (!f) { printf("cannot open %s\n", argv[1]); return 1; }
    size_t n = fread(buf, 1, sizeof buf, f);
    fclose(f);
    int maxframes = argc > 2 ? atoi(argv[2]) : 3600;
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", 4); /* SGB */
    emu_load_rom(buf, (uint32_t)n);
    int lastCount = 0, lastCmd = -1;
    for (int fr = 0; fr < maxframes; fr++) {
        emu_set_input(0);
        emu_run_frame();
        uint32_t s = emu_debug_sgb();
        int cnt = (s >> 16) & 0xFF, cmd = s & 0xFF;
        if (cnt != lastCount) {
            if (cmd == 0x14) {
                printf("frame %5d PCT_TRN done: vbk=%d MAP_nz=%d PAL_nz=%d\n",
                    fr + 1, g.vbk, nz(sgbBorderMap, sizeof sgbBorderMap),
                    nz(sgbBorderPal, sizeof sgbBorderPal));
                printf("  VRAM b0 $000: ");
                for (int i = 0; i < 32; i++) printf("%02X ", g.vram[i]);
                printf("\n  VRAM b0 $800: ");
                for (int i = 0; i < 32; i++) printf("%02X ", g.vram[0x800 + i]);
                printf("\n  VRAM b1 $000: ");
                for (int i = 0; i < 32; i++) printf("%02X ", g.vram[0x2000 + i]);
                printf("\n");
            }
            lastCount = cnt; lastCmd = cmd;
        }
    }
    /* final scan: where is map-like data in VRAM? */
    printf("FINAL vbk=%d MAP_nz=%d CHR_nz=%d PAL_nz=%d\n", g.vbk,
        nz(sgbBorderMap, sizeof sgbBorderMap),
        nz(sgbBorderChr, sizeof sgbBorderChr),
        nz(sgbBorderPal, sizeof sgbBorderPal));
    printf("VRAM bank0 nz by 1K block: ");
    for (int b = 0; b < 8; b++) printf("%d ", nz(&g.vram[b * 0x400], 0x400));
    printf("\nVRAM bank1 nz by 1K block: ");
    for (int b = 0; b < 8; b++) printf("%d ", nz(&g.vram[0x2000 + b * 0x400], 0x400));
    printf("\n");
    printf("borderMap[0..15]: ");
    for (int i = 0; i < 16; i++) printf("%04X ", sgbBorderMap[i]);
    printf("\nborderPal[0]: ");
    for (int i = 0; i < 16; i++) printf("%04X ", sgbBorderPal[0][i]);
    printf("\n");
    return 0;
}
