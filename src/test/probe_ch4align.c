/* ch4Align boundedness probe (ch4align_fix).
 * Verifies the type-correct fix for the signed-int overflow of
 * g.ch4Align (int):
 *   g.ch4Align = (int)(((uint32_t)g.ch4Align + (uint32_t)acyc) & 0x3FFFFFFFu);
 * Only the low 2 bits are ever read (& 1 / & 2 / & 3), so the 30-bit
 * mask preserves all behaviour while keeping the counter bounded.
 * The addition must be unsigned: with the earlier one-line fix
 *   g.ch4Align = (g.ch4Align + acyc) & 0x3FFFFFFF;
 * the signed addition itself could overflow before the mask was
 * applied (e.g. a large value loaded from an old state save) --
 * still undefined behaviour. Unsigned addition is defined
 * (modulo 2^32), so the mask result is always well-defined.
 * Checks:
 *   1. sizeof(GB) == 274808 (struct layout unchanged).
 *   2. Near-INT_MAX: apuTick keeps ch4Align in [0, 0x3FFFFFFF] and the
 *      low-2-bit sequence matches unbounded (int64) arithmetic.
 *   3. Mask boundary: 0x3FFFFFFE + 2 -> 0, 0x3FFFFFFF + 2 -> 1.
 *   4. Double speed (acyc=1): same checks near INT_MAX.
 *   5. Long run: N apuTicks from 0 (~17 min of play = 1.074e9 ticks
 *      normal mode); final value == (2*N) & 0x3FFFFFFF, never out of range.
 *   6. Negative start (corrupted / old state value): apuTick
 *      normalises ch4Align into [0, 0x3FFFFFFF] and the sequence
 *      matches the uint32 model.
 * Usage: probe_ch4align <rom> [ticks]
 * Expected: all checks PASS.
 * UBSan: build with -fsanitize=undefined and run; no signed-overflow
 * report must appear (the old one-line fix DOES report one on the
 * near-INT_MAX input; see tests/ch4align_fix.md).
 */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include <limits.h>
#include "../core/gb.c"

static int fails = 0;
static int total = 0;
#define CHECK(name, cond) do { \
    total++; \
    printf("%-52s %s\n", (name), (cond) ? "PASS" : "FAIL"); \
    if (!(cond)) fails++; \
} while (0)

