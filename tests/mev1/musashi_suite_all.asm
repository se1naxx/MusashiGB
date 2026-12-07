; ============================================================================
; musashi_suite_all.asm - MusashiGB 全部入り検証マルチROM (MEV1 + Legacy Suite)
;
; 収録ラインナップ（全7項目・十字キー選択 / A実行 / B復帰）:
;   1. MEV_SELFTEST  (MEV1枠組み・WRAMクリア動作確認)
;   2. STAT_EDGE     (PPU Mode遷移・LCD ON・SCX遅延検証)
;   3. MALICE_V5     (OAM破壊未実装 4パターン細分化ベンチマーク)
;   4. SERIAL_XFER   (シリアルクロック精度・中断シフト・プルアップ検証)
;   5. STRESS_LOG    (APU CH2 連続周波数書換・波形レジスタ整合性検証)
;   6. LINK_TETRIS   (通信対戦ハンドシェイク同期・タイムアウト検証)
;   7. POKE_LINK_V12 (高速内部クロック転送・ゼロディレイ耐性検証)
;
; ビルド方法:
;   rgbasm -o musashi_suite_all.o musashi_suite_all.asm
;   rgblink -o musashi_suite_all.gb musashi_suite_all.o
;   rgbfix -v -p 0xFF musashi_suite_all.gb
; ============================================================================

INCLUDE "hardware.inc"
INCLUDE "evidence.inc"

; 拡張 Suite IDs / Reason Codes
DEF SUITE_STRESS_LOG EQU $04
DEF SUITE_LINK_TET   EQU $05
DEF SUITE_POKE_LINK  EQU $06
DEF RSN_APU_MISMATCH EQU $06

DEF MENU_ITEM_COUNT  EQU 7

; ----------------------------------------------------------------------------
; 割り込みベクタ領域
; ----------------------------------------------------------------------------
SECTION "Vectors", ROM0[$0000]
    ds $0040 - @, 0
    reti                    ; $0040: VBlank
    ds $0048 - @, 0
    reti                    ; $0048: STAT (MALICE_V5 Mode 2 捕捉用)
    ds $0050 - @, 0
    reti                    ; $0050: Timer
    ds $0058 - @, 0
    reti                    ; $0058: Serial
    ds $0060 - @, 0
    reti                    ; $0060: Joypad

SECTION "Header", ROM0[$0100]
    nop
    jp EntryPoint
    ds $0150 - @, 0

; ============================================================================
; メインエントリ・メニュー制御
; ============================================================================
SECTION "Main", ROM0[$0150]
EntryPoint:
    di
    ld sp, $FFFE
    ld [wBootA], a          ; ブート時の機種識別値 (DMG=$01, MGB=$FF, CGB=$11)

    xor a
    ld [wCursor], a
    ld [wPadPrev], a

MenuLoop:
    di
    call InitDisplayAndFont ; LCD OFF のまま初期化・フォント展開
    call DrawMenuScreen     ; 描画完了後に LCD ON

.input_loop:
    call WaitVBlank
    call ReadJoypad

    ld a, [wPadTrig]
    bit 6, a                ; UP
    jr z, .check_down
    ld a, [wCursor]
    or a
    jr z, .wrap_bottom
    dec a
    jr .update_cursor
.wrap_bottom:
    ld a, MENU_ITEM_COUNT - 1
.update_cursor:
    ld [wCursor], a
    call UpdateCursorArrow
    jr .input_loop

.check_down:
    bit 7, a                ; DOWN
    jr z, .check_exec
    ld a, [wCursor]
    inc a
    cp MENU_ITEM_COUNT
    jr c, .update_cursor
    xor a
    jr .update_cursor

.check_exec:
    and %00001001           ; A (bit 0) または START (bit 3)
    jr z, .input_loop

    call DrawRunningBanner
    call RunSelectedSuite

    di
    call InitDisplayAndFont ; LCD OFF のまま初期化
    call DrawResultScreen   ; 結果描画完了後に LCD ON

.result_wait:
    call WaitVBlank
    call ReadJoypad
    ld a, [wPadTrig]
    and %00001011           ; B / START / A でメニューへ戻る
    jr z, .result_wait
    jp MenuLoop

RunSelectedSuite:
    ld a, [wCursor]
    cp 0
    jp z, Suite_SelfTest
    cp 1
    jp z, Suite_StatEdge
    cp 2
    jp z, Suite_MaliceV5
    cp 3
    jp z, Suite_SerialXfer
    cp 4
    jp z, Suite_StressLog
    cp 5
    jp z, Suite_LinkTetris
    jp Suite_PokeLink

