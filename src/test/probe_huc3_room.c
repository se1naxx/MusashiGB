/* Probe 3: Robot Ponkotts - title -> menu -> A on "hajime kara asobu" -> room. */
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
    /* demo battle, then A to the title screen; let it settle */
    run_frames_keep(1200, 0);
    run_frames_keep(10, 0x10); /* A */
    run_frames_keep(600, 0);
    printf("title: PC=%04X\n", emu_debug_pc());
    write_ppm("/tmp/huc3/room_title.ppm");
    /* A on the title -> menu */
    run_frames_keep(10, 0x10); /* A */
    run_frames_keep(600, 0);
    printf("menu: PC=%04X\n", emu_debug_pc());
    write_ppm("/tmp/huc3/room_menu.ppm");
    /* A on "hajime kara asobu" (top item) -> room */
    run_frames_keep(10, 0x10); /* A */
    run_frames_keep(600, 0);
    printf("after A on menu: PC=%04X\n", emu_debug_pc());
    write_ppm("/tmp/huc3/room_after_a.ppm");
    run_frames_keep(1200, 0);
    printf("later: PC=%04X\n", emu_debug_pc());
    write_ppm("/tmp/huc3/room_later.ppm");
    return 0;
}
