#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include "../core/gb.c"
static uint16_t hist[32]; static int hi = 0;
int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    FILE *f = fopen(argv[1], "rb");
    size_t n = fread(buf, 1, sizeof buf, f); fclose(f);
    int maxframes = atoi(argv[2]);
    emu_set_option("boot_anim", 0);
    emu_load_rom(buf, (uint32_t)n);
    emu_set_time(1700000000);
    uint16_t lastpc = g.pc;
    for (int fr = 0; fr < maxframes; fr++) {
        for (int i = 0; i < 70224; i++) {
            step();
            if (g.pc != lastpc) {
                hist[hi++ % 32] = g.pc;
                if (g.pc >= 0xA000 && g.pc < 0xC000) {
                    printf("BAD JUMP to %04X at frame %d, SP=%04X IME=%d\n", g.pc, fr, g.sp, g.ime);
                    printf("last 32 PCs: ");
                    for (int k = 0; k < 32; k++) printf("%04X ", hist[(hi + k) % 32]);
                    printf("\nstack: ");
                    for (int k = 0; k < 8; k++) printf("%02X ", busRead((uint16_t)(g.sp + k)));
                    printf("\n");
                    return 0;
                }
                lastpc = g.pc;
            }
        }
    }
    printf("no bad jump in %d frames, final PC=%04X\n", maxframes, g.pc);
    return 0;
}
