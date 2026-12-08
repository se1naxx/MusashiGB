/* probe_sgb_pct_ctx.c — at PCT_TRN, dump LCDC/BGP/BG map and VRAM
 * $9000-$97FF to find where the border palettes live.
 * usage: probe_sgb_pct_ctx <rom> <frames>
 */
#include <stdio.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include "../core/gb.c"

int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    FILE *f = fopen(argv[1], "rb");
    if (!f) { printf("cannot open %s\n", argv[1]); return 1; }
    size_t n = fread(buf, 1, sizeof buf, f);
    fclose(f);
    int maxframes = argc > 2 ? atoi(argv[2]) : 400;
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", 4); /* SGB */
    emu_load_rom(buf, (uint32_t)n);
    int lastCount = 0;
    for (int fr = 0; fr < maxframes; fr++) {
        emu_set_input(0);
        emu_run_frame();
        uint32_t s = emu_debug_sgb();
        int cnt = (s >> 16) & 0xFF, cmd = s & 0xFF;
        if (cnt != lastCount) {
            if (cmd == 0x14 || cmd == 0x0B || cmd == 0x13 || cmd == 0x15) {
                printf("=== cmd=%02X frame %d ===\n", cmd, fr + 1);
                printf("LCDC=%02X (tiledata bit4=%d, bgmap bit3=%d) BGP=%02X SCX=%02X SCY=%02X\n",
                    g.lcdc, (g.lcdc >> 4) & 1, (g.lcdc >> 3) & 1,
                    g.bgp, g.scx, g.scy);
                int base = (g.lcdc & 8) ? 0x1C00 : 0x1800; /* BG map base in VRAM */
                printf("BG map base VRAM offset %04X (addr $%04X):\n", base, 0x8000 + base);
                for (int row = 0; row < 8; row++) {
                    printf("  row%d:", row);
                    for (int i = 0; i < 32; i++) printf(" %02X", g.vram[base + row * 32 + i]);
                    printf("\n");
                }
                printf("VRAM $9000-$907F (palettes?):\n");
                for (int off = 0; off < 0x80; off += 32) {
                    printf("  %04X:", 0x9000 + off);
                    for (int i = 0; i < 32; i += 2) {
                        uint16_t w = (uint16_t)(g.vram[0x1000 + off + i] | (g.vram[0x1000 + off + i + 1] << 8));
                        printf(" %04X", w);
                    }
                    printf("\n");
                }
                printf("VRAM $9800-$983F (BG map area as data):\n");
                for (int off = 0; off < 0x40; off += 32) {
                    printf("  %04X:", 0x9800 + off);
                    for (int i = 0; i < 32; i++) printf(" %02X", g.vram[0x1800 + off + i]);
                    printf("\n");
                }
            }
            lastCount = cnt;
        }
    }
    return 0;
}
