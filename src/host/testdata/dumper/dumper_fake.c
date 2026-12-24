/* dumper_fake.c — 本体（MusashiGB）のテストのための偽の吸い出し機プラグイン
 *
 * 機械と話さず、決まった答えを返す。本体の読み込み・メニュー・画面・失敗の扱い・
 * セーブを守る仕組み（退避・比較・ロック）を、実機なしで確かめるためのもの。
 *
 * 何をするかは「ポート名」で決める（DUMPER_CAP_PORT があるので本体が渡す）：
 *   "fake:ok"          ROM 32 KB・セーブ（expected の大きさ）・時計・書き戻しが全部成功
 *   "fake:nodevice"    open が DUMPER_E_NO_DEVICE
 *   "fake:nocart"      ROM / セーブが DUMPER_E_NO_CART
 *   "fake:nosave"      セーブが DUMPER_E_NO_SAVE
 *   "fake:timeout"     どの操作も DUMPER_E_TIMEOUT
 *   "fake:device"      どの操作も DUMPER_E_DEVICE
 *   "fake:cancel"      中止されるまで進み具合を出し続け、DUMPER_E_CANCELLED（10 秒で TIMEOUT）
 *   "fake:small"       ROM / セーブが DUMPER_E_TOO_SMALL（*size に cap+1）
 *   "fake:mbc7"        セーブは expected に関係なく 256 バイト、書き戻しも 256 バイト
 *   "fake:verifybad"   書き戻しは成功と言うが、カートには1バイト違う値が入る（本体の比較が見つけるはず）
 *   "fake:rtcfail"     時計だけ DUMPER_E_DEVICE（本体は時計なしで保存するはず）
 *   "fake:slow"        ok と同じだが、各操作に約 1 秒かけて進み具合を出す（画面の確認用）
 *   "fake:badrom"      ROM の先頭が壊れている（ロゴ領域が空。本体のヘッダー確認が断るはず）
 *
 * 偽のカートのセーブは DLL の中に持つ（最初は 0x5A ^ 番地）。書き戻すとそこに入り、
 * 次の吸い出しで返る。だから本体の「書き戻し → 確認」がそのまま通る。
 *
 * ビルドの違いで、口の確かめ方も試せる：
 *   -DFAKE_BAD_VERSION  dumper_api_version() が 2 を返す（本体は読み込まないはず）
 *   -DFAKE_SHORT_TABLE  表が dumpSave までしかない（caps は ROM|SAVE|PORT。DUMPER_HAS で確かめるはず）
 *   -DFAKE_OLD_INFO     DumperInfo が第3版の形（systems なし）。本体は読み飛ばすはず
 *   -DFAKE_SYSTEMS='"md"' -DFAKE_NAME='"FakeDumperMD"'  ほかの機種用（本体はゲームボーイのときメニューに出さないはず）
 *
 * どの関数も、cart->system が FAKE_SYSTEMS になければ DUMPER_E_UNSUPPORTED を返す。
 *
 * DLL の作り直し（2026-12-24、ロゴ写しの除去で実施）：dumper_plugin.h.ref を
 * ../dumper_plugin.h に置いて（表の大きさを当時のままにするため）、
 *   clang --target=x86_64-pc-windows-msvc -O2 -ffreestanding -fno-builtin
 *     -nostdlib -fuse-ld=lld -shared -mno-stack-arg-probe
 *     -Wl,/entry:_DllMainCRTStartup [-D...] -o dumper_fake.dll
 *     dumper_fake.c <libkernel32.a>
 * 上の -D の違いで badver / short / oldinfo / md の4種も作る。
 */
#if !defined(_WIN32) && !defined(_POSIX_C_SOURCE)
#define _POSIX_C_SOURCE 200809L
#endif
#include "../dumper_plugin.h"

#ifndef FAKE_NAME
#define FAKE_NAME "FakeDumper"
#endif
#ifndef FAKE_SYSTEMS
#define FAKE_SYSTEMS "gb,gbc"
#endif
#define FAKE_SAVE_MAX 0x108000u

/* ---- libc を使わない道具 ---- */
static int streq(const char *a, const char *b) { while (*a && *a == *b) { a++; b++; } return *a == *b; }
static void put(uint8_t *d, uint32_t n, uint8_t v) { for (uint32_t i = 0; i < n; i++) d[i] = v; }

/* ---- 時間（テストの「slow」「cancel」用）。Windows と Linux で別 ---- */
#ifdef _WIN32
__declspec(dllimport) void __stdcall Sleep(uint32_t);
static void sleep_ms(uint32_t ms) { Sleep(ms); }
#else
#include <time.h>
static void sleep_ms(uint32_t ms) { struct timespec t = { ms / 1000, (long)(ms % 1000) * 1000000L }; nanosleep(&t, 0); }
#endif

