/* Watchpoint fetch-exclusion probe: read watchpoints must fire on data
 * reads only, not on instruction fetch (opcode fetch in step() and
 * operand fetch via fetch()). ROM data-table reads (LD A,(HL) etc.)
 * must still fire. White-box: includes gb.c directly.
 * Usage: probe_wp_fetch <rom> (tobu.gb: entry $0100=NOP, $0101=JP $0150) */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include "../core/gb.c"

static int fails = 0;
#define CHECK(name, cond) do { \
    if (cond) printf("PASS %s\n", name); \
    else { printf("FAIL %s\n", name); fails++; } \
} while (0)

static uint8_t rombuf[0x800000];
static size_t romlen;

static void load(void) {
    emu_set_option("boot_anim", 0);
    emu_load_rom(rombuf, (uint32_t)romlen);
    dbgStop = 0;
}

static void clearAll(void) {
    /* Clear every WP/BP the probe may have set (exports, not statics). */
    emu_debug_wp_clear(0x0100); emu_debug_wp_clear(0x0102);
    emu_debug_wp_clear(0x0200); emu_debug_wp_clear(0xC000);
    emu_debug_bp_clear(0x0100); emu_debug_bp_clear(0x0101);
    dbgStop = 0;
}

int main(int argc, char **argv) {
    FILE *f = fopen(argv[1], "rb");
    if (!f) { fprintf(stderr, "no rom\n"); return 1; }
    romlen = fread(rombuf, 1, sizeof rombuf, f); fclose(f);

    /* 1. Opcode fetch must NOT fire a read WP on a code address. */
    load();
    emu_debug_wp_set(0x0100, 1);
    emu_run_frame();
    CHECK("1 fetch-opcode: read WP $0100 does not fire on NOP fetch", emu_debug_stop() == 0);
    clearAll();

    /* 2. Operand fetch must NOT fire a read WP on the operand byte. */
    load();
    emu_debug_wp_set(0x0102, 1); /* JP $0150 operand lo byte */
    emu_run_frame();
    CHECK("2 fetch-operand: read WP $0102 does not fire on JP operand fetch", emu_debug_stop() == 0);
    clearAll();

    /* 3. Data read of WRAM still fires a read WP. */
    load();
    emu_debug_wp_set(0xC000, 1);
    dbgStop = 0;
    (void)rd(0xC000);
    CHECK("3 data-read WRAM: read WP $C000 fires on rd()", emu_debug_stop() == (2 | (0xC000 << 8)));
    clearAll();

    /* 4. Data read of a ROM address still fires (ROM data-table watch). */
    load();
    emu_debug_wp_set(0x0200, 1);
    dbgStop = 0;
    (void)rd(0x0200);
    CHECK("4 data-read ROM: read WP $0200 fires on rd()", emu_debug_stop() == (2 | (0x0200 << 8)));
    clearAll();

    /* 5. fetch() itself must not fire; the same address read via rd() must. */
    load();
    emu_debug_wp_set(0x0200, 1);
    dbgStop = 0;
    g.pc = 0x0200;
    (void)fetch();
    CHECK("5a fetch(): read WP $0200 does not fire on fetch()", emu_debug_stop() == 0);
    dbgStop = 0;
    (void)rd(0x0200);
    CHECK("5b rd() after fetch(): read WP $0200 fires on rd()", emu_debug_stop() == (2 | (0x0200 << 8)));
    clearAll();

    /* 6. Write WP still fires on write. */
    load();
    emu_debug_wp_set(0xC000, 2);
    dbgStop = 0;
    wr(0xC000, 0x5A);
    CHECK("6 write WP: write WP $C000 fires on wr()", emu_debug_stop() == (3 | (0xC000 << 8)));
    clearAll();

    /* 7. Write-only WP ignores reads. */
    load();
    emu_debug_wp_set(0xC000, 2);
    dbgStop = 0;
    (void)rd(0xC000);
    CHECK("7 write-only WP ignores rd()", emu_debug_stop() == 0);
    clearAll();

    /* 8. Read-only WP ignores writes. */
    load();
    emu_debug_wp_set(0xC000, 1);
    dbgStop = 0;
    wr(0xC000, 0x5A);
    CHECK("8 read-only WP ignores wr()", emu_debug_stop() == 0);
    clearAll();

    /* 9. Breakpoint still stops exactly at its address. */
    load();
    emu_debug_bp_set(0x0100);
    emu_run_frame();
    CHECK("9 BP $0100 stops exactly (stop=1, PC=$0100)",
          emu_debug_stop() == (1 | (0x0100 << 8)) && g.pc == 0x0100);
    clearAll();

    /* 10. Resume from a BP steps exactly one instruction. */
    load();
    emu_debug_bp_set(0x0100);
    emu_debug_bp_set(0x0101);
    emu_run_frame();
    int stoppedAt0100 = (emu_debug_stop() == (1 | (0x0100 << 8)) && g.pc == 0x0100);
    int stepStop = emu_debug_step();
    CHECK("10 BP resume: run stops at $0100, step lands on $0101 BP",
          stoppedAt0100 && stepStop == (1 | (0x0101 << 8)) && g.pc == 0x0101);
    clearAll();

    /* 11. Host debug reads never fire a watchpoint. */
    load();
    emu_debug_wp_set(0xC000, 1);
    dbgStop = 0;
    (void)emu_debug_read(0xC000);
    (void)emu_debug_read_raw(0xC000);
    CHECK("11 host reads do not fire WP $C000", emu_debug_stop() == 0);
    clearAll();

    printf(fails ? "RESULT: %d FAILURES\n" : "RESULT: ALL PASS\n", fails);
    return fails != 0;
}