; ============================================================================
; 画面初期化・フォント展開（必ず LCD OFF のまま戻る）
; ============================================================================
InitDisplayAndFont:
    call WaitVBlankAndLcdOff

    ld a, %11100100
    ldh [rBGP], a
    ldh [rOBP0], a
    xor a
    ldh [rSCX], a
    ldh [rSCY], a

    ld hl, $8000
    ld bc, $1000
    call MemClear

    ld hl, $9800
    ld bc, $0400
    ld a, ' '
    call MemFill

    ; ASCII $20..$5F (64文字) を VRAM $8200 へ展開
    ld hl, Font8x8_1bpp
    ld de, $8200
    ld c, 64
.char_loop:
    ld b, 8
.row_loop:
    ld a, [hli]
    ld [de], a
    inc de
    ld [de], a
    inc de
    dec b
    jr nz, .row_loop
    dec c
    jr nz, .char_loop
    ret                     ; LCD は OFF のまま維持

; ============================================================================
; メニュー画面描画（描き終えてから LCD ON）
; ============================================================================
DrawMenuScreen:
    ld hl, $9800 + 32 * 1 + 2
    ld de, StrTitle
    call PrintStr

    ld hl, $9800 + 32 * 2 + 2
    ld de, StrSubTitle
    call PrintStr

    ; 7項目のメニュー一覧を 4行目〜10行目に配置
    ld hl, $9800 + 32 * 4 + 3
    ld de, StrItem0
    call PrintStr

    ld hl, $9800 + 32 * 5 + 3
    ld de, StrItem1
    call PrintStr

    ld hl, $9800 + 32 * 6 + 3
    ld de, StrItem2
    call PrintStr

    ld hl, $9800 + 32 * 7 + 3
    ld de, StrItem3
    call PrintStr

    ld hl, $9800 + 32 * 8 + 3
    ld de, StrItem4
    call PrintStr

    ld hl, $9800 + 32 * 9 + 3
    ld de, StrItem5
    call PrintStr

    ld hl, $9800 + 32 * 10 + 3
    ld de, StrItem6
    call PrintStr

    ld hl, $9800 + 32 * 15 + 2
    ld de, StrHelpMenu
    call PrintStr

    call UpdateCursorArrowCore

    ; 全VRAM書き込み完了後に LCD ON
    ld a, %10010001
    ldh [rLCDC], a
    ret

UpdateCursorArrow:
    call WaitVBlank         ; VBlank 期間中にカーソル1文字だけ安全に書き換え
UpdateCursorArrowCore:
    ld a, ' '
    ld [$9800 + 32 * 4 + 1], a
    ld [$9800 + 32 * 5 + 1], a
    ld [$9800 + 32 * 6 + 1], a
    ld [$9800 + 32 * 7 + 1], a
    ld [$9800 + 32 * 8 + 1], a
    ld [$9800 + 32 * 9 + 1], a
    ld [$9800 + 32 * 10 + 1], a

    ; HL = $9800 + 32 * (4 + wCursor) + 1
    ld a, [wCursor]
    add a, 4
    ld l, a
    ld h, 0
    add hl, hl              ; *2
    add hl, hl              ; *4
    add hl, hl              ; *8
    add hl, hl              ; *16
    add hl, hl              ; *32
    ld bc, $9801
    add hl, bc
    ld [hl], '>'
    ret

DrawRunningBanner:
    call WaitVBlank
    ld hl, $9800 + 32 * 13 + 2
    ld de, StrRunning
    call PrintStr
    ret

; ============================================================================
; 結果画面描画（WRAM $C000 の MEV1 構造体を解析・描画完了後に LCD ON）
; ============================================================================
DrawResultScreen:
    ; 1行目: 実行したテスト名
    ld hl, $9800 + 32 * 1 + 1
    ld a, [wCursor]
    ld e, a
    ld d, 0
    ld hl, ItemNameTable
    add hl, de
    add hl, de
    ld a, [hli]
    ld d, [hl]
    ld e, a
    ld hl, $9800 + 32 * 1 + 1
    call PrintStr

    ; 3行目: PASS (xx/xx) または FAIL (xx/xx)
    ld hl, $9800 + 32 * 3 + 1
    ld a, [MEV_HDR_STATUS]
    or a
    jr nz, .st_fail
    ld de, StrPassHdr
    jr .st_print
.st_fail:
    ld de, StrFailHdr
