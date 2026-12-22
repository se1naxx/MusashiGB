/* Dump SameSuite WRAM results ($C000..) after the test ends (serial verdict). */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include "../core/gb.c"
#include "probe_load.h"

int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    size_t n;
    if (!probe_read_file(argv[1], buf, sizeof buf, &n)) { fprintf(stderr, "no rom\n"); return 1; }
    int nbytes = argc > 2 ? atoi(argv[2]) : 24;
    emu_set_option("boot_anim", 0);
    emu_load_rom(buf, (uint32_t)n);
    emu_set_time(1700000000);
    for (int fr = 0; fr < 300 && serialLen < 6; fr++) emu_run_frame();
    printf("serialLen=%d hex:", serialLen);
    for (int i = 0; i < serialLen; i++) printf(" %02X", (uint8_t)serialLog[i]);
    printf("\nresults @ $C000:");
    for (int i = 0; i < nbytes; i++) printf(" %02X", g.wram[i]);
    printf("\n");
    return 0;
}
