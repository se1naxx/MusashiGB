/*
 * cart_template.c -- the smallest useful MusashiGB cartridge extension (cart API v1).
 *
 * Copy this folder, rename the file to cart_<yourname>.c, change CART_TYPE and the
 * mapper code below, and build. Everything a real extension needs is here:
 * banked ROM, banked battery RAM, the save file, and the state rules.
 *
 * The example mapper (made up for teaching, not a real chip):
 *   $0000-1FFF  write $0A = RAM on, anything else = RAM off
 *   $2000-3FFF  ROM bank shown at $4000-7FFF (0-255, bank 0 allowed)
 *   $4000-5FFF  RAM bank shown at $A000-BFFF (0-3)
 *   $A000-BFFF  8 KiB of the 32 KiB battery RAM
 * The .sav file is the 32 KiB RAM as is.
 *
 * Rules (sdk/emu_cart.h):
 *   - No state of your own: no static or global variables that change. Everything that
 *     changes goes in ctx->state (64 bytes, saved in save states) or ctx->ram.
 *   - No libc, no Windows calls, no UI. Plain C only.
 *   - Pointers in ctx are valid only during the call.
 */
#include "emu_cart.h"

#if defined(_WIN32)
#define EXPORT __declspec(dllexport)
/* DLL entry point: nothing to do (no C runtime is linked). */
int __stdcall _DllMainCRTStartup(void *h, unsigned r, void *p) { (void)h; (void)r; (void)p; return 1; }
#else
#define EXPORT __attribute__((visibility("default")))
#endif

/* ---- 1. which cartridge this extension is for ---------------------------------------- */
/* Header byte $0147. Must be a type the core does not handle itself ($EE is unused). */
#define CART_TYPE 0xEE
#define RAM_SIZE  0x8000u  /* 32 KiB; at most ctx->ramCap (128 KiB) */

/* ---- 2. the state: everything that changes, in at most 64 bytes ----------------------- */
/* Bytes only, so the layout is the same with every compiler. Keep a magic byte at the
   front: a state saved before your extension existed (or by another version) has 0 there. */
typedef struct {
    uint8_t magic;     /* STATE_MAGIC once init has run */
    uint8_t version;   /* your own layout version, for later changes */
    uint8_t ramOn;     /* RAM enable */
    uint8_t romBank;   /* 0-255 */
    uint8_t ramBank;   /* 0-3 */
    uint8_t unused[59];
} State;
_Static_assert(sizeof(State) <= EMU_CART_STATE_SIZE, "State must fit in 64 bytes");
#define STATE_MAGIC 0x5A
#define S (*(State *)c->state)

/* ROM offset of a 16 KiB bank, wrapped to the ROM size (a bank past the end mirrors). */
static uint32_t romOff(EmuCartCtx *c, uint32_t bank) {
    uint32_t banks = c->romSize / 0x4000u;
    if (banks < 2) banks = 2;
    return (bank % banks) * 0x4000u;
}

/* ---- 3. the required functions --------------------------------------------------------- */

/* ROM load (resetOnly = 0) or reset (resetOnly = 1). Set the power-on state and the
   banks here. The battery RAM survives a reset; the core loads the .sav after this. */
static void tInit(EmuCartCtx *c, int resetOnly) {
    (void)resetOnly;
    volatile uint8_t *p = c->state;               /* clear the state (no memset: no libc) */
    for (int i = 0; i < EMU_CART_STATE_SIZE; i++) p[i] = 0;
    S.magic = STATE_MAGIC; S.version = 1;
    S.romBank = 1;
    c->setBanks(0, romOff(c, 1));                 /* $0000-3FFF = bank 0, $4000-7FFF = bank 1 */
}

/* CPU write to $0000-7FFF: the mapper registers. */
static void tWrite(EmuCartCtx *c, uint16_t a, uint8_t v) {
    if (a < 0x2000) S.ramOn = (v == 0x0A);
    else if (a < 0x4000) { S.romBank = v; c->setBanks(0, romOff(c, v)); }
    else if (a < 0x6000) S.ramBank = v & 3;
    /* $6000-7FFF: unused here */
}

/* CPU read of $A000-BFFF. */
static uint8_t tRamRead(EmuCartCtx *c, uint16_t a) {
    if (!S.ramOn) return 0xFF;                    /* open bus */
    return c->ram[S.ramBank * 0x2000u + (a & 0x1FFFu)];
}

/* CPU write to $A000-BFFF. Tell the host the save changed (it autosaves). */
static void tRamWrite(EmuCartCtx *c, uint16_t a, uint8_t v) {
    if (!S.ramOn) return;
    c->ram[S.ramBank * 0x2000u + (a & 0x1FFFu)] = v;
    c->setDirty();
}

/* The .sav file: its size, writing it, reading it. */
static uint32_t tSramSize(EmuCartCtx *c) { (void)c; return RAM_SIZE; }
static uint32_t tSramSave(EmuCartCtx *c, uint8_t *buf, uint32_t max) {
    if (max < RAM_SIZE) return 0;
    for (uint32_t i = 0; i < RAM_SIZE; i++) buf[i] = c->ram[i];
    return RAM_SIZE;
}
static int tSramLoad(EmuCartCtx *c, const uint8_t *buf, uint32_t size) {
    uint32_t n = size < RAM_SIZE ? size : RAM_SIZE;   /* a short file loads what it has */
    for (uint32_t i = 0; i < n; i++) c->ram[i] = buf[i];
    return 1;
}

/* ---- 4. optional functions ------------------------------------------------------------- */

/* Debugger read: the same value as tRamRead, but must not change anything. */
static uint8_t tRamPeek(EmuCartCtx *c, uint16_t a) { return tRamRead(c, a); }

/* Not used by this mapper; see the guide for when you need them:
     tick(c, tcycles)  -- emulated time (a clock chip)
     input(c, kind, x, y) -- host input (EMU_CART_INPUT_TILT)
     rumble(c)         -- 1 = motor on */

/* ---- 5. the table and the three exports ----------------------------------------------- */
static const EmuCartApi api = {
    EMU_CART_API_VERSION, sizeof(EmuCartApi),
    tInit, tWrite, tRamRead, tRamWrite, tSramSize, tSramSave, tSramLoad,
    tRamPeek,   /* ramPeek */
    0,          /* tick    */
    0,          /* input   */
    0,          /* rumble  */
    0, 0, 0     /* wantReset / setMap / romRead: appended 2026-12-18,
                   optional; 0 = not provided (see emu_cart.h) */
};

EXPORT uint32_t cart_api_version(void) { return EMU_CART_API_VERSION; }
EXPORT int cart_handles(uint8_t cartType) { return cartType == CART_TYPE; }
EXPORT const EmuCartApi *cart_api(void) { return &api; }
