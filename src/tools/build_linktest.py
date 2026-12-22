#!/usr/bin/env python3
"""Builds linktest.gb: a Game Boy link-cable test ROM (original code, public domain).

Load it on both consoles. Press A on one side: it becomes MASTER and sends 200 bytes
(0..199) with the internal clock. The other side (SLAVE) answers every byte with its
bitwise complement. Both screens show the last byte sent/received, a counter, an error
count and, on the master, the final RESULT.
"""
import sys

FONT = {
'0':[" ### ","#   #","#  ##","# # #","##  #","#   #"," ### "],
'1':["  #  "," ##  ","  #  ","  #  ","  #  ","  #  "," ### "],
'2':[" ### ","#   #","    #","   # ","  #  "," #   ","#####"],
'3':["#####","   # ","  #  ","   # ","    #","#   #"," ### "],
'4':["   # ","  ## "," # # ","#  # ","#####","   # ","   # "],
'5':["#####","#    ","#### ","    #","    #","#   #"," ### "],
'6':["  ## "," #   ","#    ","#### ","#   #","#   #"," ### "],
'7':["#####","    #","   # ","  #  "," #   "," #   "," #   "],
'8':[" ### ","#   #","#   #"," ### ","#   #","#   #"," ### "],
'9':[" ### ","#   #","#   #"," ####","    #","   # "," ##  "],
'A':[" ### ","#   #","#   #","#####","#   #","#   #","#   #"],
'B':["#### ","#   #","#   #","#### ","#   #","#   #","#### "],
'C':[" ### ","#   #","#    ","#    ","#    ","#   #"," ### "],
'D':["###  ","#  # ","#   #","#   #","#   #","#  # ","###  "],
'E':["#####","#    ","#    ","#### ","#    ","#    ","#####"],
'F':["#####","#    ","#    ","#### ","#    ","#    ","#    "],
'G':[" ### ","#   #","#    ","# ###","#   #","#   #"," ####"],
'H':["#   #","#   #","#   #","#####","#   #","#   #","#   #"],
'I':[" ### ","  #  ","  #  ","  #  ","  #  ","  #  "," ### "],
'J':["  ###","   # ","   # ","   # ","   # ","#  # "," ##  "],
'K':["#   #","#  # ","# #  ","##   ","# #  ","#  # ","#   #"],
'L':["#    ","#    ","#    ","#    ","#    ","#    ","#####"],
'M':["#   #","## ##","# # #","# # #","#   #","#   #","#   #"],
'N':["#   #","#   #","##  #","# # #","#  ##","#   #","#   #"],
'O':[" ### ","#   #","#   #","#   #","#   #","#   #"," ### "],
'P':["#### ","#   #","#   #","#### ","#    ","#    ","#    "],
'Q':[" ### ","#   #","#   #","#   #","# # #","#  # "," ## #"],
'R':["#### ","#   #","#   #","#### ","# #  ","#  # ","#   #"],
'S':[" ####","#    ","#    "," ### ","    #","    #","#### "],
'T':["#####","  #  ","  #  ","  #  ","  #  ","  #  ","  #  "],
'U':["#   #","#   #","#   #","#   #","#   #","#   #"," ### "],
'V':["#   #","#   #","#   #","#   #","#   #"," # # ","  #  "],
'W':["#   #","#   #","#   #","# # #","# # #","# # #"," # # "],
'X':["#   #","#   #"," # # ","  #  "," # # ","#   #","#   #"],
'Y':["#   #","#   #"," # # ","  #  ","  #  ","  #  ","  #  "],
'Z':["#####","    #","   # ","  #  "," #   ","#    ","#####"],
':':["     ","  #  ","  #  ","     ","  #  ","  #  ","     "],
'-':["     ","     ","     ","#####","     ","     ","     "],
'!':["  #  ","  #  ","  #  ","  #  ","  #  ","     ","  #  "],
'/':["     ","    #","   # ","  #  "," #   ","#    ","     "],
'=':["     ","     ","#####","     ","#####","     ","     "],
}

