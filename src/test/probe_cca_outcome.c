/* Light-scene outcomes from the search (stop-probe path: A/90F x5400F).
 * Run A: no light, wait 1800F (30s) -> look for 「あなたの まわり ふしぎな…」
 * Run B: SHORT light burst (60F only, to avoid gauge wrap) -> look for 「あーっ！ ああー」
 */
#include <stdio.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include "../core/gb.c"

static void write_ppm(const char *path) {
    const uint32_t *fb = emu_framebuffer();
    FILE *f = fopen(path, "wb");
    if (!f) { printf("cannot write %s\n", path); return; }
    fprintf(f, "P6\n160 144\n255\n");
    for (int i = 0; i < 160 * 144; i++) {
        uint32_t p = fb[i];
        uint8_t px[3] = { (uint8_t)(p >> 16), (uint8_t)(p >> 8), (uint8_t)p };
        fwrite(px, 1, 3, f);
    }
    fclose(f);
    printf("wrote %s PC=%04X\n", path, emu_debug_pc());
}

static void press(uint32_t keys, int frames) {
    for (int i = 0; i < frames; i++) { emu_set_input(keys); emu_run_frame(); }
    emu_set_input(0);
    for (int i = 0; i < 20; i++) { emu_set_input(0); emu_run_frame(); }
}

static void run_frames(int n, uint32_t keys) {
    for (int i = 0; i < n; i++) { emu_set_input(keys); emu_run_frame(); }
    emu_set_input(0);
}

static int nav_to_search(const uint8_t *buf, size_t n) {
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", 0);
    if (!emu_load_rom(buf, (uint32_t)n)) { printf("load failed\n"); return 0; }
    run_frames(600, 0);
    press(0x10, 10);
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
    for (int i = 0; i < 10; i++) press(0x01, 5);
    press(0x10, 10);
    for (int fr = 0; fr < 5400; fr++) {
        uint32_t keys = ((fr % 90) < 10) ? 0x10 : 0;
        emu_set_input(keys);
        emu_run_frame();
    }
    emu_set_input(0);
    printf("at search PC=%04X\n", emu_debug_pc());
    return 1;
}

int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    FILE *f = fopen(argv[1], "rb");
    if (!f) { printf("cannot open %s\n", argv[1]); return 1; }
    size_t n = fread(buf, 1, sizeof buf, f);
    fclose(f);

    /* Run A: no light, 1800F */
    printf("=== Run A: no light, 1800F ===\n");
    if (!nav_to_search(buf, n)) return 1;
    emu_set_ir(0);
    for (int fr = 0; fr < 1800; fr++) {
        emu_set_input(0);
        emu_run_frame();
        if ((fr + 1) % 300 == 0) {
            char path[512];
            snprintf(path, sizeof path, "/tmp/cca/out_A_%d.ppm", fr + 1);
            write_ppm(path);
        }
    }

    /* Run B: short light burst 60F, then observe 900F */
    printf("=== Run B: light burst 60F ===\n");
    if (!nav_to_search(buf, n)) return 1;
    emu_set_ir(1);
    run_frames(60, 0);
    emu_set_ir(0);
    printf("light released after 60F\n");
    for (int fr = 0; fr < 900; fr++) {
        emu_set_input(0);
        emu_run_frame();
        if ((fr + 1) % 60 == 0) {
            char path[512];
            snprintf(path, sizeof path, "/tmp/cca/out_B_%d.ppm", fr + 1);
            write_ppm(path);
        }
    }
    return 0;
}
