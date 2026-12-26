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
 *
 * 中のゲームと光で会話する口（talk_light、2026-12-24 に後ろへ足した）
 *  - structSize が 64 より小さい本体には、talk_light・cancel_light・list_games がない。使う前に structSize と NULL を見る。
 *  - ゲームごとの会話の決まりは、道具が持つ。本体は、光を当てて、時間を進め、相手の光を見せるだけ。
 *  - **信頼できる道具だけのもの。** 会話の関数の中の無限ループや落ち方は、本体では止められない。
 *  - 使う人がボタンを押したときだけ呼ぶ。答えが出るまで戻らないので、**道具の窓とは別のスレッドから**呼ぶ
 *    （待つあいだも窓を動かし、cancel_light を押せるようにする）。
 *  - 会話の関数（ToolTalk.talk）は、本体のスレッドで、コマとコマの間に呼ばれる。
 *    時計を読まない。ファイル・ポート・窓に触らない。待たない。ToolHost の関数も呼ばない。
 *    時間は、ToolLight.run の答え（進んだ T サイクル。1 秒 = 4194304）だけで数える。
 *  - 構える（armMs が 1 以上）: 本体はゲームを動かしながら、ゲームが光を出すのを待つ。
 *    会話の関数は、**光がついた瞬間**に呼ばれる。使う人は、道具のボタンのあとに、ゲームで「そうしん」などを選ぶ。
 *    armMs が 0 なら、すぐに会話を始める（ゲームが先に待っていて、道具から呼びかけるとき）。
 *  - 会話の関数の答え
 *      TOOL_TALK_COMMIT  確定。会話の結果をゲームに残す。始める前のセーブの控えを、別の名前で残す
 *      TOOL_TALK_READ    読んだだけ。ゲームを、会話を始める前に丸ごと戻して、続きを動かす
 *      TOOL_TALK_HOLD    読んだだけ。戻したあと、**一時停止のまま**、次の talk_light（resume = 1）を待つ
 *      負の値            失敗。戻して、続きを動かす
 *    「丸ごと」は、CPU、メモリ、カートの RAM。COMMIT のほかは、ゲームにもセーブにも何も残らない。
 *  - 続き（resume = 1）は、HOLD で戻した所から始まる。同じ会話を、もう一度はじめからする。armMs は見ない。
 *  - HOLD は、holdMs がすぎる、cancel_light、Esc、使う人が一時停止をやめる、ほかのゲームを開く、道具の窓が閉じる、で終わる。
 *    そのあとの resume = 1 と、止めているあいだにゲームが変わった（リセット、ステートの読み込み）ときは、
 *    TOOL_LIGHT_E_CHANGED。ゲームには触っていない。
 *  - 会話の最中の cancel_light：会話は終わりまで行う。HOLD で終わったなら、止めて待たずに TOOL_LIGHT_E_CANCELLED を返す
 *    （ゲームは始める前のまま）。COMMIT と READ は、そのまま返す。
 *  - 構えているあいだも、使う人はふつうに遊べる。一時停止やデバッガの停止では、待つ時間（armMs）だけが進み、
 *    光が出なければ TOOL_LIGHT_E_WAITING になる。早送りのままでも会話でき、終わったあとは早送りが続く。
 *  - 構えているか HOLD のあいだの Esc は、cancel_light と同じ。全画面なら、全画面をやめるのは次の Esc になる。
 *    だから道具は、構えていることを自分の窓に出す。
 *  - 手紙の 2 つの口と合わせて、同時に 1 件まで。
 *  - 本体（ゲームボーイカラー）の窓は、カラーモードのときだけ使える。
 *
 * 一覧にあるゲームを聞く口（list_games、同じ日）
 *  - 使う人の ROM の一覧（本体の左の一覧と同じ .gb と .gbc）にあるゲームと、いま動いているゲーム（.zip でもよい）の、見分けに使う 80 バイト（0100-014F）だけを渡す。
 *    ファイルの名前・場所・ROM の中身は渡さない。
 *  - 答えは書いた数。いま動いているゲームは、いつも先頭。待たずにすぐ戻る。
 *  - *more が 1 のあいだは、まだ読んでいる途中。0.5 秒ほどあけて、もう一度聞く。more は NULL でもよい。
 *  - 起動したばかりの時や、はじめて開いたゲームは、1 回目の答えに入っていないことがある（そのとき *more は 1）。
 *
 * テレビのリモコンの光を当てる口（remote_light、2026-12-25 に後ろへ足した）
 *  - structSize が 72 より小さい本体には、この欄がない。使う前に structSize と NULL を見る。
 *  - 今から ms ミリ秒（1 から 1000）、本体（ゲームボーイカラー）の赤外線に、リモコンの光（38kHz の点めつ）を当てる。
 *    続けて呼ぶと、最後に呼んだ時から数えなおす。待たずにすぐ戻る。
 *  - 渡すのは「光っている」ことだけ。リモコンのどのボタンかは渡さない。
 *  - 使う人が、本物のリモコンを押している間だけ呼ぶ。道具が自分で光らせない。
 *  - ms は実際の時間。ゲームに届くのは、本体の次の周回から。早送り中は、ゲームの中では長く光る。
 *    本体が重い時は、TOOL_OK でも、届く前に終わって光らないことがある。
 *  - 本体の R キーと、どちらかが光っていれば光る。
 *  - 道具の光は、本体に 1 つだけ。最後に呼んだ道具のものになる。
 *    **どの道具でも**窓が閉じる、別のゲームを開く、一時停止、光の会話が始まる、で消える。リセットとステートの読み込みでは消えない。
 *  - 答え（上から順に見る）：TOOL_LIGHT_E_FORMAT（ms がおかしい）、TOOL_LIGHT_E_NO_GAME、
 *    TOOL_LIGHT_E_NO_IR（カラーモードではない、コアに emu_set_ir がない。talk_light が使えないコアでも、これがあれば使える）、
 *    TOOL_LIGHT_E_BUSY（一時停止、2P リンク、ほかの会話）、TOOL_OK。
 *
 * リモコンの光を、見えたとおりに渡す口（remote_bursts、2026-12-25 に後ろへ足した）
 *  - structSize が 80 より小さい本体には、この欄がない。使う前に structSize と NULL を見る。
 *  - remote_light は「光りっぱなし」にする。こちらは、道具が測った 1 つ 1 つの光を、同じ間かくのまま、コマの途中でもつけ消しする。
 *  - at は、光がついた時刻（道具の時計、マイクロ秒。0 に戻ってもよい）。len は、光っていた長さ（1 から 1000000）。
 *    古い順に並べ、1 回に 64 個まで。38kHz の細かい点めつは、本体がつける。
 *  - 本体は 0.2 秒おくれて再生する。道具は、光を見てからその間に渡す。間に合わなかった光は、着いた時から数えなおして再生する。
 *    0.4 秒より長い暗さは、間かくを数えなおす。早送り中は、間かくが合わないことがある。
 *  - 待たずにすぐ戻る。使う人が本物のリモコンを押した時だけ呼ぶ。答えは remote_light と同じ。
 *    ただし、TOOL_LIGHT_E_NO_IR は、コアに emu_cgb_ir_run がない時も返す（remote_light は使えることがある）。
 *  - まだ再生していない光は、remote_light が消える時と、cancel_light で捨てる。R キーか remote_light で光っている間も捨てる。
 *    まだ再生の列に入れていない光は 512 個まで。あふれたら古い順に捨てる（TOOL_OK のまま）。
 *  - 再生する所は、本体に 1 つだけ。**どの道具の光かは見分けない。** 2 つの道具が同時に渡すと混ざるので、同時に使わない。
 *
 * 画面の材料を見る口（look_video、2026-12-26 に後ろへ足した）
 *  - structSize が 88 より小さい本体には、この欄がない。使う前に structSize と NULL を見る。
 *  - 渡すのは、画面を作る材料の写しだけ：タイルとマップ（VRAM）、動く絵の表（OAM）、色、画面のレジスタ。
 *    番地は受け取らない。ワーク RAM、セーブ、ROM は、この口からは読めない。書く口はない。
 *  - 渡した写しを道具がどう使うかまでは、この口では止められない。
 *    ゲームの絵の権利は、それぞれの会社のもの。まとめて保存する、配る、には使わない。
 *  - 道具は out->structSize に sizeof(ToolVideo) を入れて呼ぶ。本体は、その大きさをこえて書かない。
 *    TOOL_OK のとき、structSize は本体が書いた大きさになる。TOOL_OK でなければ、out には何も書かない。
 *    ToolVideo は後ろへ足すだけにする。TOOL_VIDEO_SIZE_V1 以上なら、古い道具でも、入る分だけ書く。
 *    新しい道具は、返った structSize を見て、足された欄が書かれたかを確かめる。
 *  - **2P の通信中でも、写すのは 1P だけ。** そのとき TOOL_VIDEO_LINK が立つ。道具は、窓に「1P の画面」と出す。
 *  - 材料は、全部同じ瞬間のもの。ふつうはコマとコマの間。コマの途中で書きかえられた位置や色は、最後の値だけが見える。
 *    一時停止とデバッガで止まっている間は、待たずに、止まった所を写す（TOOL_VIDEO_STOPPED が立つ）。
 *  - game は、つながりが切れるたびに変わる番号：ゲームを開いた（同じゲームの開き直しも）、リセット、ステートを読んだ。
 *    2P の側で起きた時も変わる。前と変わっていたら、前の写しと混ぜない。
 *  - 答えが出るまで戻らない（ふつう 1 コマほど。0.25 秒まで待ち、だめなら取り消す）。続けて呼んでも、1 コマに 1 回までになる。
 *    窓が重くならないように、窓とは別のスレッドか、間をあけて呼ぶ。
 *  - 答え：TOOL_VIDEO_E_PARAM（out が NULL か、structSize が足りない）、TOOL_VIDEO_E_NO_GAME、
 *    TOOL_VIDEO_E_OLD_CORE（コアに emu_video_copy がない）、TOOL_VIDEO_E_TIMEOUT、TOOL_OK。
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

