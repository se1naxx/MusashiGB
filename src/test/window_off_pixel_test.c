/* window_off_pixel_test.c — the blank pixel a DMG inserts on a WX match
 * while the window is switched off (LCDC bit 5 = 0).
 *
 * It appears only on lines after the window has been drawn in the same
 * frame. LY==WY alone is not enough: with WX=7, WY=0 and the window
 * never switched on, the background must start at column 0 (Pokemon
 * Yellow's GAME FREAK scene; a real DMG shows no line there).
 *
 * Synthetic ROM, no external files. Build and run in src/test:
 *   cc -O2 -o window_off_pixel_test window_off_pixel_test.c && ./window_off_pixel_test
 */
#include <stdio.h>
#include <string.h>
#include <stdint.h>
#include "../core/gb.c"
#include "probe_rom.h"

static uint8_t trom[0x8000];
static int fails;

static void check(const char *name, int ok) {
    printf("%s %s\n", ok ? "PASS" : "FAIL", name);
    if (!ok) fails++;
}

/* Black background everywhere, WX=7, WY=0. window_first: the window is
 * on for lines 0-7 of every frame and off from line 8. */
static void run(int hw, int window_first) {
    static const uint8_t setup[] = {
        0xF3,                               /* di */
        0xF0, 0x44, 0xFE, 0x90, 0x20, 0xFA, /* wait for LY=144 */
        0xAF, 0xE0, 0x40,                   /* LCDC=0 */
        0x21, 0x10, 0x80, 0x06, 0x10, 0x3E, 0xFF, 0x22, 0x05, 0x20, 0xFC, /* tile 1 = colour 3 */
        0x21, 0x00, 0x98, 0x01, 0x00, 0x04, /* hl=$9800, bc=$0400 */
        0x3E, 0x01, 0x22, 0x0B, 0x78, 0xB1, 0x20, 0xF8, /* map = tile 1 */
        0x3E, 0xE4, 0xE0, 0x47,             /* BGP */
        0xAF, 0xE0, 0x42, 0xE0, 0x43, 0xE0, 0x4A, /* SCY=SCX=WY=0 */
        0x3E, 0x07, 0xE0, 0x4B,             /* WX=7 */
        0x3E, 0x91, 0xE0, 0x40              /* LCD on, window off */
    };
    static const uint8_t idle[] = { 0x18, 0xFE };
    static const uint8_t toggle[] = {
        0xF0, 0x44, 0xFE, 0x90, 0x20, 0xFA, /* LY=144 */
        0x3E, 0xB1, 0xE0, 0x40,             /* window on */
        0xF0, 0x44, 0xFE, 0x08, 0x20, 0xFA, /* LY=8 */
        0x3E, 0x91, 0xE0, 0x40,             /* window off */
        0x18, 0xEA
    };
    probe_make_min_rom(trom, "WINOFFPIX", 0, 0);
    memcpy(trom + 0x150, setup, sizeof setup);
    if (window_first) memcpy(trom + 0x150 + sizeof setup, toggle, sizeof toggle);
    else memcpy(trom + 0x150 + sizeof setup, idle, sizeof idle);
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", hw);
    emu_load_rom(trom, sizeof trom);
    for (int i = 0; i < 60; i++) emu_run_frame();
}

static int same(int x0, int x1, int y) {
    const uint32_t *p = emu_framebuffer();
    return p[y * 160 + x0] == p[y * 160 + x1];
}

int main(void) {
    int ok = 1;
    run(HW_DMG, 0);
    for (int y = 0; y < 144; y++) ok &= same(0, 1, y) && same(1, 80, y);
    check("DMG: window never on -> no blank pixel at column 0", ok);
    run(HW_DMG, 1);
    ok = 1;
    for (int y = 16; y < 144; y++) ok &= !same(0, 1, y) && same(1, 80, y);
    check("DMG: window drawn, then off -> one blank pixel at column 0", ok);
    printf("%s\n", fails ? "FAILED" : "ALL PASS");
    return fails != 0;
}
