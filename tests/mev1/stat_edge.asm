; ============================================================================
; stat_edge.asm - PPU Mode遷移・LCD ON・SCX遅延 証左採取ROM (SUITE_STAT_EDGE)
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
    MEV_INIT SUITE_STAT_EDGE

    ; ------------------------------------------------------------------------
    ; Test #01: LCD ON 直後 (+3 M-cycles = 12 T-cycles) の STAT モード確認
    ; 実機 (lcdon_timing-GS) では LCD ON 直後のライン0は Mode 2 をスキップし
    ; Mode 0 (00) から始まる（約 80 T-cycles 後に Mode 3 へ移行）
    ; ------------------------------------------------------------------------
    call WaitVBlankAndLcdOff
    ld a, %10000001     ; LCD ON, BG ON
    ldh [rLCDC], a      ; 書き込み完了 (T=0)
    nop                 ; +1 M-cycle (4 T)
    ldh a, [rSTAT]      ; +3 M-cycles (12 T) 時点で読み出し
    and %00000011       ; 下位2bit (PPU Mode)
    cp 0                ; 期待値: Mode 0 (0)
    jr nz, .t1_fail
    MEV_RECORD_PASS
    jp .test2
.t1_fail:
    MEV_RECORD_FAIL 1, RSN_TIMING_SHIFT, rSTAT, 0

    ; ------------------------------------------------------------------------
    ; Test #02: LCD ON 後の LY カウント進行確認（余裕を持たせた2段階チェック）
    ; 実機のライン0は 113 M-cycles (452 T) で LY=1 になる。
    ; 100 M-cycles 地点では確実に LY=0、さらに 20 M-cycles 後 (計120M) では LY=1
    ; ------------------------------------------------------------------------
.test2:
    call WaitVBlankAndLcdOff
    ld a, %10000001
    ldh [rLCDC], a      ; T=0

    ; 約 100 M-cycles 待機 (24 * 4 + 3 = 99 M-cycles)
    ld b, 24
.t2_wait_early:
    dec b
    jr nz, .t2_wait_early
    ldh a, [rLY]        ; 約 102 M-cycles 地点 -> 確実に LY=0 のはず
    cp 0
    jr nz, .t2_fail_early

    ; 追加で 約 20 M-cycles 待機 (累計 約 122 M-cycles -> 確実に LY=1 のはず)
    ld b, 5
.t2_wait_late:
    dec b
    jr nz, .t2_wait_late
    ldh a, [rLY]
    cp 1
    jr nz, .t2_fail_late
    MEV_RECORD_PASS
    jp .test3
.t2_fail_early:
    MEV_RECORD_FAIL 2, RSN_TIMING_SHIFT, rLY, 0
    jp .test3
.t2_fail_late:
    MEV_RECORD_FAIL 2, RSN_TIMING_SHIFT, rLY, 1

    ; ------------------------------------------------------------------------
    ; Test #03: SCX=7 による Mode 3 -> Mode 0 遷移遅延の確認
    ; LYポーリングは最大 8 M-cycles (32 T) の検出ジッタがあるため、
    ; 13回ループ (約 208T) に設定し、ジッタ込みで 208〜240T の範囲をプローブ
    ; ------------------------------------------------------------------------
.test3:
    call WaitVBlankAndLcdOff
    ld a, 7
    ldh [rSCX], a       ; SCX = 7 (最大ピクセルFIFO遅延)
    ld a, %10000001
    ldh [rLCDC], a

.t3_wait_ly1:
    ldh a, [rLY]
    cp 1
    jr nz, .t3_wait_ly1

    ld b, 13            ; 13 * 16 T = 約 208 T-cycles 待機 (+ ジッタ最大32T)
.t3_delay:
    dec b
    jr nz, .t3_delay
    ldh a, [rSTAT]
    and %00000011
    cp 3                ; 期待値: まだ Mode 3 (3)
    jr nz, .t3_fail
    MEV_RECORD_PASS
    jp .test4
.t3_fail:
    MEV_RECORD_FAIL 3, RSN_TIMING_SHIFT, rSTAT, 3

    ; ------------------------------------------------------------------------
    ; Test #04: VBlank 突入時の STAT Mode 1 割り込みフラグ (IF.1) 発生確認
    ; ------------------------------------------------------------------------
.test4:
    call WaitVBlankAndLcdOff
    xor a
    ldh [rSCX], a
    ld a, %00010000     ; STAT bit4: Mode 1 (VBlank) 割り込み有効
    ldh [rSTAT], a
    xor a
    ldh [rIF], a
    ld a, %10000001
    ldh [rLCDC], a

.t4_wait_vb:
    ldh a, [rLY]
    cp 144
    jr nz, .t4_wait_vb

    ldh a, [rIF]
    and %00000010       ; bit1 (LCD STAT 割り込み要求)
    cp %00000010
    jr nz, .t4_fail
    MEV_RECORD_PASS
    jp .all_done
.t4_fail:
    MEV_RECORD_FAIL 4, RSN_INTR_ERR, rIF, $02

.all_done:
    MEV_FINISH

    ; ランタイム展開
    MEV_RUNTIME

; ----------------------------------------------------------------------------
; サブルーチン: VBlank を待ってから安全に LCD を OFF にする
; ----------------------------------------------------------------------------
WaitVBlankAndLcdOff:
    ldh a, [rLCDC]
    bit 7, a
    ret z
.wait_vb:
    ldh a, [rLY]
    cp 144
    jr c, .wait_vb
    ldh a, [rLCDC]
    and %01111111
    ldh [rLCDC], a
    ret
