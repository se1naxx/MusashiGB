/* probe_common.h — shared helpers for the probe_*.c investigation
 * programs (dedup trial 2026-12-21). Include AFTER ../core/gb.c
 * (unity build), like the definitions this replaces.
 *
 * The variants are kept, not flattened, because they are part of
 * each probe's recorded behaviour:
 *  - write_ppm logs "wrote <path>", write_ppm_pc also logs the PC
 *    (the CCA probes). PPM header bytes are the majority form
 *    "P6\n160 144\n255\n" both ways.
 *  - probe_press is the CCA form: hold for `frames`, release, then 20
 *    idle frames. The mev probes' press (3 idle frames, input set
 *    once) and probe_rtc3test's press(buttons) stay local.
 *  - run_frames releases the input at the end; run_frames_keep
 *    does not (HuC3 / rtc3 probes rely on the held state).
 * Scenario bodies stay in each probe file: they are investigation
 * records, and frame timing differences change results. */
#ifndef PROBE_COMMON_H
#define PROBE_COMMON_H

static inline void probe_ppm(const char *path, int with_pc) {
    const uint32_t *fb = emu_framebuffer();
    FILE *f = fopen(path, "wb");
    if (!f) { printf("cannot write %s\n", path); return; }
    fprintf(f, "P6\n160 144\n255\n");
    for (int i = 0; i < 160 * 144; i++) {
        uint32_t p = fb[i];
        uint8_t px[3] = { (uint8_t)(p >> 16), (uint8_t)(p >> 8), (uint8_t)p };
        fwrite(px, 1, 3, f);
    }
    fclose(f);
    if (with_pc) printf("wrote %s PC=%04X\n", path, emu_debug_pc());
    else printf("wrote %s\n", path);
}
static inline void write_ppm(const char *path) { probe_ppm(path, 0); }
static inline void write_ppm_pc(const char *path) { probe_ppm(path, 1); }

static inline void probe_press(uint32_t keys, int frames) {
    for (int i = 0; i < frames; i++) { emu_set_input(keys); emu_run_frame(); }
    emu_set_input(0);
    for (int i = 0; i < 20; i++) { emu_set_input(0); emu_run_frame(); }
}

static inline void run_frames(int n, uint32_t keys) {
    for (int i = 0; i < n; i++) { emu_set_input(keys); emu_run_frame(); }
    emu_set_input(0);
}
static inline void run_frames_keep(int n, uint32_t buttons) {
    for (int fr = 0; fr < n; fr++) { emu_set_input(buttons); emu_run_frame(); }
}

#endif /* PROBE_COMMON_H */
