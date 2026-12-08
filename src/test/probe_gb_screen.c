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
    int maxframes = argc > 2 ? atoi(argv[2]) : 3600;
    int interval = argc > 3 ? atoi(argv[3]) : 300;
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", 4);
    emu_load_rom(buf, (uint32_t)n);
    for (int fr = 0; fr < maxframes; fr++) {
        int slot = (fr / interval) % 2;
        emu_set_input(((fr % interval) < 10) ? (slot == 0 ? 0x80 : 0x10) : 0);
        emu_run_frame();
    }
    const uint32_t *fb = emu_framebuffer();
    int w = emu_width();
    printf("sgbMask=%d size=%dx%d\n", sgbMask, w, emu_height());
    /* sample GB screen centre (offset 48,40) and border */
    int pts[][2] = {{48+80,40+72},{48+10,40+10},{48+150,40+130},{48+80,40+20},{10,10},{128,10}};
    for (int i = 0; i < 6; i++) {
        int x = pts[i][0], y = pts[i][1];
        printf("(%3d,%3d) #%06X\n", x, y, fb[y*w+x] & 0xFFFFFF);
    }
    /* count distinct colours in GB screen */
    int seen[256] = {0};
    /* simple: count non-black pixels in GB screen */
    int nonblack = 0, total = 0;
    for (int y = 40; y < 184; y++) for (int x = 48; x < 208; x++) {
        total++;
        if ((fb[y*w+x] & 0xFFFFFF) != 0) nonblack++;
    }
    printf("GB screen non-black %d/%d\n", nonblack, total);
    return 0;
}
