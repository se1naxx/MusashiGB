/* muppi_write.h — Muppi が本体に渡す「書き込みの計画」と本体の口 v1
 * （2026-12-18 本体側の間口。etc_Plug-in include/muppi_write.h の下書きと
 *  計画の並びをそろえる。ずれが出たら、どちらかを黙って変えず連絡帳で合わせる）
 *
 * 流れ：Muppi が計画を作る → 本体が確かめる（控え・確認画面）→
 *       ダンパーの writeFlash（sdk/dumper_plugin.h）→ ファーム。
 *   - Muppi は計画するだけ。「書いていいカートだ」という主張は持たない。
 *   - 本体は計画を検証し、控えがあるかを確かめ、確認画面を出してから書く。
 *   - ダンパーとファームは範囲とカートをそれぞれもう一度確かめる。
 * W1（空きブロック）と、W2+W3 の空き欄だけへの登録を本体は受け付ける。
 * それ以外の印（flags）の計画は断る。将来の欄を黙って無視しないため。
 * 版と大きさ：version と structSize を先頭に置き、伸ばすときは末尾に足す。
 */
#ifndef MUSASHI_MUPPI_WRITE_H
#define MUSASHI_MUPPI_WRITE_H
#include <stdint.h>
#include <stddef.h>

#define MUPPI_WRITE_VERSION 1

#define MUPPI_W_HAS_MAP 0x01u   /* W2：地図（W1 の本体は断る） */
#define MUPPI_W_HAS_DIR 0x02u   /* W3：ディレクトリ（W1 の本体は断る） */
#define MUPPI_W_DELETE  0x04u   /* 消す・入れ替える：カートをまるごと消して
                                 * 書き直す（ダンパーの rewriteAll）。
                                 * DELETE だけ＝dirSlot の欄のゲームを消す。
                                 * DELETE|HAS_MAP|HAS_DIR＋data＝入れ替え
                                 * （mapIndex は dirSlot と同じ）。
                                 * 本体が控えと確認画面のあとで書く（2026-12-19） */

#define MUPPI_W_BLOCK 0x20000u  /* 128 KB */
#define MUPPI_W_PAGE  128u
#define MUPPI_W_MIN   0x60000u  /* ブロック3。W1 で書けるのはここから */
#define MUPPI_W_END   0x100000u /* GB メモリのフラッシュ全部（1 MB） */

typedef struct MuppiWritePlan {
    uint32_t       version;    /* = MUPPI_WRITE_VERSION */
    uint32_t       structSize; /* = sizeof(MuppiWritePlan) */
    uint32_t       flags;      /* MUPPI_W_HAS_*。W1 だけなら 0 */
    uint32_t       flashStart; /* フラッシュの番地（128 の倍数、MUPPI_W_MIN 以上） */
    uint32_t       flashLen;   /* 長さ（128 の倍数） */
    const uint8_t *data;       /* flashLen バイト */
    uint32_t       firstBlock; /* 確認画面用。番地から出した値と違えば本体が断る */
    uint32_t       blockCount; /* 確認画面用。同上 */
    const char    *title;      /* 確認画面に出す名前（UTF-8） */
    /* W2+W3（2026-12-18 追加、etc_Plug-in 下書きと同じ並び）。
     * 本体が受け付けるのは、地図の項目と名前一覧の欄の両方が空き
     * （全部 FF）で、消さずに書ける登録だけ。flashLen は 0。 */
    uint32_t       mapIndex;   /* 地図の項目番号（1〜7） */
    uint8_t        mapEntry[3];/* 地図の項目の 3 バイト */
    uint8_t        reserved0;
    uint32_t       dirSlot;    /* 名前一覧の欄の番号（mapIndex と同じ） */
    const uint8_t *dirRecord;  /* 512 バイトの欄 */
} MuppiWritePlan;

/* 本体の口（Muppi が呼ぶ）。submit は Muppi の画面（本体と同じ
 * スレッド）から呼ばれる。本体は呼ばれているあいだに plan の中身を
 * 写し、控えのチェック・確認画面・書き込みを受け持つ。
 * 戻り値：0 = 受け取った。負 = 受け取らない（message に理由 UTF-8）。 */
typedef struct MuppiWriter {
    uint32_t structSize; /* = sizeof(MuppiWriter) */
    void    *user;
    int (*submit)(void *user, const MuppiWritePlan *plan,
                  char *message, uint32_t messageCap);
} MuppiWriter;

#define MUPPI_WRITER_HAS(w, field) \
    ((w)->structSize >= offsetof(MuppiWriter, field) + sizeof((w)->field) && (w)->field != NULL)

#endif /* MUSASHI_MUPPI_WRITE_H */
