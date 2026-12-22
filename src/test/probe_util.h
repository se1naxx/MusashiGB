/* probe_util.h — small helpers that were byte-identical in two
 * or three probe_*.c investigation programs (dedup trial
 * 2026-12-22). Include AFTER ../core/gb.c (unity build);
 * mev_wait_done reads the core's WRAM directly, like the local
 * definitions it replaces.
 *
 *  - probe_fbhash: FNV-1a over the framebuffer at the core's
 *    current width, height 224 when width is 256 (SGB) else 144
 *    (tama5 menu/saveflow/trace fbhash).
 *  - probe_nz_count: non-zero byte count (sgb nz).
 *  - mev_press: set input once, hold `frames`, release, 3 idle
 *    frames (mev press; different from probe_common.h's
 *    probe_press, which sets input every frame and idles 20).
 *  - mev_wait_done: run until the MEV1 header status is 0 or 1
 *    (mev wait_done).
 *  - h3mode/h3ready/h3cmd/h3setAddr/h3readNib/h3read3: HuC3 bus
 *    protocol helpers, byte-identical in probe_huc3 and
 *    probe_huc3_save (huc3_test.c has the same protocol under
 *    different names and is left alone). */
#ifndef PROBE_UTIL_H
#define PROBE_UTIL_H

#include <stdint.h>
#include <stddef.h>
#include <string.h>

static inline uint32_t probe_fbhash(void) {
    const uint32_t *fb = emu_framebuffer();
    int w = emu_width();
    int h = (w == 256) ? 224 : 144;
    uint32_t x = 2166136261u;
    for (int i = 0; i < w * h; i++) { x ^= fb[i]; x *= 16777619u; }
    return x;
}

static inline int probe_nz_count(const void *p, size_t n) {
    const uint8_t *b = (const uint8_t *)p;
    int c = 0;
    for (size_t i = 0; i < n; i++) if (b[i]) c++;
    return c;
}

static inline void mev_press(uint32_t b, int frames) {
    emu_set_input(b);
    for (int i = 0; i < frames; i++) emu_run_frame();
    emu_set_input(0);
    for (int i = 0; i < 3; i++) emu_run_frame();
}

static inline int mev_wait_done(int maxframes) {
    for (int i = 0; i < maxframes; i++) {
        emu_run_frame();
        if (memcmp(g.wram, "MEV1", 4) == 0 && (g.wram[6] == 0 || g.wram[6] == 1))
            return 1;
    }
    return 0;
}

static inline void h3mode(uint8_t m) { busWrite(0x0000, m); }
static inline int h3ready(void) { h3mode(0x0D); return busRead(0xA000) & 1; }
static inline int h3cmd(int c, int arg) {
    int n = 0;
    while (!h3ready()) if (++n > 100000) return -1;
    h3mode(0x0B); busWrite(0xA000, (uint8_t)((c << 4) | (arg & 0xF)));
    h3mode(0x0D); busWrite(0xA000, 0xFE);
    n = 0;
    while (!h3ready()) { emu_run_slice(64); if (++n > 100000) return -2; }
    h3mode(0x0C); return busRead(0xA000) & 0x7F;
}
static inline void h3setAddr(int a) { h3cmd(4, a & 0xF); h3cmd(5, (a >> 4) & 0xF); }
static inline int h3readNib(void) { return h3cmd(1, 0) & 0x0F; }
static inline int h3read3(int a) { h3setAddr(a); int v = h3readNib(); v |= h3readNib() << 4; v |= h3readNib() << 8; return v; }

#endif /* PROBE_UTIL_H */