enum { M_OK, M_NODEVICE, M_NOCART, M_NOSAVE, M_TIMEOUT, M_DEVICE, M_CANCEL, M_SMALL, M_MBC7, M_VERIFYBAD, M_RTCFAIL, M_SLOW, M_BADROM };
static const char *const kModes[] = { "fake:ok", "fake:nodevice", "fake:nocart", "fake:nosave", "fake:timeout", "fake:device",
                                      "fake:cancel", "fake:small", "fake:mbc7", "fake:verifybad", "fake:rtcfail", "fake:slow", "fake:badrom" };

struct DumperSession { int mode; int inUse; };
static struct DumperSession g;
static uint8_t cart[FAKE_SAVE_MAX];
static uint32_t cartInit;

static void hlog(const DumperHost *h, const char *m) { if (h && h->log) h->log(h->user, m); }
static void hprog(const DumperHost *h, uint32_t a, uint32_t t) { if (h && h->progress) h->progress(h->user, a, t); }
static int hcancel(const DumperHost *h) { return h && h->cancelled && h->cancelled(h->user); }

static void cart_reset(void) { for (uint32_t i = 0; i < sizeof cart; i++) cart[i] = (uint8_t)(0x5A ^ i); cartInit = 1; }

/* 進み具合を少しずつ出す。中止されたら CANCELLED。 */
static int walk(const DumperHost *h, uint32_t total) {
    int steps = g.mode == M_SLOW ? 20 : 4;
    for (int i = 1; i <= steps; i++) {
        if (hcancel(h)) { hlog(h, "偽：中止されました"); return DUMPER_E_CANCELLED; }
        if (g.mode == M_SLOW) sleep_ms(50);
        hprog(h, (uint32_t)((uint64_t)total * (uint32_t)i / (uint32_t)steps), total);
    }
    return 0;
}

/* どの操作にも共通の失敗 */
static int common_fail(const DumperHost *h) {
    switch (g.mode) {
    case M_TIMEOUT: hlog(h, "偽：機器からの応答がありません（時間切れ）"); return DUMPER_E_TIMEOUT;
    case M_DEVICE:  hlog(h, "偽：機器からエラーが返されました: FAKE ERROR"); return DUMPER_E_DEVICE;
    case M_CANCEL:
        for (int i = 0; i < 200; i++) {   /* 最大 10 秒 */
            if (hcancel(h)) { hlog(h, "偽：中止されました"); return DUMPER_E_CANCELLED; }
            hprog(h, (uint32_t)i, 200);
            sleep_ms(50);
        }
        hlog(h, "偽：中止されないまま 10 秒たちました");
        return DUMPER_E_TIMEOUT;
    default: return 0;
    }
}

/* cart->system が FAKE_SYSTEMS にあるか（カンマ区切り） */
static int system_ok(const DumperCart *c, const DumperHost *h) {
    if (!c || c->structSize < offsetof(DumperCart, system) + sizeof(c->system) || !c->system) { hlog(h, "偽：カートの情報がありません"); return DUMPER_E_DEVICE; }
    const char *list = FAKE_SYSTEMS;
    while (*list) {
        const char *a = c->system, *b = list;
        while (*a && *b && *b != ',' && *a == *b) { a++; b++; }
        if (*a == 0 && (*b == 0 || *b == ',')) return 0;
        while (*list && *list != ',') list++;
        if (*list == ',') list++;
    }
    hlog(h, "偽：この機種には対応していません");
    return DUMPER_E_UNSUPPORTED;
}
static uint32_t cart_save(const DumperCart *c) { return c->structSize >= offsetof(DumperCart, saveSize) + sizeof(c->saveSize) ? c->saveSize : 0; }
static const uint8_t *cart_hdr(const DumperCart *c) {
    return c->structSize >= offsetof(DumperCart, saveSize) && c->header && c->headerSize >= 0x150 ? c->header : 0;
}

static int f_open(const DumperHost *h, const char *port, DumperSession **out) {
    if (!out) return DUMPER_E_DEVICE;
    *out = 0;
    if (g.inUse) { hlog(h, "偽：すでに開かれています"); return DUMPER_E_DEVICE; }
    int mode = -1;
    for (int i = 0; port && i < (int)(sizeof kModes / sizeof kModes[0]); i++) if (streq(port, kModes[i])) mode = i;
    if (mode < 0) { hlog(h, "偽：知らないポート名です（fake:ok などを使ってください）"); return DUMPER_E_NO_DEVICE; }
    if (mode == M_NODEVICE) { hlog(h, "偽：吸い出し機が見つかりません"); return DUMPER_E_NO_DEVICE; }
    if (!cartInit) cart_reset();
    g.mode = mode; g.inUse = 1;
    hlog(h, "偽：機器を認識しました: FAKE_V1");
    *out = &g;
    return DUMPER_OK;
}

