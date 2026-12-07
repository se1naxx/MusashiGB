; ============================================================================
; evidence.inc - MusashiGB Evidence Framework v1 (MEV1) [Final]
; WRAM $C000-$C0FF (256 bytes) 証左記録マクロ（RGBDS アセンブラ用）
; ============================================================================

DEF MEV_BASE         EQU $C000
DEF MEV_HDR_MAGIC    EQU $C000 ; 4B: "MEV1"
DEF MEV_HDR_VER      EQU $C004 ; 1B: 0x01
DEF MEV_HDR_SUITE    EQU $C005 ; 1B: Suite ID
DEF MEV_HDR_STATUS   EQU $C006 ; 1B: 0x00=PASS, 0x01=FAIL, 0xFF=RUNNING
DEF MEV_HDR_TOTAL    EQU $C007 ; 1B: 総テスト数
DEF MEV_HDR_PASS     EQU $C008 ; 1B: 合格数
DEF MEV_HDR_FAIL     EQU $C009 ; 1B: 失敗数
DEF MEV_HDR_HW_MODEL EQU $C00A ; 1B: ブート時初期 A レジスタ値 (DMG=$01, MGB=$FF, CGB=$11)
DEF MEV_HDR_HW_SPEED EQU $C00B ; 1B: KEY1 ($FF4D) 状態 (bit7=倍速)
DEF MEV_REC_BASE     EQU $C010 ; 224B: 14B x 16件
DEF MEV_SNAP_BASE    EQU $C0F0 ; 16B: 終了時I/Oスナップショット

; Suite IDs
DEF SUITE_SELFTEST   EQU $00 ; evidence.inc 単体動作確認用
DEF SUITE_MALICE     EQU $01
DEF SUITE_STAT_EDGE  EQU $02
DEF SUITE_SERIAL     EQU $03

; Reason Codes
DEF RSN_REG_MISMATCH EQU $01 ; レジスタ値不一致
DEF RSN_TIMING_SHIFT EQU $02 ; タイミング（サイクル）ズレ
DEF RSN_INTR_ERR     EQU $03 ; 割り込み未発生 / 過剰発生
DEF RSN_OAM_UNIMPL   EQU $04 ; OAM非破壊（未実装ベンチマーク用）
DEF RSN_SERIAL_TOUT  EQU $05 ; 通信タイムアウト / バイト欠落

; ----------------------------------------------------------------------------
; MEV_INIT <suite_id>
; ----------------------------------------------------------------------------
MACRO MEV_INIT
    ld d, a             ; ブート時の初期 A レジスタ値を退避

    ld hl, MEV_BASE
    ld b, 0             ; 256回ループ
    xor a
.clear_loop\@:
    ld [hli], a
    dec b
    jr nz, .clear_loop\@

    ld hl, MEV_HDR_MAGIC
    ld a, 'M'
    ld [hli], a
    ld a, 'E'
    ld [hli], a
    ld a, 'V'
    ld [hli], a
    ld a, '1'
    ld [hli], a
    ld a, $01           ; ver = 1
    ld [hli], a
    ld a, \1            ; suite_id
    ld [hli], a
    ld a, $FF           ; status = RUNNING
    ld [hl], a

    ld a, d
    ld [MEV_HDR_HW_MODEL], a
    ldh a, [rKEY1]        ; KEY1
    ld [MEV_HDR_HW_SPEED], a
ENDM

; ----------------------------------------------------------------------------
; MEV_RECORD_PASS
; ----------------------------------------------------------------------------
MACRO MEV_RECORD_PASS
    ld hl, MEV_HDR_TOTAL
    inc [hl]
    ld hl, MEV_HDR_PASS
    inc [hl]
ENDM

; ----------------------------------------------------------------------------
; MEV_RECORD_FAIL <test_id>, <reason_code>, <target_addr>, <expected_8bit>
; ----------------------------------------------------------------------------
MACRO MEV_RECORD_FAIL
    push af
    ld hl, MEV_HDR_TOTAL
    inc [hl]
    ld hl, MEV_HDR_FAIL
    ld a, [hl]
    inc [hl]

    cp 16
    jr nc, .skip_rec\@

    ; HL = $C010 + A * 14
    ld e, a
    ld d, 0
    ld l, a
    ld h, 0
    add hl, hl          ; *2
    ld c, l
    ld b, h
    add hl, hl          ; *4
    add hl, hl          ; *8
    add hl, bc          ; *10
    add hl, de          ; *11
    add hl, de          ; *12
    add hl, de          ; *13
    add hl, de          ; *14
    ld bc, MEV_REC_BASE
    add hl, bc

    ld a, \1            ; +0x00: test_id
    ld [hli], a
    ld a, \2            ; +0x01: reason_code
    ld [hli], a
    ld a, LOW(\3)       ; +0x02: target_addr (Low)
    ld [hli], a
    ld a, HIGH(\3)      ; +0x03: target_addr (High)
    ld [hli], a
    ld a, \4            ; +0x04: expected (32bit LE 下位1B)
    ld [hli], a
    xor a
    ld [hli], a
    ld [hli], a
    ld [hli], a
    pop af
    ld [hli], a         ; +0x08: actual (32bit LE 下位1B)
    xor a
    ld [hli], a
    ld [hli], a
    ld [hli], a
    ldh a, [rLY]        ; +0x0C: LY
    ld [hli], a
    ldh a, [rDIV]        ; +0x0D: DIV
    ld [hl], a
    jr .done\@
