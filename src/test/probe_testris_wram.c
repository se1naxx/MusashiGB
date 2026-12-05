/* probe_testris_wram.c — read TESTRIS WRAM test-result bytes (temporary probe).
 * Usage: probe_testris_wram <rom> <frames> <wram_addr> <count>
 * Prints the bytes at wram_addr..wram_addr+count-1 (0=FAIL, 1=PASS per TESTRIS).
 */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include "../core/gb.c"
int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    FILE *f = fopen(argv[1], "rb");
    if (!f) { fprintf(stderr, "cannot open %s\n", argv[1]); return 2; }
    size_t n = fread(buf, 1, sizeof buf, f); fclose(f);
    int maxframes = atoi(argv[2]);
    int addr = (int)strtol(argv[3], NULL, 0);
    int count = atoi(argv[4]);
    emu_set_option("boot_anim", 0);
    emu_load_rom(buf, (uint32_t)n);
    emu_set_time(1700000000);
    for (int fr = 0; fr < maxframes; fr++) emu_run_frame();
    printf("frames=%d addr=$%04X:", maxframes, addr);
    for (int i = 0; i < count; i++) printf(" %d", g.wram[addr - 0xC000 + i]);
    printf("\n");
    return 0;
}