int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    FILE *f = fopen(argv[1], "rb");
    if (!f) { fprintf(stderr, "no rom\n"); return 1; }
    size_t n = fread(buf, 1, sizeof buf, f); fclose(f);
    long long ticks = argc > 2 ? atoll(argv[2]) : 1074000000LL;

    printf("sizeof(GB)=%zu (expect 274808)\n", sizeof(GB));
    CHECK("sizeof(GB) == 274808", sizeof(GB) == 274808);

    emu_load_rom(buf, (uint32_t)n);
    apuWrite(0xFF26, 0x80); /* APU power on; apuTick then runs the CH4 block */

    /* --- Test 2: near-INT_MAX, normal mode (rt=4, acyc=2) --- */
    {
        /* INT_MAX - 1 (0x7FFFFFFE): the first tick adds 2, so the OLD
           one-line fix overflows signed int here (0x7FFFFFFE + 2 =
           0x80000000); the unsigned fix must not. (INT_MAX - 5 would
           NOT overflow: 0x7FFFFFFA + 2 still fits, and the mask then
           keeps every later value in 30-bit range.) */
        int64_t start = (int64_t)INT_MAX - 1; /* 0x7FFFFFFE, &3 == 2 */
        g.ch4Align = (int)start;
        int ok = 1, okbits = 1;
        for (int k = 1; k <= 10; k++) {
            apuTick();
            int v = g.ch4Align;
            int64_t expect = (start + 2LL * k) & 0x3FFFFFFFLL;
            if (v < 0 || v > 0x3FFFFFFF) ok = 0;
            if (v != (int)expect) okbits = 0;
            if (k <= 3 || k == 10)
                printf("  near-max tick %2d: ch4Align=%d (0x%08X) expect=%lld &3=%d got&3=%d\n",
                       k, v, (unsigned)v, (long long)expect, (int)(expect & 3), v & 3);
        }
        CHECK("near-INT_MAX stays in [0, 0x3FFFFFFF]", ok);
        CHECK("near-INT_MAX low-2-bit sequence matches int64 model", okbits);
    }

    /* --- Test 3: mask boundary --- */
    {
        g.ch4Align = 0x3FFFFFFE;
        apuTick();
        printf("  boundary 0x3FFFFFFE + 2 -> %d (0x%08X)\n", g.ch4Align, (unsigned)g.ch4Align);
        CHECK("0x3FFFFFFE + 2 wraps to 0", g.ch4Align == 0);
        g.ch4Align = 0x3FFFFFFF;
        apuTick();
        printf("  boundary 0x3FFFFFFF + 2 -> %d (0x%08X)\n", g.ch4Align, (unsigned)g.ch4Align);
        CHECK("0x3FFFFFFF + 2 wraps to 1", g.ch4Align == 1);
    }

    /* --- Test 4: double speed (rt=2, acyc=1) near INT_MAX --- */
    {
        g.dbl = 1; rt = 2;
        /* INT_MAX (0x7FFFFFFF): the first tick adds 1, so the OLD
           one-line fix overflows signed int here; the unsigned fix
           must not. */
        int64_t start = (int64_t)INT_MAX; /* 0x7FFFFFFF, &3 == 3 */
        g.ch4Align = (int)start;
        int ok = 1, okbits = 1;
        for (int k = 1; k <= 6; k++) {
            apuTick();
            int v = g.ch4Align;
            int64_t expect = (start + 1LL * k) & 0x3FFFFFFFLL;
            if (v < 0 || v > 0x3FFFFFFF) ok = 0;
            if (v != (int)expect) okbits = 0;
        }
        printf("  dbl-speed after 6 ticks: ch4Align=%d (0x%08X)\n", g.ch4Align, (unsigned)g.ch4Align);
        CHECK("dbl-speed near-INT_MAX stays bounded", ok);
        CHECK("dbl-speed low-2-bit sequence matches int64 model", okbits);
        g.dbl = 0; rt = 4;
    }

    /* --- Test 5: long run from 0 (normal mode, acyc=2) --- */
    {
        g.ch4Align = 0;
        int maxv = 0, minv = 0x3FFFFFFF;
        for (long long i = 0; i < ticks; i++) {
            apuTick();
            if ((i & 0xFFFFFF) == 0) { /* spot-check every 16M ticks */
                if (g.ch4Align > maxv) maxv = g.ch4Align;
                if (g.ch4Align < minv) minv = g.ch4Align;
            }
        }
        int64_t expect = (2LL * ticks) & 0x3FFFFFFFLL;
        printf("  long run: %lld ticks, final ch4Align=%d expect=%lld, spot min=%d max=%d\n",
               ticks, g.ch4Align, (long long)expect, minv, maxv);
        CHECK("long run final value matches (2*ticks) & 0x3FFFFFFF", g.ch4Align == (int)expect);
        CHECK("long run stays in [0, 0x3FFFFFFF]", g.ch4Align >= 0 && g.ch4Align <= 0x3FFFFFFF && maxv <= 0x3FFFFFFF && minv >= 0);
    }

    /* --- Test 6: negative start (corrupted / old state value) --- */
    {
        int64_t start = -5;
        g.ch4Align = (int)start;
        int ok = 1, okbits = 1;
        for (int k = 1; k <= 6; k++) {
            apuTick();
            int v = g.ch4Align;
            int64_t expect = (start + 2LL * k) & 0x3FFFFFFFLL;
            if (v < 0 || v > 0x3FFFFFFF) ok = 0;
            if (v != (int)expect) okbits = 0;
            if (k <= 3)
                printf("  neg-start tick %2d: ch4Align=%d (0x%08X) expect=%lld\n",
                       k, v, (unsigned)v, (long long)expect);
        }
        CHECK("negative start stays in [0, 0x3FFFFFFF]", ok);
        CHECK("negative start matches uint32 model", okbits);
    }

    printf("ch4align: %d/%d PASS\n", total - fails, total);
    return fails ? 1 : 0;
}
