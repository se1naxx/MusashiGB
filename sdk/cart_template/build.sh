#!/bin/sh
# Linux / macOS: build the Windows DLL with clang + lld, then run the test.
set -e
cd "$(dirname "$0")"
clang --target=x86_64-pc-windows-msvc -O2 -ffreestanding -fno-builtin -nostdlib -fuse-ld=lld -shared \
      -mno-stack-arg-probe -Wall -Wextra -Wl,/entry:_DllMainCRTStartup -Wl,/Brepro -o cart_template.dll cart_template.c
rm -f cart_template.lib
cc -O1 -o /tmp/cart_template_test cart_template_test.c && /tmp/cart_template_test
