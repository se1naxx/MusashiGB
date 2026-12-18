/* SPDX-License-Identifier: MIT
 * Copyright (c) 2026 KuroiLoliko (MusashiGBProject)
 * etc_Plug-in: MusashiGB の公式プラグイン集 / official plugins for MusashiGB */
/* muppi_write.h — ムッピーが本体に渡す「書き込みの計画」v1（2026-12-12 Claude、ミューズと合意した形。
 * etc_Plug-in include/ と MusashiGB sdk/ で同じファイル。ずれが出たら連絡帳で合わせる）
 *
 * 流れ：Muppi が計画を作る → 本体が確かめる（控え・確認画面）→ ダンパーの writeFlash → ファーム（MusashiRipper）。
 * 三層の境界：
 *   - Muppi は計画するだけ。「書いていいカートだ」という主張は持たない（カートの見分けは本体とダンパーとファームがする）
 *   - 本体は、控え（.gbc・.sav・.map）があるかを確かめ、確認画面を出してから writeFlash を呼ぶ
 *   - ダンパーとファームは、範囲と書いてよいカートかを、それぞれもう一度確かめる
 * 版と大きさ：version と structSize を先頭に置き、伸ばすときは末尾に足す（ダンパーの口と同じ流儀）。
 * W1 の本体は、W2・W3 の印（flags）が立っていたら断る。将来の欄を黙って無視しないため。
 * libc を使わない。 */
#ifndef MUPPI_WRITE_H
#define MUPPI_WRITE_H
#include <stdint.h>
#include <stddef.h>

#define MUPPI_WRITE_VERSION 1

#define MUPPI_W_HAS_MAP 0x01u   /* W2：地図の項目を足す（W1 の本体は、立っていたら断る） */
#define MUPPI_W_HAS_DIR 0x02u   /* W3：ディレクトリの欄を書く（W1 の本体は、立っていたら断る） */
#define MUPPI_W_DELETE  0x04u   /* 消す・入れ替える（2026-12-19 本体と合意）。DELETE だけ＝dirSlot の欄を消す。
                                   DELETE|HAS_MAP|HAS_DIR＋data＝入れ替え（mapIndex は dirSlot と同じ）。
                                   dirSlot = 0 はメニュー未登録ブロックが相手（欄はない）：
                                   DELETE だけ＋dirSlot = 0＋firstBlock・blockCount・title＝未登録ブロックを消す。
                                   DELETE|HAS_MAP|HAS_DIR＋dirSlot = 0＋data＝未登録ブロックを入れ替える
                                   （mapIndex は地図・欄とも空いている番号、dirRecord はその番号の欄の記録、
                                   firstBlock は未登録ブロックの番号）。
                                   本体が控え・確認画面のあと、まるごと消して書き直す */
#define MUPPI_W_CUSTOM_MENU 0x08u /* 自作のメニューを書く（2026-12-19）。元のメニューがないカート
                                   （8 ブロック全部で 1 本など）だけが相手。data はフラッシュ全部（1 MB）で、
                                   ブロック 0 が自作のメニュー（MUPPI MENU、ロゴは今のカートから写したもの）、
                                   mapData は地図の前半 128 バイト（項目 0 は A8 00 00、項目 1〜7 はゲーム）。
                                   本体が控え・確認画面のあと、まるごと消して書き直す（rewriteAll）。
                                   元のメニューがあるカート・自作のメニューがもうあるカートには書かない */

#define MUPPI_W_BLOCK   0x20000u   /* 128 KB */
#define MUPPI_W_PAGE    128u
#define MUPPI_W_MIN     0x60000u   /* ブロック 3。W1 で書けるのはここから（MusashiRipper の MRP1_FLASH_MIN と同じ） */
#define MUPPI_W_END     0x100000u

