/* probe_ppm.h — PPM framebuffer dump variants for the probe_*.c
 * investigation programs (dedup trial 2026-12-22). Include AFTER
 * ../core/gb.c (unity build).
 *
 * This is separate from probe_common.h because several probes
 * define their own write_ppm and cannot include that header
 * (name collision); the variants here keep each probe's exact
 * header bytes and error behaviour instead of flattening them:
 *  - probe_ppm_space160_stderr: "P6 160 144 255\n", error to
 *    stderr (mev save_ppm).
 *  - probe_ppm_space160_silent: same header, silent error
 *    (demo_long / homebrew write_ppm).
 *  - probe_ppm_space_wh_silent: "P6 <w> <h> 255\n" with the
 *    core's current width/height, silent (cart_ext writePpm,
 *    run_testrom write_ppm).
 *  - probe_ppm_nl_wh_silent: "P6\n<w> <h>\n255\n", silent,
 *    returns 0 when the file cannot be opened so callers keep
 *    their log-only-on-success behaviour (tama5 dump_ppm; the
 *    path building and log line stay in each probe).
 * probe_common.h's write_ppm/write_ppm_pc ("P6\n160 144\n255\n"
 * plus a "wrote" log) are a different variant and stay there. */
#ifndef PROBE_PPM_H
#define PROBE_PPM_H

#include <stdio.h>
#include <stdint.h>

static inline int probe_ppm_write(const char *path, int w, int h,
                                  int nl_header, int err_stderr) {
    FILE *o = fopen(path, "wb");
    if (!o) {
        if (err_stderr) fprintf(stderr, "cannot write %s\n", path);
        return 0;
    }
    if (nl_header) fprintf(o, "P6\n%d %d\n255\n", w, h);
    else fprintf(o, "P6 %d %d 255\n", w, h);
    const uint32_t *fb = emu_framebuffer();
    for (int i = 0; i < w * h; i++) {
        uint8_t px[3] = { (uint8_t)(fb[i] >> 16), (uint8_t)(fb[i] >> 8),
                          (uint8_t)fb[i] };
        fwrite(px, 1, 3, o);
    }
    fclose(o);
    return 1;
}

static inline void probe_ppm_space160_stderr(const char *path) {
    probe_ppm_write(path, 160, 144, 0, 1);
}
static inline void probe_ppm_space160_silent(const char *path) {
    probe_ppm_write(path, 160, 144, 0, 0);
}
static inline void probe_ppm_space_wh_silent(const char *path) {
    probe_ppm_write(path, emu_width(), emu_height(), 0, 0);
}
static inline int probe_ppm_nl_wh_silent(const char *path, int w, int h) {
    return probe_ppm_write(path, w, h, 1, 0);
}

#endif /* PROBE_PPM_H */
