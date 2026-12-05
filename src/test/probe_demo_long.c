#include "../core/gb.c"
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
static void write_ppm(const char *path) {
    const uint32_t *fb = emu_framebuffer();
    FILE *o = fopen(path, "wb");
    if (!o) return;
    fprintf(o, "P6 160 144 255\n");
    for (int i = 0; i < 160*144; i++) {
        uint8_t p[3] = {(uint8_t)(fb[i] >> 16), (uint8_t)(fb[i] >> 8), (uint8_t)fb[i]};
        fwrite(p, 1, 3, o);
    }
    fclose(o);
}
int main(int argc, char **argv) {
    if (argc < 3) { fprintf(stderr, "usage: probe_demo_long rom outprefix frames\n"); return 1; }
    const char *rom = argv[1]; const char *out = argv[2]; int frames = atoi(argv[3]);
    FILE *f = fopen(rom, "rb");
    if (!f) { fprintf(stderr, "cannot open %s\n", rom); return 1; }
    fseek(f, 0, SEEK_END); long sz = ftell(f); fseek(f, 0, SEEK_SET);
    unsigned char *buf = malloc(sz); fread(buf, 1, sz, f); fclose(f);
    emu_set_option("boot_anim", 0);
    emu_load_rom(buf, sz);
    emu_set_time(1700000000);
    free(buf);
    int total = 0, nonzero = 0; int mx = 0;
    int captures[] = {4500, 6000, 9000};
    int nc = 3;
    for (int fr = 1; fr <= frames; fr++) {
        emu_set_input(0);
        emu_run_frame();
        int16_t ab[4096]; int n = emu_audio_read(ab, 4096);
        for (int i = 0; i < n; i++) { total++; if (ab[i]) nonzero++; int a = ab[i] < 0 ? -ab[i] : ab[i]; if (a > mx) mx = a; }
        for (int c = 0; c < nc; c++) {
            if (fr == captures[c]) {
                char path[512]; snprintf(path, sizeof path, "%s_%d.ppm", out, fr);
                write_ppm(path);
                printf("captured %s at frame %d\n", path, fr);
            }
        }
    }
    printf("audio: nonzero=%d total=%d maxamp=%d\n", nonzero, total, mx);
    printf("done frames=%d\n", frames);
    return 0;
}
