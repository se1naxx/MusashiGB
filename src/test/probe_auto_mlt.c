/* probe_auto_mlt.c — check whether MLT_REQ received in AUTO (CGB) mode
 * breaks P1 joypad reads. Loads a CGB+SGB-flagged ROM in AUTO, holds
 * Start, and samples sgbMltCount/sgbMltCur plus joypRead() with
 * joypSel $10/$20/$30.
 * usage: probe_auto_mlt <rom> <frames>
 */
#include <stdio.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include "../core/gb.c"
#include "probe_load.h"
int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    size_t n;
    if (!probe_read_file(argv[1], buf, sizeof buf, &n)) { printf("cannot open %s\n", argv[1]); return 1; }
    int maxframes = argc > 2 ? atoi(argv[2]) : 3600;
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", 0); /* AUTO -> CGB mode for a CGB cart */
    emu_load_rom(buf, (uint32_t)n);
    printf("cgb=%d sgbActive=%d\n", g.cgb, sgbActive());
    for (int fr = 0; fr < maxframes; fr++) {
        emu_set_input(0x80); /* hold Start */
        emu_run_frame();
        if ((fr + 1) % 600 == 0) {
            uint32_t s = emu_debug_sgb();
            /* sample joypad reads as the game would see them */
            g.joypSel = 0x10; uint8_t r10 = joypRead();
            g.joypSel = 0x20; uint8_t r20 = joypRead();
            g.joypSel = 0x30; uint8_t r30 = joypRead();
            printf("frame %5d PC=%04X mltCount=%d mltCur=%d sgbCmds=%d "
                   "joyp[$10]=%02X [$20]=%02X [$30]=%02X\n",
                fr + 1, emu_debug_pc(), sgbMltCount, sgbMltCur,
                (s >> 16) & 0xFF, r10, r20, r30);
        }
    }
    return 0;
}
