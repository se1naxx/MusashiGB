#!/usr/bin/env python3
"""Builds gbemu_check.gb: a 4-page host check ROM for GBEmu (original code, public domain).

SELECT = next page.
 1/4 INPUT  : live state of the 8 buttons
 2/4 SOUND  : UP/DOWN channel, LEFT/RIGHT pan (L/C/R), A play (continuous tone), B stop
 3/4 SCROLL : stripes scrolling 1 px per frame + frame counter (smoothness check)
 4/4 SAVE   : boot counter in battery RAM, MBC3 real-time clock, frames per RTC second
Cartridge: MBC3 + TIMER + RAM + BATTERY, 32 KB ROM, 8 KB RAM, DMG.
"""
import sys, importlib.util, os
spec = importlib.util.spec_from_file_location('lt', os.path.join(os.path.dirname(os.path.abspath(__file__)), 'build_linktest.py'))
lt = importlib.util.module_from_spec(spec); spec.loader.exec_module(lt)
Asm, font_tiles = lt.Asm, lt.font_tiles
lt.FONT['+'] = ["     ","  #  ","  #  ","#####","  #  ","  #  ","     "]

P1, LCDC, SCX, LY, BGP, WY, WX = 0x00, 0x40, 0x43, 0x44, 0x47, 0x4A, 0x4B
V = {n: 0xC000 + i for i, n in enumerate(
    'PAGE JOY JOYOLD NEW CH PAN FRAME LASTSEC FPSC FPS PLAY SEC MIN HR DAY BOOTS'.split())}
MAP, WMAP = 0x9800, 0x9C00

