/* run_testrom.c — MusashiGB test runner (Phase 0, extended).
 *
 * Single mode (as before, verdict logic improved):
 *   run <rom> <maxframes> <out.ppm> [shademap [mealybug|acid2]]
 *   - verdict from serial text ("Passed"/"Failed"), Mooneye serial bytes
 *     (03 05 08 0D 15 22 = PASS, 0x42 x6 = FAIL), 0xDEB061 RAM marker
 *     (ram0 0x80 = running, 0x00 = PASS, else FAIL), or visible BG text
 *     ("Passed"/"Failed [#N]") as a fallback.
 *   - optional shade-map comparison (image suites): shademap is a raw
 *     23040-byte file, one shade 0..3 per pixel, row-major.
 *
 * Manifest mode:
 *   run manifest <manifest.tsv> <outdir> [--baseline <baseline.tsv>]
 *       [--romdir <dir>]
 *   - manifest TSV (one test per line, '#' = comment):
 *       name \t rom \t model \t frames \t suite \t judge \t expected
 *     model: AUTO | DMG | CGB        (header byte 0x143 override)
 *     judge: auto | image-mealybug | image-acid2
 *     expected: path to .shade file for image judges, '-' otherwise
 *   - path resolution (portable manifests, 2026-12-06):
 *       rom:      relative paths resolve against --romdir; when --romdir
 *                 is omitted they resolve against the directory holding
 *                 the manifest TSV. Absolute paths pass through unchanged.
 *       expected: relative paths resolve against the directory holding
 *                 the manifest TSV (the .shade files ship next to it in
 *                 tests/shademaps/). Absolute paths pass through unchanged.
 *     The bases are the manifest / romdir locations, never the current
 *     working directory, so the same command gives the same result
 *     from any cwd (with absolute --romdir / manifest paths).
 *   - prints one line per test, then totals. With --baseline, compares
 *     against name->verdict pairs and reports REGRESSION (baseline PASS
 *     now FAIL/NO-VERDICT) / IMPROVED (baseline FAIL now PASS).
 *     Exit code is 1 if any regression or any ROM is missing
 *     ("ROM not found" forces GATE: FAIL even without --baseline), else 0.
 *   - core is reset per ROM via emu_load_rom (memsets GB struct, serial).
 */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include "../core/gb.c"

#define W 160
#define H 144
#define TOTAL (W * H)

/* ---------------- verdict helpers ---------------- */

/* 1 = PASS, -1 = FAIL, 0 = no verdict yet. Checks serial + RAM marker. */
static int check_verdict(void) {
    const char *s = emu_serial_log();
    if (strstr(s, "Passed")) return 1;
    if (strstr(s, "Failed")) return -1;
    /* Mooneye serial: Fibonacci bytes = PASS, 0x42 x6 = FAIL. */
    if (serialLen >= 6) {
        static const uint8_t fib[6] = {3, 5, 8, 13, 21, 34};
        for (int off = 0; off + 6 <= serialLen; off++) {
            if (memcmp(serialLog + off, fib, 6) == 0) return 1;
            int all42 = 1;
            for (int i = 0; i < 6; i++)
                if ((uint8_t)serialLog[off + i] != 0x42) { all42 = 0; break; }
            if (all42) return -1;
        }
    }
    /* 0xDEB061 RAM marker (Blargg sound etc.): ram0 0x80 = running. */
    if (g.ram[1] == 0xDE && g.ram[2] == 0xB0 && g.ram[3] == 0x61 && g.ram[0] != 0x80)
        return g.ram[0] == 0 ? 1 : -1;
    return 0;
}

/* MEV1 evidence (tests/mev1/): if WRAM $C000 holds the "MEV1" magic, dump
 * the header, failure records and end snapshot to stderr (stdout stays a
 * clean TSV in manifest mode). No-op for non-MEV1 ROMs. */
