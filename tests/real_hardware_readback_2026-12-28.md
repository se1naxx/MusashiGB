# Real-hardware readback / mode2 boundary (2026-12-28)

Source: Riko's own DMG (1 unit) and CGB-D (1 unit), measured
2026-12-28 evening with two discrimination ROMs written to a blank
cartridge. Predictions and falsification conditions were fixed
before measurement (2026-12-17). Scope is those two units under
those conditions; nothing here is generalized to all DMG/CGB.
Photos and full records stay in Riko's workspace; no ROM, save, or
personal image is included in this repository.

## ROM2 readback (64 items)

- DMG: `V2 P0 C0 5E5E`, timeout 0, reproduced on power cycle.
  Page 1 photo not yet taken, so DMG items 20-3F are unobserved.
- CGB-D (CGB-native): `V2 P0/P1 C1 55E6`, timeout 0, all 64 items,
  checksum recomputed and matching, reproduced on power cycle.
- Before this change the core produced CGB `5548`, differing in
  exactly 5 items: SC (09, 0A, 0E), OPRI (2A), mode-3 BCPD read
  (2E). DMG page 0 already matched (`5E5E`).

Changes in this PR, each with the observation as its reason:

1. SC ($FF02) bit 1: DMG reads 1 (write $00 -> $7E); CGB-native
   retains bit 1 (write $00 -> $7C, $01 -> $7D, $02 -> $7E).
   The old "| $7E everywhere" came from a test-suite expectation;
   the CGB-D observation contradicts it for bit 1. CGB-D
   DMG-compat mode is unmeasured and keeps the DMG mask.
2. OPRI ($FF6C): write $00 reads back $FE, write $01 reads $FF.
   Bit 0 is now stored (carved from reserved[], state size
   unchanged, old states read mode 0); bits 1-7 read 1.
   Compat-mode behaviour is unmeasured; only the CGB-native
   path touches it.
3. BCPD ($FF69) read during mode 3 returns $FF (stored $5A,
   witness STAT $83 immediately after; outside mode 3 the same
   index reads $5A). CPU reads only; debugger peek still shows
   the stored byte. Mode-3 writes and OCPD reads are unmeasured
   and unchanged.

After: virtual ROM2 CGB checksum `55E6` (all 64 items match the
CGB-D observation), DMG `5E5E` unchanged.

Shootout (official-judgement headless reproduction, 264 rows,
same harness/manifest as 2026-12-22): before 248/264 official,
245/261 strict; after 248/264, 245/261. All 264 rows identical:
gain 0, regression 0. This is a measurement, not proof of
mechanism understanding.

## ROM1 mode2 boundary: measured, not adopted in code

- Real (both units, 2 power cycles each): `V4 0B72 T0000`,
  first reject STAT 13 / LYC 12 delay units, all conditions,
  bitmaps `00001FFF` / `00000FFF`, monotonic, no timeout.
- Core before: first reject 12 / 11, checksum `0AF0`. The shape
  (anchor difference 1, condition difference 0) matches; the
  relative boundary is 1 unit (4T) later on real hardware.
  This ROM cannot separate "VRAM block 4T later" from
  "notification landing 4T earlier".

Two trials were measured and both regress, so neither is in
this PR:

- Moving the whole mode-3 start from dot 80 to dot 84
  reproduces the probe (`0B72`) but Shootout falls
  248 -> 218/264 (30 rows: STAT timing, lcdon timing,
  Mealybug m3_*). Fetch/STAT timing really is at dot 80.
- Delaying only the VRAM-write block (accept writes landing
  before dot 88) also reproduces the probe, but Shootout
  falls 248 -> 247/264: `lcdon_write_timing-GS` regresses.
  Exempting the LCD-on line did not help; that test also
  covers normal lines.

So the 4T difference is real on these two units, but neither
simple placement is consistent with the existing measurements.
It stays as a recorded blank: candidates are a notification-side
shift, an address- or access-type-dependent block, or a
landing-dot offset in the probe path. ROM7 (PPU write-dot sweep)
cross-reference is still pending. Adopting a placement is
Riko's decision after that.
