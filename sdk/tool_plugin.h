/* tool_plugin.h — MusashiGB 道具プラグインの口 v1（第1版・案）
 *
 * 2026-12-23 Claude（リコの決定：ホタルのために、道具の共通の決まりを作る）。
 *
 * 道具 = ゲームを動かす部品ではなく、自分の窓を持つプラグイン。最初の道具はホタル（赤外線の手紙）。
 *
 * 置き場所：plugins\tool_<名前>.dll（ファイル名は小文字）
 * DLL が出す関数は3つ：
 *     uint32_t        tool_api_version(void);        // TOOL_API_VERSION を返す
 *     const ToolInfo *tool_info(void);
 *     int32_t         tool_open(const ToolHost *h);  // 窓を開く。窓を閉じるまで戻らない
 * あってもなくてもよい関数：
 *     void            tool_request_close(void);      // 「窓を閉じてください」。本体が終わるときに呼ぶ
 *
 * 流れ
 *   本体は起動のときに tool_api_version と tool_info だけを呼び、「プラグイン」メニューに 1 行出す。
 *   選ばれたら、道具ごとの専用のスレッドで tool_open を呼ぶ。ゲームは止まらない。
 *   窓が開いている間は、もう一度は呼ばない。閉じたあとは、何度でも呼ぶ。
 *
 * 約束
 *  - tool_info と DLL の読み込みでは、ポートもファイルも開かない。返す文字は DLL の中に残しておく。
 *  - tool_open が戻るときには、窓・ポート・窓の種類（window class）を全部片づけておく。
 *  - ToolHost と、その中の文字は、tool_open が戻るまで使える。
 *  - ゲーム・セーブ・設定には触らない。本体の窓（window）は、親の窓として使うだけ。
 *  - COM ポートを勝手に選ばない。つなぐ相手は、使う人が決める。
 *  - dumperPort は、本体が吸い出し機のために覚えているポート。**道具は、このポートを開いてはいけない。**
 *    これは tool_open を呼んだときの値。窓を開いたあとに本体の設定が変わっても、道具には伝わらない（印であって、鍵ではない）。
 *  - tool_request_close は、tool_open とは別のスレッドから呼ばれる。待たずにすぐ戻る（窓へ WM_CLOSE を送るだけにする）。
 *    窓が開いていないときに呼ばれても、何もしない。本体は 1 秒まで待ち、そのまま終わる。
 *  - 名前とメニューの文字は、本体が 1 行に直す（制御文字を除き、名前 24・版 16・メニュー 40 文字まで）。
 *  - 失敗したら負の値を返す。使う人への説明は、道具が自分の窓でする。
 */
#ifndef MUSASHI_TOOL_PLUGIN_H
#define MUSASHI_TOOL_PLUGIN_H

#include <stdint.h>
#include <stddef.h>

#ifdef __cplusplus
extern "C" {
#endif

#define TOOL_API_VERSION 1

#define TOOL_LANG_JA 0u
#define TOOL_LANG_EN 1u

#define TOOL_OK        0
#define TOOL_E_PARAM  -1
#define TOOL_E_WINDOW -2   /* 窓を作れない */

typedef struct ToolInfo {
    uint32_t    apiVersion;   /* = TOOL_API_VERSION */
    uint32_t    structSize;   /* = sizeof(ToolInfo) */
    const char *nameJa;       /* プラグイン情報に出す名前（UTF-8）。例：ホタル */
    const char *nameEn;       /* 例：Hotaru */
    const char *version;      /* プラグインの版（UTF-8） */
    const char *menuJa;       /* メニューの 1 行（UTF-8）。例：ホタル（赤外線の手紙）... */
    const char *menuEn;       /* 例：Hotaru (infrared letters)... */
} ToolInfo;

typedef struct ToolHost {
    uint32_t    structSize;   /* = sizeof(ToolHost)。後ろに欄が増えることがある */
    uint32_t    language;     /* TOOL_LANG_* */
    void       *window;       /* 本体の窓（HWND）。親にする */
    const char *dumperPort;   /* 吸い出し機のポート（"COM6" など、UTF-8）。決まっていなければ "" */
} ToolHost;

#ifdef __cplusplus
}
#endif
#endif