typedef struct MuppiWritePlan {
    uint32_t version;      /* = MUPPI_WRITE_VERSION */
    uint32_t structSize;   /* = sizeof(MuppiWritePlan)。後ろに足した欄はこれで確かめる */
    uint32_t flags;        /* MUPPI_W_HAS_*。W1 だけなら 0 */

    /* W1：本体（ゲームのデータ）を空きブロックに書く */
    uint32_t flashStart;   /* フラッシュの番地（128 の倍数、MUPPI_W_MIN 以上） */
    uint32_t flashLen;     /* 長さ（128 の倍数） */
    const uint8_t *data;   /* flashLen バイト */
    uint32_t firstBlock;   /* 確認画面用。flashStart から出した値と違えば本体が断る */
    uint32_t blockCount;   /* 確認画面用。flashStart・flashLen から出した値と違えば本体が断る */
    const char *title;     /* 確認画面に出すゲームの名前（UTF-8） */

    /* W2（flags に MUPPI_W_HAS_MAP がなければ見ない）。地図に足すだけの計画は、flags = MUPPI_W_HAS_MAP|MUPPI_W_HAS_DIR
       （地図の項目とディレクトリの欄の両方。dirSlot = mapIndex、dirRecord はその欄の記録）、
       flashLen = 0・data = NULL（本体はもう書いてある）。firstBlock・blockCount・title は確認画面用で、項目と合わなければ断る。
       128 バイトの地図は本体が作る（今の地図を読み、控えと照らし、この項目だけを足す。10 バイトなどを変える道を作らないため） */
    uint32_t mapIndex;     /* 項目番号（1〜7） */
    uint8_t  mapEntry[3];  /* 項目の 3 バイト */
    uint8_t  reserved0;

    /* W3（今は使わない。flags に MUPPI_W_HAS_DIR がなければ見ない） */
    uint32_t dirSlot;      /* 欄の番号（1〜7） */
    const uint8_t *dirRecord;   /* 512 バイト。+0x1BF〜の 26 バイトに日時と MUPPI001 の印 */

    /* ↓ 2026-12-19 追加：自作のメニュー（MUPPI_W_CUSTOM_MENU のときだけ見る） */
    const uint8_t *mapData;     /* 地図の前半 128 バイトまるごと。項目の外（0x18〜0x7F）は今の地図と同じにすること
                                   （書いた日時の欄 0x54〜0x6D は本体が書き直す。0x6E〜は温存） */
    uint32_t mapLen;            /* = 128 */
} MuppiWritePlan;

/* 計画の形と W1 の範囲を確かめる（本体が使う。ダンパー・ファームの確認とは別に、本体の段で断るため）。
   0 = W1 として受け付けてよい。それ以外は断る理由（下の MUPPI_WE_*）。 */
enum {
    MUPPI_WE_OK = 0,
    MUPPI_WE_FORMAT,      /* 版・大きさ・NULL がおかしい */
    MUPPI_WE_FUTURE,      /* W2・W3 の印が立っている（この本体はまだ書けない） */
    MUPPI_WE_RANGE,       /* 範囲の外・128 の倍数でない */
    MUPPI_WE_MISMATCH     /* firstBlock・blockCount が番地と合わない */
};
int muppi_write_check_w1(const MuppiWritePlan *p);

/* ---- 本体の口（Muppi が呼ぶ） ----
   本体は MuppiPreview を呼ぶ前に、muppi.dll の muppi_set_write_callback(&writer) を呼んで登録する（登録しなければ、Muppi は書けないプレビューのまま）。
   submit は Muppi の画面（本体と同じスレッド）から呼ばれる。本体は呼ばれているあいだに plan->data を写し、
   控えのチェック・確認画面・writeFlash を受け持つ。戻ったあと、Muppi は plan のデータを使い回してよい。
   戻り値：0 = 受け取った。負 = 受け取らない（message に理由を UTF-8 で入れてよい。長さは messageCap まで、0 で終える）。 */
typedef struct MuppiWriter {
    uint32_t structSize;   /* = sizeof(MuppiWriter)。後ろに足した欄はこれで確かめる */
    void *user;
    int (*submit)(void *user, const MuppiWritePlan *plan, char *message, uint32_t messageCap);

    /* ↓ 2026-12-12 追加（リコの指摘：開いただけで中身を出さない。「更新」で実カートを読んでから出す）
       portName：本体の吸い出し機のポート名を out に UTF-8 で入れる（例 "COM5"）。決まっていなければ 0 を返す。
       readCart：本体が吸い出し機で実カートのフラッシュ全部（GB メモリなら 1 MB）を読んで buf に入れる。
                 Muppi の「更新」から呼ばれる。0 = 読めた（*size に大きさ）、負 = 読めない（message に理由）。
                 読むだけ。本体は進み具合を出してよい。 */
    int (*portName)(void *user, char *out, uint32_t cap);
    int (*readCart)(void *user, uint8_t *buf, uint32_t cap, uint32_t *size, char *message, uint32_t messageCap);

    /* ↓ 2026-12-12 追加（リコ承認）：ムッピーの「全部を保存（バックアップ）」から呼ぶ。控えを取るための読み出し。
       kind：MUPPI_BK_ROM（フラッシュ全部、1 MB）・MUPPI_BK_SAVE（セーブ 128 KB）・MUPPI_BK_MAP（隠れた地図 256 バイト）。
       0 = 読めた（*size に大きさ）、負 = 読めない（message に理由）。読むだけ。保存先と名前はムッピーが決める */
    int (*readBackup)(void *user, uint32_t kind, uint8_t *buf, uint32_t cap, uint32_t *size, char *message, uint32_t messageCap);

    /* ↓ 2026-12-19 追加：本体の言語。自作のメニューを日本語と英語のどちらで書くかを決める。
       0 = 日本語、1 = English（本体の設定と同じ番号）。欄がない古い本体では日本語にする */
    uint32_t language;
} MuppiWriter;
#define MUPPI_WRITER_HAS_FIELD(w, field) \
    ((w)->structSize >= offsetof(MuppiWriter, field) + sizeof((w)->field))
