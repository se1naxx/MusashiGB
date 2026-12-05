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
    for (int fr = 0; fr < maxframes; fr++) {
        emu_run_frame();
        if (fr < 40 || fr % 200 == 0) {
            printf("fr=%d PC=%04X SP=%04X LY=%d lcdc=%02X IE=%02X IF=%02X ime=%d halted=%d\n",
                fr, g.pc, g.sp, g.ly, g.lcdc, g.IE, g.IF, g.ime, g.halted);
        }
    }
    printf("--- tilemap 9800-9BFF ---\n");
    for (int r = 0; r < 18; r++) {
        printf("%02d: ", r);
        for (int c = 0; c < 32; c++) printf("%02X ", emu_debug_read_raw(0x9800 + r*32 + c));
        printf("\n");
    }
    printf("--- wram C000-C300 ---\n");
    for (int r = 0; r < 0x300; r += 16) {
        printf("%04X: ", 0xC000+r);
        for (int c = 0; c < 16; c++) printf("%02X ", emu_debug_read_raw(0xC000+r+c));
        printf("\n");
    }
    printf("--- vram 8000-8900 nonzero ---\n");
    for (int a = 0x8000; a < 0x8900; a++) {
        uint8_t v = emu_debug_read_raw(a);
        if (v) printf("%04X: %02X\n", a, v);
    }
    printf("--- vram end ---\n");
    return 0;
}
