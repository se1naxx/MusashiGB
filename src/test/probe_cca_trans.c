/* High-frequency capture of the menu -> search transition.
 * Navigate to menu, then press A repeatedly; once PC>=0x0300, capture
 * every 30F for 1500F to catch the "ふしぎなひかり" prompt. */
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
    probe_press(0x10, 10);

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

    for (int i = 0; i < 10; i++) probe_press(0x01, 5);
    probe_press(0x10, 10);
    printf("name confirmed\n");

    for (int fr = 0; fr < 3700; fr++) {
        uint32_t keys = ((fr % 90) < 10) ? 0x10 : 0;
        emu_set_input(keys);
        emu_run_frame();
    }
    emu_set_input(0);
    run_frames(300, 0);
    printf("at menu\n");

    /* press A until PC>=0x0300 (4/5 hits) */
    int in_search = 0;
    for (int i = 0; i < 25 && !in_search; i++) {
        probe_press(0x10, 10);
        run_frames(90, 0);
        int hits = 0;
        for (int j = 0; j < 5; j++) {
            run_frames(10, 0);
            if (emu_debug_pc() >= 0x0300) hits++;
        }
        printf("A press %d: PC=%04X hits=%d/5\n", i + 1, emu_debug_pc(), hits);
        if (hits >= 4) in_search = 1;
    }
    if (!in_search) { printf("search NOT reached\n"); return 1; }

    /* capture every 30F for 1500F, no input */
    for (int fr = 0; fr < 1500; fr++) {
        emu_set_input(0);
        emu_run_frame();
        if ((fr + 1) % 30 == 0) {
            char path[512];
            snprintf(path, sizeof path, "/tmp/cca/trans_%d.ppm", fr + 1);
            write_ppm_pc(path);
        }
    }
    return 0;
}
