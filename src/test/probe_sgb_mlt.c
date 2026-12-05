/* Stage 5a SGB multiplayer probe: run sgb_mlt.gb with P1-P4 keys set
 * via emu_set_input upper bits and check the serial output, then unit
 * -check the MLT_REQ player-count remap rule directly.
 * usage: probe_sgb_mlt <rom> <hw> <frames>
 * Input: P1=$11 (Right+A), P2=$28 (Down+B), P3=$44 (Up+Select),
 * P4=$82 (Left+Start) -> emu_set_input(0x82442811).
 * Expected serial (19 bytes):
 *   2P: FF EE DE FE E7 DD | 1P off: FF |
 *   4P: FF EE DE FE E7 DD FD EB DB FC ED D7
 * Remap unit checks (sgbMltReq directly):
 *   4P cur=P4 + MLT_REQ 2P -> count=2, cur=P2 (3 & 1 = 1)
 *   1P cur=P1 + MLT_REQ 4P -> count=4, cur=P1 (always P1)
 *   2P cur=P2 + MLT_REQ 4P -> count=4, cur=P2 (1 & 3 = 1)
 *   4P cur=P3 + MLT_REQ 2P -> count=2, cur=P1 (2 & 1 = 0)
 * Exits 0 when everything passes, 1 otherwise. */
#include <stdio.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include "../core/gb.c"

static uint8_t buf[0x800000];

static int check_remap(int oldCount, int oldCur, int pkt1,
                       int expCount, int expCur, const char *name) {
    sgbMltCount = oldCount;
    sgbMltCur = oldCur;
    sgbPkt[1] = (uint8_t)pkt1;
    sgbMltReq();
    int ok = (sgbMltCount == expCount && sgbMltCur == expCur);
    printf("  remap %s: count %d->%d (exp %d), cur P%d->P%d (exp P%d) %s\n",
           name, oldCount, sgbMltCount, expCount,
           oldCur + 1, sgbMltCur + 1, expCur + 1, ok ? "OK" : "FAIL");
    return ok ? 0 : 1;
}

int main(int argc, char **argv) {
    if (argc < 4) {
        printf("usage: probe_sgb_mlt <rom> <hw> <frames>\n");
        return 1;
    }
    FILE *f = fopen(argv[1], "rb");
    if (!f) { printf("cannot open %s\n", argv[1]); return 1; }
    size_t romlen = fread(buf, 1, sizeof buf, f);
    fclose(f);
    int hw = atoi(argv[2]);
    int frames = atoi(argv[3]);

    static const uint8_t exp[19] = {
        0xFF, 0xEE, 0xDE, 0xFE, 0xE7, 0xDD, 0xFF,
        0xFF, 0xEE, 0xDE, 0xFE, 0xE7, 0xDD, 0xFD, 0xEB, 0xDB,
        0xFC, 0xED, 0xD7
    };
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", hw);
    emu_load_rom(buf, (uint32_t)romlen);
    emu_set_input(0x82442811u); /* P1=11 P2=28 P3=44 P4=82 */
    for (int fr = 0; fr < frames; fr++) emu_run_frame();
    int bad = 0;
    printf("serial len=%d (exp 19), sgb_dbg=%08X, count=%d cur=P%d\n",
           serialLen, emu_debug_sgb(), sgbMltCount, sgbMltCur + 1);
    if (serialLen != 19) bad = 1;
    for (int i = 0; i < 19 && i < serialLen; i++) {
        int ok = (uint8_t)serialLog[i] == exp[i];
        if (!ok) bad = 1;
        printf("  [%2d] got=%02X exp=%02X %s\n",
               i, (uint8_t)serialLog[i], exp[i], ok ? "OK" : "FAIL");
    }
    printf("ROM serial: %s\n", bad ? "FAIL" : "OK");

    printf("remap unit checks:\n");
    int bad2 = 0;
    bad2 |= check_remap(4, 3, 0x01, 2, 1, "4P/P4 -> 2P");
    bad2 |= check_remap(1, 0, 0x03, 4, 0, "1P/P1 -> 4P");
    bad2 |= check_remap(2, 1, 0x03, 4, 1, "2P/P2 -> 4P");
    bad2 |= check_remap(4, 2, 0x01, 2, 0, "4P/P3 -> 2P");
    printf("remap: %s\n", bad2 ? "FAIL" : "OK");

    int res = (bad || bad2) ? 1 : 0;
    printf(res ? "RESULT: FAIL\n" : "RESULT: PASS\n");
    return res;
}
