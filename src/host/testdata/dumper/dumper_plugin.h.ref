/* dumper_plugin.h — MusashiGB 吸い出し機プラグインの口 v1（第4版：機種を問わない形）
 *
 * 2026-12-05 Claude。第3版（合意済み、md5 24c4b854…）からの直し。0.8.3 を配る前なので v1 のまま変える。
 *   - ゲームボーイ専用だった所を、機種を問わない形にした（将来のメガドライブなどのため）。
 *   - DumperInfo に systems（対応する機種）を足した。
 *   - hdr0150 をやめ、カートの情報を DumperCart にまとめた（ヘッダーの長さは機種ごと）。
 *   - 時計を dumpRtc（MBC3 の 5 バイト）から dumpClock（機種ごとの形、長さは可変）にした。
 *   - ROM の上限の固定値をやめた（機種で大きく違う）。足りなければ TOO_SMALL と必要な大きさを返す。
 *
 * 置き場所：plugins\dumper_<名前>.dll
 * DLL が出す関数は3つ：
 *     uint32_t          dumper_api_version(void);   // DUMPER_API_VERSION を返す
 *     const DumperInfo *dumper_info(void);
 *     const DumperApi  *dumper_api(void);
 *
 * 約束（第3版から変わらない）
 *  - 本体は DLL の関数を「裏のスレッド」から呼ぶ。表のスレッドからは呼ばない。
 *  - 同時に開くセッションは1つだけ。open から close まで、同じスレッドから呼ぶ。
 *  - 時間切れは DLL が自分で持つ。機械が黙っても、決まった時間で必ず戻る。
 *  - データは本体が用意した場所に書く。DLL はメモリを確保して返さない。
 *  - ファイル（ROM / セーブ）を書くのは本体だけ。DLL は生のバイトを渡すだけ。
 *  - 失敗するときは、詳しい文を host->log で1行送ってから負の値を返す。
 *  - DLL は OS の機能（COM ポート、USB など）を使ってよい。
 */
#ifndef MUSASHI_DUMPER_PLUGIN_H
#define MUSASHI_DUMPER_PLUGIN_H

#include <stdint.h>
#include <stddef.h>

#ifdef __cplusplus
extern "C" {
#endif

#define DUMPER_API_VERSION 1

/* できること（DumperInfo.caps）。機種によってできないことは、その関数が DUMPER_E_UNSUPPORTED を返す。 */
#define DUMPER_CAP_ROM     0x01u  /* ROM の吸い出し */
#define DUMPER_CAP_SAVE    0x02u  /* セーブの吸い出し */
#define DUMPER_CAP_CLOCK   0x04u  /* カートの時計の吸い出し */
#define DUMPER_CAP_RESTORE 0x08u  /* セーブの書き戻し */
#define DUMPER_CAP_PORT    0x10u  /* ポートの選択が要る（COM ポートなど） */

#define DUMPER_OK             0
#define DUMPER_E_NO_DEVICE   -1  /* ポートが開けない・機械が答えない */
#define DUMPER_E_NO_CART     -2  /* カートが挿さっていない・読めない */
#define DUMPER_E_NO_SAVE     -3  /* このカートにセーブがない */
#define DUMPER_E_CANCELLED   -4  /* host->cancelled が 1 を返した */
#define DUMPER_E_TIMEOUT     -5  /* 機械が決まった時間答えなかった */
#define DUMPER_E_TOO_SMALL   -6  /* 本体の用意した buf が足りない（*size に必要な大きさ） */
#define DUMPER_E_DEVICE      -7  /* そのほか機械の側の失敗 */
#define DUMPER_E_UNSUPPORTED -8  /* この機種・このカートではできない */

typedef struct DumperInfo {
    uint32_t    apiVersion;   /* = DUMPER_API_VERSION */
    uint32_t    structSize;   /* = sizeof(DumperInfo) */
    const char *name;         /* メニューに出す名前（UTF-8）。例 "CheapDumperJP" */
    const char *version;      /* プラグインの版（UTF-8） */
    uint32_t    caps;         /* DUMPER_CAP_* */
    const char *systems;      /* 対応する機種。ゲーム機のプラグインと同じ名前をカンマで。例 "gb,gbc" "md" */
} DumperInfo;

typedef struct DumperHost {
    void *user;
    void (*progress)(void *user, uint32_t done, uint32_t total);
    void (*log)(void *user, const char *utf8);   /* 1行。呼ばれている間だけ有効 */
    int  (*cancelled)(void *user);               /* 1 = 中止して戻る */
} DumperHost;

/* どのカートを扱うか。本体が用意して、各関数に渡す。 */
typedef struct DumperCart {
    uint32_t       structSize;   /* = sizeof(DumperCart)。後ろに足した欄はこれで確かめる */
    const char    *system;       /* DumperInfo.systems のうちの1つ。例 "gb" */
    const uint8_t *header;       /* 今読み込んでいるゲームの ROM の先頭。ROM の吸い出しでは NULL */
    uint32_t       headerSize;   /* 本体が渡す長さ（gb/gbc は 0x150、md は 0x200 など。機種の決まりは sdk の文書） */
    uint32_t       saveSize;     /* 本体がヘッダーから出したセーブの大きさ（目安）。分からなければ 0 */
} DumperCart;

typedef struct DumperSession DumperSession;

typedef struct DumperApi {
    uint32_t apiVersion;   /* = DUMPER_API_VERSION */
    uint32_t structSize;   /* = sizeof(DumperApi)。後ろに足した関数はこれで確かめる */

    int  (*open)(const DumperHost *h, const char *port, DumperSession **out);
    void (*close)(DumperSession *s);

    /* ROM の吸い出し。cart->header は NULL（まだ分からない）。 */
    int (*dumpRom)(DumperSession *s, const DumperHost *h, const DumperCart *cart,
                   uint8_t *buf, uint32_t cap, uint32_t *size);

    /* セーブの吸い出し。本当の大きさが cart->saveSize と違うとき（gb の MBC7 など）は、そちらを *size に返してよい。
     * 大きさが正しいかの最終判断は本体がする。 */
    int (*dumpSave)(DumperSession *s, const DumperHost *h, const DumperCart *cart,
                    uint8_t *buf, uint32_t cap, uint32_t *size);

    /* カートの時計の吸い出し。中身の形は機種ごと（gb の MBC3 は秒・分・時・日下位・日上位＋制御の 5 バイト）。
     * 未使用ビットを消すのも、セーブファイルに付けるのも本体。 */
    int (*dumpClock)(DumperSession *s, const DumperHost *h, const DumperCart *cart,
                     uint8_t *buf, uint32_t cap, uint32_t *size);

    /* セーブの書き戻し。*written に本当に書いた大きさ。退避と確認は本体がする。 */
    int (*restoreSave)(DumperSession *s, const DumperHost *h, const DumperCart *cart,
                       const uint8_t *data, uint32_t size, uint32_t *written);
} DumperApi;

/* 表・構造体に欄があるかを確かめる */
#define DUMPER_HAS(api, field) \
    ((api)->structSize >= offsetof(DumperApi, field) + sizeof((api)->field) && (api)->field != NULL)
#define DUMPER_INFO_HAS(info, field) \
    ((info)->structSize >= offsetof(DumperInfo, field) + sizeof((info)->field))

#ifdef _WIN32
#define DUMPER_EXPORT __declspec(dllexport)
#else
#define DUMPER_EXPORT __attribute__((visibility("default")))
#endif

#ifdef __cplusplus
}
#endif
#endif /* MUSASHI_DUMPER_PLUGIN_H */
