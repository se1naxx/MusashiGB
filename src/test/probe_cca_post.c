/* Explore 2: Chee Chai Alien - after name confirm, advance story to the light scene.
 * Captures every 600F so the "ふしぎなひかり" scene can be found by frame. */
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

    for (int fr = 0; fr < 600; fr++) { emu_set_input(0); emu_run_frame(); }
    probe_press(0x10, 10); /* A at title */

    int reached = 0;
    int base = 0;
    for (int fr = 0; fr < 30000 && !reached; fr++) {
        uint32_t keys = ((fr % 90) < 10) ? 0x10 : 0;
        emu_set_input(keys);
        emu_run_frame();
        if (fr % 60 == 0) {
            uint16_t pc = emu_debug_pc();
            if (pc >= 0x0270 && pc <= 0x027F) { reached = 1; base = fr; printf("name entry at frame %d PC=%04X\n", fr, pc); }
        }
    }
    if (!reached) { printf("name entry NOT reached\n"); return 1; }
    emu_set_input(0);

    for (int i = 0; i < 10; i++) probe_press(0x01, 5); /* Right x10 to きまり */
    probe_press(0x10, 10); /* A to confirm */
    printf("name confirmed, base frame %d\n", base);

    /* advance story with A presses, capture every 600F for 7200F */
    for (int fr = 0; fr < 7200; fr++) {
        uint32_t keys = ((fr % 90) < 10) ? 0x10 : 0;
        emu_set_input(keys);
        emu_run_frame();
        if ((fr + 1) % 600 == 0) {
            char path[512];
            snprintf(path, sizeof path, "/tmp/cca/post_%d.ppm", fr + 1);
            write_ppm_pc(path);
        }
    }
    return 0;
}
