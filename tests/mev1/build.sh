#!/bin/sh
# build.sh - Build the MEV1 (MusashiGB Evidence v1) test ROMs.
# Requires RGBDS (rgbasm / rgblink / rgbfix), v1.0.4 or later.
#   https://github.com/gbdev/rgbds/releases
# Usage: sh build.sh
# Output: mev_selftest.gb, stat_edge.gb, malice_v5.gb, serial_xfer.gb
# (32 KB each, ROM-only, no MBC, no RAM).
set -e
cd "$(dirname "$0")"
# RGBDS on PATH, or the VM install at ~/workspace/rgbds (see README).
if ! command -v rgbasm >/dev/null 2>&1; then
    if [ -x "$HOME/workspace/rgbds/rgbasm" ]; then
        PATH="$HOME/workspace/rgbds:$PATH"
    else
        echo "rgbasm not found. Install RGBDS v1.0.4+ (https://github.com/gbdev/rgbds/releases)" >&2
        exit 1
    fi
fi
for r in mev_selftest stat_edge malice_v5 serial_xfer mev1_menu musashi_suite_all; do
    rgbasm -o "$r.o" "$r.asm"
    rgblink -o "$r.gb" "$r.o"
    rgbfix -v -p 0xFF "$r.gb"
    rm -f "$r.o"
    echo "$r.gb built"
done
md5sum *.gb
