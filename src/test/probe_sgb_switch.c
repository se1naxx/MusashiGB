/* probe_sgb_switch.c — fix28 extra check: run a ROM in SGB mode with
 * Start/A presses and report sgbPal + border map checksum at intervals,
 * to confirm the border and palette update when the game sends new
 * CHR_TRN/PCT_TRN/PAL_SET (e.g. Terry's 4 location frames, battle pal).
 * usage: probe_sgb_switch <rom> <frames> <press_interval_frames> */
#include <stdio.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include "../core/gb.c"

static uint32_t border_cksum(void) {
    uint32_t h = 2166136261u;
    for (int i = 0; i < 32 * 28; i++) {
        h ^= sgbBorderMap[i]; h *= 16777619u;
    }
    for (int p = 0; p < 3; p++)
        for (int c = 0; c < 16; c++) {
            h ^= sgbBorderPal[p][c]; h *= 16777619u;
        }
    return h;
}

int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    FILE *f = fopen(argv[1], "rb");
    if (!f) { printf("cannot open %s\n", argv[1]); return 1; }
    size_t n = fread(buf, 1, sizeof buf, f);
    fclose(f);
    int maxframes = argc > 2 ? atoi(argv[2]) : 10800;
    int interval = argc > 3 ? atoi(argv[3]) : 300;
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", 4); /* SGB */
    emu_load_rom(buf, (uint32_t)n);
    for (int fr = 0; fr < maxframes; fr++) {
        int slot = (fr / interval) % 2;
        if ((fr % interval) < 10) {
            emu_set_input(slot == 0 ? 0x80 : 0x10);
        } else {
            emu_set_input(0);
        }
        emu_run_frame();
        if ((fr + 1) % 1200 == 0) {
            uint32_t s = emu_debug_sgb();
            printf("frame %5d PC=%04X cnt=%d pal0=%04X/%04X/%04X/%04X border=%08X\n",
                fr + 1, emu_debug_pc(), (s >> 16) & 0xFF,
                sgbPal[0][0], sgbPal[0][1], sgbPal[0][2], sgbPal[0][3],
                border_cksum());
        }
    }
    return 0;
}
