/* probe_rom.h — synthetic-ROM helpers shared by the test_*.c /
 * probe_*.c programs that build ROMs in memory (dedup trial
 * 2026-12-22). Include AFTER ../core/gb.c (unity build), though
 * nothing here needs the core.
 *
 *  - probe_fill_logo_area: fill the 48-byte header logo area
 *    ($0104-$0133) with a fixed generated pattern. No copy of the
 *    real logo bytes is kept in the tests: the core only compares
 *    logo areas within one ROM and rejects blank ones, so any
 *    non-uniform pattern that is the same in every header works.
 *  - probe_fix_header_checksum: store the $014D header checksum
 *    for the header at h (bytes $0134-$014C). The three spellings
 *    it replaces (uint8 wrap, int chk, 0-sum-25) are the same
 *    25-byte sum modulo 256.
 *  - probe_make_min_rom: minimal 32 KiB ROM, entry NOP + JP
 *    $0150, JR $ at $0150, ROM-only header. Title is copied as
 *    exactly 10 bytes at $0134, as the local make_rom copies did
 *    (an 11-char title loses its last character). Argument order
 *    is (rom, title, cgb_flag, sgb_flag) everywhere; the local
 *    copies disagreed on flag order, so call sites state it. */
#ifndef PROBE_ROM_H
#define PROBE_ROM_H

#include <stdint.h>
#include <string.h>

static inline void probe_fill_logo_area(uint8_t *h) {
    for (int i = 0; i < 48; i++) h[0x104 + i] = (uint8_t)(i * 37 + 11);
}

static inline void probe_fix_header_checksum(uint8_t *h) {
    int sum = 0;
    for (int i = 0x134; i <= 0x14C; i++) sum += h[i];
    h[0x14D] = (uint8_t)(0 - sum - 25);
}

static inline void probe_make_min_rom(uint8_t *rom, const char *title,
                                      int cgb_flag, int sgb_flag) {
    memset(rom, 0, 0x8000);
    rom[0x100] = 0x00;               /* NOP */
    rom[0x101] = 0xC3; rom[0x102] = 0x50; rom[0x103] = 0x01; /* JP $0150 */
    memcpy(&rom[0x134], title, 10);
    rom[0x143] = (uint8_t)cgb_flag;  /* CGB flag */
    rom[0x146] = (uint8_t)sgb_flag;  /* SGB flag */
    rom[0x147] = 0x00;               /* ROM only */
    rom[0x148] = 0x00;               /* 32 KiB */
    probe_fix_header_checksum(rom);
    rom[0x150] = 0x18; rom[0x151] = 0xFE; /* JR $ (infinite loop) */
}

#endif /* PROBE_ROM_H */
