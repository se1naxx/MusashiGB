/* sgb_border_mode_test.c — fix25 (0.8.7.2) test for the SGB border mode.
 *
 * Builds minimal ROMs in memory (no ROM file needed) and checks:
 *   1. Default border mode is 0 (the game's border).
 *   2. In mode 0 with no game border, emu_sgb_border_empty() is 1 and
 *      the framebuffer border is black.
 *   3. In mode 1 (original border), emu_sgb_border_empty() is 0 and
 *      the framebuffer shows the original border: indigo background
 *      at the corner, cream kanji dots, gold divider line.
 *   4. A simulated game border is shown in mode 0 and hidden in
 *      mode 1 (switching works both ways); out-of-range modes are
 *      ignored.
 *   5. SGB2 hardware behaves exactly like SGB for the frame feature.
 *   6. In CGB mode the border mode has no visible effect (160x144).
 *
 * Build:  cc -O2 -o sgb_border_mode_test sgb_border_mode_test.c
 * Run:    ./sgb_border_mode_test   (exit 0 = all pass)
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
static void make_rom(uint8_t *rom, int sgb_flag, int cgb_flag) {
    memset(rom, 0, 0x8000);
    rom[0x100] = 0x00;               /* NOP */
    rom[0x101] = 0xC3; rom[0x102] = 0x50; rom[0x103] = 0x01; /* JP $0150 */
    memcpy(&rom[0x134], "SGBBORDTEST", 10);
    rom[0x143] = (uint8_t)cgb_flag;  /* CGB flag */
    rom[0x146] = (uint8_t)sgb_flag;  /* SGB flag */
    rom[0x147] = 0x00;               /* ROM only */
    rom[0x148] = 0x00;               /* 32 KiB */
    /* header checksum */
    int sum = 0;
    for (int i = 0x134; i <= 0x14C; i++) sum += rom[i];
    rom[0x14D] = (uint8_t)(0 - sum - 25);
    rom[0x150] = 0x18; rom[0x151] = 0xFE; /* JR $ (infinite loop) */
}

/* Expected RGB32 values of the original border palette (RGB555 -> RGB32). */
#define INDIGO  0x3142A5 /* palette color 0: 0x5106 */
#define CREAM   0xFFF7B5 /* palette color 1: 0x5BDF */
#define GOLD    0xE7A542 /* palette color 2: 0x229C */