class Asm:
    def __init__(self, org):
        self.org = org; self.b = bytearray(); self.labels = {}; self.fix = []
    @property
    def pc(self): return self.org + len(self.b)
    def label(self, n): self.labels[n] = self.pc
    def db(self, *xs):
        for x in xs: self.b.append(x & 0xFF)
    def dw(self, x): self.db(x & 0xFF, x >> 8)
    def ref16(self, n): self.fix.append(('abs', len(self.b), n)); self.dw(0)
    def rel(self, op, n): self.db(op); self.fix.append(('rel', len(self.b), n)); self.db(0)
    # instruction helpers shared by both ROM builders (the local
    # lambda sets in build() were identical; db() masks to a byte,
    # so checkrom's ld_a & 0xFF was already redundant)
    def ld_a(self, n): self.db(0x3E, n)
    def ldh_w(self, r): self.db(0xE0, r)          # ldh (r),a
    def ldh_r(self, r): self.db(0xF0, r)          # ldh a,(r)
    def st(self, addr): self.db(0xEA); self.dw(addr)    # ld (nn),a
    def lda(self, addr): self.db(0xFA); self.dw(addr)   # ld a,(nn)
    def call(self, n): self.db(0xCD); self.ref16(n)
    def jp(self, n): self.db(0xC3); self.ref16(n)
    def jpz(self, n): self.db(0xCA); self.ref16(n)
    def jpnz(self, n): self.db(0xC2); self.ref16(n)
    def ret(self): self.db(0xC9)
    def ld_hl(self, v):
        self.db(0x21); self.dw(v) if isinstance(v, int) else self.ref16(v)
    def ld_de(self, v):
        self.db(0x11); self.dw(v) if isinstance(v, int) else self.ref16(v)
    def ld_bc(self, v): self.db(0x01); self.dw(v)
    def emit_wait_vblank_print(self, ly):
        # wait_vblank + print routines, byte-identical in both ROMs
        self.label('wait_vblank')
        self.label('wv1'); self.ldh_r(ly); self.db(0xFE, 144); self.rel(0x28, 'wv1')
        self.label('wv2'); self.ldh_r(ly); self.db(0xFE, 144); self.rel(0x20, 'wv2')
        self.ret()
        self.label('print'); self.db(0x1A, 0xB7, 0xC8, 0x22, 0x13); self.rel(0x18, 'print')
    def resolve(self):
        for kind, at, n in self.fix:
            t = self.labels[n] if isinstance(n, str) else n
            if kind == 'abs':
                self.b[at] = t & 0xFF; self.b[at + 1] = t >> 8
            else:
                d = t - (self.org + at + 1)
                assert -128 <= d <= 127, (n, d)
                self.b[at] = d & 0xFF

# hardware registers (low byte for LDH)
P1, SB, SC, LCDC, LY, BGP = 0x00, 0x01, 0x02, 0x40, 0x44, 0x47
# WRAM variables
ROLE, SENT, RECV, COUNT, ERRS, EXPECT, RESULT = (0xC000 + i for i in range(7))
MAP = 0x9800

