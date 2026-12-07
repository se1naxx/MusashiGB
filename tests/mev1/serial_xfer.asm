; ============================================================================
; serial_xfer.asm - シリアル通信クロック精度・中断・プルアップ検証ROM [Revised]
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
    MEV_INIT SUITE_SERIAL

    ; ------------------------------------------------------------------------
    ; Test #01: 内部クロック転送 (SC=$81) 完了後の SB=$FF プルアップ確認
    ; ------------------------------------------------------------------------
    xor a
    ldh [rIF], a
    ldh [rSB], a
    ld a, $81
    ldh [rSC], a

    ld bc, $0400        ; 4096T 転送に十分なタイムアウト
.t1_wait:
    ldh a, [rSC]
    bit 7, a
    jr z, .t1_done
    dec bc
    ld a, b
    or c
    jr nz, .t1_wait
    ld a, $FF
    MEV_RECORD_FAIL 1, RSN_SERIAL_TOUT, rSC, $01
    jp .test2

.t1_done:
    ldh a, [rSB]
    cp $FF
    jr nz, .t1_sb_fail
    MEV_RECORD_PASS
    jp .test2
.t1_sb_fail:
    MEV_RECORD_FAIL 1, RSN_REG_MISMATCH, rSB, $FF

    ; ------------------------------------------------------------------------
    ; Test #02: 転送所要サイクル数の厳密計測 (4096 T-cycles = DIV +16)
    ; シリアルクロック 8192Hz = 1bit 512T, 8bit 4096T (= 1024M = DIV +16)
    ; ------------------------------------------------------------------------
.test2:
    xor a
    ldh [rDIV], a
    ldh [rSB], a
    ld a, $81
    ldh [rSC], a
.t2_wait:
    ldh a, [rSC]
    bit 7, a
    jr nz, .t2_wait
    ldh a, [rDIV]
    cp 16               ; 期待値: 16 (4096 T / 256 T)
    jr z, .t2_pass
    cp 17               ; ポーリング検出の1周誤差まで許容
    jr z, .t2_pass
    MEV_RECORD_FAIL 2, RSN_TIMING_SHIFT, rDIV, 16
    jp .test3
.t2_pass:
    MEV_RECORD_PASS

    ; ------------------------------------------------------------------------
    ; Test #03: 外部クロック待機 (SC=$80) 中の誤完了・割り込み誤爆チェック
    ; ------------------------------------------------------------------------
.test3:
    xor a
    ldh [rIF], a
    ld a, $55
    ldh [rSB], a
    ld a, $80
    ldh [rSC], a

    ld b, 80
.t3_wait:
    dec b
    jr nz, .t3_wait

    ldh a, [rIF]
    and %00001000
    jr nz, .t3_intr_err
    ldh a, [rSC]
    bit 7, a
    jr z, .t3_sc_err
    xor a
    ldh [rSC], a
    MEV_RECORD_PASS
    jp .test4
.t3_intr_err:
    MEV_RECORD_FAIL 3, RSN_INTR_ERR, rIF, $00
    jp .test4
.t3_sc_err:
    MEV_RECORD_FAIL 3, RSN_REG_MISMATCH, rSC, $80

    ; ------------------------------------------------------------------------
    ; Test #04: 転送途中の強制中断 (SC=$81 -> 1024T後停止) のビットシフト確認
    ; 1bit = 512T なので、64回ループ (64 * 16T = 約 1024T) で 2bit シフトし
    ; SB は $03 付近になっているはず。1バイト一括転送なら $00 のままになる
    ; ------------------------------------------------------------------------
.test4:
    xor a
    ldh [rSB], a
    ld a, $81
    ldh [rSC], a
    ld b, 64            ; 約 1024 T-cycles (2bit シフト分) 待機
.t4_mid:
    dec b
    jr nz, .t4_mid
    xor a
    ldh [rSC], a        ; 転送強制停止！
    ldh a, [rSB]
    cp $00              ; 1bitも進んでいなければ FAIL（一括転送の証左）
    jr z, .t4_fail
    cp $FF              ; 既に8bit完了していたら FAIL
    jr z, .t4_fail
    MEV_RECORD_PASS
    jp .all_done
.t4_fail:
    MEV_RECORD_FAIL 4, RSN_TIMING_SHIFT, rSB, $03

.all_done:
    MEV_FINISH

    MEV_RUNTIME
