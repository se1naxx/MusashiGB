#!/bin/sh
# Run Claude's $EE test ROM (cart_ext_test.gb) on the real core with the
# real template extension, and check the screen still shows "OK".
# This is the ROM-free regression check for the cart API (Claude, 2026-12-05):
# it verifies the extension interface (bank switching, RAM, .sav, states)
# on the real core, without needing Kirby's ROM.
# Usage: ./run_cart_ext_test.sh [frames]   (default 60)
# Exit 0 = screen md5 matches the baseline ("OK"), 1 = mismatch.
set -e
cd "$(dirname "$0")/../src/test"
BASELINE="50be0417e51fd38caf7923d840652dfd"
FRAMES="${1:-60}"
# Rebuild the probe from the current gb.c + cart_template.c, so a core
# change that breaks the extension is caught here (not by a stale binary).
cc -O2 -o probe_cart_ext_test probe_cart_ext_test.c
# The probe itself checks .sav and state and exits 1 on failure; keep its
# exit code (a pipeline would hide it behind tail's 0).
./probe_cart_ext_test ../../tests/cart_ext_test.gb /tmp/cart_ext_test.ppm "$FRAMES" > /tmp/cart_ext_test.log 2>&1
PROBE_EXIT=$?
tail -4 /tmp/cart_ext_test.log
if [ "$PROBE_EXIT" != "0" ]; then
    echo "CART_EXT_TEST: FAIL (probe checks failed)"
    exit 1
fi
GOT=$(md5sum /tmp/cart_ext_test.ppm | cut -d' ' -f1)
echo "baseline: $BASELINE"
echo "got:      $GOT"
if [ "$GOT" = "$BASELINE" ]; then
    echo "CART_EXT_TEST: PASS (screen shows OK)"
    exit 0
else
    echo "CART_EXT_TEST: FAIL (screen changed; expected OK)"
    exit 1
fi