.st_print:
    call PrintStr

    ld a, [MEV_HDR_PASS]
    call PrintDec8
    ld a, '/'
    ld [hli], a
    ld a, [MEV_HDR_TOTAL]
    call PrintDec8
    ld a, ')'
    ld [hli], a

    ; 4行目: HW / SPEED / DIV スナップショット
    ld hl, $9800 + 32 * 4 + 1
    ld de, StrHwLabel
    call PrintStr
    ld a, [MEV_HDR_HW_MODEL]
    call PrintHex8
    ld de, StrSpdLabel
    call PrintStr
    ld a, [MEV_HDR_HW_SPEED]
    call PrintHex8
    ld de, StrDivLabel
    call PrintStr
    ld a, [$C0F4]
    call PrintHex8

    ; 6行目以降: 失敗レコード一覧（最大8行）
    ld a, [MEV_HDR_FAIL]
    or a
    jp z, .no_records

    cp 9
    jr c, .rec_ok
    ld a, 8
.rec_ok:
    ld [wRecDispCnt], a
    xor a
    ld [wRecIdx], a
    ld de, MEV_REC_BASE
    ld hl, $9800 + 32 * 6 + 1

.rec_loop:
    push hl
    push de

    ld a, '#'
    ld [hli], a
    ld a, [de]              ; test_id
    call PrintDec8
    ld a, ' '
    ld [hli], a

    inc de
    inc de
    ld a, [de]              ; target_addr Low
    ld c, a
    inc de
    ld a, [de]              ; target_addr High
    call PrintHex8
    ld a, c
    call PrintHex8

    ld a, ' '
    ld [hli], a
    ld a, 'E'
    ld [hli], a
    ld a, ':'
    ld [hli], a
    inc de
    ld a, [de]              ; expected
    call PrintHex8

    ld a, ' '
    ld [hli], a
    ld a, 'A'
    ld [hli], a
    ld a, ':'
    ld [hli], a
    inc de
    inc de
    inc de
    inc de
    ld a, [de]              ; actual
    call PrintHex8

    pop de
    ld a, e
    add a, 14
    ld e, a
    ld a, d
    adc a, 0
    ld d, a

    pop hl
    ld bc, 32
    add hl, bc

    ld a, [wRecIdx]
    inc a
    ld [wRecIdx], a
    ld b, a
    ld a, [wRecDispCnt]
    cp b
    jr nz, .rec_loop
    jp .footer

.no_records:
    ld hl, $9800 + 32 * 7 + 1
    ld de, StrAllPassed
    call PrintStr

.footer:
    ld hl, $9800 + 32 * 16 + 1
    ld de, StrHelpResult
    call PrintStr

    ; 全VRAM書き込み完了後に LCD ON
    ld a, %10010001
    ldh [rLCDC], a
    ret

; ============================================================================
; 共通ヘルパー関数群
; ============================================================================
WaitVBlank:
    ldh a, [rLY]
    cp 144
    jr c, WaitVBlank
    ret

WaitVBlankAndLcdOff:
    ldh a, [rLCDC]
    bit 7, a
    ret z
.wait:
    ldh a, [rLY]
    cp 144
    jr c, .wait
    ldh a, [rLCDC]
    and %01111111
    ldh [rLCDC], a
    ret

ReadJoypad:
    ld a, %00100000
    ldh [rJOYP], a
    ldh a, [rJOYP]
    ldh a, [rJOYP]
    cpl
    and $0F
    swap a
    ld b, a

    ld a, %00010000
    ldh [rJOYP], a
    ldh a, [rJOYP]
    ldh a, [rJOYP]
    cpl
    and $0F
    or b
    ld c, a

    ld a, %00110000
    ldh [rJOYP], a

    ld a, [wPadPrev]
    cpl
    and c
    ld [wPadTrig], a
    ld a, c
    ld [wPadPrev], a
    ret

MemClear:
    xor a
MemFill:
    ld d, a
.loop:
    ld a, d
    ld [hli], a
    dec bc
    ld a, b
    or c
    jr nz, .loop
    ret

PrintStr:
    ld a, [de]
    or a
    ret z
    ld [hli], a
    inc de
    jr PrintStr

PrintHex8:
    ld b, a
    swap a
    and $0F
    call .nib
    ld a, b
    and $0F
.nib:
    add a, '0'
    cp '9' + 1
    jr c, .put
    add a, 'A' - '9' - 1
.put:
    ld [hli], a
    ret

PrintDec8:
    ld b, 0
.div10:
    cp 10
    jr c, .out
    sub 10
    inc b
    jr .div10
.out:
    push af
    ld a, b
    add a, '0'
    ld [hli], a
    pop af
    add a, '0'
    ld [hli], a
    ret

