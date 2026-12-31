[Language / 言語] Help (ヘルプ) > Language / 言語 switches between English and 日本語. 日本語の説明: README.txt

MusashiGB v0.9.1a - a plugin-based Game Boy / Game Boy Color emulator (Windows 10/11, 64-bit)
Author: KuroiLoliko (MusashiGBProject) - otayori@kuroiloliko.com
=======================================================================================

Honest to the hardware's quirks.

About save states
  States made with 0.9.1 cannot be opened by older versions. 0.9.1 opens
  the older ones.
  In 0.8.9c, the save state format has changed due to changes in the
  APU internal state (274840 bytes in v0.8.8 to 274904 bytes). Save
  states from older versions are converted to the new format when
  loaded. The original file is not modified; the next save uses the
  new format.

CHIBI AND MUPPI (v0.9.0)
  - This zip contains only the program (MusashiGB.exe) and the core
    (plugins\gb.dll). Cartridge, dumper, Muppi and screen filter plugins
    come from the etc_Plug-in v1.4.0 zip (for MusashiGB 0.9.1). GB Memory
    cartridges, MBC7 (Koro Koro Kirby) and MMM01 (Momotarou Collection 2
    and others) need those plugins.
  - Chibi (dumping only): dumps ROMs and saves with a GBxCart RW v1.3
    (firmware L1).
  - Muppi (writing only): writes games to a Nintendo Power GB Memory
    cartridge, registers them in its menu, deletes, replaces, and writes
    its own menu. It always keeps a backup before writing and reads the
    whole cart back afterwards. If something goes wrong, use Plugins >
    "Restore GB Memory from a backup...". Games registered in the store
    menu get an (M) mark before the name.
  - Dump and write only cartridges you own, for research, backup and play.

MAIN CHANGES IN v0.9.0
  - The release is split: this zip has only the program and gb.dll;
    plugins are in etc_Plug-in.
  - GB Memory cartridges (store menu and Muppi menu) can be played.
  - MMM01 (Momotarou Collection 2 and others) can be played from its menu.
  - Chibi (GBxCart RW v1.3) and Muppi (writing to GB Memory) are supported.
  - Added "Restore GB Memory from a backup...".
  - Checked on real hardware: dumping, restoring from a backup, registering
    in the store menu, replacing with the (M) mark, and playing from the
    menu on a Game Boy Color.
  - Not yet checked on real hardware: deleting/replacing unregistered
    blocks, writing the Muppi menu on a cart with no menu, how MBC2 saves
    are kept.
  - The save state format is unchanged from v0.8.9c.
  See CHANGELOG_EN.txt for details.

MAIN CHANGES IN v0.8.9c
  We planned to release v0.8.9b, but during b's development lock we found a save-state clock problem (loading a state did not let the clock catch up with real time), so we are releasing v0.8.9c with that fixed. b has not been published; the changes planned for b are included in c.
  - Fixed the save-state clock: loading a state now lets the clock
    catch up with real time (for RPGs such as Pokemon). For raising
    games such as Tamagotchi and Pocket Family GB / GB2, the clock
    stays stopped inside a state.
  - The dumper window and its completion dialog now come to the front.
  - Save states from older versions are converted to the new format
    when loaded; the original file is left unchanged.
  - Muppi is not included in this version (writing is not
    available yet).
  - Fine sound timing, power-on initial values, the clock latch, and
    reads during DMA are closer to real hardware. Shootout: 248/264
    (see ACCURACY below).

