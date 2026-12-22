/* Probe: Chee Chai Alien (MBC5+RUMBLE, CGB-only) - press A at title. */
#include <stdio.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include "../core/gb.c"
#include "probe_load.h"
#include "probe_common.h"

int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    size_t n;
    if (!probe_read_file(argv[1], buf, sizeof buf, &n)) { printf("cannot open %s\n", argv[1]); return 1; }
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", 0);
    if (!emu_load_rom(buf, (uint32_t)n)) { printf("load failed\n"); return 1; }
    printf("loaded: mbc=%d romBanks=%d ramSize=%d cgb=%d rumble=%d\n",
        g.mbc, g.romBanks, g.ramSize, g.cgb, g.rumble);

    /* run to title screen (600F) */
    for (int fr = 0; fr < 600; fr++) { emu_set_input(0); emu_run_frame(); }
    printf("600F: PC=%04X\n", emu_debug_pc());
    write_ppm("/tmp/cca/cca_probe_title.ppm");

    /* press A for 10 frames (select はじめる) */
    for (int fr = 0; fr < 10; fr++) { emu_set_input(0x10); emu_run_frame(); }
    emu_set_input(0);
    for (int fr = 0; fr < 600; fr++) { emu_set_input(0); emu_run_frame(); }
    printf("1210F: PC=%04X\n", emu_debug_pc());
    write_ppm("/tmp/cca/cca_probe_after_a.ppm");

    /* run 1800 more frames to see the game start */
    for (int fr = 0; fr < 1800; fr++) { emu_set_input(0); emu_run_frame(); }
    printf("3010F: PC=%04X\n", emu_debug_pc());
    write_ppm("/tmp/cca/cca_probe_later.ppm");
    return 0;
}
