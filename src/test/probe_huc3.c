/* Probe: Robot Ponkotts (HuC3, header $0147 = 0xFE) - boot to menu, A to start,
   .sav round trip with the real ROM. */
#include <stdio.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include "../core/gb.c"
#include "probe_util.h"
#include "probe_load.h"
#include "probe_common.h"

/* count non-white pixels (the game shows a blank white screen when it does not boot) */
static int nonwhite(void) {
    const uint32_t *fb = emu_framebuffer();
    int n = 0;
    for (int i = 0; i < 160 * 144; i++) if (fb[i] != 0xFFFFFFFFu) n++;
    return n;
}


int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    size_t n;
    if (!probe_read_file(argv[1], buf, sizeof buf, &n)) { printf("cannot open %s\n", argv[1]); return 1; }
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", 0);
    emu_set_time(1764860000);
    if (!emu_load_rom(buf, (uint32_t)n)) { printf("load failed\n"); return 1; }
    printf("loaded: mbc=%d romBanks=%d ramSize=%d cgb=%d battery=%d sram_size=%u\n",
        g.mbc, g.romBanks, g.ramSize, g.cgb, g.battery, emu_sram_size());

    /* boot progression */
    for (int fr = 0; fr < 300; fr++) { emu_set_input(0); emu_run_frame(); }
    printf("300F: PC=%04X nonwhite=%d\n", emu_debug_pc(), nonwhite());
    write_ppm("/tmp/huc3/robo_300f.ppm");
    for (int fr = 0; fr < 300; fr++) { emu_set_input(0); emu_run_frame(); }
    printf("600F: PC=%04X nonwhite=%d\n", emu_debug_pc(), nonwhite());
    write_ppm("/tmp/huc3/robo_600f.ppm");
    for (int fr = 0; fr < 600; fr++) { emu_set_input(0); emu_run_frame(); }
    printf("1200F: PC=%04X nonwhite=%d\n", emu_debug_pc(), nonwhite());
    write_ppm("/tmp/huc3/robo_1200f.ppm");
    for (int fr = 0; fr < 1200; fr++) { emu_set_input(0); emu_run_frame(); }
    printf("2400F: PC=%04X nonwhite=%d\n", emu_debug_pc(), nonwhite());
    write_ppm("/tmp/huc3/robo_2400f.ppm");

    /* press A (select the top menu item) and run on */
    for (int fr = 0; fr < 10; fr++) { emu_set_input(0x10); emu_run_frame(); }
    emu_set_input(0);
    for (int fr = 0; fr < 600; fr++) { emu_set_input(0); emu_run_frame(); }
    printf("3010F (after A): PC=%04X nonwhite=%d\n", emu_debug_pc(), nonwhite());
    write_ppm("/tmp/huc3/robo_after_a.ppm");
    for (int fr = 0; fr < 1200; fr++) { emu_set_input(0); emu_run_frame(); }
    printf("4210F: PC=%04X nonwhite=%d\n", emu_debug_pc(), nonwhite());
    write_ppm("/tmp/huc3/robo_4210f.ppm");

    /* clock state after boot (the game queries/copies the time while starting) */
    h3cmd(6, 0);
    printf("clock: minutes=%d days=%d (game time after boot)\n", h3read3(0x00), h3read3(0x03));

    /* .sav round trip with the real ROM */
    static uint8_t sav[0x8000 + 4096];
    uint32_t sn = emu_sram_save(sav, sizeof sav);
    printf("sram_save: size=%u (want 33032)\n", sn);
    FILE *sf = fopen("/tmp/huc3/robopon.sav", "wb");
    if (sf) { fwrite(sav, 1, sn, sf); fclose(sf); printf("wrote /tmp/huc3/robopon.sav\n"); }
    /* reload the ROM and the save, then check the game still boots */
    if (!emu_load_rom(buf, (uint32_t)n)) { printf("reload failed\n"); return 1; }
    printf("reloaded: mbc=%d sram_size=%u\n", g.mbc, emu_sram_size());
    printf("sram_load: %d\n", emu_sram_load(sav, sn));
    h3cmd(6, 0);
    printf("clock after .sav load: minutes=%d days=%d\n", h3read3(0x00), h3read3(0x03));
    for (int fr = 0; fr < 600; fr++) { emu_set_input(0); emu_run_frame(); }
    printf("600F after reload: PC=%04X nonwhite=%d\n", emu_debug_pc(), nonwhite());
    write_ppm("/tmp/huc3/robo_reload_600f.ppm");
    return 0;
}
