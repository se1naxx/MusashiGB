#!/usr/bin/env python3
"""Render the MusashiGB boot logo variant E (kanji + "GB") as 12x2 Game Boy
tiles (96x16 px, 2bpp) for the built-in boot logo animation. Outputs a C
array + a PPM preview.

Layout: 24 tiles (tiles 1-24), rows 8-9, cols 4-15 of the BG map.
  - kanji 武 (14x14) at x=18, rows 1-14
  - kanji 蔵 (14x14) at x=34, rows 1-14
  - "G" (12x14) at x=52, rows 1-14
  - "B" (11x14) at x=66, rows 1-14
  Total content 59 px wide, margins 18 (left) / 19 (right).
Colors: bit=1 -> color 1 (dark), bit=0 -> color 0 (light).
2bpp: low plane = bitmap bits, high plane = 0x00.
Same tile format as make_musashi_logo.py (the "MusashiGB" text logo).

The kanji are the author's own hand-drawn 14-dot characters
("14ドット_武" / "14ドット_蔵", 2026-12-06), embedded here verbatim.
They replace the font-rendered kanji from the approved sheet
logo_kanji3.png (variant E). The script verifies the embedded kanji
against ~/workspace/user/files/14dot_kanji.txt (see --kanji-file).
Do NOT edit the kanji pixels: the dot positions and row count are the
author's design; changing them breaks the balance of the characters.

The "GB" glyphs are custom 14-dot-tall letters drawn to match the
kanji's size and stroke weight (~2 px). They are NOT the 8x8 font
glyphs: the old 8x8 "GB" (even boldened and raised one line) looked
small next to the 14-dot kanji.
"""

import argparse
import hashlib
import os
import sys

# Kanji 武 (14x14), '■' = dark pixel. Hand-drawn by the author
# (14ドット_武, 2026-12-06). Do NOT modify.
KANJI_TAKE = [
    "□□□□□□□□□□■■□□",
    "□■■■■■■■□□■■■□",
    "□□□□□□□□□□■■□□",
    "■■■■■■■■■■■■■■",
    "□□□□■□□□□□■■□□",
    "□□□□■□□□□□■■□□",
    "□■□□■■■■□□■■□□",
    "□■□□■□□□□□■■□□",
    "□■□□■□□□□■■■□□",
    "□■□□■□■■■□■■□□",
    "□■□■■■□□□□■■■□",
    "□■■■□□□□□□□■■■",
    "■■■■□□□□□□□□■■",
    "□□□□□□□□□□□■□■",
]

# Kanji 蔵 (14x14), '■' = dark pixel. Hand-drawn by the author
# (14ドット_蔵, 2026-12-06). Do NOT modify.
KANJI_KURA = [
    "□□□■■□□□□□■■□□",
    "■■■■■■■■■■■■■■",
    "□□□■■□□□□□■■□□",
    "□□□□□□□□□□■■□□",
    "□□■■■■■■■■■■■■",
    "□□■□□■□□■□■■□□",
    "□□■□■■■■■■■■□□",
    "□□■□■□■□■□■■□□",
    "□□■□■■■■■■■□□■",
    "□□■□■□■□■□■■■□",
    "□■■□■■■■■■■□□□",
    "□■□□■□□■□□■■■□",
    "■□□□□□□□□■□■■■",
    "□□□□□□□□■□□□■■",
]

# "G" (12x14) and "B" (11x14), '#' = dark pixel. Custom letters drawn
# at the kanji's height with ~2 px strokes. B's counters stay 6x4 open,
# G's interior stays open, top-right mouth open (G, not O).
GLYPH_G = [
    "..########..",
    ".##########.",
    ".##......##.",
    ".##.........",
    ".##.........",
    ".##.........",
    ".##.........",
    ".##...#####.",
    ".##...#####.",
    ".##......##.",
    ".##......##.",
    ".##......##.",
    ".##########.",
    "..########..",
]

GLYPH_B = [
    "########...",
    "#########..",
    "##.....##..",
    "##.....##..",
    "##.....##..",
    "##.....##..",
    "##########.",
    "##########.",
    "##......##.",
    "##......##.",
    "##......##.",
    "##......##.",
    "##########.",
    "#########..",
]

W, H = 96, 16
TAKE_X = 18
KURA_X = 34
G_X = 52
B_X = 66
GLYPH_Y = 1  # all glyphs are 14 tall: rows 1-14


