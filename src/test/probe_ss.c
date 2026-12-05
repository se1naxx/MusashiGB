/* Phase 5 probe: per-frame serial + screen text for a SameSuite ROM. */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include "../core/gb.c"

static void screen_text(void) {
    int mapBase = (g.lcdc & 8) ? 0x1C00 : 0x1800;
    for (int r = 0; r < 18; r++) {
        int mrow = ((g.scy / 8) + r) % 32;
        char line[21]; int nonempty = 0;
        for (int c = 0; c < 20; c++) {
            int mcol = ((g.scx / 8) + c) % 32;
            int t = g.vram[mapBase + mrow * 32 + mcol];
            line[c] = (t >= 0x20 && t < 0x7F) ? (char)t : ' ';
            if (line[c] != ' ') nonempty = 1;
        }
        line[20] = 0;
        if (nonempty) printf("    scr[%d]: \"%s\"\n", r, line);
    }
}

int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    FILE *f = fopen(argv[1], "rb");
    if (!f) { fprintf(stderr, "no rom\n"); return 1; }
    size_t n = fread(buf, 1, sizeof buf, f); fclose(f);
    int maxframes = atoi(argv[2]);
    emu_set_option("boot_anim", 0);
    emu_load_rom(buf, (uint32_t)n);
    emu_set_time(1700000000);
    printf("model cgb=%d pc=%04X\n", g.cgb, g.pc);
    for (int fr = 0; fr < maxframes; fr++) {
        emu_run_frame();
        if (serialLen > 0 || fr < 10 || fr % 30 == 0) {
            printf("fr=%d pc=%04X ly=%d serialLen=%d hex:", fr, g.pc, g.ly, serialLen);
            for (int i = 0; i < serialLen; i++) printf(" %02X", (uint8_t)serialLog[i]);
            printf(" | asc: \"");
            for (int i = 0; i < serialLen; i++) {
                uint8_t c = (uint8_t)serialLog[i];
                putchar((c >= 0x20 && c < 0x7F) ? c : '.');
            }
            printf("\"\n");
            if (fr < 10) screen_text();
        }
    }
    printf("final: pc=%04X serialLen=%d\n", g.pc, serialLen);
    screen_text();
    return 0;
}
