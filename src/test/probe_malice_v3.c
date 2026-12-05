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
    printf("frames=%d\n", maxframes);
    printf("wCeilMask[C106]=0x%02X (bit0=TcycHBL bit1=OAMcorr bit2=CH4 bit3=10sprM3)\n", g.wram[0x106]);
    printf("wFrameHi[C105]=0x%02X wFrameLo[C104]=0x%02X frame=%d\n", g.wram[0x105], g.wram[0x104], (g.wram[0x105]<<8)|g.wram[0x104]);
    printf("wOamProbeOn[C107]=%d wM3Empty[C108]=0x%02X (%d) wM3Full[C109]=0x%02X (%d)\n", g.wram[0x107], g.wram[0x108], g.wram[0x108], g.wram[0x109], g.wram[0x109]);
    printf("wOamBefore[C10A..C111]=");
    for (int i = 0; i < 8; i++) printf(" %02X", g.wram[0x10A+i]);
    printf("\n");
    printf("OAM[FE00..FE07]=");
    for (int i = 0; i < 8; i++) printf(" %02X", g.oam[i]);
    printf("\n");
    printf("NR52=%02X CH4on=%d LY=%d dot=%d mode=%d\n", ioRead(0xFF26), (ioRead(0xFF26)>>3)&1, g.ly, g.dot, g.mode);
    return 0;
}
