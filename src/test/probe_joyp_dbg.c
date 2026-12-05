/* Debug probe: check joypRead() after load + emu_set_input. */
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
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", 0);
    emu_load_rom(buf, (uint32_t)n);
    uint32_t buttons = argc > 2 ? (uint32_t)strtoul(argv[2], NULL, 0) : 0;
    emu_set_input(buttons);
    printf("after load+input: keys=%02X joypSel=%02X joypRead=%02X\n",
        g.keys, g.joypSel, joypRead());
    /* simulate the ROM's button read: write $10 (P15 select), then read */
    ioWrite(0xFF00, 0x10);
    printf("after write $10: joypSel=%02X joypRead=%02X (expect bit0=A, bit1=B)\n",
        g.joypSel, joypRead());
    ioWrite(0xFF00, 0x30);
    /* run a few frames and watch the ROM's progress */
    for (int fr = 0; fr < 5; fr++) {
        emu_run_frame();
        printf("frame %d: PC=%04X sgbMask=%d sgb_dbg=%08X\n",
            fr, emu_debug_pc(), sgbMask, emu_debug_sgb());
    }
    return 0;
}