/* talk_light の口 */
#define TOOL_LIGHT_CART 1u   /* カートの赤外線（HuC-1 / HuC-3） */
#define TOOL_LIGHT_CGB  2u   /* 本体の赤外線（$FF56） */

#define TOOL_LIGHT_HZ 4194304 /* 1 秒の T サイクル */

/* 会話の関数の答え。talk_light も、同じ数を返す */
#define TOOL_TALK_READ   0
#define TOOL_TALK_COMMIT 1
#define TOOL_TALK_HOLD   2

/* talk_light の答え（負の値）。どれも、ゲームは始める前のまま */
#define TOOL_LIGHT_E_FORMAT     -1   /* ToolTalk の中身がおかしい */
#define TOOL_LIGHT_E_NO_GAME    -2   /* ゲームが動いていない */
#define TOOL_LIGHT_E_NO_IR      -3   /* このゲームでは、その赤外線を使えない。コアが対応していないときも */
#define TOOL_LIGHT_E_WAITING    -4   /* 構えたが、armMs のあいだにゲームが光を出さなかった */
#define TOOL_LIGHT_E_BROKEN     -5   /* 会話の関数が失敗と答えた、または talkMs をこえた */
#define TOOL_LIGHT_E_BUSY       -6   /* いまはできない（一時停止、2P リンク、ほかの会話、終了中） */
#define TOOL_LIGHT_E_TIMEOUT    -7   /* 本体が受け取れなかったので取り消した（メニューや設定の窓を開いているなど） */
#define TOOL_LIGHT_E_BACKUP     -8   /* セーブの控えを取れないので、会話しなかった */
#define TOOL_LIGHT_E_CANCELLED  -9   /* cancel_light か Esc でやめた */
#define TOOL_LIGHT_E_CHANGED   -10   /* 続きの相手がいない（HOLD が終わった、ゲームが変わった） */

