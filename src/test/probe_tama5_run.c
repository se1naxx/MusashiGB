/* TAMA5 run probe: execute the ROM for N frames and report which TAMA5
 * registers/banks the game actually used. Usage: probe_tama5_run <rom> <frames>
 * Prints: banks seen, final tama5_reg/rom_bank/unk, and the regs array. */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include "../core/gb.c"

int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    FILE *f = fopen(argv[1], "rb");
    if (!f) { fprintf(stderr, "no rom\n"); return 1; }
    size_t n = fread(buf, 1, sizeof buf, f); fclose(f);
    int frames = argc > 2 ? atoi(argv[2]) : 600;
    emu_set_option("boot_anim", 0);
    emu_load_rom(buf, (uint32_t)n);
    int seen[32] = {0};
    for (int i = 0; i < frames; i++) {
        emu_run_frame();
        seen[g.tama5_rom_bank & 31] = 1;
    }
    printf("frames=%d mbc=%d\n", frames, g.mbc);
    printf("banks seen:");
    for (int b = 0; b < 32; b++) if (seen[b]) printf(" %d", b);
    printf("\n");
    printf("final reg=%02X rom_bank=%d unk=%02X data=%02X resp=%02X\n",
           g.tama5_reg, g.tama5_rom_bank, g.tama5_unk, g.tama5_data, g.tama5_resp);
    printf("regs:");
    for (int i = 0; i < 16; i++) printf(" %X", g.tama5_regs[i] & 0xF);
    printf("\n");
    printf("ram[0..7]:");
    for (int i = 0; i < 8; i++) printf(" %02X", g.ram[i]);
    printf("\n");
    return 0;
}
