#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include "../core/gb.c"
int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    FILE *f = fopen(argv[1], "rb");
    size_t n = fread(buf, 1, sizeof buf, f); fclose(f);
    int maxframes = atoi(argv[2]);
    emu_set_option("boot_anim", 0);
    emu_load_rom(buf, (uint32_t)n);
    emu_set_time(1700000000);
    uint16_t lastpc = 0xFFFF;
    for (int fr = 0; fr < maxframes; fr++) {
        emu_run_frame();
        if (g.pc != lastpc) {
            printf("fr=%d PC=%04X LY=%d lcdc=%02X ime=%d halted=%d\n", fr, g.pc, g.ly, g.lcdc, g.ime, g.halted);
            lastpc = g.pc;
            if (fr > 30) break;
        }
    }
    return 0;
}
