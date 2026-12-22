/* Probe 2: Robot Ponkotts - catch the Hudson logo (early frames), then
   A from the demo to the title, A/Start on the title to reach the menu. */
#include <stdio.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include "../core/gb.c"
#include "probe_load.h"
#include "probe_common.h"

int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    size_t n;
    if (!probe_read_file(argv[1], buf, sizeof buf, &n)) { printf("cannot open %s\n", argv[1]); return 1; }
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", 0);
    emu_set_time(1764860000);
    if (!emu_load_rom(buf, (uint32_t)n)) { printf("load failed\n"); return 1; }
    printf("loaded: mbc=%d\n", g.mbc);

    /* early frames: catch the Hudson logo */
    char path[64];
    for (int i = 1; i <= 10; i++) {
        run_frames_keep(60, 0);
        snprintf(path, sizeof path, "/tmp/huc3/early_%df.ppm", i * 60);
        printf("%dF: PC=%04X\n", i * 60, emu_debug_pc());
        write_ppm(path);
    }
    /* now in the demo battle (or title); press A to get to the title screen */
    run_frames_keep(600, 0);
    printf("1200F: PC=%04X (demo/title)\n", emu_debug_pc());
    run_frames_keep(10, 0x10); /* A */
    run_frames_keep(300, 0);
    printf("after A: PC=%04X\n", emu_debug_pc());
    write_ppm("/tmp/huc3/menu_title.ppm");
    /* press A on the title screen -> menu */
    run_frames_keep(10, 0x10); /* A */
    run_frames_keep(120, 0);
    printf("after A on title: PC=%04X\n", emu_debug_pc());
    write_ppm("/tmp/huc3/menu_after_a.ppm");
    run_frames_keep(480, 0);
    printf("later: PC=%04X\n", emu_debug_pc());
    write_ppm("/tmp/huc3/menu_later.ppm");
    /* if the menu is up, press Start too and see */
    run_frames_keep(10, 0x80); /* Start */
    run_frames_keep(300, 0);
    printf("after Start: PC=%04X\n", emu_debug_pc());
    write_ppm("/tmp/huc3/menu_after_start.ppm");
    return 0;
}
