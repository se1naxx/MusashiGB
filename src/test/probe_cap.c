/* Phase 5 probe: dump captured PCM buffer $C000.. after running a SameSuite ROM. */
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
