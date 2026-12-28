/*
 * MusashiGB plugin API v1
 *
 * An emulation core is a Windows x64 DLL placed in the "plugins" folder next to MusashiGB.exe.
 * MusashiGB loads every *.dll there, keeps the ones whose emu_api_version() returns 1,
 * and picks a plugin for a ROM by its file extension (emu_extensions()).
 *
 * All functions use the C calling convention and must be exported by name.
 * The host calls everything from a single thread. One ROM is loaded at a time.
 * Pointers returned by the plugin must stay valid until the next call into the plugin.
 *
 * Buttons bitmask for emu_set_input:
 *   bit0 Right, bit1 Left, bit2 Up, bit3 Down, bit4 A, bit5 B, bit6 Select, bit7 Start
 *
 * Build example (from Linux/macOS/Windows with clang + lld, no C runtime needed):
 *   clang --target=x86_64-pc-windows-msvc -O2 -ffreestanding -nostdlib -fuse-ld=lld -shared \
 *         -Wl,/entry:_DllMainCRTStartup -o myplugin.dll myplugin.c
 * or with MSVC:  cl /O2 /LD myplugin.c
 */
#ifndef EMU_PLUGIN_H
#define EMU_PLUGIN_H
#include <stdint.h>

#define EMU_API __declspec(dllexport)

/* ---- required ---- */
EMU_API int         emu_api_version(void);   /* must return 1 */
EMU_API const char *emu_name(void);          /* e.g. "Game Boy (DMG)" (UTF-8) */
EMU_API const char *emu_extensions(void);    /* e.g. "gb;gbc" (no dots, ';'-separated) */
EMU_API int         emu_width(void);         /* framebuffer width in pixels */
EMU_API int         emu_height(void);        /* framebuffer height in pixels */
EMU_API int         emu_load_rom(const uint8_t *data, uint32_t size); /* copy data; 1 = ok, 0 = error */
EMU_API void        emu_run_frame(void);     /* emulate exactly one video frame */
EMU_API const uint32_t *emu_framebuffer(void); /* width*height pixels, 0x00RRGGBB, row-major */

/* ---- optional (the host checks for each one) ---- */
EMU_API int      emu_fps_milli(void);                   /* refresh rate * 1000, e.g. 59727 */
EMU_API void     emu_reset(void);
EMU_API void     emu_set_input(uint32_t buttons);
EMU_API void     emu_set_time(int64_t unix_seconds);    /* wall clock for RTC cartridges */
EMU_API void     emu_set_palette(const uint32_t *rgb4); /* 4 colours, lightest first */
EMU_API void     emu_set_sgb_palette(const uint32_t *rgb4); /* fix24 (0.8.7.1): apply the menu palette to the SGB display; no-op outside SGB mode */
EMU_API void     emu_set_sgb_border_mode(int mode);   /* fix25 (0.8.7.2): SGB border source, 0 = game's border (default), 1 = original MusashiGB border */
EMU_API int      emu_get_sgb_border_mode(void);       /* fix25 (0.8.7.2): current SGB border mode */
EMU_API int      emu_set_option(const char *key, int value); /* 1 = handled; gb.dll: "color_correction", "pop_reduction", "force_dmg" */
EMU_API int      emu_is_color(void);                    /* 1 if the loaded ROM runs in colour mode */

EMU_API void     emu_set_audio_rate(int hz);            /* host uses 48000 */
EMU_API int      emu_audio_read(int16_t *out, int max_frames); /* interleaved stereo; returns frames */

EMU_API uint32_t emu_sram_size(void);                   /* 0 if the cartridge has no battery */
EMU_API uint32_t emu_sram_save(uint8_t *buf, uint32_t max); /* returns bytes written */
EMU_API int      emu_sram_load(const uint8_t *buf, uint32_t size);
EMU_API int      emu_sram_dirty(void);                  /* 1 if SRAM changed since last call */

EMU_API uint32_t emu_state_size(void);
EMU_API int      emu_state_save(uint8_t *buf, uint32_t max);       /* 1 = ok */
EMU_API int      emu_state_load(const uint8_t *buf, uint32_t size); /* 1 = ok, 0 = rejected */

/* ---- optional: link cable (host runs two instances in lockstep) ---- */
EMU_API void     emu_link_enable(int on);
EMU_API int      emu_run_slice(int tcycles);   /* bit0 transfer started (byte in bits 8-15), bit1 transfer done;
                                                  tcycles == 0 runs nothing, only reports (and clears) a waiting note */
EMU_API int      emu_link_peek(void);          /* SB | 0x100 if waiting on the external clock */
EMU_API void     emu_link_set_in(int byte);    /* byte this instance receives for its current transfer */
EMU_API void     emu_link_receive(int byte);   /* partner finished sending: deliver to this instance */
EMU_API int      emu_rumble_active(void);       /* 1 = MBC5 rumble motor on (rumble cart only), 0 = off; read-only */
EMU_API int      emu_load_bootrom(const uint8_t *data, uint32_t size); /* 256 = DMG, 2304 = CGB */

/* ---- optional: the picture's material, for a viewer ----
 * One read-only copy: VRAM (0x4000, two banks), OAM (0xA0), BG and OBJ
 * palettes (64 + 64), LCDC SCY SCX WY WX BGP OBP0 OBP1, 1 = color mode,
 * three zeros. Returns EMU_VIDEO_SIZE, or 0 when size is smaller. */
