/* CH4 probe (accuracy_ch4): first non-zero CH4 PCM after trigger, in M-cycles.
 * Recreates /tmp/probe_ch4.c from the research doc §5.1, plus double-speed
 * mode and retrigger. Usage: probe_ch4 <dummy-rom> [dbl]
 * Drives apuWrite/apuTick directly; CPU does not step. */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include "../core/gb.c"

static int first_high(int nr43, int maxm) {
    apuWrite(0xFF26, 0x80);
    apuWrite(0xFF21, 0xF0); /* NR42 vol 15, DAC on */
    apuWrite(0xFF22, (uint8_t)nr43);
    apuWrite(0xFF23, 0x80); /* NR44 trigger */
    for (int m = 1; m <= maxm; m++) {
        apuTick();
        if (chanDigital(3) != 0) return m;
    }
    return -1;
}

int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    FILE *f = fopen(argv[1], "rb");
    if (!f) { fprintf(stderr, "no rom\n"); return 1; }
    size_t n = fread(buf, 1, sizeof buf, f); fclose(f);
    int dbl = argc > 2 ? atoi(argv[2]) : 0;
    emu_set_option("boot_anim", 0);
    int nr43s[] = {0x08, 0x00, 0x18, 0x28, 0x09, 0x0A, 0x0B, 0x1A, 0x38, 0x10};
    printf("mode=%s rt=%d\n", dbl ? "double" : "normal", dbl ? 2 : 4);
    for (unsigned k = 0; k < sizeof nr43s / sizeof nr43s[0]; k++) {
        emu_load_rom(buf, (uint32_t)n);
        if (dbl) { g.dbl = 1; rt = 2; }
        int m1 = first_high(nr43s[k], 400);
        /* retrigger after 200 M of running */
        for (int i = 0; i < 200; i++) apuTick();
        int m2 = first_high(nr43s[k], 400);
        printf("NR43=%02X first=%d retrigger=%d\n", nr43s[k], m1, m2);
    }
    return 0;
}
