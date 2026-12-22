/* probe_boot_screen.c — dump the boot logo screen mid-animation as PPM.
 * usage: probe_boot_screen <rom> <hw> <frames> <out.ppm>
 * hw: 0=AUTO 1=DMG 4=SGB 5=SGB2 6=CGB(forced? uses AUTO CGB for CGB carts)
 */
#include <stdio.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include "../core/gb.c"
#include "probe_load.h"
int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    size_t n;
    if (!probe_read_file(argv[1], buf, sizeof buf, &n)) { printf("cannot open %s\n", argv[1]); return 1; }
    int hw = atoi(argv[2]);
    int frames = atoi(argv[3]);
    emu_set_option("boot_anim", 1);
    emu_set_option("hardware", hw);
    emu_load_rom(buf, (uint32_t)n);
    for (int i = 0; i < frames; i++) emu_run_frame();
    int w = emu_width(), h = emu_height();
    const uint32_t *fb = emu_framebuffer();
    FILE *o = fopen(argv[4], "wb");
    fprintf(o, "P6\n%d %d\n255\n", w, h);
    for (int i = 0; i < w * h; i++) {
        uint32_t c = fb[i];
        uint8_t px[3] = {(uint8_t)(c >> 16), (uint8_t)(c >> 8), (uint8_t)c};
        fwrite(px, 1, 3, o);
    }
    fclose(o);
    printf("wrote %s %dx%d bootMode=%d\n", argv[4], w, h, g.bootMode);
    return 0;
}
