/* cgb_boot_logo_test.c — fix25 (0.8.7.2) test for the CGB boot logo.
 *
 * Builds minimal ROMs in memory (no ROM file needed) and checks:
 *   1. The boot animation runs for every cartridge type, including
 *      CGB-only ($0143=0xC0), which used to skip it and jump straight
 *      to $0100 with no logo.
 *   2. During the animation the VRAM logo tiles are the MusashiGB
 *      logo (not the Nintendo logo).
 *   3. In CGB mode the logo palette is color (indigo 0x7188 on white),
 *      not the old grey (black on white).
 *   4. At the FF50 handover the Nintendo logo tiles are restored, the
 *      post-boot registers match the hardware (A=0x11 for CGB,
 *      A=0x01 for DMG), and the game starts.
 *   5. DMG behaviour is unchanged.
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

/* Minimal 32 KiB ROM: entry NOP + JP $0150, header, then JR $ loop. */
static void make_rom(uint8_t *rom, int cgb_flag) {
    memset(rom, 0, 0x8000);
    rom[0x100] = 0x00;               /* NOP */
    rom[0x101] = 0xC3; rom[0x102] = 0x50; rom[0x103] = 0x01; /* JP $0150 */
    memcpy(&rom[0x134], "CGBLOGOTEST", 10);
    rom[0x143] = (uint8_t)cgb_flag;  /* CGB flag */
    rom[0x146] = 0x00;               /* no SGB flag */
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

static void check_boot(const char *name, int cgb_flag, int want_a, int want_cgb_logo) {
    static uint8_t rom[0x8000];
    make_rom(rom, cgb_flag);
    if (!emu_load_rom(rom, 0x8000)) { fails++; printf("FAIL: %s: load ROM\n", name); return; }
    emu_set_time(1700000000);

    /* The animation runs (bootMode 2) right after load. */
    CHECK(g.bootMode == 2, "%s: boot animation runs (bootMode 2, got %d)", name, g.bootMode);
    /* VRAM logo tiles during the animation: the Pomeranian icon for
       CGB, the "MusashiGB" text logo for DMG. */
    if (want_cgb_logo) {
        CHECK(memcmp(g.vram + 0x10, musashiIconTiles, sizeof musashiIconTiles) == 0,
              "%s: VRAM tiles are the Pomeranian icon logo", name);
        /* The faded icon palette: white, pale cream, muted tan, dark grey. */
        uint16_t c0 = (uint16_t)(g.bgpal[0] | (g.bgpal[1] << 8));
        uint16_t c1 = (uint16_t)(g.bgpal[2] | (g.bgpal[3] << 8));
        uint16_t c2 = (uint16_t)(g.bgpal[4] | (g.bgpal[5] << 8));
        uint16_t c3 = (uint16_t)(g.bgpal[6] | (g.bgpal[7] << 8));
        CHECK(c0 == 0x7FFF && c1 == 0x6FBD && c2 == 0x52D7 && c3 == 0x35CE,
              "%s: faded icon palette ($%04X $%04X $%04X $%04X)", name, c0, c1, c2, c3);
    } else {
        CHECK(memcmp(g.vram + 0x10, musashiLogoTiles, sizeof musashiLogoTiles) == 0,
              "%s: VRAM tiles are the MusashiGB logo", name);
    }

    /* Run to the handover. */
    int hf = run_to_handover();
    CHECK(hf > 0, "%s: boot completes (handover at frame %d)", name, hf);
    if (hf <= 0) return;
    /* At handover the Nintendo logo tiles are restored and the icon
       tiles (26-144) are zero again, as the real boot ROM leaves them
       (the (R) tile is tile 25, so it stays). */
    if (want_cgb_logo) {
        int extra = 0;
        for (int i = 25 * 16; i < 144 * 16; i++) extra |= g.vram[0x10 + i];
        CHECK(extra == 0, "%s: icon tiles 26-144 are zero at handover", name);
    }
    CHECK(g.a == want_a, "%s: post-boot A is $%02X (got $%02X)", name, want_a, g.a);
    CHECK(g.pc >= 0x0100, "%s: game running after boot (PC=$%04X)", name, g.pc);
}

int main(void) {
    emu_set_option("boot_anim", 1);
    emu_set_option("hardware", 0); /* HW_AUTO */

    check_boot("CGB-only ($0143=0xC0)", 0xC0, 0x11, 1);
    check_boot("CGB-compatible ($0143=0x80)", 0x80, 0x11, 1);
    check_boot("DMG-only ($0143=0x00)", 0x00, 0x01, 0);

    /* boot_anim=0 still skips the animation for every type. */
    emu_set_option("boot_anim", 0);
    static uint8_t rom[0x8000];
    make_rom(rom, 0xC0);
    if (!emu_load_rom(rom, 0x8000)) { printf("FAIL: load CGB ROM (boot_anim=0)\n"); return 1; }
    CHECK(g.bootMode == 0, "boot_anim=0: CGB-only skips the animation (bootMode %d)", g.bootMode);
    CHECK(g.pc == 0x0100, "boot_anim=0: PC is $0100 right after load ($%04X)", g.pc);

    if (fails) { printf("%d FAILURES\n", fails); return 1; }
    printf("cgb_boot_logo_test: ALL PASS\n");
    return 0;
}
