/* TAMA5 menu explorer: boot the ROM and log framebuffer hash + WRAM mode
 * bytes over time, pressing A (3 frames) at the frames given on the
 * command line. Used to learn the menu flow (title -> new game ->
 * time flow -> time setting -> egg -> name -> room) so a save-flow
 * reproduction probe can be scripted.
 * Usage: probe_tama5_menu <rom> [sav|-] [hosttime] [frames] [press1,press2,...]
 *   sav: path to a .sav to load (or "-" for a fresh cart).
 *   hosttime: fixed unix time for emu_set_time (0 = do not set).
 *   frames: total frames to run (default 1200).
 *   press list: comma-separated frame numbers; A (0x10) is held for
 *     3 frames starting at each listed frame.
 * Prints every 15 frames: F, fb hash, WRAM C0A6/C0A7 (mode), PC,
 * RTC timer page (sec/min/hour/day/mon/year), g.ram[0..3,31]. */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include "../core/gb.c"

static uint32_t fbhash(void) {
    const uint32_t *fb = emu_framebuffer();
    int w = emu_width();
    int h = (w == 256) ? 224 : 144;
    uint32_t x = 2166136261u;
    for (int i = 0; i < w * h; i++) { x ^= fb[i]; x *= 16777619u; }
    return x;
}

static void print_timer(void) {
    uint8_t *t = &g.ram[32];
    printf(" RTC %02d:%02d:%02d d=%d%d m=%d%d y=%X%X mode=%02X dis=%d",
           t[4] + t[5] * 10, t[2] + t[3] * 10, t[0] + t[1] * 10,
           t[8], t[7], t[10], t[9], t[12], t[11], t[13], g.ram[96]);
}

static void dump_ppm(int fr, const char *tag) {
    const uint32_t *fb = emu_framebuffer();
    int w = emu_width();
    int h = (w == 256) ? 224 : 144;
    char path[160];
    snprintf(path, sizeof path, "/tmp/menu_%s_f%04d.ppm", tag, fr);
    FILE *p = fopen(path, "wb");
    if (!p) return;
    fprintf(p, "P6\n%d %d\n255\n", w, h);
    for (int i = 0; i < w * h; i++) {
        uint32_t c = fb[i];
        uint8_t px[3] = {(uint8_t)(c >> 16), (uint8_t)(c >> 8), (uint8_t)c};
        fwrite(px, 1, 3, p);
    }
    fclose(p);
    printf("F%-5d PPM %s\n", fr, path);
    fflush(stdout);
}

int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    static uint8_t sav[256];
    FILE *f = fopen(argv[1], "rb");
    if (!f) { fprintf(stderr, "no rom\n"); return 1; }
    size_t n = fread(buf, 1, sizeof buf, f); fclose(f);
    int64_t ht = argc > 3 ? atoll(argv[3]) : 0;
    int frames = argc > 4 ? atoi(argv[4]) : 1200;
    int presses[64]; int npress = 0;
    if (argc > 5) {
        char *s = argv[5];
        while (*s && npress < 64) { presses[npress++] = atoi(s); while (*s && *s != ',') s++; if (*s == ',') s++; }
    }
    emu_set_option("boot_anim", 0);
    if (ht > 0) emu_set_time(ht);
    emu_load_rom(buf, (uint32_t)n);
    if (argc > 2 && strcmp(argv[2], "-") != 0) {
        FILE *s = fopen(argv[2], "rb");
        if (!s) { fprintf(stderr, "no sav\n"); return 1; }
        size_t sn = fread(sav, 1, sizeof sav, s); fclose(s);
        printf("sav loaded: %zu bytes, sram_load=%d sram_size=%u\n",
               sn, emu_sram_load(sav, (uint32_t)sn), emu_sram_size());
    } else {
        printf("fresh cart (no sav), sram_size=%u\n", emu_sram_size());
    }
    for (int fr = 0; fr < frames; fr++) {
        int press = 0;
        for (int i = 0; i < npress; i++)
            if (fr >= presses[i] && fr < presses[i] + 3) press = 1;
        emu_set_input(press ? 0x10 : 0);
        emu_run_frame();
        if (press) dump_ppm(fr, "press");
        if (fr % 15 == 0 || press) {
            printf("F%-5d fb=%08X mode=%02X/%02X pc=%04X ram0=%02X ram1=%02X ram31=%02X unk=%02X",
                   fr, fbhash(), emu_debug_read_raw(0xC0A6), emu_debug_read_raw(0xC0A7),
                   emu_debug_pc(), g.ram[0], g.ram[1], g.ram[31], g.tama5_unk);
            print_timer();
            printf("\n");
            fflush(stdout);
        }
    }
    printf("final ram:");
    for (int i = 0; i < 32; i++) printf(" %02X", g.ram[i]);
    printf("\n");
    return 0;
}
