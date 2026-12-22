/* Catch success attempt: hold the light continuously through lock-on+catch.
 * 400F hold (~680 hits, 680 mod 256 = 168, high gauge, no low-wrap).
 * Look for 「あーっ！ ああー」 (catch success).
 */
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
    run_frames(600, 0);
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
    for (int fr = 0; fr < 5400; fr++) {
        uint32_t keys = ((fr % 90) < 10) ? 0x10 : 0;
        emu_set_input(keys);
        emu_run_frame();
    }
    emu_set_input(0);
    printf("at search PC=%04X, holding light 400F\n", emu_debug_pc());
    emu_set_ir(1);
    for (int fr = 0; fr < 400; fr++) {
        emu_set_input(0);
        emu_run_frame();
        if ((fr + 1) % 60 == 0) {
            char path[512];
            snprintf(path, sizeof path, "/tmp/cca/hold400_%d.ppm", fr + 1);
            write_ppm_pc(path);
        }
    }
    emu_set_ir(0);
    printf("light released after 400F\n");
    for (int fr = 0; fr < 600; fr++) {
        emu_set_input(0);
        emu_run_frame();
        if ((fr + 1) % 60 == 0) {
            char path[512];
            snprintf(path, sizeof path, "/tmp/cca/hold400_rel_%d.ppm", fr + 1);
            write_ppm_pc(path);
        }
    }
    return 0;
}
