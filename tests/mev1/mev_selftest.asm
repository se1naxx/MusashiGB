; ============================================================================
; mev_selftest.asm - evidence.inc 単体動作確認用ミニROM
; ============================================================================
INCLUDE "hardware.inc"
INCLUDE "evidence.inc"

SECTION "Header", ROM0[$0100]
    nop
    jp Main
    ds $150 - @, 0

SECTION "Main", ROM0[$0150]
Main:
    di
    ld sp, $FFFE

    ; 事前に WRAM $C000-$C0FF をゴミ値 ($AA) で汚しておく
    ld hl, $C000
    ld b, 0
    ld a, $AA
.dirty_loop:
    ld [hli], a
    dec b
    jr nz, .dirty_loop

    ; 初期化
    ld a, $01
    MEV_INIT SUITE_SELFTEST

    ; 1件目: PASS
    MEV_RECORD_PASS

    ; 2件目: 意図的 FAIL (レコード #0 at $C010 に書き込まれる)
    ld a, $99
    MEV_RECORD_FAIL 2, RSN_REG_MISMATCH, rSTAT, $85

    ; 3件目: PASS
    MEV_RECORD_PASS

    ; 終了（シリアルに "MEV1: FAIL (02/03)" が出る）
    MEV_FINISH

    ; ランタイム展開
    MEV_RUNTIME
