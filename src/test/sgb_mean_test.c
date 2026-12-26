/* sgb_mean_test.c — broken and random SGB packets against the core, with
 * the host's SGB menu and four players busy at the same time.
 *
 *   1. Nothing may read or write outside its memory (build with the
 *      sanitizers).
 *   2. The menu must not leave a trace: the same packets with and without
 *      menu colors end in the same picture and the same console state.
 *
 * Build:  cc -O1 -g -fsanitize=address,undefined -fno-sanitize-recover=all -o sgb_mean_test sgb_mean_test.c -lm
 * Run:    ./sgb_mean_test [rounds] [seed]   (exit 0 = all pass)
 */
#include <stdio.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include "../core/gb.c"
#include "probe_rom.h"

static uint32_t rs;
static uint32_t rnd(void) { rs ^= rs << 13; rs ^= rs >> 17; rs ^= rs << 5; return rs; }
static uint32_t rm; /* the menu's own dice, so that the game's stay the same */
static uint32_t rndm(void) { rm ^= rm << 13; rm ^= rm >> 17; rm ^= rm << 5; return rm; }

static void bitsOut(const uint8_t *p, int n) {
    for (int i = 0; i < n; i++) {
        busWrite(0xFF00, (p[i / 8] >> (i % 8)) & 1 ? 0x10 : 0x20);
        busWrite(0xFF00, 0x30);
    }
}

static void packets(void) {
    uint8_t p[16 * 7];
    int cmd = (int)(rnd() % 40), n = (int)(rnd() & 7);
    if (cmd > 0x1F) cmd = (int[]){0x00, 0x01, 0x04, 0x07, 0x0A, 0x11, 0x16, 0x17}[cmd & 7];
    if (cmd == 0x0E && rnd() % 8) cmd = 0x0A; /* ICON_EN can end all: keep it rare */
    for (int i = 0; i < (int)sizeof p; i++) p[i] = (uint8_t)(rnd() % 3 ? rnd() : (rnd() & 1 ? 0xFF : 0));
    p[0] = (uint8_t)(cmd << 3 | n);
    int send = rnd() % 6 ? (n ? n : 1) : (int)(1 + rnd() % 7); /* the length lies sometimes */
    for (int k = 0; k < send; k++) {
        if (rnd() % 20) busWrite(0xFF00, 0x00); /* the start pulse is missing sometimes */
        busWrite(0xFF00, 0x30);
        int nb = rnd() % 10 ? 128 : (int)(rnd() % 200); /* cut short or too long */
        if (nb > 128) { bitsOut(p + 16 * k, 128); nb -= 128; }
        bitsOut(p + 16 * k, nb);
        busWrite(0xFF00, rnd() % 10 ? 0x20 : (uint8_t)rnd()); /* bad stop bit */
        busWrite(0xFF00, 0x30);
        if (rnd() % 30 == 0) emu_run_frame();
    }
}

static void menuNoise(void) {
    uint32_t c[4];
    for (int i = 0; i < 4; i++) c[i] = rndm();
    switch (rndm() % 5) {
    case 0: case 1: emu_set_sgb_palette(c); break;
    case 2: emu_sgb_restore_game_palette(); break;
    case 3: emu_set_sgb_border_mode((int)(rndm() % 5) - 1); break;
    default: (void)emu_framebuffer(); break;
    }
    (void)(emu_sgb_active() + emu_sgb_hw() + emu_sgb_icon_en() + emu_sgb_pal_pri() + emu_sgb_menu_palette());
}

static uint64_t hash(uint64_t h, const void *p, size_t n) {
    const uint8_t *b = p;
    for (size_t i = 0; i < n; i++) h = (h ^ b[i]) * 0x100000001B3ull;
    return h;
}

static uint8_t cart[0x8000], st[2][sizeof(GB)];

static uint64_t round_(uint32_t seed, int menu, int slot, long *cmds) {
    rs = seed; rm = seed ^ 0x5A5A5A5A;
    emu_set_option("hardware", rnd() & 1 ? 4 : 5);
    probe_make_min_rom(cart, "SGBMEANEST", 0, 3);
    emu_set_time(1700000000); /* before the ROM: the clock is part of the state */
    emu_load_rom(cart, sizeof cart);
    emu_set_sgb_border_mode(0);
    emu_run_frame();
    int steps = (int)(20 + rnd() % 60);
    for (int i = 0; i < steps; i++) {
        switch (rnd() % 12) {
        case 0: emu_run_frame(); break;
        case 1: for (int k = 0; k < 200; k++) g.vram[rnd() % 0x2000] = (uint8_t)rnd(); break;
        case 2: busWrite(0xFF40, (uint8_t)rnd()); break;
        case 3: busWrite(0xFF00, (uint8_t)rnd()); (void)busRead(0xFF00); break;
        case 4: if (rnd() % 10 == 0) emu_reset(); break;
        case 5: busWrite(0xFF47, (uint8_t)rnd()); break;
        default: packets(); (*cmds)++; break;
        }
        emu_set_input(rnd());
        (void)busRead(0xFF00);
        if (menu) menuNoise();
    }
    emu_sgb_restore_game_palette();
    emu_set_sgb_border_mode(0);
    emu_run_frame();
    memcpy(st[slot], &g, sizeof g);
    /* A picture frozen by MASK_EN 1 keeps the colors it was frozen with. */
    const uint32_t *fb = emu_framebuffer();
    uint64_t h = 1469598103934665603ull;
    if (sgbMask != 1) h = hash(h, fb, 256 * 224 * 4);
    h = hash(h, sgbPal, sizeof sgbPal);
    h = hash(h, sgbAttr, sizeof sgbAttr);
    h = hash(h, &sgbMltCount, sizeof sgbMltCount);
    return hash(h, &sgbMltCur, sizeof sgbMltCur);
}

int main(int argc, char **argv) {
    int rounds = argc > 1 ? atoi(argv[1]) : 300, bad = 0;
    uint32_t seed = argc > 2 ? (uint32_t)strtoul(argv[2], 0, 0) : 1;
    long cmds = 0;
    emu_set_option("boot_anim", 0);
    for (int i = 0; i < rounds; i++) {
        uint32_t s = (seed + (uint32_t)i) * 2654435761u | 1;
        uint64_t a = round_(s, 0, 0, &cmds), b = round_(s, 1, 1, &cmds);
        int same = !memcmp(st[0], st[1], sizeof(GB));
        if (a != b || !same) { bad++; if (bad < 6) printf("NG: seed %u, picture %s, console %s\n", seed + (uint32_t)i, a == b ? "same" : "differs", same ? "same" : "differs"); }
    }
    printf("sgb_mean_test: %d rounds x 2, %ld commands, %d NG\n", rounds, cmds, bad);
    return bad != 0;
}
