; ============================================================================
; malice_v5.asm - OAM Corruption 細分化ベンチマークROM [Revised]
; ============================================================================
INCLUDE "hardware.inc"
INCLUDE "evidence.inc"

SECTION "Header", ROM0[$0100]
    nop
    jp Main
    ds $150 - @, 0

; STAT 割り込みベクタ ($0048) - Mode 2 の頭を捕捉して即リターン
SECTION "StatVector", ROM0[$0048]
    reti

SECTION "Main", ROM0[$0150]
Main:
    di
    ld sp, $FFFE
    MEV_INIT SUITE_MALICE

    ; ------------------------------------------------------------------------
    ; Test #01: Mode 2 中の OAM 書き込み破壊 (Write Corruption)
    ; 偶数番地 ($FE12) は $AA で初期化されているため、$AA のままなら未実装
    ; ------------------------------------------------------------------------
    call InitOamPattern
    call EnableLcdAndTrapMode2
    ld hl, $FE10
    ld [hl], $FF        ; Mode 2 突入直後に書き込み
    call DisableLcdSafe
    ld a, [$FE12]       ; 偶数番地 = 初期値 $AA
    cp $AA
    jr z, .t1_unimpl
    MEV_RECORD_PASS
    jp .test2
.t1_unimpl:
    MEV_RECORD_FAIL 1, RSN_OAM_UNIMPL, $FE12, $00

    ; ------------------------------------------------------------------------
    ; Test #02: Mode 2 中の OAM 読み出し破壊 (Read Corruption)
    ; ------------------------------------------------------------------------
.test2:
    call InitOamPattern
    call EnableLcdAndTrapMode2
    ld hl, $FE20
    ld a, [hl]          ; Mode 2 突入直後に読み出すだけ
    call DisableLcdSafe
    ld a, [$FE22]       ; 偶数番地 = 初期値 $AA
    cp $AA
    jr z, .t2_unimpl
    MEV_RECORD_PASS
    jp .test3
.t2_unimpl:
    MEV_RECORD_FAIL 2, RSN_OAM_UNIMPL, $FE22, $00

    ; ------------------------------------------------------------------------
    ; Test #03: Mode 2 中の 16bit INC/DEC 破壊 (IDU Glitched Read)
    ; ------------------------------------------------------------------------
.test3:
    call InitOamPattern
    call EnableLcdAndTrapMode2
    ld hl, $FE30
    inc hl              ; Mode 2 突入直後に IDU が $FE30 を出力
    call DisableLcdSafe
    ld a, [$FE32]       ; 偶数番地 = 初期値 $AA
    cp $AA
    jr z, .t3_unimpl
    MEV_RECORD_PASS
    jp .test4
.t3_unimpl:
    MEV_RECORD_FAIL 3, RSN_OAM_UNIMPL, $FE32, $00

    ; ------------------------------------------------------------------------
    ; Test #04: Mode 2 中の PUSH による複数行連鎖破壊
    ; ------------------------------------------------------------------------
.test4:
    call InitOamPattern
    call EnableLcdAndTrapMode2
    ld [wSaveSP], sp
    ld sp, $FE50
    ld bc, $1234
    push bc             ; Mode 2 突入直後にスタックプッシュ
    ld hl, wSaveSP
    ld a, [hli]
    ld h, [hl]
    ld l, a
    ld sp, hl           ; 元の SP を直接復元
    call DisableLcdSafe
    ld a, [$FE4A]       ; 偶数番地 = 初期値 $AA
    cp $AA
    jr z, .t4_unimpl
    MEV_RECORD_PASS
    jp .all_done
.t4_unimpl:
    MEV_RECORD_FAIL 4, RSN_OAM_UNIMPL, $FE4A, $00

.all_done:
    MEV_FINISH

; ----------------------------------------------------------------------------
; OAM ($FE00-$FE9F) を偶数=$AA, 奇数=$55 で初期化
; ----------------------------------------------------------------------------
InitOamPattern:
    call DisableLcdSafe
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

; ----------------------------------------------------------------------------
; LCD を ON にし、STAT Mode 2 割り込み + HALT で Mode 2 の頭を確実に捕捉
; ----------------------------------------------------------------------------
EnableLcdAndTrapMode2:
    ld a, %00100000     ; STAT bit5: Mode 2 (OAM) 割り込み有効
    ldh [rSTAT], a
    ld a, %00000010     ; IE bit1: LCD STAT 割り込み有効
    ldh [rIE], a
    xor a
    ldh [rIF], a
    ld a, %10000011     ; LCD ON, OBJ ON, BG ON
    ldh [rLCDC], a

    ; まず VBlank (LY >= 144) を抜けて通常ラインに入るのを待つ
.wait_active:
    ldh a, [rLY]
    cp 144
    jr nc, .wait_active

    ; 次のラインの Mode 2 開始割り込みまで HALT で待機（ジッタ最小化）
    xor a
    ldh [rIF], a
    ei
    halt
    nop
    di
    ret

DisableLcdSafe:
    xor a
    ldh [rIE], a
    ldh [rSTAT], a
    ldh [rIF], a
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

SECTION "Vars", WRAM0[$C100]
wSaveSP: ds 2

SECTION "Runtime", ROM0[$0500]
    MEV_RUNTIME
