/* cgb_boot_logo_test.c — fix25 (0.8.7.2) test for the CGB boot logo,
 * extended by fix26 for the SGB/SGB2 logo colour split.
 *
 * Builds minimal ROMs in memory (no ROM file needed) and checks:
 *   1. The boot animation runs for every cartridge type, including
 *      CGB-only ($0143=0xC0), which used to skip it and jump straight
 *      to $0100 with no logo.
 *   2. During the animation the VRAM logo tiles are the MusashiGB
 *      logo (not the Nintendo logo).
 *   3. CGB mode shows the Pomeranian icon in full colour
 *      (musashiIconTilesColor, palette $7FFF $6BBC $46B7 $256B).
 *   4. SGB/SGB2 mode shows the same icon faded
 *      (musashiIconTiles, palette $7FFF $6FBD $52D7 $35CE in sgbPal);
 *      DMG mode shows the "MusashiGB" text logo.
 *   5. At the FF50 handover the Nintendo logo tiles are restored, the
 *      icon tiles (26-144) are zero, the SGB palettes are back to the
 *      defaults, the post-boot registers match the hardware (A=$11
 *      for CGB, A=$01 for DMG/SGB, A=$FF for SGB2), and the game starts.
 *   6. DMG behaviour is unchanged.
 *
 * Build:  cc -O2 -o cgb_boot_logo_test cgb_boot_logo_test.c
 * Run:    ./cgb_boot_logo_test   (exit 0 = all pass)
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

/* Logo kinds: 0 = "MusashiGB" text (DMG), 1 = full-colour icon (CGB),
   2 = faded icon (SGB/SGB2). */
enum { LOGO_TEXT = 0, LOGO_COLOR = 1, LOGO_FADED = 2 };

