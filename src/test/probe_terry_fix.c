/* probe_terry_fix.c — verify fix A (AUTO + CGB ROM => SGB receiver off).
 * usage: probe_terry_fix <rom> <hw: 0=AUTO 4=SGB 5=SGB2 6=CGB> [frames=60]
 * Prints cgb/sgbActive at load, the JOYP value read at PC $142B (frame 14),
 * and WRAM [$C81C] + sgbMltCount + sgbCmds at frames 14/15/30/40.
 * Expected after fix A, Terry in AUTO: sgbActive=0, JOYP=$FF, [$C81C]=0,
 * sgbCmds=0 (same as CGB). Before fix: sgbActive=1, JOYP=$FE, [$C81C]=1.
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
    int maxframes = argc > 3 ? atoi(argv[3]) : 60;
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", hw);
    emu_load_rom(buf, (uint32_t)n);
    printf("hw=%d cgb=%d sgbActive=%d w=%d h=%d\n",
        hw, g.cgb, sgbActive(), emu_width(), emu_height());
    int joyp142B = -1;
    for (int fr = 0; fr < maxframes; fr++) {
        if (fr == 14) {
            /* step instruction-by-instruction through frame 14 */
            uint64_t end = (uint64_t)(fr + 1) * 70224;
            while (g.cycles < end) {
                if (g.pc == 0x142B && joyp142B < 0) {
                    step(); /* ldh a,[$FF00] */
                    joyp142B = g.a;
                    printf("frame14 PC=142B JOYP read A=%02X cycles=%llu\n",
                        joyp142B, (unsigned long long)g.cycles);
                } else {
                    step();
                }
            }
        } else {
            emu_run_frame();
        }
        if (fr + 1 == 14 || fr + 1 == 15 || fr + 1 == 30 || fr + 1 == 40) {
            uint32_t s = emu_debug_sgb();
            printf("frame %2d [$C81C]=%02X mltCount=%d mltCur=%d sgbCmds=%d sgb_dbg=%08X PC=%04X\n",
                fr + 1, emu_debug_read(0xC81C), sgbMltCount, sgbMltCur,
                (s >> 16) & 0xFF, s, emu_debug_pc());
        }
    }
    uint32_t s = emu_debug_sgb();
    printf("final frames=%d [$C81C]=%02X mltCount=%d sgbCmds=%d PC=%04X\n",
        maxframes, emu_debug_read(0xC81C), sgbMltCount, (s >> 16) & 0xFF,
        emu_debug_pc());
    return 0;
}
