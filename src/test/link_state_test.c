/* link_state_test.c — a state saved in the middle of a serial transfer
 * must still finish that transfer after it is loaded.
 *
 * The "started" note to the host (linkStarted/linkOut) lives outside the
 * saved struct. Loading a mid-transfer state used to lose it: the core
 * finished the byte, but the host never knew a byte was on its way, so
 * the partner never received it (2026-12-27, Claude's measurement:
 * 145/145 mid-transfer states could not finish, 155/155 others could).
 * On load the core now says "started" again when the loaded game is in
 * the middle of an internal-clock transfer.
 *
 * Synthetic ROM, no external files. Build and run in src/test:
 *   cc -O2 -o link_state_test link_state_test.c -lm && ./link_state_test
 */
#include <stdio.h>
#include <string.h>
#include <stdint.h>
#include "../core/gb.c"

static uint8_t trom[0x8000];
static uint8_t state[1 << 22];
static int fails;

static void check(const char *name, int ok, long long got) {
    printf("%s %s (%lld)\n", ok ? "PASS" : "FAIL", name, got);
    if (!ok) fails++;
}

/* send $5A on the internal clock, wait, keep what came back at $C000 */
static void load(void) {
    static const uint8_t prog[] = {
        0x31, 0xFE, 0xFF,             /* ld sp,$FFFE */
        0xF3,                         /* di */
        0x3E, 0x5A, 0xE0, 0x01,       /* ld a,$5A / ldh [$01],a  (SB) */
        0x3E, 0x81, 0xE0, 0x02,       /* ld a,$81 / ldh [$02],a  (SC) */
        0xF0, 0x02, 0xE6, 0x80, 0x20, 0xFA, /* wait for SC bit 7 to clear */
        0xF0, 0x01, 0xEA, 0x00, 0xC0, /* ldh a,[$01] / ld [$C000],a */
        0x18, 0xFE                    /* jr $ */
    };
    memset(trom, 0, sizeof trom);
    trom[0x100] = 0x00; trom[0x101] = 0xC3; trom[0x102] = 0x50; trom[0x103] = 0x01;
    memcpy(trom + 0x150, prog, sizeof prog);
    emu_set_option("boot_anim", 0);
    emu_load_rom(trom, sizeof trom);
    emu_link_enable(1);
}

int main(void) {
    load();

    /* run until the transfer starts, then save in the middle of it */
    int f = 0;
    for (int i = 0; i < 1000 && !(f & 1); i++) f = emu_run_slice(64);
    check("transfer starts", (f & 1) && ((f >> 8) & 0xFF) == 0x5A, f);
    uint32_t n = emu_state_size();
    check("mid-transfer state saves", n <= sizeof state && emu_state_save(state, n), n);
    check("saved while SC bit 7 is set", (g.sc & 0x81) == 0x81 && g.serialTimer > 0,
          g.serialTimer);

    /* let this run finish, so the load below really goes back in time */
    emu_link_set_in(0x11);
    for (int i = 0; i < 1000 && !(f & 2); i++) f = emu_run_slice(64);
    check("first run finishes", (f & 2) != 0, f);
    for (int i = 0; i < 100; i++) emu_run_slice(64);
    check("first run received $11", emu_debug_read(0xC000) == 0x11, emu_debug_read(0xC000));

    /* load the mid-transfer state: the host must hear "started" again,
       with the same byte, before the transfer ends. It asks with
       emu_run_slice(0), which must report without running: when less
       than one slice is left, running first would let "started" and
       "done" arrive together, too late for the partner's byte
       (2026-12-27, Claude's two-core measurement). */
    check("mid-transfer state loads", emu_state_load(state, n), n);
    check("a negative slice says nothing and keeps the note",
          emu_run_slice(-1) == 0, emu_run_slice(-1));
    uint64_t cyclesBefore = g.cycles;
    f = emu_run_slice(0);
    check("started is said again after load, at 0 cycles",
          (f & 1) && !(f & 2) && ((f >> 8) & 0xFF) == 0x5A, f);
    check("asking at 0 cycles runs nothing", g.cycles == cyclesBefore,
          (long long)(g.cycles - cyclesBefore));
    f = emu_run_slice(0);
    check("the note is said only once", (f & 3) == 0, f);

    /* the host answers with the partner's byte; the transfer must end
       and deliver it, as if the state had never been loaded */
    emu_link_set_in(0xA5);
    for (int i = 0; i < 1000 && !(f & 2); i++) f = emu_run_slice(64);
    check("loaded transfer finishes", (f & 2) != 0, f);
    for (int i = 0; i < 100; i++) emu_run_slice(64);
    check("loaded run received $A5", emu_debug_read(0xC000) == 0xA5, emu_debug_read(0xC000));

    /* a state with no transfer in it says nothing on load */
    n = emu_state_size();
    check("quiet state saves", emu_state_save(state, n), n);
    check("quiet state loads", emu_state_load(state, n), n);
    f = 0;
    for (int i = 0; i < 10; i++) f |= emu_run_slice(64);
    check("no started/done from a quiet state", (f & 3) == 0, f);

    printf(fails ? "%d FAILED\n" : "ALL PASS\n", fails);
    return fails != 0;
}