/* 会話の関数に渡すもの。関数が戻るまで使える */
typedef struct ToolLight {
    uint32_t structSize;     /* = sizeof(ToolLight) */
    uint32_t port;           /* TOOL_LIGHT_CART / TOOL_LIGHT_CGB */
    uint8_t  header[0x50];   /* 動いているゲームの 0100-014F。会話の前に、何のゲームか確かめる */
    void    *ctx;            /* run にそのまま渡す */
    /* light（1 = 光る、0 = 消す）を当てて、ゲームの光が変わるか、max_t たつまで進める。
       進んだ T サイクルを返す（max_t を少しこえることがある）。*out はゲームの光（1 = ついている）。out は NULL でもよい。
       max_t が 0 なら進めず、いまの光を見るだけ。-1 = talkMs をこえたか、止められた。すぐに失敗で戻る */
    int32_t (*run)(void *ctx, int32_t max_t, int32_t light, int32_t *out);
} ToolLight;

typedef struct ToolTalk {
    uint32_t structSize;     /* = sizeof(ToolTalk) */
    uint32_t port;           /* TOOL_LIGHT_* */
    uint32_t armMs;          /* ゲームが光を出すまで構える時間。60000 まで。0 = すぐに始める */
    uint32_t talkMs;         /* 1 回の会話の上限（ゲームの中の時間）。1 から 10000 */
    uint32_t holdMs;         /* TOOL_TALK_HOLD で止めておく上限。180000 まで */
    uint32_t resume;         /* 1 = HOLD の続き。0 = 新しい会話 */
    int32_t (*talk)(void *user, const ToolLight *light);
    void    *user;           /* talk にそのまま渡す */
} ToolTalk;

