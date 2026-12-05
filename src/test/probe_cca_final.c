/* Final verification: Chee Chai Alien light scene ($FF56 Stage 1).
 * Two separate runs (no save state):
 *   Run A: navigate to search, NO light, wait 600F (10s)
 *          -> expect 「あなたの まわり ふしぎな…」
 *   Run B: navigate to search, light ON (emu_set_ir(1)), wait 180F+600F
 *          -> expect 「あーっ！ ああー」
 * Navigation (proven by probe_cca_stop): title -> A -> intro (A/90F) ->
 * name entry (PC 0x027x) -> Right x10 -> A -> A/90F for 5400F -> search.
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

static int navigate_to_search(const uint8_t *buf, size_t n) {
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", 0);
    if (!emu_load_rom(buf, (uint32_t)n)) { printf("load failed\n"); return 0; }

    run_frames(600, 0);
    press(0x10, 10); /* A at title */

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

    for (int i = 0; i < 10; i++) press(0x01, 5); /* Right x10 to きまり */
    press(0x10, 10); /* A to confirm */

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

    /* Run A: no light, wait 600F (10s) */
    printf("=== Run A: no light ===\n");
    if (!navigate_to_search(buf, n)) return 1;
    write_ppm("/tmp/cca/final_A_search.ppm");
    emu_set_ir(0);
    run_frames(600, 0);
    write_ppm("/tmp/cca/final_A_600f.ppm");
    run_frames(600, 0);
    write_ppm("/tmp/cca/final_A_1200f.ppm");

    /* Run B: light on */
    printf("=== Run B: light on ===\n");
    if (!navigate_to_search(buf, n)) return 1;
    write_ppm("/tmp/cca/final_B_search.ppm");
    emu_set_ir(1);
    run_frames(180, 0);
    write_ppm("/tmp/cca/final_B_180f.ppm");
    run_frames(420, 0);
    write_ppm("/tmp/cca/final_B_600f.ppm");
    emu_set_ir(0);
    run_frames(600, 0);
    write_ppm("/tmp/cca/final_B_1200f.ppm");
    return 0;
}
