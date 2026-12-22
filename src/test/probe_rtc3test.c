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
#include "probe_load.h"
#include "probe_common.h"

static void press(uint32_t buttons) {
    run_frames_keep(10, buttons);
    run_frames_keep(5, 0);
}

int main(int argc, char **argv) {
    static uint8_t buf[0x80000];
    if (argc < 3) { printf("usage: probe_rtc3test <rom> <outdir>\n"); return 2; }
    size_t n;
    if (!probe_read_file(argv[1], buf, sizeof buf, &n)) { printf("cannot open %s\n", argv[1]); return 1; }
    emu_set_option("boot_anim", 0);
    emu_set_time(1764860000);
    if (!emu_load_rom(buf, (uint32_t)n)) { printf("load failed\n"); return 1; }
    printf("loaded: mbc=%d hasRtc=%d ramSize=%d\n", g.mbc, g.hasRtc, g.ramSize);

    char path[512];
    /* menu */
    run_frames_keep(600, 0);
    snprintf(path, sizeof path, "%s/menu.ppm", argv[2]);
    write_ppm(path);
    /* Basic: cursor is already on Basic tests */
    press(0x10); /* A */
    run_frames_keep(3600, 0);
    snprintf(path, sizeof path, "%s/basic.ppm", argv[2]);
    write_ppm(path);
    /* back to menu (A = Return on the results screen), then Range */
    press(0x10); /* A: Return */
    run_frames_keep(300, 0);
    press(0x08); /* Down */
    run_frames_keep(60, 0);
    press(0x10); /* A */
    run_frames_keep(3600, 0);
    snprintf(path, sizeof path, "%s/range.ppm", argv[2]);
    write_ppm(path);
    /* back to menu (A = Return on the results screen), then Sub-second writes.
       The menu remembers the last selection (cursor stays on Range), so
       one Down reaches Sub-second; two Downs wrap around to Basic. */
    press(0x10); /* A: Return */
    run_frames_keep(300, 0);
    press(0x08); /* Down */
    run_frames_keep(60, 0);
    press(0x10); /* A */
    run_frames_keep(3600, 0);
    snprintf(path, sizeof path, "%s/subsecond.ppm", argv[2]);
    write_ppm(path);
    printf("rtc3test run done\n");
    return 0;
}
