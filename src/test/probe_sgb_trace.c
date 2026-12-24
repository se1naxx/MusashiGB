/* probe_sgb_trace.c — generic SGB boot trace: print PC, the SGB
 * command count, and any WRAM addresses given on the command line,
 * over the first frames. No game-specific address or meaning is
 * baked in; the caller names the addresses to watch.
 * usage: probe_sgb_trace <rom> <hw> [frames] [addr_hex ...]
 */
#include <stdio.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include "../core/gb.c"
#include "probe_load.h"
int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    size_t n;
    if (argc < 2 || !probe_read_file(argv[1], buf, sizeof buf, &n)) {
        printf("cannot open %s\n", argc > 1 ? argv[1] : "(no rom)");
        return 1;
    }
    int hw = argc > 2 ? atoi(argv[2]) : 4;
    int frames = argc > 3 ? atoi(argv[3]) : 30;
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", hw);
    emu_load_rom(buf, (uint32_t)n);
    for (int fr = 0; fr < frames; fr++) {
        emu_run_frame();
        printf("frame %3d PC=%04X sgb_count=%d",
            fr + 1, emu_debug_pc(),
            (emu_debug_sgb() >> 16) & 0xFF);
        for (int i = 4; i < argc; i++) {
            unsigned addr = (unsigned)strtoul(argv[i], NULL, 16);
            printf(" %04X=%02X", addr, emu_debug_read((uint16_t)addr));
        }
        printf("\n");
    }
    return 0;
}
