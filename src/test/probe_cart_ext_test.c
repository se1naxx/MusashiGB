/* Probe: cart_ext_test.gb + cart_template (cart API v1, 0.8.1).
 * Runs Claude's $EE test ROM (cart_ext_test.gb) on the real core with the
 * real template extension (cart_template.c) attached, and verifies the
 * whole extension interface ("the mouth"):
 *   1. bank switching + RAM read/write -- the ROM shows "OK" on screen
 *      (PPM written out; the runner compares its md5 to the baseline).
 *   2. .sav -- after 60 frames, emu_sram_save returns 32768 bytes and
 *      buf[0x4123] (RAM bank 2, $A123) is 0x5A.
 *   3. state -- save at frame 30, run to 60, restore, and read two spots
 *      through emu_debug_read (same path as the CPU): 0xA123 == 0x5A
 *      (RAM enabled, RAM bank 2) and 0x4010 == 0x45 (ROM bank 5). A plain
 *      screen comparison would pass even without a restore (the ROM sits
 *      still after frames 1-2), so these two reads are the real check
 *      that the extension's 64-byte state is saved and restored.
 *      Then run to 60 again; the screen must be identical.
 * Usage: ./probe_cart_ext_test <rom.gb> <out.ppm> [frames]
 *   rom.gb defaults to ../../tests/cart_ext_test.gb, out.ppm to
 *   /tmp/cart_ext_test.ppm, frames to 60.
 * Exit 0 = all checks PASS, 1 = any check FAIL.
 */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include "../core/gb.c"
/* gb.c defines STATE_MAGIC ("TGBS"); the template defines its own
   STATE_MAGIC (0x5A) for its 64-byte state. Undef here so the template's
   definition does not warn or leak into code after it. */
#undef STATE_MAGIC
#include "../../sdk/cart_template/cart_template.c"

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

static void writePpm(const char *path) {
    const uint32_t *fb = emu_framebuffer();
    FILE *o = fopen(path, "wb");
    if (!o) return;
    int w = emu_width(), h = emu_height();
    fprintf(o, "P6 %d %d 255\n", w, h);
    for (int i = 0; i < w * h; i++) {
        uint8_t p[3] = {(uint8_t)(fb[i] >> 16), (uint8_t)(fb[i] >> 8), (uint8_t)fb[i]};
        fwrite(p, 1, 3, o);
    }
    fclose(o);
}

