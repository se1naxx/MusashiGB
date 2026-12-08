/* probe_sgb_border_trace.c — trace SGB border state over time.
 * usage: probe_sgb_border_trace <rom> <frames> <press_interval>
 * Runs in SGB mode, presses Start/A alternately, and every 600 frames
 * prints: frame, PC, sgbCmdCount, last cmd, and non-zero counts for
 * border CHR / map / palettes. Also logs every command received
 * (cmd code + count) in order.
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
    int maxframes = argc > 2 ? atoi(argv[2]) : 7200;
    int interval = argc > 3 ? atoi(argv[3]) : 300;
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", 4); /* SGB */
    emu_load_rom(buf, (uint32_t)n);
    int lastCount = 0;
    for (int fr = 0; fr < maxframes; fr++) {
        int slot = (fr / interval) % 2;
        if ((fr % interval) < 10) {
            emu_set_input(slot == 0 ? 0x80 : 0x10); /* Start / A */
        } else {
            emu_set_input(0);
        }
        emu_run_frame();
        uint32_t s = emu_debug_sgb();
        int cnt = (s >> 16) & 0xFF;
        if (cnt != lastCount) {
            printf("frame %5d CMD cmd=%02X pkt=%d count=%d data1=%02X PC=%04X\n",
                fr + 1, s & 0xFF, (s >> 8) & 0xFF, cnt, (s >> 24) & 0xFF,
                emu_debug_pc());
            lastCount = cnt;
        }
        if ((fr + 1) % 600 == 0) {
            printf("frame %5d PC=%04X count=%d borderEmpty=%d CHR_nz=%d MAP_nz=%d PAL_nz=%d pal00=%04X\n",
                fr + 1, emu_debug_pc(), cnt, emu_sgb_border_empty(),
                nz(sgbBorderChr, sizeof sgbBorderChr),
                nz(sgbBorderMap, sizeof sgbBorderMap),
                nz(sgbBorderPal, sizeof sgbBorderPal),
                sgbBorderPal[0][0]);
        }
    }
    printf("FINAL count=%d borderEmpty=%d CHR_nz=%d MAP_nz=%d PAL_nz=%d\n",
        lastCount, emu_sgb_border_empty(),
        nz(sgbBorderChr, sizeof sgbBorderChr),
        nz(sgbBorderMap, sizeof sgbBorderMap),
        nz(sgbBorderPal, sizeof sgbBorderPal));
    return 0;
}
