/* probe_sgb_pal_dump.c — dump every SGB palette command's raw packet
 * bytes and the resulting sgbPal.
 * usage: probe_sgb_pal_dump <rom> <frames> [press_interval]
 * Runs in SGB mode, presses Start/A alternately (if interval given).
 * Logs PAL01/23/03/12 (cmd 00-03), PAL_SET (0A), PAL_TRN (0B) with
 * full 16-byte packet, then prints sgbPal[4][4] as RGB555 + RGB comps.
 */
#include <stdio.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include "../core/gb.c"

static void printPal(void) {
    for (int p = 0; p < 4; p++) {
        printf("  sgbPal[%d]:", p);
        for (int i = 0; i < 4; i++) {
            uint16_t c = sgbPal[p][i];
            int r = (c & 0x1F), g = (c >> 5) & 0x1F, b = (c >> 10) & 0x1F;
            printf(" %04X(R%02d G%02d B%02d)", c, r, g, b);
        }
        printf("\n");
    }
}

int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    FILE *f = fopen(argv[1], "rb");
    if (!f) { printf("cannot open %s\n", argv[1]); return 1; }
    size_t n = fread(buf, 1, sizeof buf, f);
    fclose(f);
    int maxframes = argc > 2 ? atoi(argv[2]) : 3600;
    int interval = argc > 3 ? atoi(argv[3]) : 0;
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", 4); /* SGB */
    emu_load_rom(buf, (uint32_t)n);
    int lastCount = 0;
    for (int fr = 0; fr < maxframes; fr++) {
        if (interval > 0) {
            int slot = (fr / interval) % 2;
            emu_set_input(((fr % interval) < 10) ? (slot == 0 ? 0x80 : 0x10) : 0);
        } else emu_set_input(0);
        emu_run_frame();
        uint32_t s = emu_debug_sgb();
        int cnt = (s >> 16) & 0xFF, cmd = s & 0xFF;
        if (cnt != lastCount) {
            if (cmd <= 0x03 || cmd == 0x0A || cmd == 0x0B || cmd == 0x15) {
                printf("frame %5d PAL cmd=%02X pkt=%d count=%d bytes:",
                    fr + 1, cmd, (s >> 8) & 0xFF, cnt);
                for (int i = 0; i < 16; i++) printf(" %02X", sgbPkt[i]);
                printf(" PC=%04X\n", emu_debug_pc());
                if (cmd == 0x0B || cmd == 0x15) {
                    /* dump the raw transfer bytes sgbVramTransfer sees now */
                    uint8_t buf[0x1000];
                    sgbVramTransfer(buf);
                    if (cmd == 0x0B) {
                        printf("  XFER sysPal[24..27] bytes 192..223:");
                        for (int i = 192; i < 224; i++) printf(" %02X", buf[i]);
                        printf("\n");
                    } else {
                        printf("  XFER ATF42 bytes 3780..3869:");
                        for (int i = 3780; i < 3870; i++) printf(" %02X", buf[i]);
                        printf("\n");
                    }
                } else printPal();
            }
            lastCount = cnt;
        }
    }
    printf("FINAL sgbPal:\n");
    printPal();
    printf("sgbAttr first 40 bytes: ");
    for (int i = 0; i < 40; i++) printf("%02X ", sgbAttr[i]);
    printf("\n");
    printf("sgbAtf non-zero files (of 45): ");
    for (int n = 0; n < 45; n++) {
        int nz = 0;
        for (int i = 0; i < 90; i++) if (sgbAtf[n][i]) nz++;
        if (nz) printf("%d(%d) ", n, nz);
    }
    printf("\nsgbAtf[42]: ");
    for (int i = 0; i < 90; i++) printf("%02X ", sgbAtf[42][i]);
    printf("\nsgbSysPal[24..27]:\n");
    for (int p = 24; p < 28; p++) {
        printf("  sysPal[%d]:", p);
        for (int c = 0; c < 4; c++) printf(" %04X", sgbSysPal[p][c]);
        printf("\n");
    }
    return 0;
}