int main(int argc, char **argv) {
    const char *romPath = argc > 1 ? argv[1] : "../../tests/cart_ext_test.gb";
    const char *ppmPath = argc > 2 ? argv[2] : "/tmp/cart_ext_test.ppm";
    int frames = argc > 3 ? atoi(argv[3]) : 60;
    if (frames <= 0) frames = 60;
    int fails = 0;

    size_t romLen = 0;
    uint8_t *rom = readFile(romPath, &romLen);
    if (!rom) { printf("cannot read %s\n", romPath); return 1; }
    printf("ROM %s (%zu bytes, type $%02X)\n", romPath, romLen,
           romLen > 0x147 ? rom[0x147] : 0);

    /* Attach the template extension BEFORE loading the ROM (load calls init). */
    const EmuCartApi *api = cart_api();
    if (emu_cart_attach(api) != 1) { printf("attach failed\n"); free(rom); return 1; }
    printf("template attached (apiVersion %u, handles $EE: %d)\n",
           cart_api_version(), cart_handles(0xEE));

    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", 0);
    if (emu_load_rom(rom, (uint32_t)romLen) != 1) {
        printf("load failed\n"); free(rom); return 1;
    }
    printf("loaded, g.mbc == %d (7 = MBC_EXT)\n", g.mbc);
    free(rom);

    /* Run to the halfway point and save the state there. */
    int half = frames / 2;
    for (int i = 0; i < half; i++) emu_run_frame();
    uint8_t *stateBuf = (uint8_t *)malloc(sizeof(GB));
    if (!stateBuf) { printf("no memory for state\n"); return 1; }
    if (emu_state_save(stateBuf, (uint32_t)sizeof(GB)) != 1) {
        printf("FAIL: state save at frame %d\n", half); fails++;
    } else {
        printf("state saved at frame %d (%zu bytes)\n", half, sizeof(GB));
    }

    /* Run to the end and capture the screen (for the PPM baseline) and
       a copy of the framebuffer (for the state-restore comparison). */
    for (int i = half; i < frames; i++) emu_run_frame();
    printf("ran %d frames, cycles=%llu\n", frames, (unsigned long long)g.cycles);
    writePpm(ppmPath);
    printf("wrote %s (%dx%d)\n", ppmPath, emu_width(), emu_height());
    int fbBytes = emu_width() * emu_height() * (int)sizeof(uint32_t);
    uint8_t *fbCopy = (uint8_t *)malloc((size_t)fbBytes);
    if (!fbCopy) { printf("no memory for framebuffer copy\n"); return 1; }
    memcpy(fbCopy, emu_framebuffer(), (size_t)fbBytes);

    /* 2. .sav: size must be 32768 and buf[0x4123] (RAM bank 2, $A123) 0x5A. */
    uint32_t savSize = emu_sram_size();
    uint8_t *savBuf = (uint8_t *)malloc(savSize > 0 ? savSize : 1);
    if (!savBuf) { printf("no memory for sav\n"); return 1; }
    uint32_t savGot = emu_sram_save(savBuf, savSize);
    if (savGot != 32768) {
        printf("FAIL: .sav size got %u, want 32768\n", savGot); fails++;
    } else if (savBuf[0x4123] != 0x5A) {
        printf("FAIL: .sav buf[0x4123] got 0x%02X, want 0x5A\n", savBuf[0x4123]); fails++;
    } else {
        printf("PASS: .sav size 32768, buf[0x4123] == 0x5A\n");
    }
    free(savBuf);

    /* 3. state: restore the frame-30 state. The screen does not change
       from frame 30 to 60 (the test ROM finishes in frames 1-2 and then
       sits still), so a framebuffer comparison alone would pass even if
       the extension state were not restored. Instead, read two spots
       through emu_debug_read (same path as the CPU, so it goes through
       the extension's ramRead):
         0xA123 == 0x5A : RAM enabled and RAM bank 2 restored from the
                          extension's 64-byte state (else $FF or other).
         0x4010 == 0x45 : ROM bank 5 restored (else 0x41 from bank 1).
       Then run to 60 again and confirm the screen is identical. */
    if (emu_state_load(stateBuf, (uint32_t)sizeof(GB)) != 1) {
        printf("FAIL: state load\n"); fails++;
    } else {
        uint8_t vA = emu_debug_read(0xA123);
        if (vA != 0x5A) {
            printf("FAIL: after state restore, debug_read(0xA123) got 0x%02X, want 0x5A\n", vA); fails++;
        } else {
            printf("PASS: after state restore, debug_read(0xA123) == 0x5A\n");
        }
        uint8_t vR = emu_debug_read(0x4010);
        if (vR != 0x45) {
            printf("FAIL: after state restore, debug_read(0x4010) got 0x%02X, want 0x45\n", vR); fails++;
        } else {
            printf("PASS: after state restore, debug_read(0x4010) == 0x45\n");
        }
        for (int i = half; i < frames; i++) emu_run_frame();
        if (memcmp(emu_framebuffer(), fbCopy, (size_t)fbBytes) != 0) {
            printf("FAIL: screen after state restore differs from first run\n"); fails++;
        } else {
            printf("PASS: screen identical after state restore (frame %d -> %d)\n", half, frames);
        }
    }
    free(stateBuf);
    free(fbCopy);

    if (fails) { printf("CART_EXT_TEST: %d check(s) FAILED\n", fails); return 1; }
    printf("CART_EXT_TEST: all checks PASS\n");
    return 0;
}