static void dump_mev1(void) {
    const uint8_t *w = g.wram; /* WRAM $C000 == g.wram[0] */
    if (memcmp(w, "MEV1", 4) != 0) return;
    fprintf(stderr, "MEV1 suite=%d status=%d total=%d pass=%d fail=%d hw_model=0x%02X hw_speed=0x%02X\n",
            w[5], w[6], w[7], w[8], w[9], w[10], w[11]);
    int nfail = w[9]; if (nfail > 16) nfail = 16;
    for (int i = 0; i < nfail; i++) {
        const uint8_t *r = w + 0x10 + i * 14;
        uint16_t addr = r[2] | (r[3] << 8);
        uint32_t exp = r[4] | (r[5] << 8) | (r[6] << 16) | ((uint32_t)r[7] << 24);
        uint32_t act = r[8] | (r[9] << 8) | (r[10] << 16) | ((uint32_t)r[11] << 24);
        fprintf(stderr, "MEV1 record#%d: test=%d reason=0x%02X addr=$%04X exp=0x%08X act=0x%08X ly=%d div=0x%02X\n",
                i, r[0], r[1], addr, exp, act, r[12], r[13]);
    }
    fprintf(stderr, "MEV1 snapshot: LCDC=%02X STAT=%02X LY=%02X LYC=%02X DIV=%02X TIMA=%02X TAC=%02X IF=%02X IE=%02X SC=%02X SB=%02X KEY1=%02X\n",
            w[0xF0], w[0xF1], w[0xF2], w[0xF3], w[0xF4], w[0xF5], w[0xF6], w[0xF7],
            w[0xF8], w[0xF9], w[0xFA], w[0xFB]);
}

/* Decode the VISIBLE 20x18 BG text (honours SCY/SCX row/col scroll).
 * Returns 1 if "Passed" found, -1 if "Failed" found (failnum gets "#N"
 * when present), 0 otherwise. */
static int screen_verdict(char *failnum, size_t n) {
    int mapBase = (g.lcdc & 8) ? 0x1C00 : 0x1800;
    char flat[18 * 21 + 1];
    int k = 0;
    for (int r = 0; r < 18; r++) {
        int mrow = ((g.scy / 8) + r) % 32;
        for (int c = 0; c < 20; c++) {
            int mcol = ((g.scx / 8) + c) % 32;
            int t = g.vram[mapBase + mrow * 32 + mcol];
            flat[k++] = (t >= 0x20 && t < 0x7F) ? (char)t : ' ';
        }
        flat[k++] = '\n';
    }
    flat[k] = 0;
    if (strstr(flat, "Passed")) return 1;
    char *f = strstr(flat, "Failed");
    if (f) {
        if (failnum && n > 0) {
            failnum[0] = 0;
            char *h = strchr(f, '#');
            if (h) {
                size_t m = 0;
                failnum[m++] = '#';
                h++;
                while (*h >= '0' && *h <= '9' && m + 1 < n) failnum[m++] = *h++;
                failnum[m] = 0;
            }
        }
        return -1;
    }
    return 0;
}

/* First non-empty visible screen line, for NO-VERDICT diagnostics. */
static void screen_first_line(char *out, size_t n) {
    int mapBase = (g.lcdc & 8) ? 0x1C00 : 0x1800;
    out[0] = 0;
    for (int r = 0; r < 18; r++) {
        int mrow = ((g.scy / 8) + r) % 32;
        char line[21];
        int nonempty = 0;
        for (int c = 0; c < 20; c++) {
            int mcol = ((g.scx / 8) + c) % 32;
            int t = g.vram[mapBase + mrow * 32 + mcol];
            line[c] = (t >= 0x20 && t < 0x7F) ? (char)t : ' ';
            if (line[c] != ' ') nonempty = 1;
        }
        line[20] = 0;
        if (nonempty) {
            /* trim trailing spaces */
            int e = 20;
            while (e > 0 && line[e - 1] == ' ') line[--e] = 0;
            snprintf(out, n, "%s", line);
            return;
        }
    }
}

/* ---------------- image comparison ---------------- */

static const int DMG_PAL[4][3] = {{224,248,208},{136,192,112},{52,104,86},{8,24,32}};

static int shade_mealybug(uint32_t px) {
    int r = (px >> 16) & 255, gg = (px >> 8) & 255, b = px & 255;
    int best = 0, bd = 1 << 30;
    for (int i = 0; i < 4; i++) {
        int d = (r - DMG_PAL[i][0]) * (r - DMG_PAL[i][0])
              + (gg - DMG_PAL[i][1]) * (gg - DMG_PAL[i][1])
              + (b - DMG_PAL[i][2]) * (b - DMG_PAL[i][2]);
        if (d < bd) { bd = d; best = i; }
    }
    return best;
}