MenuFinishTest:
    ; サウンド停止（STRESS_LOG の後片付け）
    xor a
    ldh [rNR52], a

    ldh a, [rLCDC]
    ld [$C0F0], a
    ldh a, [rSTAT]
    ld [$C0F1], a
    ldh a, [rLY]
    ld [$C0F2], a
    ldh a, [rLYC]
    ld [$C0F3], a
    ldh a, [rDIV]
    ld [$C0F4], a
    ldh a, [rTIMA]
    ld [$C0F5], a
    ldh a, [rTAC]
    ld [$C0F6], a
    ldh a, [rIF]
    ld [$C0F7], a
    ld a, [rIE]
    ld [$C0F8], a
    ldh a, [rSC]
    ld [$C0F9], a
    ldh a, [rSB]
    ld [$C0FA], a
    ldh a, [rKEY1]
    ld [$C0FB], a

    ld a, [MEV_HDR_FAIL]
    or a
    jr nz, .fail
    xor a
    ld [MEV_HDR_STATUS], a
    ret
.fail:
    ld a, $01
    ld [MEV_HDR_STATUS], a
    ret

; ============================================================================
; 1. MEV_SELFTEST
; ============================================================================
Suite_SelfTest:
    ld hl, $C000
    ld b, 0
    ld a, $AA
.dirty:
    ld [hli], a
    dec b
    jr nz, .dirty

    ld a, [wBootA]
    MEV_INIT SUITE_SELFTEST
    MEV_RECORD_PASS
    ld a, $99
    MEV_RECORD_FAIL 2, RSN_REG_MISMATCH, rSTAT, $85
    MEV_RECORD_PASS
    jp MenuFinishTest

; ============================================================================
; 2. STAT_EDGE
; ============================================================================
Suite_StatEdge:
    ld a, [wBootA]
    MEV_INIT SUITE_STAT_EDGE

    ; #01: LCD ON 直後 Mode 0
    call WaitVBlankAndLcdOff
    ld a, %10000001
    ldh [rLCDC], a
    nop
    ldh a, [rSTAT]
    and %00000011
    cp 0
    jr nz, .t1_fail
    MEV_RECORD_PASS
    jp .test2
.t1_fail:
    MEV_RECORD_FAIL 1, RSN_TIMING_SHIFT, rSTAT, 0

    ; #02: LY カウント進行 (100M=0, 120M=1)
.test2:
    call WaitVBlankAndLcdOff
    ld a, %10000001
    ldh [rLCDC], a
    ld b, 24
.t2_w1:
    dec b
    jr nz, .t2_w1
    ldh a, [rLY]
    cp 0
    jr nz, .t2_f1
    ld b, 5
.t2_w2:
    dec b
    jr nz, .t2_w2
    ldh a, [rLY]
    cp 1
    jr nz, .t2_f2
    MEV_RECORD_PASS
    jp .test3
.t2_f1:
    MEV_RECORD_FAIL 2, RSN_TIMING_SHIFT, rLY, 0
    jp .test3
.t2_f2:
    MEV_RECORD_FAIL 2, RSN_TIMING_SHIFT, rLY, 1

    ; #03: SCX=7 Mode 3 遅延
.test3:
    call WaitVBlankAndLcdOff
    ld a, 7
    ldh [rSCX], a
    ld a, %10000001
    ldh [rLCDC], a
.t3_ly1:
    ldh a, [rLY]
    cp 1
    jr nz, .t3_ly1
    ld b, 13
.t3_d:
    dec b
    jr nz, .t3_d
    ldh a, [rSTAT]
    and %00000011
    cp 3
    jr nz, .t3_fail
    MEV_RECORD_PASS
    jp .test4
.t3_fail:
    MEV_RECORD_FAIL 3, RSN_TIMING_SHIFT, rSTAT, 3

    ; #04: VBlank STAT Mode 1 割り込みフラグ
.test4:
    call WaitVBlankAndLcdOff
    xor a
    ldh [rSCX], a
    ld a, %00010000
    ldh [rSTAT], a
    xor a
    ldh [rIF], a
    ld a, %10000001
    ldh [rLCDC], a
.t4_vb:
    ldh a, [rLY]
    cp 144
    jr nz, .t4_vb
    ldh a, [rIF]
    and %00000010
    cp %00000010
    jr nz, .t4_fail
    MEV_RECORD_PASS
    jp MenuFinishTest
.t4_fail:
    MEV_RECORD_FAIL 4, RSN_INTR_ERR, rIF, $02
    jp MenuFinishTest

; ============================================================================
; 3. MALICE_V5 (OAM 破壊未実装ベンチマーク)
; ============================================================================
Suite_MaliceV5:
    ld a, [wBootA]
    MEV_INIT SUITE_MALICE

    call InitOamPattern
    call EnableLcdAndTrapMode2
    ld hl, $FE10
    ld [hl], $FF
    call DisableLcdAndIrq
    ld a, [$FE12]
    cp $AA
    jr z, .t1_u
    MEV_RECORD_PASS
    jp .test2
.t1_u:
    MEV_RECORD_FAIL 1, RSN_OAM_UNIMPL, $FE12, $00

