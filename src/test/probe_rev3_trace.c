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
    /* Phase 1: step until PC hits $0100 (boot entry) */
    long entry_steps = -1;
    for (long s = 0; s < 20000000L; s++) {
        if (g.pc == 0x0100) { entry_steps = s; break; }
        step();
    }
    printf("entry at step %ld PC=%04X\n", entry_steps, g.pc);
    if (entry_steps < 0) return 0;
    /* Phase 2: step from entry, log every PC + IE/IF/IME/lcdc changes */
    uint8_t lastIE = g.IE, lastIF = g.IF, lastLCDC = g.lcdc;
    int steps = 0;
    for (; steps < 60000; steps++) {
        uint16_t pc = g.pc;
        printf("PC=%04X IE=%02X IF=%02X ime=%d lcdc=%02X halted=%d\n",
               pc, g.IE, g.IF, g.ime, g.lcdc, g.halted);
        if (g.halted && pc == 0x0337) { printf("REACHED HALT LOOP after %d steps\n", steps); break; }
        step();
        if (g.IE != lastIE) { printf("  >> IE changed %02X -> %02X at PC=%04X\n", lastIE, g.IE, pc); lastIE = g.IE; }
        if (g.IF != lastIF) { printf("  >> IF changed %02X -> %02X at PC=%04X\n", lastIF, g.IF, pc); lastIF = g.IF; }
        if (g.lcdc != lastLCDC) { printf("  >> LCDC changed %02X -> %02X at PC=%04X\n", lastLCDC, g.lcdc, pc); lastLCDC = g.lcdc; }
    }
    printf("total steps=%d final PC=%04X SP=%04X\n", steps, g.pc, g.sp);
    return 0;
}
