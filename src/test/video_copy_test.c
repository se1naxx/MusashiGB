/* emu_video_copy: the copy holds what the core holds, nothing is written
   past its size, and the game does not notice it.
   Build: cc -O1 -w -DGBC='"path/to/gb.c"' -o video_copy_test video_copy_test.c */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#ifndef GBC
#define GBC "../core/gb.c"
#endif
#include GBC

static int fails, checks;
#define CHECK(c, ...) do { checks++; if (!(c)) { fails++; printf("FAIL line %d: ", __LINE__); printf(__VA_ARGS__); printf("\n"); } } while (0)

int main(void) {
    static uint8_t out[EMU_VIDEO_SIZE + 16];
    static GB before;
    for (size_t i = 0; i < sizeof g.vram; i++) g.vram[i] = (uint8_t)(i * 7 + (i >> 8));
    for (size_t i = 0; i < sizeof g.oam; i++) g.oam[i] = (uint8_t)(i * 5 + 1);
    for (int i = 0; i < 64; i++) { g.bgpal[i] = (uint8_t)(i + 100); g.obpal[i] = (uint8_t)(200 - i); }
    g.lcdc = 1; g.scy = 2; g.scx = 3; g.wy = 4; g.wx = 5; g.bgp = 6; g.obp0 = 7; g.obp1 = 8;
    g.vbk = 1; g.mode = 3; /* the bank and the PPU mode must not matter */
    for (int color = 0; color < 2; color++) {
        g.cgb = color;
        memcpy(&before, &g, sizeof g);
        memset(out, 0xEE, sizeof out);
        CHECK(emu_video_copy(out, EMU_VIDEO_SIZE) == EMU_VIDEO_SIZE, "size");
        CHECK(!memcmp(&before, &g, sizeof g), "the game changed");
        CHECK(!memcmp(out, g.vram, 0x4000), "vram");
        CHECK(!memcmp(out + 0x4000, g.oam, 0xA0), "oam");
        CHECK(!memcmp(out + 0x40A0, g.bgpal, 64), "bg palette");
        CHECK(!memcmp(out + 0x40E0, g.obpal, 64), "obj palette");
        const uint8_t r[12] = { 1, 2, 3, 4, 5, 6, 7, 8, (uint8_t)color, 0, 0, 0 };
        CHECK(!memcmp(out + 0x4120, r, 12), "registers");
        for (int i = 0; i < 16; i++) CHECK(out[EMU_VIDEO_SIZE + i] == 0xEE, "past the end");
    }
    memset(out, 0xEE, sizeof out);
    CHECK(emu_video_copy(out, EMU_VIDEO_SIZE - 1) == 0, "too small");
    CHECK(out[0] == 0xEE, "written though too small");
    CHECK(emu_video_copy(NULL, EMU_VIDEO_SIZE) == 0, "null");
    printf("%d checks, %d failed\n", checks, fails);
    return fails != 0;
}
