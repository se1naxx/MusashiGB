# Real-hardware provenance update (2026-12-29)

Source: Riko's own DMG (1 unit) and CGB-D (1 unit), measured
2026-12-29 with discrimination ROM9-ROM14. Predictions and
falsification conditions were fixed before measurement. This file
records provenance only: it changes no behaviour, and "supported"
below means the current form matched those observations under those
conditions. It does not mean the underlying mechanism is proven,
and it does not generalize beyond those units and conditions.

## Current forms supported by the measurements

- ROM9 (CGB-D, two runs): interrupt resample/redirect/IF-clear
  order (C0), the HALT bug form (C1), and "EI takes effect after
  the next instruction completes" (C3) matched the predicted
  sequences exactly.
- ROM10 (CGB-D and DMG, two runs each, all conditions matched):
  TIMA reload-boundary placement (C0-C2), the DMA block window
  opening by start+2M (C3), DMA restart continuation (C4), the
  bus-match read form during OAM DMA on both machines (C5), and
  conflict reads returning $FF on CGB-D / echo reads on DMG (C7).
- ROM11 (CGB-D, two runs): STAT source behaviour as currently
  produced (mode0/mode1 level form, LYC-match/mode2 edge form),
  VBlank-start HDMA held to a later HBlank, blocking release and
  mode display as separate timings, LCD-off immediate transfer,
  and GDMA completion on return. HDMA firing position matches on
  current main after the integrated ROM11/13/14 change.
- ROM12 (CGB-D, two runs): ON-time sample=0 initialization (A5),
  wave retrigger without destruction in the swept range, length
  erase side, and CH3 position/sample retention side. N1/N2
  conditions also matched current output exactly.
- ROM13 (DMG): OBJ disable leaving the stall in place and window
  enable always on the penalty side matched current output;
  OBJ enable position matches on current main after the
  integrated ROM11/13/14 change.
- ROM14 (CGB-D, two runs): SCX slope monotonicity, no guard-X
  dependence, unchanged controls, and LYC/OBJ-enable positions
  matching on current main after the integrated change.

## Explicitly not claimed (blanks stay blank)

- ROM9 C2 D=3 breakdown, C6 button-press run, C4/C5 1M split,
  and $FEA0-$FEFF initial values / retention range.
- ROM10 C3 +1M/+2M split, C5 match/redirect constant split, and
  C6 side-effect vs discard separation on CGB-D.
- ROM11 conditions 03/08 (non-monotonic, excluded from boundary
  judgment) and whether window results are mechanism or sample
  position.
- ROM12 condition 00 third run, envelope trajectories 08/09,
  and A1/E2b duty behaviour (separate candidate, not this file).
- ROM13 conditions 04/05 one-unit LY boundary, PP-01-PP-05 pixel
  landing, and ROM14 intermediate colour / visual boundary
  columns. FF means boundary blank, not proof of absence.
- Shootout 248/264 is a measurement fact, not proof of mechanism
  understanding. A real-hardware-faithful change may lower it;
  that is a separate axis.
