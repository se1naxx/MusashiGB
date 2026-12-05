/* TAMA5 trace probe: run the ROM with scripted A presses and dump the
 * TAMA5 traffic (command executions + data reads) per frame.
 * Usage: probe_tama5_trace <rom> [sav|-] [frames]
 *   sav: path to a 32-byte .sav to load (or "-" for a fresh cart).
 * A is pressed for 3 frames at frames 300,360,420,480,540,600.
 * Compile with -DTAMA5_TRACE. The trace code in gb.c is temporary. */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include "../core/gb.c"

static uint32_t fbhash(void) {
    const uint32_t *fb = emu_framebuffer();
    int w = emu_width();
    int h = (w == 256) ? 224 : 144;
    uint32_t x = 2166136261u;
    for (int i = 0; i < w * h; i++) { x ^= fb[i]; x *= 16777619u; }
    return x;
}

static void print_ram(const char *tag) {
    printf("%s ram:", tag);
    for (int i = 0; i < 32; i++) printf(" %02X", g.ram[i]);
    printf("\n");
    fflush(stdout);
}

static void dump_ppm(int fr) {
    const uint32_t *fb = emu_framebuffer();
    int w = emu_width();
    int h = (w == 256) ? 224 : 144;
    char path[128];
    snprintf(path, sizeof path, "tests/tama5_trace_ppm/f%04d.ppm", fr);
    FILE *p = fopen(path, "wb");
    if (!p) return;
    fprintf(p, "P6\n%d %d\n255\n", w, h);
    for (int i = 0; i < w * h; i++) {
        uint32_t c = fb[i];
        uint8_t px[3] = {(uint8_t)(c >> 16), (uint8_t)(c >> 8), (uint8_t)c};
        fwrite(px, 1, 3, p);
    }
    fclose(p);
}

static void print_wram(int fr) {
    printf("F%-5d WRAM mode=%02X/%02X C5BA=%02X C5BB=%02X C5BC(day)=%02X C5BD(mon)=%02X C7B8=%02X C7B9=%02X C5D1=%02X C5CE=%02X C5D0=%02X C5CD=%02X\n",
           fr, emu_debug_read_raw(0xC0A6), emu_debug_read_raw(0xC0A7),
           emu_debug_read_raw(0xC5BA), emu_debug_read_raw(0xC5BB),
           emu_debug_read_raw(0xC5BC), emu_debug_read_raw(0xC5BD),
           emu_debug_read_raw(0xC7B8), emu_debug_read_raw(0xC7B9),
           emu_debug_read_raw(0xC5D1), emu_debug_read_raw(0xC5CE),
           emu_debug_read_raw(0xC5D0), emu_debug_read_raw(0xC5CD));
    printf("F%-5d WRAM pet(C71E..):", fr);
    for (int i = 0; i < 32; i++) printf(" %02X", emu_debug_read_raw((uint16_t)(0xC71E + i)));
    printf("\n");
    fflush(stdout);
}