int main(void) {
    static uint8_t rom[0x8000];

    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", 0); /* HW_AUTO */

    /* ---- SGB mode, default (game border) ---- */
    make_rom(rom, 0x03, 0x00);
    if (!emu_load_rom(rom, 0x8000)) { printf("FAIL: load SGB ROM\n"); return 1; }
    emu_set_time(1700000000);
    for (int i = 0; i < 5; i++) emu_run_frame();
    CHECK(emu_width() == 256, "SGB ROM width 256 (got %d)", emu_width());
    CHECK(emu_get_sgb_border_mode() == 0, "default border mode is 0 (game)");
    CHECK(emu_sgb_border_empty() == 1, "no game border: empty == 1");
    const uint32_t *fb = emu_framebuffer();
    CHECK((fb[0] & 0xFFFFFF) == 0x000000, "mode 0 corner is black (got $%06X)", fb[0] & 0xFFFFFF);

    /* ---- Original border ---- */
    emu_set_sgb_border_mode(1);
    CHECK(emu_get_sgb_border_mode() == 1, "mode set to 1 (original)");
    CHECK(emu_sgb_border_empty() == 0, "original border: empty == 0");
    fb = emu_framebuffer();
    CHECK((fb[0] & 0xFFFFFF) == INDIGO, "mode 1 corner is indigo (got $%06X)", fb[0] & 0xFFFFFF);
    /* Kanji dot: 武 row 0 has dots at kx=10,11 -> map (row 1, col 14),
       tile pixel (3,1) -> framebuffer (115,9). */
    CHECK((fb[9 * 256 + 115] & 0xFFFFFF) == CREAM, "kanji dot is cream (got $%06X)", fb[9 * 256 + 115] & 0xFFFFFF);
    /* Gold divider line: map row 4, tile 1 has gold at py=3. */
    CHECK((fb[35 * 256 + 100] & 0xFFFFFF) == GOLD, "divider line is gold (got $%06X)", fb[35 * 256 + 100] & 0xFFFFFF);
    /* Centre of the game window is untouched by the border. */
    CHECK((fb[(40 + 72) * 256 + (48 + 80)] & 0xFFFFFF) == 0xFFFFFF,
          "game window centre is white (got $%06X)", fb[(40 + 72) * 256 + (48 + 80)] & 0xFFFFFF);

    /* ---- Out-of-range modes are ignored ---- */
    emu_set_sgb_border_mode(2);
    CHECK(emu_get_sgb_border_mode() == 1, "mode 2 ignored (still 1)");
    emu_set_sgb_border_mode(-1);
    CHECK(emu_get_sgb_border_mode() == 1, "mode -1 ignored (still 1)");

    /* ---- Simulated game border: shown in mode 0, hidden in mode 1 ---- */
    emu_set_sgb_border_mode(0);
    sgbBorderPal[0][0] = 0x7FFF; /* game border palette 4, color 0 = white */
    CHECK(emu_sgb_border_empty() == 0, "simulated game border: empty == 0");
    fb = emu_framebuffer();
    CHECK((fb[0] & 0xFFFFFF) == 0xFFFFFF, "mode 0 shows game border (white corner, got $%06X)", fb[0] & 0xFFFFFF);
    emu_set_sgb_border_mode(1);
    fb = emu_framebuffer();
    CHECK((fb[0] & 0xFFFFFF) == INDIGO, "mode 1 hides game border (indigo corner, got $%06X)", fb[0] & 0xFFFFFF);
    emu_set_sgb_border_mode(0);
    fb = emu_framebuffer();
    CHECK((fb[0] & 0xFFFFFF) == 0xFFFFFF, "back to mode 0: game border again (got $%06X)", fb[0] & 0xFFFFFF);

    /* ---- SGB2 hardware: same frame behaviour as SGB ---- */
    emu_set_option("hardware", 5); /* HW_SGB2 */
    if (!emu_load_rom(rom, 0x8000)) { printf("FAIL: reload SGB ROM (SGB2)\n"); return 1; }
    for (int i = 0; i < 5; i++) emu_run_frame();
    CHECK(emu_width() == 256, "SGB2 width 256 (got %d)", emu_width());
    /* The border mode survives a ROM reload (it is a user setting). */
    CHECK(emu_get_sgb_border_mode() == 0, "mode survives reload (0)");
    CHECK(emu_sgb_border_empty() == 1, "SGB2: no game border: empty == 1");
    emu_set_sgb_border_mode(1);
    CHECK(emu_sgb_border_empty() == 0, "SGB2: original border: empty == 0");
    fb = emu_framebuffer();
    CHECK((fb[0] & 0xFFFFFF) == INDIGO, "SGB2 mode 1 corner is indigo (got $%06X)", fb[0] & 0xFFFFFF);
    CHECK((fb[9 * 256 + 115] & 0xFFFFFF) == CREAM, "SGB2 kanji dot is cream (got $%06X)", fb[9 * 256 + 115] & 0xFFFFFF);
    emu_set_sgb_border_mode(0);
    emu_set_option("hardware", 0); /* back to HW_AUTO */

    /* ---- CGB mode: the border mode has no visible effect ---- */
    make_rom(rom, 0x00, 0xC0); /* CGB-only */
    if (!emu_load_rom(rom, 0x8000)) { printf("FAIL: load CGB ROM\n"); return 1; }
    for (int i = 0; i < 5; i++) emu_run_frame();
    CHECK(emu_width() == 160, "CGB ROM width 160 (got %d)", emu_width());
    emu_set_sgb_border_mode(1);
    CHECK(emu_get_sgb_border_mode() == 1, "mode stored in CGB mode too (1)");
    fb = emu_framebuffer();
    /* CGB white is 0xF0F0F0 with the default color correction. */
    CHECK((fb[72 * 160 + 80] & 0xFFFFFF) == 0xF0F0F0, "CGB display unaffected by border mode (got $%06X)", fb[72 * 160 + 80] & 0xFFFFFF);

    if (fails) { printf("%d FAILURES\n", fails); return 1; }
    printf("sgb_border_mode_test: ALL PASS\n");
    return 0;
}