def build_bitmap():
    # bitmap[y][x], 1 = dark pixel
    bmp = [[0] * W for _ in range(H)]
    for r, row in enumerate(KANJI_TAKE):
        assert len(row) == 14
        for c, ch in enumerate(row):
            if ch == '■':
                bmp[GLYPH_Y + r][TAKE_X + c] = 1
    for r, row in enumerate(KANJI_KURA):
        assert len(row) == 14
        for c, ch in enumerate(row):
            if ch == '■':
                bmp[GLYPH_Y + r][KURA_X + c] = 1
    for r, row in enumerate(GLYPH_G):
        assert len(row) == 12
        for c, ch in enumerate(row):
            if ch == '#':
                bmp[GLYPH_Y + r][G_X + c] = 1
    for r, row in enumerate(GLYPH_B):
        assert len(row) == 11
        for c, ch in enumerate(row):
            if ch == '#':
                bmp[GLYPH_Y + r][B_X + c] = 1
    return bmp


def to_tiles(bmp):
    # 24 tiles (2bpp, GB format: 16 bytes/tile, row = lo byte, hi byte)
    tiles = bytearray()
    for ty in range(2):
        for tx in range(12):
            for r in range(8):
                lo = 0
                for c in range(8):
                    if bmp[ty * 8 + r][tx * 8 + c]:
                        lo |= 1 << (7 - c)
                tiles.append(lo)    # low plane
                tiles.append(0x00)  # high plane (color 1 = dark)
    assert len(tiles) == 24 * 16 == 384
    return tiles


def check_kanji_file(path):
    """Compare the embedded kanji against the author's file
    14dot_kanji.txt. The file holds the two 14x14 blocks (武 then 蔵);
    each block is 14 consecutive lines of only ■/□, 14 chars each.
    Returns True on an exact match, False otherwise."""
    if not os.path.exists(path):
        print("kanji check skipped: %s not found" % path)
        return True
    with open(path, encoding='utf-8') as f:
        lines = [ln.rstrip('\n') for ln in f]
    blocks = []
    cur = []
    for ln in lines:
        if len(ln) == 14 and set(ln) <= set('■□'):
            cur.append(ln)
        else:
            if cur:
                blocks.append(cur)
                cur = []
    if cur:
        blocks.append(cur)
    if len(blocks) != 2 or len(blocks[0]) != 14 or len(blocks[1]) != 14:
        print("kanji check FAIL: %s does not hold two 14x14 blocks" % path)
        return False
    diff_take = sum(1 for a, b in zip(blocks[0], KANJI_TAKE) for x, y in zip(a, b) if x != y)
    diff_kura = sum(1 for a, b in zip(blocks[1], KANJI_KURA) for x, y in zip(a, b) if x != y)
    print("kanji check vs %s: 武 %d differing pixels, 蔵 %d differing pixels"
          % (path, diff_take, diff_kura))
    return diff_take == 0 and diff_kura == 0


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--kanji-file', default=os.path.expanduser(
        '~/workspace/user/files/14dot_kanji.txt'))
    ap.add_argument('--ppm', default='/tmp/musashi_logo_e.ppm')
    ap.add_argument('--no-kanji-check', action='store_true')
    args = ap.parse_args()

    bmp = build_bitmap()

    # ASCII preview
    for row in bmp:
        print(''.join('#' if p else '.' for p in row))

    ok = True
    if not args.no_kanji_check:
        ok = check_kanji_file(args.kanji_file)

    tiles = to_tiles(bmp)

    # C array
    print("\n/* MusashiGB boot logo variant E (kanji + GB): "
          "24 tiles (12x2, 96x16px), 2bpp, color 1 = dark. */")
    print("static const uint8_t musashiLogoTiles[384] = {")
    for i in range(0, 384, 16):
        chunk = tiles[i:i + 16]
        print("    " + ", ".join("0x%02X" % b for b in chunk) + ",")
    print("};")

    # PPM preview (4x scale, DMG palette: 0=white, 1=dark grey)
    with open(args.ppm, "wb") as f:
        S = 4
        f.write(("P6\n%d %d\n255\n" % (W * S, H * S)).encode())
        for y in range(H):
            for _ in range(S):
                for x in range(W):
                    v = 0x30 if bmp[y][x] else 0xF0
                    f.write(bytes([v, v, v]) * S)
    print("\nPPM written to %s" % args.ppm)

    print("tiles md5: %s" % hashlib.md5(bytes(tiles)).hexdigest())
    if not ok:
        print("ERROR: embedded kanji does not match the author's file",
              file=sys.stderr)
        return 1
    return 0


if __name__ == '__main__':
    sys.exit(main())
