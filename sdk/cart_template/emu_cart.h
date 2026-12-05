/*
 * emu_cart.h — MusashiGB cartridge extension API, version 1 (0.8.1).
 *
 * A cartridge extension DLL (plugins\cart_*.dll) adds a cartridge type that
 * the core (gb.dll) does not handle itself. The host (MusashiGB.exe) loads the
 * DLL and hands its function table to the core; the core never loads DLLs.
 *
 * Rules
 *  - Built-in types win: the host asks emu_cart_builtin(type) first and only
 *    attaches an extension for a type the core does not handle.
 *  - An extension keeps NO state of its own: everything mutable lives in
 *    ctx->state (64 bytes, part of the core's save state) and ctx->ram (the
 *    core's cartridge RAM). One DLL instance can then serve both link-play
 *    cores, and save states capture the extension for free.
 *  - The table is versioned twice: apiVersion (must equal 1; meaning or order
 *    changed -> 2) and structSize (sizeof(EmuCartApi) the DLL was built with).
 *    Optional entries are only ever appended; the core reads an optional entry
 *    only when structSize covers it, and treats a NULL entry as absent.
 *  - Extensions are freestanding like the core: no libc, no OS calls, no UI.
 *    Input (tilt) arrives through emu_cart_input; the host owns devices.
 */
#ifndef EMU_CART_H
#define EMU_CART_H
#include <stdint.h>
#include <stddef.h>

#define EMU_CART_API_VERSION 1
#define EMU_CART_STATE_SIZE 64

/* input kinds for emu_cart_input / EmuCartApi.input */
#define EMU_CART_INPUT_TILT 1 /* x, y in milli-g, 0 = level; +x = right side down, +y = top away */

/* What the core passes on every call. Pointers stay valid only during the call. */
typedef struct EmuCartCtx {
    uint8_t *state;          /* EMU_CART_STATE_SIZE bytes, saved in save states */
    uint8_t *ram;            /* the core's cartridge RAM */
    uint32_t ramCap;         /* its capacity (0x20000) */
    const uint8_t *rom;      /* ROM image */
    uint32_t romSize;        /* bytes, rounded up to 16 KiB banks */
    int64_t nowSec;          /* host time from emu_set_time (seconds since epoch) */
    void (*setBanks)(uint32_t loOff, uint32_t hiOff); /* ROM offsets shown at $0000-3FFF / $4000-7FFF */
    void (*setDirty)(void);  /* the battery save changed (host autosaves) */
} EmuCartCtx;

typedef struct EmuCartApi {
    uint32_t apiVersion;     /* = EMU_CART_API_VERSION */
    uint32_t structSize;     /* = sizeof(EmuCartApi) as built by the extension */
    /* required */
    void (*init)(EmuCartCtx *c, int resetOnly);              /* ROM load (0) or reset (1); set banks here */
    void (*write)(EmuCartCtx *c, uint16_t a, uint8_t v);      /* CPU write to $0000-7FFF */
    uint8_t (*ramRead)(EmuCartCtx *c, uint16_t a);            /* CPU read of $A000-BFFF */
    void (*ramWrite)(EmuCartCtx *c, uint16_t a, uint8_t v);   /* CPU write to $A000-BFFF */
    uint32_t (*sramSize)(EmuCartCtx *c);                      /* .sav size in bytes, 0 = none */
    uint32_t (*sramSave)(EmuCartCtx *c, uint8_t *buf, uint32_t max);
    int (*sramLoad)(EmuCartCtx *c, const uint8_t *buf, uint32_t size);
    /* optional (append only; may be NULL) */
    uint8_t (*ramPeek)(EmuCartCtx *c, uint16_t a);            /* debugger read, no side effects; NULL -> $FF */
    void (*tick)(EmuCartCtx *c, int tcycles);                 /* emulated time, normal-speed T-cycles */
    void (*input)(EmuCartCtx *c, int kind, int x, int y);
    int (*rumble)(EmuCartCtx *c);                             /* 1 = motor on */
} EmuCartApi;

/* true when the extension's table carries the optional entry `field` */
#define EMU_CART_HAS(api, field) \
    ((api)->structSize >= offsetof(EmuCartApi, field) + sizeof((api)->field) && (api)->field != 0)

/* Exported by an extension DLL */
/*   uint32_t          cart_api_version(void);          -> EMU_CART_API_VERSION   */
/*   int               cart_handles(uint8_t cartType);  -> 1 if it handles $0147  */
/*   const EmuCartApi *cart_api(void);                                            */

/* Exported by the core (gb.dll) */
/*   uint32_t emu_cart_api_version(void);               -> EMU_CART_API_VERSION   */
/*   int      emu_cart_builtin(uint8_t cartType);       -> 1 if the core handles it */
/*   int      emu_cart_attach(const EmuCartApi *api);   -> before emu_load_rom; NULL detaches; 0 = refused */
/*   void     emu_cart_input(int kind, int x, int y);   -> forwarded to api->input */

#endif
