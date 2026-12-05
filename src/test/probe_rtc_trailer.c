/* RTC dump receiver end-to-end check: a .sav built exactly as
   dumpRTCTrailer() builds it (48-byte MBC3 trailer, host side) must
   restore the clock when loaded into the core (emu_sram_load +
   rtcCatchUp). Build: cc -O1 -w -DGBC='"../core/gb.c"' -o probe_rtc_trailer probe_rtc_trailer.c && ./probe_rtc_trailer */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#ifndef GBC
#define GBC "../core/gb.c"
#endif
#include GBC

static int fails, checks;
#define CHECK(c, ...) do { checks++; if (!(c)) { fails++; printf("FAIL line %d: ", __LINE__); printf(__VA_ARGS__); printf("\n"); } } while (0)

static void put32le(uint8_t *p, uint32_t v) { p[0] = (uint8_t)v; p[1] = (uint8_t)(v >> 8); p[2] = (uint8_t)(v >> 16); p[3] = (uint8_t)(v >> 24); }

static int rtcReg(int r) {
    busWrite(0x6000, 0); busWrite(0x6000, 1); /* latch rtc -> rtcL */
    busWrite(0x4000, (uint8_t)(0x08 + r));
    return busRead(0xA000);
}

int main(void) {
    static uint8_t r[0x100000];
    r[0x147] = 0x10; r[0x148] = 5; r[0x149] = 3; /* MBC3+TIMER+RAM+BATTERY, 1MB, 32KB RAM */
    emu_set_time(1764860000);
    CHECK(emu_load_rom(r, sizeof r), "load");
    busWrite(0x0000, 0x0A); /* RAM/RTC enable, like the firmware does */
    CHECK(emu_sram_size() == 0x8000 + 48, "sram size %u (want 32816)", emu_sram_size());
    static uint8_t sav[0x8000 + 48];
    memset(sav, 0, sizeof sav);
    sav[0x1234] = 0x5A; /* RAM marker */
    /* trailer exactly as dumpRTCTrailer builds it: 23:59:45, day 300,
       rtcTime = now - 3600 (closed 1 hour) */
    uint8_t rtc5[5] = {45, 59, 23, 0x2C, 0x01};
    for (int i = 0; i < 5; i++) { put32le(sav + 0x8000 + i * 4, rtc5[i]); put32le(sav + 0x8000 + 20 + i * 4, rtc5[i]); }
    int64_t t = 1764860000 - 3600;
    put32le(sav + 0x8000 + 40, (uint32_t)t);
    put32le(sav + 0x8000 + 44, (uint32_t)(t >> 32));
    CHECK(emu_sram_load(sav, sizeof sav), "sram load");
    busWrite(0x4000, 0); /* RAM bank 0 */
    CHECK(busRead(0xB234) == 0x5A, "ram marker %02X (want 5A)", busRead(0xB234));
    /* 1 hour of catch-up: 23:59:45 + 3600s = 00:59:45 next day */
    CHECK(rtcReg(0) == 45, "sec %d (want 45)", rtcReg(0));
    CHECK(rtcReg(1) == 59, "min %d (want 59)", rtcReg(1));
    CHECK(rtcReg(2) == 0, "hour %d (want 0)", rtcReg(2));
    CHECK(rtcReg(3) == 0x2D, "day low %02X (want 2D)", rtcReg(3));
    CHECK(rtcReg(4) == 0x01, "day high %02X (want 01)", rtcReg(4));
    printf("RTC dump trailer: %d/%d checks passed\n", checks - fails, checks);
    return fails != 0;
}
