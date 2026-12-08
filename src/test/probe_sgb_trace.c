/* probe_sgb_trace.c — trace DQMテリー boot: watch $C81C (SGB flag),
 * $C774 (state), $C81D (CGB flag) and PC over the first frames.
 * usage: probe_sgb_trace <rom> <hw> [frames]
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
    int hw = argc > 2 ? atoi(argv[2]) : 4;
    int frames = argc > 3 ? atoi(argv[3]) : 30;
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", hw);
    emu_load_rom(buf, (uint32_t)n);
    for (int fr = 0; fr < frames; fr++) {
        emu_run_frame();
        printf("frame %3d PC=%04X C81C=%02X C81D=%02X C774=%02X C81B=%02X sgb_count=%d\n",
            fr + 1, emu_debug_pc(),
            emu_debug_read(0xC81C), emu_debug_read(0xC81D),
            emu_debug_read(0xC774), emu_debug_read(0xC81B),
            (emu_debug_sgb() >> 16) & 0xFF);
        if (fr >= 9 && fr % 10 == 9) {
            /* keep going, print every 10th after 10 */
        }
    }
    return 0;
}
