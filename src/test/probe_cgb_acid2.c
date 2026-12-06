/* cgb-acid2 probe: run the ROM in CGB mode with color correction OFF and
 * dump the final framebuffer as a PPM.
 * Usage: cgb_acid2_probe <rom.gbc> <frames> <out.ppm>
 * Mirrors run_testrom.c run_one: boot_anim 0, hardware AUTO, no boot ROM.
 * color_correction is forced OFF because the cgb-acid2 reference PNG was
 * produced with the (v<<3)|(v>>2) expansion (see README.md), which is
 * exactly what the core emits when colorCorrection == 0. */
#include "../core/gb.c"
#include <stdio.h>
#include <stdlib.h>

static uint8_t *readFile(const char *p, size_t *n) {
    FILE *f = fopen(p, "rb");
    if (!f) return NULL;
    fseek(f, 0, SEEK_END);
    long s = ftell(f);
    fseek(f, 0, SEEK_SET);
    uint8_t *b = malloc(s);
    if (fread(b, 1, s, f) != (size_t)s) { fclose(f); free(b); return NULL; }
    fclose(f);
    *n = (size_t)s;
    return b;
}

int main(int argc, char **argv) {
    if (argc < 4) { fprintf(stderr, "usage: %s <rom.gbc> <frames> <out.ppm>\n", argv[0]); return 2; }
    size_t n = 0;
    uint8_t *rom = readFile(argv[1], &n);
    if (!rom) { fprintf(stderr, "cannot read %s\n", argv[1]); return 1; }
    int frames = atoi(argv[2]);
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", 0); /* AUTO: CGB ROM -> CGB mode */
    emu_set_option("color_correction", 0);
    if (emu_load_rom(rom, (uint32_t)n) != 1) { fprintf(stderr, "emu_load_rom failed\n"); return 1; }
    emu_set_time(1700000000);
    printf("cgb=%d width=%d height=%d\n", g.cgb, emu_width(), emu_height());
    for (int i = 0; i < frames; i++) emu_run_frame();
    const uint32_t *fb = emu_framebuffer();
    FILE *f = fopen(argv[3], "wb");
    if (!f) { fprintf(stderr, "cannot write %s\n", argv[3]); return 1; }
    int w = emu_width(), h = emu_height();
    fprintf(f, "P6\n%d %d\n255\n", w, h);
    for (int i = 0; i < w * h; i++) {
        uint32_t p = fb[i];
        fputc((p >> 16) & 0xFF, f);
        fputc((p >> 8) & 0xFF, f);
        fputc(p & 0xFF, f);
    }
    fclose(f);
    printf("wrote %s after %d frames\n", argv[3], frames);
    return 0;
}
