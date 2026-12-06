#!/usr/bin/env python3
"""Render the MusashiGB boot logo variant E (kanji + "GB") as 12x2 Game Boy
tiles (96x16 px, 2bpp) for the built-in boot logo animation. Outputs a C
array + a PPM preview.

Layout: 24 tiles (tiles 1-24), rows 8-9, cols 4-15 of the BG map.
  - kanji (32x14 px) at x=20, rows 1-14 of the 16px logo area
  - "GB" (8x8 glyphs) at x=58, rows 4-11
Colors: bit=1 -> color 1 (dark), bit=0 -> color 0 (light).
2bpp: low plane = bitmap bits, high plane = 0x00.
Same tile format as make_musashi_logo.py (the "MusashiGB" text logo).

The kanji bitmap below is the approved variant-E artwork: it was traced
pixel-for-pixel from the reference sheet logo_kanji3.png (variant E,
"fixed: kanji MUSASHI + GB", chosen by the author 2026-12-06). Re-rendering
the kanji from the NotoSansCJK font with PIL does NOT reproduce the sheet
(the strokes come out thinner; best attempt differed in ~27% of pixels),
so the approved pixels are embedded here verbatim. The script verifies
them against the sheet when it is present (see --sheet).
The "GB" glyphs are the same 8x8 glyphs as make_musashi_logo.py and match
the sheet exactly.
"""

import argparse
import os
import sys

# Kanji "Musashi" (武蔵), 32 wide x 14 tall, '#' = dark pixel.
# x=20..51, logo rows 1..14. Traced from logo_kanji3.png variant E
# (each logical pixel is a uniform 6x6 block in the sheet).
KANJI = [
    ".........##.#........#....##....",
    ".#######.##.##...###############",
    ".........##..##..##############.",
    ".........##..........#....#..#..",
    "################...##.#########.",
    "################..##############",
    ".....#....#.......##......##....",
    ".##.##....##......##########.##.",
    ".##.#####.##......###.##..##.#..",
    ".##.#####.##......############..",
    ".##.##....##......###....#.###..",
    ".##.##....##......#.######.##...",
    ".##.##.....##..#.##.#.##...##...",
    ".##.######.##.##.##.#########.##",
]

# 8x8 glyphs, one byte per row, MSB = leftmost pixel (same as
# make_musashi_logo.py).
GLYPHS = {
    'G': [0x7C, 0x82, 0x80, 0x80, 0x8E, 0x82, 0x82, 0x7C],
    'B': [0xFC, 0x82, 0x82, 0xFC, 0x82, 0x82, 0x82, 0xFC],
}

W, H = 96, 16
KANJI_X = 20
GB_X = 58
GB_Y = 4


def build_bitmap():
    # bitmap[y][x], 1 = dark pixel
    bmp = [[0] * W for _ in range(H)]
    for r, row in enumerate(KANJI):
        assert len(row) == 32
        for c, ch in enumerate(row):
            if ch == '#':
                bmp[1 + r][KANJI_X + c] = 1
    for ci, ch in enumerate('GB'):
        g = GLYPHS[ch]
        for r in range(8):
            for c in range(8):
                if (g[r] >> (7 - c)) & 1:
                    bmp[GB_Y + r][GB_X + ci * 8 + c] = 1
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


def check_sheet(path, bmp):
    """Compare the assembled bitmap against the E variant in the sheet.
    The sheet band is 576x84 at 6x scale, x offset 16, E band y offset 166;
    it shows logo rows 1..14."""
    try:
        from PIL import Image
    except ImportError:
        print("sheet check skipped: PIL not available")
        return True
    if not os.path.exists(path):
        print("sheet check skipped: %s not found" % path)
        return True
    im = Image.open(path).convert('L')
    diff = 0
    for r in range(14):
        for c in range(96):
            dark = 0
            for dy in range(6):
                for dx in range(6):
                    if im.getpixel((16 + c * 6 + dx, 166 + r * 6 + dy)) < 128:
                        dark += 1
            want = 1 if dark >= 18 else 0
            if bmp[1 + r][c] != want:
                diff += 1
    print("sheet check vs %s: %d differing pixels / 1344" % (path, diff))
    return diff == 0


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--sheet', default=os.path.expanduser(
        '~/workspace/logo_kanji3.png'))
    ap.add_argument('--ppm', default='/tmp/musashi_logo_e.ppm')
    ap.add_argument('--no-sheet-check', action='store_true')
    args = ap.parse_args()

    bmp = build_bitmap()

    # ASCII preview
    for row in bmp:
        print(''.join('#' if p else '.' for p in row))

    ok = True
    if not args.no_sheet_check:
        ok = check_sheet(args.sheet, bmp)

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

    import hashlib
    print("tiles md5: %s" % hashlib.md5(bytes(tiles)).hexdigest())
    if not ok:
        print("ERROR: bitmap does not match the reference sheet", file=sys.stderr)
        return 1
    return 0


if __name__ == '__main__':
    sys.exit(main())
