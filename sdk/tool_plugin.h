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
 *
 * 手紙を中のゲームへ渡す口（send_kiss_mail_letter、2026-12-23 に後ろへ足した）
 *  - structSize が 32 より小さい本体には、この欄がない。道具は、structSize と NULL を見てから使う。
 *  - 渡すのは、GB KISS の「KISS MAIL」の手紙（題名 17 文字 + 17 文字 x 8 行 = 153 バイト、ゲームの文字のまま）だけ。
 *  - 道具は、使う人がボタンを押したときだけ呼ぶ。受け取ったら自動で渡す、はしない。
 *  - 道具の窓のスレッドから呼ぶ。答えが出るまで戻らない。
 *    本体が受け取るまでは 3 秒まで待ち、だめなら取り消す（あとから渡ることはない）。受け取ったあとは最後まで行う（ふつう 0.1 秒ほど）。
 *  - 本体は、渡す前にセーブの控えを取る。渡せなかったときは、ゲームを渡す前の状態に戻す。
 *  - 相手のゲームが KISS MAIL の「じゅしんする」で待っていなければ、何も渡さない。
 *
 * 中のゲームが送っている手紙を受け取る口（take_kiss_mail_letter、さらに後ろへ足した）
 *  - structSize が 40 より小さい本体には、この欄がない。使う前に structSize と NULL を見る。
 *  - ゲームが KISS MAIL の「そうしんする」で待っているときに、使う人がボタンを押したら呼ぶ。自動では受け取らない。
 *  - letter には 153 バイトの場所を渡す。答えが 0 のときだけ手紙を書く。0 以外なら、letter には何も書かない。
 *  - 待つ時間、取り消し、終わりの扱いは send_kiss_mail_letter と同じ。2 つの口を合わせて、同時に 1 件まで。
 *    取り消したあとから受け取ることはない。
 *  - 途中で切れたときは、ゲームの状態を丸ごと（CPU、メモリ、カートの RAM）、受け取る前に戻す。ゲームは送っている画面のままになる。
 *  - セーブの控えは取らない（手紙を送っても、カートのセーブは変わらない）。だから TOOL_LETTER_E_BACKUP は返らない。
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

#define TOOL_LETTER_SIZE 153u

/* send_kiss_mail_letter（渡す）と take_kiss_mail_letter（受け取る）の答え */
#define TOOL_LETTER_OK           0   /* 渡す: ゲームが終わりまで受け取った。受け取る: 手紙を letter に書いた */
#define TOOL_LETTER_E_FORMAT    -1   /* letter が NULL か、size が 153 でない。ゲームには触っていない */
#define TOOL_LETTER_E_NO_GAME   -2   /* ゲームが動いていない */
#define TOOL_LETTER_E_NO_IR     -3   /* 赤外線のカート（HuC-1 / HuC-3）ではない。コアが対応していないときも */
#define TOOL_LETTER_E_WAITING   -4   /* 渡す: ゲームが手紙を待っていない。受け取る: ゲームが手紙を送っていない */
#define TOOL_LETTER_E_BROKEN    -5   /* 途中で切れた。ゲームは始める前に戻した */
#define TOOL_LETTER_E_BUSY      -6   /* いまはできない（一時停止、2P リンク、デバッガで停止、ほかの手紙、終了中） */
#define TOOL_LETTER_E_TIMEOUT   -7   /* 本体が受け取れなかったので取り消した（メニューや設定の窓を開いているなど） */
#define TOOL_LETTER_E_BACKUP    -8   /* 渡す: セーブの控えを取れないので渡さなかった。受け取るときは返らない */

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
    int32_t   (*send_kiss_mail_letter)(const uint8_t *letter, uint32_t size); /* 上の説明。TOOL_LETTER_* を返す */
    int32_t   (*take_kiss_mail_letter)(uint8_t *letter, uint32_t size);       /* 同じ */
} ToolHost;

#ifdef __cplusplus
}
#endif
#endif
