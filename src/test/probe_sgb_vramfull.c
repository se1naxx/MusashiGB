/* probe_sgb_vramfull.c — dump full VRAM $8000-$8FFF at each _TRN command.
 * usage: probe_sgb_vramfull <rom> <frames>
 * Runs in SGB mode (no buttons). At each CHR_TRN/PCT_TRN/PAL_TRN,
 * dumps VRAM $8000-$8FFF as 16-bit LE words, 16 per line, with offsets.
 * Also prints sgbBorderMap/Pal non-zero counts after PCT_TRN.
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
    int maxframes = argc > 2 ? atoi(argv[2]) : 400;
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", 4); /* SGB */
    emu_load_rom(buf, (uint32_t)n);
    int lastCount = 0;
    for (int fr = 0; fr < maxframes; fr++) {
        emu_set_input(0);
        emu_run_frame();
        uint32_t s = emu_debug_sgb();
        int cnt = (s >> 16) & 0xFF, cmd = s & 0xFF;
        if (cnt != lastCount) {
            if (cmd == 0x13 || cmd == 0x14 || cmd == 0x0B) {
                printf("=== frame %4d cmd=%02X data1=%02X ===\n", fr + 1, cmd, (s >> 24) & 0xFF);
                for (int off = 0; off < 0x1000; off += 32) {
                    printf("%04X:", 0x8000 + off);
                    for (int i = 0; i < 32; i += 2) {
                        uint16_t w = (uint16_t)(g.vram[off + i] | (g.vram[off + i + 1] << 8));
                        printf(" %04X", w);
                    }
                    printf("\n");
                }
                if (cmd == 0x14)
                    printf("after PCT: MAP_nz=%d PAL_nz=%d\n",
                        nz(sgbBorderMap, sizeof sgbBorderMap),
                        nz(sgbBorderPal, sizeof sgbBorderPal));
            }
            lastCount = cnt;
        }
    }
    return 0;
}