def build():
    a = Asm(0x150)
    ld_a, ldh_w, ldh_r = a.ld_a, a.ldh_w, a.ldh_r
    st, lda, call = a.st, a.lda, a.call
    ld_hl, ld_de, ld_bc = a.ld_hl, a.ld_de, a.ld_bc

    a.label('start')
    a.db(0xF3); a.db(0x31); a.dw(0xFFFE)                      # di; ld sp,$FFFE
    call('wait_vblank'); a.db(0xAF); ldh_w(LCDC)              # LCD off
    ld_hl(0x8200); ld_de('font'); ld_bc(0x0400)               # copy font to tiles $20..$5F
    a.label('cp'); a.db(0x1A, 0x22, 0x13, 0x0B, 0x78, 0xB1); a.rel(0x20, 'cp')
    ld_hl(MAP); ld_bc(0x0400)                                 # clear map with spaces
    a.label('cl'); ld_a(0x20); a.db(0x22, 0x0B, 0x78, 0xB1); a.rel(0x20, 'cl')
    for row, col, s in [(0, 2, 's_title'), (2, 1, 's_press'), (5, 1, 's_role'), (7, 1, 's_sent'),
                        (8, 1, 's_recv'), (10, 1, 's_count'), (11, 1, 's_err'), (16, 1, 's_foot')]:
        ld_hl(MAP + row * 32 + col); ld_de(s); call('print')
    ld_a(0xE4); ldh_w(BGP)
    ld_a(0x91); ldh_w(LCDC)                                   # LCD on, tiles $8000, map $9800
    ld_hl(0xC000); a.db(0x06, 8); a.db(0xAF)                  # clear variables
    a.label('z'); a.db(0x22, 0x05); a.rel(0x20, 'z')
    a.db(0xAF); ldh_w(SB); ld_a(0x80); ldh_w(SC)              # wait as slave

    a.label('main')
    call('wait_vblank'); call('draw')
    # ---- slave side: a transfer finished (SC bit 7 cleared) and we are not the master
    lda(ROLE); a.db(0xFE, 1); a.rel(0x28, 'noslave')
    ldh_r(SC); a.db(0xCB, 0x7F); a.rel(0x20, 'noslave')      # bit 7,a
    ld_a(2); st(ROLE)
    ldh_r(SB); st(RECV); a.db(0x47)                           # b = received
    lda(EXPECT); a.db(0xB8); a.rel(0x28, 'sok')               # cp b
    lda(ERRS); a.db(0x3C); st(ERRS)
    a.label('sok')
    a.db(0x78, 0x3C); st(EXPECT)                              # expect = recv + 1
    lda(COUNT); a.db(0x3C); st(COUNT)
    a.db(0x78, 0xEE, 0xFF); st(SENT); ldh_w(SB)               # answer: ~recv
    ld_a(0x80); ldh_w(SC)
    a.label('noslave')
    # ---- A button: become master
    ld_a(0x10); ldh_w(P1); ldh_r(P1); ldh_r(P1); a.db(0xE6, 0x01)
    a.rel(0x20, 'main')                                       # not pressed
    lda(ROLE); a.db(0xFE, 2); a.rel(0x28, 'main')             # already a slave
    call('master'); a.rel(0x18, 'main')

    a.label('master')
    ld_a(1); st(ROLE)
    a.db(0xAF); st(COUNT); st(ERRS); st(RESULT)
    a.db(0x0E, 0)                                             # c = i
    a.label('mloop')
    a.db(0x79); st(SENT); ldh_w(SB)
    ld_a(0x81); ldh_w(SC)                                     # start, internal clock
    a.label('mw'); ldh_r(SC); a.db(0xCB, 0x7F); a.rel(0x20, 'mw')
    ldh_r(SB); st(RECV); a.db(0x47)
    a.db(0x79, 0xB7); a.rel(0x28, 'mfirst')                   # i == 0: nothing to check yet
    a.db(0x79, 0x3D, 0xEE, 0xFF, 0xB8); a.rel(0x28, 'mgood')  # (i-1) ^ $FF == recv ?
    lda(ERRS); a.db(0x3C); st(ERRS)
    a.label('mgood'); a.label('mfirst')
    lda(COUNT); a.db(0x3C); st(COUNT)
    a.db(0xC5); call('wait_vblank'); call('draw'); call('wait_vblank'); a.db(0xC1)   # push/pop bc
    a.db(0x0C, 0x79, 0xFE, 200); a.rel(0x20, 'mloop')
    lda(ERRS); a.db(0xB7); ld_a(1); a.rel(0x28, 'mres'); ld_a(2)
    a.label('mres'); st(RESULT)
    a.db(0xAF); ldh_w(SB); ld_a(0x80); ldh_w(SC)
    call('wait_vblank'); call('draw')
    a.db(0xC9)

    a.emit_wait_vblank_print(LY)                              # wait_vblank + print (hl = dest, de = string)

    a.label('hex')                                            # a -> two hex chars at hl
    a.db(0xF5, 0xCB, 0x37, 0xE6, 0x0F); call('nib'); a.db(0xF1, 0xE6, 0x0F)
    a.label('nib'); a.db(0xFE, 10); a.rel(0x38, 'dig'); a.db(0xC6, 7)
    a.label('dig'); a.db(0xC6, ord('0'), 0x22, 0xC9)

    a.label('draw')
    ld_hl(MAP + 7 * 32 + 8); lda(SENT); call('hex')
    ld_hl(MAP + 8 * 32 + 8); lda(RECV); call('hex')
    ld_hl(MAP + 10 * 32 + 8); lda(COUNT); call('hex')
    ld_hl(MAP + 11 * 32 + 8); lda(ERRS); call('hex')
    ld_hl(MAP + 5 * 32 + 7); ld_de('r_none')
    lda(ROLE); a.db(0xFE, 1); a.rel(0x20, 'd1'); ld_de('r_master')
    a.label('d1'); a.db(0xFE, 2); a.rel(0x20, 'd2'); ld_de('r_slave')
    a.label('d2'); call('print')
    ld_hl(MAP + 13 * 32 + 1); ld_de('res_none')
    lda(RESULT); a.db(0xFE, 1); a.rel(0x20, 'd3'); ld_de('res_ok')
    a.label('d3'); a.db(0xFE, 2); a.rel(0x20, 'd4'); ld_de('res_ng')
    a.label('d4'); call('print')
    a.db(0xC9)

    def s(name, text):
        a.label(name); a.db(*text.encode('ascii')); a.db(0)
    s('s_title', 'LINK CABLE TEST')
    s('s_press', 'A: SEND AS MASTER')
    s('s_role', 'ROLE: ')
    s('s_sent', 'SENT:  ')
    s('s_recv', 'RECV:  ')
    s('s_count', 'COUNT: ')
    s('s_err', 'ERROR: ')
    s('s_foot', 'GBEMU LINK TEST')
    s('r_none', 'WAIT  ')
    s('r_master', 'MASTER')
    s('r_slave', 'SLAVE ')
    s('res_none', '            ')
    s('res_ok', 'RESULT: OK! ')
    s('res_ng', 'RESULT: NG  ')
    return a