static int shade_acid2(uint32_t px) {
    int r = (px >> 16) & 255, gg = (px >> 8) & 255, b = px & 255;
    int lum = (r * 299 + gg * 587 + b * 114) / 1000;
    static const int L[4] = {255, 170, 85, 0};
    int best = 0, bd = 1 << 30;
    for (int i = 0; i < 4; i++) {
        int d = lum - L[i]; if (d < 0) d = -d;
        if (d < bd) { bd = d; best = i; }
    }
    return best;
}

/* Compare current framebuffer against a 23040-byte shade map.
 * kind: 0 = mealybug (RGB nearest), 1 = acid2 (luminance).
 * Returns diff pixel count, or -1 if the map cannot be loaded. */
static int compare_shades(const char *path, int kind) {
    FILE *f = fopen(path, "rb");
    if (!f) return -1;
    static uint8_t want[TOTAL];
    size_t n = fread(want, 1, TOTAL, f);
    fclose(f);
    if (n != TOTAL) return -1;
    const uint32_t *fb = emu_framebuffer();
    int diff = 0;
    for (int i = 0; i < TOTAL; i++) {
        int got = kind == 1 ? shade_acid2(fb[i]) : shade_mealybug(fb[i]);
        if (got != want[i]) diff++;
    }
    return diff;
}

static void write_ppm(const char *path) {
    const uint32_t *fb = emu_framebuffer();
    FILE *o = fopen(path, "wb");
    if (!o) return;
    /* Core Phase 8 Stage 3: the frame is 256x224 in SGB mode. */
    int w = emu_width(), h = emu_height();
    fprintf(o, "P6 %d %d 255\n", w, h);
    for (int i = 0; i < w * h; i++) {
        uint8_t p[3] = {fb[i] >> 16, fb[i] >> 8, fb[i]};
        fwrite(p, 1, 3, o);
    }
    fclose(o);
}

/* ---------------- one ROM run ---------------- */

typedef struct {
    const char *verdict; /* "PASS" / "FAIL" / "NO-VERDICT" */
    int frames;          /* frames run when verdict found (or maxframes) */
    char detail[256];    /* fail #N, diff count, screen line, ... */
} RunResult;

static int load_rom_file(const char *path, uint8_t *buf, size_t cap, int model) {
    FILE *f = fopen(path, "rb");
    if (!f) return 0;
    size_t n = fread(buf, 1, cap, f);
    fclose(f);
    if (n < 0x150) return 0;
    if (model == 1) buf[0x143] = 0;       /* DMG */
    else if (model == 2) buf[0x143] = 0x80; /* CGB */
    return (int)n;
}

/* Core Phase 7: per-test hardware model (design §5.4 method (b): the
 * manifest's model column only overrides the $0143 header byte, which
 * cannot distinguish DMG0/DMG/MGB/SGB (all $00). Map the boot test names
 * to their hardware so the per-hardware initial values are exercised.
 * Every other test runs as HW_AUTO (0). The value is set for every test
 * because hwSelect is a static global that persists across emu_load_rom. */
static int hw_for_test(const char *name) {
    if (strstr(name, "boot_hwio-dmg0") || strstr(name, "boot_div-dmg0")) return HW_DMG0;
    if (strstr(name, "boot_hwio-dmgABCmgb") || strstr(name, "boot_div-dmgABCmgb")) return HW_DMG;
    if (strstr(name, "boot_hwio-S") || strstr(name, "boot_div-S") || strstr(name, "boot_div2-S")) return HW_SGB;
    /* Core Phase 8: boot_regs-sgb2 must be checked before boot_regs-sgb
     * ("boot_regs-sgb" is a substring of "boot_regs-sgb2"). */
    if (strstr(name, "boot_regs-sgb2")) return HW_SGB2;
    if (strstr(name, "boot_regs-sgb")) return HW_SGB;
    /* Mooneye boot_regs/boot_hwio per-hardware initial values: each
     * boot_regs-* test only passes on its own hardware revision
     * (Pan Docs Power-Up Sequence). boot_regs-cgb / boot_hwio-C are a
     * DMG cartridge on CGB hardware (DMG-compatibility path).
     * unused_hwio-C is the same kind of test (DMG ROM, verified PASS
     * on CGB hardware, Pan Docs "pass: CGB" means DMG-compat mode):
     * it needs the same HW_CGB mapping, or the STD manifest runs it
     * on DMG hardware where real DMG also fails it.
     * boot_regs-A is the AGB test (no AGB hardware model) and stays
     * HW_AUTO, i.e. expected FAIL. */
    if (strstr(name, "boot_regs-dmg0")) return HW_DMG0;
    if (strstr(name, "boot_regs-mgb")) return HW_MGB;
    if (strstr(name, "boot_regs-cgb") || strstr(name, "boot_hwio-C") || strstr(name, "unused_hwio-C")) return HW_CGB;
    return HW_AUTO;
}

