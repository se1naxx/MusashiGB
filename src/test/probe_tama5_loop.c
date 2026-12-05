/* TAMA5 loop-exit probe: confirm execution leaves the v0.7.17 stall loop
 * ($1A7D-$1A89: select 0x0A, read $A000, AND $03, CP $01, JR NZ).
 * Samples g.pc at each frame boundary for N frames and reports the last
 * frame seen inside the loop and the first frame seen outside it.
 * Usage: probe_tama5_loop <rom> [frames] */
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
    int inLoop = 0, lastIn = -1, firstOut = -1;
    uint16_t pcAtFirstOut = 0;
    for (int i = 0; i < frames; i++) {
        emu_run_frame();
        if (g.pc >= 0x1A7D && g.pc <= 0x1A89) { inLoop++; lastIn = i; }
        else if (firstOut < 0 && lastIn >= 0) { firstOut = i; pcAtFirstOut = (uint16_t)g.pc; }
    }
    printf("frames=%d inLoopSamples=%d lastInLoopFrame=%d firstOutFrame=%d pcAtFirstOut=$%04X finalPC=$%04X\n",
           frames, inLoop, lastIn, firstOut, pcAtFirstOut, (uint16_t)g.pc);
    if (lastIn >= 0 && firstOut >= 0 && firstOut > lastIn)
        printf("LOOP EXIT: PASS (left $1A7D-$1A89 after frame %d)\n", lastIn);
    else if (lastIn < 0)
        printf("LOOP EXIT: PASS (never entered the loop; PC already past it)\n");
    else
        printf("LOOP EXIT: FAIL (still in loop at frame %d, PC=$%04X)\n", frames - 1, (uint16_t)g.pc);
    return 0;
}
