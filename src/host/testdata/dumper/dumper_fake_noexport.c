/* dumper_fake_noexport.c — export が足りない偽の吸い出し機プラグイン（本体の頑健性テスト用）
 * dumper_api_version だけを出し、dumper_info と dumper_api を出さない。
 * 本体は、落ちずに読み飛ばし、ログに1行出すはず。 */
#include <stdint.h>
__declspec(dllexport) uint32_t dumper_api_version(void) { return 1; }
int __stdcall _DllMainCRTStartup(void *a, uint32_t b, void *c);
int __stdcall _DllMainCRTStartup(void *a, uint32_t b, void *c) { (void)a; (void)b; (void)c; return 1; }