int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    static uint8_t sav[256];
    FILE *f = fopen(argv[1], "rb");
    if (!f) { fprintf(stderr, "no rom\n"); return 1; }
    size_t n = fread(buf, 1, sizeof buf, f); fclose(f);
    int frames = argc > 3 ? atoi(argv[3]) : 900;
    emu_set_option("boot_anim", 0);
    emu_load_rom(buf, (uint32_t)n);
    if (argc > 2 && strcmp(argv[2], "-") != 0) {
        FILE *s = fopen(argv[2], "rb");
        if (!s) { fprintf(stderr, "no sav\n"); return 1; }
        size_t sn = fread(sav, 1, sizeof sav, s); fclose(s);
        printf("sav loaded: %zu bytes, sram_load=%d\n", sn, emu_sram_load(sav, (uint32_t)sn));
        print_ram("after load");
    } else {
        printf("fresh cart (no sav)\n");
        print_ram("after load");
    }
    uint8_t shadow[16] = {0};
    int lastCmd = -1, lastAddr = -1, lastData = 0, lastReg7 = -1;
    int pressFrames[] = {300, 360, 420, 480, 540, 600, 660, 720, 780, 840,
                          1200, 1500, 1800, 2400, 3000, 3300};
    int ppmFrames[] = {300, 360, 420, 480, 600, 900, 1200, 1800, 2400, 3000, 3600};
    for (int fr = 0; fr < frames; fr++) {
        /* scripted A presses */
        int press = 0;
        for (unsigned i = 0; i < sizeof pressFrames / sizeof pressFrames[0]; i++)
            if (fr >= pressFrames[i] && fr < pressFrames[i] + 3) press = 1;
        emu_set_input(press ? 0x10 : 0);
        emu_tama5_trace_clear();
        emu_run_frame();
        int cnt = emu_tama5_trace_count();
        int interesting = 0;
        /* Replay this frame's entries in order. */
        static uint8_t selreg = 0;
        for (int i = 0; i < cnt; i++) {
            uint16_t pc; uint8_t kind, reg, val, cmd, addr, bank;
            emu_tama5_trace_get(i, &pc, &kind, &reg, &val, &cmd, &addr, &bank);
            if (kind == 'C') { selreg = reg; continue; }
            if (kind == 'D') {
                shadow[selreg] = val;
                if (selreg == 7) {
                    int c = (shadow[6] >> 1) & 7;
                    int a = ((shadow[6] & 1) << 4) | (shadow[7] & 0x0F);
                    int data = ((shadow[5] & 0xF) << 4) | (shadow[4] & 0xF);
                    lastCmd = c; lastAddr = a; lastData = data; lastReg7 = shadow[7] & 0xF;
                    const char *cn = "?";
                    if (c == 0) cn = "RAM-WR"; else if (c == 1) cn = "RAM-RD";
                    else if (c == 2) cn = "CMD2"; else if (c == 3) cn = "CMD3";
                    else if (c == 4) cn = "RTC"; else if (c == 5) cn = "CMD5";
                    else if (c == 6) cn = "CMD6"; else cn = "CMD7";
                    if (c == 4) {
                        const char *pg = (lastReg7 == 0) ? "timer-WR" : (lastReg7 == 1) ? "timer-RD" :
                            (lastReg7 == 2) ? "alarm-WR" : (lastReg7 == 3) ? "alarm-RD" :
                            (lastReg7 == 4) ? "free0-WR" : (lastReg7 == 5) ? "free0-RD" :
                            (lastReg7 == 6) ? "free1-WR" : "free1-RD";
                        printf("F%-5d EXEC %s %s rtcReg=%d data=%02X (pc=%04X bank=%d)\n",
                               fr, cn, pg, shadow[4] & 0xF, data, pc, bank);
                    } else if (c == 2) {
                        const char *sub = "?";
                        if (a == 0) sub = "DISABLE_TIMER"; else if (a == 1) sub = "ENABLE_TIMER";
                        else if (a == 4) sub = "MINUTE_WRITE"; else if (a == 5) sub = "HOUR_WRITE";
                        else if (a == 6) sub = "MINUTE_READ"; else if (a == 7) sub = "HOUR_READ";
                        else if (a == 0x10) sub = "DISABLE_ALARM"; else if (a == 0x11) sub = "ENABLE_ALARM";
                        else if (a == 0x12) sub = "CHK-0x12";
                        printf("F%-5d EXEC CMD2 %-14s addr=%02X data=%02X (pc=%04X bank=%d)\n",
                               fr, sub, a, data, pc, bank);
                    } else {
                        printf("F%-5d EXEC %-6s addr=%02X data=%02X (pc=%04X bank=%d)\n",
                               fr, cn, a, data, pc, bank);
                    }
                    interesting++;
                }
                continue;
            }
            if (kind == 'R') {
                if (reg == 0x0C || reg == 0x0D) {
                    printf("F%-5d READ reg=%02X -> %X (lastCmd=%d addr=%02X data=%02X pc=%04X bank=%d)\n",
                           fr, reg, val & 0xF, lastCmd, lastAddr, lastData, pc, bank);
                    interesting++;
                }
                continue;
            }
        }
        if (fr % 60 == 0 || interesting) {
            printf("F%-5d fb=%08X ram7=%02X ram1=%02X ram10=%02X unk=%02X data=%02X events=%d\n",
                   fr, fbhash(), g.ram[7], g.ram[1], g.ram[10], g.tama5_unk, g.tama5_data, interesting);
            fflush(stdout);
        }
        if (fr % 120 == 0) print_wram(fr);
        for (unsigned i = 0; i < sizeof ppmFrames / sizeof ppmFrames[0]; i++)
            if (fr == ppmFrames[i]) dump_ppm(fr);
        (void)cnt;
    }
    print_ram("final");
    uint8_t out[256];
    uint32_t sn = emu_sram_save(out, sizeof out);
    printf("sram_save=%u bytes:", sn);
    for (uint32_t i = 0; i < sn; i++) printf(" %02X", out[i]);
    printf("\n");
    return 0;
}
