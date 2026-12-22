#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include "../core/gb.c"
#include "probe_load.h"
int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    size_t n_;
    if (!probe_read_file(argv[1], buf, sizeof buf, &n_)) return 1;
    int n = (int)n_;
    emu_set_option("boot_anim", 0);
    emu_load_rom(buf, (uint32_t)n);
    emu_set_time(1700000000);
    long nz = 0, tot = 0, mx = 0;
    int16_t ab[4096];
    for (int fr = 0; fr < 3000; fr++) {
        uint32_t keys = 0;
        if (fr >= 300 && fr < 310) keys = 0x80; /* Start */
        else if (fr >= 310 && (fr % 25) < 10) keys = 0x10; /* A: flap often */
        emu_set_input(keys);
        emu_run_frame();
        int got = emu_audio_read(ab, 4096);
        for (int i = 0; i < got; i++) { tot++; int v = ab[i]<0?-ab[i]:ab[i]; if (v>0) nz++; if (v>mx) mx=v; }
    }
    printf("flappy frequent-A: nonzero=%ld total=%ld maxamp=%ld\n", nz, tot, mx);
    return 0;
}
