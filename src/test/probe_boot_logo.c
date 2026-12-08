/* Probe: 0.8.4 MusashiGB boot logo -- VRAM at handover (Claude's caution #1).
 * Verifies:
 *   1. During the built-in boot animation (bootMode 2, no BIOS), the VRAM
 *      logo tiles (tiles 1-24) are the MusashiGB logo, not the Nintendo logo.
 *   2. At the FF50 handover (bootMode 2 -> 0), the VRAM logo tiles, the (R)
 *      tile and the logo tilemap are restored to the Nintendo-logo state --
 *      exactly what bootLogoVram() (decoded from the cartridge header)
 *      produces. The game therefore sees the same VRAM as before 0.8.4.
 *   3. The boot completes (chime, handover) and the game starts.
 * Usage: ./probe_boot_logo <rom.gb>
 *   rom.gb defaults to ../../tests/tobu.gb.
 * Exit 0 = all checks PASS, 1 = any check FAIL.
 */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include "../core/gb.c"

static uint8_t *readFile(const char *path, size_t *outLen) {
    FILE *f = fopen(path, "rb");
    if (!f) return NULL;
    fseek(f, 0, SEEK_END);
    long n = ftell(f);
    fseek(f, 0, SEEK_SET);
    if (n <= 0) { fclose(f); return NULL; }
    uint8_t *buf = (uint8_t *)malloc((size_t)n);
    if (!buf) { fclose(f); return NULL; }
    if (fread(buf, 1, (size_t)n, f) != (size_t)n) { free(buf); fclose(f); return NULL; }
    fclose(f);
    *outLen = (size_t)n;
    return buf;
}

/* Expected Nintendo logo tiles, decoded from the ROM header the same way
   bootLogoVram() does it. Also the expected (R) tile and logo map. */
static void expectedNintendo(const uint8_t *rom, uint8_t *tiles, uint8_t *regTile, uint8_t *map) {
    uint16_t hl = 0x0010;
    for (int i = 0x104; i < 0x134; i++) {
        uint8_t c = rom[i];
        for (int half = 0; half < 2; half++) {
            uint8_t a = 0;
            for (int b = 0; b < 4; b++) {
                int bit = (c >> 7) & 1;
                c = (uint8_t)(c << 1);
                a = (uint8_t)((a << 2) | (bit << 1) | bit);
            }
            tiles[hl - 0x10] = a; tiles[hl + 2 - 0x10] = a;
            hl += 4;
        }
    }
    static const uint8_t reg[8] = {0x3C, 0x42, 0xB9, 0xA5, 0xB9, 0xA5, 0x42, 0x3C};
    for (int i = 0; i < 8; i++) regTile[i * 2] = reg[i];
    map[0] = 0x19; /* (R) tile at 0x1910 */
    for (int i = 0; i < 12; i++) { map[1 + i] = (uint8_t)(1 + i); map[13 + i] = (uint8_t)(13 + i); }
}

