/* HuC3 unit test (header $0147 = $FE), driven through the cartridge bus.
   Build: cc -O1 -w -DGBC='"path/to/gb.c"' -o huc3_test huc3_test.c && ./huc3_test
   Spec: Pan Docs "HuC-3" (gbdev.io/pandocs/HuC3.html). Hardware facts only.
   Register modes are compared on bits 6-0 (D7 is not connected: bit 7 reads
   open bus, writes ignore it). The .sav trailer format is left to the
   implementation; only emu_sram_save/emu_sram_load round trips are checked. */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#ifndef GBC
#define GBC "../gb.c"
#endif
#include GBC

static int fails, checks;
#define CHECK(c, ...) do { checks++; if (!(c)) { fails++; printf("FAIL line %d: ", __LINE__); printf(__VA_ARGS__); printf("\n"); } } while (0)

static void mode(uint8_t m) { busWrite(0x0000, m); }
static int ready(void) { mode(0x0D); return busRead(0xA000) & 1; }
/* one command: wait ready, write cmd|arg, request execution, wait ready, read response */
static int cmd(int c, int arg) {
    int n = 0;
    while (!ready()) if (++n > 100000) return -1;
    mode(0x0B); busWrite(0xA000, (uint8_t)((c << 4) | (arg & 0xF)));
    mode(0x0D); busWrite(0xA000, 0xFE);
    n = 0;
    while (!ready()) { emu_run_slice(64); if (++n > 100000) return -2; }
    mode(0x0C); return busRead(0xA000) & 0x7F;
}
static void setAddr(int a) { cmd(4, a & 0xF); cmd(5, (a >> 4) & 0xF); }
static int readNib(void) { return cmd(1, 0) & 0x0F; }
static int read3(int a) { setAddr(a); int v = readNib(); v |= readNib() << 4; v |= readNib() << 8; return v; }
static void write3(int a, int v) { setAddr(a); cmd(3, v & 0xF); cmd(3, (v >> 4) & 0xF); cmd(3, (v >> 8) & 0xF); }
static int minutes(void) { cmd(6, 0); return read3(0x00); }       /* copy current time to $00-06, read minutes */
static int days(void) { cmd(6, 0); return read3(0x03); }

