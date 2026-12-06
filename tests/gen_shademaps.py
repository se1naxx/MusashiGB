#!/usr/bin/env python3
"""Convert expected PNGs to raw shade-map files (23040 bytes, one shade
0..3 per pixel, row-major) for run_testrom.c image comparison.

Mealybug: expected PNG is L mode, values 0/85/170/255 -> shade
  (255-v+42)//85  (255->0, 170->1, 85->2, 0->3).
dmg-acid2: reference PNG is L mode; shade = nearest of [255,170,85,0].
Writes to tests/shademaps/<name>.shade next to this script's tree.
"""
import argparse
import os, sys
from PIL import Image

HERE = os.path.dirname(os.path.abspath(__file__))
OUT = os.path.join(HERE, "shademaps")
# Defaults are this machine's local checkouts; pass --mealybug-expected /
# --acid2-ref to point at your own copies (see tests/README.md).
MEALYBUG_EXP_DEFAULT = os.path.expanduser(
    "~/workspace/gb-from-scratch/reference/mealybug-tearoom-tests/expected/DMG-blob")
ACID2_REF_DEFAULT = "/tmp/dmg-acid2-master/img/reference-dmg.png"
LEVELS = [255, 170, 85, 0]

def mealybug_shade(v):
    return (255 - v + 42) // 85

def acid2_shade(v):
    return min(range(4), key=lambda i: abs(v - LEVELS[i]))

def convert(png_path, out_path, fn):
    im = Image.open(png_path).convert("L")
    assert im.size == (160, 144), f"{png_path}: {im.size}"
    data = bytes(fn(v) for v in im.getdata())
    assert len(data) == 160 * 144
    with open(out_path, "wb") as f:
        f.write(data)
    return out_path

def main():
    ap = argparse.ArgumentParser(
        description="Convert expected PNGs to .shade files (tests/shademaps/).")
    ap.add_argument("--mealybug-expected", default=MEALYBUG_EXP_DEFAULT,
                    help="Mealybug expected PNG dir (DMG-blob)")
    ap.add_argument("--acid2-ref", default=ACID2_REF_DEFAULT,
                    help="dmg-acid2 reference PNG (img/reference-dmg.png)")
    args = ap.parse_args()
    os.makedirs(OUT, exist_ok=True)
    n = 0
    for fn in sorted(os.listdir(args.mealybug_expected)):
        if not fn.endswith(".png"):
            continue
        name = fn[:-4]
        convert(os.path.join(args.mealybug_expected, fn),
                os.path.join(OUT, name + ".shade"), mealybug_shade)
        n += 1
    convert(args.acid2_ref, os.path.join(OUT, "dmg-acid2.shade"), acid2_shade)
    n += 1
    print(f"wrote {n} shade maps to {OUT}")
    return 0

if __name__ == "__main__":
    sys.exit(main())
