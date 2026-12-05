/* Stage 1 packet receiver probe: run sgb_detect.gb and read emu_debug_sgb().
 * usage: probe_sgb_detect <rom> <hw: 0=AUTO 4=SGB> <maxframes>
 * Expected: cmd=$11 (MLT_REQ), pkt=1, count=2, data1=$01. */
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
    int maxframes = argc > 3 ? atoi(argv[3]) : 180;
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", hw);
    emu_load_rom(buf, (uint32_t)n);
    for (int fr = 0; fr < maxframes; fr++) emu_run_frame();
    uint32_t s = emu_debug_sgb();
    printf("hw=%d frames=%d sgb_dbg=%08X cmd=%02X pkt=%d count=%d data1=%02X\n",
        hw, maxframes, s, s & 0xFF, (s >> 8) & 0xFF, (s >> 16) & 0xFF, (s >> 24) & 0xFF);
    printf("PC=%04X halted=%d\n", emu_debug_pc(), (emu_debug_cpu() >> 1) & 1);
    return 0;
}
