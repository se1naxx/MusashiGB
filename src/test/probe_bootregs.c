/* probe_bootregs.c — print CPU registers right after reset (PC=$0100)
 * for a ROM under different hardware modes.
 * usage: probe_bootregs <rom> <hw> [frames]
 * hw: 0=AUTO 1=DMG0 2=DMG 3=MGB 4=SGB 5=SGB2 6=CGB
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
    int hw = argc > 2 ? atoi(argv[2]) : 0;
    int frames = argc > 3 ? atoi(argv[3]) : 0;
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", hw);
    emu_load_rom(buf, (uint32_t)n);
    for (int i = 0; i < frames; i++) emu_run_frame();
    uint64_t r = emu_debug_regs();
    uint8_t F = r & 0xFF, A = (r >> 8) & 0xFF;
    uint8_t C = (r >> 16) & 0xFF, B = (r >> 24) & 0xFF;
    uint8_t E = (r >> 32) & 0xFF, D = (r >> 40) & 0xFF;
    uint8_t L = (r >> 48) & 0xFF, H = (r >> 56) & 0xFF;
    printf("hw=%d frames=%d PC=%04X A=%02X F=%02X B=%02X C=%02X D=%02X E=%02X H=%02X L=%02X size=%dx%d sgb=%08X\n",
        hw, frames, emu_debug_pc(), A, F, B, C, D, E, H, L,
        emu_width(), emu_height(), emu_debug_sgb());
    return 0;
}
