#!/bin/sh
# Builds MusashiGB.exe and plugins/gb.dll into ../dist/MusashiGB
# Needs: Go 1.21+ and clang + lld (any OS). No C runtime / MinGW required.
set -e
cd "$(dirname "$0")"
OUT=../dist/MusashiGB
mkdir -p "$OUT/plugins" "$OUT/roms" "$OUT/saves" "$OUT/states" "$OUT/bios"
# Ship the (empty) bios folder with its README. No BIOS file is ever bundled.
cp bios/README.md "$OUT/bios/README.md"

clang --target=x86_64-pc-windows-msvc -O2 -ffreestanding -fno-builtin -nostdlib -fuse-ld=lld -shared \
      -DGB_FREESTANDING -mno-stack-arg-probe -Wl,/entry:_DllMainCRTStartup \
      -o "$OUT/plugins/gb.dll" core/gb.c
rm -f "$OUT/plugins/gb.lib"

(cd host && GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -H windowsgui" -o "../$OUT/MusashiGB.exe" .)

# core self-test on the build machine (optional)
if command -v cc >/dev/null 2>&1; then
  (cd test && cc -O2 -o test test.c && ./test)
fi
echo "done: $OUT"
