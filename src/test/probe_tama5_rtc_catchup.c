/* TAMA5 RTC catch-up probe: verify the clock advances by host time while
 * the game was off (verification (c) from TAMA5_RTC_commands.md).
 * Usage: probe_tama5_rtc_catchup <rom> [sav|-]
 *  1. set host time T0, load ROM (+ .sav if given), run 120 frames.
 *  2. emu_sram_save -> 104-byte image; print timer page + rtcTime.
 *  3. set host time T0+300 (5 min "off"), reload ROM + the saved image.
 *  4. print timer page: it must be +300s (+5 min) from step 2.
 *  5. run 3600 frames (60s emulated) and print the timer page again
 *     (+60s more from the tick). */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include "../core/gb.c"

static void print_timer(const char *tag) {
    /* g.ram[32..47] is the timer page: sec1,sec10,min1,min10,hour1,hour10,
       week,day1,day10,mon1,mon10,year1,year10,mode,test,reset */
    uint8_t *t = &g.ram[32];
    printf("%s timer %02d:%02d:%02d day=%d%d mon=%d%d year=%X%X mode=%02X disabled=%d rtcTime=%lld\n",
           tag, t[4] + t[5] * 10, t[2] + t[3] * 10, t[0] + t[1] * 10,
           t[8], t[7], t[10], t[9], t[12], t[11], t[13], g.ram[96],
           (long long)g.rtcTime);
    printf("%s pages timer:", tag);
    for (int i = 0; i < 16; i++) printf(" %X", t[i]);
    printf(" alarm:");
    for (int i = 0; i < 16; i++) printf(" %X", g.ram[48 + i]);
    printf(" free0:");
    for (int i = 0; i < 16; i++) printf(" %X", g.ram[64 + i]);
    printf(" free1:");
    for (int i = 0; i < 16; i++) printf(" %X", g.ram[80 + i]);
    printf("\n");
    fflush(stdout);
}

int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    static uint8_t sav[256];
    static uint8_t out[256];
    FILE *f = fopen(argv[1], "rb");
    if (!f) { fprintf(stderr, "no rom\n"); return 1; }
    size_t n = fread(buf, 1, sizeof buf, f); fclose(f);
    const int64_t T0 = 1796000000LL; /* fixed host time */
    emu_set_option("boot_anim", 0);
    emu_set_time(T0);
    emu_load_rom(buf, (uint32_t)n);
    if (argc > 2 && strcmp(argv[2], "-") != 0) {
        FILE *s = fopen(argv[2], "rb");
        if (!s) { fprintf(stderr, "no sav\n"); return 1; }
        size_t sn = fread(sav, 1, sizeof sav, s); fclose(s);
        printf("sav loaded: %zu bytes, sram_load=%d sram_size=%u\n",
               sn, emu_sram_load(sav, (uint32_t)sn), emu_sram_size());
    } else {
        printf("fresh cart (no sav), sram_size=%u\n", emu_sram_size());
    }
    print_timer("boot");
    for (int fr = 0; fr < 120; fr++) { emu_set_input(0); emu_run_frame(); }
    print_timer("after 120F (2s tick)");
    uint32_t sn = emu_sram_save(out, sizeof out);
    printf("sram_save=%u bytes, rtcTime in trailer=%lld\n", sn,
           (long long)((int64_t)((uint64_t)out[32 + 64] |
           ((uint64_t)out[32 + 65] << 8) | ((uint64_t)out[32 + 66] << 16) |
           ((uint64_t)out[32 + 67] << 24) | ((uint64_t)out[32 + 68] << 32) |
           ((uint64_t)out[32 + 69] << 40) | ((uint64_t)out[32 + 70] << 48) |
           ((uint64_t)out[32 + 71] << 56))));
    /* simulate 5 minutes off: host time jumps, reload ROM + saved image */
    emu_set_time(T0 + 300);
    emu_load_rom(buf, (uint32_t)n);
    printf("reload: sram_load=%d\n", emu_sram_load(out, sn));
    print_timer("after reload (+300s catch-up expected)");
    for (int fr = 0; fr < 3600; fr++) { emu_set_input(0); emu_run_frame(); }
    print_timer("after +3600F (60s tick)");
    /* round-trip: save again and confirm the 32-byte RAM is intact */
    uint32_t sn2 = emu_sram_save(out, sizeof out);
    printf("sram_save2=%u bytes, ram:", sn2);
    for (int i = 0; i < 32; i++) printf(" %02X", out[i]);
    printf("\n");
    return 0;
}
