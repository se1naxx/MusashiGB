/* probe_mooneye.c — run one Mooneye ROM and dump serial log + RAM marker + regs.
 * Usage: probe <rom> <maxframes>
 */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include "../core/gb.c"

int main(int argc, char **argv) {
    if (argc < 3) { fprintf(stderr, "usage: probe <rom> <frames>\n"); return 2; }
    static uint8_t buf[0x800000];
    FILE *f = fopen(argv[1], "rb");
    if (!f) { fprintf(stderr, "NOFILE\n"); return 1; }
    size_t n = fread(buf, 1, sizeof buf, f);
    fclose(f);
    int maxframes = atoi(argv[2]);
    emu_set_option("boot_anim", 0);
    emu_load_rom(buf, (uint32_t)n);
    emu_set_time(1700000000);
    for (int fr = 0; fr < maxframes; fr++) {
        emu_run_frame();
        const char *s = emu_serial_log();
        if (strstr(s, "Passed") || strstr(s, "Failed")) break;
        if (serialLen >= 6) {
            static const uint8_t fib[6] = {3, 5, 8, 13, 21, 34};
            int done = 0;
            for (int off = 0; off + 6 <= serialLen; off++) {
                if (memcmp(serialLog + off, fib, 6) == 0) { printf("SERIAL: PASS (fib)\n"); done = 1; break; }
                int all42 = 1;
                for (int i = 0; i < 6; i++) if ((uint8_t)serialLog[off + i] != 0x42) { all42 = 0; break; }
                if (all42) { printf("SERIAL: FAIL (0x42 x6)\n"); done = 1; break; }
            }
            if (done) break;
        }
        if (g.ram[1] == 0xDE && g.ram[2] == 0xB0 && g.ram[3] == 0x61 && g.ram[0] != 0x80) break;
    }
    printf("serialLen=%d\n", serialLen);
    printf("serial (hex): ");
    for (int i = 0; i < serialLen; i++) printf("%02X ", (uint8_t)serialLog[i]);
    printf("\nserial (text): ");
    for (int i = 0; i < serialLen; i++) {
        char c = serialLog[i];
        putchar(c >= 0x20 && c < 0x7F ? c : '.');
    }
    printf("\nRAM marker: %02X %02X %02X %02X (ram0=code)\n", g.ram[0], g.ram[1], g.ram[2], g.ram[3]);
    printf("regs: A=%02X B=%02X C=%02X D=%02X E=%02X H=%02X L=%02X PC=%04X SP=%04X\n",
           g.a, g.b, g.c, g.d, g.e, g.h, g.l, g.pc, g.sp);
    printf("LY=%d dot=%d mode=%d lcdc=%02X scx=%d scy=%d wx=%d wy=%d\n",
           g.ly, g.dot, g.mode, g.lcdc, g.scx, g.scy, g.wx, g.wy);
    return 0;
}
