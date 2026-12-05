/* Explore: Chee Chai Alien - advance the intro with A presses, capture screens.
 * Finds the "ふしぎなひかり あびせてほしい" (shine a mysterious light) scene. */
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

int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    FILE *f = fopen(argv[1], "rb");
    if (!f) { printf("cannot open %s\n", argv[1]); return 1; }
    size_t n = fread(buf, 1, sizeof buf, f);
    fclose(f);
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", 0);
    if (!emu_load_rom(buf, (uint32_t)n)) { printf("load failed\n"); return 1; }
    printf("loaded: mbc=%d romBanks=%d ramSize=%d cgb=%d\n",
        g.mbc, g.romBanks, g.ramSize, g.cgb);

    /* run to title (600F), press A to start */
    for (int fr = 0; fr < 600; fr++) { emu_set_input(0); emu_run_frame(); }
    for (int fr = 0; fr < 10; fr++) { emu_set_input(0x10); emu_run_frame(); }
    emu_set_input(0);

    /* advance text: press A for 10 frames every 90 frames, up to 12000F.
       Capture every 1200 frames. */
    int caps[] = {14400, 18000, 21600, 25200, 28800, 32400, 36000};
    int ci = 0;
    for (int fr = 610; fr < 36000; fr++) {
        uint32_t keys = 0;
        if ((fr % 90) < 10) keys = 0x10; /* A */
        emu_set_input(keys);
        emu_run_frame();
        if (ci < 7 && fr + 1 == caps[ci]) {
            char path[512];
            snprintf(path, sizeof path, "/tmp/cca/explore_%d.ppm", caps[ci]);
            write_ppm(path);
            ci++;
        }
    }
    return 0;
}
