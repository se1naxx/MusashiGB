/* probe_sgb_long.c — run a ROM in SGB mode for many frames, pressing
 * Start/A periodically, and report SGB command count at intervals.
 * usage: probe_sgb_long <rom> <frames> <press_interval_frames>
 * Buttons bitmask: bit4=A(0x10), bit7=Start(0x80). Alternates Start/A.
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
    int maxframes = argc > 2 ? atoi(argv[2]) : 7200;
    int interval = argc > 3 ? atoi(argv[3]) : 300;
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", 4); /* SGB */
    emu_load_rom(buf, (uint32_t)n);
    for (int fr = 0; fr < maxframes; fr++) {
        int slot = (fr / interval) % 2;
        if ((fr % interval) < 10) {
            emu_set_input(slot == 0 ? 0x80 : 0x10); /* Start / A */
        } else {
            emu_set_input(0);
        }
        emu_run_frame();
        if ((fr + 1) % 1200 == 0) {
            uint32_t s = emu_debug_sgb();
            printf("frame %5d PC=%04X sgb_count=%d sgb_dbg=%08X\n",
                fr + 1, emu_debug_pc(), (s >> 16) & 0xFF, s);
        }
    }
    uint32_t s = emu_debug_sgb();
    printf("FINAL frames=%d PC=%04X sgb_count=%d sgb_dbg=%08X size=%dx%d\n",
        maxframes, emu_debug_pc(), (s >> 16) & 0xFF, s,
        emu_width(), emu_height());
    return 0;
}
