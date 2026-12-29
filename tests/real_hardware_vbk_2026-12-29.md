# VBK read in DMG-compat mode (2026-12-29)

Source: Riko's own CGB-D (1 unit), measured 2026-12-29 with the
ROM8 boot probe written to a blank cartridge. Predictions and
falsification conditions were fixed before measurement
(2026-12-17). Scope is that one unit under those conditions;
nothing here is generalized to all CGB. Photos and full records
stay in Riko's workspace; no ROM, save, or personal image is
included in this repository.

## Observation

Two headers, 2 power cycles each, no button input:

- Condition N ($0143=$C0, CGB-native): `V1 CN 27B0/27DB T00`,
  checksums recomputed and matching. Row 05:
  `C0 C1 FE 7E F8 3E 00 00` (BCPS/OCPS/VBK/KEY1/SVBK/RP/$FF72/$FF73).
- Condition D ($0143=$00, DMG-compat on the same CGB-D):
  `V1 CD 2F03 T00` both runs, all rows identical, checksum
  recomputed and matching. Row 05: `C8 D0 FE FF FF FF 00 00`.

So VBK read $FE at handover in both headers. In compat,
KEY1/SVBK/RP/HDMA read $FF as predicted; VBK did not. The
pre-measurement prediction (compat VBK = $FF) was wrong, and
the falsification condition for the compat register set was
touched for VBK only.

The probe's VRAM bank-1 attempt in compat returned bank 0
(row 0D = row 0C), so a readable VBK does not mean the VBK
write takes effect in compat. Read value and write effect are
kept separate.

## Core state and change

The core already matched: with CGB hardware selected
(`hardware` = CGB-D), the compat read path returns $FE | vbk
and VBK writes are dropped outside CGB mode. Virtual ROM8
on this branch (before and after, identical):

- N: row 05 `40 40 FE 7E F9 3E 00 00`, checksum `26E4`
  (BCPS/OCPS/SVBK boot values differ from real; not this item).
- D with CGB-D hardware: row 05 `C8 D0 FE FF FF FF 00 00`,
  exactly the real row, checksum `2ED9`.
- D in AUTO runs as DMG hardware and reads $FF across row 05;
  that is the hardware selection, not compat behaviour.

This PR therefore changes no behaviour: it records the
real-hardware basis in the read-path comment and in this file,
replacing the prediction-era assumption. The compiled `.text`
section is byte-identical before and after (SHA256
`242f34e0...`), so Shootout rows cannot move; no score change
is claimed.