def build():
    a = Asm(0x150)
    db = a.db
    ld_a = lambda n: db(0x3E, n & 0xFF)
    ldh_w = lambda r: db(0xE0, r)
    ldh_r = lambda r: db(0xF0, r)
    st = lambda addr: (db(0xEA), a.dw(addr))
    lda = lambda addr: (db(0xFA), a.dw(addr))
    call = lambda n: (db(0xCD), a.ref16(n))
    jp = lambda n: (db(0xC3), a.ref16(n))
    jpz = lambda n: (db(0xCA), a.ref16(n))
    jpnz = lambda n: (db(0xC2), a.ref16(n))
    ret = lambda: db(0xC9)
    def ld_hl(v):
        db(0x21); a.dw(v) if isinstance(v, int) else a.ref16(v)
    def ld_de(v):
        db(0x11); a.dw(v) if isinstance(v, int) else a.ref16(v)
    def text(row, col, s, base=MAP):
        ld_hl(base + row * 32 + col); ld_de(s); call('print')
    strings = {}
    def S(t):
        if t not in strings: strings[t] = 'str%d' % len(strings)
        return strings[t]
    lbl = [0]
    def L(p='l'):
        lbl[0] += 1; return '%s%d' % (p, lbl[0])

    # ---------------- start
    a.label('start')
    db(0xF3); db(0x31); a.dw(0xFFFE)
    ld_a(0x0A); st(0x0000); db(0xAF); st(0x4000)               # RAM on, bank 0
    lda(0xA001); db(0xFE, ord('G')); a.rel(0x20, 'binit')
    lda(0xA002); db(0xFE, ord('B')); a.rel(0x28, 'binc')
    a.label('binit'); db(0xAF); st(0xA000); ld_a(ord('G')); st(0xA001); ld_a(ord('B')); st(0xA002)
    a.label('binc'); lda(0xA000); db(0x3C); st(0xA000); st(V['BOOTS'])
    db(0xAF); st(0x0000)                                        # RAM off
    call('wait_vblank'); db(0xAF); ldh_w(LCDC)
    ld_hl(0x8200); ld_de('font'); db(0x01); a.dw(0x0410)        # font + stripe tile
    a.label('cp'); db(0x1A, 0x22, 0x13, 0x0B, 0x78, 0xB1); a.rel(0x20, 'cp')
    ld_a(0xE4); ldh_w(BGP); ld_a(128); ldh_w(WY); ld_a(7); ldh_w(WX)
    ld_hl(0xC000); db(0x06, 0x0B); db(0xAF)                     # clear vars up to BOOTS-?
    a.label('cz'); db(0x22, 0x05); a.rel(0x20, 'cz')
    ld_a(1); st(V['PAN'])                                       # centre
    call('setup_page')

    # ---------------- main loop
    a.label('main')
    call('wait_vblank')
    call('draw_page')
    call('read_joy')
    lda(V['FRAME']); db(0x3C); st(V['FRAME'])
    call('rtc_tick')
    lda(V['NEW']); db(0xE6, 0x04); a.rel(0x28, 'nosw')          # SELECT edge
    lda(V['PAGE']); db(0x3C, 0xE6, 0x03); st(V['PAGE'])
    db(0xAF); ldh_w(SCX)
    call('setup_page'); jp('main')
    a.label('nosw')
    lda(V['PAGE']); db(0xFE, 1); jpz('logic_sound')
    db(0xFE, 2); jpz('logic_scroll')
    jp('main')

    # ---------------- joypad: JOY bits 0 A,1 B,2 Select,3 Start,4 Right,5 Left,6 Up,7 Down
    a.label('read_joy')
    ld_a(0x20); ldh_w(P1); ldh_r(P1); ldh_r(P1); db(0x2F, 0xE6, 0x0F, 0xCB, 0x37, 0x47)
    ld_a(0x10); ldh_w(P1); ldh_r(P1); ldh_r(P1); ldh_r(P1); ldh_r(P1); db(0x2F, 0xE6, 0x0F, 0xB0)
    db(0x4F); ld_a(0x30); ldh_w(P1)
    lda(V['JOY']); st(V['JOYOLD']); db(0x79); st(V['JOY'])
    lda(V['JOYOLD']); db(0x2F, 0xA1); st(V['NEW'])              # new = joy & ~old
    ret()

    # ---------------- RTC: latch and read, measure frames per RTC second
    a.label('rtc_tick')
    ld_a(0x0A); st(0x0000)
    db(0xAF); st(0x6000); ld_a(1); st(0x6000)
    for reg, var in [(8, 'SEC'), (9, 'MIN'), (10, 'HR'), (11, 'DAY')]:
        ld_a(reg); st(0x4000); lda(0xA000); st(V[var])
    db(0xAF); st(0x4000); st(0x0000)
    lda(V['FPSC']); db(0x3C); st(V['FPSC'])
    lda(V['SEC']); db(0x47); lda(V['LASTSEC']); db(0xB8); db(0xC8)   # ret z
    db(0x78); st(V['LASTSEC']); lda(V['FPSC']); st(V['FPS']); db(0xAF); st(V['FPSC'])
    ret()

    # ---------------- page setup (LCD off, static text, LCD on)
    a.label('setup_page')
    ldh_r(LCDC); db(0xCB, 0x7F); db(0xC4); a.ref16('wait_vblank')   # call nz: only if the LCD is on
    db(0xAF); ldh_w(LCDC)
    ld_hl(MAP); db(0x01); a.dw(0x0800)
    a.label('clr'); ld_a(0x20); db(0x22, 0x0B, 0x78, 0xB1); a.rel(0x20, 'clr')
    lda(V['PAGE']); db(0xFE, 2); jpz('setup_scroll')
    text(0, 1, S('GBEMU CHECK ROM'))
    text(17, 1, S('SELECT: NEXT PAGE'))
    lda(V['PAGE']); db(0xB7); jpnz('su1')
    text(2, 1, S('1/4 INPUT'))
    for i, name in enumerate(['UP', 'DOWN', 'LEFT', 'RIGHT', 'A', 'B', 'START', 'SELECT']):
        text(4 + i, 2, S(name))
    jp('su_on')
    a.label('su1'); db(0xFE, 1); jpnz('su3')
    text(2, 1, S('2/4 SOUND'))
    text(4, 1, S('UP/DOWN: CHANNEL'))
    text(5, 1, S('LEFT/RIGHT: PAN'))
    text(6, 1, S('A: PLAY  B: STOP'))
    text(9, 1, S('CH:')); text(10, 1, S('PAN:')); text(11, 1, S('SOUND:'))
    text(14, 1, S('LISTEN: L / C / R'))
    jp('su_on')
    a.label('su3')
    text(2, 1, S('4/4 SAVE / CLOCK'))
    text(4, 1, S('BOOT COUNT:'))
    text(6, 1, S('CLOCK:'))
    text(7, 2, S('DAY'))
    text(7, 13, S(':')); text(7, 16, S(':'))
    text(9, 1, S('FRAMES/SEC:'))
    text(11, 1, S('REOPEN THE ROM:'))
    text(12, 1, S(' COUNT+1 CLOCK RUNS'))
    text(14, 1, S('EXPECT: 59 OR 60'))
    a.label('su_on')
    ld_a(0x91); ldh_w(LCDC); ret()
    a.label('setup_scroll')
    ld_hl(MAP); db(0x01); a.dw(0x0400)
    a.label('fs'); ld_a(0x60); db(0x22, 0x0B, 0x78, 0xB1); a.rel(0x20, 'fs')
    text(0, 1, S('3/4 SCROLL FRAME:'), WMAP)
    text(1, 1, S('SELECT: NEXT PAGE'), WMAP)
    ld_a(0xF1); ldh_w(LCDC); ret()

    # ---------------- per-frame drawing (runs right after vblank starts)
    a.label('draw_page')
    lda(V['PAGE']); db(0xB7); jpnz('dp1')
    for i, mask in enumerate([0x40, 0x80, 0x20, 0x10, 0x01, 0x02, 0x08, 0x04]):
        lda(V['JOY']); db(0xE6, mask); ld_de(S('--  ')); n = L()
        a.rel(0x28, n); ld_de(S('ON  ')); a.label(n)
        ld_hl(MAP + (4 + i) * 32 + 10); call('print')
    ret()
    a.label('dp1'); db(0xFE, 1); jpnz('dp2')
    ld_hl(MAP + 9 * 32 + 8); lda(V['CH'])
    names = ['1 SQUARE 1', '2 SQUARE 2', '3 WAVE    ', '4 NOISE   ']
    for i, nm in enumerate(names):
        n = L(); db(0xFE, i); a.rel(0x20, n); ld_de(S(nm)); a.label(n)
    call('print')
    ld_hl(MAP + 10 * 32 + 8); lda(V['PAN'])
    for i, nm in enumerate(['LEFT  ', 'CENTER', 'RIGHT ']):
        n = L(); db(0xFE, i); a.rel(0x20, n); ld_de(S(nm)); a.label(n)
    call('print')
    ld_hl(MAP + 11 * 32 + 8); ld_de(S('STOPPED')); lda(V['PLAY']); db(0xB7); n = L()
    a.rel(0x28, n); ld_de(S('PLAYING')); a.label(n); call('print')
    ret()
    a.label('dp2'); db(0xFE, 2); jpnz('dp3')
    ld_hl(WMAP + 18 - 1); lda(V['FRAME']); call('dec3')
    ret()
    a.label('dp3')
    ld_hl(MAP + 4 * 32 + 13); lda(V['BOOTS']); call('dec3')
    ld_hl(MAP + 7 * 32 + 6); lda(V['DAY']); call('dec3')
    ld_hl(MAP + 7 * 32 + 11); lda(V['HR']); call('dec2')
    ld_hl(MAP + 7 * 32 + 14); lda(V['MIN']); call('dec2')
    ld_hl(MAP + 7 * 32 + 17); lda(V['SEC']); call('dec2')
    ld_hl(MAP + 9 * 32 + 13); lda(V['FPS']); call('dec3')
    ret()

    # ---------------- sound page logic
    a.label('logic_sound')
    lda(V['NEW']); db(0xE6, 0x40); n = L(); a.rel(0x28, n)          # UP: channel - 1
    lda(V['CH']); db(0x3D, 0xE6, 0x03); st(V['CH']); call('replay'); a.label(n)
    lda(V['NEW']); db(0xE6, 0x80); n = L(); a.rel(0x28, n)          # DOWN: channel + 1
    lda(V['CH']); db(0x3C, 0xE6, 0x03); st(V['CH']); call('replay'); a.label(n)
    lda(V['NEW']); db(0xE6, 0x20); n = L(); a.rel(0x28, n)          # LEFT
    lda(V['PAN']); db(0xB7); n2 = L(); a.rel(0x28, n2); db(0x3D); st(V['PAN']); a.label(n2)
    call('set_pan'); a.label(n)
    lda(V['NEW']); db(0xE6, 0x10); n = L(); a.rel(0x28, n)          # RIGHT
    lda(V['PAN']); db(0xFE, 2); n2 = L(); a.rel(0x28, n2); db(0x3C); st(V['PAN']); a.label(n2)
    call('set_pan'); a.label(n)
    lda(V['NEW']); db(0xE6, 0x01); n = L(); a.rel(0x28, n); call('play'); a.label(n)
    lda(V['NEW']); db(0xE6, 0x02); n = L(); a.rel(0x28, n); call('stop'); a.label(n)
    jp('main')

    a.label('logic_scroll')
    ldh_r(SCX); db(0x3C); ldh_w(SCX); jp('main')

    a.label('replay')
    lda(V['PLAY']); db(0xB7); db(0xC8)                               # ret z
    call('stop')
    a.label('play')
    ld_a(1); st(V['PLAY'])
    ld_a(0x80); ldh_w(0x26); ld_a(0x77); ldh_w(0x24)
    call('set_pan')
    lda(V['CH']); db(0xB7); a.rel(0x28, 'c1'); db(0xFE, 1); a.rel(0x28, 'c2'); db(0xFE, 2); a.rel(0x28, 'c3')
    ld_a(0xF0); ldh_w(0x21); ld_a(0x55); ldh_w(0x22); ld_a(0x80); ldh_w(0x23); ret()       # noise
    a.label('c1'); db(0xAF); ldh_w(0x10); ld_a(0x80); ldh_w(0x11); ld_a(0xF0); ldh_w(0x12)
    ld_a(0xD6); ldh_w(0x13); ld_a(0x86); ldh_w(0x14); ret()                                  # 440 Hz
    a.label('c2'); ld_a(0x80); ldh_w(0x16); ld_a(0xF0); ldh_w(0x17)
    ld_a(0x39); ldh_w(0x18); ld_a(0x87); ldh_w(0x19); ret()                                  # 660 Hz
    a.label('c3'); db(0xAF); ldh_w(0x1A)
    ld_hl(0xFF30); ld_de('wave'); db(0x06, 16)
    a.label('wv'); db(0x1A, 0x22, 0x13, 0x05); a.rel(0x20, 'wv')
    ld_a(0x80); ldh_w(0x1A); ld_a(0x20); ldh_w(0x1C); ld_a(0x6B); ldh_w(0x1D); ld_a(0x87); ldh_w(0x1E); ret()  # 440 Hz

    a.label('stop')
    db(0xAF); st(V['PLAY']); ldh_w(0x26); ret()

    a.label('set_pan')                                               # NR51 = channel mask by pan
    lda(V['CH']); db(0x47, 0x04); ld_a(0x11)
    a.label('sp1'); db(0x05); a.rel(0x28, 'sp2'); db(0x07); a.rel(0x18, 'sp1')
    a.label('sp2'); db(0x4F); lda(V['PAN']); db(0xB7); a.rel(0x20, 'sp3')
    db(0x79, 0xE6, 0xF0); a.rel(0x18, 'sp5')                         # left terminal only
    a.label('sp3'); db(0xFE, 2); a.rel(0x20, 'sp4')
    db(0x79, 0xE6, 0x0F); a.rel(0x18, 'sp5')                         # right only
    a.label('sp4'); db(0x79)
    a.label('sp5'); ldh_w(0x25); ret()

    # ---------------- helpers
    a.label('wait_vblank')
    a.label('wv1'); ldh_r(LY); db(0xFE, 144); a.rel(0x28, 'wv1')
    a.label('wv2'); ldh_r(LY); db(0xFE, 144); a.rel(0x20, 'wv2')
    ret()
    a.label('print'); db(0x1A, 0xB7, 0xC8, 0x22, 0x13); a.rel(0x18, 'print')
    a.label('dec3'); db(0x06, 0)
    a.label('d3h'); db(0xFE, 100); a.rel(0x38, 'd3t'); db(0xD6, 100, 0x04); a.rel(0x18, 'd3h')
    a.label('d3t'); db(0x4F, 0x78, 0xC6, ord('0'), 0x22, 0x79)
    a.label('dec2'); db(0x06, 0)
    a.label('d2t'); db(0xFE, 10); a.rel(0x38, 'd2o'); db(0xD6, 10, 0x04); a.rel(0x18, 'd2t')
    a.label('d2o'); db(0x4F, 0x78, 0xC6, ord('0'), 0x22, 0x79, 0xC6, ord('0'), 0x22); ret()

    a.label('wave'); db(0x01, 0x23, 0x45, 0x67, 0x89, 0xAB, 0xCD, 0xEF, 0xFE, 0xDC, 0xBA, 0x98, 0x76, 0x54, 0x32, 0x10)
    for t, n in strings.items():
        a.label(n); db(*t.encode('ascii')); db(0)
    return a

