/* probe_rtc3test.c — rtc3test v004 (MBC3 RTC) menu runner.
 * Usage: probe_rtc3test <rtc3test.gb> <outdir>
 * The ROM is menu-driven: A runs Basic, Down+A runs Range, Down+Down+A
 * runs Sub-second writes. Runs each suite 3600F and dumps a PPM per
 * suite; the result screens are checked by eye (as in the compat sweep).
 * Prints CHECK lines for load only; the suite results are in the PPMs.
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
    printf("wrote %s\n", path);
}

static void run_frames(int n, uint32_t buttons) {
    for (int fr = 0; fr < n; fr++) { emu_set_input(buttons); emu_run_frame(); }
}

static void press(uint32_t buttons) {
    run_frames(10, buttons);
    run_frames(5, 0);
}

int main(int argc, char **argv) {
    static uint8_t buf[0x80000];
    if (argc < 3) { printf("usage: probe_rtc3test <rom> <outdir>\n"); return 2; }
    FILE *f = fopen(argv[1], "rb");
    if (!f) { printf("cannot open %s\n", argv[1]); return 1; }
    size_t n = fread(buf, 1, sizeof buf, f);
    fclose(f);
    emu_set_option("boot_anim", 0);
    emu_set_time(1764860000);
    if (!emu_load_rom(buf, (uint32_t)n)) { printf("load failed\n"); return 1; }
    printf("loaded: mbc=%d hasRtc=%d ramSize=%d\n", g.mbc, g.hasRtc, g.ramSize);

    char path[512];
    /* menu */
    run_frames(600, 0);
    snprintf(path, sizeof path, "%s/menu.ppm", argv[2]);
    write_ppm(path);
    /* Basic: cursor is already on Basic tests */
    press(0x10); /* A */
    run_frames(3600, 0);
    snprintf(path, sizeof path, "%s/basic.ppm", argv[2]);
    write_ppm(path);
    /* back to menu (A = Return on the results screen), then Range */
    press(0x10); /* A: Return */
    run_frames(300, 0);
    press(0x08); /* Down */
    run_frames(60, 0);
    press(0x10); /* A */
    run_frames(3600, 0);
    snprintf(path, sizeof path, "%s/range.ppm", argv[2]);
    write_ppm(path);
    /* back to menu (A = Return on the results screen), then Sub-second writes.
       The menu remembers the last selection (cursor stays on Range), so
       one Down reaches Sub-second; two Downs wrap around to Basic. */
    press(0x10); /* A: Return */
    run_frames(300, 0);
    press(0x08); /* Down */
    run_frames(60, 0);
    press(0x10); /* A */
    run_frames(3600, 0);
    snprintf(path, sizeof path, "%s/subsecond.ppm", argv[2]);
    write_ppm(path);
    printf("rtc3test run done\n");
    return 0;
}