#define EMU_VIDEO_SIZE 0x412C
EMU_API int      emu_video_copy(uint8_t *out, int size);

/* ---- optional: infrared light ----
 * Two separate ports. emu_set_ir is the CGB console port ($FF56): the
 * host passes on/off and the core blinks at 38 kHz. The emu_ir_* trio
 * is the cartridge port (HuC1/HuC3): the host supplies the partner's
 * light as-is and reads the cartridge LED; any conversation protocol
 * is the host's. A host checks for the trio and hides its IR action
 * when absent. Incoming cartridge light starts unseen and returns to
 * unseen on reset and state load; it is not part of a save state.
 * The emu_cgb_ir_* trio is the same raw-light shape for the console
 * port: while a raw value is set it wins over the emu_set_ir blink
 * (never mixed), a negative light releases it back to the blink,
 * and the game sees it only while $FF56 bits 7-6 are both 1 (never
 * in DMG mode, where light_out is always 0). Raw console light is
 * likewise outside the save state and released on reset/state load. */
EMU_API void     emu_set_ir(int on);            /* CGB console IR remote held (1) / released (0) */
EMU_API void     emu_ir_in(int light);          /* partner light seen by HuC1/HuC3 reads (1 = seen) */
EMU_API int      emu_ir_out(void);              /* 1 while the game holds the cartridge LED on, else 0 */
EMU_API uint32_t emu_ir_reads(void);            /* total cartridge IR register reads since reset/state
                                                   load; compare successive values (unsigned difference)
                                                   to notice a game polling infrared. Reading does not
                                                   clear it. $FF56 and debugger reads are not counted. */
EMU_API void     emu_cgb_ir_in(int light);      /* partner light seen by $FF56 bit 1, as-is (1 = seen,
                                                   0 = dark, negative = release back to emu_set_ir) */
EMU_API int      emu_cgb_ir_out(void);          /* $FF56 bit 0: the light the game is trying to send
                                                   (always 0 in DMG mode) */
EMU_API int      emu_cgb_ir_run(int max_tcycles, int light_in, int *light_out);
                                                /* emu_ir_run's contract for $FF56: run with light_in
                                                   showing until bit 0 changes or max_tcycles elapse */
EMU_API int      emu_ir_run(int max_tcycles, int light_in, int *light_out);
                                                /* run with light_in showing until the LED changes or
                                                   max_tcycles elapse; returns T-cycles actually run
                                                   (4.194304 MHz base rate; can exceed max_tcycles by
                                                   a few, an instruction cannot stop half way) and
                                                   stores the LED state in *light_out when given.
                                                   A debugger stop ends it early, possibly at 0. */

/* ---- optional: debugger (read-only; the host-side live debugger) ---- */
EMU_API uint16_t emu_debug_pc(void);            /* current program counter */
EMU_API uint8_t  emu_debug_read(uint16_t a);    /* bus-mapped read */
EMU_API uint8_t  emu_debug_read_raw(uint16_t a); /* raw backing-array read: VRAM/OAM keep their real contents even in PPU mode 3 (where a bus read returns 0xFF); this is what the memory view uses */
EMU_API uint64_t emu_debug_regs(void);          /* AF | BC<<16 | DE<<32 | HL<<48 (register view) */
EMU_API uint16_t emu_debug_sp(void);            /* stack pointer */
EMU_API int      emu_debug_cpu(void);           /* bit0 = IME, bit1 = halted */
EMU_API uint64_t emu_debug_apu(int ch);         /* APU channel snapshot (live audio log): freq bits 0-10, on bit 11, envelope volume bits 12-15, length bits 16-24, DAC bit 25, CH3 volume code bits 26-27 */
EMU_API uint32_t emu_debug_sgb(void);           /* last SGB command received (packet receiver debug): command bits 0-7 (0xFF = none), packet count bits 8-15, complete commands (mod 256) bits 16-23, data byte 1 bits 24-31 */
EMU_API const char *emu_serial_log(void);       /* serial output log so far (NUL-terminated) */

/* ---- optional: debugger, core breakpoints + watchpoints (UI Phase 8) ---- */
EMU_API int      emu_debug_stop(void);          /* 0 = no stop, else (reason | addr<<8): 1 = breakpoint (PC at addr, instruction not yet run), 2 = watchpoint read, 3 = watchpoint write (the access already completed) */
EMU_API int      emu_debug_bp_set(uint16_t addr);   /* 1 = added (or already set), 0 = table full (max 16) */
EMU_API int      emu_debug_bp_clear(uint16_t addr); /* 1 = removed, 0 = not found */
EMU_API int      emu_debug_wp_set(uint16_t addr, int kind); /* kind bit0 = read, bit1 = write (0 = both); 1 = added/updated, 0 = table full (max 8) */
EMU_API int      emu_debug_wp_clear(uint16_t addr); /* 1 = removed, 0 = not found */
EMU_API int      emu_debug_step(void);          /* execute exactly one instruction, bypassing the breakpoint check at the entry PC (step past a breakpoint); returns the stop after the step in the same packed format as emu_debug_stop */

#endif
