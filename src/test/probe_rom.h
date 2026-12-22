/* probe_rom.h — synthetic-ROM helpers shared by the test_*.c /
 * probe_*.c programs that build ROMs in memory (dedup trial
 * 2026-12-22). Include AFTER ../core/gb.c (unity build), though
 * nothing here needs the core.
 *
 *  - probe_nintendo_logo: the 48-byte header logo (Pan Docs),
 *    previously copied in mmm01_type_test and probe_mbc1m_bank0.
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

static const uint8_t probe_nintendo_logo[48] = {
    0xCE, 0xED, 0x66, 0x66, 0xCC, 0x0D, 0x00, 0x0B, 0x03, 0x73, 0x00, 0x83,
    0x00, 0x0C, 0x00, 0x0D, 0x00, 0x08, 0x11, 0x1F, 0x88, 0x89, 0x00, 0x0E,
    0xDC, 0xCC, 0x6E, 0xE6, 0xDD, 0xDD, 0xD9, 0x99, 0xBB, 0xBB, 0x67, 0x63,
    0x6E, 0x0E, 0xEC, 0xCC, 0xDD, 0xDC, 0x99, 0x9F, 0xBB, 0xB9, 0x33, 0x3E
};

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
