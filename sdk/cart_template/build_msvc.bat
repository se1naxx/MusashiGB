@echo off
rem Visual Studio: run this in "x64 Native Tools Command Prompt for VS".
rem /GS- and /NODEFAULTLIB: no C runtime (the extension must not use libc).
cl /nologo /O2 /GS- /W3 /c cart_template.c || exit /b 1
link /nologo /DLL /NODEFAULTLIB /ENTRY:_DllMainCRTStartup /OUT:cart_template.dll cart_template.obj || exit /b 1
del cart_template.obj cart_template.lib cart_template.exp 2>nul
echo built cart_template.dll
