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
    for (int fr = 0; fr < maxframes; fr++) emu_run_frame();
    printf("PC=%04X SP=%04X A=%02X B=%02X C=%02X D=%02X E=%02X H=%02X L=%02X\n", g.pc, g.sp, g.a, g.b, g.c, g.d, g.e, g.h, g.l);
    printf("IME=%d halted=%d haltBug=%d eiPending=%d IF=%02X IE=%02X\n", g.ime, g.halted, g.haltBug, g.eiPending, g.IF, g.IE);
    printf("LY=%d dot=%d mode=%d lcdc=%02X\n", g.ly, g.dot, g.mode, g.lcdc);
    printf("opcode at PC: %02X %02X %02X %02X\n", rom[g.pc], rom[g.pc+1], rom[g.pc+2], rom[g.pc+3]);
    return 0;
}
