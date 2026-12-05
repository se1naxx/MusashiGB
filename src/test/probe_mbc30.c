/* probe_mbc30.c — MBC30 (MBC3 + 64 KiB RAM, e.g. Pokemon Crystal JP) probe.
 * Usage: probe_mbc30
 * MBC30 is detected as MBC3 + RTC + 64 KiB RAM (header $0149 = 0x05).
 * RAM banks 4-7 must behave as RAM; RTC registers (banks 8-C) must keep
 * working; a plain 32 KiB MBC3+RTC must keep banks 4-7 as open bus.
 * Prints CHECK lines; exit 0 iff all pass.
 */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include "../core/gb.c"

static int checks, fails;
#define CHECK(c, ...) do { checks++; if (!(c)) { fails++; printf("FAIL line %d: ", __LINE__); printf(__VA_ARGS__); printf("\n"); } } while (0)
#define OBS(...) do { printf("OBS   "); printf(__VA_ARGS__); printf("\n"); } while (0)

/* build a synthetic MBC3+TIMER+BATTERY ROM with the given RAM size code */
static void make_mbc3_rom(uint8_t *r, size_t n, int ramcode) {
    memset(r, 0, n);
    for (size_t b = 0; b < n / 0x4000; b++) {
        r[b * 0x4000 + 0x200] = (uint8_t)b;
        r[b * 0x4000 + 0x201] = (uint8_t)(b ^ 0xA5);
    }
    r[0x147] = 0x10; /* MBC3+TIMER+BATTERY */
    r[0x148] = 0x05; /* 2 MB ROM */
    r[0x149] = (uint8_t)ramcode;
}

static uint8_t rombuf[0x200000];
static uint8_t savbuf[0x10000 + 4096];

static void ram_bank(int b) { busWrite(0x4000, (uint8_t)b); }
static void ram_enable(void) { busWrite(0x0000, 0x0A); }
static void rtc_latch(void) { busWrite(0x6000, 0); busWrite(0x6000, 1); }