/* Minimal 32 KiB ROM: entry NOP + JP $0150, header, then JR $ loop. */
static void make_rom(uint8_t *rom, int cgb_flag, int sgb_flag) {
    memset(rom, 0, 0x8000);
    rom[0x100] = 0x00;               /* NOP */
    rom[0x101] = 0xC3; rom[0x102] = 0x50; rom[0x103] = 0x01; /* JP $0150 */
    memcpy(&rom[0x134], "CGBLOGOTEST", 10);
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

/* Run the boot animation to the handover. Returns the handover frame,
   or -1 if the boot never completes. */
static int run_to_handover(void) {
    for (int fr = 0; fr < 600; fr++) {
        emu_run_frame();
        if (g.bootMode == 0) return fr + 1;
    }
    return -1;
}

static void check_boot(const char *name, int hw, int cgb_flag, int sgb_flag,
                       int want_a, int logo) {
    static uint8_t rom[0x8000];
    emu_set_option("hardware", hw);
    make_rom(rom, cgb_flag, sgb_flag);
    if (!emu_load_rom(rom, 0x8000)) { fails++; printf("FAIL: %s: load ROM\n", name); return; }
    emu_set_time(1700000000);

    /* The animation runs (bootMode 2) right after load. */
    CHECK(g.bootMode == 2, "%s: boot animation runs (bootMode 2, got %d)", name, g.bootMode);
    /* VRAM logo tiles during the animation. */
    if (logo == LOGO_COLOR) {
        CHECK(memcmp(g.vram + 0x10, musashiIconTilesColor, sizeof musashiIconTilesColor) == 0,
              "%s: VRAM tiles are the full-colour Pomeranian icon", name);
        uint16_t c0 = (uint16_t)(g.bgpal[0] | (g.bgpal[1] << 8));
        uint16_t c1 = (uint16_t)(g.bgpal[2] | (g.bgpal[3] << 8));
        uint16_t c2 = (uint16_t)(g.bgpal[4] | (g.bgpal[5] << 8));
        uint16_t c3 = (uint16_t)(g.bgpal[6] | (g.bgpal[7] << 8));
        CHECK(c0 == 0x7FFF && c1 == 0x6BBC && c2 == 0x46B7 && c3 == 0x256B,
              "%s: full-colour icon palette ($%04X $%04X $%04X $%04X)", name, c0, c1, c2, c3);
    } else if (logo == LOGO_FADED) {
        CHECK(memcmp(g.vram + 0x10, musashiIconTiles, sizeof musashiIconTiles) == 0,
              "%s: VRAM tiles are the faded Pomeranian icon", name);
        /* SGB renders through sgbPal, not bgpal: all four palettes
           carry the faded icon colours during the animation. */
        int bad = 0;
        for (int p = 0; p < 4; p++)
            bad |= (sgbPal[p][0] != 0x7FFF || sgbPal[p][1] != 0x6FBD ||
                    sgbPal[p][2] != 0x52D7 || sgbPal[p][3] != 0x35CE);
        CHECK(!bad, "%s: faded icon palette in sgbPal (pal0 $%04X $%04X $%04X $%04X)",
              name, sgbPal[0][0], sgbPal[0][1], sgbPal[0][2], sgbPal[0][3]);
    } else {
        CHECK(memcmp(g.vram + 0x10, musashiLogoTiles, sizeof musashiLogoTiles) == 0,
              "%s: VRAM tiles are the MusashiGB logo", name);
    }

    /* The boot stub sets BGP=$FC, except in SGB/SGB2 mode where the
       stub byte reads as $E4 (fix26) so the 4-shade icon logo renders
       in all four colours instead of collapsing to white + dark grey. */
    emu_run_frame(); emu_run_frame();
    CHECK(g.bgp == (logo == LOGO_FADED ? 0xE4 : 0xFC),
          "%s: BGP is $%02X during the animation", name, g.bgp);

    /* Run to the handover. */
    int hf = run_to_handover();
    CHECK(hf > 0, "%s: boot completes (handover at frame %d)", name, hf);
    if (hf <= 0) return;
    /* At handover the Nintendo logo tiles are restored and the icon
       tiles (26-144) are zero again, as the real boot ROM leaves them
       (the (R) tile is tile 25, so it stays). */
    if (logo != LOGO_TEXT) {
        int extra = 0;
        for (int i = 25 * 16; i < 144 * 16; i++) extra |= g.vram[0x10 + i];
        CHECK(extra == 0, "%s: icon tiles 26-144 are zero at handover", name);
    }
    if (logo == LOGO_FADED) {
        /* SGB palettes are back to the defaults at handover. */
        int bad = 0;
        for (int p = 0; p < 4; p++)
            bad |= (sgbPal[p][0] != 0x7FFF || sgbPal[p][1] != 0x5294 ||
                    sgbPal[p][2] != 0x294A || sgbPal[p][3] != 0x0000);
        CHECK(!bad, "%s: sgbPal back to defaults at handover", name);
    }
    CHECK(g.a == want_a, "%s: post-boot A is $%02X (got $%02X)", name, want_a, g.a);
    CHECK(g.pc >= 0x0100, "%s: game running after boot (PC=$%04X)", name, g.pc);
}

int main(void) {
    emu_set_option("boot_anim", 1);

    /* HW_AUTO (0) */
    check_boot("CGB-only ($0143=0xC0)", 0, 0xC0, 0x00, 0x11, LOGO_COLOR);
    check_boot("CGB-compatible ($0143=0x80)", 0, 0x80, 0x00, 0x11, LOGO_COLOR);
    check_boot("DMG-only ($0143=0x00)", 0, 0x00, 0x00, 0x01, LOGO_TEXT);
    /* SGB-flagged DMG game in AUTO runs in SGB mode: faded icon. */
    check_boot("SGB game in AUTO", 0, 0x00, 0x03, 0x01, LOGO_FADED);
    /* Explicit SGB (4) and SGB2 (5): faded icon, A=$01 / $FF. */
    check_boot("SGB (hw=4)", 4, 0x00, 0x03, 0x01, LOGO_FADED);
    check_boot("SGB2 (hw=5)", 5, 0x00, 0x03, 0xFF, LOGO_FADED);
    /* Explicit DMG (1) with an SGB-flagged ROM: text logo, no SGB. */
    check_boot("SGB game forced DMG", 1, 0x00, 0x03, 0x01, LOGO_TEXT);

    /* boot_anim=0 still skips the animation for every type. */
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", 0);
    static uint8_t rom[0x8000];
    make_rom(rom, 0xC0, 0x00);
    if (!emu_load_rom(rom, 0x8000)) { printf("FAIL: load CGB ROM (boot_anim=0)\n"); return 1; }
    CHECK(g.bootMode == 0, "boot_anim=0: CGB-only skips the animation (bootMode %d)", g.bootMode);
    CHECK(g.pc == 0x0100, "boot_anim=0: PC is $0100 right after load ($%04X)", g.pc);

    if (fails) { printf("%d FAILURES\n", fails); return 1; }
    printf("cgb_boot_logo_test: ALL PASS\n");
    return 0;
}
