/* probe_homebrew.c — homebrew compat probe (temporary, not part of the product).
 * Runs a ROM with a fixed input script (Start/A presses) and captures PPMs
 * at 600/1200/3000 frames, plus an audio liveness check.
 * Usage: probe_homebrew <rom> <outprefix> [maxframes]
 * Captures <outprefix>_600.ppm, <outprefix>_1200.ppm, <outprefix>_3000.ppm
 * (as far as maxframes allows). Prints serial log if non-empty, and an
 * audio summary (non-zero sample count / max abs amplitude over the run).
 */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include "../core/gb.c"

#define W 160
#define H 144
#define TOTAL (W * H)

static void write_ppm(const char *path) {
    const uint32_t *fb = emu_framebuffer();
    FILE *o = fopen(path, "wb");
    if (!o) return;
    fprintf(o, "P6 160 144 255\n");
    for (int i = 0; i < TOTAL; i++) {
        uint8_t p[3] = {(uint8_t)(fb[i] >> 16), (uint8_t)(fb[i] >> 8), (uint8_t)fb[i]};
        fwrite(p, 1, 3, o);
    }
    fclose(o);
}

int main(int argc, char **argv) {
    if (argc < 3) {
        fprintf(stderr, "usage: probe_homebrew <rom> <outprefix> [maxframes]\n");
        return 2;
    }
    int maxframes = argc >= 4 ? atoi(argv[3]) : 3000;
    static uint8_t buf[0x800000];
    FILE *f = fopen(argv[1], "rb");
    if (!f) { puts("NOFILE"); return 1; }
    int n = (int)fread(buf, 1, sizeof buf, f);
    fclose(f);
    emu_set_option("boot_anim", 0);
    emu_load_rom(buf, (uint32_t)n);
    emu_set_time(1700000000);

    int caps[] = {600, 1200, 3000};
    int ci = 0;
    long audio_nz = 0, audio_tot = 0, audio_max = 0;
    int16_t abuf[4096];
    for (int fr = 0; fr < maxframes; fr++) {
        /* input script: Start at 300/1300/2600, A at 700/2000 (10 frames each) */
        uint32_t keys = 0;
        if ((fr >= 300 && fr < 310) || (fr >= 1300 && fr < 1310) ||
            (fr >= 2600 && fr < 2610))
            keys = 0x80; /* Start */
        else if ((fr >= 700 && fr < 710) || (fr >= 2000 && fr < 2010))
            keys = 0x10; /* A */
        emu_set_input(keys);
        emu_run_frame();
        /* audio liveness: drain whatever the core produced this frame */
        int got = emu_audio_read(abuf, 4096);
        for (int i = 0; i < got; i++) {
            audio_tot++;
            int v = abuf[i] < 0 ? -abuf[i] : abuf[i];
            if (v > 0) audio_nz++;
            if (v > audio_max) audio_max = v;
        }
        if (ci < 3 && fr + 1 == caps[ci]) {
            char path[512];
            snprintf(path, sizeof path, "%s_%d.ppm", argv[2], caps[ci]);
            write_ppm(path);
            printf("captured %s at frame %d\n", path, caps[ci]);
            ci++;
        }
    }
    const char *s = emu_serial_log();
    if (s && s[0]) printf("serial: %s\n", s);
    printf("audio: nonzero=%ld total=%ld maxamp=%ld\n", audio_nz, audio_tot, audio_max);
    printf("done frames=%d\n", maxframes);
    return 0;
}