def main(path):
    rom = bytearray(0x8000)
    rom[0x100:0x104] = bytes((0x00, 0xC3, 0x50, 0x01))
    rom[0x104:0x134] = bytes.fromhex('CEED6666CC0D000B03730083000C000D0008111F8889000EDCCC6EE6DDDDD999BBBB67636E0EECCCDDDC999FBBB9333E')
    rom[0x134:0x143] = b'GBEMUCHECK'.ljust(15, b'\0')
    rom[0x143] = 0x00
    rom[0x147] = 0x10; rom[0x148] = 0x00; rom[0x149] = 0x02   # MBC3+TIMER+RAM+BATTERY, 8 KB RAM
    a = build()
    font_at = 0x2000
    a.labels['font'] = font_at
    a.resolve()
    assert 0x150 + len(a.b) < font_at, len(a.b)
    rom[0x150:0x150 + len(a.b)] = a.b
    stripe = bytes([0xF0, 0xF0] * 8)                            # tile $60: 4 px dark / 4 px light
    rom[font_at:font_at + 0x410] = font_tiles() + stripe
    hc = 0
    for i in range(0x134, 0x14D): hc = (hc - rom[i] - 1) & 0xFF
    rom[0x14D] = hc
    gc = sum(rom) - rom[0x14E] - rom[0x14F]
    rom[0x14E] = (gc >> 8) & 0xFF; rom[0x14F] = gc & 0xFF
    open(path, 'wb').write(rom)
    print('wrote', path, 'code bytes', len(a.b))

if __name__ == '__main__':
    main(sys.argv[1] if len(sys.argv) > 1 else 'gbemu_check.gb')
