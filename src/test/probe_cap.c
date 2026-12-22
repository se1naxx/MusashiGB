/* Phase 5 probe: dump captured PCM buffer $C000.. after running a SameSuite ROM. */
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
    int maxframes = atoi(argv[2]);
    emu_set_option("boot_anim", 0);
    emu_load_rom(buf, (uint32_t)n);
    emu_set_time(1700000000);
    for (int fr = 0; fr < maxframes; fr++) emu_run_frame();
    printf("pc=%04X CFFE=%02X serial: ", g.pc, g.wram[wramIdx(0xCFFE)]);
    for (int i = 0; i < serialLen; i++) printf("%02X ", (uint8_t)serialLog[i]);
    printf("\ncaptured $C000 (48B): ");
    for (int i = 0; i < 48; i++) printf("%02X ", g.wram[wramIdx(0xC000+i)]);
    printf("\nexpected  table      : ");
    for (int i = 0; i < 48; i++) printf("%02X ", buf[0x5A4 + i]);
    printf("\n");
    int bad = 0;
    for (int i = 0; i < 48; i++) if (g.wram[wramIdx(0xC000+i)] != buf[0x5A4 + i]) bad++;
    printf("mismatch=%d/48\n", bad);
    return 0;
}
