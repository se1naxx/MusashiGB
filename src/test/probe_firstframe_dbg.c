/* Debug probe: print disp shade at (100,40) for the first frames. */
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
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", 0);
    emu_load_rom(buf, (uint32_t)n);
    emu_set_input(0);
    for (int fr = 0; fr < 6; fr++) {
        emu_run_frame();
        printf("after frame %d: PC=%04X LY=%d LCDC=%02X disp(100,40) shade=%d disp(8,8)=%d disp(100,120)=%d BGP=%02X\n",
            fr, emu_debug_pc(), g.ly, g.lcdc,
            g.disp[40 * 160 + 100] & 3, g.disp[8 * 160 + 8] & 3,
            g.disp[120 * 160 + 100] & 3, g.bgp);
    }
    /* also dump VRAM map row 5 and tile 1 bytes */
    printf("map row5: ");
    for (int x = 0; x < 20; x++) printf("%d", g.vram[0x1800 + 5 * 32 + x]);
    printf("\ntile1 bytes: ");
    for (int i = 0; i < 16; i++) printf("%02X ", g.vram[0x10 + i]);
    printf("\n");
    return 0;
}
