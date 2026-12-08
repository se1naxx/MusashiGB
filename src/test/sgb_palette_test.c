/* sgb_palette_test.c — fix24 (0.8.7.1) test for emu_set_sgb_palette.
 *
 * Builds a minimal ROM in memory (no ROM file needed) and checks:
 *   1. SGB-flagged ROM runs in SGB mode (width 256).
 *   2. emu_set_sgb_palette applies the menu palette to all four SGB
 *      palettes, and the framebuffer follows it.
 *   3. emu_set_palette (DMG) alone does NOT change the SGB display.
 *   4. A game SGB palette command (PAL01) overwrites the menu palette
 *      (the game wins); re-picking from the menu re-applies it.
 *   5. DMG ROM (no SGB flag): emu_set_sgb_palette is a no-op, and
 *      emu_set_palette changes the display as before.
 *
 * Build:  cc -O2 -o sgb_palette_test sgb_palette_test.c
 * Run:    ./sgb_palette_test   (exit 0 = all pass)
 */
#include <stdio.h>
#include <stdint.h>
#include <string.h>
#include "../core/gb.c"

static int fails;

#define CHECK(cond, ...) do { \
    if (!(cond)) { fails++; printf("FAIL: " __VA_ARGS__); printf("\n"); } \
    else { printf("ok: " __VA_ARGS__); printf("\n"); } \
} while (0)

/* Minimal 32 KiB ROM: entry NOP + JP $0150, header, then JR $ loop. */
static void make_rom(uint8_t *rom, int sgb_flag) {
    memset(rom, 0, 0x8000);
    rom[0x100] = 0x00;               /* NOP */
    rom[0x101] = 0xC3; rom[0x102] = 0x50; rom[0x103] = 0x01; /* JP $0150 */
    memcpy(&rom[0x134], "SGBPALTEST", 10);
    rom[0x143] = 0x00;               /* DMG-only */
    rom[0x146] = (uint8_t)sgb_flag;  /* SGB flag */
    rom[0x147] = 0x00;               /* ROM only */
    rom[0x148] = 0x00;               /* 32 KiB */
    /* header checksum */
    int sum = 0;
    for (int i = 0x134; i <= 0x14C; i++) sum += rom[i];
    rom[0x14D] = (uint8_t)(0 - sum - 25);
    rom[0x150] = 0x18; rom[0x151] = 0xFE; /* JR $ (infinite loop) */
}

static uint16_t to555(uint32_t rgb) {
    uint32_t r = (rgb >> 16) & 0xFF, g = (rgb >> 8) & 0xFF, b = rgb & 0xFF;
    return (uint16_t)((r >> 3) | ((g >> 3) << 5) | ((b >> 3) << 10));
}

/* The 5 menu palettes use these colours; オリジナル (index 1). */
static const uint32_t original[4] = {0x9BBC0F, 0x8BAC0F, 0x306230, 0x0F380F};

int main(void) {
    static uint8_t rom[0x8000];

    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", 0); /* HW_AUTO */

    /* ---- SGB mode ---- */
    make_rom(rom, 0x03);
    if (!emu_load_rom(rom, 0x8000)) { printf("FAIL: load SGB ROM\n"); return 1; }
    emu_set_time(1700000000);
    for (int i = 0; i < 5; i++) emu_run_frame();
    CHECK(emu_width() == 256, "SGB ROM width 256 (got %d)", emu_width());

    /* Centre of the GB screen inside the 256x224 SGB frame. */
    const uint32_t *fb = emu_framebuffer();
    uint32_t px = fb[(40 + 72) * 256 + (48 + 80)];
    CHECK(px == 0xFFFFFF, "SGB default shade 0 is white (got $%06X)", px);

    /* emu_set_palette (DMG) must NOT change the SGB display. */
    emu_set_palette(original);
    for (int i = 0; i < 2; i++) emu_run_frame();
    fb = emu_framebuffer();
    px = fb[(40 + 72) * 256 + (48 + 80)];
    CHECK(px == 0xFFFFFF, "emu_set_palette alone leaves SGB white (got $%06X)", px);
    CHECK(sgbPal[0][0] == 0x7FFF, "sgbPal untouched by emu_set_palette ($%04X)", sgbPal[0][0]);

    /* Menu palette applies to all four SGB palettes. */
    emu_set_sgb_palette(original);
    for (int i = 0; i < 2; i++) emu_run_frame();
    int allok = 1;
    for (int pl = 0; pl < 4; pl++)
        for (int i = 0; i < 4; i++)
            if (sgbPal[pl][i] != to555(original[i])) allok = 0;
    CHECK(allok, "emu_set_sgb_palette fills all 4 SGB palettes");
    fb = emu_framebuffer();
    px = fb[(40 + 72) * 256 + (48 + 80)];
    CHECK(px == 0x9CBD08, "SGB framebuffer follows menu palette (got $%06X)", px);

    /* Game PAL01 command overwrites the menu palette (game wins). */
    memset(sgbPkt, 0, sizeof sgbPkt);
    sgbPkt[0] = 0x00; /* PAL01, 1 packet */
    /* palA[0..3] = black, white, white, white; palB[1..3] = white */
    uint16_t game_cols[7] = {0x0000, 0x7FFF, 0x7FFF, 0x7FFF, 0x7FFF, 0x7FFF, 0x7FFF};
    for (int i = 0; i < 7; i++) {
        sgbPkt[1 + i * 2] = (uint8_t)(game_cols[i] & 0xFF);
        sgbPkt[2 + i * 2] = (uint8_t)(game_cols[i] >> 8);
    }
    sgbPalCmd(0, 1);
    CHECK(sgbPal[0][0] == 0x0000, "game PAL01 overwrites menu palette ($%04X)", sgbPal[0][0]);
    /* Re-picking from the menu re-applies it. */
    emu_set_sgb_palette(original);
    CHECK(sgbPal[0][0] == to555(original[0]), "menu re-pick restores palette ($%04X)", sgbPal[0][0]);

    /* ---- DMG mode ---- */
    make_rom(rom, 0x00);
    if (!emu_load_rom(rom, 0x8000)) { printf("FAIL: load DMG ROM\n"); return 1; }
    emu_set_time(1700000000);
    for (int i = 0; i < 5; i++) emu_run_frame();
    CHECK(emu_width() == 160, "DMG ROM width 160 (got %d)", emu_width());
    emu_set_sgb_palette(original);
    CHECK(sgbPal[0][0] == 0x7FFF, "emu_set_sgb_palette is a no-op in DMG mode ($%04X)", sgbPal[0][0]);
    emu_set_palette(original);
    for (int i = 0; i < 2; i++) emu_run_frame();
    fb = emu_framebuffer();
    px = fb[72 * 160 + 80];
    CHECK(px == 0x9BBC0F, "DMG display follows emu_set_palette (got $%06X)", px);

    if (fails) { printf("%d FAILURES\n", fails); return 1; }
    printf("sgb_palette_test: ALL PASS\n");
    return 0;
}