/* model: 0=AUTO, 1=DMG, 2=CGB. hw: GBHardware (0=AUTO, 1=DMG0, 2=DMG,
 * 3=MGB, 4=SGB, 5=SGB2, 6=CGB). judge: 0=auto, 1=image-mealybug, 2=image-acid2.
 * expected: shade-map path for image judges (NULL otherwise).
 * ppm_path: where to dump the final PPM (NULL to skip).
 * Runs the ROM and fills res. Returns 0 on success, -1 if ROM unreadable. */
static int run_one(const char *rompath, int model, int hw, int maxframes, int judge,
                   const char *expected, const char *ppm_path, RunResult *res) {
    static uint8_t buf[0x800000];
    int n = load_rom_file(rompath, buf, sizeof buf, model);
    if (!n) return -1;
    if (!getenv("BOOT")) emu_set_option("boot_anim", 0);
    emu_set_option("hardware", hw);
    emu_load_rom(buf, (uint32_t)n);
    emu_set_time(1700000000);
    res->frames = maxframes;
    res->detail[0] = 0;
    int v = 0;
    if (judge == 0) {
        for (int fr = 0; fr < maxframes; fr++) {
            emu_run_frame();
            v = check_verdict();
            if (v) { res->frames = fr + 1; break; }
        }
        /* let the screen settle so the final text is visible */
        for (int i = 0; i < 30; i++) emu_run_frame();
        if (!v) {
            char fn[16] = "";
            int sv = screen_verdict(fn, sizeof fn);
            if (sv == 1) { v = 1; snprintf(res->detail, sizeof res->detail, "screen=Passed"); }
            else if (sv == -1) { v = -1; snprintf(res->detail, sizeof res->detail, "screen=Failed%s", fn); }
        } else {
            /* cross-check against the visible screen text */
            char fn[16] = "";
            int sv = screen_verdict(fn, sizeof fn);
            if (sv == 1) snprintf(res->detail, sizeof res->detail, "screen=Passed");
            else if (sv == -1) snprintf(res->detail, sizeof res->detail, "screen=Failed%s", fn);
            else {
                /* serial/marker said something; note the failing code if any */
                if (v == -1 && g.ram[1] == 0xDE && g.ram[2] == 0xB0 && g.ram[3] == 0x61)
                    snprintf(res->detail, sizeof res->detail, "marker code=%d", g.ram[0]);
            }
        }
        if (!v) {
            char line[64];
            screen_first_line(line, sizeof line);
            snprintf(res->detail, sizeof res->detail, "screen-line=[%s]", line);
        }
    } else {
        for (int fr = 0; fr < maxframes; fr++) emu_run_frame();
        int kind = judge == 2 ? 1 : 0;
        int diff = expected ? compare_shades(expected, kind) : -1;
        if (diff < 0) {
            v = 0;
            snprintf(res->detail, sizeof res->detail, "no expected shade map");
        } else if (diff == 0) {
            v = 1;
            snprintf(res->detail, sizeof res->detail, "diff=0/%d", TOTAL);
        } else {
            v = -1;
            snprintf(res->detail, sizeof res->detail, "diff=%d/%d", diff, TOTAL);
        }
    }
    if (ppm_path) write_ppm(ppm_path);
    res->verdict = v == 1 ? "PASS" : v == -1 ? "FAIL" : "NO-VERDICT";
    dump_mev1();
    return 0;
}

