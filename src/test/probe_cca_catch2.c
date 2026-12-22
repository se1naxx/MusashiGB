/* Catch success: medium light bursts from the search.
 * Run A: light 120F -> look for 「あーっ！ ああー」 (catch success).
 * Run B: light 180F -> same (bracket the gauge success range).
 * (60F advanced to a new alien; 780F continuous gave 「失敗...」 = gauge wrap.)
 */
#include <stdio.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include "../core/gb.c"
#include "probe_load.h"
#include "probe_common.h"

static int nav_to_search(const uint8_t *buf, size_t n) {
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", 0);
    if (!emu_load_rom(buf, (uint32_t)n)) { printf("load failed\n"); return 0; }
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
    if (!reached) { printf("name entry NOT reached\n"); return 0; }
    emu_set_input(0);
    for (int i = 0; i < 10; i++) probe_press(0x01, 5);
    probe_press(0x10, 10);
    for (int fr = 0; fr < 5400; fr++) {
        uint32_t keys = ((fr % 90) < 10) ? 0x10 : 0;
        emu_set_input(keys);
        emu_run_frame();
    }
    emu_set_input(0);
    printf("at search PC=%04X\n", emu_debug_pc());
    return 1;
}

static void one_run(const uint8_t *buf, size_t n, int burst, const char *tag) {
    printf("=== Run %s: light burst %dF ===\n", tag, burst);
    if (!nav_to_search(buf, n)) return;
    emu_set_ir(1);
    run_frames(burst, 0);
    emu_set_ir(0);
    printf("light released after %dF\n", burst);
    for (int fr = 0; fr < 900; fr++) {
        emu_set_input(0);
        emu_run_frame();
        if ((fr + 1) % 60 == 0) {
            char path[512];
            snprintf(path, sizeof path, "/tmp/cca/catch_%s_%d.ppm", tag, fr + 1);
            write_ppm_pc(path);
        }
    }
}

int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    size_t n;
    if (!probe_read_file(argv[1], buf, sizeof buf, &n)) { printf("cannot open %s\n", argv[1]); return 1; }
    one_run(buf, n, 120, "A120");
    one_run(buf, n, 180, "B180");
    return 0;
}