.test2:
    call InitOamPattern
    call EnableLcdAndTrapMode2
    ld hl, $FE20
    ld a, [hl]
    call DisableLcdAndIrq
    ld a, [$FE22]
    cp $AA
    jr z, .t2_u
    MEV_RECORD_PASS
    jp .test3
.t2_u:
    MEV_RECORD_FAIL 2, RSN_OAM_UNIMPL, $FE22, $00

.test3:
    call InitOamPattern
    call EnableLcdAndTrapMode2
    ld hl, $FE30
    inc hl
    call DisableLcdAndIrq
    ld a, [$FE32]
    cp $AA
    jr z, .t3_u
    MEV_RECORD_PASS
    jp .test4
.t3_u:
    MEV_RECORD_FAIL 3, RSN_OAM_UNIMPL, $FE32, $00

.test4:
    call InitOamPattern
    call EnableLcdAndTrapMode2
    ld [wSaveSP], sp
    ld sp, $FE50
    ld bc, $1234
    push bc
    ld hl, wSaveSP
    ld a, [hli]
    ld h, [hl]
    ld l, a
    ld sp, hl
    call DisableLcdAndIrq
    ld a, [$FE4A]
    cp $AA
    jr z, .t4_u
    MEV_RECORD_PASS
    jp MenuFinishTest
.t4_u:
    MEV_RECORD_FAIL 4, RSN_OAM_UNIMPL, $FE4A, $00
    jp MenuFinishTest

InitOamPattern:
    call DisableLcdAndIrq
    ld hl, $FE00
    ld b, 80
.loop:
    ld a, $AA
    ld [hli], a
    ld a, $55
    ld [hli], a
    dec b
    jr nz, .loop
    ret

EnableLcdAndTrapMode2:
    ld a, %00100000
    ldh [rSTAT], a
    ld a, %00000010
    ldh [rIE], a
    xor a
    ldh [rIF], a
    ld a, %10000011
    ldh [rLCDC], a
.wait_active:
    ldh a, [rLY]
    cp 144
    jr nc, .wait_active
    xor a
    ldh [rIF], a
    ei
    halt
    nop
    di
    ret

DisableLcdAndIrq:
    xor a
    ldh [rIE], a
    ldh [rSTAT], a
    ldh [rIF], a
    jp WaitVBlankAndLcdOff

; ============================================================================
; 4. SERIAL_XFER
; ============================================================================
Suite_SerialXfer:
    ld a, [wBootA]
    MEV_INIT SUITE_SERIAL

    ; #01: SB=$FF プルアップ確認
    xor a
    ldh [rIF], a
    ldh [rSB], a
    ld a, $81
    ldh [rSC], a
    ld bc, $0400
.t1_w:
    ldh a, [rSC]
    bit 7, a
    jr z, .t1_d
    dec bc
    ld a, b
    or c
    jr nz, .t1_w
    ld a, $FF
    MEV_RECORD_FAIL 1, RSN_SERIAL_TOUT, rSC, $01
    jp .test2
.t1_d:
    ldh a, [rSB]
    cp $FF
    jr nz, .t1_f
    MEV_RECORD_PASS
    jp .test2
.t1_f:
    MEV_RECORD_FAIL 1, RSN_REG_MISMATCH, rSB, $FF

    ; #02: 転送所要サイクル (4096T = DIV +16)
.test2:
    xor a
    ldh [rDIV], a
    ldh [rSB], a
    ld a, $81
    ldh [rSC], a
.t2_w:
    ldh a, [rSC]
    bit 7, a
    jr nz, .t2_w
    ldh a, [rDIV]
    cp 16
    jr z, .t2_p
    cp 17
    jr z, .t2_p
    MEV_RECORD_FAIL 2, RSN_TIMING_SHIFT, rDIV, 16
    jp .test3
.t2_p:
    MEV_RECORD_PASS

    ; #03: 外部クロック待機中の誤完了・割り込みチェック
.test3:
    xor a
    ldh [rIF], a
    ld a, $55
    ldh [rSB], a
    ld a, $80
    ldh [rSC], a
    ld b, 80
.t3_w:
    dec b
    jr nz, .t3_w
    ldh a, [rIF]
    and %00001000
    jr nz, .t3_ie
    ldh a, [rSC]
    bit 7, a
    jr z, .t3_se
    xor a
    ldh [rSC], a
    MEV_RECORD_PASS
    jp .test4
.t3_ie:
    MEV_RECORD_FAIL 3, RSN_INTR_ERR, rIF, $00
    jp .test4
.t3_se:
    MEV_RECORD_FAIL 3, RSN_REG_MISMATCH, rSC, $80

    ; #04: 転送途中の強制中断 (1024T後停止 -> 2bitシフト確認)
.test4:
    xor a
    ldh [rSB], a
    ld a, $81
    ldh [rSC], a
    ld b, 64
