/* Phase 5 probe: step-level trace of PCM reads ($FF76) in a SameSuite ROM. */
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
    int maxsteps = atoi(argv[2]);
    emu_set_option("boot_anim", 0);
    emu_load_rom(buf, (uint32_t)n);
    emu_set_time(1700000000);
    int reads = 0;
    for (int s = 0; s < maxsteps && reads < 60; s++) {
        uint16_t pc = g.pc;
        /* detect LD A,(HL) with HL=$FF76/$FF77 about to execute */
        if (HL() == 0xFF76 || HL() == 0xFF77) {
            uint8_t op = busRead(pc);
            if (op == 0x7E) {
                Chan *c0 = &g.ch[0], *c1 = &g.ch[1];
                uint8_t v = ioRead(HL());
                printf("read#%d pc=%04X HL=%04X dbl=%d power=%d | ch0 on=%d vol=%d duty=%d dutyPos=%d timer=%d freq=%03X | ch1 on=%d vol=%d dutyPos=%d timer=%d | PCM=%02X\n",
                    reads, pc, HL(), g.dbl, g.power,
                    c0->on, c0->vol, c0->duty, c0->dutyPos, c0->timer, c0->freq,
                    c1->on, c1->vol, c1->dutyPos, c1->timer, v);
                reads++;
            }
        }
        step();
        if (g.pc == 0x0520) { printf("reached LD B,B (test end), reads=%d\n", reads); break; }
    }
    printf("total PCM reads traced: %d\n", reads);
    return 0;
}
