/* Stage 4 SGB PAL_TRN / PAL_SET / ATTR_TRN / ATTR_SET probe: run
 * sgb_palset.gb three times with different button input and check the
 * GB window in the 256x224 framebuffer (GB coords are offset by
 * (48,40) in the full frame).
 * usage: probe_sgb_palset <rom> <hw> <frames>
 *   mode 0 (no input): PAL_SET (IDs 0,1,2,3) + ATTR_SET (ATF 1:
 *     left half pal 2, right half pal 3). Checks PAL_TRN + PAL_SET +
 *     ATTR_TRN + ATTR_SET and the shared color 0 (pal 0's $7FFF white).
 *   mode 1 (A held, buttons=$10): MASK_EN=2, then PAL_SET flag $40
 *     (unmask). Checks PAL_SET's mask-cancel bit; attribute map all 0.
 *   mode 2 (B held, buttons=$20): PAL_SET flag $80 (apply ATF 0).
 *     Checks PAL_SET's ATF-apply bit; attribute map all pal 1.
 * Exits 0 when all three modes pass, 1 otherwise. */
#include <stdio.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include "../core/gb.c"

static uint8_t buf[0x800000];
static size_t romlen;

/* points: GB (x,y) + expected RGB24. */
struct pt { int x, y; uint32_t exp; };

static int check_mode(int hw, int frames, uint32_t buttons,
                      const char *name, const struct pt *pts, int npts) {
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", hw);
    emu_load_rom(buf, (uint32_t)romlen);
    emu_set_input(buttons); /* emu_reset cleared g.keys; set after load */
    for (int fr = 0; fr < frames; fr++) emu_run_frame();
    int w = emu_width();
    const uint32_t *fb = emu_framebuffer();
    int bad = 0;
    printf("mode %s buttons=%02X sgb_dbg=%08X\n", name, buttons, emu_debug_sgb());
    for (int i = 0; i < npts; i++) {
        uint32_t got = fb[(pts[i].y + 40) * w + (pts[i].x + 48)] & 0xFFFFFF;
        int ok = got == pts[i].exp;
        if (!ok) bad = 1;
        printf("  GB(%3d,%3d) got=%06X exp=%06X %s\n",
               pts[i].x, pts[i].y, got, pts[i].exp, ok ? "OK" : "FAIL");
    }
    printf("  -> %s\n", bad ? "FAIL" : "OK");
    return bad;
}

int main(int argc, char **argv) {
    if (argc < 4) {
        printf("usage: probe_sgb_palset <rom> <hw> <frames>\n");
        return 1;
    }
    FILE *f = fopen(argv[1], "rb");
    if (!f) { printf("cannot open %s\n", argv[1]); return 1; }
    romlen = fread(buf, 1, sizeof buf, f);
    fclose(f);
    int hw = atoi(argv[2]);
    int frames = atoi(argv[3]);

    /* Mode 0: PAL_SET + ATTR_SET (ATF 1: left pal2, right pal3).
       Shared color 0 = pal0[0] = $7FFF white. */
    static const struct pt m0[] = {
        {8, 8, 0xFFFFFF}, {100, 8, 0xFFFFFF},
        {8, 40, 0xA5A5A5}, {100, 40, 0xFF0000},
        {8, 80, 0x525252}, {100, 80, 0xFF0000},
        {8, 120, 0x000000}, {100, 120, 0xFF0000},
    };
    /* Mode 1: unmask via PAL_SET flag $40; attr map all 0 (pal 0). */
    static const struct pt m1[] = {
        {8, 8, 0xFFFFFF}, {8, 40, 0xFF0000}, {8, 80, 0x00FF00},
        {8, 120, 0x0000FF}, {100, 40, 0xFF0000},
    };
    /* Mode 2: ATF 0 via PAL_SET flag $80; attr map all pal 1. */
    static const struct pt m2[] = {
        {8, 8, 0xFFFFFF}, {8, 40, 0x00FFFF}, {100, 40, 0x00FFFF},
        {8, 80, 0xFF00FF}, {8, 120, 0xFFFF00},
    };
    int bad = 0;
    bad |= check_mode(hw, frames, 0x00, "palset+attrset", m0, 8);
    bad |= check_mode(hw, frames, 0x10, "unmask", m1, 5);
    bad |= check_mode(hw, frames, 0x20, "palset-atf", m2, 5);
    printf(bad ? "RESULT: FAIL\n" : "RESULT: PASS\n");
    return bad;
}
