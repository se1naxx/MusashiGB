/* probe_sgb_vramw.c — trace VRAM writes to the border transfer area.
 * usage: probe_sgb_vramw <rom> <frames>
 * Runs in SGB mode (no buttons). Logs every write to VRAM $8000-$8FFF
 * (via a busWrite hook is not available, so instead samples VRAM
 * $8000-$8FFF every frame and reports which 256-byte rows changed).
 * Also dumps full VRAM $8000-$8FFF (as 16-bit LE words) at PCT_TRN.
 */
#include <stdio.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include "../core/gb.c"

static uint8_t prevVram[0x1000];
static int firstFrame = 1;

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
    memset(prevVram, 0, sizeof prevVram);
    int lastCount = 0;
    for (int fr = 0; fr < maxframes; fr++) {
        emu_set_input(0);
        emu_run_frame();
        uint32_t s = emu_debug_sgb();
        int cnt = (s >> 16) & 0xFF, cmd = s & 0xFF;
        /* report changed 256-byte rows in VRAM $8000-$8FFF */
        if (!firstFrame) {
            for (int row = 0; row < 16; row++) {
                int ch = 0;
                for (int i = 0; i < 256; i++)
                    if (g.vram[row * 256 + i] != prevVram[row * 256 + i]) ch++;
                if (ch > 0)
                    printf("frame %4d VRAM row $%04X changed %d bytes PC=%04X\n",
                        fr + 1, 0x8000 + row * 256, ch, emu_debug_pc());
            }
        }
        firstFrame = 0;
        memcpy(prevVram, g.vram, 0x1000);
        if (cnt != lastCount) {
            if (cmd == 0x14) {
                printf("frame %4d PCT_TRN: VRAM $8000-$8FFF as LE16 words (first 48):\n", fr + 1);
                for (int i = 0; i < 48; i++) {
                    uint16_t w = (uint16_t)(g.vram[i * 2] | (g.vram[i * 2 + 1] << 8));
                    printf("%04X ", w);
                    if (i % 8 == 7) printf("\n");
                }
                printf("VRAM $8800 words (first 24):\n");
                for (int i = 0; i < 24; i++) {
                    uint16_t w = (uint16_t)(g.vram[0x800 + i * 2] | (g.vram[0x800 + i * 2 + 1] << 8));
                    printf("%04X ", w);
                    if (i % 8 == 7) printf("\n");
                }
            }
            if (cmd == 0x13)
                printf("frame %4d CHR_TRN half=%d\n", fr + 1, (s >> 24) & 0xFF);
            lastCount = cnt;
        }
    }
    return 0;
}
