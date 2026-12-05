/* Probe 4: Robot Ponkotts real ROM - .sav round trip with 1 day 1 hour
   closed time (mirrors the huc3_test save check on the real cartridge). */
#include <stdio.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include "../core/gb.c"

static void h3mode(uint8_t m) { busWrite(0x0000, m); }
static int h3ready(void) { h3mode(0x0D); return busRead(0xA000) & 1; }
static int h3cmd(int c, int arg) {
    int n = 0;
    while (!h3ready()) if (++n > 100000) return -1;
    h3mode(0x0B); busWrite(0xA000, (uint8_t)((c << 4) | (arg & 0xF)));
    h3mode(0x0D); busWrite(0xA000, 0xFE);
    n = 0;
    while (!h3ready()) { emu_run_slice(64); if (++n > 100000) return -2; }
    h3mode(0x0C); return busRead(0xA000) & 0x7F;
}
static void h3setAddr(int a) { h3cmd(4, a & 0xF); h3cmd(5, (a >> 4) & 0xF); }
static int h3readNib(void) { return h3cmd(1, 0) & 0x0F; }
static int h3read3(int a) { h3setAddr(a); int v = h3readNib(); v |= h3readNib() << 4; v |= h3readNib() << 8; return v; }
static void h3write3(int a, int v) { h3setAddr(a); h3cmd(3, v & 0xF); h3cmd(3, (v >> 4) & 0xF); h3cmd(3, (v >> 8) & 0xF); }
static int h3minutes(void) { h3cmd(6, 0); return h3read3(0x00); }
static int h3days(void) { h3cmd(6, 0); return h3read3(0x03); }

int main(int argc, char **argv) {
    static uint8_t buf[0x800000];
    FILE *f = fopen(argv[1], "rb");
    if (!f) { printf("cannot open %s\n", argv[1]); return 1; }
    size_t n = fread(buf, 1, sizeof buf, f);
    fclose(f);
    emu_set_option("boot_anim", 0);
    emu_set_option("hardware", 0);
    emu_set_time(1764860000);
    if (!emu_load_rom(buf, (uint32_t)n)) { printf("load failed\n"); return 1; }
    printf("loaded: mbc=%d sram_size=%u\n", g.mbc, emu_sram_size());

    /* set 10:00 day 10 through the bus, then save */
    h3write3(0x00, 600); h3write3(0x03, 10); h3cmd(6, 1);
    printf("set time: min=%d day=%d (want 600 / 10)\n", h3minutes(), h3days());
    /* RAM marker in bank 2 */
    h3mode(0x0A); busWrite(0x4000, 2); busWrite(0xA000, 0x5A); busWrite(0xBFFF, 0xA5);
    static uint8_t sav[0x8000 + 4096];
    uint32_t sn = emu_sram_save(sav, sizeof sav);
    printf("sram_save: size=%u (want 33032)\n", sn);
    /* close for 1 day 1 hour, reload, load the save */
    emu_set_time(1764860000 + 86400 + 3600);
    if (!emu_load_rom(buf, (uint32_t)n)) { printf("reload failed\n"); return 1; }
    printf("sram_load: %d\n", emu_sram_load(sav, sn));
    h3mode(0x0A); busWrite(0x4000, 2);
    printf("RAM bank 2: A000=%02X BFFF=%02X (want 5A / A5)\n", busRead(0xA000), busRead(0xBFFF));
    int m = h3minutes(), d = h3days();
    printf("clock after 1 day 1 hour closed: min=%d day=%d (want 660 / 11)\n", m, d);
    int ok = (m >= 660 && m <= 661 && d == 11);
    printf("CLOSED-TIME CATCH-UP: %s\n", ok ? "PASS" : "FAIL");
    return ok ? 0 : 1;
}
