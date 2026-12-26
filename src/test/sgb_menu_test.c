/* sgb_menu_test.c — what the host's SGB menu asks the core.
 * Build:  cc -O2 -o sgb_menu_test sgb_menu_test.c
 * Run:    ./sgb_menu_test   (exit 0 = all pass)
 */
#include <stdio.h>
#include <stdint.h>
#include <string.h>
#include "../core/gb.c"
#include "probe_rom.h"

static int fails, checks;
#define CHECK(cond, name) do { checks++; if (!(cond)) { fails++; printf("FAIL: %s\n", name); } } while (0)

static const uint32_t menu[4] = {0x9BBC0F, 0x8BAC0F, 0x306230, 0x0F380F};

/* Sends one packet through JOYP, as a game does. */
static void packet(int cmd, const uint8_t *data, int n) {
    uint8_t p[16] = {(uint8_t)(cmd << 3 | 1)};
    memcpy(p + 1, data, (size_t)n);
    sgbJoypWrite(0x00); sgbJoypWrite(0x30);
    for (int i = 0; i < 128; i++) {
        sgbJoypWrite((p[i / 8] >> (i % 8)) & 1 ? 0x10 : 0x20);
        sgbJoypWrite(0x30);
    }
    sgbJoypWrite(0x20); sgbJoypWrite(0x30);
}
static void one(int cmd, uint8_t v) { packet(cmd, &v, 1); }

int main(void) {
    static uint8_t rom[0x8000];
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", 0);
    probe_make_min_rom(rom, "SGBMENUTST", 0, 0);
    CHECK(emu_load_rom(rom, sizeof rom), "load DMG");
    CHECK(!emu_sgb_active() && emu_sgb_hw() == 0, "DMG is no SGB");
    probe_make_min_rom(rom, "SGBMENUTST", 0, 3);
    CHECK(emu_load_rom(rom, sizeof rom), "load SGB");
    for (int i = 0; i < 5; i++) emu_run_frame();
    CHECK(emu_sgb_active() && emu_sgb_hw() == 1, "SGB by AUTO");

    /* PAL23 from the game, menu palette, PAL01 from the game: palettes
       2 and 3 must still be the game's. */
    uint8_t c[14];
    for (int i = 0; i < 14; i++) c[i] = (uint8_t)(i + 1);
    packet(1, c, 14);
    uint16_t before[4][4];
    memcpy(before, sgbPal, sizeof before);
    emu_set_sgb_palette(menu);
    emu_set_sgb_palette(menu); /* twice: the game's colors are kept */
    CHECK(emu_sgb_menu_palette() && memcmp(before, sgbPal, sizeof before), "menu palette on");
    emu_sgb_restore_game_palette();
    CHECK(!emu_sgb_menu_palette() && !memcmp(before, sgbPal, sizeof before), "game palette back");
    emu_set_sgb_palette(menu);
    packet(0, c, 14);
    CHECK(!emu_sgb_menu_palette() && !memcmp(&before[2][1], &sgbPal[2][1], 6) && !memcmp(&before[3][1], &sgbPal[3][1], 6), "game wins, colors not mixed");

    emu_set_sgb_palette(menu);
    memcpy(before, sgbGamePal, sizeof before);
    one(0x19, 1);
    CHECK(emu_sgb_pal_pri() && !emu_sgb_menu_palette() && !memcmp(before, sgbPal, sizeof before), "PAL_PRI on");
    emu_set_sgb_palette(menu);
    CHECK(!emu_sgb_menu_palette(), "menu palette refused");
    one(0x19, 0);
    emu_set_sgb_palette(menu);
    CHECK(emu_sgb_menu_palette(), "menu palette allowed again");

    one(0x0E, 3);
    CHECK(emu_sgb_icon_en() == 3, "ICON_EN");
    one(0x0E, 4);
    CHECK(emu_sgb_icon_en() == 4, "ICON_EN 4");
    one(0x0E, 0);
    CHECK(emu_sgb_icon_en() == 4, "no packets after ICON_EN 4");
    emu_reset();
    CHECK(emu_sgb_icon_en() == 0 && !emu_sgb_pal_pri() && !emu_sgb_menu_palette(), "reset");

    emu_set_option("hardware", 5);
    emu_reset();
    CHECK(emu_sgb_hw() == 2, "SGB2");
    printf("sgb_menu_test: %d checks, %d NG\n", checks, fails);
    return fails != 0;
}