FOLDERS
  MusashiGB.exe        the program
  plugins\gb.dll   Game Boy / Game Boy Color emulation core (plugin)
  roms\            put your ROMs here (.gb / .gbc / .zip); two self-made check ROMs are included
  saves\           battery saves (.sav, saved automatically)
  states\          save states (slots 1-9)
  bios\            (optional) your own boot ROM dumps (dmg_boot.bin 256 B / cgb_boot.bin 2304 B)
  logs\            log files (musashigb.log and the previous run's musashigb.prev.log)
  config.ini       settings (written on exit)
  sdk\             header for writing plugins
  src\             full source code and build script

LANGUAGE
  Help > Language / 言語 switches between Japanese and English.
  On first start the language follows the Windows display language.

About the name
  MusashiGB is named after Musashi, the author's dog.
  It carries the wish that his name will be remembered for a long time.
  Please do not use this software for harmful purposes.

GETTING STARTED
  1. Put ROMs you dumped yourself into the roms folder.
  2. Start MusashiGB.exe and press Ctrl+O to show or hide the ROM list (left sidebar);
     pick a ROM from the list to open it (or drag & drop a ROM onto the window or the exe).
  If Windows shows "Windows protected your PC", choose "More info" > "Run anyway"
  (the exe is not code-signed). Some antivirus tools may also flag unsigned programs;
  the complete source is included if you prefer to build it yourself.

CONTROLS (defaults, change them in Emulation > Key bindings...)
  D-pad: arrow keys   A: X   B: Z   START: Enter   SELECT: Backspace
  Xbox-style controllers (XInput); right trigger = fast forward
  PS4 controllers (DualShock 4):
  cross = A, circle = B,
  Share = SELECT, Options = START, R2 = fast forward; D-pad and left stick act as the D-pad
  Triangle and square are X and Y of a Super Famicom controller in SGB games
  (they were turbo A and B in earlier versions; turbo has been removed)
  Detected controllers are listed by name in Emulation > Controller settings...;
  click one to assign it to player 1 or player 2 (link play). There is no
  limit on the number of controllers. Assignments are saved by device name,
  so they survive reconnecting even if the number changes.

  Ctrl+O        open ROM            Ctrl+R      reset
  F5 / F7       save / load state   1-9         select state slot
  Ctrl+1-6      window size         F9          cycle filters
  F11/Alt+Enter full screen (Esc)   Tab (hold)  fast forward
  P pause   M mute   F2 switch controlled console during link play
  The ROM list (left sidebar) opens a ROM with a double-click or Enter.
  Pressing Enter on the ROM that is already running no longer reloads it;
  it reaches the game as START instead. Pressing Enter on a different ROM
  opens that ROM as before. Turn pages with the arrow buttons at the bottom
  of the sidebar (or PageUp / PageDown). ROMs are sorted numbers first,
  then alphabet, then Japanese. Pressing Ctrl+O again hides the sidebar.

FEATURES
  - Game Boy and Game Boy Color (colour-compatible black cartridges can also be played
    in monochrome: Emulation > Play colour-compatible cartridges in monochrome)
  - Cartridges: ROM only, MBC1, MBC1M (multi-game collections), MBC2, MBC3 (with clock), MBC30 (Pokemon Crystal JP, 64 KB RAM), MBC5, TAMA5 (Tamagotchi, with clock), HuC1, HuC3 (with clock)
  - Cartridge extensions: put a cart_*.dll in the plugins folder and cartridges of the type
    it handles will run (for types the core does not handle, such as MBC7. MBC7 is not
    built in; the separately distributed cart_mbc7.dll is required)
    The clock on clock cartridges (MBC3 / MBC30 / TAMA5 / HuC3) runs on emulated time while you play
    (sub-second behaviour as on hardware); the time the game was closed is added when it is loaded again
  - Infrared (the GBC infrared port $FF56): emulated as a light sensor only (R key = remote control light).
    In Chee Chai Alien, hold the R key and the light reaches the game
  - Battery saves are written every 3 seconds and on exit (same .sav format as BGB / VBA-M)
  - A save cannot be opened by two MusashiGB instances at once (save lock).
    Only one MusashiGB can run per folder (starting a second one brings the first window forward)
  - Boot logo sequence re-implemented from scratch (no Nintendo code included),
    showing the MusashiGB logo; your own boot ROM in the bios folder is used instead if present
  - Link cable play on one PC: Communication > Start link play (2P). Two screens side by side;
    the keyboard controls one console (F2 switches), and the first detected controller
    drives player 1 by default (see Controller settings...).
    With the same ROM on both sides, player 2 saves to <ROM>.2p.sav.
    Note: only Tetris has been confirmed working in link play; other games' link
    features (trading, battling, etc.) are unconfirmed.
    Note: link play is not available in original SGB mode (the original SGB has no
    link port); the menu is greyed out in SGB mode. SGB2 works as before.
    The infrared ports face each other too: on both the Color console port
    and the cartridge port (HuC1/HuC3), each side sees the other's light
    as-is. The conversation belongs to the two games; MusashiGB only
    passes the light (not yet confirmed with a real game).
  - Filters: none / smooth / scanlines / LCD grid / Scale2x, five monochrome palettes,
    LCD ghosting (2-frame blend for flicker effects, or handheld LCD look).
    A filter plugin (filter_*.dll)
    adds its name and variants to the Video > Filter menu
  - Pop reduction for clicks when channels switch (can be turned off for exact hardware sound)
  - Save state format is v5; in 0.8.9c the size changed, and states from older versions are converted on load
  - ROM Debug menu: a live debugger (disassembly, registers, memory view,
    up to 16 breakpoints and 8 watchpoints, including I/O registers) and a live
    audio log (NR52 and per-channel state plus an NR write log, read-only)
    Note: the debugger is read-only by design. It cannot rewrite memory
    values (no cheat functionality).
  - ROM dumping: dump a Game Boy cartridge with a dumper plugin
    (e.g. dumper_cheapdumperjp.dll from etc_Plug-in) straight into
    the roms folder (Dump ROM menu). The built-in dumper was removed
    in 0.8.5; dumping is plugin-only now. With no dumper plugin
    installed, the menu shows "No dumper plugin installed (put
    etc_Plug-in in place)"
  - Clock cartridges (MBC3 / MBC30): the save dump also imports the clock
    (requires firmware that supports clock dumping)
  - Hardware selection (Emulation > Hardware): Auto / DMG0 / DMG / MGB / SGB / SGB2 / CGB,
    each with its own power-on state (also settable with hardware= in config.ini)
  - Super Game Boy: SGB cartridges run in SGB mode (colour palettes, border,
    core-side multiplayer; host-side multiplayer with a 2nd gamepad is not supported yet)

