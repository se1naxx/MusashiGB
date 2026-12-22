/* Explore: Chee Chai Alien - advance the intro with A presses, capture screens.
 * Finds the "ふしぎなひかり あびせてほしい" (shine a mysterious light) scene. */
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
    printf("loaded: mbc=%d romBanks=%d ramSize=%d cgb=%d\n",
        g.mbc, g.romBanks, g.ramSize, g.cgb);

    /* run to title (600F), press A to start */
    for (int fr = 0; fr < 600; fr++) { emu_set_input(0); emu_run_frame(); }
    for (int fr = 0; fr < 10; fr++) { emu_set_input(0x10); emu_run_frame(); }
    emu_set_input(0);

    /* advance text: press A for 10 frames every 90 frames, up to 12000F.
       Capture every 1200 frames. */
    int caps[] = {14400, 18000, 21600, 25200, 28800, 32400, 36000};
    int ci = 0;
    for (int fr = 610; fr < 36000; fr++) {
        uint32_t keys = 0;
        if ((fr % 90) < 10) keys = 0x10; /* A */
        emu_set_input(keys);
        emu_run_frame();
        if (ci < 7 && fr + 1 == caps[ci]) {
            char path[512];
            snprintf(path, sizeof path, "/tmp/cca/explore_%d.ppm", caps[ci]);
            write_ppm_pc(path);
            ci++;
        }
    }
    return 0;
}