/* ---------------- baseline (regression gate) ---------------- */

#define MAX_BASE 512
typedef struct { char name[128]; char verdict[16]; } BaseEntry;
static BaseEntry g_base[MAX_BASE];
static int g_nbase = 0;

static int load_baseline(const char *path) {
    FILE *f = fopen(path, "r");
    if (!f) return -1;
    char line[512];
    while (fgets(line, sizeof line, f)) {
        char *t = strtok(line, "\t\n");
        char *v = strtok(NULL, "\t\n");
        if (!t || !v || g_nbase >= MAX_BASE) continue;
        snprintf(g_base[g_nbase].name, sizeof g_base[g_nbase].name, "%s", t);
        snprintf(g_base[g_nbase].verdict, sizeof g_base[g_nbase].verdict, "%s", v);
        g_nbase++;
    }
    fclose(f);
    return 0;
}

static const char *baseline_verdict(const char *name) {
    for (int i = 0; i < g_nbase; i++)
        if (strcmp(g_base[i].name, name) == 0) return g_base[i].verdict;
    return NULL;
}

/* ---------------- manifest mode ---------------- */

static int model_code(const char *s) {
    if (!strcmp(s, "DMG")) return 1;
    if (!strcmp(s, "CGB")) return 2;
    return 0; /* AUTO */
}

static int judge_code(const char *s) {
    if (!strcmp(s, "image-mealybug")) return 1;
    if (!strcmp(s, "image-acid2")) return 2;
    return 0; /* auto */
}

/* Directory part of a path ("." when there is none). */
static void dir_of(const char *path, char *out, size_t outsz) {
    const char *slash = strrchr(path, '/');
    if (!slash) { snprintf(out, outsz, "."); return; }
    size_t n = (size_t)(slash - path);
    if (n == 0) n = 1; /* "/x" -> "/" */
    if (n >= outsz) n = outsz - 1;
    memcpy(out, path, n);
    out[n] = 0;
}

/* Resolve `path` against `base`: absolute paths pass through unchanged,
 * relative paths become "base/path". `base` is a manifest / romdir
 * location, never the current working directory. */
static void resolve_path(char *out, size_t outsz, const char *base, const char *path) {
    if (path[0] == '/') snprintf(out, outsz, "%s", path);
    else snprintf(out, outsz, "%s/%s", base, path);
}