CHANGE HISTORY
  See CHANGELOG_EN.txt for the full change history.

ACCURACY
  Own manifest (Mooneye, Mealybug, Blargg, dmg-acid2 and more, 163 tests):
  STD 154 pass, CGB 153 pass.
  Mooneye test suite: 97/105 (counted by intended hardware).
  Measurement conditions: measured without a boot ROM. 154 pass means
  STD 154 PASS / 6 FAIL / 3 no-verdict (CGB 153 PASS / 7 FAIL /
  3 no-verdict), with 0 regressions against the baseline (GATE PASS);
  it does not mean all 163 tests pass. The Mealybug 24 in the CGB
  manifest repeat the DMG measurement and were not run in CGB mode.
  Mealybug in CGB mode was measured separately: CGB-C 11/20, CGB-D 17/20.
  Of the 5 remaining Mooneye FAILs, intr_2_mode0_timing_sprites (#38)
  is still unsolved.
  GB Emulator Shootout (official manifest, all 264 rows, 2026-12-14):
  Official 248/264 (PASS+INFO), Strict 245/261 (PASS only). This was
  measured by reproducing the official verdicts and driving the core
  headlessly; it was not a run of the official harness itself. The
  That is +46 from v0.8.8's 202/264, with 0 regressions. Four of the remaining 16 FAIL rows are
  oam_bug, intentionally not implemented as a matter of policy. Some
  APU work (sweep / Group C) remains on hold and is not in this
  version. One more row toward 249 awaits real-hardware measurement.
  Note on accuracy (v0.8.9c): v0.8.9c contains adjustments whose
  real-hardware mechanism has not yet been identified -- so-called
  "magic words". They concern fine audio timing, initial values at
  power-up, and other details of emulation accuracy inside the
  emulator. Their presence does not cause communication with the
  outside or writes to a real cartridge, and does not make ordinary
  play or save-data handling unsafe. If they have any effect, it is
  only that very fine timing or initial values may differ from real
  hardware. The 248/264 figure is a measurement result; it does not
  mean every part of it is understood down to the mechanism. The
  audit record is in MusashiGB-reports PR #265.
  Passes Blargg's cpu_instrs, instr_timing, mem_timing, mem_timing-2, halt_bug,
  dmg_sound (DMG), cgb_sound and interrupt_time (CGB), and matches dmg-acid2 pixel for pixel.
  The PPU draws dot by dot (pixel FIFO) so mid-scanline palette/scroll/window changes appear
  at the right position. mealybug-tearoom-tests (DMG): all 24 pass, pixel for pixel against the
  DMG-blob reference photos (mid-scanline palette/scroll/window/LCDC/object changes land on the
  same dot as on hardware).
  Not supported: OAM corruption bug, tilt / camera cartridges,
  infrared communication between Game Boys (GBC-to-GBC, HuC1/HuC3 cartridge IR
  such as Pokémon Card GB's Card Pop! and Robopon's GB KISS),
  the CGB-only boot animation (unless cgb_boot.bin is provided).

REPORTING PROBLEMS
  Please attach logs\musashigb.log (and musashigb.prev.log if MusashiGB crashed) together with the game
  name and what you did.

CHECK ROMS (self-made, included in roms)
  musashigb_check.gb  SELECT = next page: input, sound (channels / left-centre-right),
                  scrolling smoothness, battery save + real-time clock + frames per second
  linktest.gb     load it on both sides in link play and press A on one side:
                  200 transfers, RESULT: OK when the link works

PLUGINS
  All DLLs in the plugins folder are loaded at start-up; a ROM is matched to a plugin by
  its file extension. See sdk\emu_plugin.h. Only put DLLs you trust in that folder.
  A DLL that statically links a network library (ws2_32, wininet, ...) is refused
  before loading, but one that loads such a library at runtime cannot be caught,
  so trust is the real protection.

LICENSE
  MusashiGB is licensed under the MIT License. See the LICENSE file for details.
  Part of the APU (the CH4 counter model, and the square-channel trigger delay
  and startup suppression) is derived from SameBoy under the Expat License.
  See LICENSE-SameBoy.txt for details.
  The letters of the SGB menu come from Misaki Font by Num Kadoma.

Request: Please do not use this software for harmful purposes. If you create a plugin, please include the MusashiGBProject credit.

TRADEMARKS
  Game Boy is a registered trademark of Nintendo Co., Ltd.
  This is a personal project and is not affiliated with or endorsed
  by Nintendo Co., Ltd.
