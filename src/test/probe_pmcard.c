/* Probe: Pokemon Card GB (HuC1) - press Start at title, capture screens.
 * Verifies the real HuC1 game advances past the title screen. */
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
    printf("loaded: mbc=%d romBanks=%d ramSize=%d\n",
        g.mbc, g.romBanks, g.ramSize);

    /* run to title screen (3600F) */
    for (int fr = 0; fr < 3600; fr++) { emu_set_input(0); emu_run_frame(); }
    printf("3600F: PC=%04X\n", emu_debug_pc());
    write_ppm("/tmp/pmcard/pm_probe_title.ppm");

    /* press Start for 10 frames */
    for (int fr = 0; fr < 10; fr++) { emu_set_input(0x80); emu_run_frame(); }
    emu_set_input(0);
    /* run 600 more frames */
    for (int fr = 0; fr < 600; fr++) { emu_set_input(0); emu_run_frame(); }
    printf("4210F: PC=%04X\n", emu_debug_pc());
    write_ppm("/tmp/pmcard/pm_probe_after_start.ppm");

    /* press A for 10 frames (menu select), run 600 more */
    for (int fr = 0; fr < 10; fr++) { emu_set_input(0x10); emu_run_frame(); }
    emu_set_input(0);
    for (int fr = 0; fr < 600; fr++) { emu_set_input(0); emu_run_frame(); }
    printf("4820F: PC=%04X\n", emu_debug_pc());
    write_ppm("/tmp/pmcard/pm_probe_after_a.ppm");
    return 0;
}