.t4_m:
    dec b
    jr nz, .t4_m
    xor a
    ldh [rSC], a
    ldh a, [rSB]
    cp $00
    jr z, .t4_f
    cp $FF
    jr z, .t4_f
    MEV_RECORD_PASS
    jp MenuFinishTest
.t4_f:
    MEV_RECORD_FAIL 4, RSN_TIMING_SHIFT, rSB, $03
    jp MenuFinishTest

; ============================================================================
; 5. STRESS_LOG (APU CH2 高負荷周波数連続書換・レジスタマスク検証)
; ============================================================================
Suite_StressLog:
    ld a, [wBootA]
    MEV_INIT SUITE_STRESS_LOG

    ; #01: NR52 電源ON/OFF とチャンネル2発音フラグ立ち上がり確認
    xor a
    ldh [rNR52], a          ; APU 全停止
    ldh a, [rNR52]
    and %00001111
    jr nz, .t1_fail

    ld a, $80
    ldh [rNR52], a          ; APU 電源ON
    ld a, $FF
    ldh [rNR51], a
    ld a, $77
    ldh [rNR50], a

    ; CH2 連続周波数スイープ負荷 (256回連続書換)
    ld a, %10000000
    ldh [rNR21], a
    ld a, %11110000
    ldh [rNR22], a
    ld b, 0
.sweep_loop:
    ld a, b
    ldh [rNR23], a          ; $FF18 周波数下位連続書換
    ld a, $87               ; $FF19 トリガ + 上位ビット
    ldh [rNR24], a
    dec b
    jr nz, .sweep_loop

    ; CH2 発音中フラグ (NR52 bit1) が立っているか確認
    ldh a, [rNR52]
    and %00000010
    cp %00000010
    jr nz, .t1_fail
    MEV_RECORD_PASS
    jp .test2
.t1_fail:
    MEV_RECORD_FAIL 1, RSN_APU_MISMATCH, rNR52, $82

    ; #02: Write-only レジスタ ($FF18 NR23) の読み出しオープンバス/ORマスク確認
    ; 実機では NR23 ($FF18) は書き込み専用であり、読み出すと $FF が返る
.test2:
    ld a, $12
    ldh [rNR23], a
    ldh a, [rNR23]
    cp $FF
    jr nz, .t2_fail
    MEV_RECORD_PASS
    jp MenuFinishTest
.t2_fail:
    MEV_RECORD_FAIL 2, RSN_APU_MISMATCH, rNR23, $FF
    jp MenuFinishTest

; ============================================================================
; 6. LINK_TETRIS (通信対戦ハンドシェイク・タイムアウト応答検証)
; ============================================================================
Suite_LinkTetris:
    ld a, [wBootA]
    MEV_INIT SUITE_LINK_TET

    ; #01: マスター側ハンドシェイク送信 ($29) と未接続応答 ($FF) 処理
    xor a
    ldh [rIF], a
    ld a, $29               ; テトリス通信同期バイト
    ldh [rSB], a
    ld a, $81
    ldh [rSC], a
.t1_wait:
    ldh a, [rSC]
    bit 7, a
    jr nz, .t1_wait

    ; 相手未接続時は $FF が返るため無限ループに陥らず抜けられるか確認
    ldh a, [rSB]
    cp $FF
    jr nz, .t1_fail
    MEV_RECORD_PASS
    jp .test2
.t1_fail:
    MEV_RECORD_FAIL 1, RSN_REG_MISMATCH, rSB, $FF

    ; #02: 連続パケット (4バイトバースト) 転送時の IF.3 フラグクリア・再セット確認
.test2:
    ld c, 4
.burst_loop:
    xor a
    ldh [rIF], a
    ld a, c
    ldh [rSB], a
    ld a, $81
    ldh [rSC], a
.b_wait:
    ldh a, [rSC]
    bit 7, a
    jr nz, .b_wait
    ldh a, [rIF]
    and %00001000           ; 各バイトごとに IF.3 が正しく立つか
    jr z, .t2_fail
    dec c
    jr nz, .burst_loop
    MEV_RECORD_PASS
    jp MenuFinishTest
.t2_fail:
    MEV_RECORD_FAIL 2, RSN_INTR_ERR, rIF, $08
    jp MenuFinishTest

