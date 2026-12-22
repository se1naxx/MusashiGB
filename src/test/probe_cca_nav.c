/* Probe: Chee Chai Alien - navigate name entry, reach the light scene.
 * Step 1: title -> A -> intro (A presses) until name entry (PC 0x027x).
 * Step 2: Right x10 to きまり, A to confirm.
 * Step 3: run and capture (expect the "ふしぎなひかり" light scene). */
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
    printf("loaded: mbc=%d cgb=%d\n", g.mbc, g.cgb);

    /* title -> A to start */
    for (int fr = 0; fr < 600; fr++) { emu_set_input(0); emu_run_frame(); }
    probe_press(0x10, 10); /* A */

    /* advance intro with A presses until name entry (PC 0x0270-0x027F) */
    int reached = 0;
    for (int fr = 0; fr < 30000 && !reached; fr++) {
        uint32_t keys = ((fr % 90) < 10) ? 0x10 : 0;
        emu_set_input(keys);
        emu_run_frame();
        if (fr % 60 == 0) {
            uint16_t pc = emu_debug_pc();
            if (pc >= 0x0270 && pc <= 0x027F) { reached = 1; printf("name entry at frame %d PC=%04X\n", fr, pc); }
        }
    }
    if (!reached) { printf("name entry NOT reached\n"); return 1; }
    emu_set_input(0);
    write_ppm_pc("/tmp/cca/nav_nameentry.ppm");

    /* navigate to きまり: Right x10 (5 frames each), then A */
    for (int i = 0; i < 10; i++) probe_press(0x01, 5); /* Right = bit0 */
    probe_press(0, 30);
    write_ppm_pc("/tmp/cca/nav_kimari.ppm");
    probe_press(0x10, 10); /* A to confirm */
    probe_press(0, 600);
    write_ppm_pc("/tmp/cca/nav_after_confirm.ppm");
    probe_press(0, 1200);
    write_ppm_pc("/tmp/cca/nav_light_scene.ppm");
    return 0;
}
