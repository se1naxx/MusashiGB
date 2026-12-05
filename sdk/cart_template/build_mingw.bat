@echo off
rem MinGW-w64 (x86_64): gcc must be on PATH.
gcc -O2 -shared -nostdlib -ffreestanding -fno-builtin -Wall -o cart_template.dll cart_template.c -Wl,-e,_DllMainCRTStartup || exit /b 1
echo built cart_template.dll
