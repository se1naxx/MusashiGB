/* filter_plugin.h — MusashiGB 画面フィルタープラグインの口 v1（第1版・案）
 *
 * 2026-12-06 Claude。Muse の「今の画面の描き方」（claude_filter_rendering.md）をもとにした案。
 *
 * 置き場所：plugins\filter_<名前>.dll（ファイル名は小文字）
 * DLL が出す関数は3つ：
 *     uint32_t          filter_api_version(void);   // FILTER_API_VERSION を返す
 *     const FilterInfo *filter_info(void);
 *     const FilterApi  *filter_api(void);
 *
 * 流れ（本体）
 *   コア → capture() → 残像（ghost=） → [ フィルター：整数 k 倍 ] → GDI でウィンドウに合わせる
 *   プラグインは「なし／スムーズ／スキャンライン／LCDグリッド／Scale2x」と同じ場所に入る。
 *   本体の 5 つはそのまま残り、プラグインはメニューの後ろに足される。
 *
 * 約束
 *  - 計算だけをする。ファイル・ネット・レジストリ・ほかのプロセスには触らない。
 *    スレッドも作らない。OS の機能は使わない（本体は将来、DLL の import を見て断ってよい）。
 *  - 本体は描画のスレッドから呼ぶ。1 つのセッションは同じスレッドからだけ呼ぶ。
 *  - 速さ：160×144・k=4 で 1 フレーム 2 ms 以内を目安にする。
 *  - 入力はパレット・色補正をかけ終わった RGB。色補正をもう一度かけない。
 *  - 書いてよいのは本体が渡した dst だけ。メモリを確保して返さない（自分の状態は open で確保してよい）。
 *  - 失敗したら負の値を返す。本体はそのセッションを閉じ、そのプレイ中は「なし」に戻す。
 *  - 通信プレイの 2 画面は、別々のセッション（open を 2 回）。
 */
#ifndef MUSASHI_FILTER_PLUGIN_H
#define MUSASHI_FILTER_PLUGIN_H

#include <stdint.h>
#include <stddef.h>

