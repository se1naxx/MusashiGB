/* Catch the light-scene tutorial: navigate to menu, then press A every 90F.
 * After each press, sample PC 9x over 90F; if >=7 samples are outside the
 * menu range (0x0060-0x0070), the game left the menu -> STOP pressing A at
 * once and observe (no input) every 30F for 900F. Two runs: no-light, light.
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

static int in_menu_range(uint16_t pc) { return pc >= 0x0060 && pc <= 0x0070; }

/* Navigate to the menu, then press A/90F until the game leaves the menu.
 * Returns 1 if the menu was left, 0 otherwise. Leaves input at 0. */
static int nav_to_catch(const uint8_t *buf, size_t n) {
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
    printf("name confirmed\n");

    for (int fr = 0; fr < 3700; fr++) {
        uint32_t keys = ((fr % 90) < 10) ? 0x10 : 0;
        emu_set_input(keys);
        emu_run_frame();
    }
    emu_set_input(0);
    run_frames(300, 0);
    printf("at menu, pressing A/90F until menu exit\n");

    for (int i = 0; i < 40; i++) {
        /* one A press per 90F cycle */
        for (int fr = 0; fr < 90; fr++) {
            uint32_t keys = (fr < 10) ? 0x10 : 0;
            emu_set_input(keys);
            emu_run_frame();
        }
        emu_set_input(0);
        /* sample PC 9x over the next 90F */
        int outside = 0;
        for (int j = 0; j < 9; j++) {
            run_frames(10, 0);
            if (!in_menu_range(emu_debug_pc())) outside++;
        }
        printf("cycle %d: outside=%d/9 PC=%04X\n", i + 1, outside, emu_debug_pc());
        if (outside >= 7) { printf("menu exited after cycle %d\n", i + 1); return 1; }
    }
    printf("menu NOT exited\n");
    return 0;
}

int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    FILE *f = fopen(argv[1], "rb");
    if (!f) { printf("cannot open %s\n", argv[1]); return 1; }
    size_t n = fread(buf, 1, sizeof buf, f);
    fclose(f);

    /* Run A: no light */
    printf("=== Run A: no light ===\n");
    if (!nav_to_catch(buf, n)) return 1;
    write_ppm("/tmp/cca/tut_A_0.ppm");
    emu_set_ir(0);
    for (int fr = 0; fr < 900; fr++) {
        emu_set_input(0);
        emu_run_frame();
        if ((fr + 1) % 60 == 0) {
            char path[512];
            snprintf(path, sizeof path, "/tmp/cca/tut_A_%d.ppm", fr + 1);
            write_ppm(path);
        }
    }

    /* Run B: light on (short burst: 90F, then release) */
    printf("=== Run B: light burst 90F ===\n");
    if (!nav_to_catch(buf, n)) return 1;
    write_ppm("/tmp/cca/tut_B_0.ppm");
    emu_set_ir(1);
    for (int fr = 0; fr < 900; fr++) {
        if (fr == 90) emu_set_ir(0); /* release after 90F */
        emu_set_input(0);
        emu_run_frame();
        if ((fr + 1) % 60 == 0) {
            char path[512];
            snprintf(path, sizeof path, "/tmp/cca/tut_B_%d.ppm", fr + 1);
            write_ppm(path);
        }
    }
    emu_set_ir(0);
    return 0;
}
