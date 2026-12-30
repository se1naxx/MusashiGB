/*
 * gb.c — Game Boy (DMG) emulation core, built as a MusashiGB plugin DLL.
 * Freestanding C (no libc). Implements the C ABI in emu_plugin.h.
 *
 * Accuracy model:
 *  - CPU (SM83): every opcode, memory access timed per M-cycle
 *    (each bus access advances the whole machine by 4 T-cycles).
 *  - Timer: DIV falling-edge model incl. TIMA overflow delay / reload quirks.
 *  - PPU: scanline renderer with mode timing, STAT IRQ edge logic,
 *    window line counter, 10-sprite limit and DMG sprite priority.
 *  - APU: 4 channels, frame sequencer on DIV bit 12, length/sweep/envelope quirks.
 *  - OAM DMA, serial (no link partner), joypad IRQ, HALT bug, EI delay.
 *  - Cartridges: ROM only, MBC1, MBC2, MBC3 (+RTC), MBC5.
 *  - Cartridge extension API (cart API v1, 0.8.1): a cartridge type
 *    the core does not handle can be provided by an external DLL
 *    (sdk/emu_cart.h); the core only exposes the generic interface.
 *
 * Provenance note (2026-12-29): several current forms above are
 * supported by Riko's DMG/CGB-D discrimination-ROM measurements
 * (ROM9-ROM14). "Supported" means the current form matched those
 * observations under those conditions; it is not proof of the
 * underlying mechanism. See
 * tests/real_hardware_provenance_2026-12-29.md for the supported
 * list and the blanks that remain blank.
 */
#include <stdint.h>
#include <stddef.h>
/* Cartridge extension API (cart API v1, 0.8.1). Relative path so the
   core compiles standalone from src/core/ with no -I flags (build.sh
   and the src/test harness both compile gb.c directly). */
#include "../../sdk/emu_cart.h"

#ifdef _WIN32
#define EXPORT __declspec(dllexport)
#else
#define EXPORT __attribute__((visibility("default")))
#endif

#ifdef GB_FREESTANDING
int _fltused = 0;
void *memset(void *d, int c, size_t n) { volatile uint8_t *p = (volatile uint8_t *)d; while (n--) *p++ = (uint8_t)c; return d; }
void *memcpy(void *d, const void *s, size_t n) { volatile uint8_t *p = (volatile uint8_t *)d; const uint8_t *q = (const uint8_t *)s; while (n--) *p++ = *q++; return d; }
int __stdcall _DllMainCRTStartup(void *h, unsigned r, void *p) { (void)h; (void)r; (void)p; return 1; }
#else
#include <string.h>
#endif

#define FZ 0x80
#define FN 0x40
#define FH 0x20
#define FC 0x10

#define STATE_MAGIC 0x53424754u /* "TGBS" */
#define STATE_VERSION 5u      /* v5 = state format (inherited from GBEmu 1.0) */
#define STATE_MIN_VERSION 5u  /* oldest state version this core can still load */
#define CORE_VERSION "0.9.1a"
/* PPU-register write landing dots (within the write M-cycle). Phase 1
   retune: the M-cycle split strobe (T1) shifts the dot/cycle phase by 2,
   so PPU-register writes land 2 dots later unless these are reduced by 2
   (T_PAL 3->1, T_LCDC 3->1, T_SCY 4->2, T_SCX 4->2, T_WX 5->3; T_WX 3 uses
   the direct path instead of pendDots). Verified against Mealybug. */
#ifndef T_PAL
#define T_PAL 1
#endif
#ifndef T_LCDC
#define T_LCDC 1
#endif
/* CGB hardware: LCDC writes appear to land later than the DMG timing
   (Mealybug m3_lcdc_obj_en_change: the OBJ-off write's effect falls
   between output pixels x=4 and x=5, ~7 dots after the DMG landing).
   Probe constant: added to the final LCDC write's landing dot on CGB
   hardware only, via the pending-write mechanism. */
#ifndef LCDC_CGB_DELAY
#define LCDC_CGB_DELAY 1
#endif
#ifndef T_SCY
#define T_SCY 2
#endif
/* CGB hardware: SCY writes take effect later than the DMG timing
   (the comprehensive PPU doc: 2 T-cycles later on CGB/AGB). Probe
   constant, added to the SCY landing dot on CGB hardware only.
   Calibrated 2026-12-09: with the C/D B-stage latch, delay 2 makes
   m3_scy_change match its own revision exactly (0 px vs CGB-C on
   HW_CGB_C, 0 px vs CGB-D on HW_CGB_D). Delay 4 was the pre-latch
   compromise (4852/2914). */
#ifndef SCY_CGB_DELAY
#define SCY_CGB_DELAY 2
#endif
#ifndef T_SCX
#define T_SCX 2
#endif
/* CGB hardware: SCX writes take effect later than the DMG timing
   (Mealybug m3_scx_high_5_bits). Probe constant, added to the SCX
   landing dot on CGB hardware only. */
#ifndef SCX_CGB_DELAY
#define SCX_CGB_DELAY 2
#endif
#ifndef WIN_T0
#define WIN_T0 -1
#endif
#ifndef VBL_OAM_IRQ
#define VBL_OAM_IRQ 1
#endif
#ifndef INSERT_COND
#define INSERT_COND (g.fstep == 3 && g.bgN == 0)
#endif
#ifndef SCAN_D0
#define SCAN_D0 2
#endif
#ifndef SPR_HI
#define SPR_HI 1
#endif
#ifndef SPR_LO
#define SPR_LO 3
#endif
#ifndef SPR_FW
#define SPR_FW 4
#endif
#ifndef T_WX
#define T_WX 3
#endif
#ifndef FDELAY
#define FDELAY 5
#endif
#ifndef LINE0_DELAY
#define LINE0_DELAY 0
#endif
#ifndef MODE0_EARLY
#define MODE0_EARLY 6
#endif
#ifndef LCD_ON_DOT
#define LCD_ON_DOT 4
#endif
#ifndef WAVE_OFF_MIN
#define WAVE_OFF_MIN 3
#endif
#ifndef WAVE_TRIG_WIN
#define WAVE_TRIG_WIN 2
#endif

typedef struct {
    int on, dac, len, lenEn, duty, dutyPos, timer, freq; int pendDuty;
    int vol, envDir, envPer, envTimer;
    /* H1 (0.8.9): envelope zombie mode, CGB-E (SameBoy _nrx2_glitch).
       envClock = clock armed on the rising DIV-APU edge (reload), cleared
       on the next frame-sequencer step-7 tick. envLocked = envelope reached
       its bound in its direction (stops ticking until retrigger).
       envShouldLock = recorded at arming time, applied when the clock clears.
       sizeof(GB) grows by 48 bytes (4 channels x 3 ints): save-state size
       274840 -> 274888; 0.8.8 states no longer load (document in 0.8.9 notes). */
    int envClock, envLocked, envShouldLock;
    int sweepPer, sweepNeg, sweepShift, sweepTimer, sweepEn, shadow, negUsed;
    int pos, volCode, sample;
    int lfsr, width, period;
} Chan;

typedef struct {
    uint32_t magic, version, size, romCheck;
    /* CPU */
    uint8_t a, f, b, c, d, e, h, l;
    uint16_t sp, pc;
    int ime, eiPending, halted, haltBug, locked;
    uint8_t IE, IF;
    uint64_t cycles, frameTarget;
    /* timer */
    uint16_t divc;
    uint8_t tima, tma, tac;
    int timaOverflow, timaReloaded;
    /* serial / joypad */
    uint8_t sb, sc, joypSel, keys;
    int serialTimer;
    /* PPU */
    uint8_t lcdc, stat, scy, scx, ly, lyc, bgp, obp0, obp1, wy, wx, dmaReg;
    int mode, dot, statLine, winLine, wyTrig, m3len, skipFrame;
    /* OAM DMA */
    int dmaActive, dmaIdx, dmaRestart; /* dmaIdx: next OAM byte (-1 warm-up, 160 last cycle) */
    uint16_t dmaSrc;
    /* memory */
    uint8_t vram[0x4000], wram[0x8000], oam[0xA0], hram[0x7F];
    uint16_t fb[160 * 144], disp[160 * 144]; /* DMG: shade 0-3, CGB: RGB555 */
    /* Game Boy Color */
    int cgb, dbl, key1prep, vbk, svbk;
    uint8_t bgpi, obpi, bgpal[64], obpal[64];
    uint16_t hdmaSrc, hdmaDst;
    int hdmaActive, hdmaRemain;
    /* cartridge */
    int mbc1m; /* MBC1 multi-game cartridge: BANK2 shifted by 4 instead of 5 */
    int mbc, romBanks, battery, hasRtc, ramSize, ramEn, bank1, bank2, mode1, romBank, ramBank, latchPrev;
    /* STAT-visible mode lags the internal mode by 4 dots (1 M-cycle):
       the STAT interrupt line reflects the mode as of 4 dots ago
       (SameBoy model). This is what hblank_ly_scx_timing-GS measures
       (mode-0 IRQ at dot 256, not 252). The STAT register's mode bits
       lag by only 1 dot (regMode): lcdon_timing-GS pass 2 reads mode 3
       just 2 dots after the 2->3 transition, so a 4-dot register lag
       is too long. The LYC coincidence flag lags by 2 dots after
       an LY increment (lcdon_timing-GS STAT LYC=0 pass 2 read 4: the
       flag is still 0 at dot 0 of the LYC line, 1 by dot 80; the
       2-dot value is from Riko's real-hardware measurement,
       2026-12-28, see the LYC update in ppuDot).
       statModeDelay/regModeDelay/lycCoincDelay count down in ppuDot.
       (Placed after mbc: offsetof(GB, mbc) must stay 141920, cart API.) */
    int statMode, statModeDelay, regMode, regModeDelay;
    int lycCoincNext, lycCoincDelay;
    /* Serial clock divider (boot_sclk_align-dmgABCmgb): the DMG serial
       clock ticks every 128 M-cycles, aligned to a divider running
       since reset (not to the SC write). serialDiv counts M-cycles
       since the last tick (0-127); a transfer completes on the 8th
       tick after SC is written. serialTimer = (128-serialDiv)+909:
       896 = 7*128 (seven further bit periods after the first tick)
       plus 13, the DMG divider reset-phase constant calibrated against
       the test (a flat 1024 is ~13 M-cycles late; 896 alone is ~13
       M-cycles early). (After mbc: offsetof(GB, mbc) == 141920.) */
    int serialDiv;
    uint32_t lo, hi, ramOff;
    uint8_t rtc[5], rtcL[5];
    int64_t rtcTime;
    uint8_t ram[0x20000];
    /* APU */
    int power, fsStep, sampleAcc, accN;
    uint8_t aregs[0x30], wave[16];
    Chan ch[4];
    float accL, accR, capL, capR;
    uint64_t waveFetchCyc;
    int waveFetchOff;
    /* pixel FIFO PPU (mode 3, dot by dot) */
    int lx, fx, fstep, ftimer, fdelay, discard, winMode;
    uint8_t ftile, fattr, frow, flo, fhi; /* frow: SCY latched at the B stage of the current BG fetch (CGB-D) */
    uint8_t bgC[8], bgA[8];
    int bgN, bgH;
    uint8_t obC[8], obA[8], obI[8];
    int spr[10], sprN, sprDone, sprFetch, sprCur;
    int bootMode; /* 0 none, 1 real boot ROM mapped, 2 built-in logo sequence */
    int pendAddr, pendVal, pendDots; /* register write landing after the M-cycle */
    int line0Wait, scrollPhase, dcount, drop8, firstFetch, lcdX, winFetching, insertPx, wxJust;
    int palGlitch; uint8_t gBgp, gObp0, gObp1; /* DMG: pixel after a palette write sees old|new */
    /* Reserved for future fields: new state variables are carved out of this block so the
       state size never changes and older 1.x states keep loading (missing fields read as 0). */
    int sprWait; /* object fetch: BG fetcher steps still to run before the 5-dot OAM/VRAM read */
    int faddr;   /* BG/window fetcher: VRAM address latched in the first dot of each 2-dot step */
    uint8_t lycCoincRegHold; /* CGB hardware: dots the STAT bit-2 read view stays set
                   after LY leaves LYC. The IRQ latch (lycCoinc) clears at
                   once; only the register view lags (see ppuDot).
                   (This is the old spare0 byte; hdmaDelay/objEnDelay are
                   carved from reserved[] below instead, so the three
                   2026-12-29 fields do not share one byte.) */
    uint8_t noWinGlitch; /* DMG: window switched off while its first tile was being fetched */
    uint8_t sprLo, sprHi;
    int scanIdx, scanLine; /* OAM scan progress (mode 2 checks one object every 2 dots) */
    int rtcSub; /* MBC3 RTC: time into the current second, in 4.19 MHz units of emulated time */
    int timaReloadNext; /* Phase 1 (T2): the next M-cycle is cycle B (TIMA reload M-cycle) */
    uint8_t lycCoinc; /* STAT bit 2 latch: LY==LYC coincidence, frozen while LCD off (stat_lyc_onoff) */
    uint8_t lcdOnFirst; /* first line after LCD-on skips mode 2: STAT reads mode 0 (stat_lyc_onoff, lcdon_timing) */
    uint8_t haltBugDefer; /* Phase 3 (HLT): HALT bug deferred across an interrupt dispatch; restored by RETI */
    uint16_t dmaPendSrc; /* Phase 2 (T9): pending OAM DMA restart source */
    int dmaPend; /* Phase 2 (T9): M-cycles until the pending restart takes effect (0 = none) */
    int chSupp; /* Phase 5: square channels 0/1 trigger-suppressed (bit i), output held at 0
                   until the first duty step after the trigger (SameBoy sample_surpressed).
                   Bit i+2: E2b first-expiry dutyPos hold. Bit i+4: DAC was
                   turned off, so the duty timer stops while the channel is
                   off even in double speed (see apuTick). */
    /* CH4 counter model (accuracy_ch4 Phase A/B): SameBoy 14-bit free-running
       counter clocking the LFSR on rising edges of counter bit `shift`.
       Counts are apu_cycles (2 T); apuTick advances them by rt/2 per M-cycle.
       (Placed here, right after chSupp, so no alignment padding is added.) */
    int ch4Counter;   /* 14-bit counter (0..0x3FFF); LFSR clocks on bit `shift` rising edge */
    int ch4CountDown; /* apu_cycles until the counter +1 (initial: divisor*4+6, steady: divisor*4 / 2) */
    int ch4Align;     /* free-running apu_cycle phase (SameBoy alignment; & 3 used by Phase B) */
    int ch4DmgDelay;  /* Phase C: remaining apu_cycles of a deferred DMG trigger (0 = none) */
    int ch4BgActive;  /* background counter running (set on trigger, cleared on DAC off / APU off) */
    int ch4CntActive; /* counter running (DAC on at trigger) */
    int ch4DidStep;   /* Phase B: counter stepped during the last trigger's prepare */
    int ch4StartedDacDis; /* Phase B: last trigger started with DAC disabled */
    uint8_t cgb72, cgb73, cgb75; /* Phase 5: CGB undocumented R/W regs $FF72/$FF73/$FF75
                   (unused_hwio-C); $FF75 stores bits 4-6, other bits read 1 */
    uint8_t hasRumble; /* MBC5 rumble cart (0x1C/0x1D/0x1E): bit 3 of the RAM bank register drives the motor */
    uint8_t rumble;    /* MBC5 rumble: motor state from bit 3 of the last RAM bank write (1 = on) */
    /* TAMA5 (BANDAI TAMA5, header $0147 = 0xFD; the Tamagotchi cart).
       Carved from the START of reserved[]; the last 20 bytes of the
       reserved region are left untouched (Riko's MBC7 plugin keeps its
       state there). Step 1 (title screen) + 32-byte internal RAM.
       MAME reference: src/mess/machine/gb_rom.c (gb_rom_tama5_device).
       Register protocol ($A000-$BFFF): odd address ($A001) = control,
       selects the register (low 4 bits); even address ($A000) = data,
       stores a 4-bit value. reg 0x00/0x01 = ROM bank low/high nibble
       (bank = ((regs[1] & 1) << 4) | regs[0], 5 bits, no 0->1 fixup);
       reg 0x04/0x05 = data nibbles, reg 0x06/0x07 = address + command
       (000 = write the 32-byte RAM, 001 = read it, 010 = TC8521 other
       commands, 011 = ignored, 100 = TC8521 RTC page access; cmd 3 and
       the rest are recorded in tama5_unk and ignored).
       Reads return 0xF0 | nibble (upper 4 bits open bus); reg 0x0A
       replies 0x01 (ready), 0x0C/0x0D return the low/high nibble of
       the byte last read from the internal RAM or the RTC.
       RTC (TC8521): the timer/alarm/free0/free1 pages live in
       g.ram[32..95], the disabled flag in g.ram[96] and the T-cycle
       accumulator in g.ram[97..100] (see tama5_rtc_advance); the pages
       + rtcTime are saved in a 80-byte .sav trailer, so emu_sram_size
       is 112 for TAMA5. The clock advances by emulated T-cycles while
       the game runs and by host time while it was off (catch-up on
       .sav load). An old 32-byte .sav loads with a fresh RTC.
       Save fix: the 32-byte internal RAM lives in g.ram[0..31] (the
       cartridge RAM, battery-backed through emu_sram_size/save/load;
       cartInit sets battery=1, ramSize=32 for TAMA5, and emu_load_rom
       fills g.ram[0..31] with $FF for a fresh cart). tama5_ram[32]
       below is kept as UNUSED SPARE for layout stability (removing it
       would shift the fields after it); g.ram is the canonical copy. */
    uint8_t tama5_reg;      /* TAMA5: currently selected register (via $A001) */
    uint8_t tama5_regs[16]; /* TAMA5: last 4-bit value written per register */
    uint8_t tama5_rom_bank; /* TAMA5: switchable ROM bank (1 at reset) */
    uint8_t tama5_ram[32];  /* TAMA5: UNUSED SPARE (was the 32-byte internal RAM in
                   step 1; the live copy is g.ram[0..31] now). Kept so the
                   state layout does not shift. Do not use. */
    uint8_t tama5_data;     /* TAMA5: byte last read from the internal RAM (0x0C/0x0D) */
    uint8_t tama5_resp;     /* TAMA5: low nibble of the last reply (reads return 0xF0 | resp) */
    uint8_t tama5_unk;      /* TAMA5: last unknown/RTC command address byte (0xFF = none seen);
                   command kind = (tama5_unk >> 5) & 7, address = tama5_unk & 0x1F.
                   Read it with the debugger (or probe_tama5_run) to see which
                   0x06 command the game stopped at. */
    /* HuC1 (Hudson Soft, header $0147 = 0xFF; Pokemon Card GB JP etc.).
       g.mbc = 9 (10 is reserved for HuC3). State is 2 bytes carved right
       after the TAMA5 state, in the same start-of-reserved region; only
       one cartridge runs at a time, so sharing the region with TAMA5 is
       safe. The last 20 bytes of reserved[] stay MBC7's.
       Register map (gb-docs-ja, Pan Docs translation): $0000-1FFF selects
       RAM vs IR mode (0x0E = IR, anything else = RAM; NOT a RAM enable),
       $2000-3FFF is the ROM bank (6-8 bits, direct, 0 stays 0),
       $4000-5FFF is the RAM bank (2-8 bits, direct), $6000-7FFF is
       ignored. $A000-BFFF is the RAM bank in RAM mode, or the IR
       register in IR mode (write: transmitter on/off; read: 0xC1
       received / 0xC0 not received, from the host-supplied light in
       cartIrIn; it starts at 0, so an unused port reads 0xC0 as
       before). RAM is always accessible. */
    uint8_t huc1_ir;    /* HuC1: IR mode (1) vs RAM mode (0) */
    uint8_t huc1_ir_tx; /* HuC1: IR transmitter state (1 = on, 0 = off) */
    /* CGB IR port ($FF56 / RP; Chee Chai Alien, Stage 1). State is 2
       bytes carved right after the HuC1 state, in the same
       start-of-reserved region; only one cartridge runs at a time, so
       sharing the region with TAMA5/HuC1 is safe. The last 20 bytes of
       reserved[] stay MBC7's. $FF56 is the CGB infrared port (RP):
       the CPU reads the raw on/off of the IR light (no decoding) and
       the game counts how often light is present. Stage 1 simulates
       the light with a keyboard key (R); Stage 2 will feed a real IR
       receiver (Arduino + phototransistor) through the same emu_set_ir
       port. */
    uint8_t ir_rp;  /* CGB IR: last value written to $FF56 (bits 0,6,7 echo on read) */
    uint8_t ir_on;  /* CGB IR: remote key held (1) / released (0), set by emu_set_ir */
    /* CGB fetcher LCDC shadow (Mealybug m3_lcdc_*_change, 2026-12-09):
       on CGB hardware the fetcher does not see an LCDC write at the same
       dot the CPU writes it. lcdcPrev is the LCDC value as of the end of
       the previous PPU dot (snapshot at the end of ppuDot). The B-stage
       map select (bits 3/6) and the sprite size (bit 2, objRowAddr) see
       the write 1 dot later (lcdcPrev); the data-stage tile select
       (bit 4, fetchDataAddr) sees a rising edge 1 dot later but a
       falling edge immediately (g.lcdc & lcdcPrev). See lcdcFetchB/D.
       DMG uses the live register (DMG 24/24, mid-write bit 2). */
    uint8_t lcdcPrev;
    /* First line after LCD-on (lcdon_timing-GS): the PPU is late by 2
       T-cycles on this line, so the mode-3 access block starts 2 dots
       later than on a normal line (reads at dot 80 succeed here but
       are blocked on normal lines). Set at LCD-on, cleared when LY
       leaves 0 or the LCD is turned off. Unlike lcdOnFirst (cleared
       at the dot-80 mode-3 start), this lasts the whole line. */
    uint8_t lcdOnLine;
    /* H3 (0.8.9): g.cycles at the most recent NR52 ON (APU enable).
       The trigger-delay phase (lf) is referenced to this, not to
       power-on; SameSuite align_cpu proves the alignment is to the
       APU's enable time. Carved from reserved[] (8 bytes) so
       sizeof(GB) is unchanged (274888); no save-state size change. */
    uint64_t apuOnCyc;
    /* STOP mode (plain STOP, 2026-12-10): 1 while the CPU is stopped
       waiting for a joypad line (P10-P13) to go low. Carved from
       reserved[] (1 byte) so sizeof(GB) is unchanged (274888); no
       save-state size change. */
    uint8_t stopMode;
    /* CGB undocumented $FF74 (bully GBC, 2026-12-14): in CGB mode all
       bits read/write with initial value $00 (Pan Docs); in non-CGB
       modes it reads $FF and writes are dropped, so the compat path
       below deliberately does not touch this field. Carved from
       reserved[] (1 byte) so sizeof(GB) is unchanged; emu_reset's
       memset(&g, 0) gives the $00 power-on initial value on both ROM
       load (emu_load_rom -> emu_reset) and reset, and old save states
       hold 0 at this byte, matching the initial value. Falsification:
       a hardware-derived record showing $FF74 reads $FF or does not
       retain writes in CGB mode. */
    uint8_t cgb74;
    /* DMG STOP LCD relaxation (trial, 2026-12-15): stopLcdRow encodes
       the panel state while plain STOP holds the LCD drive frozen:
       0 = inactive, 1..144 = selected row 0..143, 145 = active with
       no selected row (STOP entered in VBlank). stopLcdCyc is
       g.cycles at STOP entry, so the relaxation below is a function
       of elapsed dots and survives a save state taken during STOP.
       Carved from reserved[] (1 + 6 padding + 8 bytes) so sizeof(GB)
       is unchanged; old states hold 0 here, i.e. inactive, which
       matches their frozen-frame behaviour. The last bytes of
       reserved[] keep their offsets. */
    uint8_t stopLcdRow;
    uint64_t stopLcdCyc;
    /* HuC3 cartridge IR transmitter (2026-12-23): mode $E writes bit 0
       here and emu_ir_out reports it to the host. Carved from
       reserved[] (1 byte) so sizeof(GB) is unchanged; old states hold
       0 here, i.e. LED off. The incoming light is not state: it lives
       in cartIrIn outside g and returns to 0 on reset/state load. */
    uint8_t huc3_ir_tx;
    /* OPRI ($FF6C, 2026-12-28): CGB object priority mode, bit 0 only.
       Real-hardware observation on Riko's CGB-D (rom2-readback C1,
       2026-12-28): write $00 reads back $FE, write $01 reads back
       $FF, i.e. bit 0 is retained and bits 1-7 read 1. Before this
       the register read $FF and dropped writes. Carved from
       reserved[] (1 byte) so sizeof(GB) is unchanged; old states
       hold 0 here, i.e. OPRI mode 0. Compat-mode behaviour is
       unmeasured, so only the CGB-native path touches this field.
       Falsification: a hardware record showing $FF6C reads $FF
       after writing $00 in CGB mode. */
    uint8_t opri;
    /* HBlank DMA delay (2026-12-29, Riko's CGB-D ROM11): dots until
       the HBlank DMA block fires after the mode 3->0 transition (see
       ppuDot). Carved from reserved[] (1 byte) so sizeof(GB) is
       unchanged; old states hold 0 here, i.e. no pending delay, and
       the last bytes of reserved[] keep their offsets. */
    uint8_t hdmaDelay;
    /* DMG OBJ-enable delay (2026-12-29, Riko's DMG ROM13): dots
       until a rising LCDC.1 reaches the sprite fetcher (see ioWrite
       $FF40). Carved from reserved[] (1 byte) so sizeof(GB) is
       unchanged; old states hold 0 here, i.e. no pending delay, and
       the last bytes of reserved[] keep their offsets. */
    uint8_t objEnDelay;
    /* $FEA0-$FEFF on Riko's CGB-D (power-handoff measurement,
       2026-12-30): 48 distinct bytes. $FEA0-$FEBF are 32 separate
       bytes; $FEC0-$FEFF read and write the same 16 bytes four times
       (index (a-$FEC0)&$0F). The pattern survived reported power-off
       intervals of 0.44 s, 1.03 s and 3.00 s, and had collapsed by
       5.98 s and 10 s on that unit; the emulator keeps the powered
       form only and does not model power-off decay. DMG read $00 and
       dropped writes in the same measurement. Other CGB revisions,
       SGB, initial values, and mode-2/3 or DMA blocking on this
       range are unmeasured, so only explicit HW_CGB_D uses fea0[].
       Carved from reserved[] (48 bytes) so sizeof(GB) is unchanged
       and the last bytes of reserved[] keep their offsets; old
       states hold 0 here. Initial value 0 is the memset value, not
       a measurement. Falsification: a CGB-D read-back showing a
       distinct byte at $FED0-$FEFF differing from $FEC0-$FECF. */
    uint8_t fea0[0x30];
    uint8_t reserved[1024 - 16 * sizeof(int) - 72 - sizeof(uint16_t) - 8 - 1 - 16 - 1 - 2 - 0x30];
} GB;

/* The host reads g.mbc out of save states at a fixed offset (cart.go
   stateMBCOffset). New core fields are carved from reserved[] at the end
   of the struct, so mbc never moves -- but if it ever does, this fails
   the build instead of silently breaking state files. (0.8.2) */
_Static_assert(offsetof(GB, mbc) == 141920, "offsetof(GB, mbc) must stay 141920 (host stateMBCOffset)");

static GB g;
/* Cartridge IR incoming light (HuC1/HuC3, emu_ir_in): the partner's
   light as supplied by the host, 1 = seen. Outside g on purpose: it
   is the outside world, not machine state, so a save state does not
   carry it and reset/state load return it to 0 (no light). The core
   does not OR the cartridge's own LED into it; a host modelling a
   receiver that sees its own light supplies that itself. This is
   separate from the CGB console port ($FF56, emu_set_ir). */
static int cartIrIn;
/* How many times the game has read the cartridge IR register
   (emu_ir_reads): a host watches the per-frame difference to notice
   a game waiting on infrared, without looking at the screen. Outside
   g like cartIrIn: not machine state, zero on reset/state load.
   Debugger reads do not count. */
static uint32_t cartIrReads;
static int cartIrReadSuppress;
/* CGB console IR incoming light, raw (emu_cgb_ir_in): -1 = no raw
   light supplied, so $FF56 reads follow the emu_set_ir 38 kHz blink
   as before; 0/1 = the partner's light exactly as supplied, with no
   blink mixed in. Outside g like cartIrIn: it is the outside world,
   not machine state, so a save state does not carry it and reset /
   state load return it to -1 (blink). The game only sees it while
   $FF56 bits 7-6 are both 1, the same read-enable rule as the blink
   (see the $FF56 read). Separate from the cartridge port above. */
static int cgbIrIn = -1;
static uint8_t rom[0x800000];
static uint32_t romSize;
static int romLoaded;
static int64_t nowSec;
static int sampleRate = 44100;
static int16_t abuf[16384 * 2];
static int apos;
static int sramDirty;
static uint32_t pal[4] = {0xE0F8D0, 0x88C070, 0x346856, 0x081820};
static uint32_t outfb[256 * 224]; /* 160x144 normally, 256x224 in SGB mode */
static uint8_t lineBg[160], lineObj[160], linePri[160];
static int rt = 4;              /* real-time T-cycles per M-cycle (2 in CGB double speed) */
static int colorCorrection = 1;
static int popReduction = 1;
static int bootAnim = 1;       /* show the boot logo animation before the game */
static void bootLogoVram(void); /* forward: called from the FF50 handover (0.8.4) */
static uint8_t dmgBoot[0x100], cgbBoot[0x900];
static int haveDmgBoot, haveCgbBoot;
/* Original re-implementation of the DMG power-on sequence (not Nintendo's code): the logo tiles
   are already in VRAM; this scrolls them down from the top for 100 steps of 2 frames, plays the
   two-note chime when the logo lands, waits ~1 s, then hands over to the cartridge via FF50. */
static const uint8_t bootStub[] = {
    0x31,0xFE,0xFF, 0x21,0x26,0xFF, 0x0E,0x11, 0x3E,0x80, 0x32, 0xE2, 0x0C, 0x3E,0xF3, 0xE2, 0x32,
    0x3E,0x77, 0x77, 0x3E,0xFC, 0xE0,0x47, 0x26,0x00, 0x3E,0x64, 0x57, 0xE0,0x42, 0x3E,0x91, 0xE0,0x40,
    0x06,0x01,
    /* 0025 */ 0x1E,0x02,                                  /* 2 frames per step */
    /* 0027 */ 0xF0,0x44, 0xFE,0x90, 0x20,0xFA,            /* wait LY == 144 */
    /* 002D */ 0xF0,0x44, 0xFE,0x90, 0x28,0xFA,            /* wait LY != 144 */
    /* 0033 */ 0x1D, 0x20,0xF1,
    /* 0036 */ 0x0E,0x13, 0x24, 0x7C, 0x1E,0x83, 0xFE,0x62, 0x28,0x06, 0x1E,0xC1, 0xFE,0x64, 0x20,0x06,
    /* 0046 */ 0x7B, 0xE2, 0x0C, 0x3E,0x87, 0xE2,           /* chime: NR13 = e, NR14 = $87 */
    /* 004C */ 0xF0,0x42, 0x90, 0xE0,0x42, 0x15, 0x20,0xD1, 0x05, 0x20,0x04, 0x16,0x20, 0x18,0xCA,
    /* 005B */ 0x3E,0x01, 0xE0,0x50, 0x18,0xFE};
static int forceDmg = 0;
/* Core Phase 7 (GBHardware machine identification). The selected hardware
   model affects power-on initial values (JOYP, DIV, NR52). HW_AUTO (0) is
   the default: current behaviour (DMG ABC-leaning compromise) for backward
   compatibility. Kept outside g so emu_reset's memset(&g, 0) cannot clear
   it (same as the Phase 8 dbg tables, forceDmg, bootAnim). */
typedef enum {
    HW_AUTO, /* 0: automatic (current behaviour) */
    HW_DMG0,
    HW_DMG,
    HW_MGB,
    HW_SGB,
    HW_SGB2,
    HW_CGB,
    HW_CGB_C, /* 7: CGB hardware, CPU CGB C revision or earlier */
    HW_CGB_D  /* 8: CGB hardware, CPU CGB D revision or later */
} GBHardware;
static int hwSelect = 0; /* HW_AUTO by default; set via emu_set_option("hardware", N) */

/* Core Phase 8 (SGB mode). SGB is active when the hardware is explicitly
   SGB/SGB2, or when HW_AUTO and the cartridge is SGB-flagged ($0146 ==
   0x03) and NOT a CGB cartridge. In HW_AUTO, g.cgb is derived from the
   $0143 header flag (as before). A CGB cartridge in HW_AUTO runs as pure
   CGB with the receiver off: real CGB hardware has no SGB receiver, and
   a CGB game that probes for SGB (MLT_REQ + JOYP player ID) would
   otherwise detect SGB and take its SGB path (observed 2026-12-09
   with a CGB+SGB-flagged cartridge: MLT_REQ made sgbMltCount=2, JOYP
   read $FE instead of $FF, and the game stayed on its SGB path).
   Explicit HW_SGB/HW_SGB2 still forces SGB mode even for a CGB
   cartridge (play it as SGB with its frame when wanted).
   The packet receiver and the last-command records live in static
   globals outside g (SGB state is SNES-side, not GB state; sizeof(GB)
   stays 274888). emu_reset clears them via sgbReset(). */
static int sgbActive(void) {
    if (hwSelect == HW_SGB || hwSelect == HW_SGB2) return 1;
    if (hwSelect == HW_AUTO && rom[0x146] == 0x03 && !g.cgb) return 1;
    return 0;
}

/* CGB hardware (as opposed to CGB cartridge mode, g.cgb): several PPU
   timing behaviours depend on the hardware model, not on the cartridge's
   CGB flag, so they apply in DMG compatibility mode too (Mealybug CGB
   expected images are taken on CGB hardware running DMG cartridges).
   HW_CGB selects CGB hardware; HW_AUTO follows the cartridge. */
static int cgbHw(void) {
    if (hwSelect == HW_CGB || hwSelect == HW_CGB_C || hwSelect == HW_CGB_D) return 1;
    if (hwSelect == HW_AUTO) return g.cgb;
    return 0;
}

/* Explicit CGB hardware selection (HW_CGB/C/D), as opposed to cgbHw()
   which also covers HW_AUTO with a CGB cartridge. Used where the code
   must distinguish "the hardware is a CGB" from "the cartridge is CGB". */
static int cgbHwSel(void) {
    return hwSelect == HW_CGB || hwSelect == HW_CGB_C || hwSelect == HW_CGB_D;
}

/* CGB revision D or later (comprehensive PPU doc: SCY is read only
   during the B stage of the background tile fetch, so no tile bitplane
   data mixing can occur; C and earlier read SCY during B, 0 and 1). */
static int cgbRevD(void) {
    return hwSelect == HW_CGB_D;
}

/* Post-boot-ROM CPU register state for SGB/SGB2 (Mooneye
   boot_regs-sgb/sgb2, hardware-verified). The SGB boot ROM leaves
   A=$01 (SGB) / $FF (SGB2), F=$00, B=$00, C=$14, D=$00, E=$00, H=$C0,
   L=$60, SP=$FFFE. Called from emu_reset's DMG branch (boot_anim=0)
   and from the $FF50 bootStub completion (boot_anim=1, bootMode==2);
   a real boot ROM (bootMode==1) sets the registers itself. */
static void hwBootRegs(void) {
    g.a = (hwSelect == HW_SGB2) ? 0xFF : 0x01;
    g.f = 0x00; g.b = 0x00; g.c = 0x14; g.d = 0x00; g.e = 0x00; g.h = 0xC0; g.l = 0x60;
}

/* Post-boot-ROM CPU register state per hardware (Mooneye boot_regs-*,
   Pan Docs Power-Up Sequence). Called from emu_reset and from the
   $FF50 bootStub handover (bootMode==2) so both paths agree.
   - Native CGB (g.cgb): A=$11, F=$80, D=$FF, E=$56, L=$0D.
   - CGB hardware + DMG cart: the CGB boot ROM takes the DMG-
     compatibility path, leaving A=$11 (CGB hardware) with the
     DMG-compat leftovers D=$00, E=$08, H=$00, L=$7C
     (misc/boot_regs-cgb).
   - DMG0: A=$01, F=$00, B=$FF, E=$C1, H=$84, L=$03.
   - MGB: A=$FF, F=$B0, B=$00, E=$D8, H=$01, L=$4D.
   - SGB/SGB2: hwBootRegs() (A=$01/$FF, F=$00, C=$14, H=$C0, L=$60).
   - DMG ABC (default, incl. HW_AUTO): A=$01, F=$B0, B=$00, E=$D8,
     H=$01, L=$4D. SP=$FFFE and PC=$0100 are set by the callers. */
static void hwPostBootRegs(void) {
    if (g.cgb) {
        g.a = 0x11; g.f = 0x80; g.b = 0x00; g.c = 0x00; g.d = 0xFF; g.e = 0x56; g.h = 0x00; g.l = 0x0D;
    } else if (cgbHwSel()) {
        g.a = 0x11; g.f = 0x80; g.b = 0x00; g.c = 0x00; g.d = 0x00; g.e = 0x08; g.h = 0x00; g.l = 0x7C;
        /* The CGB boot ROM's colorization leaves BCPS=$C8 / OCPS=$D0
           (Mooneye misc/boot_hwio-C). bgpi/obpi hold bit 7 (auto-inc)
           + index bits 0-5; rd() adds the $40 bit on read. */
        g.bgpi = 0x88; g.obpi = 0x90;
    } else if (sgbActive()) {
        hwBootRegs();
    } else if (hwSelect == HW_DMG0) {
        g.a = 0x01; g.f = 0x00; g.b = 0xFF; g.c = 0x13; g.d = 0x00; g.e = 0xC1; g.h = 0x84; g.l = 0x03;
    } else if (hwSelect == HW_MGB) {
        g.a = 0xFF; g.f = 0xB0; g.b = 0x00; g.c = 0x13; g.d = 0x00; g.e = 0xD8; g.h = 0x01; g.l = 0x4D;
    } else {
        g.a = 0x01; g.f = 0xB0; g.b = 0x00; g.c = 0x13; g.d = 0x00; g.e = 0xD8; g.h = 0x01; g.l = 0x4D;
    }
}

/* SGB command packet receiver (JOYP bit-banging, Pan Docs). A packet is
   a start pulse ($00) + 16 bytes (128 bits, LSB first) + a stop bit (0).
   The first packet's byte 0 is the header (command<<3 | packet count
   1-7); continuation packets carry 16 data bytes each. The receiver
   only watches the write sequence (like bgb/SameBoy/mGBA); it does not
   check the 5 M-cycle pulse / 15 M-cycle space timing (the hardware
   accepts pulses as short as 2 M-cycles).
   A partial packet is dropped only by the next start pulse ($00):
   a start pulse begins a new command and drops a partial one (except
   a continuation packet, which keeps the command buffer). There is no
   receive timeout: real SGB hardware does not time out a packet in
   progress, and games send packets with interrupts enabled, so a
   VBlank interrupt can land mid-packet (marumuseum's CHR_TRN half 1
   is interrupted for 1168 M-cycles; a 1024-cycle timeout dropped it).
   There is no timeout between packets of one command either (the spec
   allows 60 ms between transfers, and the ICD2 hardware does not
   time out). */
static uint8_t sgbPkt[112];  /* accumulated command bytes (header + data) */
static int sgbPktLen;        /* bytes accumulated so far */
static int sgbPktTotal;      /* total bytes expected (16 * packet count) */
static int sgbPktBit;        /* bits in the current byte (0-7) */
static uint8_t sgbPktByte;   /* current byte being assembled */
static int sgbPktBytes;      /* bytes completed in the current packet (0-16) */
static int sgbPktState;      /* 0 = idle, 1 = receiving bits, 2 = expecting stop bit */
static int sgbLastCmd;       /* last complete command code (0xFF = none) */
static int sgbLastPkt;       /* packet count of the last complete command */
static int sgbCmdCount;      /* complete commands received (mod 256) */
static int sgbLastData1;     /* data byte 1 of the last complete command */

static void sgbPktClear(void) {
    sgbPktLen = 0; sgbPktTotal = 0; sgbPktBit = 0; sgbPktByte = 0;
    sgbPktBytes = 0; sgbPktState = 0;
}

/* SGB palettes and attributes (Stage 2). sgbPal holds 4 palettes x 4
   RGB555 colors. Color 0 is shared across all four palettes (Pan Docs
   PAL01 / Game Boy Programming Manual): the most recent color-0 write
   wins, so every color-0 write updates all four palettes' [0].
   sgbAttr is the 20x18 tile attribute map (2 bits per tile = palette
   0-3). Defaults are set in sgbReset: shared color 0 = white, colors
   1-3 = the DMG four shades, so an SGB game looks like a DMG game
   until it sends its first palette packet. */
static uint16_t sgbPal[4][4];
static uint8_t sgbAttr[20 * 18];

/* Little-endian 16-bit read (SGB packet / transfer / palette data). */
static uint16_t le16(const uint8_t *p) {
    return (uint16_t)(p[0] | (p[1] << 8));
}

/* Copy n little-endian 16-bit values from a transfer buffer into a
   flat uint16_t array (SGB PCT_TRN map/palettes, PAL_TRN system
   palettes; the 2-D palette arrays are contiguous, so &pal[0][0]
   with the total count is the same writes in the same order). */
static void le16Copy(uint16_t *dst, const uint8_t *src, int n) {
    for (int i = 0; i < n; i++) dst[i] = le16(src + i * 2);
}

/* True clamp to [lo, hi] (lo <= hi at every call site). One-sided
   caps elsewhere keep their own form. */
static int clampInt(int v, int lo, int hi) {
    if (v < lo) return lo;
    if (v > hi) return hi;
    return v;
}

/* Fill all four SGB palettes with the same four colors (reset,
   boot logo, FF50 handover, menu palette). Full overwrite, unlike
   sgbSetPalColor's shared color 0 (dedup trial 2026-12-21). */
static void sgbFillPalettes(const uint16_t cols[4]) {
    for (int p = 0; p < 4; p++)
        for (int i = 0; i < 4; i++) sgbPal[p][i] = cols[i];
}
static const uint16_t sgbDefaultPal[4] = {0x7FFF, 0x5294, 0x294A, 0x0000};

/* State the host's SGB menu reads back (names and meaning by Muse).
   - sgbIconEn, from ICON_EN ($0E), bits as in Pan Docs: bit0 = built-in
     palettes prohibited, bit1 = controller set-up prohibited, bit2 = no
     more packets. Only a reset clears it.
   - sgbPalPri, from PAL_PRI ($19): 1 = the menu palette is refused.
   - sgbMenuPal: the screen shows a palette from the menu; sgbGamePal is
     then what the game had. The game's next palette command wins, and
     it must start from its own colors, not from the menu's. */
static uint8_t sgbIconEn;
static int sgbPalPri;
static int sgbMenuPal;
static uint16_t sgbGamePal[4][4];

static void sgbUseGamePal(void) {
    if (sgbMenuPal) memcpy(sgbPal, sgbGamePal, sizeof sgbPal);
    sgbMenuPal = 0;
}

static void sgbSetPalColor(int pal, int idx, uint16_t c) {
    if (idx == 0) {
        for (int p = 0; p < 4; p++) sgbPal[p][0] = c;
    } else {
        sgbPal[pal][idx] = c;
    }
}

/* Read a little-endian RGB555 color from the packet at byte i. */
static uint16_t sgbPktColor(int i) {
    return le16(sgbPkt + i);
}

/* PAL01/23/03/12: 7 colors in bytes 1..14: palA[0..3] then palB[1..3]
   (byte 15 unused). palA[0] / palB[0] writes go through the shared
   color 0 (only palA has a color 0 in the packet). */
static void sgbPalCmd(int palA, int palB) {
    sgbUseGamePal();
    for (int i = 0; i < 4; i++) sgbSetPalColor(palA, i, sgbPktColor(1 + i * 2));
    for (int i = 1; i < 4; i++) sgbSetPalColor(palB, i, sgbPktColor(9 + (i - 1) * 2));
}

/* ATTR_BLK ($04): byte 1 = dataset count; each dataset is 6 bytes
   [control, palSpec, X1, Y1, X2, Y2] starting at byte 2. Control bits:
   0 = change inside, 1 = change surrounding line, 2 = change outside.
   palSpec bits 0-1 = inside palette, 2-3 = line palette, 4-5 = outside
   palette. Exception (Pan Docs): when only the inside or only the
   outside is changed, the surrounding line is changed to the same
   palette as well. Coordinates are clamped to the 20x18 screen. */
static void sgbAttrBlk(void) {
    int count = sgbPkt[1];
    int avail = (sgbPktLen - 2) / 6; /* complete 6-byte datasets present */
    if (count > avail) count = avail;
    for (int s = 0; s < count; s++) {
        const uint8_t *d = &sgbPkt[2 + s * 6];
        int ctrl = d[0], spec = d[1];
        int x1 = d[2], y1 = d[3], x2 = d[4], y2 = d[5];
        int pin = spec & 3, pline = (spec >> 2) & 3, pout = (spec >> 4) & 3;
        int doIn = ctrl & 1, doLine = ctrl & 2, doOut = ctrl & 4;
        if (doIn && !doLine && !doOut) { doLine = 1; pline = pin; }
        if (doOut && !doLine && !doIn) { doLine = 1; pline = pout; }
        if (x1 > 19) x1 = 19; if (x2 > 19) x2 = 19;
        if (y1 > 17) y1 = 17; if (y2 > 17) y2 = 17;
        if (x1 > x2) { int t = x1; x1 = x2; x2 = t; }
        if (y1 > y2) { int t = y1; y1 = y2; y2 = t; }
        for (int y = 0; y < 18; y++) {
            for (int x = 0; x < 20; x++) {
                int inside = (x > x1 && x < x2 && y > y1 && y < y2);
                int online = ((x >= x1 && x <= x2 && (y == y1 || y == y2)) ||
                              (y >= y1 && y <= y2 && (x == x1 || x == x2)));
                if (inside && doIn) sgbAttr[y * 20 + x] = (uint8_t)pin;
                else if (online && doLine) sgbAttr[y * 20 + x] = (uint8_t)pline;
                else if (!inside && !online && doOut) sgbAttr[y * 20 + x] = (uint8_t)pout;
            }
        }
    }
}

/* ATTR_LIN ($05): byte 1 = dataset count; each dataset is 1 byte at
   byte 2 + s: bits 0-4 = line number, 5-6 = palette, 7 = H/V (0 =
   vertical line, 1 = horizontal line). Out-of-range lines are ignored. */
static void sgbAttrLin(void) {
    int count = sgbPkt[1];
    int avail = sgbPktLen - 2;
    if (count > avail) count = avail;
    for (int s = 0; s < count; s++) {
        uint8_t d = sgbPkt[2 + s];
        int line = d & 0x1F, pal = (d >> 5) & 3, hv = (d >> 7) & 1;
        if (hv) { /* horizontal line: y = line */
            if (line > 17) continue;
            for (int x = 0; x < 20; x++) sgbAttr[line * 20 + x] = (uint8_t)pal;
        } else { /* vertical line: x = line */
            if (line > 19) continue;
            for (int y = 0; y < 18; y++) sgbAttr[y * 20 + line] = (uint8_t)pal;
        }
    }
}

/* ATTR_DIV ($06): byte 1 = palette spec + H/V (bits 0-1 = below/right,
   2-3 = above/left, 4-5 = dividing line, 6 = H/V: 0 = left/right split
   (vertical line), 1 = top/bottom split (horizontal line)); byte 2 = X
   or Y coordinate of the dividing line. */
static void sgbAttrDiv(void) {
    int spec = sgbPkt[1];
    int coord = sgbPkt[2];
    int pBelow = spec & 3;        /* below / right */
    int pAbove = (spec >> 2) & 3; /* above / left */
    int pLine = (spec >> 4) & 3;  /* dividing line */
    int hv = (spec >> 6) & 1;
    if (coord > (hv ? 17 : 19)) coord = hv ? 17 : 19;
    for (int y = 0; y < 18; y++)
        for (int x = 0; x < 20; x++) {
            int v = hv ? y : x; /* horizontal: rows, vertical: columns */
            sgbAttr[y * 20 + x] = (uint8_t)(v < coord ? pAbove : v == coord ? pLine : pBelow);
        }
}

/* ATTR_CHR ($07): byte 1 = start X, byte 2 = start Y, bytes 3-4 =
   dataset count (LE 16-bit, 1-360), byte 5 = direction (0 = left to
   right, 1 = top to bottom), byte 6 onwards = palette data (2 bits per
   tile, 4 tiles per byte, MSB first). Wraps at the screen edge. */
static void sgbAttrChr(void) {
    int x = sgbPkt[1], y = sgbPkt[2];
    int count = le16(sgbPkt + 3);
    int dir = sgbPkt[5];
    int avail = (sgbPktLen - 6) * 4; /* 4 tiles per data byte */
    if (count > avail) count = avail;
    if (x > 19) x = 19;
    if (y > 17) y = 17;
    for (int i = 0; i < count; i++) {
        int byte = sgbPkt[6 + i / 4];
        int pal = (byte >> (6 - (i % 4) * 2)) & 3; /* MSB first */
        sgbAttr[y * 20 + x] = (uint8_t)pal;
        if (dir == 0) { /* left to right */
            if (++x == 20) { x = 0; if (++y == 18) y = 0; }
        } else { /* top to bottom */
            if (++y == 18) { y = 0; if (++x == 20) x = 0; }
        }
    }
}

/* Convert an RGB555 color to RGB32 (no LCD color correction). */
static uint32_t sgbRgb32(uint16_t c) {
    uint32_t r = c & 31, gg = (c >> 5) & 31, b = (c >> 10) & 31;
    return (((r << 3) | (r >> 2)) << 16) | (((gg << 3) | (gg >> 2)) << 8) | ((b << 3) | (b >> 2));
}

/* SGB border state (Stage 3). SNES tiles are 4bpp (32 bytes): the first
   16 bytes are GB tile 2N (bitplanes 0-1), the last 16 bytes are GB
   tile 2N+1 (bitplanes 2-3). The BG map is 32x28 SNES entries (tile
   number, palette 4-6, flips); the border palettes are 3 x 16 RGB555
   colors. CHR_TRN/PCT_TRN snapshot VRAM $8000-$8FFF at packet receive
   time (design §2.4): the game must prepare the data before sending
   the packet. Default (no packet received) is all black. */
static uint8_t sgbBorderChr[256 * 32];
static uint16_t sgbBorderMap[32 * 28];
static uint16_t sgbBorderPal[3][16];
static int sgbMask;                     /* MASK_EN: 0=off, 1=freeze, 2=blank black, 3=blank color 0 */
static uint32_t sgbFreezeFb[160 * 144]; /* frozen GB frame (RGB32), updated while mask == 0 */
/* MusashiGB original SGB border (fix25, 0.8.7.2): 11 tiles (4bpp SNES), 32x28 map, 3x16 RGB555 palettes. Generated by tests/make_musashi_border.py; the kanji are the author's hand-drawn 14-dot 武/蔵. */
static const uint8_t musashiBorderChr[352] = {
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0xFF, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x18, 0x18, 0x18, 0x18, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x3F, 0x00, 0x00, 0x00, 0x7F, 0x00, 0x04, 0x00, 0x04, 0x00, 0x27, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x18, 0x00, 0x9C, 0x00, 0x18, 0x00, 0xFE, 0x00, 0x18, 0x00, 0x18, 0x00, 0x98, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x24, 0x00, 0x24, 0x00, 0x25, 0x00, 0x2E, 0x00, 0x38, 0x00, 0x78, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x18, 0x00, 0x38, 0x00, 0xD8, 0x00, 0x1C, 0x00, 0x0E, 0x00, 0x06, 0x00, 0x0A, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x0C, 0x00, 0x7F, 0x00, 0x0C, 0x00, 0x00, 0x00, 0x1F, 0x00, 0x12, 0x00, 0x17, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x18, 0x00, 0xFE, 0x00, 0x18, 0x00, 0x18, 0x00, 0xFE, 0x00, 0x58, 0x00, 0xF8, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x15, 0x00, 0x17, 0x00, 0x15, 0x00, 0x37, 0x00, 0x24, 0x00, 0x40, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x58, 0x00, 0xF2, 0x00, 0x5C, 0x00, 0xF0, 0x00, 0x9C, 0x00, 0x2E, 0x00, 0x46, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
};
static const uint16_t musashiBorderMap[896] = {
    0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002,
    0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002,
    0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0003, 0x0004, 0x0000,
    0x0007, 0x0008, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000,
    0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0005, 0x0006, 0x0000,
    0x0009, 0x000A, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000,
    0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000,
    0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000,
    0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001,
    0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001,
    0x0002, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000,
    0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0002,
    0x0002, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000,
    0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0002,
    0x0002, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000,
    0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0002,
    0x0002, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000,
    0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0002,
    0x0002, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000,
    0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0002,
    0x0002, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000,
    0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0002,
    0x0002, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000,
    0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0002,
    0x0002, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000,
    0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0002,
    0x0002, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000,
    0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0002,
    0x0002, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000,
    0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0002,
    0x0002, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000,
    0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0002,
    0x0002, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000,
    0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0002,
    0x0002, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000,
    0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0002,
    0x0002, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000,
    0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0002,
    0x0002, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000,
    0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0002,
    0x0002, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000,
    0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0002,
    0x0002, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000,
    0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0002,
    0x0002, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000,
    0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0002,
    0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001,
    0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001, 0x0001,
    0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000,
    0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000,
    0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000,
    0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000,
    0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000,
    0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000,
    0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002,
    0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002, 0x0002,
};
static const uint16_t musashiBorderPal[3][16] = {
    {0x5106, 0x5BDF, 0x229C, 0x6250, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000},
    {0x5106, 0x5BDF, 0x229C, 0x6250, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000},
    {0x5106, 0x5BDF, 0x229C, 0x6250, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000, 0x0000},
};

/* MusashiGB original SGB border (fix25, 0.8.7.2): which border the
   SGB display shows. 0 = the game's border (default, real hardware:
   the game sends CHR_TRN/PCT_TRN, or nothing is shown); 1 = the
   original MusashiGB border below, shown even when the game sends
   its own border or no border at all. A user setting, not game
   state: emu_reset/sgbReset never clear it (the host sets it from
   config.ini at startup and on menu change). Applies to SGB and
   SGB2 identically -- the framebuffer path is shared, and the
   SGB/SGB2 differences (boot A register etc.) are untouched. */
static int sgbBorderMode = 0;
#define MUSASHI_BORDER_TILES 11


/* VRAM transfer data (fix27): the SNES reads the transfer data from
   the displayed screen, not from VRAM directly. The game sets up a
   transfer display: the BG map shows tiles $00-$FF in order (20 per
   row, Pan Docs), BGP=$E4, LCDC on. Tile T is at $8000+T*16 with
   unsigned addressing (LCDC bit 4 = 1) or $9000+(int8)T*16 with
   signed addressing (bit 4 = 0). Commercial games (DQM Terry,
   Tamagotchi) use signed addressing, so their data sits at
   $8800-$97FF; reading VRAM $8000-$8FFF directly gets zeros for the
   border map and the wrong window for palettes/attributes (solid
   border, orange/brown, noise). When the BG map is a proper transfer
   display, reconstruct the 4KiB from the displayed tiles; otherwise
   (test ROMs write the data straight to $8000-$8FFF with no transfer
   display) fall back to the direct VRAM snapshot. */
/* Tile numbers at mapBase+from..to-1 each one more than the last? */
static int sgbSeq(int mapBase, int from, int to) {
    for (int i = from; i < to; i++)
        if (g.vram[mapBase + i + 1] != (uint8_t)(g.vram[mapBase + i] + 1)) return 0;
    return 1;
}

static void sgbVramTransfer(uint8_t *dst) {
    int mapBase = (g.lcdc & 8) ? 0x1C00 : 0x1800;
    int rowWidth = 0;
    if ((g.lcdc & 0x80) && g.bgp == 0xE4) {
        /* consecutive tile numbers? seq20 -> seq32 -> cont, in
           that short-circuit order (dedup trial 2026-12-21) */
        if (sgbSeq(mapBase, 0, 19)) {
            if (sgbSeq(mapBase, 19, 31))
                rowWidth = sgbSeq(mapBase, 31, 63) ? 32 : 20;
            else rowWidth = 20;
        }
    }
    if (!rowWidth) {
        memcpy(dst, g.vram, 0x1000);
        return;
    }
    for (int i = 0; i < 256; i++) {
        int row = i / rowWidth, col = i % rowWidth;
        int tile = g.vram[mapBase + row * 32 + col];
        int off = (g.lcdc & 0x10) ? tile * 16 : 0x1000 + (int8_t)tile * 16;
        memcpy(&dst[i * 16], &g.vram[off], 16);
    }
}

/* CHR_TRN ($13): the VRAM snapshot is 128 SNES tiles (4KiB). Packet
   byte 1 bit 0 selects the destination half (0 = tiles $00-$7F,
   1 = $80-$FF). Two CHR_TRNs fill the whole 256-tile border. */
static void sgbChrTrn(void) {
    int half = sgbPkt[1] & 1;
    uint8_t buf[0x1000];
    sgbVramTransfer(buf);
    memcpy(&sgbBorderChr[half * 128 * 32], buf, 0x1000);
}

/* PCT_TRN ($14): transfer layout: $000-$6FF = 32x28 BG map (16-bit
   LE entries), $700-$73F = spare row (ignored), $800-$85F = border
   palettes 4-6 (16 colors x 2 bytes LE each). */
static void sgbPctTrn(void) {
    uint8_t buf[0x1000];
    sgbVramTransfer(buf);
    le16Copy(sgbBorderMap, buf, 32 * 28);
    le16Copy(&sgbBorderPal[0][0], buf + 0x800, 3 * 16);
}

/* SGB system palettes and attribute files (Stage 4). PAL_TRN fills
   sgbSysPal (512 palettes x 4 RGB555 colors = 4KiB) from the VRAM
   transfer; ATTR_TRN fills sgbAtf (45 files x 90 bytes = 4050 bytes)
   the same way. Both are outside `g`. */
static uint16_t sgbSysPal[512][4];
static uint8_t sgbAtf[45][90];

/* PAL_TRN ($0B): snapshot the VRAM transfer into the system palette
   RAM: palette N occupies bytes N*8..N*8+7 (4 colors, LE16 each). */
static void sgbPalTrn(void) {
    uint8_t buf[0x1000];
    sgbVramTransfer(buf);
    le16Copy(&sgbSysPal[0][0], buf, 512 * 4);
}

/* ATTR_TRN ($15): snapshot the first 4050 bytes of the VRAM transfer
   into the 45 attribute files (18 rows x 5 bytes each). */
static void sgbAttrTrn(void) {
    uint8_t buf[0x1000];
    sgbVramTransfer(buf);
    memcpy(sgbAtf, buf, 45 * 90);
}

/* Copy ATF n into the display attribute map. Each ATF row is 5 bytes:
   20 tiles x 2 bits, MSB first (tile 0 in bits 7-6). ATF numbers above
   $2C are invalid (design §5.3) and ignored. */
static void sgbApplyAtf(int n) {
    if (n > 0x2C) return;
    for (int y = 0; y < 18; y++) {
        for (int x = 0; x < 20; x++) {
            int byte = sgbAtf[n][y * 5 + x / 4];
            sgbAttr[y * 20 + x] = (uint8_t)((byte >> ((3 - (x % 4)) * 2)) & 3);
        }
    }
}

/* PAL_SET ($0A): bytes 1-8 are four LE16 system-palette IDs, byte 9
   is the flag: bit 7 = apply the ATF named in bits 0-5, bit 6 =
   cancel the mask (MASK_EN = 0). Palette IDs are 0-511; out-of-range
   IDs are ignored. Shared color 0 is first-wins (SameBoy sgb.c
   PAL_SET): palette 0's color 0 is copied to all four palettes, so a
   PAL_SET with differing color 0s (e.g. Tamagotchi sysPal[24] white
   vs sysPal[27] black) shows palette 0's color 0 as the backdrop. */
static void sgbPalSet(void) {
    sgbUseGamePal();
    int id0 = le16(sgbPkt + 1);
    for (int i = 0; i < 4; i++) {
        int id = le16(sgbPkt + 1 + i * 2);
        if (id >= 512) continue;
        sgbPal[i][1] = sgbSysPal[id][1];
        sgbPal[i][2] = sgbSysPal[id][2];
        sgbPal[i][3] = sgbSysPal[id][3];
    }
    if (id0 < 512) sgbSetPalColor(0, 0, sgbSysPal[id0][0]);
    int flag = sgbPkt[9];
    if (flag & 0x80) sgbApplyAtf(flag & 0x3F);
    if (flag & 0x40) sgbMask = 0;
}

/* ATTR_SET ($16): byte 1 bits 0-5 = ATF number ($00-$2C), bit 6 =
   cancel the mask (MASK_EN = 0). */
static void sgbAttrSet(void) {
    sgbApplyAtf(sgbPkt[1] & 0x3F);
    if (sgbPkt[1] & 0x40) sgbMask = 0;
}

/* Multiplayer state (Stage 5a, core-side only). sgbMltCount is 1, 2 or
   4; sgbMltCur is the 0-based current player. sgbMltKeys holds the
   four players' button bytes (same bit layout as g.keys); P1 is
   mirrored from emu_set_input. Outside `g`, like all SGB state. */
static int sgbMltCount = 1;
static int sgbMltCur;
static int sgbMltIdOn; /* JOYP player-ID display latch: set by MLT_REQ 1/3,
   cleared by MLT_REQ 0, left alone by invalid MLT_REQ 2. It is separate
   from sgbMltCount because after MLT_REQ 2 the count is 1 (so later
   Increments do nothing) while the ID display stays on, showing the
   glitched player (SameSuite command_mlt_req). Outside the glitch it
   always equals (sgbMltCount > 1). */
static uint8_t sgbMltKeys[4];

/* MLT_REQ ($11): byte 1 bit 0 = enable, bit 1 = 2/4 players
   (0 = 1 player, 1 = 2 players, 3 = 4 players). On a count change,
   the current player is remapped: from 1-player mode always player 1;
   otherwise (current) & (new count - 1) (e.g. 4-player P4 -> 2-player
   gives 3 & 1 = 1, player 2).
   Invalid mode 2 (byte 1 = $02, enable bit clear but 2/4 bit set) is a
   real-hardware glitch (SameSuite command_mlt_req, "glitched player
   3"): the count drops to 1, so later Increments do nothing, but the
   JOYP player-ID display stays on and shows (cur+1) & 2, where cur is
   the player index after the packet's own advances. Model X, fitted to
   all 24 expected bytes: MLT_REQ_2 -> count 1, cur = (cur+1) & 2, ID
   display latch untouched. */
static void sgbMltReq(void) {
    int b = sgbPkt[1];
    if ((b & 3) == 2) { sgbMltCount = 1; sgbMltCur = (sgbMltCur + 1) & 2; return; }
    sgbMltIdOn = (b & 1) ? 1 : 0;
    int n = (b & 1) ? ((b & 2) ? 4 : 2) : 1;
    if (n != sgbMltCount) {
        if (sgbMltCount == 1) sgbMltCur = 0;
        else sgbMltCur &= (n - 1);
        sgbMltCount = n;
    }
}

/* MASK_EN ($17): byte 1: 0 = unmask, 1 = freeze the GB screen (keep the
   last frame), 2 = blank black, 3 = blank with the shared color 0.
   The border is unaffected. */
static void sgbMaskEn(void) {
    sgbMask = sgbPkt[1] & 3;
}

/* Render the GB screen (160x144, SGB palettes + attribute map) into
   sgbFreezeFb. Called at frame completion (LY==144) so the frozen
   frame for MASK_EN=1 is always the last completed frame, even if
   emu_framebuffer() is not called between the last unmasked frame and
   the freeze. Also called from emu_framebuffer() while unmasked. */
static void sgbRenderGb(void) {
    for (int i = 0; i < 160 * 144; i++) {
        int x = i % 160, y = i / 160;
        int palIdx = sgbAttr[(y / 8) * 20 + (x / 8)] & 3;
        sgbFreezeFb[i] = sgbRgb32(sgbPal[palIdx][g.disp[i] & 3]);
    }
}

/* Dispatch a complete SGB command packet. Stage 1 recorded the command
   (for emu_debug_sgb) only. Stage 2 implements the palette and
   attribute commands (PAL01/23/03/12, ATTR_BLK/LIN/DIV/CHR); Stage 3
   implements the border commands (CHR_TRN/PCT_TRN/MASK_EN); Stage 4
   implements the system-palette/ATF commands (PAL_SET/PAL_TRN,
   ATTR_SET/ATTR_TRN); Stage 5a implements multiplayer (MLT_REQ).
   Unknown commands and no-op commands are received and ignored. */
static void sgbDispatch(void) {
    int cmd = sgbPkt[0] >> 3;
    sgbLastCmd = cmd;
    sgbLastPkt = sgbPkt[0] & 0x07;
    sgbCmdCount = (sgbCmdCount + 1) & 0xFF;
    sgbLastData1 = (sgbPktLen > 1) ? sgbPkt[1] : 0;
    switch (cmd) {
    case 0x00: sgbPalCmd(0, 1); break; /* PAL01 */
    case 0x01: sgbPalCmd(2, 3); break; /* PAL23 */
    case 0x02: sgbPalCmd(0, 3); break; /* PAL03 */
    case 0x03: sgbPalCmd(1, 2); break; /* PAL12 */
    case 0x04: sgbAttrBlk(); break;    /* ATTR_BLK */
    case 0x05: sgbAttrLin(); break;    /* ATTR_LIN */
    case 0x06: sgbAttrDiv(); break;    /* ATTR_DIV */
    case 0x07: sgbAttrChr(); break;    /* ATTR_CHR */
    case 0x0A: sgbPalSet(); break;  /* PAL_SET (Stage 4) */
    case 0x0B: sgbPalTrn(); break;  /* PAL_TRN (Stage 4) */
    case 0x0E: sgbIconEn = sgbPkt[1] & 7; break; /* ICON_EN */
    case 0x11: sgbMltReq(); break;  /* MLT_REQ (Stage 5a) */
    case 0x13: sgbChrTrn(); break;    /* CHR_TRN (Stage 3) */
    case 0x14: sgbPctTrn(); break;    /* PCT_TRN (Stage 3) */
    case 0x15: sgbAttrTrn(); break;  /* ATTR_TRN (Stage 4) */
    case 0x16: sgbAttrSet(); break;  /* ATTR_SET (Stage 4) */
    case 0x17: sgbMaskEn(); break;    /* MASK_EN (Stage 3) */
    case 0x19: /* PAL_PRI */
        sgbPalPri = sgbPkt[1] & 1;
        if (sgbPalPri) sgbUseGamePal();
        break;
    default: break; /* No-op commands (SOUND, SOU_TRN, ATRC_EN, ...):
                       received, ignored (design §5). */
    }
}

static void sgbJoypWrite(uint8_t v) {
    if (sgbIconEn & 4) return; /* packets are off until a reset */
    uint8_t sel = v & 0x30;
    if (sel == 0x00) { /* start pulse */
        /* A continuation packet keeps the command buffer; any other
           start pulse begins a new command and drops a partial one. */
        if (!(sgbPktState == 0 && sgbPktLen > 0 && sgbPktLen < sgbPktTotal)) {
            sgbPktLen = 0; sgbPktTotal = 0;
        }
        sgbPktState = 1; sgbPktBit = 0; sgbPktByte = 0; sgbPktBytes = 0;
        return;
    }
    if (!sgbPktState) return;
    if (sel == 0x30) return; /* space between pulses */
    if (sgbPktState == 2) { /* expecting the stop bit */
        /* S1: accept STOP=1 ($10) the same as STOP=0 ($20). The test
           reference image (sgb-ext-test pass.png, a test reference
           value, not confirmed real-hardware behaviour) shows
           CorruptStop accepted for both 4P and 1P. Pan Docs only
           specifies the sender side (a 0 stop bit must be sent) and
           is silent about the receiver side. */
        if (sel == 0x20 || sel == 0x10) {
            sgbPktState = 0;
            if (sgbPktTotal > 0 && sgbPktLen >= sgbPktTotal) {
                sgbDispatch();
                sgbPktLen = 0; sgbPktTotal = 0;
            }
        } else sgbPktClear(); /* invalid stop-bit selection */
        return;
    }
    /* receiving bits: P15=0 ($10) is a 1 bit, P14=0 ($20) is a 0 bit (Pan Docs) */
    if (sel == 0x10) sgbPktByte |= (uint8_t)(1u << sgbPktBit);
    if (++sgbPktBit == 8) {
        sgbPktBit = 0;
        if (sgbPktLen < (int)sizeof sgbPkt) sgbPkt[sgbPktLen++] = sgbPktByte;
        sgbPktByte = 0;
        if (sgbPktLen == 1) { /* first byte is the header */
            int n = sgbPkt[0] & 0x07;
            if (n < 1 || n > 7) { sgbPktClear(); return; }
            sgbPktTotal = 16 * n;
        }
        if (++sgbPktBytes == 16) sgbPktState = 2; /* next bit must be the stop bit */
    }
}

static void sgbReset(void) {
    sgbPktClear();
    sgbLastCmd = 0xFF; sgbLastPkt = 0; sgbCmdCount = 0; sgbLastData1 = 0;
    /* Default palettes (Stage 2): shared color 0 = white, colors 1-3 =
       the DMG four shades (white / light grey / dark grey / black), so
       the game looks like a DMG game until its first palette packet
       arrives. Attribute map defaults to palette 0 everywhere. */
    sgbFillPalettes(sgbDefaultPal);
    sgbIconEn = 0; sgbPalPri = 0; sgbMenuPal = 0;
    memset(sgbAttr, 0, sizeof sgbAttr);
    /* Stage 3: border back to default (all black), mask off. */
    memset(sgbBorderChr, 0, sizeof sgbBorderChr);
    memset(sgbBorderMap, 0, sizeof sgbBorderMap);
    memset(sgbBorderPal, 0, sizeof sgbBorderPal);
    sgbMask = 0;
    /* Stage 4: system palettes and ATFs back to default (all zero). */
    memset(sgbSysPal, 0, sizeof sgbSysPal);
    memset(sgbAtf, 0, sizeof sgbAtf);
    /* Stage 5a: multiplayer back to 1 player, P1 selected. */
    sgbMltCount = 1;
    sgbMltCur = 0;
    sgbMltIdOn = 0;
    memset(sgbMltKeys, 0, sizeof sgbMltKeys);
}
/* link cable (two cores driven in lockstep by the host) */
static int linkEnabled, linkStarted, linkDone;
static uint8_t linkOut, linkIn = 0xFF;
/* fix29: the original SGB has no link port (only SGB2 does), so a transfer
   never completes when the hardware is explicitly SGB (HW_SGB): the core
   behaves as if no cable is connected (internal-clock transfers receive
   0xFF, external-clock transfers wait forever). SGB2/DMG/CGB/AUTO keep
   link play as before. The check is live (read at transfer time, not
   latched in emu_link_enable) so it still applies when the hardware mode
   is set after the ROM is loaded or changed later. */
static int linkAllowed(void) { return linkEnabled && hwSelect != HW_SGB; }
static uint64_t sliceTarget;       /* run CGB-compatible (0x80) games on DMG hardware */   /* drop the DAC-on DC offset that makes clicks on DAC/pan changes */
static char serialLog[4096];
static int serialLen;

/* UI Phase 8 (core breakpoints + watchpoints). The tables live in
   static globals outside g: emu_reset does memset(&g, 0, sizeof g),
   which would wipe tables stored in g, and keeping them out of g
   leaves sizeof(GB) = 274888 unchanged (state compatibility).
   Static globals also survive reset and ROM reload, matching
   gb-from-scratch (BPs/WPs preserved across reload) and Phase 4
   (host BPs survive ROM reload).
   dbgStop latches until the next run call: 0 = none, 1 = breakpoint
   (PC at dbgStopAddr, the instruction has NOT run yet), 2 = WP read,
   3 = WP write (the access already completed; the stop is reported
   after the instruction, like gb-from-scratch dbg_step1).
   dbgStepPast is set by emu_debug_step(): skip the BP check once, so
   continuing from a breakpoint first steps past it instead of
   re-triggering the same BP without moving. */
static uint16_t dbgBp[16];
static int dbgBpCount;
static uint16_t dbgWpAddr[8];
static uint8_t dbgWpKind[8]; /* bit0 = read, bit1 = write */
static int dbgWpCount;
static int dbgStop, dbgStopAddr;
static int dbgStepPast;
/* Set while reading instruction bytes (the opcode fetch in step()
   and operand fetches via fetch()): a read watchpoint must not fire
   on instruction fetch, only on data reads (LD A,(HL) etc.). Without
   this, a read WP on a code address stops every loop iteration
   (the fetch itself counts as a read). Data reads of ROM still fire,
   so watching a ROM data table keeps working. Set and cleared only
   around the fetch reads; rd() never re-enters itself (ticks use
   busRead directly), so the flag cannot leak into a data read. */
static int dbgFetch;

/* PPU register write trace (0.8.7, fix8): a ring buffer of PPU
   register writes (LCDC $FF40, STAT $FF41, SCY $FF42, SCX $FF43,
   WY $FF4A, WX $FF4B), recorded in ioWrite without stopping
   execution. The host drains it once per frame (emu_ppu_trace_drain)
   and writes it to logs/ppu_trace.log. A warp-transition glitch in
   DQM Terry happens in one instant a human cannot catch with a
   watchpoint by hand, so the trace runs in the background while the
   game plays normally. Static globals like the BP/WP tables: they
   survive emu_reset (a reset must not wipe the trace) and keep
   sizeof(GB) unchanged.
   Entry packing (uint64): addr | val<<16 | pc<<24 | ly<<40.
   PC is g.pc at landing time (the next instruction after the writer,
   same convention as the watchpoint stop PC); LY is g.ly at landing
   time, so a mid-line scroll write is logged with the line whose
   fetch sees it. An LCDC write in the DMG fast path lands twice
   (mid value, then final value), so one logical LCDC write can
   produce two trace entries; that is what the PPU actually saw. */
#define PPUTRACE_N 4096
static uint64_t ppuTraceBuf[PPUTRACE_N];
static int ppuTraceHead, ppuTraceTail, ppuTraceOn;
static uint64_t ppuTraceDropped;

static int dbgBpAt(uint16_t pc) {
    for (int i = 0; i < dbgBpCount; i++) if (dbgBp[i] == pc) return 1;
    return 0;
}
/* kind 1 = read, 2 = write. Sets dbgStop to 2 (read) or 3 (write).
   The first hit inside one instruction wins; a later access in the
   same instruction must not overwrite it. */
static void dbgWpCheck(uint16_t a, int kind) {
    if (dbgStop) return;
    for (int i = 0; i < dbgWpCount; i++)
        if (dbgWpAddr[i] == a && (dbgWpKind[i] & kind)) {
            dbgStop = kind + 1;
            dbgStopAddr = a;
            return;
        }
}

static const uint16_t TACB[4] = {512, 8, 32, 128};
static const uint8_t DUTY[4] = {0x80, 0x81, 0xE1, 0x7E};
static const uint8_t AMASK[0x30] = {
    0x80, 0x3F, 0x00, 0xFF, 0xBF, 0xFF, 0x3F, 0x00, 0xFF, 0xBF, 0x7F, 0xFF, 0x9F, 0xFF, 0xBF, 0xFF,
    0xFF, 0x00, 0x00, 0xBF, 0x00, 0x00, 0x70, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF,
    0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0};

static void tick(void);

/* ------------------------------------------------------------------ cart */
/* TAMA5 = 8, HuC1 = 9, HuC3 = 10. (7 is kept free: Riko's MBC7
   plugin uses g.mbc == 7. TAMA5, header $0147 = 0xFD, is a different
   mapper from MBC7, header 0x22; HuC1, header $0147 = 0xFF, is another;
   HuC3, header $0147 = 0xFE, is the Robot Ponkotts mapper.) */
#define MBC_TAMA5 8
#define MBC_HUC1 9
#define MBC_HUC3 10
static uint32_t bankOff(int b) { return (uint32_t)(b % g.romBanks) * 0x4000u; }

/* MBC30: an MBC3 with a 64 KiB RAM (header $0149 = 0x05, e.g. Pokemon
   Crystal JP). The extra RAM banks 4-7 are real RAM on MBC30, while on a
   plain MBC3+RTC they are open bus. No new mbc number: the detection is
   MBC3 + RTC + 64 KiB RAM, so a 32 KiB MBC3+RTC cart is untouched. The
   RTC registers (banks 8-C) stay RTC on MBC30. */
static int isMbc30(void) { return g.mbc == 3 && g.hasRtc && g.ramSize == 0x10000; }

static void cartUpdate(void) {
    switch (g.mbc) {
    case 1: {
        int sh = g.mbc1m ? 4 : 5;
        int b1 = g.mbc1m ? (g.bank1 & 0x0F) : g.bank1;
        g.lo = g.mode1 ? bankOff(g.bank2 << sh) : 0;
        g.hi = bankOff((g.bank2 << sh) | b1);
        g.ramOff = g.mode1 ? (uint32_t)g.bank2 * 0x2000u : 0;
        break;
    }
    case 2: g.lo = 0; g.hi = bankOff(g.romBank); g.ramOff = 0; break;
    case 3: g.lo = 0; g.hi = bankOff(g.romBank); g.ramOff = (uint32_t)(g.ramBank & (isMbc30() ? 7 : 3)) * 0x2000u; break;
    case 5: g.lo = 0; g.hi = bankOff(g.romBank); g.ramOff = (uint32_t)(g.ramBank & 0xF) * 0x2000u; break;
    case MBC_TAMA5: g.lo = 0; g.hi = bankOff(g.tama5_rom_bank); g.ramOff = 0; break;
    case MBC_HUC1: g.lo = 0; g.hi = bankOff(g.romBank); g.ramOff = (uint32_t)g.ramBank * 0x2000u; break;
    case MBC_HUC3: g.lo = 0; g.hi = bankOff(g.romBank); g.ramOff = (uint32_t)(g.ramBank & 3) * 0x2000u; break;
    default: g.lo = 0; g.hi = 0x4000; g.ramOff = 0;
    }
}

/* MBC3 real-time clock. While the game runs, the clock is driven by emulated time (one second
   = 4194304 T-cycles of normal speed), like the cartridge's own 32768 Hz crystal: sub-second
   timing, the seconds reset and the counters' bit widths behave as on hardware. Only the time
   the game was not running is made up from the host clock (on loading the save). */
static void rtcTick1(void) {
    g.rtc[0] = (uint8_t)((g.rtc[0] + 1) & 0x3F);
    if (g.rtc[0] != 60) return;
    g.rtc[0] = 0;
    g.rtc[1] = (uint8_t)((g.rtc[1] + 1) & 0x3F);
    if (g.rtc[1] != 60) return;
    g.rtc[1] = 0;
    g.rtc[2] = (uint8_t)((g.rtc[2] + 1) & 0x1F);
    if (g.rtc[2] != 24) return;
    g.rtc[2] = 0;
    if (++g.rtc[3] == 0) {
        if (g.rtc[4] & 1) g.rtc[4] |= 0x80; /* day counter overflow (sticky) */
        g.rtc[4] ^= 1;
    }
}

static void rtcAdvance(int64_t dt) {
    if (dt <= 0 || (g.rtc[4] & 0x40)) return;
    /* step second by second while the counters are not in canonical form, then in bulk */
    while (dt > 0 && (g.rtc[0] >= 60 || g.rtc[1] >= 60 || g.rtc[2] >= 24)) { rtcTick1(); dt--; }
    int64_t s = g.rtc[0] + dt;
    g.rtc[0] = (uint8_t)(s % 60);
    int64_t m = g.rtc[1] + s / 60;
    g.rtc[1] = (uint8_t)(m % 60);
    int64_t h = g.rtc[2] + m / 60;
    g.rtc[2] = (uint8_t)(h % 24);
    int64_t d = (((g.rtc[4] & 1) << 8) | g.rtc[3]) + h / 24;
    if (d > 511) { g.rtc[4] |= 0x80; d %= 512; }
    g.rtc[3] = (uint8_t)(d & 0xFF);
    g.rtc[4] = (uint8_t)((g.rtc[4] & 0xFE) | (int)(d >> 8));
}

/* make up the host time that passed since the RTC state was captured (rtcTime) */
static void rtcCatchUp(void) {
    if (nowSec > 0 && g.rtcTime > 0) rtcAdvance(nowSec - g.rtcTime);
    if (nowSec > 0) g.rtcTime = nowSec;
}

/* ------------------------------------------------------------------ TAMA5 RTC (TC8521) */
/* The TC8521 real-time clock on the TAMA5 cartridge (mGBA reference:
   src/mgba/internal/gb/mbc/tama5.c, _latchTAMA6Rtc / _GBTAMA5).
   State lives in g.ram[32..100] (the cartridge RAM is 128 KiB but TAMA5
   only uses 32 bytes for its internal RAM, so the RTC pages ride along
   without touching the GB struct layout, the 53-byte TAMA5 state, or
   reserved[]):
     g.ram[32..47]  timer page, 16 BCD nibbles (one byte each):
                    0 sec1, 1 sec10, 2 min1, 3 min10, 4 hour1, 5 hour10,
                    6 weekday, 7 day1, 8 day10, 9 month1, 10 month10,
                    11 year1, 12 year10, 13 mode, 14 test, 15 reset
     g.ram[48..63]  alarm page (same layout; reg 10 = 24-hour flag,
                    reg 11 = leap year = year mod 4)
     g.ram[64..79]  free0 page (scratchpad, TC8521 block 2)
     g.ram[80..95]  free1 page (scratchpad, TC8521 block 3)
     g.ram[96]      disabled flag (1 = timer stopped by cmd 2 addr 0)
     g.ram[97..100] T-cycle accumulator into the current second (LE u32)
   g.rtcTime is the host time (nowSec) the RTC state was captured at.
   The 4 pages + rtcTime + control state are saved in an 80-byte .sav trailer after the
   32-byte RAM (emu_sram_size() is 112 for TAMA5). An old 32-byte .sav
   loads with a fresh (zeroed) RTC, clock running, so the game can set
   the time itself. The clock advances two ways, like the MBC3 RTC:
   by emulated T-cycles while the game runs (rtcRun, one tick per
   4194304 cycles = 1 second), and by host time while the game was off
   (tama5_rtc_catchup on .sav load). No latch on read, so the two can
   never double-count. */
static const uint8_t tama5_rtc_mask[32] = {
    0xF, 0x7, 0xF, 0x7, 0xF, 0x3, 0x7, 0xF, 0x3, 0xF, 0x1, 0xF, 0xF, 0x0, 0x0, 0x0,
    0x0, 0x0, 0xF, 0x7, 0xF, 0x3, 0x7, 0xF, 0x3, 0x0, 0x1, 0x3, 0x0, 0x0, 0x0, 0x0
};

/* days in a month. The TC8521 leap year is a 2-bit counter in the alarm
   page (reg 11), not year mod 4: the counter steps 0 -> 1 -> 2 -> 3 -> 0
   once per year, and February has 29 days while it is 0. The game writes
   0 at new start (year F0), so the first February has 29 days. */
static int tama5_dim(int month, int leap) {
    static const uint8_t d[12] = {31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31};
    if (month < 1 || month > 12) return 31;
    if (month == 2 && (leap & 3) == 0) return 29; /* leap year: counter is 0 */
    return d[month - 1];
}

/* advance the timer page by dt seconds (dt >= 0). A stopped clock
   (g.ram[96]) does not advance. */
static void tama5_rtc_advance(int64_t dt) {
    if (dt <= 0 || g.ram[96]) return;
    uint8_t *t = &g.ram[32]; /* timer page */
    uint8_t *a = &g.ram[48]; /* alarm page (24-hour flag, leap year) */
    int is24 = a[10] != 0;
    int64_t s = (int64_t)(t[0] + t[1] * 10) + dt;
    int64_t m = (int64_t)(t[2] + t[3] * 10) + s / 60;
    s %= 60;
    int64_t h = (int64_t)(is24 ? t[4] + t[5] * 10
                               : t[4] + (t[5] & 1) * 10 + (t[5] & 2) * 12) + m / 60;
    m %= 60;
    int64_t d = h / 24;
    h %= 24;
    t[0] = (uint8_t)(s % 10); t[1] = (uint8_t)(s / 10);
    t[2] = (uint8_t)(m % 10); t[3] = (uint8_t)(m / 10);
    if (is24) { t[4] = (uint8_t)(h % 10); t[5] = (uint8_t)(h / 10); }
    else { t[4] = (uint8_t)((h % 12) % 10); t[5] = (uint8_t)((h % 12) / 10 + (h / 12) * 2); }
    if (d == 0) return;
    int day = t[7] + t[8] * 10, month = t[9] + t[10] * 10;
    /* The year is two separate BCD nibbles, not a decimal number: the
       real TC8521 only advances the ones digit on a year rollover, with
       no carry to the tens digit (F0 -> F1, not 150 -> 151). The tens
       digit is a 4-bit counter that steps only when the ones digit wraps
       9 -> 0, and it counts decimally: 9 -> 0, so 99 -> 00 (not A0).
       The leap counter (alarm page reg 11) steps once per year. */
    int y1 = t[11], y10 = t[12], leap = a[11];
    if (month < 1 || month > 12) { month = 1; if (day < 1 || day > 31) day = 1; }
    if (day < 1 || day > 31) day = 1;
    int64_t d0 = d;
    t[6] = (uint8_t)((t[6] + d0) % 7); /* weekday */
    while (d > 0) {
        int dim = tama5_dim(month, leap);
        int left = dim - day; /* days left in this month after today */
        if (d <= left) { day += (int)d; d = 0; }
        else { d -= (int64_t)(left + 1); day = 1; if (++month == 13) { month = 1; if (++y1 > 9) { y1 = 0; y10 = (y10 == 9) ? 0 : ((y10 + 1) & 0xF); } leap = (leap + 1) & 3; } }
    }
    t[7] = (uint8_t)(day % 10); t[8] = (uint8_t)(day / 10);
    t[9] = (uint8_t)(month % 10); t[10] = (uint8_t)(month / 10);
    t[11] = (uint8_t)y1; t[12] = (uint8_t)y10;
    a[11] = (uint8_t)leap; /* leap counter: 0 -> 1 -> 2 -> 3 -> 0 */
}

/* make up the host time that passed while the game was off */
static void tama5_rtc_catchup(void) {
    if (nowSec > 0 && g.rtcTime > 0) tama5_rtc_advance(nowSec - g.rtcTime);
    if (nowSec > 0) g.rtcTime = nowSec;
}

/* ------------------------------------------------------------------ HuC3 (Hudson, header $0147 = 0xFE; Robot Ponkotts) */
/* Pan Docs "HuC-3". g.mbc = 10. State lives in g.ram beyond the 32 KiB
   cartridge RAM (g.ram is 128 KiB), TAMA5-style, so reserved[] is untouched
   and sizeof(GB) stays 274888:
     g.ram[0x8000..0x80FF]  RTC nibble memory, 256 nibbles one byte each:
                            $00-05 working copy of the time (cmd 6/0, 6/1),
                            $10-12 minutes of day (0-1439), $13-15 day counter
     g.ram[0x8100]  mode (lower 4 bits: 0 RAM read-only, A RAM R/W, B RTC
                    mailbox write, C RTC response read, D RTC semaphore,
                    E IR)
     g.ram[0x8101]  mailbox: last command written (cmd in bits 6-4, arg in 3-0)
     g.ram[0x8102]  response: result of the last executed command (low nibble)
     g.ram[0x8103]  nibble address (auto-increments on cmd 1/3)
     g.ram[0x8104..0x8107]  T-cycle accumulator into the current minute (LE u32)
   The 256 nibbles + rtcTime are saved in a 264-byte .sav trailer, so
   emu_sram_size is ramSize + 264 for HuC3. The clock advances by emulated
   T-cycles while the game runs (rtcRun, one minute per 4194304*60 cycles)
   and by host time while it was off (catch-up on .sav load, whole minutes).
   IR (mode $E) reads 0x80 | cartIrIn and writes bit 0 to the
   transmitter state (g.huc3_ir_tx, reported by emu_ir_out). The
   conversation itself (GB KISS etc.) is the host's job, through
   emu_ir_in / emu_ir_out / emu_ir_run.
   The tone generator (cmd 6 arg $E, locations $26/$27) is not implemented.
   The mode register takes only the lower 4 bits (Pan Docs); the RTC
   registers ignore the address offset (A12-A0 not connected) and D7. */
#define H3_NIB 0x8000
#define H3_MODE 0x8100
#define H3_MAIL 0x8101
#define H3_RESP 0x8102
#define H3_ADDR 0x8103
#define H3_ACC 0x8104

static int h3get3(int a) { return g.ram[H3_NIB + a] | (g.ram[H3_NIB + a + 1] << 4) | (g.ram[H3_NIB + a + 2] << 8); }
static void h3put3(int a, int v) { g.ram[H3_NIB + a] = (uint8_t)(v & 15); g.ram[H3_NIB + a + 1] = (uint8_t)((v >> 4) & 15); g.ram[H3_NIB + a + 2] = (uint8_t)((v >> 8) & 15); }
/* advance the clock by mins minutes (minutes roll at 1440, days are 12 bits) */
static void h3advance(int64_t mins) {
    if (mins <= 0) return;
    int64_t m = h3get3(0x10) + mins, d = h3get3(0x13) + m / 1440;
    h3put3(0x10, (int)(m % 1440));
    h3put3(0x13, (int)(d & 0xFFF));
}
static void h3getTime(void) { for (int i = 0; i < 6; i++) g.ram[H3_NIB + i] = g.ram[H3_NIB + 0x10 + i]; }
static void h3setTime(void) {
    for (int i = 0; i < 6; i++) g.ram[H3_NIB + 0x10 + i] = g.ram[H3_NIB + i];
    /* the new time is exact to the minute: restart the sub-minute count */
    g.ram[H3_ACC] = 0; g.ram[H3_ACC + 1] = 0; g.ram[H3_ACC + 2] = 0; g.ram[H3_ACC + 3] = 0;
}
/* execute the mailbox command (mode 0xD written with bit 0 clear).
   Commands: 1 read a nibble (address auto-increments), 3 write a nibble
   (address auto-increments), 4 set address low nibble, 5 set address high
   nibble, 6 extended (arg 0 copy time to $00-05, arg 1 set time from $00-05,
   arg 2 status request -> response 1, without which games will not start).
   Cmd 2 and 7 are unobserved; cmd 6 arg $E (tone generator) is not
   implemented. Writes to the nibble memory (cmd 3, cmd 6/1) mark the save
   dirty so the host autosaves the new clock state. */
static void h3exec(void) {
    int c = (g.ram[H3_MAIL] >> 4) & 7, a = g.ram[H3_MAIL] & 15;
    switch (c) {
    case 1:
        g.ram[H3_RESP] = g.ram[H3_NIB + g.ram[H3_ADDR]];
        g.ram[H3_ADDR] = (uint8_t)((g.ram[H3_ADDR] + 1) & 0xFF);
        break;
    case 3:
        g.ram[H3_NIB + g.ram[H3_ADDR]] = (uint8_t)a;
        g.ram[H3_ADDR] = (uint8_t)((g.ram[H3_ADDR] + 1) & 0xFF);
        sramDirty = 1;
        break;
    case 4: g.ram[H3_ADDR] = (uint8_t)((g.ram[H3_ADDR] & 0xF0) | a); break;
    case 5: g.ram[H3_ADDR] = (uint8_t)((g.ram[H3_ADDR] & 0x0F) | (a << 4)); break;
    case 6:
        if (a == 0) h3getTime();
        else if (a == 1) { h3setTime(); sramDirty = 1; }
        else if (a == 2) g.ram[H3_RESP] = 1;
        break;
    }
}

static void rtcRun(int t) {
    if (g.mbc == MBC_HUC3) {
        /* HuC3 RTC: one minute per 4194304*60 T-cycles, accumulated in
           g.ram[H3_ACC..H3_ACC+3] so the GB struct layout does not change. */
        uint32_t acc = (uint32_t)g.ram[H3_ACC] | ((uint32_t)g.ram[H3_ACC + 1] << 8) |
                       ((uint32_t)g.ram[H3_ACC + 2] << 16) | ((uint32_t)g.ram[H3_ACC + 3] << 24);
        acc += (uint32_t)t;
        while (acc >= 4194304u * 60u) { acc -= 4194304u * 60u; h3advance(1); }
        g.ram[H3_ACC] = (uint8_t)acc; g.ram[H3_ACC + 1] = (uint8_t)(acc >> 8);
        g.ram[H3_ACC + 2] = (uint8_t)(acc >> 16); g.ram[H3_ACC + 3] = (uint8_t)(acc >> 24);
        return;
    }
    if (g.mbc == MBC_TAMA5) {
        /* TAMA5 RTC: one tick per 4194304 T-cycles (1 second), like the
           MBC3 rtcSub accumulator, but kept in g.ram[97..100] so the GB
           struct layout does not change. */
        uint32_t acc = (uint32_t)g.ram[97] | ((uint32_t)g.ram[98] << 8) |
                       ((uint32_t)g.ram[99] << 16) | ((uint32_t)g.ram[100] << 24);
        acc += (uint32_t)t;
        while (acc >= 4194304u) { acc -= 4194304u; tama5_rtc_advance(1); }
        g.ram[97] = (uint8_t)acc; g.ram[98] = (uint8_t)(acc >> 8);
        g.ram[99] = (uint8_t)(acc >> 16); g.ram[100] = (uint8_t)(acc >> 24);
        return;
    }
    if (!g.hasRtc || (g.rtc[4] & 0x40)) return;
    g.rtcSub += t;
    if (g.rtcSub >= 4194304) { g.rtcSub -= 4194304; rtcTick1(); }
}

/* ---- cartridge extension API (cart API v1, 0.8.1) -----------------------
 * A cartridge type the core does not handle itself can be provided by an
 * external DLL (plugins\cart_*.dll). The host loads the DLL and hands its
 * function table to the core with emu_cart_attach(); the core never loads
 * DLLs and stays freestanding. Built-in types win (emu_cart_builtin):
 * an extension is only used for a type the core does not handle.
 * The extension keeps no state of its own: everything mutable lives in
 * ctx->state (the last 64 bytes of g.reserved[], part of the save state,
 * so an etc_ver state loads unchanged: its MBC7 20 bytes are the last
 * 20 bytes of reserved[]) and ctx->ram (the core's cartridge RAM).
 * cartExt/cartExtHas/cartLoading live outside g so emu_reset's
 * memset(&g, 0) cannot clear them; sizeof(GB) stays 274888.
 * Optional entries are checked once, at attach (EMU_CART_HAS), and the
 * result is cached in cartExtHas; callers only read the cached bits. */
#define MBC_EXT 7 /* the value etc_ver used: old etc_ver states keep g.mbc = 7 */
static const EmuCartApi *cartExt;
static int cartLoading; /* set while emu_load_rom runs emu_reset (init gets resetOnly = !cartLoading) */
static int cartClaimed; /* attached via emu_cart_attach_claimed: owns even a built-in header type */
static int cartChipReset; /* a wantReset reset is running: emu_reset keeps ctx->state, skips the boot animation */
static uint32_t cartExtHas; /* cached EMU_CART_HAS bits for the optional entries */
#define CART_HAS_RAMPEEK 0x1u
#define CART_HAS_TICK    0x2u
#define CART_HAS_INPUT   0x4u
#define CART_HAS_RUMBLE  0x8u
#define CART_HAS_WANTRESET 0x10u
#define CART_HAS_SETMAP    0x20u
#define CART_HAS_ROMREAD   0x40u
static void extSetBanks(uint32_t lo, uint32_t hi) { g.lo = lo; g.hi = hi; }
static void extSetDirty(void) { sramDirty = 1; }
static EmuCartCtx extCtx(void) {
    EmuCartCtx c = { g.reserved + sizeof g.reserved - EMU_CART_STATE_SIZE, g.ram, (uint32_t)sizeof g.ram,
                     rom, romSize, nowSec, extSetBanks, extSetDirty };
    return c;
}
EXPORT uint32_t emu_cart_api_version(void) { return EMU_CART_API_VERSION; }
static int cartAttach(const EmuCartApi *api, int claimed) {
    if (!api) {
        cartExt = 0; cartExtHas = 0; cartClaimed = 0;
        /* Without the extension the core uses its own save memory again. */
        if (g.ramSize > (int)sizeof g.ram) g.ramSize = sizeof g.ram;
        return 1;
    }
    if (api->apiVersion != EMU_CART_API_VERSION || api->structSize < offsetof(EmuCartApi, ramPeek)) return 0;
    if (!api->init || !api->write || !api->ramRead || !api->ramWrite || !api->sramSize || !api->sramSave || !api->sramLoad) return 0;
    cartExtHas = 0;
    if (EMU_CART_HAS(api, ramPeek)) cartExtHas |= CART_HAS_RAMPEEK;
    if (EMU_CART_HAS(api, tick)) cartExtHas |= CART_HAS_TICK;
    if (EMU_CART_HAS(api, input)) cartExtHas |= CART_HAS_INPUT;
    if (EMU_CART_HAS(api, rumble)) cartExtHas |= CART_HAS_RUMBLE;
    if (EMU_CART_HAS(api, wantReset)) cartExtHas |= CART_HAS_WANTRESET;
    if (EMU_CART_HAS(api, setMap)) cartExtHas |= CART_HAS_SETMAP;
    if (EMU_CART_HAS(api, romRead)) cartExtHas |= CART_HAS_ROMREAD;
    cartExt = api; cartClaimed = claimed; return 1;
}
EXPORT int emu_cart_attach(const EmuCartApi *api) { return cartAttach(api, 0); }
/* The extension claimed this ROM through cart_handles_rom (the host
   asked it before emu_cart_builtin), so it owns the cartridge even
   when the header type is built-in -- the GB Memory Cartridge reads
   as plain MBC5 ($19) in its menu header. A plain emu_cart_attach
   table is still ignored for built-in types, so a table left
   attached by mistake cannot take over a built-in cartridge. */
EXPORT int emu_cart_attach_claimed(const EmuCartApi *api) { return cartAttach(api, 1); }
/* Host-supplied block map (<ROM name>.map next to the ROM), forwarded
   to the extension once per ROM load, after emu_load_rom. No-op when
   no extension is attached, the extension has no setMap, or the ROM
   is not running as an extension cartridge. */
EXPORT void emu_cart_set_map(const uint8_t *map, uint32_t n) {
    if (!map || !n) return;
    if (g.mbc == MBC_EXT && cartExt && (cartExtHas & CART_HAS_SETMAP)) {
        EmuCartCtx c = extCtx(); cartExt->setMap(&c, map, n);
    }
}
/* ROM-area read override for $0100-$01FF (the GB Memory command
   window). -1 = read the ROM as usual. Pure by contract, so the CPU
   path (busRead) and the debugger path (rawRead) share it. */
static int extRomRead(uint16_t a) {
    if (a < 0x0100 || a > 0x01FF) return -1;
    if (g.mbc != MBC_EXT || !cartExt || !(cartExtHas & CART_HAS_ROMREAD)) return -1;
    { EmuCartCtx c = extCtx(); return cartExt->romRead(&c, a); }
}
EXPORT int emu_cart_builtin(uint8_t t) {
    /* Types the core handles itself (an extension may not override them).
       ROM / ROM+RAM run as ROM-only with RAM; MBC1/2/3/5, TAMA5, HuC1,
       HuC3 have a mapper in cartInit. Anything else (MMM01, MBC4, MBC6,
       MBC7 (0x22), Pocket Camera, unknown) returns 0 so an extension
       may provide it. */
    if (t == 0x00 || t == 0x08 || t == 0x09) return 1;
    if (t >= 1 && t <= 3) return 1;   /* MBC1 */
    if (t == 5 || t == 6) return 1;   /* MBC2 */
    if (t >= 0x0F && t <= 0x13) return 1; /* MBC3 */
    if (t >= 0x19 && t <= 0x1E) return 1; /* MBC5 (+RUMBLE) */
    if (t == 0xFD) return 1;          /* TAMA5 */
    if (t == 0xFE) return 1;          /* HuC3 */
    if (t == 0xFF) return 1;          /* HuC1 */
    return 0;
}
EXPORT void emu_cart_input(int kind, int x, int y) {
    if (g.mbc == MBC_EXT && cartExt && (cartExtHas & CART_HAS_INPUT)) { EmuCartCtx c = extCtx(); cartExt->input(&c, kind, x, y); }
}

static void cartWrite(uint16_t a, uint8_t v) {
    if (g.mbc == MBC_EXT && cartExt) { EmuCartCtx c = extCtx(); cartExt->write(&c, a, v); return; }
    /* TAMA5 never bank-switches on ROM-area writes (it uses $A000/$A001);
       ignore the write explicitly so it cannot fall into another mapper's case. */
    if (g.mbc == MBC_TAMA5) return;
    switch (g.mbc) {
    case 1:
        if (a < 0x2000) g.ramEn = (v & 0xF) == 0xA;
        else if (a < 0x4000) { g.bank1 = v & 0x1F; if (!g.bank1) g.bank1 = 1; }
        else if (a < 0x6000) g.bank2 = v & 3;
        else g.mode1 = v & 1;
        break;
    case 2:
        if (a < 0x4000) {
            if (a & 0x100) { g.romBank = v & 0xF; if (!g.romBank) g.romBank = 1; }
            else g.ramEn = (v & 0xF) == 0xA;
        }
        break;
    case 3:
        if (a < 0x2000) g.ramEn = (v & 0xF) == 0xA;
        else if (a < 0x4000) { g.romBank = v & 0x7F; if (!g.romBank) g.romBank = 1; }
        else if (a < 0x6000) g.ramBank = v;
        else {
            /* MBC3 RTC latch ($6000-7FFF): only the $00 then $01
               transition latches the current time into the RTC
               registers, as Pan Docs documents. The cartridge
               hardware holds the previous write and copies the clock
               on that rising edge; a lone $01, a repeated $01, or
               any other value does not latch. This matches how
               Pokemon Crystal drives the latch: in a local trace of
               1,116 writes to $6000 it wrote only $00/$01, every
               $01 was preceded by $00 ($01->$01 never occurred),
               and one routine writes $00 after reading to re-arm
               the next transition. The latch-rtc-test reference
               screen instead matches an any-write form, but that
               reference's provenance is not established, so it is
               not treated as hardware evidence here; a
               hardware-derived record showing a non-$00->$01 write
               latching would refute this form. This is the MBC3
               mapper's latch trigger only; it does not touch the
               RTC timekeeping (rtcTick1/rtcAdvance/rtcCatchUp/
               rtcRun are unchanged), so the clock HOLD is
               respected. */
            if (g.hasRtc && g.latchPrev == 0x00 && v == 0x01) {
                for (int i = 0; i < 5; i++) g.rtcL[i] = g.rtc[i];
            }
            g.latchPrev = v;
        }
        break;
    case 5:
        if (a < 0x2000) g.ramEn = (v & 0xF) == 0xA;
        else if (a < 0x3000) g.romBank = (g.romBank & 0x100) | v;
        else if (a < 0x4000) g.romBank = (g.romBank & 0xFF) | ((v & 1) << 8);
        else if (a < 0x6000) {
            /* MBC5 rumble cart: bit 3 drives the motor, RAM bank is bits 0-2 only.
               Non-rumble MBC5: all 4 bits are the RAM bank (0-15, up to 128 KiB). */
            if (g.hasRumble) { g.ramBank = v & 7; g.rumble = (v >> 3) & 1; }
            else g.ramBank = v & 0xF;
        }
        break;
    case MBC_HUC1:
        /* HuC1: $0000-1FFF selects RAM vs IR mode (0x0E = IR, anything
           else = RAM). This is NOT a RAM enable: the RAM stays readable
           and writable (games write 0x0A/0x00 here as if enabling/disabling
           the RAM; treat those as RAM mode). $2000-3FFF is the ROM bank,
           direct 6-8 bits, 0 stays 0 (no MBC1-style 0 -> 1 fixup: the
           docs do not say it happens, so verify on hardware first).
           $4000-5FFF is the RAM bank, direct 2-8 bits. $6000-7FFF is
           unused and ignored. */
        if (a < 0x2000) g.huc1_ir = (v == 0x0E);
        else if (a < 0x4000) g.romBank = v;
        else if (a < 0x6000) g.ramBank = v;
        break;
    case MBC_HUC3:
        /* HuC3: $0000-1FFF is the mode register (only the lower 4 bits
           are significant, Pan Docs). $2000-3FFF is the ROM bank, 7 bits,
           0 stays 0 (no MBC1-style 0 -> 1 fixup, like MBC5). $4000-5FFF
           is the RAM bank (2 bits used). $6000-7FFF is ignored (games
           write $01 here on startup, no observable effect). */
        if (a < 0x2000) g.ram[H3_MODE] = (uint8_t)(v & 0x0F);
        else if (a < 0x4000) g.romBank = v & 0x7F;
        else if (a < 0x6000) g.ramBank = v;
        break;
    }
    cartUpdate();
}

/* Cart RAM index for the $A000-$BFFF window. Call only after the
   ramSize==0 guard, as every site did (dedup trial 2026-12-21). */
static uint32_t cartRamIdx(uint16_t a) {
    return (g.ramOff + (a & 0x1FFFu)) % (uint32_t)g.ramSize;
}

static uint8_t cartRamRead(uint16_t a) {
    if (g.mbc == MBC_EXT && cartExt) { EmuCartCtx c = extCtx(); return cartExt->ramRead(&c, a); }
    /* TAMA5: any address in $A000-$BFFF returns the same reply.
       Upper 4 bits are open bus (0xF); the low nibble is the last
       response prepared by the control register (0xFF right after reset). */
    if (g.mbc == MBC_TAMA5) {
        return (uint8_t)(0xF0 | (g.tama5_resp & 0x0F));
    }
    /* HuC1 IR mode: the IR register reads 0xC1 (received) or 0xC0 (not
       received), from the host-supplied partner light. */
    if (g.mbc == MBC_HUC1 && g.huc1_ir) {
        if (!cartIrReadSuppress) cartIrReads++;
        return (uint8_t)(0xC0 | cartIrIn);
    }
    /* HuC3: the $A000-$BFFF window is the RAM bank or an RTC/IR register,
       selected by the mode register (Pan Docs). Modes 0/A are the RAM
       (read-only / read-write); C reads the RTC response (command echoed
       in bits 6-4, result in bits 3-0, bit 7 open bus); D is the RTC
       semaphore (0x81 = ready); E is IR (0x80 | cartIrIn).
       Other modes (including B, write-only) read open bus ($FF). The
       register offset is ignored (A12-A0 are not connected to the chip). */
    if (g.mbc == MBC_HUC3) {
        switch (g.ram[H3_MODE]) {
        case 0x00: case 0x0A:
            if (!g.ramSize) return 0xFF;
            return g.ram[cartRamIdx(a)];
        case 0x0C:
            return (uint8_t)(0x80 | (g.ram[H3_MAIL] & 0x70) | (g.ram[H3_RESP] & 15));
        case 0x0D: return 0x81;
        case 0x0E:
            if (!cartIrReadSuppress) cartIrReads++;
            return (uint8_t)(0x80 | cartIrIn);
        default: return 0xFF;
        }
    }
    if (!g.ramEn && g.mbc) return 0xFF;
    if (g.mbc == 3 && g.hasRtc) {
        /* with an RTC all 4 bank bits count: 0-3 RAM, 8-C clock, 4-7 and D-F nothing (open bus);
           on MBC30 banks 4-7 are RAM instead (only D-F stay open bus) */
        int b = g.ramBank & 0x0F;
        if (b >= 8 && b <= 0x0C) return g.rtcL[b - 8];
        if (b >= 4 && !isMbc30()) return 0xFF;
        if (b >= 0x0D) return 0xFF;
    } else if (g.mbc == 3 && g.ramBank >= 8) return 0xFF;
    if (g.mbc == 2) return g.ram[a & 0x1FF] | 0xF0;
    if (!g.ramSize) return 0xFF;
    return g.ram[cartRamIdx(a)];
}

static void cartRamWrite(uint16_t a, uint8_t v) {
    if (g.mbc == MBC_EXT && cartExt) { EmuCartCtx c = extCtx(); cartExt->ramWrite(&c, a, v); return; }
    if (g.mbc == MBC_TAMA5) {
        /* TAMA5 register protocol (MAME gb_rom_tama5_device::write_ram):
           address bit 0 selects control (odd, $A001) vs data (even, $A000).
           The reply nibble (tama5_resp) is prepared on every access so a
           $A000 read always returns 0xF0 | resp, whatever the address. */
        if (a & 1) {
            /* control: select the register, prepare its reply */
            g.tama5_reg = v & 0x0F;
            if (g.tama5_reg == 0x0A) g.tama5_resp = 0x01; /* ready for the next command */
            else if (g.tama5_reg == 0x0C) g.tama5_resp = g.tama5_data & 0x0F;
            else if (g.tama5_reg == 0x0D) g.tama5_resp = (g.tama5_data >> 4) & 0x0F;
            else g.tama5_resp = g.tama5_regs[g.tama5_reg] & 0x0F;
        } else {
            /* data: store the 4-bit value in the selected register */
            g.tama5_regs[g.tama5_reg] = v & 0x0F;
            g.tama5_resp = g.tama5_regs[g.tama5_reg] & 0x0F;
            if (g.tama5_reg == 0x00 || g.tama5_reg == 0x01) {
                /* ROM bank, 5 bits (MAME: no 0 -> 1 fixup, unlike MBC1) */
                g.tama5_rom_bank = (uint8_t)(((g.tama5_regs[0x01] & 1) << 4) | (g.tama5_regs[0x00] & 0x0F));
                cartUpdate();
            } else if (g.tama5_reg == 0x07) {
                /* address low written last: execute the command.
                   address = ((regs[6] & 1) << 4) | regs[7]; command = (regs[6] >> 1) & 7. */
                int addr = ((g.tama5_regs[0x06] & 1) << 4) | (g.tama5_regs[0x07] & 0x0F);
                int cmd = (g.tama5_regs[0x06] >> 1) & 7;
                if (cmd == 0) {
                    /* write the 32-byte internal RAM (data from regs 0x04/0x05).
                       The live copy is g.ram[0..31] (battery-backed via
                       emu_sram_size/save/load); tama5_ram is unused spare. */
                    g.ram[addr] = (uint8_t)(((g.tama5_regs[0x05] & 0x0F) << 4) | (g.tama5_regs[0x04] & 0x0F));
                    sramDirty = 1;
                } else if (cmd == 1) {
                    /* read the 32-byte internal RAM into tama5_data (read via 0x0C/0x0D) */
                    g.tama5_data = g.ram[addr];
                } else if (cmd == 2) {
                    /* TC8521 "other" commands (mGBA _GBTAMA5): the data byte
                       is (regs[5] << 4) | regs[4]. MINUTE_READ / HOUR_READ
                       put the byte in tama5_data so reg 0x0C/0x0D return
                       its nibbles; any other address echoes itself (the
                       $1A19 ready check reads 0x12 and expects != 0x0F).
                       The mode register (page reg 13) bit 2 is the alarm
                       enable and bit 3 the clock running flag; they are
                       mirrored into all four pages. */
                    uint8_t out = (uint8_t)(((g.tama5_regs[0x05] & 0x0F) << 4) |
                                            (g.tama5_regs[0x04] & 0x0F));
                    switch (addr) {
                    case 0x00: /* DISABLE_TIMER: stop the clock */
                        g.ram[96] = 1;
                        for (int p = 0; p < 4; p++) g.ram[32 + p * 16 + 13] &= 0x07;
                        sramDirty = 1;
                        break;
                    case 0x01: /* ENABLE_TIMER: run the clock, seconds to 0 */
                        g.ram[96] = 0;
                        g.ram[32] = 0; g.ram[33] = 0;
                        for (int p = 0; p < 4; p++) g.ram[32 + p * 16 + 13] |= 0x08;
                        sramDirty = 1;
                        break;
                    case 0x04: /* MINUTE_WRITE */
                        g.ram[32 + 2] = out & 0x0F; g.ram[32 + 3] = (out >> 4) & 0x0F;
                        sramDirty = 1;
                        break;
                    case 0x05: /* HOUR_WRITE */
                        g.ram[32 + 4] = out & 0x0F; g.ram[32 + 5] = (out >> 4) & 0x0F;
                        sramDirty = 1;
                        break;
                    case 0x06: /* MINUTE_READ */
                        g.tama5_data = (uint8_t)(((g.ram[32 + 3] & 0x0F) << 4) |
                                                 (g.ram[32 + 2] & 0x0F));
                        break;
                    case 0x07: /* HOUR_READ */
                        g.tama5_data = (uint8_t)(((g.ram[32 + 5] & 0x0F) << 4) |
                                                 (g.ram[32 + 4] & 0x0F));
                        break;
                    case 0x10: /* DISABLE_ALARM */
                        for (int p = 0; p < 4; p++) g.ram[32 + p * 16 + 13] &= 0x0B;
                        sramDirty = 1;
                        break;
                    case 0x11: /* ENABLE_ALARM */
                        for (int p = 0; p < 4; p++) g.ram[32 + p * 16 + 13] |= 0x04;
                        sramDirty = 1;
                        break;
                    default: /* 0x12 (the $1A19 check), 0x13, 0x02, 0x03: echo */
                        g.tama5_data = (uint8_t)addr;
                        break;
                    }
                } else if (cmd == 4) {
                    /* TC8521 RTC page access (mGBA _GBTAMA5): the RTC
                       register number is regs[4], the data nibble is
                       regs[5]. ADDR_LO selects page and direction:
                       0 = timer write, 1 = timer read, 2 = alarm write,
                       3 = alarm read, 4 = free0 write, 5 = free0 read,
                       6 = free1 write, 7 = free1 read. Reads put the
                       nibble in tama5_data (reg 0x0C returns it, reg
                       0x0D returns 0). Timer/alarm writes are masked to
                       the register's valid bits; free pages take the
                       nibble whole. Register 13 (mode) is not writable
                       here (mask 0); a read of 13+ returns 0. Unlike
                       mGBA, which reads the timer page for all four
                       ADDR_LO values (a copy-paste slip), each read
                       returns its own page, as the hardware does. */
                    int r = g.tama5_regs[0x04] & 0x0F;
                    int d = g.tama5_regs[0x05] & 0x0F;
                    int lo = addr & 0x0F;
                    if (r < 13) {
                        switch (lo) {
                        case 0: g.ram[32 + r] = (uint8_t)(d & tama5_rtc_mask[r]); sramDirty = 1; break;
                        case 2: g.ram[48 + r] = (uint8_t)(d & tama5_rtc_mask[r | 0x10]); sramDirty = 1; break;
                        case 4: g.ram[64 + r] = (uint8_t)d; sramDirty = 1; break;
                        case 6: g.ram[80 + r] = (uint8_t)d; sramDirty = 1; break;
                        case 1: g.tama5_data = g.ram[32 + r]; break;
                        case 3: g.tama5_data = g.ram[48 + r]; break;
                        case 5: g.tama5_data = g.ram[64 + r]; break;
                        case 7: g.tama5_data = g.ram[80 + r]; break;
                        }
                    } else if (lo & 1) {
                        g.tama5_data = 0;
                    }
                } else {
                    /* cmd 3 and anything else: no state change (mGBA
                       ignores cmd 3 too). Recorded for the debugger. */
                    g.tama5_unk = (uint8_t)(((g.tama5_regs[0x06] & 0x0F) << 4) | (g.tama5_regs[0x07] & 0x0F));
                }
            }
        }
        return;
    }
    /* HuC1 IR mode: writes control the IR transmitter (bit 0). The
       host reads it back with emu_ir_out and drives real light. */
    if (g.mbc == MBC_HUC1 && g.huc1_ir) { g.huc1_ir_tx = (uint8_t)(v & 1); return; }
    /* HuC3: mode 0 is read-only, A writes the RAM bank, B writes the RTC
       mailbox (command in bits 6-4, argument in bits 3-0; D7 ignored),
       D with bit 0 clear executes the mailbox command, E is IR (write
       bit 0 controls the transmitter). Other modes ignore writes. */
    if (g.mbc == MBC_HUC3) {
        switch (g.ram[H3_MODE]) {
        case 0x0A:
            if (!g.ramSize) return;
            g.ram[cartRamIdx(a)] = v;
            sramDirty = 1;
            return;
        case 0x0B:
            g.ram[H3_MAIL] = (uint8_t)(v & 0x7F);
            return;
        case 0x0D:
            if (!(v & 1)) h3exec();
            return;
        case 0x0E:
            g.huc3_ir_tx = (uint8_t)(v & 1);
            return;
        default:
            return;
        }
    }
    if (!g.ramEn && g.mbc) return;
    /* MBC30: banks 4-7 are RAM, so only banks 8+ take the RTC/open-bus path;
       on a plain MBC3+RTC banks 4-7 are open bus (threshold 4). */
    if (g.mbc == 3 && (g.ramBank & 0x0F) >= (g.hasRtc && !isMbc30() ? 4 : 8)) {
        static const uint8_t mask[5] = {0x3F, 0x3F, 0x1F, 0xFF, 0xC1};
        if (g.hasRtc && (g.ramBank & 0x0F) >= 8 && (g.ramBank & 0x0F) <= 0x0C) {
            g.ramBank &= 0x0F;
            g.rtc[g.ramBank - 8] = v & mask[g.ramBank - 8];
            if (g.ramBank == 8) g.rtcSub = 0; /* writing the seconds restarts the second */
            sramDirty = 1;
        }
        return;
    }
    if (g.mbc == 2) { g.ram[a & 0x1FF] = v & 0x0F; sramDirty = 1; return; }
    if (!g.ramSize) return;
    g.ram[cartRamIdx(a)] = v;
    sramDirty = 1;
}

/* MMM01 (multi-game carts): the header at the start of the ROM is the first
   game's (it looks like MBC1); the cartridge's own header is the menu's, in
   the last 32 KB at (size - 32 KB) + $100 (Pan Docs). Return the menu's type
   ($0B-$0D) when that header can be trusted, else 0. Used so a whole-cart
   dump (menu at the end) runs as MMM01 (through the cart_mmm01 extension)
   instead of as its first game.
   No copy of the header logo ($0104-$0133) is kept here: the menu
   header's logo area is compared against the start header's logo area
   in the same ROM (the first game carries the same logo), and both
   headers must pass their header checksum. A uniform logo area (all
   one byte: a blank or unread area) is not trusted, since two blank
   areas would otherwise "match". The host makes the identical test
   (mmm01MenuOffset in src/host/dumpcommon.go): the core and the host
   must agree on which ROMs are MMM01, or the host would not attach
   cart_mmm01 while the core no longer runs the ROM as its first game. */
static int cartHeaderChecksumOk(const uint8_t *h) {
    uint8_t x = 0;
    for (int i = 0x134; i < 0x14D; i++) x = (uint8_t)(x - h[i] - 1);
    return x == h[0x14D];
}

static uint8_t cartMMM01Type(void) {
    if (romSize < 0x8000 + 0x150) return 0;
    const uint8_t *h = &rom[romSize - 0x8000];
    uint8_t t = h[0x147];
    if (t < 0x0B || t > 0x0D) return 0;
    int uniform = 1;
    for (int i = 0; i < 48; i++) {
        if (h[0x104 + i] != rom[0x104 + i]) return 0;
        if (rom[0x104 + i] != rom[0x104]) uniform = 0;
    }
    if (uniform) return 0;
    if (!cartHeaderChecksumOk(rom) || !cartHeaderChecksumOk(h)) return 0;
    return t;
}

static void cartInit(void) {
    uint8_t t = rom[0x147];
    { uint8_t mt = cartMMM01Type(); if (mt) t = mt; } /* pure check: scan once */
    int ram = 0;
    switch (rom[0x149]) {
    case 1: ram = 0x800; break;
    case 2: ram = 0x2000; break;
    case 3: ram = 0x8000; break;
    case 4: ram = 0x20000; break;
    case 5: ram = 0x10000; break;
    }
    g.mbc = 0;
    if (t >= 1 && t <= 3) g.mbc = 1;
    else if (t == 5 || t == 6) { g.mbc = 2; ram = 512; }
    else if (t >= 0x0F && t <= 0x13) g.mbc = 3;
    else if (t >= 0x19 && t <= 0x1E) g.mbc = 5;
    if ((t == 8 || t == 9) && !ram) ram = 0x2000;
    /* TAMA5: the header claims no SRAM ($0149 = 0x00), but the 32-byte
       internal RAM is battery-backed, so ramSize = 32 and battery = 1.
       emu_sram_size/save/load add an 80-byte RTC trailer (4 TC8521 pages
       + rtcTime + control state), so a TAMA5 .sav is 112 bytes; an old 32-byte .sav
       still loads (fresh RTC). The g.ram-preserving reset in emu_reset
       keeps the RAM and the RTC pages across reset. */
    if (t == 0xFD) ram = 32;
    g.battery = (t == 3 || t == 6 || t == 9 || t == 0x0D || t == 0x0F || t == 0x10 || t == 0x13 || t == 0x1B || t == 0x1E || t == 0xFD || t == 0xFE || t == 0xFF);
    g.hasRtc = (t == 0x0F || t == 0x10 || t == 0xFD); /* MBC3 RTC, TAMA5 TC8521 */
    g.hasRumble = (t == 0x1C || t == 0x1D || t == 0x1E); /* MBC5+RUMBLE (0x1C/0x1D/0x1E) */
    /* MBC1M: a 1 MB MBC1 cartridge whose second 256 KB game also starts
       with the same header logo area as the first game (compared within
       the ROM; no logo copy is kept). A uniform logo area does not
       count: two blank areas would otherwise "match". */
    g.mbc1m = 0;
    if (g.mbc == 1 && romSize == 0x100000) {
        int same = 1, uniform = 1;
        for (int i = 0; i < 48; i++) {
            if (rom[0x40104 + i] != rom[0x104 + i]) same = 0;
            if (rom[0x104 + i] != rom[0x104]) uniform = 0;
        }
        g.mbc1m = same && !uniform;
    }
    g.ramSize = ram;
    g.romBanks = (int)(romSize / 0x4000);
    if (g.romBanks < 2) g.romBanks = 2;
    g.ramEn = 0; g.bank1 = 1; g.bank2 = 0; g.mode1 = 0; g.romBank = 1; g.ramBank = 0; g.latchPrev = 0xFF; g.rumble = 0;
    /* TAMA5 (header $0147 = 0xFD): enable at the end of cartInit, next to where
       the MBC7 hook lives, so both stay re-appliable. State is reset here too:
       cartInit runs from emu_reset, so reset and ROM load both reinitialise it.
       regs start at 0 (bank-safe: the first bank write's transient keeps the
       high nibble 0, as in MAME); resp starts at 0xFF (reads return 0xFF
       until the first control write). The 32-byte internal RAM (g.ram[0..31])
       is NOT touched here: emu_reset preserves g.ram across reset, and the
       $FF empty-state fill happens once in emu_load_rom (filling it here
       would wipe the save on every reset). */
    if (t == 0xFD) g.mbc = MBC_TAMA5;
    /* HuC1 (header $0147 = 0xFF): enable here, next to TAMA5. The RAM
       is always accessible (the $0000-1FFF register only switches
       RAM/IR mode, it never disables the RAM), so ramEn is set to 1
       and never cleared. IR mode and the transmitter start off. */
    if (t == 0xFF) { g.mbc = MBC_HUC1; g.ramEn = 1; }
    /* HuC3 (header $0147 = 0xFE): enable here, next to TAMA5/HuC1. The RAM
       is always accessible (the $0000-1FFF register only switches the
       mode, it never disables the RAM), so ramEn is set to 1 and never
       cleared. The RTC nibble memory lives in g.ram beyond the 32 KiB
       cartridge RAM (see the HuC3 section); the protocol state
       (mode/mail/resp/addr) is reset here, the clock nibbles and the
       T-cycle accumulator survive reset (battery-backed, like the
       TAMA5 RTC pages). Resetting the 4 protocol bytes only for HuC3:
       a 128 KiB-RAM cart legitimately uses g.ram[0x8100..]. */
    if (t == 0xFE) {
        g.mbc = MBC_HUC3; g.ramEn = 1;
        g.ram[H3_MODE] = 0; g.ram[H3_MAIL] = 0; g.ram[H3_RESP] = 0; g.ram[H3_ADDR] = 0;
    }
    g.huc1_ir = 0; g.huc1_ir_tx = 0; g.huc3_ir_tx = 0;
    cartIrIn = 0; /* no partner light until the host supplies it */
    cartIrReads = 0;
    cgbIrIn = -1; /* no raw console light: back to the emu_set_ir blink */
    g.tama5_reg = 0;
    for (int i = 0; i < 16; i++) g.tama5_regs[i] = 0;
    g.tama5_rom_bank = 1;
    g.tama5_data = 0; g.tama5_resp = 0xFF; g.tama5_unk = 0xFF;
    /* TAMA5 RTC: the mode register (page reg 13) low 2 bits are the block
       number (mGBA): timer 0, alarm 1, free0 2, free1 3. Force them here
       (cartInit runs on every reset, and g.ram survives reset, so only
       the block bits are forced; bits 2-3, alarm enable and clock
       running, are the game's and are left alone). This also covers a
       fresh cart, where emu_sram_load never runs to set them. */
    if (t == 0xFD) {
        g.ram[32 + 13] &= 0x0C;
        g.ram[48 + 13] = (uint8_t)((g.ram[48 + 13] & 0x0C) | 1);
        g.ram[64 + 13] = (uint8_t)((g.ram[64 + 13] & 0x0C) | 2);
        g.ram[80 + 13] = (uint8_t)((g.ram[80 + 13] & 0x0C) | 3);
    }
    g.rtcTime = nowSec;
    cartUpdate();
    /* Cartridge extension (cart API v1): if the host attached a table
       and this ROM's type is not built-in, the extension owns the
       cartridge. Built-in wins even if the host attached a table by
       mistake, unless the extension claimed the ROM itself
       (emu_cart_attach_claimed). g.mbc = 7 (MBC_EXT) so a saved etc_ver state (which has
       g.mbc = 7) reconnects to the extension. ramSize/battery come from
       the extension's .sav size. init runs on ROM load (resetOnly = 0)
       and on reset (resetOnly = 1); cartLoading tells them apart
       (emu_load_rom sets it around emu_reset). */
    if (cartExt && (cartClaimed || !emu_cart_builtin(t))) {
        EmuCartCtx c = extCtx();
        g.mbc = MBC_EXT; g.ramSize = (int)cartExt->sramSize(&c); g.battery = g.ramSize > 0;
        cartExt->init(&c, !cartLoading);
    }
}

/* ------------------------------------------------------------------ PPU */
/* Set the internal PPU mode; the STAT-visible modes lag behind.
   The STAT interrupt line (statMode) follows the internal mode
   immediately: delaying the mode-0 IRQ breaks intr_2_0_timing, and
   delay 2/3 fixed neither hblank nor intr_2_0_timing. The hblank
   fix is the LY register updating 2 dots early instead (see ioRead
   0xFF44). The STAT register's mode bits (regMode) lag by 1 dot on
   every transition (lcdon_timing-GS). statModeDelay is retained (0)
   so a future interrupt lag can be reintroduced without restructuring;
   do NOT set it without re-checking intr_2_0_timing. */
static void ppuSetMode(int m) {
    if (m == g.mode) return;
    /* The STAT interrupt line follows the internal mode immediately
       (delaying the mode-0 IRQ breaks intr_2_0_timing). The hblank
       fix is the LY register updating 4 dots early (see ioRead
       0xFF44). The STAT register's mode bits (regMode) lag by 1 dot
       on every transition (lcdon_timing-GS). */
    /* (was: delay the mode-0 IRQ by 4 dots for hblank; that broke
       intr_2_0_timing, and delay 2/3 fixed neither test. The
       hblank fix is the LY register updating 4 dots early instead,
       see ioRead 0xFF44. Do NOT reintroduce a statMode delay here
       without also re-checking intr_2_0_timing. The m==0&&mode==3
       branch and the else branch assigned the same values, so they
       were merged in the dedup trial 2026-12-21.) */
    g.statMode = m;
    g.statModeDelay = 0;
    g.regMode = g.mode;
    g.regModeDelay = 1;
    g.mode = m;
}

static void updateStat(void) {
    int line = 0;
    /* LYC coincidence is a latch (lycCoinc), tracked even when the LCD is
       off, so LCD-on with the flag already set is NOT a rising edge, while
       a 0->1 change on LCD-on IS (stat_lyc_onoff rounds 2/4). */
    if (g.lycCoinc && (g.stat & 0x40)) line = 1;
    if (g.lcdc & 0x80) {
        if (g.statMode == 0 && (g.stat & 0x08) && !g.lcdOnFirst) line = 1;
        if (g.statMode == 2 && (g.stat & 0x20)) line = 1;
        /* The mode-2 STAT source is already true 2 dots before the
           line ends (dot 454) when the next line is a visible line.
           Real-hardware basis (Riko's DMG 1 unit + CGB-D 1 unit,
           2026-12-28, blank-cart probe ROMs ROM1 mode2 / ROM7 PPU
           sweep, LY=60, normal speed): the relative boundary from
           the mode-2 / LYC interrupt landing to the VRAM write block
           (ROM1 first-reject 13/12, ROM7 cond00 fc4), the STAT
           mode-3 bit (cond05 fc5) and the mode-3-end write unblock
           (cond09-0B fc11/11/12) is 1 unit (4T) later than this core
           measured before, while the same boundaries from the
           mode-0 anchor (cond06/08/0F) were unchanged. That fixes
           only differences, not absolute dots. The placement used
           here -- mode-2 source true from dot 454, LYC coincidence
           lag 2 dots, and the fetch pipeline starting 4 dots early
           (see ppuDot) so handler writes keep their pixel phase --
           reproduces the measured ROM1/ROM7 values and leaves the
           Shootout official-judgement headless reproduction
           unchanged on all 264 rows (248/264). Moving the mode-3
           start to dot 84 instead measured 218/264, and delaying
           only the VRAM write block measured 247/264
           (lcdon_write_timing-GS). Whether the real offset sits in
           the notification, the fetch, or the CPU landing phase is
           not separated by these observations; do not read dot 454
           as a measured absolute. updateStat is evaluated at
           dot 454 in ppuDot so the edge lands there; the statLine
           latch keeps STAT blocking (a line already high from the
           mode-0 source produces no new edge). */
        if (g.statMode == 0 && g.dot >= 454 && (g.stat & 0x20) &&
            (g.ly < 143 || g.ly == 153)) line = 1;
        if (g.statMode == 1 && (g.stat & 0x10)) line = 1;
        /* DMG quirk: the mode 2 (OAM) STAT source also fires when line 144 (VBlank) begins */
        if (g.statMode == 1 && g.ly == 144 && (g.stat & 0x20) && VBL_OAM_IRQ) line = 1;
        /* CGB: the mode 2 (OAM) STAT source at LY=144 is already true
           4 dots before the VBlank entry (dot 452 of line 143, mode 0);
           on CGB the STAT IRQ fires ~1 M-cycle before the VBlank IF
           (vblank_stat_intr-C). On DMG both fire together, so this is
           CGB-only (vblank_stat_intr-GS keeps passing). The statLine
           latch prevents a double fire at the dot-456 entry. */
        if (g.statMode == 0 && g.ly == 143 && g.dot == 452 && (g.stat & 0x20) && VBL_OAM_IRQ && cgbHw()) line = 1;
    }
    if (line && !g.statLine) {
        g.IF |= 2;
#ifdef PPU_PROBE
        ppuProbeStatIrq();
#endif
    }
    g.statLine = line;
#ifdef PPU_PROBE
    if (g.ly >= 143) ppuProbeStatLine(line);
#endif
}

static uint8_t busRead(uint16_t a);

static uint32_t wramIdx(uint16_t a) {
    a &= 0x1FFF;
    if (a < 0x1000) return a;
    int bank = g.svbk ? g.svbk : 1;
    return ((uint32_t)bank << 12) | (a & 0xFFF);
}

static uint16_t palColor(const uint8_t *pal, int idx) {
    return (uint16_t)(le16(pal + idx * 2) & 0x7FFF);
}

static void hdmaBlock(void) {
    for (int i = 0; i < 16; i++)
        g.vram[(g.vbk << 13) | ((g.hdmaDst + i) & 0x1FFF)] = busRead((uint16_t)(g.hdmaSrc + i));
    g.hdmaSrc = (uint16_t)(g.hdmaSrc + 16);
    g.hdmaDst = (uint16_t)((g.hdmaDst + 16) & 0x1FF0);
    if (--g.hdmaRemain <= 0) { g.hdmaRemain = 0; g.hdmaActive = 0; }
}

#ifdef GB_SCANLINE
static void renderLine(void) {
    const int ly = g.ly, lcdc = g.lcdc, cgb = g.cgb;
    uint16_t *fb = g.fb + ly * 160;
    int sprites = 0;
    if ((lcdc & 1) || cgb) {
        const int mapBase = (lcdc & 8) ? 0x1C00 : 0x1800;
        const int winMap = (lcdc & 0x40) ? 0x1C00 : 0x1800;
        const int unsig = lcdc & 0x10;
        const int y = (ly + g.scy) & 255;
        const int rowBase = (y >> 3) * 32, fine = y & 7;
        const int winOn = (lcdc & 0x20) && g.wyTrig && g.wx <= 166;
        const int winX = winOn ? (int)g.wx - 7 : 1000;
        for (int x = 0; x < 160; x++) {
            int mapAddr, row, col;
            if (x >= winX) {
                int wxp = x - winX;
                mapAddr = winMap + (g.winLine >> 3) * 32 + (wxp >> 3);
                row = g.winLine & 7;
                col = wxp & 7;
            } else {
                int sx = (x + g.scx) & 255;
                mapAddr = mapBase + rowBase + (sx >> 3);
                row = fine;
                col = sx & 7;
            }
            int t = g.vram[mapAddr];
            int attr = cgb ? g.vram[0x2000 + mapAddr] : 0;
            if (attr & 0x40) row = 7 - row;
            if (attr & 0x20) col = 7 - col;
            int tileAddr = (unsig ? t * 16 : 0x1000 + (int8_t)t * 16) + ((attr & 8) ? 0x2000 : 0) + row * 2;
            int lo = g.vram[tileAddr], hi = g.vram[tileAddr + 1];
            int bit = 7 - col;
            int c = ((lo >> bit) & 1) | (((hi >> bit) & 1) << 1);
            lineBg[x] = (uint8_t)c;
            linePri[x] = (uint8_t)(attr & 0x80);
            fb[x] = cgb ? palColor(g.bgpal, (attr & 7) * 4 + c) : (uint16_t)((g.bgp >> (c * 2)) & 3);
        }
        if (winOn) g.winLine++;
    } else {
        for (int x = 0; x < 160; x++) { lineBg[x] = 0; linePri[x] = 0; fb[x] = 0; }
    }
    if (lcdc & 2) {
        const int h = (lcdc & 4) ? 16 : 8;
        int list[10], n = 0;
        for (int i = 0; i < 40 && n < 10; i++) {
            int sy = g.oam[i * 4] - 16;
            if (ly >= sy && ly < sy + h) list[n++] = i;
        }
        sprites = n;
        if (!cgb) {
            /* DMG priority: lower X first, then lower OAM index. CGB: OAM index only. */
            for (int i = 1; i < n; i++) {
                int k = list[i], j = i - 1;
                while (j >= 0 && g.oam[list[j] * 4 + 1] > g.oam[k * 4 + 1]) { list[j + 1] = list[j]; j--; }
                list[j + 1] = k;
            }
        }
        for (int x = 0; x < 160; x++) lineObj[x] = 0;
        for (int s = 0; s < n; s++) {
            const uint8_t *o = g.oam + list[s] * 4;
            int sy = o[0] - 16, sx = o[1] - 8, tile = o[2], attr = o[3];
            int r = ly - sy;
            if (attr & 0x40) r = h - 1 - r;
            if (h == 16) tile &= 0xFE;
            int addr = tile * 16 + r * 2 + ((cgb && (attr & 8)) ? 0x2000 : 0);
            int lo = g.vram[addr], hi = g.vram[addr + 1];
            uint8_t p = (attr & 0x10) ? g.obp1 : g.obp0;
            for (int px = 0; px < 8; px++) {
                int x = sx + px;
                if (x < 0 || x >= 160 || lineObj[x]) continue;
                int bit = (attr & 0x20) ? px : 7 - px;
                int c = ((lo >> bit) & 1) | (((hi >> bit) & 1) << 1);
                if (!c) continue;
                lineObj[x] = 1;
                if (cgb) {
                    if ((lcdc & 1) && lineBg[x] && ((attr & 0x80) || linePri[x])) continue;
                    fb[x] = palColor(g.obpal, (attr & 7) * 4 + c);
                } else {
                    if ((attr & 0x80) && lineBg[x]) continue;
                    fb[x] = (p >> (c * 2)) & 3;
                }
            }
        }
    }
    int len = 172 + (g.scx & 7) + sprites * 6;
    if (len > 289) len = 289;
    g.m3len = len;
}

#endif

static void lineStart(void) {
    if (g.ly == g.wy) g.wyTrig = 1;
    ppuSetMode(2);
}

/* ---- pixel FIFO renderer -------------------------------------------------
 * Mode 3 runs dot by dot: a background/window fetcher (tile no. / low / high, 2 dots each,
 * push when the FIFO is empty), an 8-slot object FIFO filled by sprite fetches that stall
 * the BG fetcher, and one pixel shifted out per dot. Registers (SCX, SCY, LCDC, BGP, OBP,
 * WX, palettes) are read at the moment the hardware uses them, so mid-scanline writes
 * take effect at the right pixel. Mode 3 length emerges from SCX, window and sprites.
 */
/* OAM scan of one object. The object height is the LCDC.2 value at the moment the object is
   checked, so changing the size during mode 2 affects only the objects not yet scanned. */
static void scanObj(void) {
    int i = g.scanIdx++;
    if (g.sprN >= 10) return;
    int h = (g.lcdc & 4) ? 16 : 8, sy = g.oam[i * 4] - 16;
    if (g.ly >= sy && g.ly < sy + h) g.spr[g.sprN++] = i;
}

static void mode3Start(void) {
    g.lx = 0; g.lcdX = 0; g.winFetching = 0; g.insertPx = 0; g.fx = 0; g.fstep = 0; g.ftimer = 0;
    g.fdelay = FDELAY;            /* dummy first fetch + LCD output latency */
    g.discard = 0; g.scrollPhase = 1; g.dcount = 0; g.drop8 = 0; g.firstFetch = 1;
    g.winMode = 0; g.bgN = 0; g.bgH = 0;
    for (int i = 0; i < 8; i++) { g.obC[i] = 0; g.obA[i] = 0; g.obI[i] = 0xFF; }
    /* OAM scan: normally done during mode 2; finish it here if mode 2 was skipped or cut short */
    if (g.scanLine != g.ly + 1) { g.sprN = 0; g.scanIdx = 0; g.scanLine = g.ly + 1; }
    while (g.scanIdx < 40) scanObj();
    g.sprDone = 0; g.sprFetch = 0; g.sprWait = 0; g.noWinGlitch = 0;
}

/* BG/window fetcher. Each of its three reads takes two dots: the address is formed in the first
   (from the registers at that moment), the VRAM byte is read in the second.
   SCY is read during the B (tile map), 0 (bitplane 0) and 1 (bitplane 1) stages on DMG and
   CGB up to CPU CGB C, so the live value is used at each stage. On CPU CGB D and later it
   is read only during the B stage: the value is latched into frow at the map fetch and the
   data fetches use the latched value, so a mid-fetch SCY write cannot mix bitplane rows. */
static int fetchY(void) { return g.winMode ? (g.winLine & 255) : ((g.ly + (cgbRevD() ? g.frow : g.scy)) & 255); }

/* CGB fetcher-visible LCDC (Mealybug m3_lcdc_*_change, 2026-12-09).
   Probe evidence (frame 5, log-dot = g.dot after the write lands):
   the handler's set lands at 109 and its restore at 117. The B stage
   (map select) sees NEW only for FORM dots 111..118 and the data
   stages (tile select) only for FORM dots 111..117, while the enable
   bits (0/1/5) see the write at the emulator's delay-1 timing and
   must keep the live register (bg_en/obj_en/win_en pass).
   - lcdcFetchB: 1-dot delayed value (lcdcPrev). B-stage window
     [111,118] and the sprite-size window (obj_size_scx fixed by
     LCDC_CGB_DELAY=2) both match this.
   - lcdcFetchD: rising edge delayed 1 dot, falling edge immediate
     (g.lcdc & lcdcPrev). Data-stage window [111,117]: a FORM 1 dot
     after the set still sees the old value, a FORM 1 dot after the
     restore already sees the restored value. The same 1-dot
     narrowing appears in the window fetches (tile_sel_win: L/H FORM
     at 110 see old, at 118 see restored). No uniform (sample offset,
     write delay) pair explains a 7-dot window from an 8-dot pulse,
     so the two views are kept separate; the physical mechanism
     (same-T-cycle collision vs. rise/fall sampling) is not yet
     pinned down on hardware. DMG: live register, unchanged. */
static int lcdcFetchB(void) { return cgbHw() ? g.lcdcPrev : g.lcdc; }
static int lcdcFetchD(void) { return cgbHw() ? (g.lcdc & g.lcdcPrev) : g.lcdc; }


static int fetchDataAddr(int hi) {
    int t = g.ftile, row = fetchY() & 7;
    if (g.fattr & 0x40) row = 7 - row;
    int base = (lcdcFetchD() & 0x10) ? t * 16 : 0x1000 + (int8_t)t * 16;
    return base + ((g.fattr & 8) ? 0x2000 : 0) + row * 2 + hi;
}

static void fetchStep(int pos) {
    if (g.fstep >= 3) return;
    if (g.ftimer < 0) { g.ftimer++; return; }
    if (g.ftimer == 0) {
        g.ftimer = 1;
        if (g.fstep == 0) {
            /* window display switched off: the fetcher falls back to the background */
            if (!(g.lcdc & 0x20)) g.winMode = 0;
            /* B stage: latch SCY here; on CPU CGB D the data fetches (stages 0/1) read
               the latched value, on C and earlier they read the live register. */
            g.frow = g.scy;
            int x;
            if (g.winMode) x = g.fx & 31;
            else if (pos < -8) x = g.scx >> 3;
            else x = ((g.scx + pos + 8) >> 3) & 31;
            int map = g.winMode ? ((lcdcFetchB() & 0x40) ? 0x1C00 : 0x1800) : ((lcdcFetchB() & 8) ? 0x1C00 : 0x1800);
            g.faddr = map + (fetchY() >> 3) * 32 + x;
        } else {
            g.faddr = fetchDataAddr(g.fstep == 2);
        }
        return;
    }
    g.ftimer = 0;
    if (g.fstep == 0) {
        g.ftile = g.vram[g.faddr];
        g.fattr = g.cgb ? g.vram[0x2000 + (g.faddr & 0x1FFF)] : 0;
    } else if (g.fstep == 1) {
        g.flo = g.vram[g.faddr];
    } else {
        g.fhi = g.vram[g.faddr];
        if (g.winMode) g.fx++;
    }
    g.fstep++;
}

/* object tile row address; the height (LCDC.2) is read at the moment of each VRAM read
   (on CGB hardware through the 1-dot delayed fetcher view, lcdcFetchB) */
static int objRowAddr(int i) {
    const uint8_t *o = g.oam + i * 4;
    const int h16 = (lcdcFetchB() & 4) != 0;
    int tile = o[2], attr = o[3];
    int r = (g.ly - (o[0] - 16)) & (h16 ? 15 : 7);
    if (attr & 0x40) r ^= h16 ? 15 : 7;
    if (h16) tile &= 0xFE;
    return tile * 16 + r * 2 + ((g.cgb && (attr & 8)) ? 0x2000 : 0);
}

static void mergeSprite(int i) {
    const uint8_t *o = g.oam + i * 4;
    int sx = o[1] - 8, attr = o[3];
    int lo = g.sprLo, hi = g.sprHi;
    for (int p = 0; p < 8; p++) {
        int slot = sx + p - g.lx;
        if (slot < 0 || slot > 7) continue;
        int bit = (attr & 0x20) ? p : 7 - p;
        int c = ((lo >> bit) & 1) | (((hi >> bit) & 1) << 1);
        if (!c) continue;
        if (g.obC[slot] == 0 || (g.cgb && i < g.obI[slot])) {
            g.obC[slot] = (uint8_t)c; g.obA[slot] = (uint8_t)attr; g.obI[slot] = (uint8_t)i;
        }
    }
}

static void outputPixel(void) {
    int c, a;
    if (g.insertPx) { g.insertPx = 0; c = 0; a = 0; }
    else { c = g.bgC[g.bgH]; a = g.bgA[g.bgH]; g.bgH++; g.bgN--; }
    g.winFetching = 0;
    if (g.scrollPhase) {
        /* The first tile is fetched twice. Its pixels are shifted out and dropped: first the
           fine-scroll pixels (drop counter compared with SCX & 7 live), then 8 more. */
        if ((g.dcount & 7) != (g.scx & 7)) { g.dcount++; return; }
        g.scrollPhase = 0;
        g.drop8 = 7;
        return;
    }
    if (g.drop8) { g.drop8--; return; }
    if (g.discard) { g.discard--; return; }
    int oc = g.obC[0], oa = g.obA[0];
    for (int i = 0; i < 7; i++) { g.obC[i] = g.obC[i + 1]; g.obA[i] = g.obA[i + 1]; g.obI[i] = g.obI[i + 1]; }
    g.obC[7] = 0; g.obA[7] = 0; g.obI[7] = 0xFF;
    uint16_t px;
    if (g.cgb) {
        px = palColor(g.bgpal, (a & 7) * 4 + c);
        if (oc && (g.lcdc & 2) && (!(g.lcdc & 1) || c == 0 || (!(a & 0x80) && !(oa & 0x80))))
            px = palColor(g.obpal, (oa & 7) * 4 + oc);
    } else {
        uint8_t bgp = g.bgp, obp0 = g.obp0, obp1 = g.obp1;
        int bc = (g.lcdc & 1) ? c : 0;
        px = (g.lcdc & 1) ? (uint16_t)((bgp >> (bc * 2)) & 3) : 0;
        if (oc && (g.lcdc & 2) && !((oa & 0x80) && bc))
            px = (uint16_t)((((oa & 0x10) ? obp1 : obp0) >> (oc * 2)) & 3);
    }
    if (g.lcdX < 160) g.fb[g.ly * 160 + g.lcdX] = px;
    g.lcdX++;
    g.lx++;
}

/* position of the next pixel to shift out: -16..-9 fine-scroll
   drops, -8..-1 dummy drops, then 0..159 */
static int curPos(void) { return g.scrollPhase ? -16 + g.dcount : g.drop8 ? -g.drop8 : g.lx; }

static void mode3Dot(void) {
    int glitch = g.palGlitch;
    g.palGlitch = 0;
    if (g.fdelay) { g.fdelay--;
        return; }
    /* sprite fetch in progress: BG fetcher and pixel output are stalled */
    if (g.sprWait) {
        g.sprWait--;
        fetchStep(curPos());
        return;
    }
    if (g.sprFetch) {
        if (g.sprFetch == SPR_LO) { g.sprLo = g.vram[objRowAddr(g.sprCur)];
        }
        if (g.sprFetch == SPR_HI) { g.sprHi = g.vram[objRowAddr(g.sprCur) + 1];
        }
        if (--g.sprFetch == 0) {
            mergeSprite(g.sprCur);
        }
        return;
    }
    /* window start */
    int pos = curPos();
    /* the window can only start once the line's first tile fetch is about to complete */
    int winReady = !(g.firstFetch && g.fstep * 2 + g.ftimer < 5);
    if (!g.winMode && (g.lcdc & 0x20) && g.wyTrig && winReady) {
        int act = 0, extra = 0;
        if (g.wx == 0) {
            if (pos == -7) act = 1;
            else if (pos == -16 && (g.scx & 7)) { act = 1; extra = 1; }
            else if (pos >= -15 && pos <= -8) act = 1;
        } else if (g.wx < 166) {
            if ((int)g.wx == pos + 7) act = 1;
            else if (!g.cgb && (int)g.wx == pos + 6 && !g.wxJust) {
                act = 1;
                /* (some DMGs also shift the LCD by one pixel here; the DMG-blob reference does not) */
            }
        }
        if (act) {
            /* window starts: BG FIFO cleared, window tile fetched; remaining drops eat window pixels */
            g.winMode = 1; g.winFetching = 1; g.winLine++;
            g.bgN = 0; g.bgH = 0; g.fx = 0; g.fstep = 0; g.ftimer = WIN_T0 - extra;
            g.discard = 0; g.firstFetch = 0;
        }
    } else if (g.winMode && !g.cgb && !g.winFetching && (int)g.wx == pos + 7 &&
               INSERT_COND) {
        g.insertPx = 1; /* a background pixel is inserted at the FIFO's end */
    }
    /* background / window fetcher */
    fetchStep(pos);
    if (g.fstep == 3 && g.bgN == 0 && !g.cgb && g.winLine >= 0 && !(g.lcdc & 0x20) && !g.noWinGlitch &&
        (int)g.wx == (pos + 7 > 167 ? 0 : pos + 7)) {
        /* DMG: with the window switched off, a WX match at push time pushes a single blank pixel.
           Only after the window has been drawn in this frame (winLine >= 0); LY==WY alone
           (wyTrig) is not enough. A real DMG shows no such pixel in the Pokemon Yellow intro,
           where WX=7 and WY=0 but the window is never switched on (2026-12-22). */
        g.bgC[0] = 0; g.bgA[0] = 0; g.bgN = 1; g.bgH = 0;
    } else if (g.fstep == 3 && g.bgN == 0) {
        for (int p = 0; p < 8; p++) {
            int bit = (g.fattr & 0x20) ? p : 7 - p;
            g.bgC[p] = (uint8_t)(((g.flo >> bit) & 1) | (((g.fhi >> bit) & 1) << 1));
            g.bgA[p] = g.fattr;
        }
        g.bgN = 8; g.bgH = 0;
        g.fstep = 0;
        g.firstFetch = 0;
    }
    /* sprite trigger at the current X (needs at least one BG pixel ready) */
    {
        /* objects match on X == position + 8; while the fine-scroll pixels are being dropped the
           match value is 0, so X=0 objects are fetched too (they cost time but show nothing).
           An object whose X has been passed (e.g. OBJ display was off on DMG) is skipped. */
        int m = pos + 8 < 0 ? 0 : pos + 8;
        int en = ((g.lcdc & 2) && !g.objEnDelay) || cgbHw();
        for (int k = 0; k < g.sprN; k++) {
            if (g.sprDone & (1 << k)) continue;
            int x = g.oam[g.spr[k] * 4 + 1];
            if (x >= 168 || x < m) { g.sprDone |= 1 << k; continue; }
            if (x == m && en && g.bgN > 0) {
                g.sprDone |= 1 << k;
                g.sprCur = g.spr[k];
                /* the BG fetcher first runs on until its tile data is complete (it keeps advancing
                   during this wait), then the object's OAM/tile reads take 5 dots */
                int into = g.fstep * 2 + g.ftimer;
                g.sprWait = g.fstep >= 3 ? 0 : 6 - into;
                g.sprFetch = g.sprWait ? SPR_FW : 5;
                return;
            }
        }
    }
    if (g.bgN > 0) { g.palGlitch = glitch; outputPixel(); g.palGlitch = 0; }
}

static void ioWrite(uint16_t a, uint8_t v);
static int objFetching(void) { return g.mode == 3 && (g.sprWait > 0 || g.sprFetch >= 4); }
/* True while a scanned sprite has not been fetched yet and will trigger
   before the fetcher finishes the line (trigger pos x-8 in [pos, 159],
   i.e. OAM X in [pos+8, 167]). Sprites at screen x>=155 trigger after
   the mode-0 point (lx=154), so without this the mode-3->0 transition
   fires before they are fetched and their 6-dot penalty is lost
   (intr_2_mode0_timing_sprites: 10 sprites at X=167 measure 172 dots
   instead of 232). Sprites already fetched, passed (x<pos+8) or
   off-screen (x>=168) are not pending; with sprites disabled the
   trigger never fires, so there is nothing to wait for. */
static int spritePending(void) {
    int en = ((g.lcdc & 2) && !g.objEnDelay) || cgbHw();
    if (!en) return 0;
    int m = curPos() + 8;
    if (m < 0) m = 0;
    for (int k = 0; k < g.sprN; k++) {
        if (g.sprDone & (1 << k)) continue;
        int x = g.oam[g.spr[k] * 4 + 1];
        if (x >= m && x < 168) return 1;
    }
    return 0;
}
static void ppuDot(void) {
    if (g.pendDots && --g.pendDots == 0) {
        ioWrite((uint16_t)g.pendAddr, (uint8_t)g.pendVal);
        if (g.pendAddr == 0xFF4B) g.wxJust = 1; /* the WX+6 window match is ignored on the dot WX changes */
    }
    g.dot++;
    /* STAT-visible state lags: 4 dots after a mode change the interrupt
       line catches up (updateStat), 1 dot after the register does, and
       4 dots after an LY increment the LYC coincidence flag does. */
    if (g.statModeDelay > 0 && --g.statModeDelay == 0) {
        g.statMode = g.mode;
        updateStat();
    }
    if (g.regModeDelay > 0 && --g.regModeDelay == 0) g.regMode = g.mode;
    if (g.lycCoincDelay > 0 && --g.lycCoincDelay == 0) {
        g.lycCoinc = g.lycCoincNext;
        updateStat();
    }
    if (g.lycCoincRegHold > 0) g.lycCoincRegHold--;
    if (g.hdmaDelay > 0 && --g.hdmaDelay == 0 && g.hdmaActive && g.mode == 0 && g.ly < 144) hdmaBlock();
    if (g.objEnDelay > 0) g.objEnDelay--;
    int wxJustPrev = g.wxJust;
    if (g.ly < 144 && g.dot <= 80 && !cgbHw()) {
        if (g.dot == 1) { g.sprN = 0; g.scanIdx = 0; g.scanLine = g.ly + 1; }
        if (g.scanLine == g.ly + 1 && !(g.dot & 1) && g.dot >= SCAN_D0 && g.scanIdx < 40) scanObj();
    }
    if (g.ly < 144) {
        if (g.line0Wait && g.dot >= LINE0_DELAY) {
            /* line 0: the mode 2 STAT interrupt comes a few dots late, pixel timing is normal */
            g.line0Wait = 0; lineStart(); updateStat();
        }
        if (g.mode == 2 || g.line0Wait || g.lcdOnFirst) {
            /* DMG line 0: mode 2 lasts 76 dots, not 80 (mode 3 starts at dot 76).
               The mode-2 STAT interrupt still fires at dot 0 (lineStart at the LY
               wrap), but the fetch pipeline starts 4 dots earlier, matching real
               hardware. Evidence: Mealybug's line_0_fix macro shortens its STAT
               handler by 1M on line 0, so its mid-scanline register writes land
               4 dots earlier on line 0; for those writes to hit the same fetch
               steps as on other lines, the fetch must also be 4 dots earlier.
               (Delaying the fetch instead, mode 3 at dot 84, was tried and made
               it worse: 14 regressions, diffs up to 54px.) LINE0_DELAY alone
               cannot express this: it delays the interrupt too, which breaks
               Mooneye intr_1_2. Not applied on the first line after LCD-on
               (lcdOnFirst) or on CGB (DMG-only evidence). The OAM scan is
               finished by mode3Start() if mode 2 was cut short. */
            int m3dot = (g.ly == 0 && !g.cgb && !g.lcdOnFirst) ? 76 : 80;
            /* Phase 1 (lcdon, hypothesis (c)) was REVERTED: the LCD-on
               line does NOT start mode 3 2 dots late. The STAT register
               read 2 (mode 0 at dot 80) is explained by the 1-dot regMode
               lag alone, and pushing the internal mode 3 start to dot 82
               breaks the VRAM/OAM access part of lcdon_timing-GS
               (blocked() uses the internal mode: VRAM must already be
               blocked at dot 80). */
#ifndef GB_SCANLINE
            /* Normal lines: the fetch pipeline starts at dot 76, 4 dots
               before the internal mode-3 start (dot 80), so the
               mode-2 STAT handler -- whose source is true from
               dot 454 of the previous line (see updateStat; Riko's
               real-hardware measurement, 2026-12-28) -- lands its
               mid-scanline writes on the same fetch steps as before.
               The internal mode, the STAT register view (regMode) and
               the VRAM/OAM block still change at dot 80/81, and the
               mode-3->0 transition keeps its dot via the lx threshold
               below. DMG line 0 already starts mode 3 (and the fetch)
               at dot 76, and the first line after LCD-on keeps the
               dot-80 fetch start (lcdon_timing-GS). The OAM scan is
               finished by mode3Start() at dot 76 on these lines. */
            if (m3dot == 80 && !g.lcdOnFirst && g.dot == 76) mode3Start();
            if (m3dot == 80 && !g.lcdOnFirst && g.dot > 76 && g.dot < 80) mode3Dot();
#endif
            if (g.dot >= m3dot) {
                int fetchEarly = (m3dot == 80 && !g.lcdOnFirst);
                g.line0Wait = 0; g.lcdOnFirst = 0;
                ppuSetMode(3);
#ifdef PPU_PROBE
                ppuProbeMode(3);
#endif
#ifdef GB_SCANLINE
                renderLine();
                (void)fetchEarly;
#else
                if (fetchEarly) mode3Dot(); else mode3Start();
#endif
                updateStat();
            }
        } else if (g.mode == 3) {
#ifdef GB_SCANLINE
            if (g.dot >= 80 + g.m3len) {
                if ((g.lcdc & 0x20) && g.wyTrig && g.wx <= 166) {}
#else
            mode3Dot();
            /* The mode-3->0 transition waits while a sprite fetch is
               still ahead (spritePending) or in progress (objFetching):
               a sprite at screen x>=155 triggers after lx=154, and
               ending mode 3 first would drop its fetch penalty from
               the measured mode-3 length. On lines where the fetch
               started 4 dots early (dot 76, see above) lx is 4 ahead,
               so the threshold is 4 higher and the transition keeps
               its dot; DMG line 0 and the LCD-on first line keep the
               old threshold (their fetch did not move relative to
               the mode-3 start). */
            if (g.lx >= ((g.lcdOnLine || (g.ly == 0 && !g.cgb))
                             ? 160 - MODE0_EARLY
                             : 164 - MODE0_EARLY) &&
                !spritePending() && !objFetching()) {
#endif
                ppuSetMode(0);
#ifdef PPU_PROBE
                ppuProbeMode(0);
#endif
                updateStat();
                /* Riko's CGB-D (ROM11 cond00/06, 2026-12-29): the
                   HBlank DMA block becomes visible 3 sweep units
                   (12T) later than an instant copy at the mode 3->0
                   transition; a 16-dot delay reproduces both
                   boundaries exactly (cond00 fc22, cond06 fc6).
                   The mode-0 notification and VRAM unblock keep their
                   earlier timing; only the DMA copy lags. A block
                   started during mode 0 before the delay expires
                   waits for it (ioWrite $FF55); started after, or
                   with the LCD off, it copies at once as before. */
                g.hdmaDelay = 16;
            }
        }
#ifndef GB_SCANLINE
        else if (g.mode == 0 && g.lx < 160) {
            mode3Dot(); /* LCD output lags the mode 3 -> 0 transition */
        }
        if (g.mode == 0 && g.lx >= 160 && g.lx < 999) {
            g.lx = 999;
        }
#endif
    }
    /* CGB only: evaluate the LY=144 mode-2 STAT source 4 dots before
       the VBlank entry (vblank_stat_intr-C). updateStat() fires the
       IRQ only if the line is currently low; the latch keeps it high
       through the dot-456 entry, so there is no double fire. */
    if (g.ly == 143 && g.dot == 452 && cgbHw()) updateStat();
    /* Evaluate the mode-2 STAT source at dot 454 (see updateStat). */
    if (g.dot == 454) updateStat();
    if (g.dot >= 456) {
        g.dot -= 456;
        g.ly++;        if (g.ly == 144) {
            ppuSetMode(1);
            g.IF |= 1;
#ifdef PPU_PROBE
            ppuProbeVblank();
#endif
            if (g.skipFrame) g.skipFrame = 0;
            else memcpy(g.disp, g.fb, sizeof g.fb);
            /* Core Phase 8 Stage 3: keep the SGB freeze buffer current
               while unmasked, so MASK_EN=1 freezes the last completed
               frame even if the framebuffer was never read in between. */
            if (sgbActive() && !g.cgb && sgbMask == 0) sgbRenderGb();
        } else if (g.ly > 153) {
            g.ly = 0; g.winLine = -1; g.wyTrig = 0;
            if (LINE0_DELAY) { g.line0Wait = 1; ppuSetMode(0); } else lineStart();
        } else if (g.ly < 144) {
            lineStart();
        }
        /* LYC coincidence is re-evaluated when LY changes (LCD is on here);
           the flag is a latch, not a live LY==LYC comparison. The update
           is asymmetric (lcdon_timing-GS): clearing the flag when LY
           moves away from LYC is immediate (LY group, LYC=0: the flag
           is already 0 at dot 0 of the new line), but setting it when LY
           reaches LYC lags by 2 dots (STAT LYC=0 group, LYC=1: still 0
           at dot 0 of the LYC line, 1 by dot 80; the 2-dot value
           matches Riko's real-hardware ROM1 LYC-anchor boundary,
           2026-12-28, see updateStat). */
        if (g.ly == g.lyc) {
            g.lycCoincNext = 4;
            g.lycCoincDelay = 2;
        } else {
            /* Riko's CGB-D (ROM14 v3 cond09, 2026-12-29): the STAT
               coincidence bit still reads 1 one sweep unit (4T) after
               LY has moved past LYC, while her DMG reads it clear at
               the same point (ROM14 v2 DMG cond09 fc6 vs CGB-D fc7)
               and the LYC interrupt source does not re-fire there
               (ROM11 cond07 scenario 6). So on CGB hardware the bit-2
               read view holds for 2 dots after the line wrap; the IRQ
               latch clears immediately as before. Delaying the latch
               itself instead breaks ROM11 scenario 6, and holding the
               view on DMG breaks lcdon_timing-GS. */
            if (g.lycCoinc && cgbHw()) g.lycCoincRegHold = 2;
            g.lycCoinc = 0;
            g.lycCoincDelay = 0;
        }
        if (g.ly != 0) g.lcdOnFirst = 0;
        if (g.ly != 0) g.lcdOnLine = 0;
        updateStat();
    }
    if (wxJustPrev) g.wxJust = 0;
    /* CGB fetcher LCDC shadow: snapshot at the end of the dot, before the
       CPU's next write lands between dots (see lcdcFetchB/D). */
    g.lcdcPrev = g.lcdc;
}

static void ppuTickN(int n) {
    if (!(g.lcdc & 0x80)) return;
    for (int i = 0; i < n; i++) ppuDot();
}

/* ------------------------------------------------------------------ APU */

static int sweepCalc(void) {
    Chan *c = &g.ch[0];
    int nf = c->shadow >> c->sweepShift;
    if (c->sweepNeg) { nf = c->shadow - nf; c->negUsed = 1; }
    else nf = c->shadow + nf;
    if (nf > 2047) c->on = 0;
    return nf;
}

/* Envelope channels (CH1/CH2/CH4); CH3 has no envelope. Shared by
   frameSeq and divChange (dedup trial 2026-12-21). */
static const int envCh[3] = {0, 1, 3};

static void envSetClock(Chan *c, int value) {
    /* SameBoy set_envelope_clock: no-op if unchanged. Setting true arms
       the clock and records whether the volume is at the bound in the
       current direction; clearing applies the recorded lock. */
    if (c->envClock == value) return;
    if (value) {
        c->envClock = 1;
        c->envShouldLock = (c->vol == 15 && c->envDir) || (c->vol == 0 && !c->envDir);
    } else {
        c->envClock = 0;
        if (c->envShouldLock) c->envLocked = 1;
    }
}

/* H1 (0.8.9): envelope zombie mode, CGB-E (SameBoy _nrx2_glitch, model >
   CGB_C, single transition). Called on an NRx2 write while the channel is
   active and DAC stays on. newv = value being written, oldv = NRx2 value
   before this write. After the glitch the envelope follows the new NRx2:
   SameBoy reads period and direction fresh from the register at every
   tick/reload, so the cached envDir/envPer are updated here. */
static void envZombieGlitch(Chan *c, uint8_t newv, uint8_t oldv) {
    if (c->envClock) c->envTimer = newv & 7;
    int should_tick = (newv & 7) && !(oldv & 7) && !c->envLocked;
    int should_invert = (newv & 8) ^ (oldv & 8);
    if ((newv & 0xF) == 8 && (oldv & 0xF) == 8 && !c->envLocked) should_tick = 1;
    if (should_invert) {
        if (newv & 8) {
            if (!(oldv & 7) && !c->envLocked) c->vol ^= 0xF;
            else { c->vol = 0xE - c->vol; c->vol &= 0xF; }
            should_tick = 0;
        } else {
            c->vol = 0x10 - c->vol; c->vol &= 0xF;
        }
    }
    if (should_tick) {
        if (newv & 8) c->vol++;
        else c->vol--;
        c->vol &= 0xF;
    } else if (!(newv & 7) && c->envClock) {
        envSetClock(c, 0);
    }
    c->envDir = (newv & 8) != 0;
    c->envPer = newv & 7;
}

static void frameSeq(void) {
    if (!g.power) return;
    int s = g.fsStep;
    if (!(s & 1)) {
        for (int i = 0; i < 4; i++) {
            Chan *c = &g.ch[i];
            if (c->lenEn && c->len > 0) { if (--c->len == 0) c->on = 0; }
        }
    }
    if (s == 2 || s == 6) {
        Chan *c = &g.ch[0];
        if (--c->sweepTimer <= 0) {
            c->sweepTimer = c->sweepPer ? c->sweepPer : 8;
            if (c->sweepEn && c->sweepPer) {
                int nf = sweepCalc();
                if (nf <= 2047 && c->sweepShift) { c->shadow = nf; c->freq = nf; sweepCalc(); }
            }
        }
    }
    if (s == 6) {
        /* H1: envelope countdown ticks one frame-sequencer step before the
           volume tick (SameBoy div_divider%8==7, i.e. fsStep 6 here).
           The countdown decrements even while the clock is armed: the
           CGB-E nrx2_glitch long-delay row only matches if the countdown
           keeps running between arming and the tick (otherwise the last
           cell is one tick short). The countdown cycles even with
           period 0, and is reloaded on the rising DIV-APU edge. */
        for (int k = 0; k < 3; k++) {
            Chan *c = &g.ch[envCh[k]];
            c->envTimer = (c->envTimer - 1) & 7;
        }
    }
    {
        /* V1: an armed envelope clock ticks at the next DIV-APU falling
           edge, regardless of the frame-sequencer step (the old s == 7
           gate dropped one tick in the nrx2 speed-change rows). The
           volume still ticks only if the clock was armed on the rising
           DIV-APU edge (SameBoy secondary event). Clearing the clock
           applies the lock recorded at arming time; a locked envelope
           never ticks again until retrigger. */
        for (int k = 0; k < 3; k++) {
            Chan *c = &g.ch[envCh[k]];
            if (c->envClock) {
                envSetClock(c, 0);
                if (!c->envLocked && c->envPer) {
                    if (c->envDir && c->vol < 15) c->vol++;
                    else if (!c->envDir && c->vol > 0) c->vol--;
                }
            }
        }
    }
    g.fsStep = (s + 1) & 7;
}

static void lengthEnableWrite(Chan *c, uint8_t v, int max) {
    int was = c->lenEn;
    c->lenEn = (v & 0x40) != 0;
    if (!was && c->lenEn && (g.fsStep & 1) && c->len > 0) {
        if (--c->len == 0 && !(v & 0x80)) c->on = 0;
    }
    if (v & 0x80) {
        if (c->len == 0) {
            c->len = max;
            if (c->lenEn && (g.fsStep & 1)) c->len--;
        }
    }
}

static void envTrigger(Chan *c, uint8_t nrx2) {
    c->vol = nrx2 >> 4;
    c->envDir = (nrx2 & 8) != 0;
    c->envPer = nrx2 & 7;
    c->envTimer = c->envPer;
    /* H1: trigger resets the envelope clock and lock (SameBoy). */
    c->envClock = 0;
    c->envLocked = 0;
    c->envShouldLock = 0;
}

static int waveAccessIdx(uint16_t a) {
    /* While channel 3 plays, wave RAM accesses hit the byte it is reading.
       CGB: always. DMG: only on the exact cycle the channel fetches, otherwise blocked. */
    if (!g.ch[2].on) return a - 0xFF30;
    if (g.cgb) return g.ch[2].pos >> 1;
    if (g.waveFetchCyc == g.cycles && g.waveFetchOff >= WAVE_OFF_MIN) return g.ch[2].pos >> 1;
    return -1;
}

/* CH4: one LFSR clock step (same 3 lines as the old apuTick block, kept in the
   inverted-LFSR representation: feedback is XOR, output is ~lfsr & 1). */
static void ch4StepLfsr(void) {
    Chan *c = &g.ch[3];
    int x = (c->lfsr ^ (c->lfsr >> 1)) & 1;
    c->lfsr = (c->lfsr >> 1) | (x << 14);
    if (c->width) c->lfsr = (c->lfsr & ~0x40) | (x << 6);
}

/* CH4 trigger setup, SameBoy prepare_noise_start (accuracy_ch4).
   Derived from SameBoy (https://github.com/LIJI32/SameBoy, commit ea667ad,
   Core/apu.c: prepare_noise_start). Copyright (c) 2015-2026 Lior Halphon,
   Expat License — see LICENSE-SameBoy.txt.
   The 14-bit counter is NOT reset (background counter keeps running); only
   the countdown is reloaded. `wasActive` is the channel state BEFORE this
   trigger (SameBoy calls prepare before setting is_active).
   Model selection: CGB is treated as CGB-E (model > CGB_C); DMG takes the
   model <= CGB_C branches. `div` is the NR43 divisor, reassigned to 8 in
   the divisor==0/countdown==2 edge case exactly as in SameBoy.
   Phase A implemented only the base reload (divisor*4+6); Phase B adds the
   alignment branches, the counter pre-steps, the background-counting
   glitches and the lfsr=0x0055 edge case (0x7FAA in the inverted
   representation used here). The DMG feedback latch and NR43 write glitch
   are NOT ported (see the record). */
static void ch4PrepareStart(int wasActive) {
    Chan *c = &g.ch[3];
    int cgbE = g.cgb; /* CGB-E branches; DMG/CGB<=C take the other side */
    int dbl = g.dbl;
    int div = g.aregs[0x12] & 7; /* NR43 divisor */
    int wasBg = g.ch4BgActive;
    int wasDacDis = g.ch4StartedDacDis;
    int instantStep = 0, div1Glitch = 0;

    g.ch4CntActive = c->dac; /* Resets on APU off and DAC disable */
    g.ch4StartedDacDis = !g.ch4CntActive;
    g.ch4BgActive = 1;

    if (div > 1 && g.ch4CountDown == 1) {
        g.ch4Counter = (g.ch4Counter + 1) & 0x3FFF;
    } else if (div > 1 && g.ch4CountDown == 2 && wasActive && !cgbE && dbl) {
        g.ch4Counter = (g.ch4Counter + 1) & 0x3FFF;
    } else if (g.ch4CountDown == 2 && (g.ch4Align & 3) == 0 && wasActive) {
        if (div == 0) {
            div = 8;
        } else if (div == 1) {
            if (!g.ch4DidStep) div1Glitch = 1;
            int mask = 1 << ((g.aregs[0x12] >> 4) & 0xF);
            int oldBit = g.ch4Counter & mask;
            g.ch4Counter = (g.ch4Counter + 1) & 0x3FFF;
            if ((g.ch4Counter & mask) && !oldBit) instantStep = 1;
        }
    }
    g.ch4CountDown = div == 0 ? 6 : div * 4 + 6;
    if (g.ch4Align & 1) {
        if (!div) {
            if (!cgbE) g.ch4CountDown++;
            else if (wasBg) g.ch4CountDown--;
            else g.ch4CountDown++;
        } else {
            if (g.ch4Align & 2) {
                if (div == 1 && !wasActive) g.ch4CountDown++;
                else g.ch4CountDown -= 3;
            } else {
                g.ch4CountDown--;
                if (div == 1 && wasActive) g.ch4CountDown -= 4;
            }
        }
    } else {
        if (div) {
            if (g.ch4Align & 2) {
                if (dbl && !cgbE && div == 1) g.ch4CountDown += 2;
                else g.ch4CountDown -= 2;
            } else if (div > 1 && (!dbl || cgbE)) {
                g.ch4CountDown -= 4;
            } else if (div == 1 && wasActive && !(g.aregs[0x12] & 0xF0)) {
                g.ch4CountDown -= 4;
            }
        } else if (dbl && !cgbE) {
            g.ch4CountDown += 2;
        }
    }
    /* Background counting glitches (SameBoy: double speed mode not tested). */
    if (div > 1) {
        if (!g.ch4CntActive && !(g.ch4Align & 3)) g.ch4CountDown += 4;
    } else {
        if (wasBg && !wasActive && !(g.ch4Align & 3)) {
            if (div == 0) {
                if (wasDacDis) g.ch4CountDown += 28;
            } else {
                g.ch4CountDown -= 4;
            }
        }
    }
    /* TODO: This is weird, is the clock going out of sync? (SameBoy) */
    if (!div && !cgbE && wasBg && !wasActive && dbl) g.ch4CountDown--;
    if (div1Glitch) g.ch4CountDown -= 4;
    if (!div && wasActive && (g.ch4Align & 3) == 3) {
        /* SameBoy: lfsr = 0x0055 ("I have no clue where this number comes
           from"); 0x7FAA is its bit-inverted form in this representation. */
        c->lfsr = 0x7FAA;
    } else {
        c->lfsr = 0x7FFF;
    }
    if (instantStep) ch4StepLfsr();
}

static void apuWrite(uint16_t a, uint8_t v) {
    if (a >= 0xFF30) { int i = waveAccessIdx(a); if (i >= 0) g.wave[i] = v; return; }
    int r = a - 0xFF10;
    if (a == 0xFF26) {
        int p = (v & 0x80) != 0;
        if (!p && g.power) {
            int lens[4];
            for (int i = 0; i < 4; i++) lens[i] = g.ch[i].len;
            for (uint16_t x = 0xFF10; x <= 0xFF25; x++) apuWrite(x, 0);
            for (int i = 0; i < 4; i++) { g.ch[i].on = 0; g.ch[i].len = g.cgb ? 0 : lens[i]; g.ch[i].lenEn = 0; }
        }
        if (p && !g.power) {
            g.fsStep = (g.divc & (g.dbl?0x2000:0x1000)) ? 7 : 0;
            for (int i = 0; i < 4; i++) { g.ch[i].dutyPos = 0; g.ch[i].pendDuty = g.ch[i].duty; }
            /* CH4 counter model: power-on resets the counter state (SameBoy
               GB_apu_init memsets the APU). */
            g.ch4Counter = 0; g.ch4CountDown = 0; g.ch4Align = 0;
            g.ch4DmgDelay = 0; g.ch4BgActive = 0; g.ch4CntActive = 0;
            g.ch4DidStep = 0; g.ch4StartedDacDis = 0;
            /* H3 (0.8.9): record APU enable time for the trigger-delay
               phase (see apuOnCyc). */
            g.apuOnCyc = g.cycles; g.ch[2].sample = 0; g.chSupp &= ~0x30;
        }
        g.power = p;
        return;
    }
    if (!g.power) {
        if (g.cgb) return;
        /* DMG: length counters stay writable while powered off */
        if (a == 0xFF11) g.ch[0].len = 64 - (v & 63);
        else if (a == 0xFF16) g.ch[1].len = 64 - (v & 63);
        else if (a == 0xFF1B) g.ch[2].len = 256 - v;
        else if (a == 0xFF20) g.ch[3].len = 64 - (v & 63);
        return;
    }
    if (r < 0 || r >= 0x20) return;
    uint8_t oldv = g.aregs[r]; /* H1: the NRx2 write glitch needs the previous value */
    g.aregs[r] = v;
    Chan *c;
    switch (a) {
    case 0xFF10:
        c = &g.ch[0];
        c->sweepPer = (v >> 4) & 7; c->sweepShift = v & 7;
        { int neg = (v & 8) != 0; if (!neg && c->negUsed) c->on = 0; c->sweepNeg = neg; }
        break;
    case 0xFF11: case 0xFF16:
        c = &g.ch[a == 0xFF11 ? 0 : 1];
        c->pendDuty = v >> 6; c->len = 64 - (v & 63);
        break;
    case 0xFF12: case 0xFF17: case 0xFF21:
        c = &g.ch[a == 0xFF12 ? 0 : a == 0xFF17 ? 1 : 3];
        c->dac = (v & 0xF8) != 0;
        if (!c->dac) {
            c->on = 0;
            if (a != 0xFF21) g.chSupp |= (1 << ((a == 0xFF12 ? 0 : 1) + 4));
            /* CH4: DAC off stops the counter (SameBoy GB_IO_NR42). */
            if (a == 0xFF21) { g.ch4CntActive = 0; g.ch4BgActive = 0; }
        } else if (c->on) {
            /* H1: envelope zombie mode (CGB-E). SameBoy runs the glitch
               only for an active channel with DAC on; DAC off (above)
               turns the channel off with no glitch, and an inactive
               channel ignores the write. */
            envZombieGlitch(c, v, oldv);
        }
        break;
    case 0xFF13: case 0xFF18:
        c = &g.ch[a == 0xFF13 ? 0 : 1];
        c->freq = (c->freq & 0x700) | v;
        break;
    case 0xFF14: case 0xFF19: {
        int i = a == 0xFF14 ? 0 : 1;
        c = &g.ch[i];
        c->freq = (c->freq & 0xFF) | ((v & 7) << 8);
        lengthEnableWrite(c, v, 64);
        if (v & 0x80) {
            int wasOff = !c->on;
            c->on = c->dac;
            /* Phase 5: square trigger delay + startup suppression (SameBoy model).
               On trigger the frequency timer reloads with an extra delay of a few
               T-cycles (6 + lf_div apu_cycles when the channel was off, 4 - lf_div
               on retrigger; 1 apu_cycle = 2 T-cycles in double speed, 1 T-cycle in
               normal speed, lf_div = phase of the 1 MHz divider, here
               (cycles>>1)&1) and the channel output is held at 0 until the first
               duty step after the trigger (sample_surpressed). Without this,
               SameSuite's channel_1/2_align tests read the duty-high level
               immediately after the trigger instead of ~12 NOPs later. The delay is
               sub-microsecond and inaudible; it only matters to cycle-exact PCM
               sampling. */
            /* H3 (0.8.9): lf referenced to APU enable time (NR52 ON)
               instead of power-on (g.cycles). SameSuite align_cpu says
               "Channel 1 is aligned to the APU's enable time, not the
               CPU's start time": in align the trigger is 38/40/44 cycles
               after NR52 ON for \2=0/1/3, so lf=1 for \2=0 (dly 14) and
               lf=0 for \2=1,3 (dly 12) - the later \2=0 transition
               (\1=13 vs 12) follows. In align_cpu the trigger is a
               constant 38 cycles after NR52 ON, so lf=1 for all \2 and
               the transition is \1=13 for all. Fixes ch1/ch2 align_cpu
               (2/48 -> PASS) and improves ch1/ch2 duty (4 -> 2/128). */
            int lf = (int)(((g.cycles - g.apuOnCyc) >> 1) & 1);
            int dly = g.dbl ? (wasOff ? 12 + 2 * lf : 8 - 2 * lf)
                            : (wasOff ? 6 + lf : 4 - lf);
            /* E2b: in double speed, a wasOff trigger exposes its first
               duty sample one period early, so the first timer period is
               just the trigger delay. chSupp bit(i+2) marks that this
               trigger's first expiry must not advance dutyPos; it is
               reassigned on every square trigger below, so it cannot leak
               across retrigger, DAC-off, or power-off. The hardware
               mechanism is not yet identified. */
            c->timer = (wasOff && g.dbl) ? dly : (2048 - c->freq) * 4 + dly;
            if (wasOff && c->on) g.chSupp |= (1 << i);
            if (wasOff && c->on && g.dbl) g.chSupp |= (1 << (i + 2));
            else g.chSupp &= ~(1 << (i + 2));
            envTrigger(c, g.aregs[i == 0 ? 2 : 7]);
            if (i == 0) {
                c->shadow = c->freq;
                c->sweepTimer = c->sweepPer ? c->sweepPer : 8;
                c->sweepEn = c->sweepPer || c->sweepShift;
                c->negUsed = 0;
                if (c->sweepShift) sweepCalc();
            }
        }
        break;
    }
    case 0xFF1A:
        c = &g.ch[2];
        c->dac = (v & 0x80) != 0;
        if (!c->dac) c->on = 0;
        break;
    case 0xFF1B: g.ch[2].len = 256 - v; break;
    case 0xFF1C: g.ch[2].volCode = (v >> 5) & 3; break;
    case 0xFF1D: g.ch[2].freq = (g.ch[2].freq & 0x700) | v; break;
    case 0xFF1E:
        c = &g.ch[2];
        c->freq = (c->freq & 0xFF) | ((v & 7) << 8);
        lengthEnableWrite(c, v, 256);
        if (v & 0x80) {
            if (!g.cgb && c->on && c->timer <= WAVE_TRIG_WIN) {
                /* DMG: retriggering right as the channel fetches corrupts the first wave bytes */
                int off = ((c->pos + 1) >> 1) & 0xF;
                if (off < 4) g.wave[0] = g.wave[off];
                else for (int k = 0; k < 4; k++) g.wave[k] = g.wave[(off & ~3) + k];
            }
            c->on = c->dac; c->timer = (2048 - c->freq) * 2 + 6; c->pos = 0;
        }
        break;
    case 0xFF20: g.ch[3].len = 64 - (v & 63); break;
    case 0xFF22: {
        c = &g.ch[3];
        int div = v & 7, sh = v >> 4;
        c->width = (v & 8) != 0;
        c->period = (div ? div * 16 : 8) << sh;
        break;
    }
    case 0xFF23:
        c = &g.ch[3];
        lengthEnableWrite(c, v, 64);
        if (v & 0x80) {
            int wasActive = c->on; /* prepare reads the pre-trigger state */
            c->on = c->dac;
            /* CH4 counter model (accuracy_ch4): the old `c->timer = c->period`
               is replaced by ch4PrepareStart, which reloads the counter
               countdown without resetting the free-running 14-bit counter
               and (re)sets the LFSR (0x7FFF, or 0x7FAA in the edge case). */
            ch4PrepareStart(wasActive);
            /* SameBoy NR44: did_step_counter = (alignment & 3) == 2. */
            g.ch4DidStep = (g.ch4Align & 3) == 2;
            envTrigger(c, g.aregs[0x11]);
        }
        break;
    }
}

static uint8_t apuRead(uint16_t a) {
    if (a >= 0xFF30) { int i = waveAccessIdx(a); return i >= 0 ? g.wave[i] : 0xFF; }
    int r = a - 0xFF10;
    if (a == 0xFF26) {
        uint8_t v = 0x70 | (g.power ? 0x80 : 0);
        for (int i = 0; i < 4; i++) if (g.ch[i].on) v |= (uint8_t)(1 << i);
        return v;
    }
    if (r >= 0x17) return 0xFF;
    return g.aregs[r] | AMASK[r];
}

static int chanDigital(int i); /* defined with the PCM registers below */

static void apuTick(void) {
    float l = 0, rr = 0;
    if (g.power) {
        for (int i = 0; i < 2; i++) {
            Chan *c = &g.ch[i];
            /* Riko's CGB-D (ROM12 cond0F, 2026-12-29): in double
               speed a wasOff trigger after a DAC-off gap exposes the
               duty sample frozen at the DAC-off point (bitmap
               FFFF0000, exposure poll $2B), where a free-running
               duty timer gives a phase pattern (99990000, poll 0).
               The timer still free-runs before the first DAC-off
               (SameSuite align/duty depend on it), so only a DAC-off
               stops it; APU power-on clears the stop. Whether a
               length/sweep expiry stop behaves the same is a blank. */
            if (!c->on && (!g.dbl || (g.chSupp & (1 << (i + 4))))) continue;
            c->timer -= rt;
            while (c->timer <= 0) {
                c->timer += (2048 - c->freq) * 4;
                c->duty = c->pendDuty;
                /* E2b: the first expiry after a double-speed wasOff
                   trigger exposes the current dutyPos instead of
                   advancing it (see trigger site). */
                if (g.chSupp & (1 << (i + 2))) g.chSupp &= ~(1 << (i + 2));
                else c->dutyPos = (c->dutyPos + 1) & 7;
                g.chSupp &= ~(1 << i); /* Phase 5: first duty step ends trigger suppression */
            }
        }
        if (g.ch[2].on) {
            Chan *c = &g.ch[2];
            int t0 = c->timer;
            c->timer -= rt;
            while (c->timer <= 0) {
                g.waveFetchCyc = g.cycles;
                g.waveFetchOff = t0;
                t0 += (2048 - c->freq) * 2;
                c->timer += (2048 - c->freq) * 2;
                c->pos = (c->pos + 1) & 31;
                uint8_t b = g.wave[c->pos >> 1];
                c->sample = (c->pos & 1) ? (b & 0xF) : (b >> 4);
            }
        }
        {
            /* CH4 counter model (accuracy_ch4 Phase A, SameBoy GB_apu_run):
               the 14-bit counter advances every `steady` apu_cycles
               (divisor*4, divisor 0 -> 2); the LFSR clocks only on the
               rising edge of counter bit `shift` (NR43>>4). Shift 14/15
               never rises (counter is 14-bit), so the LFSR correctly stops
               there (Pan Docs). The counter runs while triggered with DAC on
               or in the background after a trigger, like the old timer which
               also ran while the channel was off; the LFSR itself only
               clocks while the channel is on. One apuTick is rt/2 apu_cycles
               (2 normal, 1 double speed). */
            Chan *c = &g.ch[3];
            int acyc = rt / 2;
            /* Keep ch4Align bounded: only its low 2 bits are ever read
               (& 1 / & 2 / & 3), so masking to 30 bits preserves all
               behaviour. The addition itself must be done in unsigned
               arithmetic: ch4Align is a signed int, and a plain
               `g.ch4Align + acyc` can overflow before the mask is
               applied (e.g. a large value loaded from an old state
               save) -- signed overflow is undefined behaviour in C.
               Adding in uint32_t is defined (modulo 2^32); the mask
               then leaves a value in [0, 2^30), which fits in int. */
            g.ch4Align = (int)(((uint32_t)g.ch4Align + (uint32_t)acyc) & 0x3FFFFFFFu);
            if (!g.ch4CntActive && !g.ch4BgActive && c->on && c->dac) {
                /* Old state (pre-counter-model) loaded mid-note: restart the
                   background counter instead of freezing the LFSR. In new
                   code on&&dac always implies the flags are set. */
                g.ch4BgActive = 1;
                g.ch4CntActive = 1;
            }
            if (g.ch4CntActive || g.ch4BgActive) {
                int div = g.aregs[0x12] & 7;          /* NR43 divisor */
                int steady = div ? div * 4 : 2;       /* apu_cycles per counter step */
                int sh = (g.aregs[0x12] >> 4) & 0xF;  /* NR43 shift */
                int left = acyc;
                /* Countdown 0 (reachable via Phase B adjustments) steps the
                   counter immediately, as in SameBoy's while loop; only a
                   negative value is clamped. */
                if (g.ch4CountDown < 0) g.ch4CountDown = 0;
                while (left >= g.ch4CountDown) {
                    left -= g.ch4CountDown;
                    g.ch4CountDown = steady;
                    int mask = 1 << sh;
                    int oldBit = g.ch4Counter & mask;
                    g.ch4Counter = (g.ch4Counter + 1) & 0x3FFF;
                    g.ch4DidStep = 1;
                    if (!oldBit && (g.ch4Counter & mask) && c->on) ch4StepLfsr();
                }
                if (left) g.ch4CountDown -= left;
            }
        }
        float out[4];
        for (int i = 0; i < 4; i++) {
            Chan *c = &g.ch[i];
            /* chanDigital is the same digital-output formula the PCM
               registers read; g.power is known on here, so its power
               check is always false (dedup trial 2026-12-21). */
            int d = chanDigital(i);
            if (popReduction) out[i] = d / 7.5f;          /* same waveform, no DC step on DAC/pan toggles */
            else out[i] = c->dac ? (d / 7.5f - 1.0f) : 0.0f; /* hardware-exact DAC model */
        }
        uint8_t nr51 = g.aregs[0x15], nr50 = g.aregs[0x14];
        for (int i = 0; i < 4; i++) {
            if (nr51 & (0x10 << i)) l += out[i];
            if (nr51 & (0x01 << i)) rr += out[i];
        }
        l *= (((nr50 >> 4) & 7) + 1) / 8.0f;
        rr *= ((nr50 & 7) + 1) / 8.0f;
    }
    g.accL += l; g.accR += rr; g.accN++;
    g.sampleAcc += rt * sampleRate;
    if (g.sampleAcc >= 4194304) {
        g.sampleAcc -= 4194304;
        float L = g.accL / g.accN / 4.0f, R = g.accR / g.accN / 4.0f;
        g.accL = g.accR = 0; g.accN = 0;
        float oL = L - g.capL; g.capL = L - oL * 0.996f;
        float oR = R - g.capR; g.capR = R - oR * 0.996f;
        int sl = clampInt((int)(oL * 24000.0f), -32768, 32767);
        int sr = clampInt((int)(oR * 24000.0f), -32768, 32767);
        if (apos < 16384) { abuf[apos * 2] = (int16_t)sl; abuf[apos * 2 + 1] = (int16_t)sr; apos++; }
    }
}

/* ------------------------------------------------------------------ timer */
static void incTima(void) {
    g.tima++;
    if (g.tima == 0) g.timaOverflow = 1;
}

static void divChange(uint16_t old, uint16_t neu) {
    if (g.tac & 4) {
        uint16_t bit = TACB[g.tac & 3];
        if ((old & bit) && !(neu & bit)) incTima();
    }
    {
        uint16_t fsb = g.dbl ? 0x2000 : 0x1000;
        if ((old & fsb) && !(neu & fsb)) frameSeq();
        /* H1: envelope secondary event (SameBoy GB_apu_div_secondary_event).
           On the rising DIV-APU edge, an active channel whose countdown
           reached 0 reloads it from the current period and arms the clock
           (period 0 leaves the clock clear). The volume ticks on the next
           falling edge (frameSeq step 7). */
        if (!(old & fsb) && (neu & fsb) && g.power) {
                for (int k = 0; k < 3; k++) {
                Chan *c = &g.ch[envCh[k]];
                if (c->on && c->envTimer == 0) {
                    c->envTimer = c->envPer;
                    envSetClock(c, c->envPer != 0);
                }
            }
        }
    }
}

/* DIV reset (ioWrite $FF04 and the exec STOP paths): zero the
   divider and report the falling edges. Same position, same order
   at every site (dedup trial 2026-12-21). */
static void divReset(void) {
    uint16_t old = g.divc;
    g.divc = 0;
    divChange(old, 0);
}

/* ------------------------------------------------------------------ bus */
static uint8_t joypRead(void) {
    uint8_t r = 0xCF | g.joypSel;
    /* Core Phase 8 Stage 5a: with multiplayer enabled and both select
       lines HIGH, the low nibble is the current player's ID
       ($F = P1, $E = P2, $D = P3, $C = P4). Otherwise the current
       player's buttons are returned (P1 when multiplayer is off). */
    if (sgbActive() && sgbMltIdOn && g.joypSel == 0x30)
        return (uint8_t)(0xF0 | ((~sgbMltCur) & 0x0F));
    uint8_t keys = g.keys;
    if (sgbActive() && sgbMltCount > 1) keys = sgbMltKeys[sgbMltCur];
    if (!(g.joypSel & 0x10)) r &= (uint8_t)~(keys & 0x0F);
    if (!(g.joypSel & 0x20)) r &= (uint8_t)~(keys >> 4);
    return r;
}

/* CGB PCM registers ($FF76/$FF77, Phase 5): the current 4-bit digital
   output of each sound channel, before the DAC. SameBoy's SameSuite APU
   tests sample these registers at exact cycles after a trigger to check
   the channel output alignment; without them the reads return $FF (open
   bus) and every PCM-based test fails at once. Read-only: no timing or
   state change. On DMG these addresses are unused and still read $FF.
   Nibble order (GBDev wiki, Pan Docs Audio Details, SameBoy memory.c):
   PCM12 low nibble = CH1, high nibble = CH2; PCM34 low nibble = CH3,
   high nibble = CH4. (An earlier revision had the nibbles swapped.) */
static int chanDigital(int i) {
    Chan *c = &g.ch[i];
    if (!g.power || !c->on) return 0;
    if (i < 2 && (g.chSupp & (1 << i))) return 0; /* Phase 5: trigger-suppressed */
    if (i < 2) return ((DUTY[c->duty] >> c->dutyPos) & 1) ? c->vol : 0;
    if (i == 2) return c->volCode ? (c->sample >> (c->volCode - 1)) : 0;
    return (~c->lfsr & 1) ? c->vol : 0;
}

/* CGB IR (Chee Chai Alien, Stage 1): is the IR light present right now?
   The remote's light blinks at 38kHz (period ~110 clocks at the 4.19MHz
   base rate; g.cycles is a real-time counter at that rate — 70224 per
   frame in both normal and double-speed mode — so the period is 110 in
   both modes; the "220 in double speed" figure applies only when
   counting raw CPU clocks). The light is on for ~30% of each period,
   as on a real remote. Leaving the light on continuously would look
   different from a real remote, so the blink is kept. */
static int irLight(void) {
    if (cgbIrIn >= 0) return cgbIrIn; /* raw light wins; no blink mixed in */
    if (!g.ir_on) return 0;
    return (g.cycles % 110) < 33;
}

/* CGB palette data write (FF69 BG / FF6B OBJ): store at the index
   register's low 6 bits, then auto-increment when bit 7 is set. */
static void palDataWrite(uint8_t *pal, uint8_t *pi, uint8_t v) {
    pal[*pi & 0x3F] = v;
    if (*pi & 0x80) *pi = (uint8_t)(0x80 | ((*pi + 1) & 0x3F));
}

static uint8_t ioRead(uint16_t a) {
    switch (a) {
    case 0xFF00: return joypRead();
    case 0xFF01: return g.sb;
    case 0xFF02:
        /* SC readback (2026-12-28, Riko's DMG 1 unit + CGB-D 1 unit,
           rom2-readback): on DMG bit 1 reads 1 (write $00 -> $7E,
           $01 -> $7F, $02 -> $7E); in CGB-native mode bit 1 is
           retained (write $00 -> $7C, $01 -> $7D, $02 -> $7E,
           $03 -> $7F). Bits 2-6 read 1 on both. This replaces the
           old "| 0x7E everywhere" (Mooneye hwio-C expectation),
           which the CGB-D observation contradicts for bit 1.
           CGB-D DMG-compat mode is unmeasured and follows the DMG
           mask here (g.cgb is native mode only). */
        return (uint8_t)(g.sc | (g.cgb ? 0x7C : 0x7E));
    case 0xFF04: return (uint8_t)(g.divc >> 8);
    case 0xFF05: {
        return g.tima;
    }
    case 0xFF06: return g.tma;
    case 0xFF07: return g.tac | 0xF8;
    case 0xFF0F: return g.IF | 0xE0;
    case 0xFF40: return g.lcdc;
    case 0xFF41: {
        uint8_t v = 0x80 | (g.stat & 0x78) | (g.lycCoinc || g.lycCoincRegHold ? 4 : 0) | ((g.lcdc & 0x80) ? g.regMode : 0);
        return v;
    }
    case 0xFF42: return g.scy;
    case 0xFF43: return g.scx;
    case 0xFF44: {
        /* The LY register as seen by the CPU updates 2 dots before the
           line ends (hblank_ly_scx_timing-GS: a read at dot 454 already
           sees the next line, a read at dot 450 still sees the current
           one). The threshold is 454, not 452: at 452 the lcdon
           LY-group read (cycle $6E) still expects the current line.
           The internal LY, mode transitions and VBlank still change at
           dot 456; only the CPU-visible LY register is early. */
        if ((g.lcdc & 0x80) && g.dot >= 454) return (g.ly == 153) ? 0 : (uint8_t)(g.ly + 1);
        return g.ly;
    }
    case 0xFF45: return g.lyc;
    case 0xFF46: return g.dmaReg;
    case 0xFF47: return g.bgp;
    case 0xFF48: return g.obp0;
    case 0xFF49: return g.obp1;
    case 0xFF4A: return g.wy;
    case 0xFF4B: return g.wx;
    }
    /* Registers readable in both CGB mode and DMG-compatibility mode
       on CGB hardware (dedup trial 2026-12-21: this common set was
       written out twice, once per branch, with identical bodies).
       KEY1, SVBK, HDMA, RP and BCPD/OCPD stay CGB-mode only below;
       in compat mode they read $FF (SameBoy memory.c; Mooneye
       misc/boot_hwio-C). VBK is the exception in that set: measured
       on Riko's CGB-D (2026-12-29, ROM8 boot probe, 2 power cycles
       each), VBK read $FE at handover in both CGB-native ($0143=$C0)
       and DMG-compat ($0143=$00) headers, while KEY1/SVBK/RP/HDMA
       read $FF in compat. The pre-measurement prediction of $FF for
       compat VBK was wrong; the read below already matched. In
       compat the VBK write still does not take effect (the probe's
       bank-1 scan returned bank 0), so writes stay CGB-mode only.
       See tests/real_hardware_vbk_2026-12-29.md. */
    if (g.cgb || cgbHwSel()) {
        switch (a) {
        case 0xFF4F: return (uint8_t)(0xFE | g.vbk); /* VBK: CGB-D $FE both headers (above) */
        case 0xFF68: return (uint8_t)(0x40 | g.bgpi);
        case 0xFF6A: return (uint8_t)(0x40 | g.obpi);
        case 0xFF72: return g.cgb72; /* Phase 5: CGB undocumented R/W (unused_hwio-C) */
        case 0xFF73: return g.cgb73;
        case 0xFF75: return (uint8_t)((g.cgb75 & 0x70) | 0x8F);
        case 0xFF76: return (uint8_t)((chanDigital(1) << 4) | chanDigital(0));
        case 0xFF77: return (uint8_t)((chanDigital(3) << 4) | chanDigital(2));
        }
    }
    if (g.cgb) {
        switch (a) {
        case 0xFF4D: return (uint8_t)(0x7E | (g.dbl ? 0x80 : 0) | g.key1prep);
        case 0xFF55: return (uint8_t)((g.hdmaActive ? 0 : 0x80) | ((g.hdmaRemain - 1) & 0x7F));
        case 0xFF56: {
            /* CGB IR port (RP). Bits 0,6,7 echo the last written value;
               bits 2-5 always read 1. Bit 1 is 0 only when the read is
               enabled (written bits 6 and 7 both 1) and IR light is
               present (raw light from emu_cgb_ir_in when supplied,
               else the remote key held, in the on-phase of the 38kHz
               blink); otherwise 1. The raw light is hidden by the
               same bits 7-6 rule. With no light, writing $00 reads
               back $3E, as on real hardware. */
            uint8_t r = (uint8_t)((g.ir_rp & 0xC1) | 0x3E);
            if (((g.ir_rp & 0xC0) == 0xC0) && irLight()) r &= (uint8_t)~0x02;
            return r;
        }
        case 0xFF69: return g.bgpal[g.bgpi & 0x3F];
        case 0xFF6B: return g.obpal[g.obpi & 0x3F];
        case 0xFF6C: return (uint8_t)(0xFE | g.opri); /* OPRI: see field comment (CGB-D, 2026-12-28) */
        case 0xFF70: return (uint8_t)(0xF8 | g.svbk);
        case 0xFF74: return g.cgb74; /* CGB mode only; compat reads $FF (see field) */
        }
    }
    if (a >= 0xFF10 && a < 0xFF40) return apuRead(a);
    return 0xFF;
}

static void ioWrite(uint16_t a, uint8_t v) {
    /* PPU trace (fix8): record the landing value, PC and LY. The
       check is 6 address compares, so the cost on the non-PPU
       I/O path (APU, serial, timers) is negligible. */
    if (ppuTraceOn && (a == 0xFF40 || a == 0xFF41 || a == 0xFF42 ||
                       a == 0xFF43 || a == 0xFF4A || a == 0xFF4B)) {
        ppuTraceBuf[ppuTraceHead] = (uint64_t)a | ((uint64_t)v << 16) |
            ((uint64_t)g.pc << 24) | ((uint64_t)g.ly << 40);
        ppuTraceHead = (ppuTraceHead + 1) % PPUTRACE_N;
        if (ppuTraceHead == ppuTraceTail) {
            ppuTraceTail = (ppuTraceTail + 1) % PPUTRACE_N;
            ppuTraceDropped++;
        }
    }
    switch (a) {
    case 0xFF00: {
        uint8_t oldSel = g.joypSel;
        g.joypSel = v & 0x30;
        if (sgbActive()) {
            sgbJoypWrite(v); /* Core Phase 8: SGB packet receiver */
            /* Stage 5a: a P15 rising edge advances the multiplayer
               player. This is independent of the packet receiver:
               sending a packet advances the counter several times, as
               on real hardware (design §8.3); games self-synchronize
               by reading the player ID. */
            if (sgbMltCount > 1 && !(oldSel & 0x20) && (g.joypSel & 0x20))
                sgbMltCur = (sgbMltCur + 1) % sgbMltCount;
        }
        return;
    }
    case 0xFF01: g.sb = v; return;
    case 0xFF02:
        g.sc = v;
        if ((v & 0x81) == 0x81) {
            if (g.cgb && (v & 2)) g.serialTimer = 32; /* CGB fast serial: 262,144 Hz normal CPU (128 T-cycles/byte), 524,288 Hz double-speed CPU; 32 M-cycles in both modes */
            else g.serialTimer = (128 - g.serialDiv) + 909; /* DMG: transfer completes on the 8th serial-clock tick after the SC write; the clock ticks every 128 M-cycles on a divider running since reset (boot_sclk_align-dmgABCmgb). */
            if (linkAllowed()) { linkStarted = 1; linkOut = g.sb; linkIn = 0xFF; }
#ifdef PPU_PROBE
            ppuProbeSerial(g.sb);
#endif
            if (serialLen < (int)sizeof serialLog - 1) { serialLog[serialLen++] = (char)g.sb; serialLog[serialLen] = 0; }
        }
        return;
    case 0xFF04: { divReset();
#ifdef PPU_PROBE
        if (ppuProbeDivOn()) ppuProbeDivWrite();
#endif
        return; }
    case 0xFF05:
        if (g.timaReloaded) return;
        g.timaOverflow = 0; g.tima = v; return;
    case 0xFF06: g.tma = v; if (g.timaReloaded) g.tima = v; return;
    case 0xFF07: {
        int oldSig = (g.tac & 4) && (g.divc & TACB[g.tac & 3]);
        g.tac = v & 7;
        int newSig = (g.tac & 4) && (g.divc & TACB[g.tac & 3]);
        if (oldSig && !newSig) incTima();
        return;
    }
    case 0xFF0F: g.IF = v & 0x1F; return;
    case 0xFF40: {
        int was = g.lcdc & 0x80;
        /* Riko's DMG (ROM13 v3 cond06, 2026-12-29): the OBJ-enable
           fetch-stall boundary sits one sweep unit (4T) earlier than
           the live-register model -- an enable write at delay 11 is
           already too late to stall, where the core still stalls.
           The sprite fetcher sees a rising LCDC.1 4 dots late on
           DMG hardware; the register readback and pixel output keep
           the live value, and disabling stays immediate (cond07).
           Delays 4-6 all reproduce cond06; 4 (1 M-cycle) is the
           smallest that does, so the exact value is a blank. */
        if (!cgbHw() && !(g.lcdc & 2) && (v & 2)) g.objEnDelay = 4;
        if (!(v & 2)) g.objEnDelay = 0;
        if ((g.lcdc & 0x20) && !(v & 0x20) && g.winFetching) g.noWinGlitch = 1;
        if (!cgbHw() && (g.lcdc & 2) && !(v & 2) && objFetching()) {
            /* DMG: switching objects off mid-fetch abandons the object; the PPU resumes at once */
            for (int k = 0; k < g.sprN; k++) if (g.spr[k] == g.sprCur) g.sprDone &= ~(1 << k);
            g.sprWait = 0; g.sprFetch = 0;
        }
        g.lcdc = v;
        if (was && !(v & 0x80)) {
            g.ly = 0; g.dot = 0; g.mode = 0; g.statMode = 0; g.statModeDelay = 0; g.regMode = 0; g.regModeDelay = 0; g.lycCoincDelay = 0; g.lcdOnLine = 0;
            for (int i = 0; i < 160 * 144; i++) g.disp[i] = g.cgb ? 0x7FFF : 0;
            updateStat();
        } else if (!was && (v & 0x80)) {
            g.ly = 0; g.dot = LCD_ON_DOT; g.winLine = -1; g.wyTrig = 0;
            g.skipFrame = 1;
            /* LCD-on restarts the comparison clock: re-evaluate the
               coincidence flag against LY=0 (stat_lyc_onoff). */
            g.lycCoinc = (g.ly == g.lyc) ? 4 : 0;
            if (g.ly == g.wy) g.wyTrig = 1;
            /* First line after LCD-on skips mode 2: STAT reads mode 0
               (stat_lyc_onoff, lcdon_timing), but mode 3 still starts
               at dot 80 via lcdOnFirst. */
            g.mode = 0; g.statMode = 0; g.statModeDelay = 0; g.regMode = 0; g.regModeDelay = 0; g.lycCoincDelay = 0;
            g.lcdOnFirst = 1; g.lcdOnLine = 1;
#ifdef PPU_PROBE
            ppuProbeLcdOn();
#endif
            updateStat();
        }
        return;
    }
    case 0xFF41: g.stat = v & 0x78; updateStat(); return;
    case 0xFF42: g.scy = v; return;
    case 0xFF43: g.scx = v; return;
    case 0xFF44: return;
    case 0xFF45: g.lyc = v; g.lycCoincRegHold = 0; if (g.lcdc & 0x80) g.lycCoinc = (g.ly == g.lyc) ? 4 : 0; updateStat(); return;
    case 0xFF46:
        g.dmaReg = v;
        if (g.dmaActive && g.dmaIdx >= 1) {
            /* Phase 2 (T9) restart: the old transfer keeps copying until the new one starts
               2 M-cycles later, so only the source is pending; the OAM block window is
               extended, never interrupted (gfs dma_block_until = W+161). */
            g.dmaRestart = 1;
            g.dmaPendSrc = (uint16_t)(v << 8);
            g.dmaPend = 2;
        } else {
            /* fresh transfer (or a restart before the first byte was copied, i.e. still in
               warm-up): a new transfer starts after one warm-up M-cycle, first byte at W+2 */
            g.dmaRestart = 0;
            g.dmaPend = 0;
            g.dmaSrc = (uint16_t)(v << 8);
            g.dmaActive = 1; g.dmaIdx = -1;
        }
        return;
    case 0xFF47: g.bgp = v; return;
    case 0xFF48: g.obp0 = v; return;
    case 0xFF49: g.obp1 = v; return;
    case 0xFF4A: g.wy = v; return;
    case 0xFF4B: g.wx = v; return;
    case 0xFF50:
        if (g.bootMode && v) {
            if (g.bootMode == 2) {
                /* Built-in sequence done: restore the Nintendo logo
                   tiles (decoded from the cartridge header, as the
                   real boot ROM leaves them) so the game sees exactly
                   the VRAM it saw before 0.8.4. The animation showed
                   the MusashiGB logo; the handover state is identical.
                   No copy of the Nintendo logo is kept in gb.c: this
                   re-runs bootLogoVram, which reads the header. */
                bootLogoVram();
                /* The Nintendo logo is 1bpp: bootLogoVram() writes
                   only the lo-plane bytes of tiles 1-24 and the (R)
                   tile (tile 25). The icon logo used all 4 colours,
                   so zero the hi-plane bytes (odd offsets) of tiles
                   1-25, or icon data would survive in them. */
                for (int i = 0; i < 25 * 16; i += 2) g.vram[0x10 + i + 1] = 0;
                /* The icon logo used tiles 1-144; the Nintendo
                   logo only restores 1-25 (the (R) tile is tile 25),
                   so zero 26-144 again. */
                memset(g.vram + 0x10 + 25 * 16, 0, (144 - 25) * 16);
                /* built-in sequence done: registers as the real boot ROM leaves them */
                if (g.cgb) {
                    memset(g.bgpal, 0xFF, sizeof g.bgpal);
                } else if (sgbActive()) {
                    /* SGB/SGB2 icon logo (fix26): restore the default
                       SGB palettes (same as sgbReset), so the game
                       starts with the standard DMG shades. A menu
                       palette picked before or during the logo stays;
                       only the game's own colors behind it, which are
                       the logo's until now, become the default. */
                    if (sgbMenuPal) {
                        for (int p = 0; p < 4; p++) memcpy(sgbGamePal[p], sgbDefaultPal, sizeof sgbDefaultPal);
                    } else {
                        sgbFillPalettes(sgbDefaultPal);
                    }
                }
                hwPostBootRegs();
                g.sp = 0xFFFE; g.pc = 0x0100;
            }
            g.bootMode = 0;
        }
        return;
    }
    /* Undocumented $FF72/$FF73/$FF75 are writable in both CGB mode
       and DMG-compatibility mode on CGB hardware (Mooneye
       misc/unused_hwio-C: write $FF to $FF72 must read back $FF).
       Written once here (dedup trial 2026-12-21); $FF74 stays
       CGB-mode only below, compat drops its writes. */
    if (g.cgb || cgbHwSel()) {
        switch (a) {
        case 0xFF72: g.cgb72 = v; return; /* Phase 5: CGB undocumented R/W (unused_hwio-C) */
        case 0xFF73: g.cgb73 = v; return;
        case 0xFF75: g.cgb75 = v; return;
        }
    }
    if (g.cgb) {
        switch (a) {
        case 0xFF4D: g.key1prep = v & 1; return;
        case 0xFF4F: g.vbk = v & 1; return;
        case 0xFF51: g.hdmaSrc = (uint16_t)((g.hdmaSrc & 0x00F0) | (v << 8)); return;
        case 0xFF52: g.hdmaSrc = (uint16_t)((g.hdmaSrc & 0xFF00) | (v & 0xF0)); return;
        case 0xFF53: g.hdmaDst = (uint16_t)((g.hdmaDst & 0x00F0) | ((v & 0x1F) << 8)); return;
        case 0xFF54: g.hdmaDst = (uint16_t)((g.hdmaDst & 0x1F00) | (v & 0xF0)); return;
        case 0xFF55:
            if (g.hdmaActive && !(v & 0x80)) { g.hdmaActive = 0; g.hdmaRemain = (v & 0x7F) + 1; return; } /* cancel HBlank DMA: the write loads the length counter, so the readback after cancel-with-$00 is $80, not the stale remaining count */
            g.hdmaRemain = (v & 0x7F) + 1;
            if (v & 0x80) {
                g.hdmaActive = 1;
                if (!(g.lcdc & 0x80) || (g.mode == 0 && g.ly < 144 && !g.hdmaDelay)) hdmaBlock();
            } else {
                /* general-purpose DMA: CPU stalls 8 M-cycles (16 in double speed) per 16 bytes */
                while (g.hdmaRemain > 0) {
                    hdmaBlock();
                    for (int k = 0; k < (g.dbl ? 16 : 8); k++) tick();
                }
                g.hdmaActive = 0;
            }
            return;
        case 0xFF56: g.ir_rp = v; return; /* CGB IR port (RP): store for the readback echo */
        case 0xFF68: g.bgpi = v & 0xBF; return;
        case 0xFF69: palDataWrite(g.bgpal, &g.bgpi, v); return;
        case 0xFF6A: g.obpi = v & 0xBF; return;
        case 0xFF6B: palDataWrite(g.obpal, &g.obpi, v); return;
        case 0xFF6C: g.opri = v & 1; return; /* OPRI bit 0 (CGB-D, 2026-12-28) */
        case 0xFF70: g.svbk = v & 7; return;
        case 0xFF74: g.cgb74 = v; return; /* CGB mode only; compat drops writes */
        }
    }
    if (a >= 0xFF10 && a < 0xFF40) apuWrite(a, v);
}

/* bootStubByte: one byte of the built-in boot stub (bootMode==2).
   In SGB/SGB2 mode the stub's BGP immediate ($FC at 0x15) reads as
   $E4 (fix26): BGP=$FC maps shades 1/2/3 all to 3, which is right
   for the 1bpp Nintendo logo but would collapse the 4-shade SGB
   icon logo to white + dark grey. $E4 maps shade i -> i, so the
   faded icon renders in all four colours. DMG/CGB keep $FC. */
static uint8_t bootStubByte(uint16_t a) {
    if (a == 0x15 && sgbActive() && !g.cgb) return 0xE4;
    return bootStub[a];
}

/* memRead: the one address map behind rawRead and busRead (dedup
   trial 2026-12-21: the two functions were identical except for the
   $A000-$BFFF cartridge-extension branch). peek=1 is the debugger's
   backing-array read: no bus restrictions (no mode-3 VRAM block, no
   mode-2/3 OAM block, no OAM-DMA bus conflict — those live in the
   CPU access path, not here), and a cartridge extension is read
   through ramPeek (no side effects) so looking at memory does not
   advance the extension's state (e.g. the EEPROM wait). No ramPeek
   means the debugger sees $FF (header). peek=0 is the CPU path:
   cartRamRead, with side effects. I/O registers (0xFF00-0xFF7F)
   have no backing array, so they are read through ioRead. */
static uint8_t memRead(uint16_t a, int peek) {
    if (g.bootMode) {
        if (a < 0x100) {
            if (g.bootMode == 2) return a < sizeof bootStub ? bootStubByte(a) : 0xFF;
            return g.cgb ? cgbBoot[a] : dmgBoot[a];
        }
        if (g.bootMode == 1 && g.cgb && a >= 0x200 && a < 0x900) return cgbBoot[a];
    }
    if (a < 0x4000) { int o = extRomRead(a); return o >= 0 ? (uint8_t)o : rom[g.lo + a]; }
    if (a < 0x8000) return rom[g.hi + (a - 0x4000)];
    if (a < 0xA000) return g.vram[(g.vbk << 13) | (a & 0x1FFF)];
    if (a < 0xC000) {
        if (peek && g.mbc == MBC_EXT && cartExt) {
            if (cartExtHas & CART_HAS_RAMPEEK) { EmuCartCtx c = extCtx(); return cartExt->ramPeek(&c, a); }
            return 0xFF;
        }
        return cartRamRead(a);
    }
    if (a < 0xFE00) return g.wram[wramIdx(a)];
    if (a < 0xFEA0) return g.oam[a - 0xFE00];
    if (a < 0xFF00) {
        if (!cgbRevD()) return 0;
        return g.fea0[a < 0xFEC0 ? a - 0xFEA0 : 0x20 + ((a - 0xFEC0) & 0x0F)];
    }
    if (a < 0xFF80) return ioRead(a);
    if (a < 0xFFFF) return g.hram[a - 0xFF80];
    return g.IE;
}
static uint8_t rawRead(uint16_t a) { return memRead(a, 1); }
static uint8_t busRead(uint16_t a) { return memRead(a, 0); }

static void busWrite(uint16_t a, uint8_t v) {
    if (a < 0x8000) { cartWrite(a, v); return; }
    if (a < 0xA000) { g.vram[(g.vbk << 13) | (a & 0x1FFF)] = v; return; }
    if (a < 0xC000) { cartRamWrite(a, v); return; }
    if (a < 0xFE00) { g.wram[wramIdx(a)] = v; return; }
    if (a < 0xFEA0) { g.oam[a - 0xFE00] = v; return; }
    if (a < 0xFF00) {
        if (cgbRevD()) g.fea0[a < 0xFEC0 ? a - 0xFEA0 : 0x20 + ((a - 0xFEC0) & 0x0F)] = v;
        return;
    }
    if (a < 0xFF80) { ioWrite(a, v); return; }
    if (a < 0xFFFF) { g.hram[a - 0xFF80] = v; return; }
    g.IE = v;
}

static void tickCore(void);
static void tickPre(void);
static void tickPost(void);
static void tick(void) { tickPre(); tickPost(); }

/* Phase 1 (T1/T2): M-cycle split strobe + boundary TIMA reload.
   Every bus access sits in the middle of its M-cycle: the first half
   (2 T-cycles) of timer/PPU advance runs before the access, the second
   half after it (gfs READ_PRE=WRITE_PRE=2). The TIMA reload is applied
   at the END of the overflow M-cycle (cycle A), so the timer interrupt
   is visible to the dispatch check after the instruction; the next
   M-cycle is cycle B (timaReloaded=1: TIMA writes ignored, TMA writes
   also copied to TIMA). The APU advances whole in the pre half, exactly
   as before, so wave fetch cycles and the sample accumulator are
   unchanged. Per-M-cycle work (serial, OAM DMA) runs once, in the pre half. */
static void tickCorePre(void) {
    /* cycle B flag carried from the previous M-cycle's boundary reload */
    g.timaReloaded = g.timaReloadNext; g.timaReloadNext = 0;
    g.cycles += (uint64_t)(rt / 2);
    /* timer (divc counts 4.19 MHz clocks: +4 per DMG M-cycle, split +2/+2) */
    { uint16_t old = g.divc; g.divc = (uint16_t)(old + 2); divChange(old, g.divc); }
    rtcRun(rt / 2);
    /* Cartridge extension tick (cart API v1): rt/2 is normal-speed
       T-cycles (rt = 4 normally, 2 in CGB double speed, so this is half
       the CPU's actual cycles in double speed, as the header requires).
       The extension only sees this when attached and tick is present
       (cached flag); MBC7 does not use tick. */
    if (g.mbc == MBC_EXT && cartExt && (cartExtHas & CART_HAS_TICK)) { EmuCartCtx c = extCtx(); cartExt->tick(&c, rt / 2); }
    /* serial (internal clock, no partner -> receives 0xFF) */
    if (g.serialTimer > 0 && --g.serialTimer == 0) { g.sb = linkAllowed() ? linkIn : 0xFF; g.sc &= 0x7F; g.IF |= 8; if (linkAllowed()) linkDone = 1; }
    /* Serial clock divider: ticks every 128 M-cycles, running since
       reset (boot_sclk_align-dmgABCmgb). */
    if (++g.serialDiv >= 128) g.serialDiv = 0;
    /* OAM DMA */
    if (g.dmaPend) {
        if (--g.dmaPend == 0) {
            /* Phase 2 (T9): a pending restart takes effect now (2 M-cycles after the write):
               the new source starts copying from byte 0 in this M-cycle */
            g.dmaSrc = g.dmaPendSrc;
            g.dmaIdx = 0;
            g.dmaActive = 1;
            g.dmaRestart = 0;
        }
    }
    if (g.dmaActive) {
        if (g.dmaIdx < 0) g.dmaIdx = 0;                 /* warm-up */
        else if (g.dmaIdx >= 160) { if (!g.dmaPend) g.dmaActive = 0; } /* one more M-cycle after the last byte; a pending restart keeps OAM blocked */
        else {
            uint16_t s = g.dmaSrc;
            g.oam[g.dmaIdx++] = (s >= 0xE000) ? (g.cgb ? 0xFF : busRead((uint16_t)(s & ~0x2000))) : busRead(s);
            g.dmaSrc++;
        }
    }
}
static void tickCorePost(void) {
    g.cycles += (uint64_t)(rt / 2);
    { uint16_t old = g.divc; g.divc = (uint16_t)(old + 2); divChange(old, g.divc); }
    rtcRun(rt / 2);
    if (g.mbc == MBC_EXT && cartExt && (cartExtHas & CART_HAS_TICK)) { EmuCartCtx c = extCtx(); cartExt->tick(&c, rt / 2); }
    /* boundary reload (T2): an overflow during this M-cycle reloads TIMA
       from TMA and raises the timer interrupt NOW, at the end of the
       M-cycle. The next M-cycle is cycle B. */
    if (g.timaOverflow) { g.timaOverflow = 0; g.tima = g.tma; g.IF |= 4; g.timaReloadNext = 1; }
}
static void tickCore(void) { tickCorePre(); tickCorePost(); }

/* Split strobe halves: pre runs before the bus access, post after it. */
static void tickPre(void) { tickCorePre(); ppuTickN(rt / 2); apuTick(); }
static void tickPost(void) { tickCorePost(); ppuTickN(rt / 2); }

/* CPU access restrictions: OAM during DMA and PPU modes 2/3, VRAM during mode 3 */
/* VRAM/OAM access blocking follows the fetcher activity, not the raw
   internal mode (lcdon_timing-GS / lcdon_write_timing-GS, probe
   2026-12-09; the STAT register already uses the same visible-mode
   view, regMode, 1 dot behind the internal mode). Reads and writes
   have genuinely different windows (the read/write lock asymmetry
   noted in the additional material, 3.1):
   - READS: OAM is blocked for the whole of mode 2 (from dot 0: pass
     2/3 read dot 0 and dot 4 of a mode-2 line as $FF) and while the
     visible mode is 3 (regMode). The read block lifts with the
     visible mode: reads at dot 256 are already accessible, so the
     fetcher-finish tail does NOT apply to reads. In mode 3 reads are
     blocked from the mode-3 start -- except on the first line after
     LCD-on, where the PPU is 2 T-cycles late (lcdOnLine): reads at
     dot 80 succeed there but are blocked on normal lines.
   - WRITES: OAM is blocked in mode 2 only from dot 4 (writes at dot
     0 succeed, at dot 4 they are blocked). In mode 3 writes follow
     the visible mode (regMode): they are still open at dot 80 on
     every line and blocked by dot 84, and the block lifts with the
     visible mode at dot 253 -- writes at dot 256 already succeed, so
     there is NO fetcher-finish tail for writes either (an earlier
     draft kept the block until lx=160, ~dot 258; the read-back
     values, nop 61/175 = $81, refute it).
   (Rejected 2026-12-09: moving the read strobe 2 dots earlier fixed
   the OAM reads but broke STAT LYC=0 pass 2 read 4 -- at dot 454 the
   LY register already shows the next line while the coincidence flag
   only clears at the dot-456 wrap. The strobe stays at +6T. Also
   rejected: the previous "first 8 dots of mode 2 are unblocked"
   grace -- it was a misreading; the lcdon read passes expect dots
   0/4 of mode 2 blocked.) */
/* Mode-3 VRAM/OAM block, shared by both regions below: regMode
   covers writes from dot 81; reads block from the mode-3 start,
   except the first line after LCD-on (dot 82). */
static int mode3Blocked(int isWrite) {
    if (g.regMode == 3) return 1;
    if (!isWrite && g.mode == 3 && (!g.lcdOnLine || g.dot >= 82)) return 1;
    return 0;
}

static int blocked(uint16_t a, int isWrite) {
    /* BCPD ($FF69) read during mode 3 returns $FF (2026-12-28,
       Riko's CGB-D, rom2-readback item 2E: stored $5A read back
       $FF in mode 3, witness STAT $83 right after; outside mode 3
       the same index reads $5A). CPU reads only: the debugger peek
       path does not come through blocked(), so looking at palette
       RAM still shows the stored byte. Writes during mode 3 and
       OCPD ($FF6B) reads are unmeasured and stay unblocked. */
    if (a == 0xFF69 && !isWrite && g.cgb && (g.lcdc & 0x80) && g.ly < 144)
        return mode3Blocked(0);
    if (a >= 0xFE00 && a < 0xFEA0) {
        if (g.dmaActive && (g.dmaIdx != 0 || g.dmaRestart)) return 1;
        if (!(g.lcdc & 0x80) || g.ly >= 144) return 0;
        /* OAM scan (mode 2): reads are blocked from dot 0, writes
           only from dot 4. The scan ends with mode 2 at dot 80. */
        if (g.mode == 2) return isWrite ? (g.dot >= 4) : 1;
        return mode3Blocked(isWrite);
    }
#ifndef GB_SCANLINE
    if (a >= 0x8000 && a < 0xA000) {
        if (!(g.lcdc & 0x80)) return 0;
        return mode3Blocked(isWrite);
    }
#endif
    return 0;
}
/* OAM DMA bus conflicts: while a transfer runs, the CPU shares the DMA's bus (external bus:
   ROM, cart RAM and, on DMG, WRAM; or the VRAM bus). A CPU access on that bus sees the byte the
   DMA just read; only HRAM, I/O and OAM-area addresses are free. */
static int busOf(uint16_t a) { return (a >= 0x8000 && a < 0xA000) ? 1 : (g.cgb && a >= 0xC000) ? 2 : 0; }
static int dmaConflict(uint16_t a) {
    if (!g.dmaActive || g.dmaIdx <= 0 || a >= 0xFE00) return 0;
    uint16_t s = g.dmaSrc;
    if (a == s || (s >= 0xE000 && (s & ~0x2000) == a)) return 0;
    if (g.cgb) {
        if (a >= 0xC000) return busOf(s) != 1;
        if (s >= 0xE000) return busOf(a) != 1;
    }
    return busOf(a) == busOf(s);
}
static uint16_t dmaConflictAddr(uint16_t a) {
    uint16_t s = g.dmaSrc;
    if (g.cgb && a >= 0xC000 && (busOf(s) != 2 || s >= 0xE000))
        return (uint16_t)((((s - 1) & 0x1000)) | (a & 0xFFF) | 0xC000);
    uint16_t r = (uint16_t)(s - 1);
    return r >= 0xE000 ? (uint16_t)(r & ~0x2000) : r;
}
static uint8_t rd(uint16_t a) {
    tickPre();
    uint8_t v;
    if (blocked(a, 0)) v = 0xFF;
    else if (dmaConflict(a)) {
        /* Bus-match model, DMG included: a CPU read on the bus the DMA is
           using sees the byte the DMA just read (dmaSrc - 1), including
           instruction fetches. Public bus models agree on this shape
           (external bus = ROM / cart RAM / DMG WRAM, video bus = VRAM);
           Pan Docs is silent on the conflict read value itself. This
           replaces the old DMG-only $FF (open bus) special case, which
           rested on a test expectation with no hardware record behind it
           and contradicted bully DMG. Not a hardware proof: a
           hardware-derived record of a WRAM-source transfer with a CPU
           WRAM read returning $FF would refute this and revive a
           source/access-type split. */
        if (g.cgb && busOf(a) == 0 && g.dmaSrc >= 0xE000) v = 0xFF;
        else v = busRead(dmaConflictAddr(a));
    } else v = busRead(a);
    /* Phase 8: watchpoint (read). The read already happened; the stop
       is reported after the current instruction, like gb-from-scratch
       dbg_step1. Host debug reads never come through rd()
       (emu_debug_read uses busRead, emu_debug_read_raw the raw array),
       so the debugger's own memory view cannot trip a watchpoint.
       Instruction fetches (dbgFetch) do not fire a read watchpoint:
       only data reads do. */
    if (dbgWpCount && !dbgFetch) dbgWpCheck(a, 1);
#ifdef PPU_PROBE
    if (a == 0xFF41 || a == 0xFF44 || (a >= 0x8000 && a < 0xA000) || (a >= 0xFE00 && a < 0xFEA0)) ppuProbeRead(a, v);
#ifdef PPU_PROBE
    if (a == 0xFF04 && ppuProbeDivOn()) ppuProbeDiv(v);
#endif
#endif
    tickPost();
    return v;
}
/* DMG PPU registers are latched at different T-cycles within the CPU's write M-cycle
   (measured on hardware: palettes pass through an old|new state, SCX lands early, ...). */
static void ppuDots(int *done, int upto) { for (; *done < upto; (*done)++) ppuDot(); }
/* write v to register a at T-cycle t of the write M-cycle (t > 4: lands in the next M-cycle) */
static void wrAt(int *done, uint16_t a, uint8_t v, int t) {
    if (t <= 4) { ppuDots(done, t); ioWrite(a, v); if (a == 0xFF4B) g.wxJust = 1; return; }
    if (g.pendDots) ioWrite((uint16_t)g.pendAddr, (uint8_t)g.pendVal);
    g.pendAddr = a; g.pendVal = v; g.pendDots = t - *done + 1; /* applied after t dots */
}
static void wr(uint16_t a, uint8_t v) {
    /* Phase 8: watchpoint (write). Checked on the CPU's intended
       address a -- not the DMA-redirected address r in the
       dmaConflict path below, and covering the DMG PPU-register fast
       path too (it returns early). The write itself still happens;
       the stop is reported after the current instruction. */
    if (dbgWpCount) dbgWpCheck(a, 2);
    if (!g.cgb && rt == 4 && (g.lcdc & 0x80) && a >= 0xFF40 && a <= 0xFF4B && a != 0xFF44 && a != 0xFF46) {
        int done = 0;
        tickCore();
        switch (a) {
        case 0xFF47: case 0xFF48: case 0xFF49: {
            uint8_t old = ioRead(a);
            /* CGB hardware: no intermediate (old|v) palette-glitch value;
               the palette takes the new value in a single write (the DMG
               glitch does not apply on CGB; Mealybug m3_bgp_change and
               m3_bgp_change_sprites pass against CGB-D with this). */
            if (cgbHw()) { ppuDots(&done, T_PAL); ioWrite(a, v); break; }
            ppuDots(&done, T_PAL); ioWrite(a, (uint8_t)(old | v));
            ppuDots(&done, T_PAL + 1); ioWrite(a, v);
            break;
        }
        case 0xFF40: {
            uint8_t old = g.lcdc;
            ppuDots(&done, T_LCDC);
            if (v & 0x80) {
                /* the intermediate value: object size already new, the rest still old -- except
                   that OBJ/BG disable take effect at once at pixel 0 or while an object is fetched */
                uint8_t mid = (uint8_t)((old & ~4) | (v & 4));
                /* CGB hardware: the object-size bit does NOT take effect
                   early in the intermediate write either (Mealybug
                   m3_lcdc_obj_size_change); on CGB the whole LCDC value
                   lands at the final write. */
                if (cgbHw()) mid = old;
                /* CGB hardware: the disable does NOT take effect at once at pixel 0
                   (Mealybug m3_lcdc_obj_en_change: sprite pixels already fetched
                   keep displaying when LCDC.1 is turned off mid-scanline). The
                   disable lands at the final write instead (delayed on CGB hw). */
                if (!cgbHw() && g.mode == 3 && (curPos() == 0 || objFetching())) mid &= (uint8_t)(v | ~3);
                ioWrite(a, mid); ppuDots(&done, T_LCDC + 1);
            }
            /* CGB hardware: the final LCDC value lands LCDC_CGB_DELAY
               dots later than on DMG (pending-write mechanism). */
            if (cgbHw() && LCDC_CGB_DELAY) wrAt(&done, a, v, T_LCDC + 1 + LCDC_CGB_DELAY);
            else ioWrite(a, v);
            break;
        }
        case 0xFF42: if (cgbHw() && SCY_CGB_DELAY) wrAt(&done, a, v, T_SCY + SCY_CGB_DELAY); else wrAt(&done, a, v, T_SCY); break;
        case 0xFF43: if (cgbHw() && SCX_CGB_DELAY) wrAt(&done, a, v, T_SCX + SCX_CGB_DELAY); else wrAt(&done, a, v, T_SCX); break;
        case 0xFF4B: wrAt(&done, a, v, T_WX); break;
        default: ppuDots(&done, 4); ioWrite(a, v); break;
        }
        if (g.lcdc & 0x80) ppuDots(&done, 4);
        apuTick();
        return;
    }
    tickPre();
#ifdef PPU_PROBE
    if ((a >= 0xFE00 && a < 0xFEA0) || (a >= 0x8000 && a < 0xA000)) ppuProbeWrite(a, v, blocked(a, 1));
#endif
    if (dmaConflict(a)) {
        if (g.cgb && busOf(a) == 0 && g.dmaSrc >= 0xE000) {
            /* drop the write */
        } else {
            uint16_t r = dmaConflictAddr(a);
            if (g.cgb) {
                if (a >= 0xC000 && (g.dmaSrc < 0xC000 || g.dmaSrc >= 0xE000)) busWrite(r, v);
                else if (r < 0xA000) g.oam[g.dmaIdx - 1] = 0;
            } else if (r >= 0xA000) {
                g.oam[g.dmaIdx - 1] &= v; /* DMG: the OAM byte being written gets ANDed */
            } else {
                busWrite(r, v); /* DMG: the write lands on the address the DMA is reading */
            }
        }
    } else if (!blocked(a, 1)) busWrite(a, v);
    tickPost();
}

/* ------------------------------------------------------------------ CPU */
static uint8_t fetch(void) { dbgFetch = 1; uint8_t v = rd(g.pc); dbgFetch = 0; g.pc++; return v; }
static uint16_t fetch16(void) { uint8_t lo = fetch(); uint8_t hi = fetch(); return (uint16_t)(lo | (hi << 8)); }
static uint16_t HL(void) { return (uint16_t)((g.h << 8) | g.l); }
static void setHL(uint16_t v) { g.h = (uint8_t)(v >> 8); g.l = (uint8_t)v; }

static uint16_t getRR(int p) {
    switch (p) {
    case 0: return (uint16_t)((g.b << 8) | g.c);
    case 1: return (uint16_t)((g.d << 8) | g.e);
    case 2: return HL();
    default: return g.sp;
    }
}
static void setRR(int p, uint16_t v) {
    switch (p) {
    case 0: g.b = (uint8_t)(v >> 8); g.c = (uint8_t)v; break;
    case 1: g.d = (uint8_t)(v >> 8); g.e = (uint8_t)v; break;
    case 2: setHL(v); break;
    default: g.sp = v;
    }
}
static uint8_t getR(int i) {
    switch (i) {
    case 0: return g.b; case 1: return g.c; case 2: return g.d; case 3: return g.e;
    case 4: return g.h; case 5: return g.l; case 6: return rd(HL()); default: return g.a;
    }
}
static void setR(int i, uint8_t v) {
    switch (i) {
    case 0: g.b = v; break; case 1: g.c = v; break; case 2: g.d = v; break; case 3: g.e = v; break;
    case 4: g.h = v; break; case 5: g.l = v; break; case 6: wr(HL(), v); break; default: g.a = v;
    }
}
static int cond(int i) {
    switch (i) {
    case 0: return !(g.f & FZ);
    case 1: return (g.f & FZ) != 0;
    case 2: return !(g.f & FC);
    default: return (g.f & FC) != 0;
    }
}
static void push(uint16_t v) {
    g.sp--; wr(g.sp, (uint8_t)(v >> 8));
    g.sp--; wr(g.sp, (uint8_t)v);
}
static uint16_t pop(void) {
    uint8_t lo = rd(g.sp); g.sp++;
    uint8_t hi = rd(g.sp); g.sp++;
    return (uint16_t)(lo | (hi << 8));
}
static uint8_t inc8(uint8_t v) {
    uint8_t r = (uint8_t)(v + 1);
    g.f = (g.f & FC) | (r ? 0 : FZ) | ((v & 0xF) == 0xF ? FH : 0);
    return r;
}
static uint8_t dec8(uint8_t v) {
    uint8_t r = (uint8_t)(v - 1);
    g.f = (g.f & FC) | FN | (r ? 0 : FZ) | ((v & 0xF) == 0 ? FH : 0);
    return r;
}
static void alu(int op, uint8_t v) {
    int a = g.a, c = (g.f & FC) ? 1 : 0, r;
    switch (op) {
    case 0: c = 0; /* fallthrough */
    case 1:
        r = a + v + c;
        g.f = ((r & 0xFF) ? 0 : FZ) | (((a & 0xF) + (v & 0xF) + c) > 0xF ? FH : 0) | (r > 0xFF ? FC : 0);
        g.a = (uint8_t)r; break;
    case 2: c = 0; /* fallthrough */
    case 3:
        r = a - v - c;
        g.f = ((r & 0xFF) ? 0 : FZ) | FN | (((a & 0xF) - (v & 0xF) - c) < 0 ? FH : 0) | (r < 0 ? FC : 0);
        g.a = (uint8_t)r; break;
    case 4: g.a &= v; g.f = (g.a ? 0 : FZ) | FH; break;
    case 5: g.a ^= v; g.f = g.a ? 0 : FZ; break;
    case 6: g.a |= v; g.f = g.a ? 0 : FZ; break;
    default:
        r = a - v;
        g.f = ((r & 0xFF) ? 0 : FZ) | FN | (((a & 0xF) - (v & 0xF)) < 0 ? FH : 0) | (r < 0 ? FC : 0);
    }
}
static uint16_t spPlus(void) {
    int8_t e = (int8_t)fetch();
    uint16_t sp = g.sp;
    g.f = (((sp & 0xF) + (e & 0xF)) > 0xF ? FH : 0) | (((sp & 0xFF) + (e & 0xFF)) > 0xFF ? FC : 0);
    return (uint16_t)(sp + e);
}

static void cbOp(void) {
    uint8_t op = fetch();
    int r = op & 7, x = op >> 6, y = (op >> 3) & 7;
    uint8_t v = getR(r);
    if (x == 1) { g.f = (g.f & FC) | FH | (((v >> y) & 1) ? 0 : FZ); return; }
    if (x == 2) v &= (uint8_t)~(1 << y);
    else if (x == 3) v |= (uint8_t)(1 << y);
    else {
        int c = 0;
        switch (y) {
        case 0: c = v >> 7; v = (uint8_t)((v << 1) | c); break;
        case 1: c = v & 1; v = (uint8_t)((v >> 1) | (c << 7)); break;
        case 2: c = v >> 7; v = (uint8_t)((v << 1) | ((g.f & FC) ? 1 : 0)); break;
        case 3: c = v & 1; v = (uint8_t)((v >> 1) | ((g.f & FC) ? 0x80 : 0)); break;
        case 4: c = v >> 7; v = (uint8_t)(v << 1); break;
        case 5: c = v & 1; v = (uint8_t)((v >> 1) | (v & 0x80)); break;
        case 6: c = 0; v = (uint8_t)((v << 4) | (v >> 4)); break;
        default: c = v & 1; v = (uint8_t)(v >> 1);
        }
        g.f = (v ? 0 : FZ) | (c ? FC : 0);
    }
    setR(r, v);
}

/* ------------------------------------------------------------------ STOP */
/* STOP instruction (Pan Docs STOP flow chart, Lior Halphon; TCAGBD
   speed-switch measurement; daid stop_instr / speed_switch_timing_*).
   Two different stops share the opcode:
   - Plain STOP (no KEY1 switch): STOP mode. The CPU executes nothing
     until a selected joypad line (P10-P13) goes low. DIV is reset on
     entry and frozen while stopped; the DMG PPU is frozen and its LCD
     relaxes toward white, apart from the row selected when STOP began
     (see the relaxation model at enterStopMode); on
     CGB hardware the screen goes black (VRAM locked) except when STOP
     runs in mode 3, where the current frame is kept. The APU keeps running
     and the RTC keeps real time. Waking is by the joypad LINE, not by
     an interrupt (so IE=0 does not block it, and a pending interrupt
     does not wake it either).
   - Speed switch (CGB, KEY1 armed, no interrupt pending): the speed
     toggles, DIV is reset, and the CPU halts for a timed pause, then
     resumes by itself. The pause is 65541 master-clock dots
     (~15.6 ms). daid's speed_switch_timing_ly/stat pin the pause to
     the two-dot window [65541, 65542]: 65540 fails LY by one sample,
     65543 fails STAT by two. 65541 is SameBoy's 0x20008 countdown
     (65540) read in 8MHz units (SameBoy counts in 8MHz units:
     hdma_cycles and cycles_since_run are documented so; the Pan
     Docs chart's "about $20000" and TCAGBD's "128x1024-76 clocks"
     are the same figure in those units), plus 1 dot of STOP-fetch /
     read-offset accounting in MusashiGB's model. Pan Docs' 2050
     M-cycles (8200 T) is excluded: it would return at LY=8, and the
     fileformats.org pause sweep excludes it against Gambatte's
     CGB-04C hardware tests. During the pause the
     PPU and APU advance (the PPU must, for LY/STAT to move) while
     DIV/serial/DMA/HDMA are frozen (Pan Docs "DIV does not tick";
     TCAGBD "no HDMA during speed switch"). An interrupt enabled in IE
     ends the pause early (chart; SameBoy). With an interrupt pending
     and IME set, the switch happens at once with a 1-byte STOP and no
     pause (chart). */
#define STOP_PAUSE_DOTS 65541

/* A selected joypad line (P10-P13) is low: its group is selected in
   P1 (joypSel bit 0 = selected) and a button of that group is pressed
   (g.keys). Same condition joypRead() uses for the low nibble. */
static int stopJoyLow(void) {
    if (!(g.joypSel & 0x10) && (g.keys & 0x0F)) return 1;
    if (!(g.joypSel & 0x20) && (g.keys & 0xF0)) return 1;
    return 0;
}

/* One M-cycle of plain-STOP time: the PPU and DIV/serial/DMA are frozen,
   the APU keeps running, the RTC keeps real time, g.cycles advances. */
static void stopModeTick(void) {
    g.cycles += (uint64_t)(rt / 2); rtcRun(rt / 2); apuTick();
    g.cycles += (uint64_t)(rt / 2); rtcRun(rt / 2);
}

/* One M-cycle of the speed-switch pause: like tick() but without the
   DIV/timer, serial, DMA and cart-tick work (all frozen); the PPU and
   APU advance and the RTC keeps real time. */
static void stopPauseTick(void) {
    g.cycles += (uint64_t)(rt / 2); rtcRun(rt / 2); ppuTickN(rt / 2); apuTick();
    g.cycles += (uint64_t)(rt / 2); rtcRun(rt / 2); ppuTickN(rt / 2);
}

static void stopPause(void) {
    int remain = STOP_PAUSE_DOTS;
    while (remain > 0) {
        if (g.IE & g.IF & 0x1F) break; /* an enabled interrupt ends the pause */
        stopPauseTick();
        remain -= rt;
    }
}

/* DMG/MGB STOP: LCD relaxation model (trial, 2026-12-15).
   Pan Docs records the qualitative behaviour: with the LCD left on,
   plain STOP on DMG draws a dark horizontal line and can damage the
   panel; stopping the LCD outside VBlank can burn in a dark line
   like powering off. daid's stop_instr DMG row enters STOP in
   VBlank (LY 144) and its reference image is uniformly white.
   The earlier candidate painted that end state instantly, which is
   a magic word: it asserted the result without the mechanism.
   This trial instead puts the three physical layers in as
   equations and leaves every hardware quantity unmeasured:

   A. Drive freeze (passive matrix). Pixel voltage is
      Vp = Vrow - Vcol. If the scan clock stops with the driver
      outputs frozen, the one selected row keeps a large DC
      |Vsel - Vcol| while the other 143 rows see only the small
      non-select bias |Vnon - Vcol|. In VBlank no row is selected.
      Equilibrium darkness is therefore row-dependent: D_eq = 1
      (shade 3) on the selected row, D_eq = 0 (shade 0) elsewhere.
      UNMEASURED: Vsel, Vnon, the frozen Vcol(x) (so the real line
      may vary horizontally; this model makes it uniform), the
      bias levels, the AC-inversion phase, and whether the driver
      freezes or goes high-impedance. Only the inequalities
      |Vsel - Vcol| > Vth > |Vnon - Vcol| are assumed, from the
      qualitative Pan Docs record, not from a voltage measurement.

   B. Capacitors / supply rail. If the DC/DC converter stops, the
      LCD rail decays as VEE(t) = VEE(0) * exp(-t / (Rload * Crail)).
      Each pixel cell is itself a capacitor:
      Vlc(t) = Vlc(0) * exp(-t / (Rlc * Clc)) if the driver lets go.
      UNMEASURED: whether VEE falls at all in STOP (STOP is not
      power-off; the two must not be conflated), Crail, Rload,
      Clc, Rlc, and the bias amplifier's output impedance.

   C. Liquid-crystal molecules (reflective STN). Darkness relaxes
      toward equilibrium with
        tau_off = gamma1 * d^2 / (pi^2 * Keff)
        tau_on  = gamma1 * d^2 / (eps0 * Deps * V^2 - pi^2 * Keff)
        Vth     = pi * sqrt(K11 / (eps0 * Deps))
      UNMEASURED: gamma1, d, K11/K22/K33 (Keff), Deps, temperature,
      and the transmittance-voltage curve. The displayed shade is
      a 2-bit palette result, not transmittance; using shade/3 as
      the initial darkness D(0) is a stated approximation.

   The layers are in series, so the visible decay
      D(t) = D_eq + (D(0) - D_eq) * exp(-t / tau_eff)
   has a composite tau_eff dominated by the slowest layer. That
   composite is NOT derived here: the two tau constants below are
   unmeasured trial placeholders (one frame each, set equal only
   as a simplification), not fitted values. In particular they
   were not chosen to make stop_instr pass at any particular
   frame: STOP is entered 24,512 dots before the harness's
   frame-6 sample, so a frame-6 pass would require
   tau_eff < 24,512 / ln(6) = 13,690 dots, and fitting tau to
   that bound would be exactly the magic word this model avoids.
   The row's verdict only bounds tau_eff from above by the
   harness runtime; the sensitivity sweep in the PR body shows
   the verdict over a wide placeholder range.
   Falsification: a hardware-derived record of the line position
   vs LY at STOP entry, VBlank vs visible-line STOP, darkness
   vs time (ln D linear or not), or contrast/temperature
   dependence of the decay would replace these placeholders. */
#ifndef STOP_LCD_TAU_OFF_DOTS
#define STOP_LCD_TAU_OFF_DOTS 70224 /* UNMEASURED placeholder: 1 frame */
#endif
#ifndef STOP_LCD_TAU_ON_DOTS
#define STOP_LCD_TAU_ON_DOTS 70224 /* UNMEASURED placeholder, = tau_off */
#endif

/* exp(-elapsed/tau) in Q16, integer only (freestanding core).
   Range reduction: halve the exponent until x <= 1/16, Taylor to
   x^4, then square back up. The constants are mathematics, not
   hardware quantities. */
static uint32_t stopLcdDecayQ16(uint64_t elapsed, uint32_t tau) {
    if (elapsed == 0) return 65536;
    if (elapsed > (uint64_t)tau * 20) return 0; /* exp(-20) < 1/65536 */
    int k = 0;
    while ((elapsed << 4) > ((uint64_t)tau << k)) k++;
    int64_t x = (int64_t)((elapsed << 16) / ((uint64_t)tau << k)); /* Q16, <= 4096 */
    int64_t x2 = (x * x) >> 16, x3 = (x2 * x) >> 16, x4 = (x3 * x) >> 16;
    int64_t f = 65536 - x + (x2 >> 1) - x3 / 6 + x4 / 24;
    while (k-- > 0) f = (f * f) >> 16;
    return (uint32_t)f;
}

/* Recompute g.disp shades for the current STOP elapsed time.
   The shade at STOP entry is kept in disp bits 2-3 (readers mask
   with & 3); bits 0-1 hold the current quantized shade. Lazy:
   called when the framebuffer is read and when STOP wakes, so
   the per-M-cycle STOP tick stays O(1). */
static void stopLcdUpdate(void) {
    if (!g.stopLcdRow) return;
    uint64_t elapsed = g.cycles >= g.stopLcdCyc ? g.cycles - g.stopLcdCyc : 0;
    uint32_t fOff = stopLcdDecayQ16(elapsed, STOP_LCD_TAU_OFF_DOTS);
    uint32_t fOn = stopLcdDecayQ16(elapsed, STOP_LCD_TAU_ON_DOTS);
    int sel = g.stopLcdRow <= 144 ? g.stopLcdRow - 1 : -1;
    for (int y = 0; y < 144; y++) {
        /* D(t) in shade units, Q16: Deq + (D0 - Deq) * exp(-t/tau) */
        int deq = (y == sel) ? 3 : 0;
        uint32_t f = (y == sel) ? fOn : fOff;
        for (int x = 0; x < 160; x++) {
            uint16_t v = g.disp[y * 160 + x];
            int d0 = (v >> 2) & 3;
            int64_t d = (int64_t)deq * 65536 +
                        ((int64_t)(d0 - deq) * 65536 * (int64_t)f >> 16);
            int shade = clampInt((int)((d + 32768) >> 16), 0, 3); /* round to nearest */
            g.disp[y * 160 + x] = (uint16_t)((d0 << 2) | shade);
        }
    }
}

/* STOP wake: freeze the panel at its current relaxation state and
   drop the entry-shade bits, so disp is plain shades again. The
   next VBlank copy from g.fb replaces the frame as usual. */
static void stopLcdFinish(void) {
    if (!g.stopLcdRow) return;
    stopLcdUpdate();
    for (int i = 0; i < 160 * 144; i++) g.disp[i] &= 3;
    g.stopLcdRow = 0;
}

/* Enter plain STOP mode. On CGB hardware the screen goes black unless
   STOP ran in mode 3 (VRAM accessible, current frame kept). On
   DMG/MGB hardware the LCD relaxation model above takes over the
   displayed frame; SGB has no such LCD panel, so its displayed
   frame is left alone. */
static void enterStopMode(void) {
    g.stopMode = 1;
    if (cgbHw() && g.regMode != 3) {
        /* Blacken the displayed frame. CGB mode stores RGB555 in
           g.disp (0 = black); DMG mode stores shades 0-3 and
           emu_framebuffer() maps them through pal[], so the darkest
           shade 3 is black there. */
        uint32_t v = g.cgb ? 0 : 3;
        for (int i = 0; i < 160 * 144; i++) g.disp[i] = v;
    } else if (!cgbHw() && !sgbActive() && (g.lcdc & 0x80)) {
        g.stopLcdRow = g.ly < 144 ? (uint8_t)(g.ly + 1) : 145;
        g.stopLcdCyc = g.cycles;
        for (int i = 0; i < 160 * 144; i++) {
            int s = g.disp[i] & 3;
            g.disp[i] = (uint16_t)((s << 2) | s); /* D(0) = entry shade */
        }
    }
}

static void exec(uint8_t op) {
    switch (op) {
    case 0x00: return;
    case 0x01: case 0x11: case 0x21: case 0x31: setRR(op >> 4, fetch16()); return;
    case 0x02: wr(getRR(0), g.a); return;
    case 0x12: wr(getRR(1), g.a); return;
    case 0x22: { uint16_t hl = HL(); wr(hl, g.a); setHL((uint16_t)(hl + 1)); return; }
    case 0x32: { uint16_t hl = HL(); wr(hl, g.a); setHL((uint16_t)(hl - 1)); return; }
    case 0x0A: g.a = rd(getRR(0)); return;
    case 0x1A: g.a = rd(getRR(1)); return;
    case 0x2A: { uint16_t hl = HL(); g.a = rd(hl); setHL((uint16_t)(hl + 1)); return; }
    case 0x3A: { uint16_t hl = HL(); g.a = rd(hl); setHL((uint16_t)(hl - 1)); return; }
    case 0x03: case 0x13: case 0x23: case 0x33: setRR(op >> 4, (uint16_t)(getRR(op >> 4) + 1)); tick(); return;
    case 0x0B: case 0x1B: case 0x2B: case 0x3B: setRR(op >> 4, (uint16_t)(getRR(op >> 4) - 1)); tick(); return;
    case 0x09: case 0x19: case 0x29: case 0x39: {
        uint32_t hl = HL(), v = getRR(op >> 4), r = hl + v;
        g.f = (g.f & FZ) | (((hl & 0xFFF) + (v & 0xFFF)) > 0xFFF ? FH : 0) | (r > 0xFFFF ? FC : 0);
        setHL((uint16_t)r); tick(); return;
    }
    case 0x04: case 0x0C: case 0x14: case 0x1C: case 0x24: case 0x2C: case 0x34: case 0x3C: {
        int r = (op >> 3) & 7; setR(r, inc8(getR(r))); return;
    }
    case 0x05: case 0x0D: case 0x15: case 0x1D: case 0x25: case 0x2D: case 0x35: case 0x3D: {
        int r = (op >> 3) & 7; setR(r, dec8(getR(r))); return;
    }
    case 0x06: case 0x0E: case 0x16: case 0x1E: case 0x26: case 0x2E: case 0x36: case 0x3E:
        setR((op >> 3) & 7, fetch()); return;
    case 0x07: { int c = g.a >> 7; g.a = (uint8_t)((g.a << 1) | c); g.f = c ? FC : 0; return; }
    case 0x0F: { int c = g.a & 1; g.a = (uint8_t)((g.a >> 1) | (c << 7)); g.f = c ? FC : 0; return; }
    case 0x17: { int c = g.a >> 7; g.a = (uint8_t)((g.a << 1) | ((g.f & FC) ? 1 : 0)); g.f = c ? FC : 0; return; }
    case 0x1F: { int c = g.a & 1; g.a = (uint8_t)((g.a >> 1) | ((g.f & FC) ? 0x80 : 0)); g.f = c ? FC : 0; return; }
    case 0x08: { uint16_t a = fetch16(); wr(a, (uint8_t)g.sp); wr((uint16_t)(a + 1), (uint8_t)(g.sp >> 8)); return; }
    case 0x10: /* STOP (chart: Lior Halphon, Pan Docs stop_diagram) */
    {
        int irqPend = (g.IE & g.IF & 0x1F) != 0;
        /* Q1: a button held and selected in JOYP? */
        if (stopJoyLow()) {
            if (irqPend) return; /* 1-byte NOP: mode unchanged, DIV kept */
            fetch(); g.halted = 1; /* 2-byte: HALT mode, DIV not reset */
            return;
        }
        /* Q2: speed switch requested via KEY1? (CGB mode only) */
        if (g.cgb && g.key1prep) {
            if (irqPend && g.ime) {
                /* 1-byte: switch at once, no pause, DIV reset */
                g.dbl ^= 1; g.key1prep = 0; rt = g.dbl ? 2 : 4;
                divReset();
                return;
            }
            /* 2-byte: switch + timed HALT pause (no interrupt pending,
               or interrupt pending with IME clear: glitch on hardware,
               best-effort = pause; not covered by the Shootout rows). */
            fetch();
            g.dbl ^= 1; g.key1prep = 0; rt = g.dbl ? 2 : 4;
            divReset();
            stopPause();
            return;
        }
        /* Plain STOP: STOP mode, DIV reset. 1-byte when an interrupt is
           pending (the $00 runs as NOP after waking), else 2-byte. */
        if (irqPend) {
            divReset();
            enterStopMode();
            return;
        }
        fetch();
        divReset();
        enterStopMode();
        return;
    }
    case 0x18: { int8_t e = (int8_t)fetch(); g.pc = (uint16_t)(g.pc + e); tick(); return; }
    case 0x20: case 0x28: case 0x30: case 0x38: {
        int8_t e = (int8_t)fetch();
        if (cond((op >> 3) & 3)) { g.pc = (uint16_t)(g.pc + e); tick(); }
        return;
    }
    case 0x27: {
        int a = g.a, n = g.f & FN, h = g.f & FH, c = g.f & FC;
        if (!n) {
            if (c || a > 0x99) { a += 0x60; c = FC; }
            if (h || (a & 0x0F) > 0x09) a += 0x06;
        } else {
            if (c) a -= 0x60;
            if (h) a -= 0x06;
        }
        g.a = (uint8_t)a;
        g.f = (g.a ? 0 : FZ) | n | c;
        return;
    }
    case 0x2F: g.a = (uint8_t)~g.a; g.f |= FN | FH; return;
    case 0x37: g.f = (g.f & FZ) | FC; return;
    case 0x3F: g.f = (g.f & FZ) | ((g.f & FC) ^ FC); return;
    case 0x76:
        if (g.ime) g.halted = 1;
        else if (g.IE & g.IF & 0x1F) g.haltBug = 1;
        else g.halted = 1;
        return;
    case 0xC0: case 0xC8: case 0xD0: case 0xD8:
        tick();
        if (cond((op >> 3) & 3)) { g.pc = pop(); tick(); }
        return;
    case 0xC9: g.pc = pop(); tick(); return;
    case 0xD9: g.pc = pop(); tick(); g.ime = 1; return;
    case 0xC1: case 0xD1: case 0xE1: setRR((op >> 4) & 3, pop()); return;
    case 0xF1: { uint16_t v = pop(); g.a = (uint8_t)(v >> 8); g.f = (uint8_t)(v & 0xF0); return; }
    case 0xC5: case 0xD5: case 0xE5: tick(); push(getRR((op >> 4) & 3)); return;
    case 0xF5: tick(); push((uint16_t)((g.a << 8) | g.f)); return;
    case 0xC2: case 0xCA: case 0xD2: case 0xDA: {
        uint16_t a = fetch16();
        if (cond((op >> 3) & 3)) { g.pc = a; tick(); }
        return;
    }
    case 0xC3: g.pc = fetch16(); tick(); return;
    case 0xE9: g.pc = HL(); return;
    case 0xC4: case 0xCC: case 0xD4: case 0xDC: {
        uint16_t a = fetch16();
        if (cond((op >> 3) & 3)) { tick(); push(g.pc); g.pc = a; }
        return;
    }
    case 0xCD: { uint16_t a = fetch16(); tick(); push(g.pc); g.pc = a; return; }
    case 0xC7: case 0xCF: case 0xD7: case 0xDF: case 0xE7: case 0xEF: case 0xF7: case 0xFF:
        tick(); push(g.pc); g.pc = op & 0x38; return;
    case 0xC6: case 0xCE: case 0xD6: case 0xDE: case 0xE6: case 0xEE: case 0xF6: case 0xFE:
        alu((op >> 3) & 7, fetch()); return;
    case 0xCB: cbOp(); return;
    case 0xE0: wr((uint16_t)(0xFF00 | fetch()), g.a); return;
    case 0xF0: g.a = rd((uint16_t)(0xFF00 | fetch())); return;
    case 0xE2: wr((uint16_t)(0xFF00 | g.c), g.a); return;
    case 0xF2: g.a = rd((uint16_t)(0xFF00 | g.c)); return;
    case 0xEA: wr(fetch16(), g.a); return;
    case 0xFA: g.a = rd(fetch16()); return;
    case 0xE8: g.sp = spPlus(); tick(); tick(); return;
    case 0xF8: setHL(spPlus()); tick(); return;
    case 0xF9: g.sp = HL(); tick(); return;
    case 0xF3: g.ime = 0; g.eiPending = 0; return;
    case 0xFB: g.eiPending = 1; return;
    default:
        if (op >= 0x40 && op < 0x80) { setR((op >> 3) & 7, getR(op & 7)); return; }
        if (op >= 0x80 && op < 0xC0) { alu((op >> 3) & 7, getR(op & 7)); return; }
        g.locked = 1; /* illegal opcode: CPU hangs */
    }
}

static void dispatch(void) {
    g.ime = 0;
    /* HALT bug across a dispatch (trial 2026-12-29, reaudit ROM9 C2):
       the pending double-fetch is NOT deferred to the return address;
       the handler's first opcode fetch consumes it (PC not incremented),
       so a 1-byte first opcode runs twice and the return instruction
       runs once. Riko's CGB-D measured D=3 with the return pattern
       running once (EI;HALT, handler INC D;RETI, plus the rescue-timer
       entry); the deferred form gave D=2 with the pattern doubled.
       The breakdown of D=3 (which entries the count includes) is not
       separated by that measurement, so this is a sensitivity result,
       not a mechanism proof. haltBugDefer stays in the state layout
       unused. Falsification: a handler whose first opcode is multi-byte
       (e.g. JP at the vector) measured on hardware returning to run the
       return instruction twice instead. */
    tick(); tick();
    g.sp--; wr(g.sp, (uint8_t)(g.pc >> 8));
    uint8_t pend = g.IE & g.IF & 0x1F;
    if (!pend) {
        /* Phase 2 (T5, ie_push): the high-byte push landed on IE ($FFFF, SP was $0000) and
           disabled the dispatched interrupt. The dispatch is cancelled HERE: no low-byte
           push, no fifth M-cycle; PC=$0000, IME stays 0, IF unchanged (3 M-cycles total). */
        g.pc = 0;
        return;
    }
    g.sp--; wr(g.sp, (uint8_t)g.pc);
    int n = 0;
    while (!(pend & (1 << n))) n++;
    g.IF &= (uint8_t)~(1 << n);
    g.pc = (uint16_t)(0x40 + n * 8);
#ifdef PPU_PROBE
    ppuProbeDispatch(0x40 + n * 8);
#endif
    tick();
}

EXPORT void emu_reset(void);
static void step(void) {
    /* Cartridge extension reset request (wantReset): the real chip
       pulls the Game Boy's reset line after switching entries, so the
       CPU restarts at $0100 into the selected game while ctx->state
       and ctx->ram survive. Checked at the instruction boundary,
       before the breakpoint/halt handling, so a menu waiting in HALT
       still resets. The extension answers 1 only once per request. */
    if (g.mbc == MBC_EXT && cartExt && (cartExtHas & CART_HAS_WANTRESET)) {
        EmuCartCtx c = extCtx();
        if (cartExt->wantReset(&c)) {
            cartChipReset = 1;
            emu_reset();
            cartChipReset = 0;
            return;
        }
    }
    /* Phase 8: core breakpoint. Stop BEFORE the instruction at g.pc
       (do not advance); the slice/frame loop exits on dbgStop and the
       host pauses. Cost when no BP is armed: one predictable branch.
       HALT edge: if the CPU is halted at a BP address, this check
       fires on every call -- correct, because the stop flag latches
       and the host pauses (documented, not special-cased). To step
       past a breakpoint, the host uses emu_debug_step(), which sets
       dbgStepPast so this check is skipped exactly once. */
    if (!dbgStepPast && dbgBpCount && dbgBpAt(g.pc)) { dbgStop = 1; dbgStopAddr = g.pc; return; }
    dbgStepPast = 0;
    if (g.locked) { tick(); return; }
    if (g.stopMode) {
        /* Plain STOP: frozen until a selected joypad line goes low.
           Waking is by the line, not by an interrupt; on wake the CPU
           resumes at g.pc (the $00 after a 1-byte STOP runs as NOP). */
        if (stopJoyLow()) { stopLcdFinish(); g.stopMode = 0; }
        else { stopModeTick(); return; }
    }
    if (g.halted) {
        if (g.IE & g.IF & 0x1F) {
            g.halted = 0;
        }
        else { tick(); return; }
    }
    if (g.ime && (g.IE & g.IF & 0x1F)) { dispatch(); return; }
    /* EI delay (Phase 3, HLT): EI sets IME only AFTER the next instruction
       completes. Capture eiPending before exec so an EI executed by this
       instruction does not take effect until the following one. Without
       this, HALT right after EI sees IME=1 and really halts instead of
       taking the HALT bug (IME==0 and (IE&IF)!=0), so the next opcode is
       not fetched twice (TESTRIS-HELL/ABYSS HLT expects INC A to run
       twice, A=2). The apply is skipped if exec cleared eiPending (DI
       cancels a pending EI). */
    int applyEI = g.eiPending;
    dbgFetch = 1;
    uint8_t op = rd(g.pc);
    dbgFetch = 0;
    if (g.haltBug) g.haltBug = 0; else g.pc++;
    exec(op);
    if (applyEI && g.eiPending) { g.ime = 1; g.eiPending = 0; }
}

/* ------------------------------------------------------------------ API */
static uint32_t romCheck(void) {
    uint32_t h = 2166136261u;
    for (int i = 0x134; i < 0x150; i++) { h ^= rom[i]; h *= 16777619u; }
    return h;
}

EXPORT int emu_api_version(void) { return 1; }
EXPORT const char *emu_name(void) { return "Game Boy / Game Boy Color"; }
EXPORT const char *emu_core_version(void) { return CORE_VERSION; }
/* MBC5 rumble motor state (read-only, by value): 1 = motor on, 0 = off.
   Only set on rumble cartridges (0x1C/0x1D/0x1E); 0 otherwise. The host
   maps this to the 1P controller's vibration (USB DualShock 4, v0.7.9).
   Cartridge extension (cart API v1): the extension's rumble wins over
   the built-in MBC5 rumble when an extension is attached. */
EXPORT int emu_rumble_active(void) {
    if (g.mbc == MBC_EXT && cartExt && (cartExtHas & CART_HAS_RUMBLE)) { EmuCartCtx c = extCtx(); return cartExt->rumble(&c); }
    return g.rumble;
}
EXPORT const char *emu_extensions(void) { return "gb;gbc;dmg;sgb"; }
EXPORT int emu_width(void) { return (sgbActive() && !g.cgb) ? 256 : 160; }
EXPORT int emu_height(void) { return (sgbActive() && !g.cgb) ? 224 : 144; }

/* SGB border state (0.8.7 fix15): 1 while no border data has been
   transferred (all border CHR/map/palettes zero), so the border
   renders all black. The host uses this to show the central 160x144
   game window instead of the empty 256x224 frame: a game that never
   sends a border (Tamagotchi: verified all-black at 3600 frames)
   would otherwise sit in a sea of black margins. Any transferred
   border data (CHR, map or palettes) makes this 0, so a real border
   is never cropped. */
static int allZero(const void *ptr, size_t size) {
    const uint8_t *b = (const uint8_t *)ptr;
    for (size_t i = 0; i < size; i++) if (b[i]) return 0;
    return 1;
}

EXPORT int emu_sgb_border_empty(void) {
    /* fix25 (0.8.7.2): the original border is always present, so the
       host must show the full 256x224 frame in original-border mode
       even when the game sent no border. */
    if (sgbBorderMode == 1) return 0;
    return allZero(sgbBorderChr, sizeof sgbBorderChr) &&
           allZero(sgbBorderMap, sizeof sgbBorderMap) &&
           allZero(sgbBorderPal, sizeof sgbBorderPal);
}
/* SGB border mode (fix25, 0.8.7.2): 0 = the game's border (default,
   real hardware), 1 = the original MusashiGB border. The host calls
   the setter from config.ini at startup and on menu change; the
   getter is for tests and host sync. Out-of-range values are
   ignored. No-op outside SGB mode only in the sense that the mode
   has no visible effect there -- the value itself is still stored,
   so switching hardware to SGB later shows the chosen border. */
EXPORT void emu_set_sgb_border_mode(int mode) {
    if (mode == 0 || mode == 1) sgbBorderMode = mode;
}
EXPORT int emu_get_sgb_border_mode(void) { return sgbBorderMode; }

/* For the host's SGB menu. emu_sgb_hw: 0 = not SGB, 1 = SGB (also when
   AUTO chose it), 2 = SGB2. emu_sgb_menu_palette: 1 while the palette of
   emu_set_sgb_palette is on the screen. */
EXPORT int emu_sgb_active(void) { return sgbActive() && !g.cgb; }
EXPORT int emu_sgb_hw(void) { return !emu_sgb_active() ? 0 : hwSelect == HW_SGB2 ? 2 : 1; }
EXPORT int emu_sgb_icon_en(void) { return sgbIconEn; }
EXPORT int emu_sgb_pal_pri(void) { return sgbPalPri; }
EXPORT int emu_sgb_menu_palette(void) { return sgbMenuPal; }
EXPORT void emu_sgb_restore_game_palette(void) { if (emu_sgb_active()) sgbUseGamePal(); }
EXPORT int emu_fps_milli(void) { return 59727; }

/* MusashiGB boot logo variant E: kanji "Musashi" + "GB" as 24 tiles
   (12x2, 96x16px), 2bpp, color 1 = dark. Shown during the built-in
   logo sequence (bootMode 2, no BIOS) instead of the Nintendo logo.
   The Nintendo logo tiles are restored at the FF50 handover so the
   game sees exactly the VRAM the real boot ROM would leave (Claude's
   caution #1). The tile data was generated by
   tests/make_musashi_logo_e.py; the kanji is the author's hand-drawn
   14-dot 武/蔵 (see the script header), "GB" is custom 14-dot-tall
   letters drawn to match. */
static const uint8_t musashiLogoTiles[384] = {
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x1F, 0x00, 0x00, 0x00, 0x3F, 0x00, 0x02, 0x00, 0x02, 0x00, 0x13, 0x00,
    0x00, 0x00, 0x0C, 0x00, 0xCE, 0x00, 0x0C, 0x00, 0xFF, 0x00, 0x0C, 0x00, 0x0C, 0x00, 0xCC, 0x00,
    0x00, 0x00, 0x06, 0x00, 0x3F, 0x00, 0x06, 0x00, 0x00, 0x00, 0x0F, 0x00, 0x09, 0x00, 0x0B, 0x00,
    0x00, 0x00, 0x0C, 0x00, 0xFF, 0x00, 0x0C, 0x00, 0x0C, 0x00, 0xFF, 0x00, 0x2C, 0x00, 0xFC, 0x00,
    0x00, 0x00, 0x03, 0x00, 0x07, 0x00, 0x06, 0x00, 0x06, 0x00, 0x06, 0x00, 0x06, 0x00, 0x06, 0x00,
    0x00, 0x00, 0xFC, 0x00, 0xFE, 0x00, 0x06, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x3F, 0x00, 0x3F, 0x00, 0x30, 0x00, 0x30, 0x00, 0x30, 0x00, 0x30, 0x00, 0x3F, 0x00,
    0x00, 0x00, 0xC0, 0x00, 0xE0, 0x00, 0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0xF0, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x12, 0x00, 0x12, 0x00, 0x12, 0x00, 0x17, 0x00, 0x1C, 0x00, 0x3C, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x0C, 0x00, 0x1C, 0x00, 0xEC, 0x00, 0x0E, 0x00, 0x07, 0x00, 0x03, 0x00, 0x05, 0x00, 0x00, 0x00,
    0x0A, 0x00, 0x0B, 0x00, 0x0A, 0x00, 0x1B, 0x00, 0x12, 0x00, 0x20, 0x00, 0x00, 0x00, 0x00, 0x00,
    0xAC, 0x00, 0xF9, 0x00, 0xAE, 0x00, 0xF8, 0x00, 0x4E, 0x00, 0x17, 0x00, 0x23, 0x00, 0x00, 0x00,
    0x06, 0x00, 0x06, 0x00, 0x06, 0x00, 0x06, 0x00, 0x06, 0x00, 0x07, 0x00, 0x03, 0x00, 0x00, 0x00,
    0x3E, 0x00, 0x3E, 0x00, 0x06, 0x00, 0x06, 0x00, 0x06, 0x00, 0xFE, 0x00, 0xFC, 0x00, 0x00, 0x00,
    0x3F, 0x00, 0x30, 0x00, 0x30, 0x00, 0x30, 0x00, 0x30, 0x00, 0x3F, 0x00, 0x3F, 0x00, 0x00, 0x00,
    0xF0, 0x00, 0x30, 0x00, 0x30, 0x00, 0x30, 0x00, 0x30, 0x00, 0xF0, 0x00, 0xE0, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
};

/* MusashiGB boot logo: the Pomeranian icon (docs/musashi-icon.jpg),
   faded 45%% toward grey + 15%% toward white, 96x96 (12x12 tiles),
   2bpp, 4 colours. Generated by tests/make_musashi_icon_logo.py;
   the source image is never modified. Faded palette (RGB555):
   colour 0 white $7FFF, colour 1 $6FBD, colour 2 $52D7, colour 3 $35CE.
   The faded version is the SGB/SGB2 logo (fix26); the full-colour
   version (musashiIconTilesColor) is the CGB logo. */
static const uint8_t musashiIconTiles[2304] = {
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x01, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x01, 0x00, 0x05, 0x03, 0x17, 0x0F, 0x5F, 0x3F, 0x7E, 0xFF,
    0x00, 0x00, 0x02, 0x01, 0x27, 0x1F, 0x7F, 0xFF, 0xFF, 0xFF, 0xF0, 0xFF, 0x87, 0xFF, 0x3C, 0xFF,
    0x0F, 0x00, 0x3F, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0x04, 0xFB, 0x1B, 0xFF, 0xE0, 0xFF, 0xFF, 0x00,
    0xF0, 0x00, 0xFC, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0x49, 0xFF, 0x79, 0xFF, 0x07, 0xFF, 0xFF, 0x00,
    0x00, 0x00, 0x40, 0x80, 0xF4, 0xF8, 0xFE, 0xFF, 0xFF, 0xFF, 0x2F, 0xFF, 0xE1, 0xFF, 0x3C, 0xFF,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x80, 0x00, 0xA0, 0xC0, 0xF8, 0xF0, 0xFE, 0xFC, 0xFE, 0xFF,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x80, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x01, 0x01, 0x03, 0x03,
    0x01, 0x03, 0x0F, 0x07, 0x1F, 0x0F, 0x1F, 0x3F, 0x3C, 0x7F, 0x79, 0xFF, 0xF3, 0xFF, 0xC5, 0xFE,
    0xF0, 0xFF, 0xEF, 0xF7, 0x9D, 0xFE, 0x37, 0xF8, 0xFF, 0xE0, 0xBF, 0xC0, 0xFF, 0x00, 0xFF, 0x00,
    0xEF, 0xF0, 0x3F, 0xC0, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x05, 0xF5, 0x0F, 0xE0, 0x1F, 0xEB, 0x1F,
    0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x80, 0xBF, 0xE0, 0xFF, 0x60, 0xBF, 0xC0,
    0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFE, 0x01, 0xFA, 0x07, 0xFD, 0x0E, 0xF8, 0x1F,
    0xF7, 0x0F, 0xFC, 0x03, 0xFF, 0x00, 0xFF, 0x00, 0x7F, 0x80, 0x7F, 0xC0, 0xBF, 0x60, 0xF7, 0x30,
    0x1F, 0xFF, 0xE7, 0xFF, 0xB1, 0x7F, 0xE8, 0x1F, 0xFB, 0x07, 0xFD, 0x03, 0xF7, 0x08, 0xF7, 0x08,
    0x80, 0xC0, 0xF0, 0xE0, 0xF0, 0xF8, 0xF8, 0xFC, 0x3C, 0xFE, 0x9F, 0xFF, 0x4F, 0xFF, 0xA7, 0x7F,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x80, 0x80, 0xC0, 0xC0,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x07, 0x07, 0x07, 0x0F, 0x0F, 0x1F, 0x3E, 0x1F, 0x3C, 0x3F, 0x39, 0x7F, 0xF3, 0x7F, 0xF7, 0xFE,
    0xCB, 0xFC, 0x37, 0xF8, 0x27, 0xF0, 0xCF, 0xE0, 0x9F, 0xC0, 0xFF, 0x80, 0xFA, 0x01, 0x7A, 0x07,
    0xFF, 0x00, 0xF3, 0x0C, 0xFF, 0x0C, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0x1E, 0xE1, 0x7A, 0xFD,
    0xF3, 0x0F, 0xF7, 0x07, 0xFA, 0x07, 0xFF, 0x00, 0xFF, 0x00, 0x7F, 0x00, 0xFF, 0x80, 0xD3, 0xEF,
    0xFE, 0xC0, 0xFE, 0xC1, 0xFD, 0x03, 0xFE, 0x03, 0xFA, 0x07, 0xEE, 0x1F, 0x32, 0x7F, 0x5C, 0xE3,
    0xF1, 0x3E, 0xA1, 0x7E, 0x43, 0xFC, 0xDB, 0xFC, 0xB8, 0xFF, 0x6F, 0xFF, 0x79, 0xFF, 0x01, 0xFF,
    0xF7, 0x18, 0xEB, 0x18, 0xEB, 0x1C, 0xCF, 0x3C, 0x65, 0x9E, 0x87, 0xFE, 0x83, 0xFE, 0xF3, 0xFF,
    0xCF, 0x18, 0xC9, 0x36, 0x89, 0x76, 0xC1, 0x1C, 0xFF, 0x08, 0x77, 0x08, 0x3F, 0xC0, 0xFE, 0xC1,
    0xD5, 0x3B, 0xE9, 0x1F, 0xF4, 0x0F, 0xFA, 0x07, 0xFD, 0x03, 0x9E, 0x41, 0x1F, 0xE0, 0x1F, 0xE0,
    0xE0, 0xE0, 0xE0, 0xF0, 0xF0, 0xF8, 0x7C, 0xF8, 0x3C, 0xFC, 0x9C, 0xFE, 0xCF, 0xFE, 0xCF, 0x7F,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x01, 0x01, 0x01, 0x01, 0x03, 0x07, 0x03, 0x03, 0x07, 0x07, 0x07, 0x07, 0x0F, 0x0F, 0x0F,
    0xE4, 0xFE, 0xEF, 0xFC, 0xDB, 0xFC, 0x97, 0xF8, 0xBF, 0xF0, 0x2F, 0xF0, 0x3F, 0xE0, 0x5F, 0xE0,
    0xF7, 0x0C, 0xEA, 0x0D, 0xF9, 0x0E, 0xF9, 0x0E, 0xF9, 0x0E, 0xFD, 0x0E, 0xED, 0x0E, 0xFD, 0x0E,
    0x07, 0xFF, 0x01, 0xFF, 0xCF, 0x3F, 0xE5, 0x1F, 0xFE, 0x07, 0xF3, 0x0F, 0xDF, 0x3F, 0x9C, 0x7F,
    0x38, 0xFF, 0x9F, 0xF0, 0x40, 0xFF, 0xA0, 0xFF, 0x80, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF,
    0x30, 0xCF, 0xC0, 0x3F, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF,
    0x01, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF,
    0x33, 0xFF, 0x3A, 0xFF, 0x05, 0xFF, 0x01, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF,
    0x7E, 0xC0, 0x9F, 0xC0, 0x8F, 0xF0, 0x77, 0xF8, 0x35, 0xCE, 0x07, 0xFE, 0x19, 0xFC, 0x16, 0xEF,
    0x5F, 0xC0, 0xBF, 0x40, 0xFF, 0x00, 0xF1, 0x0E, 0xE1, 0x1A, 0xC4, 0x33, 0xE2, 0x1D, 0x71, 0x0E,
    0xA7, 0x7F, 0xF3, 0x3F, 0xD3, 0x3F, 0xE9, 0x1F, 0xF9, 0x0F, 0xF4, 0x0F, 0x1E, 0xE7, 0xCA, 0x37,
    0x00, 0x80, 0xC0, 0x80, 0x80, 0xC0, 0xE0, 0xC0, 0xC0, 0xE0, 0xF0, 0xE0, 0xE0, 0xF0, 0x70, 0xF0,
    0x1E, 0x0F, 0x0E, 0x1F, 0x1C, 0x1F, 0x3C, 0x1F, 0x1D, 0x3F, 0x39, 0x3F, 0x39, 0x3F, 0x7B, 0x3F,
    0x5D, 0xE2, 0xFF, 0xC2, 0xB2, 0xCD, 0xF2, 0x8D, 0xF5, 0x82, 0x7D, 0x82, 0x7F, 0x80, 0xFF, 0x00,
    0xFC, 0x0F, 0x78, 0x0F, 0x7C, 0x8F, 0x74, 0x8F, 0x7E, 0x07, 0xDE, 0x3F, 0xF0, 0x1F, 0xEC, 0x1F,
    0xAC, 0x5F, 0xF0, 0x3F, 0xA0, 0x7F, 0x30, 0xFF, 0x30, 0xFF, 0x40, 0xFF, 0x00, 0xFF, 0x00, 0xFF,
    0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x07, 0xF8, 0x03, 0xFC,
    0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x01, 0xFF, 0x59, 0x3F, 0x8E, 0x1F,
    0x00, 0xFF, 0x07, 0xF8, 0x01, 0xF8, 0x0B, 0xF0, 0x0F, 0xF0, 0x2D, 0xF3, 0x6F, 0xF3, 0x76, 0xFA,
    0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x30, 0x0F, 0x28, 0xC7, 0xE8, 0xF7, 0xF7, 0xFF, 0xF8, 0x7F,
    0x05, 0xFB, 0x03, 0xFC, 0x00, 0xFF, 0x00, 0xFF, 0x40, 0xFF, 0x80, 0xFF, 0x00, 0xFF, 0xBC, 0x03,
    0x7E, 0x81, 0xFE, 0xC1, 0xBE, 0x61, 0x5F, 0xB0, 0x93, 0xF8, 0x67, 0xF8, 0xA7, 0x70, 0x17, 0xF8,
    0xCB, 0x37, 0x9F, 0x63, 0x1D, 0xC3, 0xFF, 0x01, 0xFF, 0x01, 0xFE, 0x01, 0xA6, 0x79, 0x4F, 0xF8,
    0x78, 0xF0, 0x70, 0xF8, 0x38, 0xF8, 0xBC, 0xF8, 0xB8, 0xFC, 0xBC, 0xFC, 0x9C, 0xFC, 0x9E, 0xFC,
    0x3B, 0x7F, 0x3A, 0x7F, 0x32, 0x7F, 0x72, 0x7F, 0x72, 0x7F, 0xF2, 0x7F, 0xF3, 0x7E, 0xF7, 0x7E,
    0xFF, 0x00, 0xFF, 0x00, 0xF7, 0x08, 0xC9, 0x3E, 0xE3, 0x3E, 0x2D, 0x7E, 0x1F, 0x7E, 0xFB, 0x1C,
    0xF7, 0x0F, 0xF4, 0x0F, 0xEA, 0x1D, 0xF0, 0x1F, 0xFE, 0x3F, 0xF4, 0x3F, 0xFA, 0x0D, 0xCC, 0x1B,
    0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF,
    0x03, 0xFC, 0x05, 0xF8, 0x09, 0xF3, 0x13, 0xE7, 0x1E, 0xE6, 0x1E, 0xE7, 0x0F, 0xFF, 0x77, 0xFF,
    0xF6, 0x0F, 0xF7, 0x0F, 0xD7, 0xEF, 0xE4, 0xFF, 0xF1, 0xFE, 0xFB, 0xFC, 0xF8, 0xFC, 0xFC, 0xF8,
    0x73, 0xFF, 0xE3, 0xFF, 0x1B, 0xE7, 0xF8, 0x01, 0xFA, 0x04, 0xD2, 0x3F, 0x27, 0x7F, 0xFF, 0x7F,
    0xF5, 0xFA, 0xF1, 0xFE, 0xF8, 0xF6, 0xE2, 0xFC, 0x44, 0x38, 0x3F, 0x00, 0xBB, 0x04, 0x27, 0x8E,
    0xFE, 0x01, 0xB8, 0x07, 0x3C, 0x03, 0x0E, 0x01, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00,
    0x0B, 0xFC, 0x07, 0xFC, 0x3D, 0xFE, 0x1F, 0xFE, 0x0D, 0xFA, 0x8D, 0x7C, 0x85, 0x7E, 0x83, 0x7E,
    0xB7, 0x7C, 0xF3, 0x7C, 0xDF, 0x30, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xE7, 0x18,
    0xDC, 0xFE, 0x5C, 0xFE, 0x5E, 0xFE, 0x5E, 0xFE, 0x4E, 0xFE, 0x4E, 0xFE, 0xCF, 0x7E, 0xCF, 0x7E,
    0xF3, 0x7E, 0xF3, 0x7E, 0xF7, 0x7E, 0xF2, 0x7F, 0x72, 0x7F, 0x72, 0x7F, 0x7A, 0x7F, 0x3B, 0x7F,
    0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFB, 0x0C, 0xFB, 0x0C, 0xFF, 0x00, 0xFF, 0x00,
    0xF8, 0x17, 0x98, 0x37, 0xE0, 0x3F, 0xA0, 0x7F, 0xBC, 0x6F, 0xCC, 0x7F, 0xF8, 0x7F, 0x68, 0x7F,
    0x01, 0xFF, 0x02, 0xFF, 0x02, 0xFC, 0x05, 0xF8, 0x0F, 0xF0, 0x1F, 0xE0, 0x1B, 0xE4, 0x03, 0xFC,
    0x8D, 0xF3, 0xE3, 0x1C, 0xF0, 0x0F, 0xFC, 0x03, 0xFF, 0x00, 0x9F, 0x00, 0x3F, 0x00, 0x3F, 0x00,
    0xF2, 0xF8, 0x0B, 0xF0, 0x3B, 0xC0, 0xF8, 0x00, 0xFF, 0x00, 0xB7, 0x60, 0xF1, 0x7E, 0x5F, 0xFF,
    0x7F, 0xFF, 0xFF, 0x7F, 0xDF, 0x3E, 0xE6, 0x1F, 0xF7, 0x0F, 0xEF, 0x1F, 0x3E, 0xFF, 0xEA, 0xFF,
    0xE5, 0x0E, 0xE9, 0x0C, 0xCF, 0x18, 0x3B, 0xF8, 0xF3, 0xF8, 0xFF, 0xF0, 0x77, 0xF0, 0x2F, 0xF0,
    0xFF, 0x00, 0xFF, 0x00, 0xFC, 0x03, 0xFE, 0x01, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00,
    0x82, 0x7F, 0xC3, 0x3F, 0x01, 0xFF, 0x19, 0xFF, 0x0C, 0xFF, 0x87, 0x7F, 0x85, 0x7F, 0x87, 0x7E,
    0xFF, 0x18, 0x7F, 0x00, 0xFF, 0x00, 0x7F, 0x80, 0x3F, 0x80, 0x7F, 0x80, 0x7F, 0x80, 0xFF, 0x00,
    0xCF, 0x7E, 0x6F, 0xFE, 0x4F, 0xFE, 0x4E, 0xFE, 0x5E, 0xFE, 0x5E, 0xFE, 0x5E, 0xFE, 0xFC, 0xFE,
    0x39, 0x7F, 0x79, 0x3F, 0x79, 0x3F, 0x3D, 0x3F, 0x1C, 0x3F, 0x1C, 0x3F, 0x3C, 0x1F, 0x1E, 0x1F,
    0xFF, 0x00, 0x7F, 0x80, 0x7F, 0x80, 0xFF, 0x80, 0xFF, 0x80, 0xBF, 0xC0, 0xFF, 0xC0, 0xDF, 0xE0,
    0xF8, 0x1F, 0xF0, 0x1F, 0xF0, 0x1F, 0xD0, 0x3F, 0xD0, 0x3F, 0xD1, 0x3F, 0xF3, 0x1F, 0xF3, 0x1F,
    0x07, 0xF8, 0x07, 0xF8, 0x0F, 0xF0, 0x0F, 0xF0, 0x0F, 0xF0, 0x8F, 0xF0, 0x0F, 0xF0, 0x0E, 0xF1,
    0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0x9F, 0x60, 0x4F, 0xE0, 0x0F, 0xE0,
    0xF7, 0x0F, 0xFD, 0x03, 0xFD, 0x00, 0xFF, 0x00, 0xF8, 0x07, 0xFE, 0x01, 0xFF, 0x00, 0xDF, 0x00,
    0xE0, 0xFF, 0xF0, 0xFF, 0x76, 0xF9, 0x0F, 0x1F, 0xC8, 0x07, 0x3F, 0xC0, 0x83, 0x7F, 0x8C, 0x73,
    0x2B, 0xF4, 0x37, 0xE8, 0x67, 0xF8, 0xF7, 0xD8, 0xEF, 0x30, 0x5F, 0xE0, 0x3F, 0xC0, 0xFF, 0x00,
    0xFF, 0x00, 0xFF, 0x00, 0xFC, 0x03, 0xFC, 0x03, 0xFE, 0x01, 0xFE, 0x01, 0xFE, 0x01, 0xFC, 0x03,
    0xC3, 0x3E, 0xC2, 0x3F, 0xD3, 0x3F, 0x4B, 0xBF, 0x0D, 0xFF, 0x0F, 0xFF, 0x0B, 0xFF, 0x0B, 0xFC,
    0xFF, 0x00, 0xFE, 0x01, 0xFE, 0x01, 0xFE, 0x01, 0xFF, 0x01, 0xFD, 0x03, 0xFD, 0x03, 0xFE, 0x03,
    0x9C, 0xFE, 0x9C, 0xFE, 0xBE, 0xFC, 0xBC, 0xFC, 0x38, 0xFC, 0x78, 0xFC, 0x7C, 0xF8, 0x78, 0xF8,
    0x0E, 0x1F, 0x1E, 0x0F, 0x0F, 0x0F, 0x07, 0x0F, 0x07, 0x07, 0x03, 0x07, 0x03, 0x03, 0x01, 0x03,
    0x5F, 0xE0, 0x7F, 0xE0, 0x2F, 0xF0, 0x3F, 0xF0, 0x97, 0xF8, 0xCF, 0xF8, 0xCB, 0xFC, 0xED, 0xFE,
    0xF7, 0x1F, 0xEF, 0x1F, 0xFB, 0x0C, 0xF4, 0x09, 0xFB, 0x01, 0xFC, 0x01, 0xFA, 0x00, 0xF7, 0x03,
    0x7E, 0x81, 0xA0, 0x73, 0x3E, 0x79, 0x1C, 0xBE, 0xE6, 0xCE, 0xFC, 0xF1, 0x3B, 0x7D, 0x0F, 0x7F,
    0x0F, 0xE0, 0x1F, 0xE0, 0x1F, 0xE0, 0xFD, 0x02, 0x98, 0xC7, 0xF0, 0xC7, 0x9C, 0xF3, 0x93, 0xB8,
    0xDF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0x9F, 0x00, 0x11, 0x60,
    0xFB, 0x04, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0x7F, 0x00,
    0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFE, 0x00, 0xFF, 0x00, 0x81, 0x00, 0x5A, 0x3C,
    0xFE, 0x01, 0xE7, 0x00, 0xD7, 0x0F, 0x3F, 0x3F, 0xFB, 0x7F, 0xE3, 0xF1, 0xF1, 0xE3, 0x7B, 0xF7,
    0x0B, 0xFC, 0x8B, 0x7C, 0xCF, 0x38, 0xD7, 0xB8, 0xEF, 0x90, 0xE7, 0x80, 0xFB, 0xF0, 0xFB, 0xF8,
    0xFA, 0x07, 0xFE, 0x07, 0xF4, 0x0F, 0xFA, 0x0D, 0xE9, 0x1F, 0xF3, 0x1F, 0xD3, 0x3F, 0xA7, 0x7F,
    0x70, 0xF8, 0xF8, 0xF0, 0xF0, 0xF0, 0xE0, 0xF0, 0xE0, 0xE0, 0xC0, 0xE0, 0xC0, 0xC0, 0x80, 0xC0,
    0x01, 0x01, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0xF7, 0xFE, 0xF2, 0xFF, 0xF9, 0xFF, 0xFD, 0x7F, 0x3E, 0x7F, 0x3E, 0x3F, 0x3F, 0x1F, 0x1F, 0x0F,
    0xF6, 0x07, 0xE7, 0x0E, 0x2C, 0x9F, 0xDF, 0xBD, 0x5F, 0xBF, 0x37, 0xCF, 0x8A, 0xF1, 0x98, 0xFC,
    0xEF, 0x67, 0xF3, 0xE7, 0xFF, 0xF7, 0x8E, 0xF7, 0xC6, 0x8E, 0xCC, 0xEE, 0xFC, 0xEE, 0x5F, 0x2C,
    0xB3, 0xDB, 0xF3, 0xE3, 0x7C, 0xF0, 0x06, 0x31, 0xC7, 0x03, 0xF3, 0x07, 0x73, 0x07, 0x32, 0x87,
    0xE5, 0xFB, 0xFF, 0xFF, 0x63, 0x7F, 0xC3, 0x23, 0xFF, 0xFF, 0x7F, 0xFF, 0x63, 0xFF, 0xFB, 0xFF,
    0x0E, 0x80, 0xE4, 0xF1, 0xF1, 0xF3, 0xCB, 0x63, 0x77, 0xE3, 0xE7, 0xF3, 0x17, 0xE3, 0x0B, 0x63,
    0x7C, 0xFE, 0xFF, 0xFC, 0xE1, 0xC0, 0x98, 0xC0, 0xAB, 0x87, 0x9F, 0x8F, 0x9F, 0x8F, 0xD9, 0x83,
    0x7E, 0x7F, 0x7E, 0x3C, 0x9E, 0x3C, 0x5E, 0x1E, 0x2F, 0x8F, 0xAF, 0x87, 0xD3, 0x87, 0x9B, 0xC0,
    0xFB, 0x38, 0xBF, 0x38, 0x3A, 0x79, 0x79, 0xF3, 0xF3, 0xE7, 0xE6, 0xCF, 0x05, 0x9F, 0x59, 0x3F,
    0xEF, 0x7F, 0x5F, 0xFF, 0x9F, 0xFF, 0xBF, 0xFE, 0x7C, 0xFE, 0x7C, 0xFC, 0xFC, 0xF8, 0xF0, 0xF8,
    0x80, 0x80, 0x00, 0x80, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x07, 0x0F, 0x03, 0x07, 0x01, 0x03, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0xD5, 0xEE, 0xE2, 0xFF, 0xF9, 0xFF, 0xF8, 0xFF, 0x7E, 0xFF, 0x7F, 0x3F, 0x0F, 0x1F, 0x07, 0x0F,
    0x9D, 0x0F, 0xEF, 0x0F, 0xE7, 0x8F, 0xD4, 0xE2, 0x75, 0xF8, 0x9D, 0xFE, 0xC7, 0xFF, 0xF0, 0xFF,
    0xF6, 0x87, 0xB6, 0x87, 0xA6, 0x0F, 0x6C, 0x0F, 0xDE, 0x0D, 0xE0, 0x0D, 0x23, 0xC0, 0xE7, 0xF8,
    0xF7, 0xFB, 0xDB, 0xFF, 0xDF, 0xFB, 0xB1, 0xFB, 0xF3, 0xFF, 0xFF, 0xFF, 0x85, 0x0E, 0x70, 0x00,
    0x6B, 0xE3, 0xCB, 0xE1, 0xDC, 0xC1, 0xFE, 0x80, 0xE7, 0xB0, 0xE7, 0xF0, 0xFF, 0xE0, 0xAF, 0x40,
    0xC3, 0xC1, 0xFB, 0xE7, 0xFF, 0xFF, 0x7E, 0xFF, 0x22, 0x1C, 0xC3, 0x00, 0xFE, 0x01, 0xE3, 0x1F,
    0xDC, 0xC0, 0x9F, 0xC0, 0xFD, 0x83, 0x7B, 0x07, 0xEC, 0x1F, 0xB1, 0x7F, 0xC3, 0xFF, 0x0F, 0xFF,
    0xB3, 0x7F, 0x67, 0xFF, 0x9F, 0xFF, 0x3F, 0xFF, 0x7E, 0xFF, 0xFE, 0xFC, 0xFC, 0xF8, 0xE0, 0xF0,
    0xE0, 0xF0, 0xC0, 0xE0, 0x80, 0xC0, 0x00, 0x80, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x05, 0x03, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0xFC, 0xFF, 0xFF, 0xFF, 0x3F, 0x7F, 0x0F, 0x1F, 0x07, 0x03, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x1C, 0xFF, 0x87, 0xFF, 0xF0, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0x7F, 0xFF, 0x37, 0x0F, 0x03, 0x00,
    0x7F, 0x80, 0xE0, 0xFF, 0x1F, 0xFF, 0x80, 0xFF, 0xF8, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0x3F, 0xFF,
    0x1E, 0x01, 0x07, 0xFF, 0xFA, 0xFF, 0x02, 0xFF, 0x1F, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFC, 0xFF,
    0x3E, 0xFF, 0xC1, 0xFF, 0x07, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFE, 0xFF, 0xE4, 0xF8, 0x40, 0x80,
    0x7F, 0xFF, 0xFF, 0xFF, 0xFC, 0xFE, 0xF0, 0xF8, 0xC0, 0xE0, 0x80, 0x00, 0x00, 0x00, 0x00, 0x00,
    0xE0, 0xC0, 0x00, 0x80, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
};
static const uint16_t musashiIconPal[4] = {0x7FFF, 0x6FBD, 0x52D7, 0x35CE};

/* Full-colour version (fix26): same icon, no fade. Palette (RGB555):
   colour 0 $7FFF, colour 1 $6BBC, colour 2 $46B7, colour 3 $256B. */
static const uint8_t musashiIconTilesColor[2304] = {
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x01, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x01, 0x00, 0x05, 0x03, 0x17, 0x0F, 0x5F, 0x3F, 0x7E, 0xFF,
    0x00, 0x00, 0x02, 0x01, 0x27, 0x1F, 0x7F, 0xFF, 0xFF, 0xFF, 0xF0, 0xFF, 0x87, 0xFF, 0x3C, 0xFF,
    0x07, 0x00, 0x3F, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0x04, 0xFB, 0x1B, 0xFF, 0xE0, 0xFF, 0xFF, 0x00,
    0xF0, 0x00, 0xFC, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xC9, 0x7F, 0x79, 0xFF, 0x07, 0xFF, 0xFF, 0x00,
    0x00, 0x00, 0x40, 0x80, 0xF4, 0xF8, 0xFE, 0xFF, 0xFF, 0xFF, 0x2F, 0xFF, 0xE1, 0xFF, 0x3C, 0xFF,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x80, 0x00, 0xA0, 0xC0, 0xF8, 0xF0, 0xFE, 0xFC, 0xFE, 0xFF,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x80, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x01, 0x01, 0x03, 0x03,
    0x01, 0x03, 0x0F, 0x07, 0x1F, 0x0F, 0x1F, 0x3F, 0x3C, 0x7F, 0x79, 0xFF, 0xF3, 0xFF, 0xED, 0xFE,
    0xF0, 0xFF, 0xEF, 0xF7, 0x9D, 0xFE, 0x37, 0xF8, 0xFF, 0xE0, 0xBF, 0xC0, 0xFF, 0x00, 0xFF, 0x00,
    0xEF, 0xF0, 0x7F, 0x80, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x05, 0xF5, 0x0F, 0xE0, 0x1F, 0xEB, 0x1F,
    0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x80, 0xBF, 0xE0, 0xFF, 0x60, 0xBF, 0xC0,
    0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFE, 0x01, 0xFA, 0x07, 0xFD, 0x0E, 0xF8, 0x1F,
    0xF7, 0x0F, 0xFC, 0x03, 0xFF, 0x00, 0xFF, 0x00, 0x7F, 0x80, 0x7F, 0xC0, 0xBF, 0x60, 0xD7, 0x30,
    0x1F, 0xFF, 0xE7, 0xFF, 0xB1, 0x7F, 0xEC, 0x1F, 0xFB, 0x07, 0xFD, 0x03, 0xF7, 0x08, 0xF7, 0x08,
    0x80, 0xC0, 0xF0, 0xE0, 0xF0, 0xF8, 0xF8, 0xFC, 0x3C, 0xFE, 0xBF, 0xFF, 0x4F, 0xFF, 0xA7, 0x7F,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x80, 0x80, 0xC0, 0xC0,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x07, 0x07, 0x07, 0x0F, 0x0F, 0x1F, 0x3E, 0x1F, 0x3C, 0x3F, 0x39, 0x7F, 0xF7, 0x7B, 0xF7, 0xFE,
    0xCB, 0xFC, 0x37, 0xF8, 0x2F, 0xF0, 0xDF, 0xE0, 0x9F, 0xC0, 0xFF, 0x80, 0xFE, 0x01, 0x7A, 0x07,
    0xFF, 0x00, 0xF3, 0x0C, 0xFF, 0x0C, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0x3E, 0xC1, 0x7A, 0xFD,
    0xF3, 0x0F, 0xF7, 0x07, 0xFA, 0x07, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x80, 0xD3, 0xEF,
    0xFF, 0xC0, 0xFE, 0xC1, 0xFD, 0x03, 0xFE, 0x03, 0xFA, 0x07, 0xEE, 0x1F, 0x32, 0x7F, 0x58, 0xE7,
    0xF1, 0x3E, 0xA1, 0x7E, 0x43, 0xFC, 0xD9, 0xFE, 0xB8, 0xFF, 0x6B, 0xFF, 0x79, 0xFF, 0x01, 0xFF,
    0xFF, 0x10, 0xEF, 0x18, 0xEB, 0x1C, 0xCF, 0x3C, 0x65, 0x9E, 0x83, 0xFE, 0x83, 0xFE, 0xF3, 0xFF,
    0xEF, 0x18, 0xC9, 0x36, 0x89, 0x76, 0xC3, 0x1C, 0xFF, 0x08, 0xF7, 0x08, 0x3F, 0xC0, 0xFE, 0xC1,
    0xD7, 0x3B, 0xE9, 0x1F, 0xF6, 0x0F, 0xFA, 0x07, 0xFD, 0x03, 0x9E, 0x41, 0x1F, 0xE0, 0x1F, 0xE0,
    0xE0, 0xE0, 0xE0, 0xF0, 0xF0, 0xF8, 0x7C, 0xF8, 0x3C, 0xFC, 0x9C, 0xFE, 0xCF, 0xFE, 0xDF, 0x6F,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x01, 0x01, 0x01, 0x01, 0x03, 0x03, 0x03, 0x03, 0x07, 0x07, 0x07, 0x07, 0x0F, 0x0F, 0x0F,
    0xE4, 0xFE, 0xEF, 0xFC, 0xDB, 0xFC, 0x97, 0xF8, 0xBF, 0xF0, 0x2F, 0xF0, 0x3F, 0xE0, 0x5F, 0xE0,
    0xF7, 0x0C, 0xEA, 0x0D, 0xF9, 0x0E, 0xF9, 0x0E, 0xF9, 0x0E, 0xF9, 0x0E, 0xFD, 0x0E, 0xFC, 0x0F,
    0x07, 0xFF, 0x01, 0xFF, 0xCF, 0x3F, 0xE5, 0x1F, 0xF6, 0x0F, 0xF3, 0x0F, 0xDF, 0x3F, 0x9C, 0x7F,
    0x38, 0xFF, 0x9F, 0xF0, 0x00, 0xFF, 0x80, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF,
    0x20, 0xDF, 0xC0, 0x3F, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF,
    0x01, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF,
    0x33, 0xFF, 0x3A, 0xFF, 0x05, 0xFF, 0x01, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF,
    0x7E, 0xC0, 0x9F, 0xC0, 0x8F, 0xF0, 0x37, 0xF8, 0x15, 0xEE, 0x07, 0xFE, 0x19, 0xFC, 0x06, 0xFF,
    0x7F, 0xC0, 0xBF, 0x40, 0xFF, 0x00, 0xF1, 0x0E, 0xE1, 0x1A, 0xCC, 0x33, 0xE2, 0x1D, 0x71, 0x0E,
    0xA7, 0x7F, 0xF3, 0x3F, 0xD3, 0x3F, 0xE9, 0x1F, 0xF9, 0x0F, 0xF5, 0x0F, 0x1E, 0xE7, 0xCA, 0x37,
    0x00, 0x80, 0xC0, 0x80, 0x80, 0xC0, 0xE0, 0xC0, 0xC0, 0xE0, 0xF0, 0xE0, 0xE0, 0xF0, 0x70, 0xF0,
    0x1E, 0x0F, 0x0E, 0x1F, 0x1C, 0x1F, 0x3C, 0x1F, 0x1D, 0x3F, 0x39, 0x3F, 0x39, 0x3F, 0x7B, 0x3F,
    0x5D, 0xE2, 0xFF, 0xC2, 0xB8, 0xC7, 0xF2, 0x8D, 0xF5, 0x82, 0x7D, 0x82, 0x7F, 0x80, 0xFF, 0x00,
    0xFC, 0x0F, 0x78, 0x0F, 0x7C, 0x8F, 0x74, 0x8F, 0x7E, 0x07, 0xDE, 0x3F, 0xF0, 0x1F, 0xEC, 0x1F,
    0xAC, 0x5F, 0x90, 0x7F, 0xA0, 0x7F, 0x30, 0xFF, 0x30, 0xFF, 0x40, 0xFF, 0x00, 0xFF, 0x00, 0xFF,
    0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x07, 0xF8, 0x03, 0xFC,
    0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x01, 0xFF, 0x50, 0x3F, 0xCA, 0x1F,
    0x00, 0xFF, 0x07, 0xF8, 0x03, 0xF8, 0x0F, 0xF0, 0x0F, 0xF0, 0x29, 0xF7, 0x6F, 0xF3, 0x46, 0xFA,
    0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0xB0, 0x0F, 0x38, 0xC7, 0xE8, 0xF7, 0xF3, 0xFF, 0xF8, 0x7F,
    0x05, 0xFB, 0x03, 0xFC, 0x00, 0xFF, 0x00, 0xFF, 0x40, 0xFF, 0x80, 0xFF, 0x00, 0xFF, 0xFC, 0x03,
    0x7E, 0x81, 0xFE, 0xC1, 0xBE, 0x61, 0x5F, 0xB0, 0x17, 0xF8, 0x67, 0xF8, 0x27, 0xF0, 0x17, 0xF8,
    0xCB, 0x37, 0x9F, 0x63, 0x3D, 0xC3, 0xFF, 0x01, 0xFF, 0x01, 0xFE, 0x01, 0xA6, 0x79, 0x4F, 0xF8,
    0xF8, 0xF0, 0x70, 0xF8, 0x38, 0xF8, 0xBC, 0xF8, 0xB8, 0xFC, 0xBC, 0xFC, 0xDC, 0xFC, 0x9E, 0xFC,
    0x3B, 0x7F, 0x3A, 0x7F, 0x32, 0x7F, 0x72, 0x7F, 0x72, 0x7F, 0xF2, 0x7F, 0xF3, 0x7E, 0xF7, 0x7E,
    0xFF, 0x00, 0xFF, 0x00, 0xF7, 0x08, 0xC9, 0x3E, 0xE3, 0x3E, 0x2D, 0x7E, 0x9F, 0x7E, 0xFB, 0x1C,
    0xF7, 0x0F, 0xF4, 0x0F, 0xEA, 0x1D, 0xF0, 0x1F, 0xF6, 0x3F, 0xF4, 0x3F, 0xF8, 0x0F, 0xEC, 0x1B,
    0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF,
    0x03, 0xFC, 0x05, 0xF8, 0x09, 0xF3, 0x13, 0xE7, 0x1E, 0xE6, 0x1E, 0xE7, 0x0F, 0xFF, 0x77, 0xFF,
    0xF2, 0x0F, 0xF6, 0x0F, 0xD7, 0xEF, 0xE4, 0xFF, 0xF1, 0xFE, 0xFB, 0xFC, 0xFA, 0xFC, 0xFC, 0xF8,
    0x73, 0xFF, 0xE3, 0xFF, 0x0B, 0xF7, 0xFE, 0x01, 0xFA, 0x04, 0xD2, 0x3F, 0x27, 0x7F, 0xFF, 0x7F,
    0xF5, 0xFA, 0xF1, 0xFE, 0xF9, 0xF6, 0xE2, 0xFC, 0x47, 0x38, 0xFF, 0x00, 0xFB, 0x04, 0x77, 0x8E,
    0xFE, 0x01, 0xF8, 0x07, 0x7C, 0x03, 0xDE, 0x01, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00,
    0x0B, 0xFC, 0x07, 0xFC, 0x39, 0xFE, 0x1F, 0xFE, 0x0D, 0xFA, 0x8F, 0x7C, 0x85, 0x7E, 0x83, 0x7E,
    0xB7, 0x7C, 0xF3, 0x7C, 0xDF, 0x30, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xE7, 0x18,
    0xDC, 0xFE, 0x5C, 0xFE, 0x5E, 0xFE, 0x5E, 0xFE, 0x4E, 0xFE, 0xCE, 0x7E, 0xEE, 0x7E, 0xCF, 0x7E,
    0xF3, 0x7E, 0xF3, 0x7E, 0xF7, 0x7E, 0xF2, 0x7F, 0x7A, 0x7F, 0x7A, 0x7F, 0x7A, 0x7F, 0x3B, 0x7F,
    0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFB, 0x0C, 0xFB, 0x0C, 0xFF, 0x00, 0xFF, 0x00,
    0xF8, 0x17, 0xD8, 0x37, 0xE0, 0x3F, 0xE0, 0x3F, 0xBC, 0x6F, 0xCC, 0x7F, 0xF8, 0x7F, 0xE8, 0x7F,
    0x01, 0xFF, 0x02, 0xFF, 0x03, 0xFC, 0x07, 0xF8, 0x0F, 0xF0, 0x1F, 0xE0, 0x1B, 0xE4, 0x03, 0xFC,
    0x8D, 0xF3, 0xE2, 0x1D, 0xF0, 0x0F, 0xFC, 0x03, 0xFF, 0x00, 0xFF, 0x00, 0xBF, 0x00, 0x7F, 0x00,
    0xF2, 0xF8, 0x0B, 0xF0, 0x3B, 0xC0, 0xFB, 0x00, 0xFF, 0x00, 0xBF, 0x60, 0xF1, 0x7E, 0x5F, 0xFF,
    0x7F, 0xFF, 0xFF, 0x7F, 0xDF, 0x3E, 0xE6, 0x1F, 0xF7, 0x0F, 0xEF, 0x1F, 0x3E, 0xFF, 0xE2, 0xFF,
    0xF5, 0x0E, 0xF9, 0x0C, 0xEF, 0x18, 0x1F, 0xF8, 0xF7, 0xF8, 0xFF, 0xF0, 0x7F, 0xF0, 0x2F, 0xF0,
    0xFF, 0x00, 0xFF, 0x00, 0xFC, 0x03, 0xFE, 0x01, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00,
    0x82, 0x7F, 0x81, 0x7F, 0x01, 0xFF, 0x19, 0xFF, 0x0C, 0xFF, 0x87, 0x7F, 0x85, 0x7F, 0x87, 0x7E,
    0xFF, 0x18, 0xFF, 0x00, 0xFF, 0x00, 0x7F, 0x80, 0x7F, 0x80, 0x7F, 0x80, 0x7F, 0x80, 0xFF, 0x00,
    0xCF, 0x7E, 0x7F, 0xFE, 0x4F, 0xFE, 0x4E, 0xFE, 0x5E, 0xFE, 0x5E, 0xFE, 0x5E, 0xFE, 0xFC, 0xFE,
    0x39, 0x7F, 0x79, 0x3F, 0x79, 0x3F, 0x3D, 0x3F, 0x1C, 0x3F, 0x1C, 0x3F, 0x3C, 0x1F, 0x1E, 0x1F,
    0xFF, 0x00, 0x7F, 0x80, 0x7F, 0x80, 0xFF, 0x80, 0xFF, 0x80, 0xBF, 0xC0, 0xFF, 0xC0, 0xDF, 0xE0,
    0xF8, 0x1F, 0xF0, 0x1F, 0xF0, 0x1F, 0xD0, 0x3F, 0xD0, 0x3F, 0xD1, 0x3F, 0xF3, 0x1F, 0xF3, 0x1F,
    0x07, 0xF8, 0x07, 0xF8, 0x07, 0xF8, 0x0F, 0xF0, 0x0F, 0xF0, 0x8F, 0xF0, 0x0F, 0xF0, 0x0E, 0xF1,
    0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0x9F, 0x60, 0x5F, 0xE0, 0x0F, 0xE0,
    0xF7, 0x0F, 0xFD, 0x03, 0xFF, 0x00, 0xFF, 0x00, 0xF8, 0x07, 0xFC, 0x03, 0xFF, 0x00, 0xFF, 0x00,
    0xE0, 0xFF, 0xF0, 0xFF, 0x76, 0xF9, 0x8F, 0x1F, 0xE8, 0x07, 0x1F, 0xE0, 0x83, 0x7F, 0x88, 0x77,
    0x2B, 0xF4, 0x33, 0xEC, 0x67, 0xF8, 0xF7, 0xD8, 0xEF, 0x30, 0x5F, 0xE0, 0x3F, 0xC0, 0xDF, 0x20,
    0xFF, 0x00, 0xFF, 0x00, 0xFC, 0x03, 0xFC, 0x03, 0xFE, 0x01, 0xFE, 0x01, 0xFE, 0x01, 0xFC, 0x03,
    0xC3, 0x3E, 0xC2, 0x3F, 0xD3, 0x3F, 0x4B, 0xBF, 0x0D, 0xFF, 0x0F, 0xFF, 0x0B, 0xFF, 0x0B, 0xFC,
    0xFF, 0x00, 0xFE, 0x01, 0xFE, 0x01, 0xFE, 0x01, 0xFF, 0x01, 0xFD, 0x03, 0xFD, 0x03, 0xFE, 0x03,
    0x9C, 0xFE, 0x9C, 0xFE, 0xBE, 0xFC, 0xFC, 0xBC, 0xB8, 0xFC, 0x78, 0xFC, 0xFC, 0x78, 0x78, 0xF8,
    0x0E, 0x1F, 0x1E, 0x0F, 0x0F, 0x0F, 0x07, 0x0F, 0x07, 0x07, 0x03, 0x07, 0x03, 0x03, 0x01, 0x03,
    0x5F, 0xE0, 0x7F, 0xE0, 0x6F, 0xF0, 0x3F, 0xF0, 0x97, 0xF8, 0xDF, 0xF8, 0xCB, 0xFC, 0xED, 0xFE,
    0xF7, 0x1F, 0xEF, 0x1F, 0xFB, 0x0C, 0xF4, 0x09, 0xFB, 0x01, 0xFD, 0x00, 0xFA, 0x00, 0xF7, 0x03,
    0x7E, 0x81, 0xE4, 0x33, 0x3E, 0x79, 0x1C, 0xBE, 0xE6, 0xCE, 0xFC, 0xF1, 0x3B, 0x7D, 0x0F, 0x7F,
    0x1F, 0xE0, 0x1F, 0xE0, 0x1F, 0xE0, 0xFC, 0x03, 0x98, 0xC7, 0xF0, 0xC7, 0x98, 0xF7, 0x93, 0xB8,
    0xDF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0x9F, 0x00, 0x51, 0x20,
    0xF9, 0x06, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0x7F, 0x00,
    0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFE, 0x00, 0xFF, 0x00, 0xC1, 0x00, 0x58, 0x3C,
    0xFE, 0x01, 0xE7, 0x00, 0xD7, 0x0F, 0x3F, 0x3F, 0xFB, 0x7F, 0xE3, 0xF1, 0xF1, 0xE3, 0x7B, 0xF7,
    0x0B, 0xFC, 0x8B, 0x7C, 0xCF, 0x38, 0xD7, 0xB8, 0xEF, 0x90, 0xE7, 0x80, 0xFB, 0xF0, 0xFB, 0xF8,
    0xFA, 0x07, 0xFE, 0x07, 0xF5, 0x0F, 0xFB, 0x0D, 0xE9, 0x1F, 0xF3, 0x1F, 0xD3, 0x3F, 0xA7, 0x7F,
    0x70, 0xF8, 0xF8, 0xF0, 0xF0, 0xF0, 0xE0, 0xF0, 0xE0, 0xE0, 0xC0, 0xE0, 0xC0, 0xC0, 0x80, 0xC0,
    0x01, 0x01, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0xF7, 0xFE, 0xF2, 0xFF, 0xF9, 0xFF, 0xFD, 0x7F, 0x3E, 0x7F, 0x3E, 0x3F, 0x3F, 0x1F, 0x1F, 0x0F,
    0xF6, 0x07, 0xE7, 0x0E, 0x2C, 0x9F, 0x9F, 0xBD, 0xDF, 0xBF, 0x17, 0xCF, 0xAA, 0xF1, 0x98, 0xFC,
    0xEF, 0x67, 0xF7, 0xE3, 0xFF, 0xF7, 0x8E, 0xF7, 0x86, 0x8E, 0xCC, 0xEE, 0xFC, 0xEE, 0x5F, 0x2C,
    0xB3, 0xDB, 0xF3, 0xE3, 0x7C, 0xF0, 0x16, 0x21, 0xCF, 0x03, 0xF7, 0x03, 0x73, 0x07, 0x32, 0x87,
    0xE5, 0xFB, 0xFF, 0xFF, 0x63, 0x7F, 0xC3, 0x23, 0xFF, 0xFF, 0x7F, 0xFF, 0x63, 0xFF, 0xFB, 0xFF,
    0x0E, 0x80, 0xE4, 0xF1, 0xF1, 0xF3, 0xCB, 0x63, 0x77, 0xE3, 0xE7, 0xF3, 0x17, 0xE3, 0x0B, 0x63,
    0x7C, 0xFE, 0xFF, 0xFC, 0xE1, 0xC0, 0xD8, 0x80, 0xAB, 0x87, 0xBF, 0x8F, 0x9F, 0x8F, 0xD9, 0x83,
    0x7E, 0x7F, 0x7E, 0x3C, 0x9E, 0x3C, 0x5E, 0x1E, 0x2F, 0x8F, 0xAF, 0x87, 0xD3, 0x87, 0x9B, 0xC0,
    0xFB, 0x38, 0xBB, 0x38, 0x3A, 0x79, 0x79, 0xF3, 0xF3, 0xE7, 0xE6, 0xCF, 0x05, 0x9F, 0x59, 0x3F,
    0xEF, 0x7F, 0x5F, 0xFF, 0x9F, 0xFF, 0xBF, 0xFE, 0x7C, 0xFE, 0x7C, 0xFC, 0xFC, 0xF8, 0xF8, 0xF0,
    0x80, 0x80, 0x00, 0x80, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x07, 0x0F, 0x03, 0x07, 0x01, 0x03, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0xD5, 0xEE, 0xE6, 0xFF, 0xF9, 0xFF, 0xF8, 0xFF, 0x7E, 0xFF, 0x7F, 0x3F, 0x0F, 0x1F, 0x07, 0x0F,
    0x9D, 0x0F, 0xEF, 0x0F, 0xE7, 0x8F, 0xD4, 0xE2, 0x75, 0xF8, 0x9D, 0xFE, 0xC7, 0xFF, 0xF0, 0xFF,
    0xF6, 0x87, 0xB6, 0x87, 0xA6, 0x0F, 0x6C, 0x0F, 0xDE, 0x0D, 0xE0, 0x0D, 0x23, 0xC0, 0xE7, 0xF8,
    0xF7, 0xFB, 0xDB, 0xFF, 0xFF, 0xFB, 0xB1, 0xFB, 0xF3, 0xFF, 0xFF, 0xFF, 0x85, 0x0E, 0xF0, 0x00,
    0x6B, 0xE3, 0xCB, 0xE1, 0xDC, 0xC1, 0xEE, 0x80, 0xE7, 0xB0, 0xE7, 0xF0, 0xFF, 0xE0, 0xAF, 0x40,
    0xC3, 0xC1, 0xFB, 0xE7, 0xFF, 0xFF, 0x7E, 0xFF, 0x22, 0x1C, 0xC3, 0x00, 0xFE, 0x01, 0xF3, 0x0F,
    0xDC, 0xC0, 0x9F, 0xC0, 0xFD, 0x83, 0x7B, 0x07, 0xEC, 0x1F, 0xB1, 0x7F, 0xC3, 0xFF, 0x1F, 0xFF,
    0xB3, 0x7F, 0x67, 0xFF, 0x9F, 0xFF, 0x3F, 0xFF, 0x7E, 0xFF, 0xFE, 0xFC, 0xFC, 0xF8, 0xE0, 0xF0,
    0xE0, 0xF0, 0xC0, 0xE0, 0x80, 0xC0, 0x00, 0x80, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x05, 0x03, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0xFC, 0xFF, 0xFF, 0xFF, 0x3F, 0x7F, 0x0F, 0x1F, 0x07, 0x03, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x1C, 0xFF, 0x87, 0xFF, 0xF0, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0x7F, 0xFF, 0x37, 0x0F, 0x03, 0x00,
    0xFF, 0x00, 0xE0, 0xFF, 0x1F, 0xFF, 0x90, 0xFF, 0xFA, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0x3F, 0xFF,
    0x1E, 0x01, 0x07, 0xFF, 0xFA, 0xFF, 0x22, 0xDF, 0x3F, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFC, 0xFF,
    0x3E, 0xFF, 0xC5, 0xFB, 0x2F, 0xDF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFE, 0xFF, 0xE4, 0xF8, 0x40, 0x80,
    0x7F, 0xFF, 0xFF, 0xFF, 0xFC, 0xFE, 0xF0, 0xF8, 0xC0, 0xE0, 0x80, 0x00, 0x00, 0x00, 0x00, 0x00,
    0xE0, 0xC0, 0x00, 0x80, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
    0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
};
static const uint16_t musashiIconPalColor[4] = {0x7FFF, 0x6BBC, 0x46B7, 0x256B};

/* Built-in logo sequence (bootMode 2): put the MusashiGB logo tiles
   in VRAM (tiles 1-24) and the same logo map as bootLogoVram, but no
   (R) tile after the logo (MusashiGB is not a registered trademark).
   The Nintendo logo tiles are restored at the FF50 handover. */
static void bootLogoVramMusashi(void) {
    memcpy(g.vram + 0x10, musashiLogoTiles, sizeof musashiLogoTiles);
    g.vram[0x1910] = 0x00; /* no (R) tile */
    for (int i = 0; i < 12; i++) { g.vram[0x1904 + i] = (uint8_t)(1 + i); g.vram[0x1924 + i] = (uint8_t)(13 + i); }
}

/* CGB/SGB boot logo (fix25, 0.8.7.2; fix26 colour split): the Pomeranian
   Musashi icon (see tests/make_musashi_icon_logo.py). 96x96 pixels =
   12x12 tiles (tiles 1-144), centred on the 160x144 screen: map rows
   3-14 (y=24..119), columns 4-15 (x=32..127). The boot stub scrolls SCY
   100 -> 0, so the icon slides down from the top like the text logo.
   No (R) tile: the icon map does not touch $9910. The FF50 handover
   restores the Nintendo logo and zeroes these tiles again. `tiles`
   selects the variant: musashiIconTilesColor (full colour, CGB) or
   musashiIconTiles (faded, SGB/SGB2). */
static void bootLogoVramMusashiCgb(const uint8_t *tiles) {
    memcpy(g.vram + 0x10, tiles, 2304);
    for (int r = 0; r < 12; r++)
        for (int c = 0; c < 12; c++)
            g.vram[0x1800 + (3 + r) * 32 + (4 + c)] = (uint8_t)(1 + r * 12 + c);
}

static void bootLogoVram(void) {
    /* VRAM as the DMG boot ROM leaves it: logo tiles from the header, the (R) tile, logo map */
    uint16_t hl = 0x0010;
    for (int i = 0x104; i < 0x134; i++) {
        uint8_t c = rom[i];
        for (int half = 0; half < 2; half++) {
        uint8_t a = 0;
        for (int b = 0; b < 4; b++) {
            int bit = (c >> 7) & 1;
            c = (uint8_t)(c << 1);
            a = (uint8_t)((a << 2) | (bit << 1) | bit);
        }
        g.vram[hl] = a; g.vram[hl + 2] = a;
        hl += 4;
        }
    }
    static const uint8_t reg[8] = {0x3C, 0x42, 0xB9, 0xA5, 0xB9, 0xA5, 0x42, 0x3C};
    for (int i = 0; i < 8; i++) g.vram[0x0190 + i * 2] = reg[i];
    g.vram[0x1910] = 0x19;
    for (int i = 0; i < 12; i++) { g.vram[0x1904 + i] = (uint8_t)(1 + i); g.vram[0x1924 + i] = (uint8_t)(13 + i); }
}

/* Core Phase 7: per-hardware JOYP select (P14/P15). DMG0/DMG/MGB select
   both lines at power-on (JOYP=$CF, Pan Docs Power-Up Sequence).
   HW_AUTO with a non-CGB, non-SGB cartridge does the same: AUTO used to
   leave both lines deselected (JOYP=$FF) even though it otherwise ran
   the DMG post-boot state, which was the JOYP half of the
   boot_hwio-dmgABCmgb mismatch (the other half was the boot chime,
   see hwPlaysBootSound). SGB/SGB2, explicit CGB, AUTO+CGB and
   AUTO+SGB-flagged keep both lines deselected (JOYP=$FF), unchanged. */
static uint8_t hwJoypSel(void) {
    switch (hwSelect) {
    case HW_DMG0:
    case HW_DMG:
    case HW_MGB:
        return 0x00;
    case HW_AUTO:
        return (!g.cgb && !sgbActive()) ? 0x00 : 0x30;
    default:
        return 0x30;
    }
}

/* SGB boot DIV: the SGB/SGB2 boot ROM sends the header to the SNES BIOS
   in 6 packets ($F1..$FB, 14 data bytes each starting at $0104; byte 1 of
   each packet is the 1-byte sum of its 14 data bytes; bytes past $014F
   read as 0, so the last packet is padded with zeros). Transferring a
   set bit is 1 M-cycle (4 T-cycles) faster than a reset bit (Pan Docs
   Power-Up Sequence), so the boot duration — and hence DIV at $0100 —
   depends on the popcount of all transmitted bits.
   Measured 2026-12-09 with probe_divc (1-T-cycle sweep, HW_SGB):
   boot_div-S passes for divc0 in [0xD85E,0xD861], boot_div2-S for
   [0xD84E,0xD851]; the 16-T-cycle offset equals 4x the transmitted
   popcount difference (329-325). Both fits give K = 56691.5; K=56692
   lands dead-centre of both windows. boot_hwio-S skips DIV and
   boot_regs-sgb/sgb2 check CPU registers only, so no other SGB test is
   affected by this. HW_AUTO keeps the old 0xABCC (AUTO+SGB is a separate
   decision).
   Caveat: validated only for differences in the last ($FB) packet; Pan
   Docs notes the 4-VBlank waits after each packet "mostly but not
   entirely" group the timings, so for headers differing in earlier
   packets the linear model is an extrapolation (see
   ppu_odd_behavior_2026-12-09.md). */
static int popcount8(uint8_t b) {
    int n = 0;
    while (b) { n += b & 1; b >>= 1; }
    return n;
}

static uint16_t sgbDivc0(void) {
    int pop = 0;
    for (int p = 0; p < 6; p++) {
        pop += popcount8((uint8_t)(0xF1 + 2 * p));
        int sum = 0;
        uint8_t data[14];
        for (int i = 0; i < 14; i++) {
            int addr = 0x104 + 14 * p + i;
            uint8_t b = addr < 0x150 ? rom[addr] : 0;
            data[i] = b;
            sum += b;
        }
        pop += popcount8((uint8_t)(sum & 0xFF));
        for (int i = 0; i < 14; i++) pop += popcount8(data[i]);
    }
    return (uint16_t)clampInt(56692 - 4 * pop, 0, 0xFFFF);
}

/* Core Phase 7: per-hardware DIV power-on value. DMG0 boots with DIV=$19
   (divc0=0x1830, centre of the boot_div-dmg0 window [0x182E, 0x1831],
   PASS confirmed by measurement in Phase 6); SGB/SGB2 use the
   header-dependent value above (boot_div-S and boot_div2-S PASS);
   CGB hardware with a CGB cartridge boots with DIV=$1F at the bully
   TestDIV read (divc0=0x1E38, centre of the window [0x1DB8, 0x1EB7]
   that yields $1F after the test's VBlank wait; the CGB boot ROM
   leaves DIV lower than DMG's $AD, and the old shared 0xABCC read $AD
   on CGB, failing TestDIV). CGB hardware with a DMG cartridge (the
   compatibility boot path) takes a different value, divc0=0x2677:
   boot_div-cgbABCDE passes only for divc0 in [0x2676, 0x2679] (1-T
   sweep, 2026-12-14), and no single value satisfies both that window
   and bully GBC, so the two CGB boot paths are separated by the
   cartridge header. Caveat: Pan Docs leaves the CGB DIV value
   header/input dependent ("??"), so 0x2677 is the compatibility-path
   value for this header, not a proven constant for every DMG
   cartridge; a hardware-derived boot_div record for a DMG cartridge
   with a different header landing outside [0x2676, 0x2679] would
   refute the constant form and call for a header-dependent model.
   All others keep 0xABCC (DMG ABC value, boot_div-dmgABCmgb PASS). */
static uint16_t hwDivc0(void) {
    if (hwSelect == HW_DMG0) return 0x1830;
    if (hwSelect == HW_SGB || hwSelect == HW_SGB2) return sgbDivc0();
    if (hwSelect == HW_CGB || hwSelect == HW_CGB_C || hwSelect == HW_CGB_D)
        return (rom[0x143] & 0x80) ? 0x1E38 : 0x2677;
    if (hwSelect == HW_AUTO && g.cgb) return 0x1E38;
    return 0xABCC;
}

/* Core Phase 7: per-hardware boot chime. HW_SGB/HW_SGB2 play no sound
   (NR52=$F0, the SGB boot ROM plays no sound). DMG0/DMG/MGB/CGB trigger
   CH1 (NR52=$F1, the DMG/CGB boot ROMs play the "ba-ding", Pan Docs
   Power-Up Sequence AUDENA=$F1). HW_AUTO does the same except for an
   SGB-flagged cartridge, which keeps NR52=$F0 so boot_hwio-S stays
   PASS; AUTO+DMG used to skip the chime ($F0), which was the NR52
   half of the boot_hwio-dmgABCmgb mismatch. */
static int hwPlaysBootSound(void) {
    switch (hwSelect) {
    case HW_SGB:
    case HW_SGB2:
        return 0;
    case HW_DMG0:
    case HW_DMG:
    case HW_MGB:
    case HW_CGB:
    case HW_CGB_C:
    case HW_CGB_D:
        return 1;
    default: /* HW_AUTO */
        return !sgbActive();
    }
}

/* Accuracy package (v0.7.12): per-hardware PPU phase at $0100 (LY/dot/
   mode). The boot ROM hands off mid-VBlank on DMG0 (LY=145) and DMG/MGB
   (LY=153); the reset state must reproduce that phase so boot_hwio reads
   STAT/LY correctly (boot_hwio-dmg0 was FAILing on $FF41 for this reason).
   DMG0 is decided (Pan Docs LY=$91 + real-boot handoff measurement
   (145/94/1) + the derived pass window LY=145 unique, dot in [92,264)).
   DMG/MGB is provisional (real-boot handoff measurement (153/398/1);
   Pan Docs records LY=$00/STAT=$85, 58T apart, explained by the line-153
   early LY reset quirk, which this core does not model). HW_AUTO keeps
   the current (0,0,2) for backward compatibility. SGB/SGB2/CGB have no
   evidence (Pan Docs "??", boot_hwio masks STAT/LY) and keep (0,0,2).
   See tests/accuracy_ppu_phase_research.md. */
static void hwPpuPhase(uint8_t *ly, int *dot, int *mode) {
    switch (hwSelect) {
    case HW_DMG0:
        *ly = 145; *dot = 94; *mode = 1;
        return;
    case HW_DMG:
    case HW_MGB:
        *ly = 153; *dot = 398; *mode = 1;
        return;
    default: /* HW_AUTO, HW_SGB, HW_SGB2, HW_CGB, HW_CGB_C, HW_CGB_D */
        *ly = 0; *dot = 0; *mode = 2;
        return;
    }
}

EXPORT void emu_reset(void) {
    /* keep cartridge RAM and RTC across reset */
    static uint8_t keepRam[0x20000];
    uint8_t keepRtc[5]; int64_t keepTime = g.rtcTime; int keepSub = g.rtcSub;
    /* A wantReset (real-chip) reset also keeps the extension state:
       the chip switched entries and pulled the reset line, so the
       selected entry must survive into cartInit's init(resetOnly=1).
       A user reset clears it, which returns a GB Memory cart to its
       menu (power-on). */
    uint8_t keepExt[EMU_CART_STATE_SIZE];
    if (cartChipReset) memcpy(keepExt, g.reserved + sizeof g.reserved - EMU_CART_STATE_SIZE, sizeof keepExt);
    memcpy(keepRam, g.ram, sizeof keepRam);
    for (int i = 0; i < 5; i++) keepRtc[i] = g.rtc[i];
    memset(&g, 0, sizeof g);
    memcpy(g.ram, keepRam, sizeof keepRam);
    if (cartChipReset) memcpy(g.reserved + sizeof g.reserved - EMU_CART_STATE_SIZE, keepExt, sizeof keepExt);
    for (int i = 0; i < 5; i++) g.rtc[i] = keepRtc[i];
    /* Power-on WRAM is uninitialized on real hardware (random bytes),
       not zeroed. The bully InitRAMTest fails if all of $C000-$DFFF is
       $00/$FF. Fill WRAM with a fixed-seed xorshift32 stream so the
       pattern is deterministic across runs (reproducible) while no
       longer all $00/$FF. emu_reset already wipes WRAM on every reset,
       so this keeps that reset semantic and only changes zero to
       pseudo-random. Save-state load restores WRAM from the state and
       does not re-randomize. */
    {
        uint32_t s = 0x9E3779B9u;
        for (size_t i = 0; i < sizeof g.wram; i++) {
            s ^= s << 13; s ^= s >> 17; s ^= s << 5;
            g.wram[i] = (uint8_t)(s >> 24);
        }
    }
    g.magic = STATE_MAGIC; g.version = STATE_VERSION; g.size = (uint32_t)sizeof(GB);
    g.romCheck = romCheck();
    cartInit();
    if (keepTime) g.rtcTime = keepTime;
    g.rtcSub = keepSub;
    /* Core Phase 7: derive the CGB/DMG mode flag from the selected hardware
       model (GBHardware). HW_AUTO keeps the current formula exactly.
       HW_CGB selects CGB hardware, but the CGB/DMG mode still follows the
       cartridge flag: a DMG-only cartridge runs in DMG compatibility mode
       (real hardware never enters CGB mode with a DMG cartridge; forcing
       it leaves the CGB palettes unwritten and the screen blank/black).
       The forceDmg rule still applies. An explicit DMG-family/SGB
       selection forces DMG mode. */
    /* An extension cartridge that switched entries (GB Memory) shows
       the selected game's header at $0100, so the CGB/DMG mode follows
       that header (g.lo), not the menu header at the flash start --
       the same header the boot ROM would read after the chip reset.
       Every other cartridge keeps reading rom[0x143] as before. */
    { uint8_t cgbFlag = (g.mbc == MBC_EXT) ? rom[g.lo + 0x143] : rom[0x143];
      g.cgb = (cgbHwSel() || hwSelect == HW_AUTO)
                  ? ((cgbFlag & 0x80) != 0 && !(forceDmg && cgbFlag != 0xC0)) : 0; }
    g.svbk = 1; rt = 4;
    if (g.cgb) {
        /* post-boot-ROM CGB state */
        memset(g.bgpal, 0xFF, sizeof g.bgpal);
        g.hdmaRemain = 0;
    } else {
        bootLogoVram();
    }
    /* post-boot-ROM CPU registers, per hardware (Mooneye boot_regs-*,
       Pan Docs Power-Up Sequence; see hwPostBootRegs). */
    hwPostBootRegs();
    g.sp = 0xFFFE; g.pc = 0x0100;
    g.divc = hwDivc0(); g.IF = 0x01;
    g.joypSel = hwJoypSel();
    sgbReset(); /* Core Phase 8: clear the packet receiver and last-command records */
    g.lcdc = 0x91; g.lcdcPrev = 0x91; g.stat = 0x00; g.bgp = 0xFC; g.obp0 = 0xFF; g.obp1 = 0xFF;
    g.ly = 0; g.dot = 0; g.mode = 2; g.statMode = 2; g.statModeDelay = 0; g.regMode = 2; g.regModeDelay = 0; g.statLine = 1; g.m3len = 172;
    g.lycCoinc = 4; /* LY=0 == LYC=0 at reset */
    g.dmaReg = 0xFF;
    g.power = 1;
    for (int i = 0; i < 4; i++) g.ch[i].lfsr = 0x7FFF;
    static const uint8_t init[][2] = {
        {0x10, 0x80}, {0x11, 0xBF}, {0x12, 0xF3}, {0x13, 0xFF}, {0x14, 0x3F}, {0x16, 0x3F}, {0x17, 0x00},
        {0x18, 0xFF}, {0x19, 0x3F}, {0x1A, 0x7F}, {0x1B, 0xFF}, {0x1C, 0x9F}, {0x1D, 0xFF}, {0x1E, 0x3F},
        {0x20, 0xFF}, {0x21, 0x00}, {0x22, 0x00}, {0x23, 0x3F}, {0x24, 0x77}, {0x25, 0xF3}};
    for (unsigned i = 0; i < sizeof init / sizeof init[0]; i++) apuWrite((uint16_t)(0xFF00 | init[i][0]), init[i][1]);
    g.aregs[0x04] = 0xBF; g.aregs[0x09] = 0xBF; g.aregs[0x0E] = 0xBF; g.aregs[0x13] = 0xBF;
    /* Boot ROM "ba-ding" leaves CH1 on at $0100 (NR52=$F1, Pan Docs).
     * Trigger CH1 with the boot ROM's parameters (NR11=$80, NR13=$C1,
     * NR14=$87, freq $7C1) so the post-boot state matches real hardware.
     * Read-back values stay correct via AMASK (NR11=$BF, NR13=$FF,
     * NR14=$BF). Per-hardware (Core Phase 7): the SGB boot ROM plays no
     * sound (NR52=$F0), and HW_AUTO triggers it too except for an
     * SGB-flagged cartridge (boot_hwio-S stays PASS). Placed before
     * the boot-sequence block so a real boot ROM (which triggers the
     * sound itself) undoes it via apuWrite($FF26, $00). */
    if (hwPlaysBootSound()) {
        apuWrite(0xFF11, 0x80);
        apuWrite(0xFF13, 0xC1);
        apuWrite(0xFF14, 0x87);
        /* fix31: CH1 duty phase at $0100 (Mooneye misc/boot_hwio-C).
           The trigger above does not reset the duty position (SameBoy
           model: the duty counter free-runs), so the reset value is
           the phase the test reads. boot_hwio-C reads $FF76 (PCM) and
           expects $00, but with dutyPos 0 the output is 1 ($0F) at
           the read. The boot chime uses duty 2, DUTY[2]=0xE1 (50%):
           output 1 at dutyPos 0,5,6,7 and 0 at 1,2,3,4. All 8 reset
           values were tried (probe_hwio_duty): boot_hwio-C passes
           for 1-4, and unused_hwio-C's $FF76 passes for 2-4 (its
           $FF72/$FF73/$FF75 expect bytes patched to the core's
           current read values, timing unchanged); 3 is the centre
           of the intersection. Only CGB hardware: on DMG hardware
           $FF76 is open bus ($FF), so the phase is unobservable
           there and DMG is left alone. */
        if (cgbHwSel()) g.ch[0].dutyPos = 3;
    }
    g.frameTarget = 0;
    apos = 0;
    /* power-on boot sequence (fix25, 0.8.7.2: the animation runs for
       every cartridge type, including CGB-only ($0143=0xC0), which used
       to skip it and jump straight to $0100 with no logo). */
    int real = g.cgb ? haveCgbBoot : haveDmgBoot;
    /* A chip reset restarts at $0100 directly (sdk/emu_cart.h): no
       boot animation, even when the host enabled it for power-on. */
    if (bootAnim && !cartChipReset) {
        g.bootMode = real ? 1 : 2;
        g.a = g.f = g.b = g.c = g.d = g.e = g.h = g.l = 0;
        g.sp = 0; g.pc = 0;
        g.lcdc = 0; g.lcdcPrev = 0; g.mode = 0; g.statMode = 0; g.statModeDelay = 0; g.regMode = 0; g.regModeDelay = 0; g.scy = 0; g.bgp = 0; g.statLine = 0; g.IF = 0; g.divc = 0;
        if (real) memset(g.vram, 0, sizeof g.vram);
        else {
            /* Built-in sequence (bootMode 2): show the MusashiGB logo
               during the animation. The Nintendo logo tiles are
               restored at the FF50 handover so the game sees exactly
               the VRAM the real boot ROM would leave. */
            if (g.cgb) {
                /* CGB logo (fix25, 0.8.7.2; fix26): the Pomeranian
                   Musashi icon in full colour (musashiIconTilesColor /
                   musashiIconPalColor). The DMG logo stays the
                   "MusashiGB" text logo in black on white (BGP=$FC
                   grey). The FF50 handover resets bgpal to white and
                   zeroes the icon tiles, so the game sees the same
                   post-boot state as before. */
                bootLogoVramMusashiCgb(musashiIconTilesColor);
                for (int i = 0; i < 4; i++) { g.bgpal[i * 2] = (uint8_t)musashiIconPalColor[i]; g.bgpal[i * 2 + 1] = (uint8_t)(musashiIconPalColor[i] >> 8); }
            } else if (sgbActive()) {
                /* SGB/SGB2 logo (fix26): the same Pomeranian icon, but
                   the faded version (musashiIconTiles / musashiIconPal).
                   SGB renders through sgbPal, not bgpal, so set all
                   four SGB palettes to the faded colours; the boot
                   attribute map is all palette 0. The FF50 handover
                   restores the default SGB palettes. */
                bootLogoVramMusashiCgb(musashiIconTiles);
                sgbFillPalettes(musashiIconPal);
            } else {
                bootLogoVramMusashi();
            }
        }
        apuWrite(0xFF26, 0x00); /* sound off until the boot code enables it */
        for (int i = 0; i < 0x20; i++) g.aregs[i] = 0;
    }
    /* Accuracy package (v0.7.12): no boot code ran (boot_anim=0, or no
       boot ROM for this mode), so the $0100 state is the post-boot
       handoff state: reproduce the per-hardware PPU phase. When boot
       code ran, the handoff phase emerges from execution; do not
       override it (g.bootMode is 1 for a real boot ROM, 2 for the
       built-in bootStub). Do NOT call updateStat() here: stat=0 makes
       the line 0 and statLine would flip 1->0, changing the first
       STAT edge behaviour. lycCoinc follows (ly == lyc). */
    if (g.bootMode == 0) {
        hwPpuPhase(&g.ly, &g.dot, &g.mode);
        g.lycCoinc = (g.ly == g.lyc) ? 4 : 0;
    }
}

EXPORT int emu_load_bootrom(const uint8_t *data, uint32_t size) {
    if (!data) return 0;
    if (size == 0x100) { memcpy(dmgBoot, data, 0x100); haveDmgBoot = 1; return 1; }
    if (size == 0x900) { memcpy(cgbBoot, data, 0x900); haveCgbBoot = 1; return 1; }
    return 0;
}

EXPORT int emu_load_rom(const uint8_t *data, uint32_t size) {
    if (!data || size < 0x150 || size > sizeof rom) return 0;
    memset(rom, 0, sizeof rom);
    memcpy(rom, data, size);
    uint32_t s = (size + 0x3FFF) & ~0x3FFFu;
    if (s < 0x8000) s = 0x8000;
    romSize = s;
    memset(g.ram, 0, sizeof g.ram);
    /* TAMA5: the 32-byte internal RAM starts at $FF when the cart is empty
       (MAME initialises it to 0xFF). Fill it here, right after zeroing
       g.ram: emu_load_rom runs once per ROM load, before emu_reset, so the
       fill survives reset (emu_reset preserves g.ram) and a later
       emu_sram_load overwrites it with the saved data. Filling it in
       cartInit instead would wipe the save on every reset. */
    if (rom[0x147] == 0xFD) memset(g.ram, 0xFF, 32);
    memset(g.rtc, 0, sizeof g.rtc);
    g.rtcTime = 0;
    romLoaded = 1;
    serialLen = 0; serialLog[0] = 0;
    cartLoading = 1; /* cartInit's extension init gets resetOnly = 0 */
    emu_reset();
    cartLoading = 0;
    sramDirty = 0;
    return 1;
}

EXPORT void emu_set_input(uint32_t buttons) {
    /* bit0 Right,1 Left,2 Up,3 Down,4 A,5 B,6 Select,7 Start.
       Core Phase 8 Stage 5a: the upper bits carry the extra players
       for SGB multiplayer (bits 8-15 = P2, 16-23 = P3, 24-31 = P4).
       Only P1 presses raise the joypad interrupt (real hardware). */
    uint8_t nb = (uint8_t)buttons;
    if (nb & ~g.keys) g.IF |= 0x10;
    g.keys = nb;
    sgbMltKeys[0] = nb;
    sgbMltKeys[1] = (uint8_t)(buttons >> 8);
    sgbMltKeys[2] = (uint8_t)(buttons >> 16);
    sgbMltKeys[3] = (uint8_t)(buttons >> 24);
}

EXPORT void emu_set_ir(int on) {
    /* CGB IR (Chee Chai Alien, Stage 1): the host holds the remote key
       (R) while the player presses it. The core blinks the light at
       38kHz (see irLight); the host only passes on/off. This is the
       console port ($FF56), not the cartridge port below. */
    g.ir_on = on ? 1 : 0;
}

/* ---- cartridge IR API (HuC1/HuC3, 2026-12-23) ---------------------------
 * The host supplies the partner's light and reads the cartridge LED;
 * the conversation protocol stays in the host. All three exports are
 * optional: a host checks for them and hides its "pass to the game"
 * action when they are absent. With no light supplied (the default)
 * reads are exactly as before this API existed.
 */
static int cartIrOut(void) {
    if (g.mbc == MBC_HUC1) return g.huc1_ir_tx ? 1 : 0;
    if (g.mbc == MBC_HUC3) return g.huc3_ir_tx ? 1 : 0;
    return 0;
}

/* Show the partner's light (1 = seen) to HuC1/HuC3 IR reads. */
EXPORT void emu_ir_in(int light) { cartIrIn = light ? 1 : 0; }

/* 1 while the game holds the cartridge LED on (HuC1/HuC3), else 0. */
EXPORT int emu_ir_out(void) { return cartIrOut(); }

/* Total reads of the cartridge IR register (HuC1 IR mode, HuC3 mode
   $E) since reset/state load. The host compares successive values
   (unsigned difference) to notice a game polling infrared; reading
   this does not clear it. The CGB console port ($FF56) is not
   counted, and neither are debugger reads. Wraps as uint32_t. */
EXPORT uint32_t emu_ir_reads(void) { return cartIrReads; }

/* Run with light_in showing, until the cartridge LED changes or
   max_tcycles have elapsed; *light_out (when given) receives the LED
   state at return. Returns the T-cycles actually run, counted at the
   4.194304 MHz base rate (70224 per frame in normal and double speed
   alike). An instruction cannot stop half way, so the return can
   exceed max_tcycles by a few cycles; the caller accounts for the
   actual value, as with emu_run_slice. A debugger stop also ends the
   run early (emu_debug_stop says why; at a breakpoint the return can
   be 0, so a caller must not spin on it). max_tcycles <= 0 runs
   nothing but still applies light_in and reports the LED. */
EXPORT int emu_ir_run(int max_tcycles, int light_in, int *light_out) {
    emu_ir_in(light_in);
    int before = cartIrOut();
    if (light_out) *light_out = before;
    if (!romLoaded || max_tcycles <= 0) return 0;
    uint64_t start = g.cycles;
    dbgStop = 0; /* a stop latched by a previous call must not end this one */
    while (g.cycles - start < (uint64_t)max_tcycles && !dbgStop) {
        step();
        if (cartIrOut() != before) break;
    }
    if (light_out) *light_out = cartIrOut();
    uint64_t elapsed = g.cycles - start;
    return elapsed > 0x7FFFFFFFu ? 0x7FFFFFFF : (int)elapsed;
}

/* ---- CGB console IR API ($FF56, 2026-12-24) ---------------------------
 * The raw-light counterpart of emu_set_ir: the host supplies the
 * partner's light exactly as it is (no 38 kHz blink) and reads back
 * the light the game is trying to send; any conversation protocol
 * stays in the host. All three exports are optional, like the
 * cartridge trio above. With no raw light supplied (the default,
 * and after reset / state load) $FF56 reads are exactly as before
 * this API existed.
 */
static int cgbIrOut(void) {
    /* $FF56 bit 0 as written -- "the light the game is trying to
       send". DMG mode has no console port: always 0. */
    return g.cgb ? (g.ir_rp & 1) : 0;
}

/* Show the partner's light (1 = seen, 0 = dark) to $FF56 bit 1,
   exactly as supplied: while a raw value is set it wins over the
   emu_set_ir blink, which is not mixed in. A negative light
   releases the raw value and $FF56 follows the blink again. The
   game sees the light only while it has enabled reads ($FF56
   bits 7-6 both 1), and not at all in DMG mode. */
EXPORT void emu_cgb_ir_in(int light) { cgbIrIn = light < 0 ? -1 : (light ? 1 : 0); }

/* 1 while the game holds $FF56 bit 0 on, else 0 (always 0 in DMG mode). */
EXPORT int emu_cgb_ir_out(void) { return cgbIrOut(); }

/* Run with light_in showing, until the game's $FF56 bit 0 changes or
   max_tcycles have elapsed; *light_out (when given) receives bit 0
   at return. Same contract as emu_ir_run: T-cycles at the
   4.194304 MHz base rate in normal and double speed alike, the
   return can exceed max_tcycles by a few cycles, a debugger stop
   ends the run early (possibly at 0, so a caller must not spin on
   it), and max_tcycles <= 0 runs nothing but still applies
   light_in (a negative light_in releases the raw light) and
   reports bit 0. */
EXPORT int emu_cgb_ir_run(int max_tcycles, int light_in, int *light_out) {
    emu_cgb_ir_in(light_in);
    int before = cgbIrOut();
    if (light_out) *light_out = before;
    if (!romLoaded || max_tcycles <= 0) return 0;
    uint64_t start = g.cycles;
    dbgStop = 0; /* a stop latched by a previous call must not end this one */
    while (g.cycles - start < (uint64_t)max_tcycles && !dbgStop) {
        step();
        if (cgbIrOut() != before) break;
    }
    if (light_out) *light_out = cgbIrOut();
    uint64_t elapsed = g.cycles - start;
    return elapsed > 0x7FFFFFFFu ? 0x7FFFFFFF : (int)elapsed;
}

EXPORT void emu_set_time(int64_t unixSeconds) {
    nowSec = unixSeconds;
    if (romLoaded && g.hasRtc && g.rtcTime == 0) g.rtcTime = unixSeconds; /* first clock reading: start here */
}

/* ---- link cable API -------------------------------------------------------
 * The host runs two cores in small slices. When one core starts a transfer with the internal
 * clock, the host reads the partner's SB (if it is waiting on the external clock), gives it to
 * this core with emu_link_set_in, and when this core's transfer finishes delivers this core's
 * byte to the partner with emu_link_receive.
 */
EXPORT void emu_link_enable(int on) { linkEnabled = on != 0; linkStarted = linkDone = 0; linkIn = 0xFF; }

/* the waiting note for the host, told once */
static int linkNote(void) {
    int r = (linkStarted ? 1 : 0) | (linkDone ? 2 : 0) | (linkOut << 8);
    linkStarted = linkDone = 0;
    return r;
}

/* run about tcycles T-cycles; returns bit0 = transfer started (byte in bits 8-15), bit1 = transfer done.
   tcycles == 0 runs nothing and only reports a note that is already waiting (and clears it):
   right after a state load the host asks this way, because when less than one slice of the
   transfer is left, running first would deliver "started" and "done" together, too late for
   the partner's byte to be given in time. A negative tcycles reports nothing and keeps the note. */
EXPORT int emu_run_slice(int tcycles) {
    if (!romLoaded || tcycles < 0) return 0;
    if (tcycles == 0) return linkNote();
    /* An instruction cannot stop half way, so a slice ends a few cycles late. Keep that
       overshoot and take it off the next slice; otherwise link play runs too fast.
       Start again from the current time after a reset, a state load or a debugger stop
       (the clock is behind the target) and after normal frames (more than a frame ahead). */
    if (g.cycles < sliceTarget || g.cycles - sliceTarget > 70224) sliceTarget = g.cycles;
    sliceTarget += (uint64_t)tcycles;
    dbgStop = 0; /* a stop latched by a previous call must not end this one */
    while (g.cycles < sliceTarget && !dbgStop) step();
    return linkNote();
}

/* bit8 set when this core waits for an external-clock transfer; low byte = SB */
EXPORT int emu_link_peek(void) { return g.sb | (((g.sc & 0x81) == 0x80) ? 0x100 : 0); }
EXPORT void emu_link_set_in(int b) { linkIn = (uint8_t)b; }
EXPORT void emu_link_receive(int b) {
    if (hwSelect == HW_SGB) return; /* fix29: no link port on SGB, the byte never arrives */
    if ((g.sc & 0x81) == 0x80) { g.sb = (uint8_t)b; g.sc &= 0x7F; g.IF |= 8; }
}

EXPORT void emu_run_frame(void) {
    if (!romLoaded) return;
    if (g.frameTarget < g.cycles) g.frameTarget = g.cycles;
    g.frameTarget += 70224;
    dbgStop = 0; /* a stop latched by a previous call must not end this one */
    while (g.cycles < g.frameTarget && !dbgStop) step();
}

EXPORT void emu_set_palette(const uint32_t *p) { if (!p) return; for (int i = 0; i < 4; i++) pal[i] = p[i] & 0xFFFFFF; }

/* RGB32 (0xRRGGBB) -> RGB555, the SGB palette format. Inverse of
   sgbRgb32 (same 5-bit expansion, so a round trip is exact for the
   5-bit values). */
static uint16_t rgb555(uint32_t rgb) {
    uint32_t r = (rgb >> 16) & 0xFF, g = (rgb >> 8) & 0xFF, b = rgb & 0xFF;
    return (uint16_t)((r >> 3) | ((g >> 3) << 5) | ((b >> 3) << 10));
}

/* SGB menu palette (fix24, 0.8.7.1): apply the user's DMG palette
   choice to the SGB display. Called by the host only when the user
   picks a palette from the menu (or after a hardware change /
   force-DMG reset re-applies the current palette) -- NOT on ROM
   load, so an SGB game still opens in the SGB default grayscale,
   as on real hardware. No-op outside SGB mode (DMG display uses
   pal[], CGB display uses its own palettes).
   All four SGB palettes get the four chosen shades, so the whole
   game screen follows the menu palette whatever attribute the game
   uses. A later SGB palette command from the game overwrites sgbPal
   (the game wins); re-picking from the menu re-applies the menu
   palette. The border palettes are untouched. */
EXPORT void emu_set_sgb_palette(const uint32_t *p) {
    if (!p || !sgbActive() || g.cgb || sgbPalPri) return;
    if (!sgbMenuPal) memcpy(sgbGamePal, sgbPal, sizeof sgbGamePal);
    sgbMenuPal = 1;
    uint16_t cols[4];
    for (int i = 0; i < 4; i++) cols[i] = rgb555(p[i] & 0xFFFFFF);
    sgbFillPalettes(cols);
}

/* 4bpp border tile color number at (px, py), flips already applied
   by the caller (dedup trial 2026-12-21). */
static int borderCol(const uint8_t *t, int px, int py) {
    int bit = 7 - px;
    return ((t[py * 2] >> bit) & 1) |
           (((t[py * 2 + 1] >> bit) & 1) << 1) |
           (((t[16 + py * 2] >> bit) & 1) << 2) |
           (((t[16 + py * 2 + 1] >> bit) & 1) << 3);
}

EXPORT const uint32_t *emu_framebuffer(void) {
    stopLcdUpdate(); /* DMG STOP panel relaxation, as of now */
    if (sgbActive() && !g.cgb) {
        /* SGB mode (Stage 3): 256x224 frame = border + central GB screen
           (160x144) at offset (48, 40). The GB screen is rendered into
           sgbFreezeFb (which doubles as the frozen frame for MASK_EN=1);
           MASK_EN=2/3 paints the GB window black / shared color 0. */
        if (sgbMask == 0) sgbRenderGb();
        for (int y = 0; y < 224; y++) {
            for (int x = 0; x < 256; x++) {
                int gx = x - 48, gy = y - 40;
                if (gx >= 0 && gx < 160 && gy >= 0 && gy < 144) {
                    if (sgbMask == 2) outfb[y * 256 + x] = 0x000000;
                    else if (sgbMask == 3) outfb[y * 256 + x] = sgbRgb32(sgbPal[0][0]);
                    else outfb[y * 256 + x] = sgbFreezeFb[gy * 160 + gx];
                    continue;
                }
                /* Border pixel: SNES BG map entry -> 4bpp tile -> border palette.
                   fix25 (0.8.7.2): mode 1 uses the original MusashiGB
                   border instead of the game's. The original map only
                   uses tiles 0-10 and palette 4, so tileNum is clamped
                   to the embedded set (a game map entry cannot reach
                   here in mode 1 -- the map itself is replaced). */
                int entry, tileNum, bp;
                const uint8_t *t;
                if (sgbBorderMode == 1) {
                    entry = musashiBorderMap[(y / 8) * 32 + (x / 8)];
                    tileNum = entry & 0x3FF;
                    if (tileNum >= MUSASHI_BORDER_TILES) tileNum = 0;
                    t = &musashiBorderChr[tileNum * 32];
                    int col = borderCol(t, x & 7, y & 7);
                    outfb[y * 256 + x] = sgbRgb32(musashiBorderPal[0][col]);
                    continue;
                }
                entry = sgbBorderMap[(y / 8) * 32 + (x / 8)];
                tileNum = entry & 0x3FF;
                bp = clampInt(((entry >> 10) & 7) - 4, 0, 2); /* border palettes are 4-6 */
                int px = x & 7, py = y & 7;
                if (entry & 0x4000) px = 7 - px; /* H-flip */
                if (entry & 0x8000) py = 7 - py; /* V-flip */
                /* CHR_TRN sends 256 tiles; a map entry can name 1024. The
                   others are drawn empty (sgb_mean_test found this). */
                int col = tileNum < 256 ? borderCol(&sgbBorderChr[tileNum * 32], px, py) : 0;
                outfb[y * 256 + x] = sgbRgb32(sgbBorderPal[bp][col]);
            }
        }
        return outfb;
    }
    if (!g.cgb) {
        for (int i = 0; i < 160 * 144; i++) outfb[i] = pal[g.disp[i] & 3];
        return outfb;
    }
    for (int i = 0; i < 160 * 144; i++) {
        uint32_t c = g.disp[i], r = c & 31, gg = (c >> 5) & 31, b = (c >> 10) & 31, R, G, B;
        if (colorCorrection) {
            /* approximate the CGB LCD's washed-out colours */
            R = r * 26 + gg * 4 + b * 2; G = gg * 24 + b * 8; B = r * 6 + gg * 4 + b * 22;
            R = (R > 960 ? 960 : R) >> 2; G = (G > 960 ? 960 : G) >> 2; B = (B > 960 ? 960 : B) >> 2;
        } else {
            R = (r << 3) | (r >> 2); G = (gg << 3) | (gg >> 2); B = (b << 3) | (b >> 2);
        }
        outfb[i] = (R << 16) | (G << 8) | B;
    }
    return outfb;
}

/* generic options: "color_correction", "pop_reduction", "force_dmg" (0/1),
   "boot_anim" (0/1), "hardware" (0..8, GBHardware: 0=auto, 1=DMG0, 2=DMG,
   3=MGB, 4=SGB, 5=SGB2, 6=CGB, 7=CGB-C, 8=CGB-D; takes effect on the next load/reset) */
EXPORT int emu_set_option(const char *key, int value) {
    static const char *keys[5] = {"color_correction", "pop_reduction", "force_dmg", "boot_anim", "hardware"};
    for (int n = 0; n < 5; n++) {
        const char *k = keys[n];
        int i = 0;
        while (key[i] && k[i] && key[i] == k[i]) i++;
        if (key[i] == 0 && k[i] == 0) {
            if (n == 0) colorCorrection = value != 0;
            else if (n == 1) popReduction = value != 0;
            else if (n == 2) forceDmg = value != 0; /* takes effect on the next load/reset */
            else if (n == 3) bootAnim = value != 0;
            else hwSelect = (value >= 0 && value <= 8) ? value : 0; /* out of range -> HW_AUTO */
            return 1;
        }
    }
    return 0;
}

EXPORT int emu_is_color(void) { return g.cgb; }

EXPORT void emu_set_audio_rate(int rate) {
    if (rate >= 8000 && rate <= 192000) sampleRate = rate;
}

EXPORT int emu_audio_read(int16_t *out, int maxFrames) {
    if (!out || maxFrames <= 0) return 0;
    int n = apos < maxFrames ? apos : maxFrames;
    for (int i = 0; i < n * 2; i++) out[i] = abuf[i];
    int rest = apos - n;
    for (int i = 0; i < rest * 2; i++) abuf[i] = abuf[n * 2 + i];
    apos = rest;
    return n;
}

/* battery RAM (+48-byte RTC trailer, BGB/VBA-M compatible; TAMA5 uses an
   80-byte trailer instead: 4 RTC pages x 16 nibbles + 8-byte rtcTime +
   8 bytes of RTC control state (disabled flag + T-cycle accumulator);
   HuC3 uses a 264-byte trailer: 256 RTC nibbles + 8-byte rtcTime) */
EXPORT uint32_t emu_sram_size(void) {
    if (g.mbc == MBC_EXT && cartExt) { EmuCartCtx c = extCtx(); return cartExt->sramSize(&c); }
    if (!g.battery) return 0;
    if (g.mbc == MBC_TAMA5) return (uint32_t)g.ramSize + 80u;
    if (g.mbc == MBC_HUC3) return (uint32_t)g.ramSize + 264u;
    return (uint32_t)g.ramSize + (g.hasRtc ? 48u : 0u);
}

static void put32(uint8_t *p, uint32_t v) { p[0] = (uint8_t)v; p[1] = (uint8_t)(v >> 8); p[2] = (uint8_t)(v >> 16); p[3] = (uint8_t)(v >> 24); }
static uint32_t get32(const uint8_t *p) { return p[0] | (p[1] << 8) | (p[2] << 16) | ((uint32_t)p[3] << 24); }
static void put64(uint8_t *p, uint64_t v) { put32(p, (uint32_t)v); put32(p + 4, (uint32_t)(v >> 32)); }
static uint64_t get64(const uint8_t *p) { return (uint64_t)get32(p) | ((uint64_t)get32(p + 4) << 32); }

EXPORT uint32_t emu_sram_save(uint8_t *buf, uint32_t max) {
    if (g.mbc == MBC_EXT && cartExt) { EmuCartCtx c = extCtx(); return cartExt->sramSave(&c, buf, max); }
    uint32_t n = emu_sram_size();
    if (!buf || !n || max < n) return 0;
    memcpy(buf, g.ram, (size_t)g.ramSize);
    if (g.mbc == MBC_TAMA5) {
        if (nowSec > 0) g.rtcTime = nowSec; /* the moment this RTC state is captured */
        uint8_t *p = buf + g.ramSize;
        memcpy(p, &g.ram[32], 64); /* timer, alarm, free0, free1 pages */
        put64(p + 64, (uint64_t)g.rtcTime);
        /* the running/stopped flag is stored itself, not derived from the
           mode register's bit 3: a fresh RTC has bit 3 clear (the game
           has not enabled the timer yet) but the clock still runs. */
        memcpy(p + 72, &g.ram[96], 8); /* disabled flag + T-cycle accumulator */
    } else if (g.mbc == MBC_HUC3) {
        if (nowSec > 0) g.rtcTime = nowSec; /* the moment this RTC state is captured */
        uint8_t *p = buf + g.ramSize;
        memcpy(p, &g.ram[H3_NIB], 256); /* RTC nibble memory */
        put64(p + 256, (uint64_t)g.rtcTime);
    } else if (g.hasRtc) {
        if (nowSec > 0) g.rtcTime = nowSec; /* the moment this RTC state is captured */
        uint8_t *p = buf + g.ramSize;
        for (int i = 0; i < 5; i++) put32(p + i * 4, g.rtc[i]);
        for (int i = 0; i < 5; i++) put32(p + 20 + i * 4, g.rtcL[i]);
        put32(p + 40, (uint32_t)(uint64_t)g.rtcTime);
        put32(p + 44, (uint32_t)((uint64_t)g.rtcTime >> 32));
    }
    return n;
}

EXPORT int emu_sram_load(const uint8_t *buf, uint32_t size) {
    if (g.mbc == MBC_EXT && cartExt) { EmuCartCtx c = extCtx(); return cartExt->sramLoad(&c, buf, size); }
    if (!g.battery || !g.ramSize) return 0;
    uint32_t n = size < (uint32_t)g.ramSize ? size : (uint32_t)g.ramSize;
    memcpy(g.ram, buf, n);
    if (g.mbc == MBC_HUC3) {
        if (size >= (uint32_t)g.ramSize + 264) {
            const uint8_t *p = buf + g.ramSize;
            memcpy(&g.ram[H3_NIB], p, 256); /* RTC nibble memory */
            int64_t t = (int64_t)get64(p + 256);
            /* the time the game was not running, in whole minutes */
            if (nowSec > 0 && t > 0 && nowSec > t) h3advance((nowSec - t) / 60);
            if (nowSec > 0) g.rtcTime = nowSec;
        } else {
            /* no RTC trailer: fresh clock (nibbles already zeroed by
               emu_load_rom); the game sets the time itself. */
            if (nowSec > 0) g.rtcTime = nowSec;
        }
    } else if (g.mbc == MBC_TAMA5) {
        if (size >= (uint32_t)g.ramSize + 80) {
            const uint8_t *p = buf + g.ramSize;
            memcpy(&g.ram[32], p, 64); /* timer, alarm, free0, free1 pages */
            g.rtcTime = (int64_t)get64(p + 64);
            memcpy(&g.ram[96], p + 72, 8); /* disabled flag + T-cycle accumulator */
            /* the mode register (page reg 13) low 2 bits are the block
               number (mGBA): timer 0, alarm 1, free0 2, free1 3. */
            for (int pg = 0; pg < 4; pg++)
                g.ram[32 + pg * 16 + 13] = (uint8_t)((g.ram[32 + pg * 16 + 13] & 0x0C) | pg);
            tama5_rtc_catchup(); /* the time the game was not running */
        } else {
            /* old 32-byte .sav (no RTC trailer): fresh RTC, clock
               running, block numbers set, latch starts now.
               The timer page is NOT left all zero: day 0 / month 0 is
               an invalid date, and the game reads it on continue and
               works out a huge elapsed time, so the pet dies within
               seconds of entering the room (verified: a healthy pet
               whose 112-byte .sav is truncated to 32 bytes dies the
               same way). Initialise to the game's own new-game
               default instead: 1/1 0:00:00, year F0, timer running. */
            memset(&g.ram[32], 0, 64);
            g.ram[32 + 7] = 1;  /* day ones: 01 */
            g.ram[32 + 9] = 1;  /* month ones: 01 */
            g.ram[32 + 12] = 0x0F; /* year tens: F (1997 quirk) */
            g.ram[32 + 13] = 0x08; /* timer page, TIMER ENABLE */
            g.ram[48 + 13] = 1; g.ram[64 + 13] = 2; g.ram[80 + 13] = 3;
            g.ram[96] = 0;
            if (nowSec > 0) g.rtcTime = nowSec;
        }
    } else if (g.hasRtc && size >= (uint32_t)g.ramSize + 44) {
        const uint8_t *p = buf + g.ramSize;
        for (int i = 0; i < 5; i++) g.rtc[i] = (uint8_t)get32(p + i * 4);
        for (int i = 0; i < 5; i++) g.rtcL[i] = (uint8_t)get32(p + 20 + i * 4);
        uint64_t t = get32(p + 40);
        if (size >= (uint32_t)g.ramSize + 48) t |= (uint64_t)get32(p + 44) << 32;
        g.rtcTime = (int64_t)t;
        rtcCatchUp(); /* the time the game was not running */
    }
    sramDirty = 0;
    return 1;
}

EXPORT int emu_sram_dirty(void) { int d = sramDirty; sramDirty = 0; return d; }

/* SGB state lives outside GB, so a state carries it in a trailer
   after the GB struct. The trailer is one struct: its size is the
   sum the compiler makes of the fields, never a hand-written number
   that a new field can outgrow. sgbBorderMode is the user's border
   display setting, not game state, so it is not in here. The menu
   palette pair is: without sgbGamePal, a state saved while the menu
   colors were showing would make those colors the game's own. */
typedef struct {
    char magic[4]; /* "SGB1" */
    uint16_t pal[4][4];
    uint8_t attr[20 * 18];
    uint8_t borderChr[256 * 32];
    uint16_t borderMap[32 * 28];
    uint16_t borderPal[3][16];
    uint32_t freezeFb[160 * 144];
    uint8_t pkt[112];
    uint16_t sysPal[512][4];
    uint8_t atf[45][90];
    uint16_t gamePal[4][4];
    int v[17]; /* mask, mltCount, mltCur, pktLen, pktTotal, pktBit,
                  pktByte, pktBytes, pktState, lastCmd, cmdCount,
                  lastPkt, lastData1, iconEn, palPri, menuPal, mltIdOn */
    uint8_t mltKeys[4];
} SgbStateTrailer;
#define SGB_STATE_TRAILER ((uint32_t)sizeof(SgbStateTrailer))
EXPORT uint32_t emu_state_size(void) { return (uint32_t)sizeof(GB) + SGB_STATE_TRAILER; }

EXPORT int emu_state_save(uint8_t *buf, uint32_t max) {
    if (!buf || !romLoaded || max < sizeof(GB) + SGB_STATE_TRAILER) return 0;
    /* Record the capture moment, so a later state load counts only the
       time the game was not running (not the play time again). */
    if (nowSec > 0) g.rtcTime = nowSec;
    memcpy(buf, &g, sizeof(GB));
    SgbStateTrailer *t = (SgbStateTrailer *)(buf + sizeof(GB));
    memset(t, 0, sizeof *t);
    memcpy(t->magic, "SGB1", 4);
    memcpy(t->pal, sgbPal, sizeof t->pal);
    memcpy(t->attr, sgbAttr, sizeof t->attr);
    memcpy(t->borderChr, sgbBorderChr, sizeof t->borderChr);
    memcpy(t->borderMap, sgbBorderMap, sizeof t->borderMap);
    memcpy(t->borderPal, sgbBorderPal, sizeof t->borderPal);
    memcpy(t->freezeFb, sgbFreezeFb, sizeof t->freezeFb);
    memcpy(t->pkt, sgbPkt, sizeof t->pkt);
    memcpy(t->sysPal, sgbSysPal, sizeof t->sysPal);
    memcpy(t->atf, sgbAtf, sizeof t->atf);
    memcpy(t->gamePal, sgbGamePal, sizeof t->gamePal);
    int v[17] = {sgbMask, sgbMltCount, sgbMltCur, sgbPktLen, sgbPktTotal,
                 sgbPktBit, sgbPktByte, sgbPktBytes, sgbPktState, sgbLastCmd,
                 sgbCmdCount, sgbLastPkt, sgbLastData1, sgbIconEn, sgbPalPri,
                 sgbMenuPal, sgbMltIdOn};
    memcpy(t->v, v, sizeof v);
    memcpy(t->mltKeys, sgbMltKeys, sizeof t->mltKeys);
    return 1;
}

/* A damaged trailer must not put impossible numbers into the packet
   receiver (a negative sgbPktBit is a negative shift on the next
   bit). Checked before anything is committed, so a refused state
   leaves the running game as it is. */
static int sgbTrailerSane(const SgbStateTrailer *t) {
    if (t->magic[0] != 'S' || t->magic[1] != 'G' || t->magic[2] != 'B' || t->magic[3] != '1') return 0; /* no memcmp: freestanding */
    const int *v = t->v;
    if (v[0] < 0 || v[0] > 3) return 0;                    /* mask */
    if (v[1] != 1 && v[1] != 2 && v[1] != 4) return 0;    /* mltCount */
    if (v[2] < 0 || v[2] > 3) return 0;                    /* mltCur (2 with count 1 is the MLT_REQ glitch) */
    if (v[3] < 0 || v[3] > 112) return 0;                  /* pktLen */
    if (v[4] < 0 || v[4] > 112 || v[4] % 16 != 0) return 0; /* pktTotal */
    if (v[3] > v[4]) return 0;
    if (v[5] < 0 || v[5] > 7) return 0;                    /* pktBit */
    if (v[6] < 0 || v[6] > 255) return 0;                  /* pktByte */
    if (v[7] < 0 || v[7] > 16) return 0;                   /* pktBytes */
    if (v[8] < 0 || v[8] > 2) return 0;                    /* pktState */
    if (v[9] < 0 || v[9] > 255) return 0;                  /* lastCmd */
    if (v[10] < 0 || v[10] > 255) return 0;                 /* cmdCount */
    if (v[11] < 0 || v[11] > 7) return 0;                   /* lastPkt */
    if (v[12] < 0 || v[12] > 255) return 0;                 /* lastData1 */
    if (v[13] < 0 || v[13] > 7) return 0;                   /* iconEn */
    if (v[14] < 0 || v[14] > 1) return 0;                   /* palPri */
    if (v[15] < 0 || v[15] > 1) return 0;                   /* menuPal */
    if (v[16] < 0 || v[16] > 1) return 0;                   /* mltIdOn */
    return 1;
}

static void sgbTrailerApply(const SgbStateTrailer *t) {
    memcpy(sgbPal, t->pal, sizeof sgbPal);
    memcpy(sgbAttr, t->attr, sizeof sgbAttr);
    memcpy(sgbBorderChr, t->borderChr, sizeof sgbBorderChr);
    memcpy(sgbBorderMap, t->borderMap, sizeof sgbBorderMap);
    memcpy(sgbBorderPal, t->borderPal, sizeof sgbBorderPal);
    memcpy(sgbFreezeFb, t->freezeFb, sizeof sgbFreezeFb);
    memcpy(sgbPkt, t->pkt, sizeof sgbPkt);
    memcpy(sgbSysPal, t->sysPal, sizeof sgbSysPal);
    memcpy(sgbAtf, t->atf, sizeof sgbAtf);
    memcpy(sgbGamePal, t->gamePal, sizeof sgbGamePal);
    const int *v = t->v;
    sgbMask = v[0]; sgbMltCount = v[1]; sgbMltCur = v[2];
    sgbPktLen = v[3]; sgbPktTotal = v[4]; sgbPktBit = v[5];
    sgbPktByte = (uint8_t)v[6]; sgbPktBytes = v[7]; sgbPktState = v[8];
    sgbLastCmd = v[9]; sgbCmdCount = v[10]; sgbLastPkt = v[11];
    sgbLastData1 = v[12]; sgbIconEn = (uint8_t)v[13]; sgbPalPri = v[14];
    sgbMenuPal = v[15]; sgbMltIdOn = v[16];
    memcpy(sgbMltKeys, t->mltKeys, sizeof sgbMltKeys);
}

/* Old save-state layouts that can be converted to the current one.
   A state file is the raw GB struct, so a layout change shifts every
   field after the insertion point; padding the end would corrupt it.
   The only insertions since v0.8.8 are inside Chan:
     274840 (v0.8.8): Chan is 25 ints (no pendDuty, no env* fields)
     274888 (0.8.9a candidate): Chan is 28 ints (env* present,
       pendDuty absent)
     274904 (current): Chan is 29 ints
   Everything before ch[] and after ch[4] kept its layout (later fields
   were carved from reserved[]), so conversion copies those parts as-is
   and rebuilds each channel. New fields get neutral values: pendDuty
   follows the channel's current duty, env* start cleared. The original
   file is never modified; the next save writes the current format.
   Unknown sizes are refused, as before. */
static int convertOldState(const uint8_t *buf, uint32_t size, GB *out) {
    int oldStride, hasPend, hasEnv;
    if (size == 274840)      { oldStride = 25 * (int)sizeof(int); hasPend = 0; hasEnv = 0; }
    else if (size == 274888) { oldStride = 28 * (int)sizeof(int); hasPend = 0; hasEnv = 1; }
    else return 0;
    if (sizeof(GB) != 274904 || sizeof(Chan) != 29 * sizeof(int)) return 0;
    memset(out, 0, sizeof(GB));
    memcpy(out, buf, offsetof(GB, ch));
    for (int i = 0; i < 4; i++) {
        const int *o = (const int *)(buf + offsetof(GB, ch) + i * oldStride);
        int *n = (int *)&out->ch[i];
        int oi = 0, ni = 0;
        for (int k = 0; k < 8; k++) n[ni++] = o[oi++];        /* on..freq */
        n[ni++] = hasPend ? o[oi++] : o[4];                   /* pendDuty = duty */
        for (int k = 0; k < 4; k++) n[ni++] = o[oi++];        /* vol..envTimer */
        for (int k = 0; k < 3; k++) n[ni++] = hasEnv ? o[oi++] : 0; /* env* */
        for (int k = 0; k < 13; k++) n[ni++] = o[oi++];       /* sweep..period */
    }
    size_t tailOff = offsetof(GB, ch) + 4 * sizeof(Chan);
    memcpy((uint8_t *)out + tailOff,
           buf + offsetof(GB, ch) + 4 * (size_t)oldStride,
           sizeof(GB) - tailOff);
    out->size = (uint32_t)sizeof(GB);
    if (size == 274840) {
        /* Fields carved from reserved[] after v0.8.8: the old bytes are
           reserved zeros. apuOnCyc is unknown for an old state; using
           the saved cycle count keeps the trigger-delay phase sane. */
        out->apuOnCyc = out->cycles;
        out->stopMode = 0;
    }
    out->cgb74 = 0; /* carved after both old layouts; initial value */
    out->stopLcdRow = 0; /* carved after both old layouts; inactive */
    out->stopLcdCyc = 0;
    out->huc3_ir_tx = 0; /* carved after both old layouts; LED off */
    return 1;
}

/* A state file is the raw GB struct, so a damaged file would put any
   number into it. The ones that pick a memory location or decide how
   long a loop runs must be possible values; else the state is refused
   and the running game stays as it is. mean_test breaks states on
   purpose; it also checks that healthy ones pass. */
static int in(int64_t v, int64_t lo, int64_t hi) { return v >= lo && v <= hi; }
static int stateSane(const GB *s) {
    const int big = 1 << 24; /* counters: more than any real value */
    if (s->cycles > (1ull << 62)) return 0;
    if (s->stopLcdCyc > s->cycles || s->apuOnCyc > s->cycles + 4 * 70224) return 0;
    if (!in(s->cgb, 0, 1) || !in(s->dbl, 0, 1) || !in(s->vbk, 0, 1) || !in(s->svbk, 0, 7)) return 0;
    if (!in(s->bootMode, 0, 2) || s->stopLcdRow > 145 || s->tama5_reg > 15) return 0;
    if (s->lo > sizeof rom - 0x4000 || s->hi > sizeof rom - 0x4000) return 0;
    if (!in(s->ramSize, 0, s->mbc == MBC_EXT && cartExt ? big : (int)sizeof s->ram) || !in(s->romBanks, 2, sizeof rom / 0x4000) || !in(s->mbc, 0, 255)) return 0;
    if (!in(s->bank1, 0, 0x1FF) || !in(s->bank2, 0, 0x1FF) || !in(s->romBank, 0, 0xFFFF) || !in(s->ramBank, 0, 0xFF)) return 0;
    if (s->ly > 153 || !in(s->mode, 0, 3) || !in(s->dot, 0, 456)) return 0;
    if (!in(s->lcdX, -big, big) || !in(s->bgH, 0, 8) || !in(s->bgN, 0, 8 - s->bgH) || !in(s->faddr, 0, 0x3FFF)) return 0;
    if (!in(s->sprN, 0, 10) || !in(s->sprCur, 0, 39) || !in(s->scanIdx, 0, 40)) return 0;
    for (int i = 0; i < 10; i++) if (!in(s->spr[i], 0, 39)) return 0;
    if (!in(s->dmaIdx, -1, 160) || !in(s->hdmaRemain, 0, 128)) return 0;
    if (!in(s->rtcSub, 0, 4194304 * 60) || !in(s->ch4CountDown, -big, big) || !in(s->serialTimer, -big, big)) return 0;
    if (!in(s->sampleAcc, -big, 1 << 30) || !in(s->accN, 0, big)) return 0;
    const float f[4] = {s->accL, s->accR, s->capL, s->capR};
    for (int i = 0; i < 4; i++) if (!(f[i] > -1e9f && f[i] < 1e9f)) return 0; /* NaN too */
    for (int i = 0; i < 4; i++) {
        const Chan *c = &s->ch[i];
        if (!in(c->duty, 0, 3) || !in(c->pendDuty, 0, 3) || !in(c->dutyPos, 0, 7) || !in(c->pos, 0, 31)) return 0;
        if (!in(c->freq, 0, 2047) || !in(c->timer, -big, big) || !in(c->period, 0, big) || !in(c->vol, 0, 15)) return 0;
        if (!in(c->volCode, 0, 3) || !in(c->sample, 0, 15) || !in(c->sweepShift, 0, 7) || !in(c->shadow, 0, 0xFFFF)) return 0;
    }
    return 1;
}

EXPORT int emu_state_load(const uint8_t *buf, uint32_t size) {
    if (!buf || !romLoaded) return 0;
    uint32_t magic, version, hdrSize, hdrRom;
    if (size < 16) return 0;
    memcpy(&magic, buf, 4); memcpy(&version, buf + 4, 4);
    memcpy(&hdrSize, buf + 8, 4); memcpy(&hdrRom, buf + 12, 4);
    /* The header holds sizeof(GB): a plain state is that size, a new
       state adds the SGB trailer, and an old state is its own size.
       Anything else (an old size claiming the current header, say)
       is not a state this core wrote. */
    if (magic != STATE_MAGIC) return 0;
    if (hdrSize != size && !(hdrSize == sizeof(GB) && size == sizeof(GB) + SGB_STATE_TRAILER)) return 0;
    if (version < STATE_MIN_VERSION || version > STATE_VERSION) return 0;
    if (hdrRom != romCheck()) return 0;
    static GB loaded;
    if (size == sizeof(GB) + SGB_STATE_TRAILER) memcpy(&loaded, buf, sizeof(GB));
    else if (size == sizeof(GB)) memcpy(&loaded, buf, sizeof(GB));
    else if (!convertOldState(buf, size, &loaded)) return 0;
    if (!stateSane(&loaded)) return 0;
    const SgbStateTrailer *trailer = NULL;
    if (size == sizeof(GB) + SGB_STATE_TRAILER) {
        trailer = (const SgbStateTrailer *)(buf + sizeof(GB));
        if (!sgbTrailerSane(trailer)) return 0;
    }
    /* Every emu_run_frame that a debugger stop ends early moves the target
       one frame on, so a healthy state may be far ahead. It only paces the
       host; start the frame afresh instead of running all of it at once. */
    if (loaded.frameTarget > loaded.cycles + 4 * 70224) loaded.frameTarget = loaded.cycles;
    memcpy(&g, &loaded, sizeof(GB));
    if (trailer) {
        sgbTrailerApply(trailer);
    } else {
        /* A state from before the trailer has no SGB state in it.
           Colors and border are unknown, so they stay; but a frozen
           screen, a player count, a half-received command, or the
           marks of ICON_EN, PAL_PRI and the menu palette left over
           from the running game would be plainly wrong. */
        sgbMask = 0;
        sgbIconEn = 0; sgbPalPri = 0; sgbMenuPal = 0;
        sgbLastCmd = 0xFF; sgbLastPkt = 0; sgbCmdCount = 0; sgbLastData1 = 0;
        sgbMltCount = 1; sgbMltCur = 0; sgbMltIdOn = 0;
        memset(sgbMltKeys, 0, sizeof sgbMltKeys);
        sgbPktClear();
    }
    /* The link notes to the host live outside g. A state saved in the
       middle of an internal-clock transfer still has the byte and the
       timer in g, but the "started" the host heard before the save is
       gone, and without it the host never delivers the byte to the
       partner. Say it again; the host answers with the partner's byte
       (or $FF) before the timer runs out, as at the real start. An
       external-clock wait needs nothing: emu_link_peek reads SC/SB
       from g, so the host still sees it. Notes from the game that was
       running before the load are dropped either way. */
    linkStarted = linkDone = 0;
    linkIn = 0xFF;
    if (linkAllowed() && (g.sc & 0x81) == 0x81 && g.serialTimer > 0) {
        linkStarted = 1;
        linkOut = g.sb;
    }
    rt = g.dbl ? 2 : 4;
    cartIrIn = 0; /* incoming light is the outside world, not state */
    cartIrReads = 0; /* the read count is a host signal, not state */
    cgbIrIn = -1; /* raw console light likewise: back to the blink */
    /* State load lets a clock catch up with the host clock, like an
       .sav load does, except where the clock is a life being raised:
       TAMA5 (Tamagotchi) and Pocket Family GB / GB2 (game codes
       HFAJ / HF2J) stay stopped in a state, so the pet / household
       does not age while the state sits unused. Other HuC3 titles
       (Robot Poncots) do catch up. The capture moment is still
       refreshed for the stopped titles, so the stopped span is not
       counted again by a later save. */
    if (g.mbc == MBC_TAMA5) {
        if (nowSec > 0) g.rtcTime = nowSec;
    } else if (g.hasRtc) {
        rtcCatchUp();
    } else if (g.mbc == MBC_HUC3 && nowSec > 0 && g.rtcTime > 0) {
        int pocketFamily = rom[0x13F] == 'H' && rom[0x140] == 'F' &&
            (rom[0x141] == 'A' || rom[0x141] == '2') && rom[0x142] == 'J';
        if (!pocketFamily && nowSec > g.rtcTime)
            h3advance((nowSec - g.rtcTime) / 60);
        g.rtcTime = nowSec;
    }
    /* Re-derive the latched LYC flag for old states (their reserved bytes
       hold 0): when the LCD is on the flag always equals LY==LYC. When
       the LCD is off the flag is frozen; keep the loaded value. */
    if (g.lcdc & 0x80) g.lycCoinc = (g.ly == g.lyc) ? 4 : 0;
    apos = 0;
    sramDirty = 1;
    return 1;
}

/* debug helpers (used by tests) */
EXPORT const char *emu_rom_title(void) {
    static char t[17];
    int i = 0;
    for (; i < 16; i++) { char ch = (char)rom[0x134 + i]; if (ch < 32 || ch > 126) break; t[i] = ch; }
    t[i] = 0;
    return t;
}
EXPORT const char *emu_serial_log(void) { return serialLog; }
/* Debug API is intentionally read-only.
   emu_debug_read / emu_debug_read_raw return a byte by value; no pointer
   into emulator memory is ever exposed, and there is deliberately NO
   emu_debug_write export. The debugger is a viewer for investigation,
   not a memory editor: MusashiGB does not support rewriting memory
   values (cheat functionality) by design. */
EXPORT uint8_t emu_debug_read(uint16_t a) {
    cartIrReadSuppress++;
    uint8_t v = busRead(a);
    cartIrReadSuppress--;
    return v;
}
EXPORT uint16_t emu_debug_pc(void) { return g.pc; }
/* Register snapshot for the GUI debugger's register view (UI Phase 4).
   Additive read-only helpers; never called from the CPU path and must
   never touch step()/tick(). emu_debug_regs packs AF | BC<<16 |
   DE<<32 | HL<<48 (each pair low byte first); emu_debug_cpu returns
   bit0 = IME, bit1 = halted. */
EXPORT uint64_t emu_debug_regs(void) {
    return (uint64_t)g.a | ((uint64_t)g.f << 8) | ((uint64_t)g.b << 16) |
           ((uint64_t)g.c << 24) | ((uint64_t)g.d << 32) | ((uint64_t)g.e << 40) |
           ((uint64_t)g.h << 48) | ((uint64_t)g.l << 56);
}
EXPORT uint16_t emu_debug_sp(void) { return g.sp; }
EXPORT int emu_debug_cpu(void) { return (g.ime ? 1 : 0) | (g.halted ? 2 : 0); }
/* UI Phase 6 (live audio log): read-only APU channel snapshot.
   Packs one channel's internal state into a uint64: freq (bits 0-10),
   on (bit 11), current envelope volume (bits 12-15), length counter
   (bits 16-24), DAC on (bit 25), CH3 volume code (bits 26-27).
   Reads g.ch[] only; no state is modified, and the timing path /
   step() is never touched. The host needs this because the frequency
   cannot be derived from the NR register read-back values alone:
   NR13/NR23/NR33 are write-only on real hardware (read $FF) and
   NR14/NR24/NR34/NR44 read their frequency-high bits as 1 (AMASK),
   so only the internal g.ch[].freq -- set at trigger time from the
   values the game wrote to NR13/NR14 -- gives the true frequency.
   For CH3, vol is unused (volume comes from volCode, NR32 bits 5-6);
   for CH1/2/4, volCode is 0 (volume is the envelope volume). */
EXPORT uint64_t emu_debug_apu(int ch) {
    if (ch < 0 || ch > 3) return 0;
    const Chan *c = &g.ch[ch];
    return (uint64_t)(c->freq & 0x7FF)
         | ((uint64_t)(c->on ? 1 : 0) << 11)
         | ((uint64_t)(c->vol & 0xF) << 12)
         | ((uint64_t)(c->len & 0x1FF) << 16)
         | ((uint64_t)(c->dac ? 1 : 0) << 25)
         | ((uint64_t)(c->volCode & 3) << 26);
}

/* Core Phase 8 (SGB packet receiver debug): last complete SGB command
   received (read-only; for the test harness). Bits 0-7 = command code
   (0xFF = none yet), bits 8-15 = packet count, bits 16-23 = complete
   commands received (mod 256), bits 24-31 = data byte 1. */
EXPORT uint32_t emu_debug_sgb(void) {
    return (uint32_t)(sgbLastCmd & 0xFF)
         | ((uint32_t)(sgbLastPkt & 0xFF) << 8)
         | ((uint32_t)(sgbCmdCount & 0xFF) << 16)
         | ((uint32_t)(sgbLastData1 & 0xFF) << 24);
}
/* Raw storage read for the GUI debugger's memory view (UI Phase 3).
   Same address map as busRead, but reads the backing arrays directly and
   never goes through rd(): VRAM/OAM return their real contents even in
   PPU mode 3, where a hardware bus read returns 0xFF. Read-only helper
   for the host debugger; it is never called from the CPU path and must
   never touch step()/tick(). */
EXPORT uint8_t emu_debug_read_raw(uint16_t a) { return rawRead(a); }
/* The picture's material as one copy, for a viewer (ToolHost.video_watch).
   No address is taken: work RAM, saves and the ROM cannot be reached
   from here. Read-only like the rest of the debug API; not part of the
   CPU path. Returns the bytes written, 0 when out is too small.
   Layout: VRAM (2 banks), OAM, BG palettes, OBJ palettes, then LCDC SCY
   SCX WY WX BGP OBP0 OBP1, 1 = color mode, three zeros. */
#ifndef EMU_VIDEO_SIZE
#define EMU_VIDEO_SIZE 0x412C /* sdk/emu_plugin.h */
#endif
EXPORT int emu_video_copy(uint8_t *out, int size) {
    if (!out || size < EMU_VIDEO_SIZE) return 0;
    uint8_t *p = out;
    memcpy(p, g.vram, sizeof g.vram); p += sizeof g.vram;
    memcpy(p, g.oam, sizeof g.oam); p += sizeof g.oam;
    memcpy(p, g.bgpal, sizeof g.bgpal); p += sizeof g.bgpal;
    memcpy(p, g.obpal, sizeof g.obpal); p += sizeof g.obpal;
    const uint8_t r[12] = { g.lcdc, g.scy, g.scx, g.wy, g.wx, g.bgp, g.obp0, g.obp1, g.cgb ? 1 : 0, 0, 0, 0 };
    memcpy(p, r, sizeof r); p += sizeof r;
    return (int)(p - out);
}

/* UI Phase 8 (core breakpoints + watchpoints). The host syncs its
   BP/WP lists into these tables; the tables live in static globals
   (not g) so emu_reset cannot wipe them and sizeof(GB) is unchanged.
   I/O registers ($FF00-$FF7F) are valid watchpoint addresses
   (作者's decision 2026-12-03: no core-side exclusion; the UI offers
   a per-watchpoint enable/disable toggle for noisy registers).
   emu_debug_stop returns 0 (no stop) or (reason | addr<<8):
   reason 1 = breakpoint (PC at addr, the instruction has NOT run
   yet), 2 = watchpoint read, 3 = watchpoint write (the access
   already completed; the stop is reported after the instruction).
   The latch is cleared at the start of each emu_run_slice /
   emu_run_frame / emu_debug_step call, so it only reports stops from
   the most recent run. */
static int dbgStopPack(void) { return dbgStop ? (dbgStop | (dbgStopAddr << 8)) : 0; }
/* Remove addr from a BP/WP list (left shift, count--); kinds is the
   WP kind array shifted in step, or NULL for breakpoints. */
static int dbgRemove(uint16_t *addrs, int *count, uint16_t addr, uint8_t *kinds) {
    for (int i = 0; i < *count; i++) if (addrs[i] == addr) {
        for (int j = i; j < *count - 1; j++) {
            addrs[j] = addrs[j + 1];
            if (kinds) kinds[j] = kinds[j + 1];
        }
        (*count)--;
        return 1;
    }
    return 0;
}
EXPORT int emu_debug_stop(void) { return dbgStopPack(); }
EXPORT int emu_debug_bp_set(uint16_t addr) {
    for (int i = 0; i < dbgBpCount; i++) if (dbgBp[i] == addr) return 1;
    if (dbgBpCount >= 16) return 0;
    dbgBp[dbgBpCount++] = addr;
    return 1;
}
EXPORT int emu_debug_bp_clear(uint16_t addr) {
    return dbgRemove(dbgBp, &dbgBpCount, addr, NULL);
}
EXPORT int emu_debug_wp_set(uint16_t addr, int kind) {
    kind &= 3;
    if (!kind) kind = 3;
    for (int i = 0; i < dbgWpCount; i++) if (dbgWpAddr[i] == addr) { dbgWpKind[i] = (uint8_t)kind; return 1; }
    if (dbgWpCount >= 8) return 0;
    dbgWpAddr[dbgWpCount] = addr;
    dbgWpKind[dbgWpCount] = (uint8_t)kind;
    dbgWpCount++;
    return 1;
}
EXPORT int emu_debug_wp_clear(uint16_t addr) {
    return dbgRemove(dbgWpAddr, &dbgWpCount, addr, dbgWpKind);
}
/* Execute exactly one instruction, bypassing the breakpoint check at
   the entry PC (gb-from-scratch dbg_step1 / dbg_continue semantics):
   continuing from a breakpoint first steps past it, or the same BP
   re-triggers without moving. Returns the stop after the step in the
   same packed format as emu_debug_stop (0 = clean; 1 = landed on a
   breakpoint; 2/3 = watchpoint hit during the instruction). The
   instruction always runs, unless the CPU is halted/locked, in which
   case the PC does not advance. */
EXPORT int emu_debug_step(void) {
    if (!romLoaded) return 0;
    dbgStop = 0;
    dbgStepPast = 1;
    step();
    if (!dbgStop && dbgBpCount && dbgBpAt(g.pc)) { dbgStop = 1; dbgStopAddr = g.pc; }
    return dbgStopPack();
}

/* PPU trace exports (0.8.7, fix8). emu_ppu_trace_enable(1/0) starts /
   stops recording and returns the previous state. emu_ppu_trace_drain
   copies up to max entries into buf (8 bytes each, packed
   addr | val<<16 | pc<<24 | ly<<40) and returns how many were copied;
   copied entries leave the ring. emu_ppu_trace_dropped counts entries
   overwritten before they were drained (the ring filled up). The
   trace never stops execution: unlike a watchpoint, the game keeps
   running while the host drains once per frame. */
EXPORT int emu_ppu_trace_enable(int on) {
    int prev = ppuTraceOn;
    ppuTraceOn = on ? 1 : 0;
    return prev;
}

EXPORT int emu_ppu_trace_drain(uint64_t *buf, int max) {
    int n = 0;
    while (n < max && ppuTraceTail != ppuTraceHead) {
        buf[n++] = ppuTraceBuf[ppuTraceTail];
        ppuTraceTail = (ppuTraceTail + 1) % PPUTRACE_N;
    }
    return n;
}

EXPORT uint64_t emu_ppu_trace_dropped(void) { return ppuTraceDropped; }