static void f_close(DumperSession *s) { if (s == &g) g.inUse = 0; }

static int ok_sess(DumperSession *s, const DumperHost *h) {
    if (s != &g || !g.inUse) { hlog(h, "偽：開かれていません"); return 0; }
    return 1;
}

static int f_dump_rom(DumperSession *s, const DumperHost *h, const DumperCart *cartInfo, uint8_t *buf, uint32_t cap, uint32_t *size) {
    if (!size || !buf) return DUMPER_E_DEVICE;
    *size = 0;
    if (!ok_sess(s, h)) return DUMPER_E_NO_DEVICE;
    int rc = system_ok(cartInfo, h); if (rc) return rc;
    rc = common_fail(h); if (rc) return rc;
    if (g.mode == M_NOCART) { hlog(h, "偽：カセットが読めません"); return DUMPER_E_NO_CART; }
    const uint32_t n = 32 * 1024;
    if (g.mode == M_SMALL || cap < n) { *size = g.mode == M_SMALL ? cap + 1 : n; hlog(h, "偽：受け取る場所が足りません"); return DUMPER_E_TOO_SMALL; }
    for (uint32_t i = 0; i < n; i++) buf[i] = (uint8_t)(i * 7 + 3);
    put(buf + 0x100, 4, 0); buf[0x101] = 0xC3; buf[0x102] = 0x50; buf[0x103] = 0x01;   /* nop; jp $0150 */
    /* Logo area: a generated pattern, no copy of the real logo bytes
       (fake:badrom zeroes it). The host checks the area against the
       real logo's SHA-256 only, so the Windows tests swap the
       expected hash to this pattern's hash while dumping
       (useFakeDumperLogoHash in dumper_plugin_windows_test.go). */
    for (int i = 0; i < 48; i++) buf[0x104 + i] = g.mode == M_BADROM ? 0 : (uint8_t)(i * 37 + 11);
    const char title[16] = "FAKEDUMPER";
    for (int i = 0; i < 16; i++) buf[0x134 + i] = (uint8_t)title[i];
    buf[0x143] = 0; buf[0x144] = buf[0x145] = 0; buf[0x146] = 0;
    buf[0x147] = 0x00; buf[0x148] = 0x00; buf[0x149] = 0x00; buf[0x14A] = 1; buf[0x14B] = 0x33; buf[0x14C] = 0;
    uint8_t x = 0; for (int i = 0x134; i < 0x14D; i++) x = (uint8_t)(x - buf[i] - 1);
    buf[0x14D] = x;
    uint16_t gs = 0; for (uint32_t i = 0; i < n; i++) if (i != 0x14E && i != 0x14F) gs = (uint16_t)(gs + buf[i]);
    buf[0x14E] = (uint8_t)(gs >> 8); buf[0x14F] = (uint8_t)gs;
    if ((rc = walk(h, n))) return rc;
    *size = n;
    return 0;
}

static int f_dump_save(DumperSession *s, const DumperHost *h, const DumperCart *cartInfo,
                       uint8_t *buf, uint32_t cap, uint32_t *size) {
    if (!size || !buf) return DUMPER_E_DEVICE;
    *size = 0;
    if (!ok_sess(s, h)) return DUMPER_E_NO_DEVICE;
    int rc = system_ok(cartInfo, h); if (rc) return rc;
    uint32_t expected = cart_save(cartInfo);
    rc = common_fail(h); if (rc) return rc;
    if (g.mode == M_NOCART) { hlog(h, "偽：カセットが読めません"); return DUMPER_E_NO_CART; }
    if (g.mode == M_NOSAVE || expected == 0) { hlog(h, "偽：カセットにセーブデータ（SRAM）がありません"); return DUMPER_E_NO_SAVE; }
    uint32_t n = g.mode == M_MBC7 ? 256 : expected;
    if (n > sizeof cart) n = sizeof cart;
    if (g.mode == M_SMALL || cap < n) { *size = g.mode == M_SMALL ? cap + 1 : n; hlog(h, "偽：受け取る場所が足りません"); return DUMPER_E_TOO_SMALL; }
    if ((rc = walk(h, n))) return rc;
    for (uint32_t i = 0; i < n; i++) buf[i] = cart[i];
    *size = n;
    return 0;
}

static int f_dump_clock(DumperSession *s, const DumperHost *h, const DumperCart *cartInfo,
                        uint8_t *buf, uint32_t cap, uint32_t *size) {
    if (!size || !buf) return DUMPER_E_DEVICE;
    *size = 0;
    if (!ok_sess(s, h)) return DUMPER_E_NO_DEVICE;
    int rc = system_ok(cartInfo, h); if (rc) return rc;
    rc = common_fail(h); if (rc) return rc;
    if (g.mode == M_RTCFAIL) { hlog(h, "偽：機器からエラーが返されました: No RTC"); return DUMPER_E_DEVICE; }
    if (cap < 5) { *size = 5; hlog(h, "偽：時計を受け取る場所が足りません"); return DUMPER_E_TOO_SMALL; }
    buf[0] = 45; buf[1] = 59; buf[2] = 23; buf[3] = 0x2C; buf[4] = 0x01;   /* 23:59:45、300 日目（gb の MBC3 の形） */
    *size = 5;
    return 0;
}