#ifdef __cplusplus
extern "C" {
#endif

#define FILTER_API_VERSION 1

/* 画面の種類（FilterFrame.system） */
#define FILTER_SYS_DMG 1u   /* 初代・ポケット（160×144、パレット済み） */
#define FILTER_SYS_CGB 2u   /* カラー（160×144、色補正は本体の設定どおり済み） */
#define FILTER_SYS_SGB 3u   /* スーパーゲームボーイ（256×224、中の GB 画面は (48,40) から 160×144） */

/* FilterInfo.systems：対応する画面のビット。0 のプラグインは読み込まない */
#define FILTER_SYS_BIT(s) (1u << (s))

/* FilterInfo.caps */
#define FILTER_CAP_HISTORY 0x01u  /* 前のフレームを自分で覚えている（にじみなど）。本体は reset を呼ぶ */
#define FILTER_CAP_NO_GHOST 0x02u /* 本体の残像（ghost=）を止めてほしい（自分でにじみをやるので二重にしない） */
#define FILTER_CAP_SMOOTH  0x04u  /* 最後の GDI 拡大を HALFTONE（なめらか）にしてほしい。なければ COLORONCOLOR */

#define FILTER_OK          0
#define FILTER_E_PARAM    -1   /* 渡された値がおかしい（大きさ・倍率など） */
#define FILTER_E_NOMEM    -2   /* open で状態を確保できない */
#define FILTER_E_UNSUPPORTED -3 /* この画面の種類・倍率ではできない */

typedef struct FilterInfo {
    uint32_t    apiVersion;   /* = FILTER_API_VERSION */
    uint32_t    structSize;   /* = sizeof(FilterInfo) */
    const char *name;         /* メニュー・プラグイン情報に出す名前（UTF-8） */
    const char *version;      /* プラグインの版（UTF-8） */
    uint32_t    caps;         /* FILTER_CAP_* */
    uint32_t    systems;      /* FILTER_SYS_BIT(...) の和 */
    uint32_t    scales;       /* 使える倍率のビット。bit k = k 倍（k は 1〜8）。例 Scale2x 固定なら 1u<<2 */
    const char *variants;     /* 種類の名前を '\n' で区切る（UTF-8）。NULL か "" なら種類は 1 つ。
                                 例 "初代の液晶\nポケットの液晶"。メニューには「名前：種類」で並ぶ */
} FilterInfo;

typedef struct FilterSession FilterSession;

typedef struct FilterOpen {
    uint32_t structSize;   /* = sizeof(FilterOpen) */
    uint32_t variant;      /* variants の何番目か（0 から） */
    uint32_t system;       /* FILTER_SYS_* */
    uint32_t width, height;/* 入力の大きさ（160×144 か 256×224） */
    uint32_t scale;        /* k。scales にある倍率だけ渡す */
} FilterOpen;

typedef struct FilterFrame {
    uint32_t        structSize;  /* = sizeof(FilterFrame) */
    const uint32_t *src;         /* 0x00RRGGBB、行優先、上から下 */
    uint32_t        srcStride;   /* 1 行の画素数（width 以上） */
    uint32_t       *dst;         /* 本体が用意。width*k × height*k */
    uint32_t        dstStride;   /* 1 行の画素数（width*k 以上） */
    uint32_t        frame;       /* 何フレーム目か（1 ずつ増える。飛んだら本体が reset を先に呼ぶ） */
    uint64_t        totalFrame;  /* ゲームが実際に進めたフレームの通し番号（0.8.7 で追加）。
                                    emu_run_frame / 通信プレイの 1 フレーム分 / デバッガの 1 フレーム送りの
                                    たびに 1 増える。MusashiGB を閉じるまで 0 に戻らず、リセット・
                                    ステートロード・ROM 交換・巻き戻しでも減らない。飛ぶことがある
                                    （最小化・早送り）が、飛んでも本体は reset を呼ばない。一時停止中の
                                    再描画では同じ値のまま渡す。古い本体はこの欄を渡さない（structSize が
                                    小さい）ので、FILTER_FRAME_HAS(f, totalFrame) で確認してから読むこと */
} FilterFrame;

typedef struct FilterApi {
    uint32_t apiVersion;   /* = FILTER_API_VERSION */
    uint32_t structSize;   /* = sizeof(FilterApi) */
    /* 画面の種類・大きさ・倍率が変わるたびに、本体は close → open し直す */
    int  (*open)(const FilterOpen *o, FilterSession **out);
    void (*close)(FilterSession *s);
    /* 1 フレーム。dst の全部の画素を書く。上の 1 バイトは 0 にする */
    int  (*apply)(FilterSession *s, const FilterFrame *f);
    /* 前のフレームを忘れる（リセット・ステートロード・ROM 交換・巻き戻し・早送りの切り替え）。NULL 可 */
    void (*reset)(FilterSession *s);
    /* 電池の残量を 0〜1000 で返す（Real Battery など）。NULL 可。
       1000 = 通常（フェードなし）、0 = 完全に白へフェード済み。
       返す値は「画面の見え方」と同じ曲線にすること：視覚のフェードと
       同じタイミング・同じ割合で 1000 から 0 へ下げる。電池の残量その
       もの（直線的に減る値）ではない。10 分おためしでは、最初の約 9 分は
       1000 のまま、最後の約 1 分で 1000 から 0 になる。本体はこの値を
       音量に掛けるだけなので、画面と音が同期する。返さない（NULL か
       FILTER_HAS が偽）プラグインは電池切れの演出をしないものとみなす
       （本体は 1000 として扱う）。 */
    uint32_t (*batteryLevel)(FilterSession *s);
} FilterApi;

#define FILTER_HAS(api, fn) ((api)->structSize >= offsetof(FilterApi, fn) + sizeof((api)->fn) && (api)->fn)
#define FILTER_INFO_HAS(info, field) ((info)->structSize >= offsetof(FilterInfo, field) + sizeof((info)->field))
#define FILTER_FRAME_HAS(f, field) ((f)->structSize >= offsetof(FilterFrame, field) + sizeof((f)->field))

#if defined(_WIN32)
#  define FILTER_EXPORT __declspec(dllexport)
#else
#  define FILTER_EXPORT __attribute__((visibility("default")))
#endif

#ifdef __cplusplus
}
#endif
#endif