typedef struct ToolGame {
    uint8_t header[0x50];    /* 0100-014F */
    int32_t running;         /* 1 = いま動いている */
} ToolGame;

typedef struct ToolBurst {
    uint32_t at;             /* 光がついた時刻（道具の時計、us） */
    uint32_t len;            /* 光っていた長さ（us） */
} ToolBurst;

/* look_video の答え（負の値）。ゲームには触っていない */
#define TOOL_VIDEO_E_PARAM    -1
#define TOOL_VIDEO_E_NO_GAME  -2
#define TOOL_VIDEO_E_OLD_CORE -3
#define TOOL_VIDEO_E_TIMEOUT  -7   /* メニューや設定の窓を開いているなど */

#define TOOL_VIDEO_COLOR   1u      /* カラーモード */
#define TOOL_VIDEO_STOPPED 2u      /* 一時停止かデバッガで止まっている */
#define TOOL_VIDEO_LINK    4u      /* 2P の通信中（写しは 1P） */

typedef struct ToolVideo {
    uint32_t structSize;     /* 呼ぶ前に = sizeof(ToolVideo) */
    uint32_t flags;          /* TOOL_VIDEO_* */
    uint32_t game;           /* 開き直し、リセット、ステート読みで変わる番号 */
    uint32_t reserved;       /* 0 */
    uint8_t  vram[2][0x2000];/* 8000-9FFF。[1] はカラーモードだけ */
    uint8_t  oam[0xA0];      /* FE00-FE9F */
    uint8_t  bgPalette[64];  /* カラーモードの色。8 組 x 4 色 x 2 バイト（下位が先、RGB555） */
    uint8_t  objPalette[64];
    uint8_t  lcdc, scy, scx, wy, wx, bgp, obp0, obp1;
    uint8_t  pad[4];         /* 0 */
} ToolVideo;
#define TOOL_VIDEO_SIZE_V1 0x413C  /* 最初の ToolVideo の大きさ。変えない */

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
    int32_t   (*talk_light)(const ToolTalk *talk);   /* 上の説明。TOOL_TALK_* か TOOL_LIGHT_E_* を返す */
    void      (*cancel_light)(void);                 /* 構えと HOLD をやめる。どのスレッドからでもよい */
    int32_t   (*list_games)(ToolGame *out, int32_t max, int32_t *more); /* 上の説明 */
    int32_t   (*remote_light)(uint32_t ms);          /* 上の説明。TOOL_OK か TOOL_LIGHT_E_* を返す */
    int32_t   (*remote_bursts)(const ToolBurst *list, uint32_t count); /* 同じ */
    int32_t   (*look_video)(ToolVideo *out);         /* 上の説明。TOOL_OK か TOOL_VIDEO_E_* を返す */
} ToolHost;

#ifdef __cplusplus
}
#endif
#endif
