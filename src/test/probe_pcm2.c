/* Phase 5 probe v2: clean (dutyPos_before, PCM_after) pairs for $FF76 reads. */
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
    uint64_t lastTrigCycles = 0;
    int haveTrig = 0;
    for (int s = 0; s < maxsteps && reads < 60; s++) {
        uint16_t pc = g.pc;
        if (HL() == 0xFF76 || HL() == 0xFF77) {
            uint8_t op = busRead(pc);
            if (op == 0x7E) {
                Chan *c0 = &g.ch[0];
                int dp = c0->dutyPos, tm = c0->timer;
                uint64_t cyc = g.cycles;
                step();
                printf("read#%d pc=%04X dutyPosBefore=%d timerBefore=%d cyclesSinceTrig=%llu PCM=%02X\n",
                    reads, pc, dp, tm,
                    (unsigned long long)(haveTrig ? (cyc - lastTrigCycles) : 0), g.a);
                reads++;
                continue;
            }
        }
        /* detect the trigger write LDH ($FF14),A : opcode E0, operand 14 */
        if (busRead(pc) == 0xE0 && busRead((uint16_t)(pc + 1)) == 0x14 && g.a == 0x87) {
            step();
            lastTrigCycles = g.cycles;
            haveTrig = 1;
            continue;
        }
        step();
        if (g.pc == 0x0520) { printf("reached LD B,B, reads=%d\n", reads); break; }
    }
    printf("total: %d\n", reads);
    return 0;
}