static int run_manifest(const char *mpath, const char *outdir, const char *basepath, const char *romdir_arg) {
    FILE *f = fopen(mpath, "r");
    if (!f) { fprintf(stderr, "cannot open manifest %s\n", mpath); return 2; }
    if (basepath && load_baseline(basepath) != 0) {
        fprintf(stderr, "cannot open baseline %s\n", basepath);
        fclose(f);
        return 2;
    }
    /* rom base: --romdir, else the directory holding the manifest.
     * expected (.shade) base: always the manifest directory. */
    char manifest_dir[1024];
    dir_of(mpath, manifest_dir, sizeof manifest_dir);
    const char *romdir = romdir_arg ? romdir_arg : manifest_dir;
    char line[1024];
    int npass = 0, nfail = 0, nnov = 0, nrun = 0, nreg = 0, nimp = 0, nmissing = 0;
    printf("# name\tverdict\tframes\tdetail\n");
    while (fgets(line, sizeof line, f)) {
        if (line[0] == '#' || line[0] == '\n') continue;
        /* fields: name, rom, model, frames, suite, judge, expected */
        char *save = NULL;
        char *name = strtok_r(line, "\t\n", &save);
        char *rom = strtok_r(NULL, "\t\n", &save);
        char *model = strtok_r(NULL, "\t\n", &save);
        char *frames = strtok_r(NULL, "\t\n", &save);
        char *suite = strtok_r(NULL, "\t\n", &save);
        char *judge = strtok_r(NULL, "\t\n", &save);
        char *expected = strtok_r(NULL, "\t\n", &save);
        (void)suite;
        if (!name || !rom || !model || !frames || !judge) {
            fprintf(stderr, "bad manifest line: %s\n", line);
            continue;
        }
        int maxframes = atoi(frames);
        int jc = judge_code(judge);
        const char *exp = (expected && strcmp(expected, "-") != 0) ? expected : NULL;
        char rompath[1024], exppath[1024];
        resolve_path(rompath, sizeof rompath, romdir, rom);
        if (exp) resolve_path(exppath, sizeof exppath, manifest_dir, exp);
        char ppm[512];
        snprintf(ppm, sizeof ppm, "%s/%s.ppm", outdir, name);
        /* sanitize '/' in name for the ppm filename */
        for (char *p = ppm + strlen(outdir) + 1; *p; p++) if (*p == '/') *p = '_';
        RunResult res;
        if (run_one(rompath, model_code(model), hw_for_test(name), maxframes, jc, exp ? exppath : NULL, ppm, &res) != 0) {
            printf("%s\tNO-VERDICT\t0\tROM not found: %s\n", name, rompath);
            nnov++; nrun++; nmissing++;
            continue;
        }
        printf("%s\t%s\t%d\t%s\n", name, res.verdict, res.frames, res.detail);
        nrun++;
        if (!strcmp(res.verdict, "PASS")) npass++;
        else if (!strcmp(res.verdict, "FAIL")) nfail++;
        else nnov++;
        if (basepath) {
            const char *bv = baseline_verdict(name);
            if (bv) {
                if (!strcmp(bv, "PASS") && strcmp(res.verdict, "PASS") != 0) {
                    printf("REGRESSION\t%s\tbaseline=%s now=%s\n", name, bv, res.verdict);
                    nreg++;
                } else if (strcmp(bv, "PASS") != 0 && !strcmp(res.verdict, "PASS")) {
                    printf("IMPROVED\t%s\tbaseline=%s now=PASS\n", name, bv);
                    nimp++;
                }
            }
        }
        fflush(stdout);
    }
    fclose(f);
    printf("--- total=%d pass=%d fail=%d no-verdict=%d", nrun, npass, nfail, nnov);
    if (basepath) printf(" regressions=%d improved=%d", nreg, nimp);
    printf("\n");
    if (nmissing > 0) {
        printf("GATE: FAIL (%d ROM(s) not found)\n", nmissing);
        return 1;
    }
    if (basepath && nreg > 0) {
        printf("GATE: FAIL (%d regression(s))\n", nreg);
        return 1;
    }
    if (basepath) printf("GATE: PASS\n");
    return 0;
}

/* ---------------- main ---------------- */

int main(int argc, char **argv) {
    if (argc >= 2 && !strcmp(argv[1], "manifest")) {
        if (argc < 4) {
            fprintf(stderr, "usage: run manifest <manifest.tsv> <outdir> [--baseline <baseline.tsv>] [--romdir <dir>]\n");
            return 2;
        }
        const char *base = NULL, *romdir = NULL;
        for (int i = 4; i + 1 < argc; i++) {
            if (!strcmp(argv[i], "--baseline")) base = argv[i + 1];
            else if (!strcmp(argv[i], "--romdir")) romdir = argv[i + 1];
        }
        return run_manifest(argv[2], argv[3], base, romdir);
    }
    /* single mode: run <rom> <maxframes> <out.ppm> [shademap [mealybug|acid2]] */
    if (argc < 4) {
        fprintf(stderr, "usage: run <rom> <maxframes> <out.ppm> [shademap [mealybug|acid2]]\n"
                        "       run manifest <manifest.tsv> <outdir> [--baseline <baseline.tsv>] [--romdir <dir>]\n");
        return 2;
    }
    int jc = 0;
    const char *exp = NULL;
    if (argc >= 5) {
        jc = !strcmp(argv[5], "acid2") ? 2 : 1;
        exp = argv[4];
    }
    /* Core Phase 7: single-mode probe override (HARDWARE=0..6, like BOOT). */
    int hw = 0;
    const char *henv = getenv("HARDWARE");
    if (henv) hw = atoi(henv);
    RunResult res;
    if (run_one(argv[1], 0, hw, atoi(argv[2]), jc, exp, argv[3], &res) != 0) {
        puts("NOFILE");
        return 1;
    }
    printf("%-7s frames=%-5d %s\n", res.verdict, res.frames, res.detail);
    return 0;
}