int main(void) {
    static uint8_t r[0x100000];
    for (int b = 0; b < 64; b++) { r[b * 0x4000 + 0x200] = (uint8_t)b; r[b * 0x4000 + 0x201] = (uint8_t)(b ^ 0xA5); }
    r[0x147] = 0xFE; r[0x148] = 5; r[0x149] = 3;
    emu_set_time(1764860000);
    CHECK(emu_load_rom(r, sizeof r), "load");
    CHECK(emu_sram_size() >= 0x8000, "sram size %u (want >= 32768)", emu_sram_size());

    /* ROM banking: 7 bits, bank 0 maps 0 (as on MBC5), $6000 ignored */
    int bad = 0;
    for (int b = 63; b >= 0; b--) { busWrite(0x2000, (uint8_t)b); if (busRead(0x4200) != b || busRead(0x4201) != (uint8_t)(b ^ 0xA5)) bad++; }
    CHECK(bad == 0, "ROM banking: %d of 64 banks wrong", bad);
    busWrite(0x2000, 0); CHECK(busRead(0x4200) == 0, "bank 0 -> %d (want 0)", busRead(0x4200));
    busWrite(0x2000, 0x80 | 5); CHECK(busRead(0x4200) == 5, "bit 7 of the bank must be ignored, got %d", busRead(0x4200));
    busWrite(0x6000, 1); busWrite(0x2000, 0x21); CHECK(busRead(0x4200) == 0x21 && busRead(0x0200) == 0, "$6000 must be ignored");

    /* RAM: mode $A read/write, mode $0 read-only, 4 banks */
    mode(0x0A);
    for (int b = 0; b < 4; b++) { busWrite(0x4000, (uint8_t)b); busWrite(0xA000, (uint8_t)(0x30 + b)); busWrite(0xBFFF, (uint8_t)(0x90 + b)); }
    bad = 0;
    for (int b = 0; b < 4; b++) { busWrite(0x4000, (uint8_t)b); if (busRead(0xA000) != 0x30 + b || busRead(0xBFFF) != 0x90 + b) bad++; }
    CHECK(bad == 0, "RAM banks: %d of 4 wrong", bad);
    busWrite(0x4000, 2); mode(0x00);
    CHECK(busRead(0xA000) == 0x32, "mode 0 must read RAM, got %02X", busRead(0xA000));
    busWrite(0xA000, 0x77);
    mode(0x0A); CHECK(busRead(0xA000) == 0x32, "mode 0 must not write RAM, got %02X", busRead(0xA000));

    /* invalid mode: reads open bus ($FF), writes ignored */
    mode(0x01); CHECK(busRead(0xA000) == 0xFF, "mode 1 read %02X (want FF)", busRead(0xA000));
    busWrite(0xA000, 0x11); mode(0x0A); CHECK(busRead(0xA000) == 0x32, "mode 1 write leaked into RAM");

    /* RTC protocol: ready, status command, echo of the command in mode $C */
    CHECK(ready() == 1, "semaphore not ready after load");
    int st = cmd(6, 2);
    CHECK((st & 0x0F) == 1, "status (cmd 6 arg 2) = %X (want 1; games will not start otherwise)", st & 0x0F);
    CHECK(((st >> 4) & 7) == 6, "mode C bits 6-4 must echo the command (6), got %d", (st >> 4) & 7);

    /* write a time through $00-05 + cmd 6/1, read it back through cmd 6/0 */
    write3(0x00, 1439); write3(0x03, 300);       /* 23:59, day 300 */
    cmd(6, 1);
    CHECK(minutes() == 1439 && days() == 300, "set time: got min %d day %d (want 1439 / 300)", minutes(), days());
    /* the nibble address auto-increments on read and write */
    setAddr(0x40); cmd(3, 0xA); cmd(3, 0x5); setAddr(0x40);
    int n0 = readNib(), n1 = readNib();
    CHECK(n0 == 0xA && n1 == 0x5, "scratch nibbles %X %X (want A 5)", n0, n1);

    /* emulated time: 61 s -> the minute counter rolls 1439 -> 0 and the day advances */
    for (int i = 0; i < 61 * 60; i++) emu_run_frame();
    int m = minutes(), d = days();
    CHECK(m == 0 && d == 301, "after 61 s at 23:59: min %d day %d (want 0 / 301)", m, d);

    /* IR mode: no IR hardware -> reads with the LSB = 0 (no light), writes do not touch RAM */
    mode(0x0E); busWrite(0xA000, 1);
    CHECK((busRead(0xA000) & 1) == 0, "IR read LSB %d (want 0)", busRead(0xA000) & 1);
    mode(0x0A); busWrite(0x4000, 2); CHECK(busRead(0xA000) == 0x32, "IR write leaked into RAM");

    /* .sav round trip: RAM and clock survive; host time while closed is added */
    write3(0x00, 600); write3(0x03, 10); cmd(6, 1);   /* 10:00, day 10 */
    static uint8_t sav[0x8000 + 4096]; /* room for any RTC trailer */
    uint32_t n = emu_sram_save(sav, sizeof sav);
    CHECK(n >= 0x8000, "save size %u", n);
    CHECK(sav[2 * 0x2000] == 0x32 && sav[3 * 0x2000 + 0x1FFF] == 0x93, "save layout (bank b at b*0x2000)");
    emu_set_time(1764860000 + 86400 + 3600);   /* closed for 1 day 1 hour */
    CHECK(emu_load_rom(r, sizeof r), "reload");
    CHECK(emu_sram_load(sav, n), "sram load");
    mode(0x0A); busWrite(0x4000, 3);
    CHECK(busRead(0xBFFF) == 0x93, "RAM after .sav load: %02X", busRead(0xBFFF));
    m = minutes(); d = days();
    CHECK(d == 11 && m >= 660 && m <= 661, "clock after 1 day 1 hour closed: min %d day %d (want 660 / 11)", m, d);

    printf("HuC3: %d/%d checks passed\n", checks - fails, checks);
    return fails != 0;
}
