/* probe_load.h — shared ROM-file loading for the probe_*.c
 * investigation programs (dedup trial 2026-12-22).
 *
 * Only the fopen/fread/fclose mechanics are shared. Each probe
 * keeps its own error message, output stream and return code at
 * the call site, because those differ per probe and are part of
 * its recorded behaviour:
 *
 *   size_t n;
 *   if (!probe_read_file(argv[1], buf, sizeof buf, &n)) {
 *       printf("cannot open %s\n", argv[1]); return 1;
 *   }
 *
 * probe_read_file_unchecked is the variant some probes already
 * had: no fopen check at all. It is kept as-is (a missing file
 * crashes in fread exactly as before) rather than silently
 * "fixed" inside a dedup change; adding the check is a behaviour
 * change and belongs in its own decision.
 *
 * The 8 MiB buffer stays in each probe: its size (and the
 * truncation of larger files) is unchanged. */
#ifndef PROBE_LOAD_H
#define PROBE_LOAD_H

#include <stdio.h>
#include <stdint.h>
#include <stddef.h>
#include <stdlib.h>

static inline int probe_read_file(const char *path, uint8_t *buf,
                                  size_t cap, size_t *n) {
    FILE *f = fopen(path, "rb");
    if (!f) return 0;
    *n = fread(buf, 1, cap, f);
    fclose(f);
    return 1;
}

static inline size_t probe_read_file_unchecked(const char *path,
                                               uint8_t *buf, size_t cap) {
    FILE *f = fopen(path, "rb");
    size_t n = fread(buf, 1, cap, f);
    fclose(f);
    return n;
}

/* Whole-file malloc variant (probe_boot_logo / probe_cart_ext_test
 * readFile). reject_empty=1 is their form: empty file and malloc
 * failure both return NULL. reject_empty=0 is probe_cgb_acid2's
 * form: no empty check, no malloc check. The flag keeps the
 * variant instead of flattening it. */
static inline uint8_t *probe_read_file_malloc(const char *path,
                                              size_t *out_len,
                                              int reject_empty) {
    FILE *f = fopen(path, "rb");
    if (!f) return NULL;
    fseek(f, 0, SEEK_END);
    long n = ftell(f);
    fseek(f, 0, SEEK_SET);
    if (reject_empty && n <= 0) { fclose(f); return NULL; }
    uint8_t *buf = (uint8_t *)malloc((size_t)n);
    if (reject_empty && !buf) { fclose(f); return NULL; }
    if (fread(buf, 1, (size_t)n, f) != (size_t)n) { free(buf); fclose(f); return NULL; }
    fclose(f);
    *out_len = (size_t)n;
    return buf;
}

#endif /* PROBE_LOAD_H */
