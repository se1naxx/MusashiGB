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
#define DUMPER_CAP_FLASH   0x20u  /* カートのフラッシュに書く（gb は GB メモリの空きブロックだけ、W1） */
#define DUMPER_CAP_MAP     0x40u  /* GB メモリの隠れた地図（256 バイト）を読む */
#define DUMPER_CAP_MAPW    0x80u  /* GB メモリの隠れた地図に書く（W2） */
#define DUMPER_CAP_REWRITE 0x100u /* GB メモリをまるごと消して書き直す（rewriteAll） */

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

    /* ここから後ろは 2026-12-18 に v1 のまま末尾へ追加（append-only）。
     * 並びは writeFlash、dumpMap、writeMap で固定。古い DLL は structSize が
     * 短いので、本体は DUMPER_HAS で確かめてからだけ呼ぶ。本体は W2 登録で writeMap を呼ぶ。 */

    /* カートのフラッシュに書く。gb では GB メモリカートリッジの空きブロック
     * （0x60000 以上）だけ（W1）。start・size は 128 の倍数。
     * *written に、書けて読み戻しの照合も合った大きさ。
     * 書く前の確認（計画の検証・控え・確認画面）は本体がする。
     * DLL とファームは、書いてよいカートか・範囲の中か・書く先が空いているかを
     * それぞれもう一度確かめ、違えば何も書かずに DUMPER_E_UNSUPPORTED。
     * 読み戻しが合わなければ、その場で止めて DUMPER_E_DEVICE（再試行しない）。 */
    int (*writeFlash)(DumperSession *s, const DumperHost *h, const DumperCart *cart,
                      uint32_t start, const uint8_t *data, uint32_t size, uint32_t *written);

    /* GB メモリカートリッジの隠れた地図（256 バイト）を読む。読むだけ。
     * GB メモリ以外は DUMPER_E_UNSUPPORTED。
     * cap が 256 より小さければ DUMPER_E_TOO_SMALL（*size = 256）。 */
    int (*dumpMap)(DumperSession *s, const DumperHost *h, const DumperCart *cart,
                   uint8_t *buf, uint32_t cap, uint32_t *size);

    /* GB メモリの隠れた地図に書く（W2）。data は地図の前半 128 バイトだけ（size = 128。
     * 8 項目と書き込みの記録。dumpMap が返す 256 バイトの後半は渡さない）。ほかの大きさは
     * DUMPER_E_UNSUPPORTED。本体は空き項目と控えを確かめてから呼び、書いたあと読み戻して
     * 照合する。*written に書けた大きさ（128）。 */
    int (*writeMap)(DumperSession *s, const DumperHost *h, const DumperCart *cart,
                    const uint8_t *data, uint32_t size, uint32_t *written);

    /* 2026-12-19 追加（append-only）。GB メモリカートリッジを、チップごと消してから
     * まるごと書き直す（リコの決定：FlashGBX と同じ「全部消して全部書く」形）。
     * flash はフラッシュ 1MB まるごと（flashSize = 0x100000）、map は地図の前半 128 バイト。
     * 順番：チップを消す → 全部 FF か確かめる → flash を書く → 地図を消して書く →
     *       フラッシュ全部と地図を読み戻して照合。
     * 消す前の控え（rom・sav・map）と確認画面は本体の仕事で、呼ぶ前に済ませる。
     * DLL は、GB メモリであること（フラッシュの ID）・大きさ・書く中身のヘッダーが正しいこと・
     * メニューの頭（0x0104〜0x0133）が今のカートと同じこと・地図の 0x6E〜0x7F が今のカートと同じことを
     * 確かめ、違えば何も消さずに DUMPER_E_UNSUPPORTED。ただし今のカートの側が消えている（全部 FF）
     * ところは比べない。途中で失敗して空になったカートに、控えを書き戻せるようにするため。
     * 消し始めたあとは取り消しを受けない（途中でやめるとカートが空になるため）。
     * 失敗したら DUMPER_E_DEVICE / DUMPER_E_TIMEOUT で止める（再試行しない）。本体は控えから書き直せる。
     * *written は、読み戻しまで合ったときに flashSize、それ以外は 0。セーブ（SRAM）には触らない。 */
    int (*rewriteAll)(DumperSession *s, const DumperHost *h, const DumperCart *cart,
                      const uint8_t *flash, uint32_t flashSize,
                      const uint8_t *map, uint32_t mapSize, uint32_t *written);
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