def font_tiles():
    out = bytearray()
    for code in range(0x20, 0x60):
        rows = FONT.get(chr(code), ["     "] * 7)
        tile = bytearray()
        for y in range(8):
            r = rows[y] if y < 7 else "     "
            v = 0
            for x, ch in enumerate(r):
                if ch == '#': v |= 0x40 >> x      # 5 px wide, 1 px left margin
            tile += bytes((v, v))                  # colour 3
        out += tile
    return out

def write_rom(path, title, cart_type, ram_size, font_at, build_fn, extra_font=b''):
    """Shared ROM writer for linktest.gb and gbemu_check.gb (dedup
    trial 2026-12-21): header, entry, logo, code at $0150, font
    tiles at font_at, header + global checksums. The two ROMs
    differ only in the parameters; generated bytes are unchanged
    (verified by sha256 before/after)."""
    rom = bytearray(0x8000)
    rom[0x100:0x104] = bytes((0x00, 0xC3, 0x50, 0x01))   # nop; jp $0150
    logo = bytes.fromhex('CEED6666CC0D000B03730083000C000D0008111F8889000EDCCC6EE6DDDDD999BBBB67636E0EECCCDDDC999FBBB9333E')
    rom[0x104:0x134] = logo                              # required for the boot check
    rom[0x134:0x143] = title.ljust(15, b'\0')
    rom[0x143] = 0x00                                     # DMG ROM (runs on CGB in compatibility mode)
    rom[0x147] = cart_type; rom[0x148] = 0x00; rom[0x149] = ram_size
    a = build_fn()
    a.labels['font'] = font_at
    a.resolve()
    assert 0x150 + len(a.b) < font_at, len(a.b)
    rom[0x150:0x150 + len(a.b)] = a.b
    font = font_tiles() + extra_font
    rom[font_at:font_at + len(font)] = font
    hc = 0
    for i in range(0x134, 0x14D): hc = (hc - rom[i] - 1) & 0xFF
    rom[0x14D] = hc
    gc = sum(rom) - rom[0x14E] - rom[0x14F]
    rom[0x14E] = (gc >> 8) & 0xFF; rom[0x14F] = gc & 0xFF
    open(path, 'wb').write(rom)
    print('wrote', path, 'code bytes', len(a.b))

def main(path):
    write_rom(path, b'LINKTEST', 0x00, 0x00, 0x1000, build)

if __name__ == '__main__':
    main(sys.argv[1] if len(sys.argv) > 1 else 'linktest.gb')