static int f_restore(DumperSession *s, const DumperHost *h, const DumperCart *cartInfo,
                     const uint8_t *data, uint32_t size, uint32_t *written) {
    if (!written) return DUMPER_E_DEVICE;
    *written = 0;
    if (!ok_sess(s, h)) return DUMPER_E_NO_DEVICE;
    int rc0 = system_ok(cartInfo, h); if (rc0) return rc0;
    const uint8_t *hdr = cart_hdr(cartInfo);
    if (hdr && hdr[0x147] == 32) { hlog(h, "偽：MBC6 の書き戻しは未対応です"); return DUMPER_E_UNSUPPORTED; }
    int rc = common_fail(h); if (rc) return rc;
    if (g.mode == M_NOSAVE) { hlog(h, "偽：機器からエラーが返されました: Cart has no SRAM"); return DUMPER_E_NO_SAVE; }
    if (!data || size == 0) { hlog(h, "偽：書き戻すセーブデータが空です"); return DUMPER_E_DEVICE; }
    uint32_t n = size;
    if (g.mode == M_MBC7 && n > 256) { hlog(h, "偽：MBC7 の EEPROM サイズは 256 バイトでした"); n = 256; }
    if (n > sizeof cart) n = sizeof cart;
    if ((rc = walk(h, n))) return rc;
    for (uint32_t i = 0; i < n; i++) cart[i] = data[i];
    if (g.mode == M_VERIFYBAD) cart[n / 2] ^= 0x01;
    *written = n;
    return 0;
}

#ifdef FAKE_SHORT_TABLE
#define FAKE_CAPS (DUMPER_CAP_ROM | DUMPER_CAP_SAVE | DUMPER_CAP_PORT)
#define FAKE_API_SIZE (offsetof(DumperApi, dumpSave) + sizeof(void *))
#else
#define FAKE_CAPS (DUMPER_CAP_ROM | DUMPER_CAP_SAVE | DUMPER_CAP_CLOCK | DUMPER_CAP_RESTORE | DUMPER_CAP_PORT)
#define FAKE_API_SIZE sizeof(DumperApi)
#endif

#ifdef FAKE_OLD_INFO
/* 第3版の形（systems がない）。第3版の DLL は関数の引数が違うので、本体は読み飛ばすはず */
#define FAKE_INFO_SIZE offsetof(DumperInfo, systems)
#else
#define FAKE_INFO_SIZE sizeof(DumperInfo)
#endif
static const DumperInfo kInfo = { DUMPER_API_VERSION, (uint32_t)FAKE_INFO_SIZE, FAKE_NAME, "1.1", FAKE_CAPS, FAKE_SYSTEMS };
static const DumperApi kApi = {
    DUMPER_API_VERSION, (uint32_t)FAKE_API_SIZE,
    f_open, f_close, f_dump_rom, f_dump_save,
#ifdef FAKE_SHORT_TABLE
    0, 0   /* 表の外（structSize より後ろ）。本体は読まないはず */
#else
    f_dump_clock, f_restore
#endif
};

#ifdef FAKE_BAD_VERSION
DUMPER_EXPORT uint32_t dumper_api_version(void) { return 2; }
#else
DUMPER_EXPORT uint32_t dumper_api_version(void) { return DUMPER_API_VERSION; }
#endif
DUMPER_EXPORT const DumperInfo *dumper_info(void) { return &kInfo; }
DUMPER_EXPORT const DumperApi *dumper_api(void) { return &kApi; }

#ifdef FAKE_SHORT_TABLE
/* 未使用の警告を消す */
void *fake_unused_short[] = { (void *)f_dump_clock, (void *)f_restore };
#endif

#ifdef _WIN32
int __stdcall _DllMainCRTStartup(void *a, uint32_t b, void *c);
int __stdcall _DllMainCRTStartup(void *a, uint32_t b, void *c) { (void)a; (void)b; (void)c; return 1; }
void *memset(void *d, int c, size_t n);
void *memset(void *d, int c, size_t n) { uint8_t *p = d; while (n--) *p++ = (uint8_t)c; return d; }
void *memcpy(void *d, const void *s, size_t n);
void *memcpy(void *d, const void *s, size_t n) { uint8_t *p = d; const uint8_t *q = s; while (n--) *p++ = *q++; return d; }
#endif