int main(void) {
    emu_set_option("boot_anim", 0);
    emu_set_time(1764860000);

    /* ---------- MBC30: 64 KiB RAM ---------- */
    make_mbc3_rom(rombuf, sizeof rombuf, 5);
    CHECK(emu_load_rom(rombuf, sizeof rombuf), "MBC30 load");
    OBS("MBC30: mbc=%d hasRtc=%d ramSize=%d battery=%d sram_size=%u",
        g.mbc, g.hasRtc, g.ramSize, g.battery, emu_sram_size());
    CHECK(g.mbc == 3 && g.hasRtc == 1 && g.battery == 1, "MBC30 detected as MBC3+RTC");
    CHECK(g.ramSize == 0x10000, "MBC30 ramSize 64 KiB, got %d", g.ramSize);
    CHECK(emu_sram_size() == 0x10000 + 48, "MBC30 .sav size 65584, got %u", emu_sram_size());
    ram_enable();

    /* M2: RAM banks 0-7 hold distinct markers (banks 4-7 are real RAM). */
    int bad = 0;
    for (int b = 0; b < 8; b++) {
        ram_bank(b);
        busWrite(0xA000, (uint8_t)(0x30 + b));
        busWrite(0xBFFF, (uint8_t)(0x90 + b));
    }
    for (int b = 0; b < 8; b++) {
        ram_bank(b);
        if (busRead(0xA000) != 0x30 + b || busRead(0xBFFF) != 0x90 + b) bad++;
    }
    CHECK(bad == 0, "MBC30 RAM banks 0-7: %d wrong", bad);

    /* M3: banks 4-7 do not alias banks 0-3. */
    ram_bank(4); busWrite(0xA000, 0xAA);
    ram_bank(0);
    CHECK(busRead(0xA000) == 0x30, "MBC30 bank 4 does not alias bank 0, got %02X", busRead(0xA000));
    ram_bank(5); busWrite(0xA000, 0xBB);
    ram_bank(1);
    CHECK(busRead(0xA000) == 0x31, "MBC30 bank 5 does not alias bank 1, got %02X", busRead(0xA000));
    ram_bank(4);
    CHECK(busRead(0xA000) == 0xAA, "MBC30 bank 4 keeps 0xAA, got %02X", busRead(0xA000));

    /* M4: RTC registers (banks 8-C) still work as the clock. */
    ram_bank(8); busWrite(0xA000, 0x12); /* seconds = 0x12 */
    ram_bank(9); busWrite(0xA000, 0x34); /* minutes = 0x34 */
    ram_bank(0x0A); busWrite(0xA000, 0x05); /* hours = 5 */
    ram_bank(0x0B); busWrite(0xA000, 0x17); /* day low = 0x17 */
    rtc_latch();
    ram_bank(8);
    CHECK(busRead(0xA000) == 0x12, "MBC30 RTC seconds 0x12, got %02X", busRead(0xA000));
    ram_bank(9);
    CHECK(busRead(0xA000) == 0x34, "MBC30 RTC minutes 0x34, got %02X", busRead(0xA000));
    ram_bank(0x0A);
    CHECK(busRead(0xA000) == 0x05, "MBC30 RTC hours 5, got %02X", busRead(0xA000));
    ram_bank(0x0B);
    CHECK(busRead(0xA000) == 0x17, "MBC30 RTC day low 0x17, got %02X", busRead(0xA000));
    /* banks D-F stay open bus. */
    ram_bank(0x0D);
    CHECK(busRead(0xA000) == 0xFF, "MBC30 bank D reads FF, got %02X", busRead(0xA000));
    ram_bank(0x0F);
    CHECK(busRead(0xA000) == 0xFF, "MBC30 bank F reads FF, got %02X", busRead(0xA000));
    /* writes to D-F are ignored (bank D must not alias bank 5). */
    ram_bank(0x0D); busWrite(0xA000, 0x77);
    ram_bank(5);
    CHECK(busRead(0xA000) == 0xBB, "MBC30 bank D write ignored (bank 5 keeps 0xBB), got %02X", busRead(0xA000));

    /* M5: .sav round trip keeps bank 5 data and the RTC. */
    ram_bank(5); busWrite(0xA000, 0x5A); busWrite(0xBFFF, 0xA5);
    ram_bank(7); busWrite(0xA000, 0x77);
    uint32_t n = emu_sram_save(savbuf, sizeof savbuf);
    CHECK(n == 0x10000 + 48, "MBC30 save size %u", n);
    CHECK(savbuf[5 * 0x2000] == 0x5A && savbuf[5 * 0x2000 + 0x1FFF] == 0xA5,
        "MBC30 save layout (bank 5 at 5*0x2000)");
    CHECK(savbuf[7 * 0x2000] == 0x77, "MBC30 save layout (bank 7 at 7*0x2000)");
    emu_set_time(1764860000 + 86400); /* closed for 1 day */
    CHECK(emu_load_rom(rombuf, sizeof rombuf), "MBC30 reload");
    CHECK(emu_sram_load(savbuf, n), "MBC30 sram load");
    ram_enable();
    ram_bank(5);
    CHECK(busRead(0xA000) == 0x5A && busRead(0xBFFF) == 0xA5,
        "MBC30 bank 5 survives .sav round trip, got %02X/%02X", busRead(0xA000), busRead(0xBFFF));
    ram_bank(7);
    CHECK(busRead(0xA000) == 0x77, "MBC30 bank 7 survives .sav round trip, got %02X", busRead(0xA000));
    rtc_latch();
    ram_bank(8);
    CHECK(busRead(0xA000) == 0x12, "MBC30 RTC seconds after 1 day closed (whole days keep seconds), got %02X", busRead(0xA000));
    ram_bank(0x0B);
    CHECK(busRead(0xA000) == 0x18, "MBC30 RTC day low after 1 day closed (0x17+1), got %02X", busRead(0xA000));

    /* M6: the clock still ticks while running. */
    ram_bank(8);
    int s0 = busRead(0xA000);
    for (int i = 0; i < 120; i++) emu_run_frame();
    rtc_latch();
    ram_bank(8);
    int s1 = busRead(0xA000);
    OBS("MBC30 RTC seconds before=%02X after 120F=%02X (want +1..+3)", s0, s1);
    CHECK(((s1 - s0) & 0x3F) >= 1 && ((s1 - s0) & 0x3F) <= 3,
        "MBC30 RTC ticks +1..+3s in 120F, got %02X -> %02X", s0, s1);

    /* ---------- plain MBC3+RTC: 32 KiB RAM (regression) ---------- */
    make_mbc3_rom(rombuf, sizeof rombuf, 3);
    CHECK(emu_load_rom(rombuf, sizeof rombuf), "plain MBC3 load");
    OBS("plain MBC3: mbc=%d hasRtc=%d ramSize=%d sram_size=%u",
        g.mbc, g.hasRtc, g.ramSize, emu_sram_size());
    CHECK(g.ramSize == 0x8000, "plain MBC3 ramSize 32 KiB, got %d", g.ramSize);
    CHECK(emu_sram_size() == 0x8000 + 48, "plain MBC3 .sav size 32816, got %u", emu_sram_size());
    ram_enable();
    ram_bank(0); busWrite(0xA000, 0x30);
    ram_bank(4);
    CHECK(busRead(0xA000) == 0xFF, "plain MBC3 bank 4 reads FF (open bus), got %02X", busRead(0xA000));
    busWrite(0xA000, 0x77);
    ram_bank(0);
    CHECK(busRead(0xA000) == 0x30, "plain MBC3 bank 4 write ignored, bank 0 still 0x30, got %02X", busRead(0xA000));
    ram_bank(7);
    CHECK(busRead(0xA000) == 0xFF, "plain MBC3 bank 7 reads FF (open bus), got %02X", busRead(0xA000));
    /* banks 0-3 and RTC still work on plain MBC3. */
    ram_bank(2); busWrite(0xA000, 0x32);
    ram_bank(2);
    CHECK(busRead(0xA000) == 0x32, "plain MBC3 bank 2 works, got %02X", busRead(0xA000));
    ram_bank(8); busWrite(0xA000, 0x2A);
    rtc_latch();
    ram_bank(8);
    CHECK(busRead(0xA000) == 0x2A, "plain MBC3 RTC seconds 0x2A, got %02X", busRead(0xA000));

    printf("MBC30: %d/%d checks passed\n", checks - fails, checks);
    return fails != 0;
}
