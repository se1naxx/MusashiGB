/* Catch success attempt: hold the light continuously through lock-on+catch.
 * 400F hold (~680 hits, 680 mod 256 = 168, high gauge, no low-wrap).
 * Look for 「あーっ！ ああー」 (catch success).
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

int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    FILE *f = fopen(argv[1], "rb");
    if (!f) { printf("cannot open %s\n", argv[1]); return 1; }
    size_t n = fread(buf, 1, sizeof buf, f);
    fclose(f);
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", 0);
    if (!emu_load_rom(buf, (uint32_t)n)) { printf("load failed\n"); return 1; }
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
    if (!reached) { printf("name entry NOT reached\n"); return 1; }
    emu_set_input(0);
    for (int i = 0; i < 10; i++) press(0x01, 5);
    press(0x10, 10);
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
            write_ppm(path);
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
            write_ppm(path);
        }
    }
    return 0;
}