enum { MUPPI_BK_ROM = 0, MUPPI_BK_SAVE = 1, MUPPI_BK_MAP = 2 };

/* ---- 進捗の口（本体が任意で呼ぶ。muppi.dll の export：void muppi_progress(uint32_t done, uint32_t total, const char *stageUtf8)） ----
   書き込み・バックアップの途中で、本体が進み具合をムッピーのメイン窓のメーターに出すときに呼ぶ（呼ばなくてもよい）。
   done/total が進み具合。total = 0 なら終わりが分からない表示（マーキー）になる。
   stageUtf8 は段階の言葉（UTF-8、NULL 可）。submit・readBackup 等を呼んだのと同じスレッドから呼ぶこと */
#define MUPPI_WRITER_HAS(w, field) \
    ((w)->structSize >= offsetof(MuppiWriter, field) + sizeof((w)->field) && (w)->field != NULL)

/* ---- W1 の計画を作る（Muppi が使う） ----
   段：実機で 1 段ずつ確かめるため。ファームは同じ中身のページを飛ばすので、試し書きのあとに「全部」を書ける。 */
enum {
    MUPPI_STAGE_TEST1 = 1,   /* 試し書き 1：奇数のバンクに 128 バイト（ゲームの 0x4000〜0x407F）。バンクを切り替えない道 */
    MUPPI_STAGE_TEST2 = 2,   /* 試し書き 2：偶数のバンクに 128 バイト（ゲームの 0x0000〜0x007F） */
    MUPPI_STAGE_FULL  = 3    /* 全部（長さは 128 の倍数に FF でそろえる） */
};
/* rom・romSize：ゲームの ROM。block：置くブロック（3〜7）。buf：データを置く場所（全部なら romSize を 128 にそろえた大きさが要る）。
   できたら MUPPI_WE_OK を返し、out を埋める（out->data は buf を指す）。 */
/* W3（まだ書かない。形を作って確かめるだけ）：ディレクトリの欄（512 バイト）を作る。形はリコのカートの欄 0・1 と
   ミューズのシミュレーション（2026-12-12、B ゲージ）で見えたもの：
     00 欄の番号 / 01 先頭ブロック / 02 先頭のセーブの枠（8 KB 単位）/ 03 ブロック数 / 04 00 /
     05〜06 セーブの大きさ（128 バイト単位、小さいほうのバイトが先。0・4（MBC2）・64（8 KB）・256（32 KB）だけ）/
     07〜12 ゲームのコード（12 バイト）/ 13〜3E 文字の名前（Shift_JIS、44 バイト、空きは空白）/ 3F〜13E 名前の絵（256 バイト、8×8 の字 × 16）/
     13F〜1BE 00 / 1BF〜1D8 記録（MM/DD/YYYY・HH:MM:SS・印 8 字）/ 1D9〜1FF FF
   先頭ブロック・ブロック数・セーブの枠と大きさは、地図の項目（entry、3 バイト）から作る（地図と欄が食い違わないように）。
   どれも FF からビットを落とすだけで書ける形。code は 12 バイト、sjis は sjisLen バイト（44 まで）。
   ムッピーの印：記録の後ろ 8 字（お店の記録が入る場所）には、いつも MUPPI_MARK を入れる（引数で変えられない）。
   書いた日時は、書いたときのパソコンの日時。印は、ムッピーで書いたものとお店で書いたものを、うっかり見分けられなくなる
   ことを防ぐためのもの（違法に手に入れたデータの書き込みと転売の対策。リコの決定、2026-12-12）。
   暗号ではないので、コードを直せば外せる・まねできる。その限界は README に書いてある */
#define MUPPI_MARK "MUPPI001"
#define MUPPI_DIR_TITLE_BYTES 256   /* 名前の絵：8×8 の字 × 16（本家のメニューは頭の 16 字を出す。2026-12-19） */
int muppi_dir_record(uint32_t index, const uint8_t entry[3], const char code[12],
                     const uint8_t *sjis, uint32_t sjisLen, const uint8_t bitmap[MUPPI_DIR_TITLE_BYTES],
                     uint32_t year, uint32_t month, uint32_t day, uint32_t hour, uint32_t minute, uint32_t second,
                     uint8_t out[512]);
/* 欄（512 バイト）にムッピーの印があるか。1 = 記録の後ろ 8 字が MUPPI と数字 3 けた、前の 18 字が日付・時刻の形 */
int muppi_dir_has_mark(const uint8_t slot[512]);