; ============================================================================
; 7. POKE_LINK_V12 (高速通信レジスタマスク・ゼロディレイ耐性検証)
; ============================================================================
Suite_PokeLink:
    ld a, [wBootA]
    MEV_INIT SUITE_POKE_LINK

    ; #01: SC ($FF02) 未使用ビット読み出しマスク確認
    ; DMG/MGB では bit1..6 が常に 1 になるため、SC=$00 を書くと $7E が返る
    ; (CGB では bit1 が速度ビットとして R/W 可能なので $7C になる)
    xor a
    ldh [rSC], a
    ldh a, [rSC]
    ld b, a
    ld a, [wBootA]
    cp $11                  ; CGB 判定
    jr z, .check_cgb_sc
    ld a, b
    cp $7E
    jp z, .t1_pass
    MEV_RECORD_FAIL 1, RSN_REG_MISMATCH, rSC, $7E
    jp .test2
.check_cgb_sc:
    ld a, b
    cp $7C
    jp z, .t1_pass
    MEV_RECORD_FAIL 1, RSN_REG_MISMATCH, rSC, $7C
.t1_pass:
    MEV_RECORD_PASS

    ; #02: 連続バースト転送時の最小所要サイクル下限チェック (ゼロディレイ禁止)
    ; 2バイト連続転送で DIV が最低 32 カウント (8192T) 進むか検証
.test2:
    xor a
    ldh [rDIV], a
    ld c, 2
.p2_loop:
    ld a, $AA
    ldh [rSB], a
    ld a, $81
    ldh [rSC], a
.p2_wait:
    ldh a, [rSC]
    bit 7, a
    jr nz, .p2_wait
    dec c
    jr nz, .p2_loop

    ldh a, [rDIV]
    cp 32                   ; 2バイト = 8192T = DIV +32 以上かかるはず
    jr c, .t2_zero_delay
    MEV_RECORD_PASS
    jp MenuFinishTest
.t2_zero_delay:
    MEV_RECORD_FAIL 2, RSN_TIMING_SHIFT, rDIV, 32
    jp MenuFinishTest

; ============================================================================
; 文字列テーブル ＆ 内蔵 8x8 ASCII フォント (0x20..0x5F)
; ============================================================================
SECTION "StringsAndFont", ROM0[$1600]

ItemNameTable:
    dw StrItem0, StrItem1, StrItem2, StrItem3, StrItem4, StrItem5, StrItem6

StrTitle:      db "MUSASHIGB SUITE", 0
StrSubTitle:   db "ALL-IN-ONE V1.0", 0
StrItem0:      db "1.MEV_SELFTEST", 0
StrItem1:      db "2.STAT_EDGE", 0
StrItem2:      db "3.MALICE_V5", 0
StrItem3:      db "4.SERIAL_XFER", 0
StrItem4:      db "5.STRESS_LOG", 0
StrItem5:      db "6.LINK_TETRIS", 0
StrItem6:      db "7.POKE_LINK_V12", 0
StrHelpMenu:   db "UP/DN:SEL  A:RUN", 0
StrRunning:    db "RUNNING TEST...", 0
StrPassHdr:    db "PASS (", 0
StrFailHdr:    db "FAIL (", 0
StrHwLabel:    db "HW:", 0
StrSpdLabel:   db " SP:", 0
StrDivLabel:   db " DV:", 0
StrAllPassed:  db "ALL CHECKS PASSED!", 0
StrHelpResult: db "PRESS B TO RETURN", 0

