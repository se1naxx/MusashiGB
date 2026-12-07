/* mev_suite_probe.c - Drive a menu ROM (mev1_menu.gb / musashi_suite_all.gb)
 * with joypad input and report all suites' MEV1 evidence.
 * Usage: mev_suite_probe <rom.gb> <nitems> [outdir]
 * For each menu item: navigate with DOWN (cursor persists across returns),
 * press A to run, wait until the MEV1 status leaves 0xFF, print the header
 * + records, save a PPM of the result screen, press B to return.
 * Exit 0 always (this is a report tool; the caller judges the results).
 * emu_set_input bits: 0 Right, 1 Left, 2 Up, 3 Down, 4 A, 5 B, 6 Select, 7 Start. */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include "../core/gb.c"

static uint8_t buf[0x800000];

#define BTN_DOWN  0x08
#define BTN_A     0x10
#define BTN_B     0x20

static void press(uint32_t b, int frames) {
    emu_set_input(b);
    for (int i = 0; i < frames; i++) emu_run_frame();
    emu_set_input(0);
    for (int i = 0; i < 3; i++) emu_run_frame();
}

static void save_ppm(const char *path) {
    FILE *o = fopen(path, "wb");
    if (!o) { fprintf(stderr, "cannot write %s\n", path); return; }
    fprintf(o, "P6 160 144 255\n");
    const uint32_t *fb = emu_framebuffer();
    for (int i = 0; i < 160 * 144; i++) {
        uint32_t px = fb[i];
        uint8_t rgb[3] = { (uint8_t)(px >> 16), (uint8_t)(px >> 8), (uint8_t)px };
        fwrite(rgb, 1, 3, o);
    }
    fclose(o);
}

static int wait_done(int maxframes) {
    for (int i = 0; i < maxframes; i++) {
        emu_run_frame();
        if (memcmp(g.wram, "MEV1", 4) == 0 && (g.wram[6] == 0 || g.wram[6] == 1))
            return 1;
    }
    return 0;
}

int main(int argc, char **argv) {
    if (argc < 3) { fprintf(stderr, "usage: mev_suite_probe <rom.gb> <nitems> [outdir]\n"); return 2; }
    int nitems = atoi(argv[2]);
    const char *outdir = argc >= 4 ? argv[3] : "/tmp";
    FILE *f = fopen(argv[1], "rb");
    if (!f) { fprintf(stderr, "cannot open %s\n", argv[1]); return 2; }
    size_t n = fread(buf, 1, sizeof buf, f);
    fclose(f);
    if (n < 0x150) { fprintf(stderr, "ROM too small\n"); return 2; }

    emu_set_option("boot_anim", 0);
    emu_load_rom(buf, (uint32_t)n);
    emu_set_time(1700000000);

    for (int i = 0; i < 15; i++) emu_run_frame();
    char path[512];
    snprintf(path, sizeof path, "%s/menu.ppm", outdir);
    save_ppm(path);
    printf("menu screen saved to %s\n", path);

    int cursor = 0;
    for (int t = 0; t < nitems; t++) {
        int downs = (t - cursor + nitems) % nitems;
        for (int d = 0; d < downs; d++) press(BTN_DOWN, 5);
        cursor = t;
        press(BTN_A, 5);
        if (!wait_done(900)) {
            printf("item %d: TIMEOUT (no MEV1 result)\n", t);
            continue;
        }
        uint8_t *w = g.wram;
        printf("item %d: suite=%d status=%d total=%d pass=%d fail=%d hw_model=0x%02X hw_speed=0x%02X\n",
               t, w[5], w[6], w[7], w[8], w[9], w[10], w[11]);
        for (int i = 0; i < w[9] && i < 16; i++) {
            uint8_t *r = w + 0x10 + i * 14;
            uint16_t addr = r[2] | (r[3] << 8);
            uint32_t exp = r[4] | (r[5] << 8) | (r[6] << 16) | ((uint32_t)r[7] << 24);
            uint32_t act = r[8] | (r[9] << 8) | (r[10] << 16) | ((uint32_t)r[11] << 24);
            printf("  record#%d: test=%d reason=0x%02X addr=$%04X exp=0x%08X act=0x%08X ly=%d div=0x%02X\n",
                   i, r[0], r[1], addr, exp, act, r[12], r[13]);
        }
        for (int i = 0; i < 10; i++) emu_run_frame();
        snprintf(path, sizeof path, "%s/result_%d.ppm", outdir, t);
        save_ppm(path);
        printf("  result screen saved to %s\n", path);
        press(BTN_B, 5);
        for (int i = 0; i < 20; i++) emu_run_frame();
    }
    return 0;
}
