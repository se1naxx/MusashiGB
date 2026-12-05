/* probe_cgb_hwio.c — run a Mooneye -C test in forced CGB (or DMG) mode and
 * dump the serial log + decoded BG tilemap text (the test prints the failing
 * register as "$FFxx" + WROTE/EXPECTED/GOT on failure).
 * usage: probe_cgb_hwio <rom> <model: CGB|DMG> <maxframes>
 * Builds like the other probes: cc -O2 -o probe_cgb_hwio probe_cgb_hwio.c
 */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include "../core/gb.c"

static void dump_tilemap_text(void) {
    int mapBase = (g.lcdc & 8) ? 0x1C00 : 0x1800;
    printf("--- BG tilemap text (mapBase=0x%04X lcdc=%02X scx=%d scy=%d) ---\n",
           mapBase, g.lcdc, g.scx, g.scy);
    for (int r = 0; r < 18; r++) {
        int mrow = ((g.scy / 8) + r) % 32;
        char line[21];
        for (int c = 0; c < 20; c++) {
            int mcol = ((g.scx / 8) + c) % 32;
            int t = g.vram[mapBase + mrow * 32 + mcol];
            line[c] = (t >= 0x20 && t < 0x7F) ? (char)t : ' ';
        }
        line[20] = 0;
        /* trim trailing spaces */
        int e = 20;
        while (e > 0 && line[e - 1] == ' ') line[--e] = 0;
        printf("[%02d] %s\n", r, line);
    }
}

int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    FILE *f = fopen(argv[1], "rb");
    if (!f) { printf("NOFILE\n"); return 1; }
    size_t n = fread(buf, 1, sizeof buf, f);
    fclose(f);
    int cgb = (argc > 2 && !strcmp(argv[2], "CGB"));
    if (cgb) buf[0x143] = 0x80;
    else buf[0x143] = 0x00;
    int maxframes = argc > 3 ? atoi(argv[3]) : 600;
    emu_set_option("boot_anim", 0);
    emu_load_rom(buf, (uint32_t)n);
    emu_set_time(1700000000);
    printf("model=%s\n", cgb ? "CGB" : "DMG");
    int verdict = 0, vframe = 0;
    for (int fr = 0; fr < maxframes; fr++) {
        emu_run_frame();
        const char *s = emu_serial_log();
        if (strstr(s, "Passed")) { verdict = 1; vframe = fr + 1; break; }
        if (strstr(s, "Failed")) { verdict = -1; vframe = fr + 1; break; }
        if (serialLen >= 6) {
            static const uint8_t fib[6] = {3, 5, 8, 13, 21, 34};
            int done = 0;
            for (int off = 0; off + 6 <= serialLen && !done; off++) {
                if (memcmp(serialLog + off, fib, 6) == 0) { verdict = 1; done = 1; }
                int all42 = 1;
                for (int i = 0; i < 6; i++)
                    if ((uint8_t)serialLog[off + i] != 0x42) { all42 = 0; break; }
                if (all42) { verdict = -1; done = 1; }
            }
            if (done) { vframe = fr + 1; break; }
        }
    }
    for (int i = 0; i < 30; i++) emu_run_frame();
    printf("verdict=%s frame=%d serialLen=%d hex: ",
           verdict == 1 ? "PASS" : verdict == -1 ? "FAIL" : "NO-VERDICT",
           vframe, serialLen);
    for (int i = 0; i < serialLen; i++) printf("%02X ", (uint8_t)serialLog[i]);
    printf("\n");
    dump_tilemap_text();
    return 0;
}
