/* link_slice_test.c — emu_run_slice() must keep real time.
 *
 * Link play runs two cores in 64-cycle slices. An instruction cannot stop
 * half way, so every slice ends a few cycles late; that overshoot has to be
 * taken off the next slice, or the game runs too fast (F-1 Race: +6.5%).
 * After a reset the clock goes back, and the first slice must not run until
 * it reaches the old target.
 *
 * Synthetic ROM, no external files. Build and run in src/test:
 *   cc -O2 -o link_slice_test link_slice_test.c -lm && ./link_slice_test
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

/* call/ret loop: 24 + 16 + 12 cycles, never lined up with 64 */
static void load(void) {
    static const uint8_t prog[] = { 0x31, 0xFE, 0xFF, 0xF3, 0xCD, 0x60, 0x01, 0x18, 0xFB };
    memset(trom, 0, sizeof trom);
    trom[0x100] = 0x00; trom[0x101] = 0xC3; trom[0x102] = 0x50; trom[0x103] = 0x01;
    memcpy(trom + 0x150, prog, sizeof prog);
    trom[0x160] = 0xC9;
    emu_set_option("boot_anim", 0);
    emu_load_rom(trom, sizeof trom);
}

static long long slices(int n, int len) {
    uint64_t a = g.cycles;
    for (int i = 0; i < n; i++) emu_run_slice(len);
    return (long long)(g.cycles - a);
}

int main(void) {
    static const int len[] = { 4, 16, 64, 456 };
    load();
    for (int i = 0; i < 4; i++) {
        char name[64];
        long long want = 100000LL * len[i], got = slices(100000, len[i]);
        snprintf(name, sizeof name, "100000 slices of %d stay on time", len[i]);
        check(name, got > want - 64 && got < want + 64, got - want);
    }

    /* the first slice after a reset is one slice, not the whole past session */
    emu_reset();
    long long got = slices(1, 64);
    check("first slice after a reset", got >= 64 && got < 128, got);

    /* the same after going back to an older state */
    uint32_t n = emu_state_size();
    int saved = n <= sizeof state && emu_state_save(state, n);
    slices(100000, 64);
    if (saved && emu_state_load(state, n)) {
        got = slices(1, 64);
        check("first slice after a state load", got >= 64 && got < 128, got);
    } else check("state save and load", 0, n);

    /* normal frames in between: no catching up, no skipped slice */
    for (int i = 0; i < 60; i++) emu_run_frame();
    got = slices(1, 64);
    check("first slice after normal frames", got >= 64 && got < 128, got);

    /* 0 cycles is a question only: the note is told once, and neither a
       debugger stop nor the pace of the slices is touched */
    uint64_t now = g.cycles, target = sliceTarget;
    dbgStop = 1; linkStarted = 1; linkOut = 0x5A;
    int r = emu_run_slice(0), again = emu_run_slice(0);
    check("0 cycles tells the note", (r & 3) == 1 && (r >> 8) == 0x5A, r);
    check("0 cycles tells it once", (again & 3) == 0, again);
    check("0 cycles leaves a debugger stop", dbgStop == 1, dbgStop);
    check("0 cycles leaves clock and pace", g.cycles == now && sliceTarget == target, (long long)(sliceTarget - target));
    sliceTarget = g.cycles - 100000; target = sliceTarget;
    emu_run_slice(0);
    check("0 cycles leaves an old pace too", sliceTarget == target, (long long)(sliceTarget - target));
    dbgStop = 0;

    printf(fails ? "%d FAILED\n" : "ALL PASS\n", fails);
    return fails != 0;
}