int main(int argc, char **argv) {
    const char *romPath = argc > 1 ? argv[1] : "../../tests/tobu.gb";
    size_t romLen = 0;
    uint8_t *romData = readFile(romPath, &romLen);
    if (!romData) { printf("FAIL: cannot read %s\n", romPath); return 1; }
    int fails = 0;

    emu_set_option("boot_anim", 1);
    emu_set_option("hardware", 0);
    if (emu_load_rom(romData, (uint32_t)romLen) != 1) {
        printf("FAIL: emu_load_rom\n"); return 1;
    }

    /* 1. During the animation (frame 100, mid-scroll), VRAM logo
       tiles must be the MusashiGB logo and must NOT be the Nintendo
       logo: the Pomeranian icon (tiles 1-144) for CGB, the text logo
       (tiles 1-24) for DMG. */
    for (int i = 0; i < 100; i++) emu_run_frame();
    if (g.bootMode != 2) { printf("FAIL: bootMode != 2 at frame 100 (got %d)\n", g.bootMode); fails++; }
    if (g.cgb) {
        if (memcmp(g.vram + 0x10, musashiIconTiles, sizeof musashiIconTiles) != 0) {
            printf("FAIL: VRAM tiles during animation are not the Pomeranian icon logo\n"); fails++;
        } else {
            printf("PASS: VRAM tiles during animation are the Pomeranian icon logo\n");
        }
    } else if (memcmp(g.vram + 0x10, musashiLogoTiles, sizeof musashiLogoTiles) != 0) {
        printf("FAIL: VRAM tiles during animation are not the MusashiGB logo\n"); fails++;
    } else {
        printf("PASS: VRAM tiles during animation are the MusashiGB logo\n");
    }
    /* The (R) tile map entry must be 0 during the animation (no (R)). */
    if (g.vram[0x1910] != 0x00) {
        printf("FAIL: (R) tile map entry is 0x%02X during animation (want 0x00)\n", g.vram[0x1910]); fails++;
    } else {
        printf("PASS: no (R) tile during the animation\n");
    }

    /* 2. Run to the handover (bootMode 2 -> 0). */
    int handoverFrame = -1;
    for (int fr = 100; fr < 600; fr++) {
        emu_run_frame();
        if (g.bootMode == 0) { handoverFrame = fr + 1; break; }
    }
    if (handoverFrame < 0) {
        printf("FAIL: boot never completed (bootMode stayed 2)\n"); return 1;
    }
    printf("PASS: boot completed, handover at frame %d\n", handoverFrame);

    /* 3. At handover, VRAM must be the Nintendo-logo state. */
    uint8_t expTiles[384], expReg[16], expMap[25];
    memset(expTiles, 0, sizeof expTiles);
    memset(expReg, 0, sizeof expReg);
    memset(expMap, 0, sizeof expMap);
    expectedNintendo(romData, expTiles, expReg, expMap);
    if (memcmp(g.vram + 0x10, expTiles, 384) != 0) {
        printf("FAIL: VRAM logo tiles at handover differ from the Nintendo logo\n"); fails++;
    } else {
        printf("PASS: VRAM logo tiles at handover are the Nintendo logo\n");
    }
    /* The CGB icon logo used tiles 1-144; 26-144 must be zero again
       (the (R) tile is tile 25, so it stays). */
    if (g.cgb) {
        int extra = 0;
        for (int i = 25 * 16; i < 144 * 16; i++) extra |= g.vram[0x10 + i];
        if (extra) {
            printf("FAIL: icon tiles 26-144 are not zero at handover\n"); fails++;
        } else {
            printf("PASS: icon tiles 26-144 are zero at handover\n");
        }
    }
    if (memcmp(g.vram + 0x190, expReg, 16) != 0) {
        printf("FAIL: (R) tile data at handover differs\n"); fails++;
    } else {
        printf("PASS: (R) tile data at handover matches\n");
    }
    /* Tilemap: 0x1910 (R), 0x1904-0x190F row 8, 0x1924-0x192F row 9. */
    if (g.vram[0x1910] != expMap[0]) {
        printf("FAIL: (R) map entry at handover is 0x%02X (want 0x%02X)\n", g.vram[0x1910], expMap[0]); fails++;
    } else if (memcmp(g.vram + 0x1904, expMap + 1, 12) != 0 ||
               memcmp(g.vram + 0x1924, expMap + 13, 12) != 0) {
        printf("FAIL: logo tilemap at handover differs\n"); fails++;
    } else {
        printf("PASS: logo tilemap at handover matches\n");
    }

    /* 4. The game starts (run a few more frames, PC past 0x0100). */
    for (int i = 0; i < 30; i++) emu_run_frame();
    if (g.pc < 0x0100) {
        printf("FAIL: PC is 0x%04X after boot (want >= 0x0100)\n", g.pc); fails++;
    } else {
        printf("PASS: game running after boot (PC=0x%04X)\n", g.pc);
    }

    printf(fails ? "RESULT: %d FAIL(s)\n" : "RESULT: ALL PASS\n", fails);
    return fails ? 1 : 0;
}