.skip_rec\@:
    pop af
.done\@:
ENDM

; ----------------------------------------------------------------------------
; MEV_FINISH
; ----------------------------------------------------------------------------
MACRO MEV_FINISH
    ldh a, [rLCDC]        ; LCDC
    ld [$C0F0], a
    ldh a, [rSTAT]        ; STAT
    ld [$C0F1], a
    ldh a, [rLY]        ; LY
    ld [$C0F2], a
    ldh a, [rLYC]        ; LYC
    ld [$C0F3], a
    ldh a, [rDIV]        ; DIV
    ld [$C0F4], a
    ldh a, [rTIMA]        ; TIMA
    ld [$C0F5], a
    ldh a, [rTAC]        ; TAC
    ld [$C0F6], a
    ldh a, [rIF]        ; IF
    ld [$C0F7], a
    ld a, [$FFFF]       ; IE
    ld [$C0F8], a
    ldh a, [rSC]        ; SC
    ld [$C0F9], a
    ldh a, [rSB]        ; SB
    ld [$C0FA], a
    ldh a, [rKEY1]        ; KEY1
    ld [$C0FB], a

    ld a, [MEV_HDR_FAIL]
    or a
    jr nz, .set_fail\@
    xor a
    ld [MEV_HDR_STATUS], a
    ld d, 3
    call mev_send_serial
    ld d, 5
    call mev_send_serial
    ld d, 8
    call mev_send_serial
    ld d, 13
    call mev_send_serial
    ld d, 21
    call mev_send_serial
    ld d, 34
    call mev_send_serial
    call mev_send_summary_pass
    jr .halt\@
.set_fail\@:
    ld a, $01
    ld [MEV_HDR_STATUS], a
    ld b, 6
.fail_ser\@:
    ld d, $42
    call mev_send_serial
    dec b
    jr nz, .fail_ser\@
    call mev_send_summary_fail
.halt\@:
    jr .halt\@
ENDM

; ----------------------------------------------------------------------------
; MEV_RUNTIME
; 各ROMのコード末尾に1行だけ記述してランタイムルーチンを展開する
; ----------------------------------------------------------------------------
MACRO MEV_RUNTIME
mev_send_serial:
    ld a, d
    ldh [rSB], a        ; rSB
    ld a, $81
    ldh [rSC], a        ; rSC
.wait_ser:
    ldh a, [rSC]
    bit 7, a
    jr nz, .wait_ser
    ret

mev_send_summary_pass:
    ld hl, .str_pass
    call mev_send_str
    jr mev_send_counts
.str_pass:
    db "\nMEV1: PASS (", 0

mev_send_summary_fail:
    ld hl, .str_fail
    call mev_send_str
    jr mev_send_counts
.str_fail:
    db "\nMEV1: FAIL (", 0

mev_send_counts:
    ld a, [MEV_HDR_PASS]
    call mev_send_dec8
    ld d, "/"
    call mev_send_serial
    ld a, [MEV_HDR_TOTAL]
    call mev_send_dec8
    ld d, ")"
    call mev_send_serial
    ld d, $0A
    call mev_send_serial
    ret

mev_send_str:
    ld a, [hli]
    or a
    ret z
    ld d, a
    call mev_send_serial
    jr mev_send_str

; A (0..99) を 2桁の10進数ASCIIで送信
mev_send_dec8:
    ld b, 0
.div10:
    cp 10
    jr c, .print
    sub 10
    inc b
    jr .div10
.print:
    push af             ; 一の位を退避
    ld a, b
    add a, '0'
    ld d, a
    call mev_send_serial
    pop af              ; 一の位を復帰
    add a, '0'
    ld d, a
    call mev_send_serial
    ret
ENDM
