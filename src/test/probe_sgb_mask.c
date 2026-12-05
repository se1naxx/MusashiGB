/* Stage 3 SGB MASK_EN probe: run sgb_mask.gb three times with different
 * button input and check the GB window in the 256x224 framebuffer.
 * usage: probe_sgb_mask <rom> <hw> <frames>
 *   mode 0 (no input): MASK_EN=1 freeze, GB screen changed afterwards.
 *     GB window must still show the frozen frame:
 *     GB (8,8) = shade 0 -> white, GB (100,40) = shade 1 -> red.
 *   mode 1 (A held, buttons=$10): MASK_EN=2, GB window must be black.
 *   mode 2 (B held, buttons=$20): MASK_EN=3, GB window must be the
 *     shared color 0 (white). The border pixel stays black in all modes
 *     (no border was sent).
 * Exits 0 when all three modes pass, 1 otherwise. */
#include <stdio.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include "../core/gb.c"

static uint8_t buf[0x800000];
static size_t romlen;

/* Run one mode and compare the GB window + border against expectations. */
static int check_mode(int hw, int frames, uint32_t buttons,
                      uint32_t expA, uint32_t expB, uint32_t expBorder) {
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", hw);
    emu_load_rom(buf, (uint32_t)romlen);
    emu_set_input(buttons); /* emu_reset cleared g.keys; set after load */
    for (int fr = 0; fr < frames; fr++) emu_run_frame();
    int w = emu_width();
    const uint32_t *fb = emu_framebuffer();
    uint32_t a = fb[48 * w + 56] & 0xFFFFFF;   /* GB (8,8) */
    uint32_t b = fb[80 * w + 148] & 0xFFFFFF;  /* GB (100,40) */
    uint32_t border = fb[4 * w + 4] & 0xFFFFFF;
    int ok = (a == expA && b == expB && border == expBorder);
    printf("mode buttons=%02X mask=%d GB(8,8)=%06X exp=%06X GB(100,40)=%06X exp=%06X border=%06X exp=%06X %s\n",
        buttons, sgbMask, a, expA, b, expB, border, expBorder, ok ? "OK" : "FAIL");
    return ok ? 0 : 1;
}

int main(int argc, char **argv) {
    if (argc < 4) {
        printf("usage: probe_sgb_mask <rom> <hw> <frames>\n");
        return 1;
    }
    FILE *f = fopen(argv[1], "rb");
    if (!f) { printf("cannot open %s\n", argv[1]); return 1; }
    romlen = fread(buf, 1, sizeof buf, f);
    fclose(f);
    int hw = atoi(argv[2]);
    int frames = atoi(argv[3]);
    int bad = 0;
    bad |= check_mode(hw, frames, 0x00, 0xFFFFFF, 0xFF0000, 0x000000); /* freeze */
    bad |= check_mode(hw, frames, 0x10, 0x000000, 0x000000, 0x000000); /* blank black */
    bad |= check_mode(hw, frames, 0x20, 0xFFFFFF, 0xFFFFFF, 0x000000); /* blank color 0 */
    printf(bad ? "RESULT: FAIL\n" : "RESULT: PASS\n");
    return bad;
}
