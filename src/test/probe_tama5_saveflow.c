/* TAMA5 save-flow probe: full cycle new game -> save -> reload -> continue.
 * Usage: probe_tama5_saveflow <rom> <new|continue>
 *   new: fresh cart, scripted A presses through title/menu/time-flow/
 *     time-setting/egg/name to the room, then emu_sram_save to
 *     /tmp/saveflow.sav. Prints size, RTC timer page, 32-byte RAM.
 *   continue: load ROM + /tmp/saveflow.sav (host time +120s), run to the
 *     title menu, dump a PPM, press A, run on and dump a PPM. Prints
 *     RTC + RAM. The PPMs show whether the game entered the room
 *     (continue OK) or showed "data is invalid" / a new-game flow.
 * Button bits: A=0x10. A press is held for 3 frames. */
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

static void dump_ppm(int fr, const char *tag) {
    const uint32_t *fb = emu_framebuffer();
    int w = emu_width();
    int h = (w == 256) ? 224 : 144;
    char path[160];
    snprintf(path, sizeof path, "/tmp/saveflow_%s_f%04d.ppm", tag, fr);
    FILE *p = fopen(path, "wb");
    if (!p) return;
    fprintf(p, "P6\n%d %d\n255\n", w, h);
    for (int i = 0; i < w * h; i++) {
        uint32_t c = fb[i];
        uint8_t px[3] = {(uint8_t)(c >> 16), (uint8_t)(c >> 8), (uint8_t)c};
        fwrite(px, 1, 3, p);
    }
    fclose(p);
    printf("F%-5d PPM %s fb=%08X\n", fr, path, fbhash());
    fflush(stdout);
}

static void print_state(const char *tag) {
    uint8_t *t = &g.ram[32];
    printf("%s RTC %02d:%02d:%02d d=%d%d m=%d%d y=%X%X mode=%02X dis=%d rtcTime=%lld\n",
           tag, t[4] + t[5] * 10, t[2] + t[3] * 10, t[0] + t[1] * 10,
           t[8], t[7], t[10], t[9], t[12], t[11], t[13], g.ram[96],
           (long long)g.rtcTime);
    printf("%s ram:", tag);
    for (int i = 0; i < 32; i++) printf(" %02X", g.ram[i]);
    printf("\n%s pages timer:", tag);
    for (int i = 0; i < 16; i++) printf(" %X", t[i]);
    printf(" alarm:");
    for (int i = 0; i < 16; i++) printf(" %X", g.ram[48 + i]);
    printf("\n");
    fflush(stdout);
}

int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    static uint8_t sav[256];
    FILE *f = fopen(argv[1], "rb");
    if (!f) { fprintf(stderr, "no rom\n"); return 1; }
    size_t n = fread(buf, 1, sizeof buf, f); fclose(f);
    const int64_t T0 = 1796000000LL;
    emu_set_option("boot_anim", 0);

    if (argc > 2 && strcmp(argv[2], "continue") == 0) {
        /* ---- phase 2: reload + continue ---- */
        emu_set_time(T0 + 120); /* 2 minutes "off" */
        emu_load_rom(buf, (uint32_t)n);
        FILE *s = fopen("/tmp/saveflow.sav", "rb");
        if (!s) { fprintf(stderr, "no /tmp/saveflow.sav\n"); return 1; }
        size_t sn = fread(sav, 1, sizeof sav, s); fclose(s);
        printf("sav loaded: %zu bytes, sram_load=%d sram_size=%u\n",
               sn, emu_sram_load(sav, (uint32_t)sn), emu_sram_size());
        print_state("after load");
        for (int fr = 0; fr < 3000; fr++) {
            int press = 0;
            if ((fr >= 1050 && fr < 1053) || (fr >= 1250 && fr < 1253) || (fr >= 2200 && fr < 2203)) press = 1; /* A: logo->menu, then choose つづきから */
            emu_set_input(press ? 0x10 : 0);
            emu_run_frame();
            if (fr == 1000) dump_ppm(fr, "cont_logo");
            if (fr == 1150) dump_ppm(fr, "cont_menu");
            if (fr == 1350) dump_ppm(fr, "cont_afterA");
            if (fr == 1800) dump_ppm(fr, "cont_f1800");
            if (fr == 2100) dump_ppm(fr, "cont_f2100");
            if (fr == 2400) dump_ppm(fr, "cont_after_cont");
            if (fr == 2800) dump_ppm(fr, "cont_f2800");
            if (fr % 300 == 0) {
                printf("F%-5d fb=%08X mode=%02X/%02X pc=%04X\n", fr, fbhash(),
                       emu_debug_read_raw(0xC0A6), emu_debug_read_raw(0xC0A7), emu_debug_pc());
                fflush(stdout);
            }
        }
        print_state("end continue");
        printf("end ram:");
        for (int i = 0; i < 32; i++) printf(" %02X", g.ram[i]);
        printf("\n");
        return 0;
    }

    /* ---- phase 1: new game to the room, then save ----
       Press list: A=0x10 at the listed frames (3 frames each).
       Down=0x08 at F880 moves the time-flow MODE cursor from
       たまごっちタイム to リアルタイム BEFORE A at F950 selects it
       (the A at F900 in the earlier run selected たまごっちタイム
       immediately, so Down after it only moved the speed). */
    emu_set_time(T0);
    emu_load_rom(buf, (uint32_t)n);
    printf("fresh cart, sram_size=%u\n", emu_sram_size());
    int presses[] = {600,700,800,950,1050,1150,1250,1400,1550,1700,1850,2000,
                     2150,2300,2450,2600,2750,2900,3050};
    int npress = (int)(sizeof presses / sizeof presses[0]);
    for (int fr = 0; fr < 3600; fr++) {
        int btn = 0;
        for (int i = 0; i < npress; i++)
            if (fr >= presses[i] && fr < presses[i] + 3) btn = 0x10;
        if (fr >= 880 && fr < 883) btn = 0x08; /* Down: time-flow mode -> リアルタイム */
        emu_set_input(btn);
        emu_run_frame();
        if (fr == 900) dump_ppm(fr, "new_timeflow");
        if (fr == 1000) dump_ppm(fr, "new_afterDown");
        if (fr == 3000) dump_ppm(fr, "new_room");
        if (fr % 600 == 0) {
            printf("F%-5d fb=%08X mode=%02X/%02X pc=%04X\n", fr, fbhash(),
                   emu_debug_read_raw(0xC0A6), emu_debug_read_raw(0xC0A7), emu_debug_pc());
            fflush(stdout);
        }
    }
    print_state("room");
    uint32_t sn = emu_sram_save(sav, sizeof sav);
    printf("sram_save=%u bytes\n", sn);
    FILE *o = fopen("/tmp/saveflow.sav", "wb");
    if (!o) { fprintf(stderr, "cannot write sav\n"); return 1; }
    fwrite(sav, 1, sn, o); fclose(o);
    printf("wrote /tmp/saveflow.sav (%u bytes)\n", sn);
    return 0;
}
