/* Probe: Robot Ponkotts (HuC3, header $0147 = 0xFE) - boot to menu, A to start,
   .sav round trip with the real ROM. */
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

/* count non-white pixels (the game shows a blank white screen when it does not boot) */
static int nonwhite(void) {
    const uint32_t *fb = emu_framebuffer();
    int n = 0;
    for (int i = 0; i < 160 * 144; i++) if (fb[i] != 0xFFFFFFFFu) n++;
    return n;
}

/* HuC3 bus helpers (same protocol as huc3_test.c) */
static void h3mode(uint8_t m) { busWrite(0x0000, m); }
static int h3ready(void) { h3mode(0x0D); return busRead(0xA000) & 1; }
static int h3cmd(int c, int arg) {
    int n = 0;
    while (!h3ready()) if (++n > 100000) return -1;
    h3mode(0x0B); busWrite(0xA000, (uint8_t)((c << 4) | (arg & 0xF)));
    h3mode(0x0D); busWrite(0xA000, 0xFE);
    n = 0;
    while (!h3ready()) { emu_run_slice(64); if (++n > 100000) return -2; }
    h3mode(0x0C); return busRead(0xA000) & 0x7F;
}
static void h3setAddr(int a) { h3cmd(4, a & 0xF); h3cmd(5, (a >> 4) & 0xF); }
static int h3readNib(void) { return h3cmd(1, 0) & 0x0F; }
static int h3read3(int a) { h3setAddr(a); int v = h3readNib(); v |= h3readNib() << 4; v |= h3readNib() << 8; return v; }

int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    FILE *f = fopen(argv[1], "rb");
    if (!f) { printf("cannot open %s\n", argv[1]); return 1; }
    size_t n = fread(buf, 1, sizeof buf, f);
    fclose(f);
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
