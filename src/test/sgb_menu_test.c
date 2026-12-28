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

    /* A state from before the SGB part is the GB struct alone. What the
       running game left in the menu's marks must not outlive the load. */
    static uint8_t state[1 << 20];
    CHECK(emu_state_size() <= sizeof state && emu_state_save(state, sizeof state), "state save");
    emu_set_sgb_palette(menu);
    one(0x19, 1);
    emu_set_sgb_palette(menu);
    one(0x0E, 7);
    CHECK(emu_sgb_icon_en() == 7 && emu_sgb_pal_pri(), "marks of the running game");
    CHECK(emu_state_load(state, sizeof(GB)), "old state loads");
    CHECK(emu_sgb_icon_en() == 0 && !emu_sgb_pal_pri(), "old state: ICON_EN and PAL_PRI gone");
    CHECK(emu_debug_sgb() == 0xFF, "old state: no last command");
    one(0x0E, 1);
    CHECK(emu_sgb_icon_en() == 1, "old state: packets are heard again");
    one(0x0E, 0);
    emu_set_sgb_palette(menu);
    CHECK(emu_sgb_menu_palette() && emu_state_load(state, sizeof(GB)), "old state under a menu palette");
    memcpy(before, sgbPal, sizeof before);
    CHECK(!emu_sgb_menu_palette(), "old state: menu palette mark gone");
    packet(0, c, 14);
    CHECK(!memcmp(&before[2][1], &sgbPal[2][1], 6), "old state: no colors of the game before");

    emu_set_option("hardware", 5);
    emu_reset();
    CHECK(emu_sgb_hw() == 2, "SGB2");
    /* The logo ends: a menu palette stays, and the game's colors behind it
       are the default ones, not the logo's. Without the logo (as 2P in link
       play) the result is the same. */
    uint16_t def[4][4], want[4][4];
    for (int p = 0; p < 4; p++) {
        memcpy(def[p], sgbDefaultPal, sizeof def[p]);
        for (int i = 0; i < 4; i++) want[p][i] = rgb555(menu[i]);
    }
    for (int hw = 4; hw <= 5; hw++) for (int logo = 0; logo < 2; logo++) for (int late = 0; late < 2; late++) {
        emu_set_option("hardware", hw);
        emu_set_option("boot_anim", logo);
        emu_reset();
        CHECK((g.bootMode == 2) == logo, "logo as asked");
        if (late) for (int i = 0; i < 30; i++) emu_run_frame();
        emu_set_sgb_palette(menu);
        int n = 0;
        while (g.bootMode && n++ < 1000) emu_run_frame();
        CHECK(!g.bootMode, "logo ended");
        for (int i = 0; i < 3; i++) emu_run_frame();
        CHECK(emu_sgb_menu_palette() && !memcmp(sgbPal, want, sizeof want), "menu palette stays after the logo");
        packet(0, c, 14); /* PAL01: 2 and 3 are not touched */
        CHECK(!emu_sgb_menu_palette() && !memcmp(&sgbPal[2][1], &def[2][1], 6) && !memcmp(&sgbPal[3][1], &def[3][1], 6), "game wins, no logo colors");
        emu_reset();
        emu_set_sgb_palette(menu);
        for (n = 0; g.bootMode && n < 1000; n++) emu_run_frame();
        emu_sgb_restore_game_palette();
        CHECK(!emu_sgb_menu_palette() && !memcmp(sgbPal, def, sizeof def), "game palette is the default one");
        emu_reset();
        for (n = 0; g.bootMode && n < 1000; n++) emu_run_frame();
        CHECK(!emu_sgb_menu_palette() && !memcmp(sgbPal, def, sizeof def), "nothing picked: default palette");
    }
    printf("sgb_menu_test: %d checks, %d NG\n", checks, fails);
    return fails != 0;
}
