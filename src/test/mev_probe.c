/* mev_probe.c - Run a MEV1 test ROM and dump serial log + WRAM $C000-$C0FF.
 * Usage: mev_probe <rom.gb> [maxframes]
 * Prints the serial log, then a hex dump of WRAM $C000-$C0FF (g.wram[0..0xFF]),
 * and a parsed MEV1 header/record summary. Exit 0 if "MEV1" magic found. */
#define _GNU_SOURCE /* for memmem */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include "../core/gb.c"

static uint8_t buf[0x800000];

int main(int argc, char **argv) {
    if (argc < 2) { fprintf(stderr, "usage: mev_probe <rom.gb> [maxframes]\n"); return 2; }
    int maxframes = argc >= 3 ? atoi(argv[2]) : 600;
    FILE *f = fopen(argv[1], "rb");
    if (!f) { fprintf(stderr, "cannot open %s\n", argv[1]); return 2; }
    size_t n = fread(buf, 1, sizeof buf, f);
    fclose(f);
    if (n < 0x150) { fprintf(stderr, "ROM too small\n"); return 2; }

    emu_set_option("boot_anim", 0);
    emu_load_rom(buf, (uint32_t)n);
    emu_set_time(1700000000);

    int found = 0;
    for (int fr = 0; fr < maxframes; fr++) {
        emu_run_frame();
        /* serialLog may contain NUL bytes (SB=$00 logs), so do not use
         * strlen/strstr on it. Scan the raw buffer up to serialLen. */
        if (serialLen > 0 && memmem(serialLog, (size_t)serialLen, "MEV1:", 5)) { found = 1; break; }
    }
    /* settle a few more frames so the halt loop is reached */
    for (int i = 0; i < 5; i++) emu_run_frame();

    printf("=== serial log (%d bytes) ===\n", serialLen);
    if (serialLen > 0) {
        /* print printable bytes, escape the rest as \xNN */
        for (int i = 0; i < serialLen; i++) {
            unsigned char c = (unsigned char)serialLog[i];
            if (c >= 0x20 && c < 0x7F) putchar(c);
            else printf("\\x%02X", c);
        }
        putchar('\n');
    }

    printf("=== WRAM $C000-$C0FF ===\n");
    for (int row = 0; row < 16; row++) {
        printf("$C%02X0: ", row);
        for (int col = 0; col < 16; col++)
            printf("%02X ", g.wram[row * 16 + col]);
        putchar('\n');
    }

    /* parse the MEV1 header */
    uint8_t *w = g.wram;
    if (memcmp(w, "MEV1", 4) == 0) {
        printf("=== MEV1 header ===\n");
        printf("magic=MEV1 ver=%d suite=%d status=%d total=%d pass=%d fail=%d hw_model=0x%02X hw_speed=0x%02X\n",
               w[4], w[5], w[6], w[7], w[8], w[9], w[10], w[11]);
        for (int i = 0; i < w[9] && i < 16; i++) {
            uint8_t *r = w + 0x10 + i * 14;
            uint16_t addr = r[2] | (r[3] << 8);
            uint32_t exp = r[4] | (r[5] << 8) | (r[6] << 16) | ((uint32_t)r[7] << 24);
            uint32_t act = r[8] | (r[9] << 8) | (r[10] << 16) | ((uint32_t)r[11] << 24);
            printf("record#%d: test_id=%d reason=0x%02X addr=$%04X exp=0x%08X act=0x%08X ly=%d div=0x%02X\n",
                   i, r[0], r[1], addr, exp, act, r[12], r[13]);
        }
        printf("snapshot: LCDC=%02X STAT=%02X LY=%02X LYC=%02X DIV=%02X TIMA=%02X TAC=%02X IF=%02X IE=%02X SC=%02X SB=%02X KEY1=%02X\n",
               w[0xF0], w[0xF1], w[0xF2], w[0xF3], w[0xF4], w[0xF5], w[0xF6], w[0xF7],
               w[0xF8], w[0xF9], w[0xFA], w[0xFB]);
        return 0;
    }
    printf("MEV1 magic NOT found in WRAM $C000\n");
    return 1;
}
