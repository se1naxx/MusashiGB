# MEV1 — MusashiGB Evidence v1

性格悪く、正確に。可愛くて優しいのはムサシの見た目だけで、テストの中身は意地悪でいい。

MEV1 is a small suite of original test ROMs that record *evidence* (not just
pass/fail) for how MusashiGB differs from real hardware. Each ROM writes a
256-byte evidence block to WRAM `$C000-$C0FF` and prints a one-line summary
over the serial port. The runner (`src/test/run_testrom.c`) dumps the block
to stderr whenever it sees the `MEV1` magic.

## Format (WRAM $C000-$C0FF, 256 bytes)

| Range | Size | Contents |
|---|---|---|
| `$C000-$C00F` | 16 B | Header: magic `"MEV1"`, ver (`0x01`), suite_id, status (`0x00` PASS / `0x01` FAIL / `0xFF` running), total/pass/fail counts, hw_model (boot A: DMG `$01` / MGB `$FF` / CGB `$11`), hw_speed (KEY1 `$FF4D`), reserved |
| `$C010-$C0EF` | 224 B | Failure records, 14 B x max 16: test_id, reason_code, target_addr (LE), expected (32-bit LE), actual (32-bit LE), LY, DIV |
| `$C0F0-$C0FF` | 16 B | End snapshot: LCDC/STAT/LY/LYC/DIV/TIMA/TAC/IF/IE/SC/SB/KEY1 + 4 reserved |

Reason codes: `0x01` reg mismatch, `0x02` timing, `0x03` interrupt,
`0x04` OAM-unimplemented (benchmark), `0x05` serial timeout.
Suite IDs: `0x00` selftest, `0x01` MALICE, `0x02` STAT_EDGE, `0x03` SERIAL.

Serial output: Mooneye-compatible bytes first (Fibonacci `03 05 08 0D 15 22`
for PASS, `0x42` x6 for FAIL), then `\nMEV1: PASS (pp/tt)\n` or
`\nMEV1: FAIL (pp/tt)\n` in decimal.

## ROMs (all 32 KB, ROM-only, no MBC, no RAM)

| ROM | Suite | Result on MusashiGB (2026-12-07) | What it proves |
|---|---|---|---|
| `mev_selftest.gb` | `0x00` | FAIL (02/03) — intentional | The framework itself: `$AA` garbage is cleared, header + 1 record + serial summary are written correctly |
| `stat_edge.gb` | `0x02` | PASS (04/04) | PPU mode/LY/SCX timing at M-cycle to tens-of-T granularity matches hardware; the 5 failing Mooneye PPU tests must differ at 1-4 T granularity |
| `malice_v5.gb` | `0x01` | FAIL (00/04) — 4 x `0x04` | OAM corruption is unimplemented: write/read/`inc hl`/`push` in Mode 2 leave OAM untouched (4 patterns, `$AA` intact) |
| `serial_xfer.gb` | `0x03` | FAIL (03/04) | Serial transfer time is correct (4096 T = DIV+16, #02 PASS); unconnected pull-up `$FF` (#01) and external-clock hold (#03) are correct; #04 proves the serial is whole-byte, not bit-by-bit (SB stays `$00` at 1024 T) |
| `mev1_menu.gb` | menu | 4 suites | Menu-driven all-in-one ROM (see below); all four suites report the same evidence as the standalone ROMs |
| `musashi_suite_all.gb` | menu | 7 suites | All-in-one menu ROM (see below); the four MEV1 suites report the same evidence as the standalone ROMs, and the three legacy suites all PASS |

## Build

Requires RGBDS v1.0.4+ (`rgbasm` / `rgblink` / `rgbfix`).
`hardware.inc` is the gbdev one
(https://github.com/gbdev/hardware.inc), vendored here for offline builds.

```sh
sh build.sh
```

Rebuilds all six `.gb` files (md5s are recorded in the commit message / PR).

## The menu ROM

`mev1_menu.gb` (md5 `3770ae1934adc96f457a212aa5349e1e`) runs all four suites
from an on-screen menu (D-pad + A to run, B to return) and shows the
result — including the failure records — on the Game Boy screen itself,
so it works on real hardware with no serial cable. It carries its own
8x8 ASCII font (no external files).

**Display fix (2026-12-07):** the first version drew the BG map while
the LCD was on, and Mode 3 dropped ~40% of the VRAM writes, so the menu
text came out garbled ("MUSASHIGB MEV1" read as "ASHIGB 1"). The fix
draws with the LCD off and turns it on only after the map is written
(`InitDisplayAndFont` no longer turns the LCD on; `DrawMenuScreen` and
`DrawResultScreen` turn it on at the end). Gemini confirmed the same
fix. Verified with `src/test/mev_menu_probe.c`, which drives the menu
with joypad input and checks all four suites plus saves PPM screenshots.

## The all-in-one suite ROM

`musashi_suite_all.gb` (md5 `e312eb511df448ea5372adbef264dad7`) runs all
seven suites from one on-screen menu (D-pad + A to run, B to return) and
shows the result — including the failure records — on the Game Boy screen
itself, so it works on real hardware with no serial cable. It carries its
own 8x8 ASCII font (no external files). The four MEV1 suites plus three
legacy suites:

| suite | id | MusashiGB | note |
|---|---|---|---|
| `STRESS_LOG` | `0x04` | PASS (02/02) | APU CH2 trigger + NR52 bit1 after a 256-write frequency sweep; NR23 (write-only) reads `$FF` |
| `LINK_TETRIS` | `0x05` | PASS (02/02) | Unconnected serial returns `$FF` and completes; IF.3 set after each of 4 burst bytes |
| `POKE_LINK_V12` | `0x06` | PASS (02/02) | SC read mask `$7E` on DMG (`$7C` on CGB); 2-byte burst advances DIV by ≥32 |

All drawing is done with the LCD off and turned on only after the map is
written (the Mode 3 VRAM-write lesson from `mev1_menu`). Verified with
`src/test/mev_suite_probe.c`, which drives the menu with joypad input
and checks all seven suites plus saves PPM screenshots.

## Run

```sh
# single ROM (verdict on stdout, MEV1 evidence on stderr)
./src/test/run tests/mev1/stat_edge.gb 600 /tmp/out.ppm
```

`src/test/mev_probe.c` is a standalone probe that runs a MEV1 ROM and
prints the serial log plus a parsed WRAM `$C000-$C0FF` dump:
`cc -O2 -o mev_probe mev_probe.c && ./mev_probe tests/mev1/malice_v5.gb`.

## Notes

- OAM corruption is deliberately unimplemented (owner's decision, 2026-12-03).
  MALICE v5 is a benchmark documenting that, not a bug-fix test. If OAM
  corruption is ever implemented, it becomes a regression test as-is.
- The serial is a whole-byte 1024 M-cycle timer (SB jumps `$00` -> `$FF` at
  the end), not a bit-by-bit shift. `serial_xfer` #04 documents that.
- `mev_send_dec8` only handles 0-99 (two decimal digits); total/pass
  counts above 99 would print wrong. Not a problem for these ROMs (max 4
  subtests each).