Font8x8_1bpp:
    db $00,$00,$00,$00,$00,$00,$00,$00 ; $20 ' '
    db $18,$18,$18,$18,$18,$00,$18,$00 ; $21 '!'
    db $6C,$6C,$6C,$00,$00,$00,$00,$00 ; $22 '"'
    db $36,$36,$7F,$36,$7F,$36,$36,$00 ; $23 '#'
    db $0C,$3E,$60,$3C,$06,$7C,$18,$00 ; $24 '$'
    db $62,$66,$0C,$18,$30,$66,$46,$00 ; $25 '%'
    db $38,$6C,$38,$76,$DC,$CC,$76,$00 ; $26 '&'
    db $18,$18,$30,$00,$00,$00,$00,$00 ; $27 '''
    db $0C,$18,$30,$30,$30,$18,$0C,$00 ; $28 '('
    db $30,$18,$0C,$0C,$0C,$18,$30,$00 ; $29 ')'
    db $00,$66,$3C,$FF,$3C,$66,$00,$00 ; $2A '*'
    db $00,$18,$18,$7E,$18,$18,$00,$00 ; $2B '+'
    db $00,$00,$00,$00,$00,$18,$18,$30 ; $2C ','
    db $00,$00,$00,$7E,$00,$00,$00,$00 ; $2D '-'
    db $00,$00,$00,$00,$00,$18,$18,$00 ; $2E '.'
    db $06,$0C,$18,$30,$60,$C0,$80,$00 ; $2F '/'
    db $3C,$66,$6E,$76,$66,$66,$3C,$00 ; $30 '0'
    db $18,$38,$18,$18,$18,$18,$7E,$00 ; $31 '1'
    db $3C,$66,$06,$0C,$18,$30,$7E,$00 ; $32 '2'
    db $3C,$66,$06,$1C,$06,$66,$3C,$00 ; $33 '3'
    db $0C,$1C,$3C,$6C,$7E,$0C,$0C,$00 ; $34 '4'
    db $7E,$60,$7C,$06,$06,$66,$3C,$00 ; $35 '5'
    db $1C,$30,$60,$7C,$66,$66,$3C,$00 ; $36 '6'
    db $7E,$66,$06,$0C,$18,$18,$18,$00 ; $37 '7'
    db $3C,$66,$66,$3C,$66,$66,$3C,$00 ; $38 '8'
    db $3C,$66,$66,$3E,$06,$0C,$38,$00 ; $39 '9'
    db $00,$18,$18,$00,$00,$18,$18,$00 ; $3A ':'
    db $00,$18,$18,$00,$00,$18,$18,$30 ; $3B ';'
    db $06,$0C,$18,$30,$18,$0C,$06,$00 ; $3C '<'
    db $00,$00,$7E,$00,$7E,$00,$00,$00 ; $3D '='
    db $60,$30,$18,$0C,$18,$30,$60,$00 ; $3E '>'
    db $3C,$66,$06,$0C,$18,$00,$18,$00 ; $3F '?'
    db $3C,$66,$6E,$6A,$6E,$60,$3C,$00 ; $40 '@'
    db $18,$3C,$66,$66,$7E,$66,$66,$00 ; $41 'A'
    db $7C,$66,$66,$7C,$66,$66,$7C,$00 ; $42 'B'
    db $3C,$66,$60,$60,$60,$66,$3C,$00 ; $43 'C'
    db $78,$6C,$66,$66,$66,$6C,$78,$00 ; $44 'D'
    db $7E,$60,$60,$78,$60,$60,$7E,$00 ; $45 'E'
    db $7E,$60,$60,$78,$60,$60,$60,$00 ; $46 'F'
    db $3C,$66,$60,$6E,$66,$66,$3E,$00 ; $47 'G'
    db $66,$66,$66,$7E,$66,$66,$66,$00 ; $48 'H'
    db $3C,$18,$18,$18,$18,$18,$3C,$00 ; $49 'I'
    db $1E,$0C,$0C,$0C,$0C,$6C,$38,$00 ; $4A 'J'
    db $66,$6C,$78,$70,$78,$6C,$66,$00 ; $4B 'K'
    db $60,$60,$60,$60,$60,$60,$7E,$00 ; $4C 'L'
    db $63,$77,$7F,$6B,$63,$63,$63,$00 ; $4D 'M'
    db $66,$76,$7E,$7E,$6E,$66,$66,$00 ; $4E 'N'
    db $3C,$66,$66,$66,$66,$66,$3C,$00 ; $4F 'O'
    db $7C,$66,$66,$7C,$60,$60,$60,$00 ; $50 'P'
    db $3C,$66,$66,$66,$6A,$6C,$36,$00 ; $51 'Q'
    db $7C,$66,$66,$7C,$6C,$66,$66,$00 ; $52 'R'
    db $3C,$66,$60,$3C,$06,$66,$3C,$00 ; $53 'S'
    db $7E,$18,$18,$18,$18,$18,$18,$00 ; $54 'T'
    db $66,$66,$66,$66,$66,$66,$3C,$00 ; $55 'U'
    db $66,$66,$66,$66,$66,$3C,$18,$00 ; $56 'V'
    db $63,$63,$63,$6B,$7F,$77,$63,$00 ; $57 'W'
    db $66,$66,$3C,$18,$3C,$66,$66,$00 ; $58 'X'
    db $66,$66,$66,$3C,$18,$18,$18,$00 ; $59 'Y'
    db $7E,$06,$0C,$18,$30,$60,$7E,$00 ; $5A 'Z'
    db $3C,$30,$30,$30,$30,$30,$3C,$00 ; $5B '['
    db $C0,$60,$30,$18,$0C,$06,$02,$00 ; $5C '\'
    db $3C,$0C,$0C,$0C,$0C,$0C,$3C,$00 ; $5D ']'
    db $10,$38,$6C,$C6,$00,$00,$00,$00 ; $5E '^'
    db $00,$00,$00,$00,$00,$00,$00,$FF ; $5F '_'

; ============================================================================
; ワーク変数領域 ($C100〜: MEV1 領域 $C000-$C0FF と完全分離)
; ============================================================================
SECTION "MenuVars", WRAM0[$C100]
wBootA:      ds 1
wCursor:     ds 1
wPadPrev:    ds 1
wPadTrig:    ds 1
wRecDispCnt: ds 1
wRecIdx:     ds 1
wSaveSP:     ds 2
