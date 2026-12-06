int __stdcall WSAStartup(unsigned short, void *);
__declspec(dllexport) int f(void) { char b[512]; return WSAStartup(0x202, b); }
int __stdcall _DllMainCRTStartup(void *h, unsigned long r, void *p) { (void)h; (void)r; (void)p; return 1; }
