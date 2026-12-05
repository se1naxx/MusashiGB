/* Reach the search: navigate to menu, then press A repeatedly until the PC
 * leaves the menu/story range (PC >= 0x0300 = search/alien code). Stop there. */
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

int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    FILE *f = fopen(argv[1], "rb");
    if (!f) { printf("cannot open %s\n", argv[1]); return 1; }
    size_t n = fread(buf, 1, sizeof buf, f);
    fclose(f);
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", 0);
    if (!emu_load_rom(buf, (uint32_t)n)) { printf("load failed\n"); return 1; }

    for (int fr = 0; fr < 600; fr++) { emu_set_input(0); emu_run_frame(); }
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
    if (!reached) { printf("name entry NOT reached\n"); return 1; }
    emu_set_input(0);

    for (int i = 0; i < 10; i++) press(0x01, 5); /* Right x10 to きまり */
    press(0x10, 10); /* A to confirm */

    for (int fr = 0; fr < 3700; fr++) {
        uint32_t keys = ((fr % 90) < 10) ? 0x10 : 0;
        emu_set_input(keys);
        emu_run_frame();
    }
    emu_set_input(0);
    for (int i = 0; i < 300; i++) { emu_set_input(0); emu_run_frame(); }
    printf("at menu, pressing A until search (PC>=0x0300)\n");
    write_ppm("/tmp/cca/reach_menu.ppm");

    int in_search = 0;
    for (int i = 0; i < 20 && !in_search; i++) {
        press(0x10, 10); /* A */
        for (int j = 0; j < 60; j++) { emu_set_input(0); emu_run_frame(); }
        /* check PC 3 times over 30 frames */
        int hits = 0;
        for (int j = 0; j < 3; j++) {
            for (int k = 0; k < 10; k++) { emu_set_input(0); emu_run_frame(); }
            if (emu_debug_pc() >= 0x0300) hits++;
        }
        printf("A press %d: PC=%04X hits=%d\n", i + 1, emu_debug_pc(), hits);
        if (hits >= 2) in_search = 1;
    }
    if (!in_search) { printf("search NOT reached after 20 A presses\n"); return 1; }
    write_ppm("/tmp/cca/reach_search.ppm");
    /* let the search settle, capture again */
    for (int i = 0; i < 300; i++) { emu_set_input(0); emu_run_frame(); }
    write_ppm("/tmp/cca/reach_search2.ppm");
    return 0;
}
