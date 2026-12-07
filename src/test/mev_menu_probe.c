/* mev_menu_probe.c - Drive the MEV1 menu ROM (mev1_menu.gb) with joypad input
 * and verify all 4 suites run and report their evidence.
 * Usage: mev_menu_probe <mev1_menu.gb> [outdir]
 * For each suite: press A (or DOWN+A) to run it, wait until the MEV1 status
 * leaves 0xFF, dump the header, save a PPM of the result screen, press B
 * to return to the menu. Exit 0 only if all 4 suites report the expected
 * MEV1 suite id and the expected pass/fail counts.
 * emu_set_input bits: 0 Right, 1 Left, 2 Up, 3 Down, 4 A, 5 B, 6 Select, 7 Start. */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include "../core/gb.c"

static uint8_t buf[0x800000];

#define BTN_RIGHT 0x01
#define BTN_LEFT  0x02
#define BTN_UP    0x04
#define BTN_DOWN  0x08
#define BTN_A     0x10
#define BTN_B     0x20
#define BTN_SEL   0x40
#define BTN_START 0x80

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

/* wait until the MEV1 header status is 0 or 1 (test finished), or timeout */
static int wait_done(int maxframes) {
    for (int i = 0; i < maxframes; i++) {
        emu_run_frame();
        if (memcmp(g.wram, "MEV1", 4) == 0 && (g.wram[6] == 0 || g.wram[6] == 1))
            return 1;
    }
    return 0;
}

int main(int argc, char **argv) {
    if (argc < 2) { fprintf(stderr, "usage: mev_menu_probe <mev1_menu.gb> [outdir]\n"); return 2; }
    const char *outdir = argc >= 3 ? argv[2] : "/tmp";
    FILE *f = fopen(argv[1], "rb");
    if (!f) { fprintf(stderr, "cannot open %s\n", argv[1]); return 2; }
    size_t n = fread(buf, 1, sizeof buf, f);
    fclose(f);
    if (n < 0x150) { fprintf(stderr, "ROM too small\n"); return 2; }

    emu_set_option("boot_anim", 0);
    emu_load_rom(buf, (uint32_t)n);
    emu_set_time(1700000000);

    /* let the menu draw */
    for (int i = 0; i < 15; i++) emu_run_frame();
    char path[512];
    snprintf(path, sizeof path, "%s/menu.ppm", outdir);
    save_ppm(path);
    printf("menu screen saved to %s\n", path);

    /* expected: suite id, status, total, pass, fail */
    static const int exp[4][5] = {
        {0, 1, 3, 2, 1},  /* SELFTEST: FAIL 02/03 */
        {2, 0, 4, 4, 0},  /* STAT_EDGE: PASS 04/04 */
        {1, 1, 4, 0, 4},  /* MALICE_V5: FAIL 00/04 */
        {3, 1, 4, 3, 1},  /* SERIAL_XFER: FAIL 03/04 */
    };
    static const char *names[4] = {"selftest", "stat_edge", "malice_v5", "serial_xfer"};
    int ok = 1;
    int cursor = 0; /* menu cursor persists across returns (not reset) */
    for (int t = 0; t < 4; t++) {
        /* navigate: DOWN presses needed from current cursor to target t */
        int downs = (t - cursor + 4) % 4;
        for (int d = 0; d < downs; d++) press(BTN_DOWN, 5);
        cursor = t;
        press(BTN_A, 5);
        if (!wait_done(600)) {
            printf("suite %s: TIMEOUT (no MEV1 result)\n", names[t]);
            ok = 0;
            break;
        }
        uint8_t *w = g.wram;
        printf("suite %s: suite=%d status=%d total=%d pass=%d fail=%d hw_model=0x%02X hw_speed=0x%02X\n",
               names[t], w[5], w[6], w[7], w[8], w[9], w[10], w[11]);
        for (int i = 0; i < w[9] && i < 16; i++) {
            uint8_t *r = w + 0x10 + i * 14;
            uint16_t addr = r[2] | (r[3] << 8);
            printf("  record#%d: test=%d reason=0x%02X addr=$%04X act=0x%02X\n",
                   i, r[0], r[1], addr, r[8]);
        }
        for (int i = 0; i < 10; i++) emu_run_frame(); /* let result screen draw */
        snprintf(path, sizeof path, "%s/result_%s.ppm", outdir, names[t]);
        save_ppm(path);
        printf("  result screen saved to %s\n", path);
        if (w[5] != exp[t][0] || w[6] != exp[t][1] || w[7] != exp[t][2] ||
            w[8] != exp[t][3] || w[9] != exp[t][4]) {
            printf("  MISMATCH: expected suite=%d status=%d total=%d pass=%d fail=%d\n",
                   exp[t][0], exp[t][1], exp[t][2], exp[t][3], exp[t][4]);
            ok = 0;
        }
        /* back to menu */
        press(BTN_B, 5);
        for (int i = 0; i < 20; i++) emu_run_frame();
    }
    printf(ok ? "MEV1 MENU: ALL 4 SUITES OK\n" : "MEV1 MENU: FAILURES (see above)\n");
    return ok ? 0 : 1;
}