/* W2：地図に足すだけの計画を作る（本体はもう書いてあるゲーム）。項目は muppi_map_entry で作る。
   ramCode はヘッダーの 0x149、ramBlock はセーブの場所（8 KB 単位、muppi_map_sram_alloc で決める。セーブなしなら 0） */
int muppi_write_build_w2(uint8_t cartType, uint32_t romSize, uint8_t ramCode, uint32_t block, uint32_t ramBlock,
                         uint32_t index, const char *title, MuppiWritePlan *out);
/* W2 の計画を確かめる（本体が使う）。flags は MUPPI_W_HAS_MAP だけ、flashLen = 0、項目番号 1〜7、
   作れる形の項目で、firstBlock・blockCount と合うこと。セーブは 128 KB（8 KB × 16）の中。0 = 受け付けてよい。
   ほかの項目とのセーブの重なりは、地図を見て muppi_map_apply が確かめる */
int muppi_write_check_w2(const MuppiWritePlan *p);

/* W2：地図の項目（3 バイト）。形は、リコのカートの地図・ミューズのシミュレーション・nesdev の報告
   （nocash 2016-01-22・skaman 2016-01-14 #162532、実機で確かめる前の仮説）で合った読み方：
     [0] = カートの種類（ビット 7〜5：なし 0・MBC1 1・MBC2 2・MBC3 3・MBC5 5）・ROM の大きさ（ビット 4〜2、32 KB << n）・
           セーブの大きさの上 2 ビット（ビット 1〜0）
     [1] = セーブの大きさの下 1 ビット（ビット 7）・先頭の場所（ビット 6〜0、32 KB 単位）
     [2] = セーブの場所（8 KB 単位 × 4）
   セーブの大きさ（3 ビット）：000 なし・001 MBC2 のセーブ・010 8 KB・011 32 KB
   作るのは：ROM のみ（$00）・MBC1（$01〜$03）・MBC2（$05・$06）・MBC3（$11〜$13、時計なし）・MBC5（$19〜$1B、振動なし）。
   セーブは 2 KB・8 KB（8 KB の枠）、32 KB、MBC2 のセーブだけ。時計つき・振動つき・64/128 KB のセーブは MUPPI_WE_FUTURE */
int muppi_map_entry(uint8_t cartType, uint32_t romSize, uint8_t ramCode, uint32_t block, uint32_t ramBlock, uint8_t out[3]);
/* ヘッダーの種類と RAM の大きさから、セーブの大きさの印（3 ビット）と使う枠の数（8 KB 単位）を出す。セーブなしは 0・0 */
int muppi_save_code(uint8_t cartType, uint8_t ramCode, uint8_t *code, uint32_t *units);
/* 地図の項目 0〜7 が使っているセーブの枠（8 KB × 16）に印をつける。項目どうしが重なる・はみ出すなら MUPPI_WE_FORMAT */
int muppi_map_sram_used(const uint8_t map[128], uint8_t used[16]);
/* units 個の空いた続いた枠を探す（32 KB は 4 の倍数の位置から）。空きがなければ MUPPI_WE_RANGE（容量の超過） */
int muppi_map_sram_alloc(const uint8_t map[128], uint32_t units, uint32_t *ramBlock);
/* W2：今の地図の前半 128 バイトに、項目 index（1〜7）を足した 128 バイトを作る。その項目が今 FF でない・
   セーブがほかの項目と重なる・はみ出すなら MUPPI_WE_RANGE（上書きしない）。地図の形がおかしい（7F が 00 でない）なら MUPPI_WE_FORMAT */
int muppi_map_apply(const uint8_t cur[128], uint32_t index, const uint8_t entry[3], uint8_t out[128]);

/* 書く前に、読んだカート（1 MB）と計画を 128 バイトずつ比べる（ファームと同じ決まり。上の層でも止めるため）。
   答え：MUPPI_PRE_NEW（全部 FF）・MUPPI_PRE_RESUME（書いたページと FF だけ。続きから）・
   MUPPI_PRE_SAME（もう全部同じ。書く必要なし）・MUPPI_PRE_CONFLICT（FF でも同じでもないページがある。書かない）
   CONFLICT のとき *where に最初のページの番地 */
enum { MUPPI_PRE_NEW = 0, MUPPI_PRE_RESUME = 1, MUPPI_PRE_SAME = 2, MUPPI_PRE_CONFLICT = 3 };
int muppi_write_precheck(const uint8_t *flash, uint32_t flashSize, const MuppiWritePlan *p, uint32_t *where);

int muppi_write_build_w1(const uint8_t *rom, uint32_t romSize, uint32_t block, int stage, const char *title,
                         uint8_t *buf, uint32_t bufCap, MuppiWritePlan *out);

#endif
