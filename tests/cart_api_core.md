# cart API v1 — コア側の本実装（0.8.1）

日付：2026-12-05
対象：MusashiGB 0.7.17g のあと（次の版 0.8.1 の目玉）
資料：`sdk/emu_cart.h`（仕様）、`tests/cart_api_v1_draft.md`（設計書）、
`tests/core_side_test_prototype.diff`（Claude のテスト用試作 94行。
**当てるパッチではない**。本実装は試作を参考に書き直した）、
`tests/README_cart_mbc7.txt`（状態の配置）。

## 結論

コア側の口ができた。拡張 DLL がないときは、0.7.17g と1ビットも違わない。
両マニフェスト 143/17/3、GATE PASS、退行 0。Tobu Girl 4/4 一致。
`emu_cart_attach` の検査はプローブ 65/65 PASS。

## gb.c

- 旧（0.7.17g）：`d1a51d8b904289f55480d8cd1dc5a8a7`、176,287バイト、3,815行
- 新：`ae4d1dc5f38cba1c0e321bdf8664922e`、183,060バイト、3,927行（+112行）
- `sizeof(GB) = 274808` は変わらない（新しいフィールドはなし。
  ext_state は `reserved[]` の末尾64バイトを使う）。

## 変更した場所の一覧

| 場所 | 内容 |
|---|---|
| 先頭 `#include` | `#include "../../sdk/emu_cart.h"` を追加。相対パスなので、build.sh でも src/test のハーネスでも `-I` なしで通る（gb.c のある src/core/ からの相対）。ファイル頭のコメントにも cart API の一行を追加。 |
| `rtcRun` の直後（`cartWrite` の前） | 口の本体。`MBC_EXT 7`、`cartExt`、`cartLoading`、`cartExtHas`（任意関数の有無を attach 時に覚えるビットマスク）、`extSetBanks`（g.lo/g.hi に書く）、`extSetDirty`（sramDirty = 1）、`extCtx()`（state は `g.reserved + sizeof g.reserved - EMU_CART_STATE_SIZE`、ram は g.ram、rom/romSize/nowSec、setBanks/setDirty）。外に出す関数：`emu_cart_api_version()`、`emu_cart_attach()`、`emu_cart_builtin()`、`emu_cart_input()`。 |
| `cartWrite` / `cartRamRead` / `cartRamWrite` の先頭 | 拡張がついていたら（`g.mbc == MBC_EXT && cartExt`）表の関数を呼んで return。 |
| `cartInit` の末尾（`cartUpdate()` の後） | 拡張がついていて、ROM の種類が組み込みでなければ（`cartExt && !emu_cart_builtin(t)`）、`g.mbc = MBC_EXT`、`g.ramSize = cartExt->sramSize(&c)`、`g.battery = g.ramSize > 0` を立て、`cartExt->init(&c, !cartLoading)` を呼ぶ。 |
| `tickCorePre` / `tickCorePost`（`rtcRun` の隣） | 拡張がついていて tick があれば（キャッシュしたフラグ）、`cartExt->tick(&c, rt / 2)` を呼ぶ。`rt/2` は通常速度の T サイクル（rt = 4 が通常、2 が倍速）。 |
| `rawRead`（デバッガー用、$A000-$BFFF） | 拡張がついていれば `ramPeek` を使う。なければ $FF を返す。CPU の `busRead` は変えていない（副作用ありのまま）。 |
| `emu_rumble_active` | 拡張がついていて rumble があれば、表の `rumble` の結果を返す（組み込みの振動処理より先）。 |
| `emu_load_rom` | `emu_reset()` の前後で `cartLoading = 1` / `0`（init の resetOnly の区別）。 |
| `emu_sram_size` / `emu_sram_save` / `emu_sram_load` の先頭 | 拡張がついていたら表の関数に任せる。 |

## 試作との違い（本実装で足した4点＋α）

1. **`emu_cart_builtin(uint8_t t)` を外に出した。** コアが扱う種類なら 1、扱わない種類なら 0。組み込み：ROM/ROM+RAM（0x00/0x08/0x09）、MBC1（1-3）、MBC2（5-6）、MBC3（0x0F-0x13）、MBC5（0x19-0x1E）、TAMA5（0xFD）、HuC3（0xFE）、HuC1（0xFF）。0 を返すもの：MMM01（0x0B-0x0D）、MBC4（0x15-0x17）、MBC6（0x20）、**MBC7（0x22）**、ポケットカメラ（0xFC）、その他未知の種類。ホストはこの関数で「拡張を使うかどうか」を決める。
2. **`tick` の呼び出し。** `rtcRun` の隣（`tickCorePre` / `tickCorePost`）に置いた。渡す値は `rt / 2`（通常速度の T サイクル。倍速では CPU の実サイクルの半分）。
3. **`rumble` の呼び出し。** `emu_rumble_active` の中で、拡張の `rumble` を組み込みより先に見る。
4. **デバッガーの `rawRead` で `ramPeek` を使う。** 拡張カートのとき、メモリを見ただけで EEPROM の待ち時間が進む問題（etc_ver からある）を直す。`ramPeek` が NULL のときは $FF。
5. **（試作からの追加の安全策）** `cartInit` の拡張ブロックに `!emu_cart_builtin(t)` の条件を足した。組み込みの種類は、ホストが誤って表を付けたとしても拡張に渡さない（設計書の「組み込みが優先」をコア側でも守る）。正しい流れ（ホストが組み込みでは表を付けない）では動きは試作と同じ。

## Claude からの追加の注意3点（2026-12-05）への対応

1. **tick に渡す数：**「通常速度の T サイクル」。`rt` は通常速度換算の値（通常 4、倍速 2）なので、`rt / 2` を渡すことで、倍速では CPU の実サイクルの半分になる。呼び出し位置は `rtcRun` の隣（設計書通り）。**まとめ渡し（バッチ）について：** Claude の「毎命令呼ぶのは重いので、まとめて渡して構わない」は許可であって必須ではないため、今回は `rtcRun` の隣で直接呼ぶ形にした。理由：(a) 設計書の位置に正確に置ける、(b) MBC7 は tick を使わないので、実際にこの経路を通る拡張はまだない（拡張なしのときの負荷はキャッシュしたフラグの確認1回のみ）、(c) まとめるにはコア外の蓄積カウンタが要り、ステートセーブの読み込み・リセットで古い分が残る危険がある。約束（通常速度の T サイクル）は変わらないので、tick を使う拡張が出てきて負荷が測れたら、そのときにまとめる形に変えられる。
2. **EMU_CART_HAS は attach のときに1回だけ調べてキャッシュする。** `emu_cart_attach` の成功時に、任意関数（ramPeek / tick / input / rumble）の有無を `EMU_CART_HAS` で評価し、`cartExtHas`（ビットマスク）に覚える。呼び出し側は `cartExtHas & CART_HAS_*` を見るだけで、命令ごとに表の大きさを確かめない。外すとき（NULL を渡す）は `cartExtHas = 0` に戻す。失敗した attach では `cartExt` / `cartExtHas` は変えない（前に付いていた表が残る）。
3. **`emu_cart_builtin(0x22) は 0 を返す。** プローブで確認済み（下記）。あわせて、**拡張がない状態でカービィ（0x22 の ROM）を開いたとき、今までどおり落ちずに動くこと**も確認した。合成した 0x22 ROM（32KB、RAM 0x03、JR -2 のループ）を拡張なしで開くと、`g.mbc == 0`（ROMのみ）になり、3フレーム問題なく動いた。`emu_rumble_active()` は 0。

## ビルドと自己テスト

- `src/build.sh`：exit 0。`dist/MusashiGB/MusashiGB.exe` 3,061,760バイト（0.7.17g と同じ大きさ。ホストは触っていない）、`dist/MusashiGB/plugins/gb.dll` 58,368バイト（新）。DLL に `emu_cart_api_version` / `emu_cart_attach` / `emu_cart_builtin` / `emu_cart_input` の4つの export があることを確認済み。exe の md5 は 0.7.17g のものと同一（`801047f5168bd36dabc978ce877264bf`、Go は `-trimpath` で決定的）。
- コア自己テスト（build.sh 内）：`state size=274808 load=1`、`roundtrip cycles OK, pc OK, fb OK`、CGB、fuzz bad=0、600 frames in 1.00s。
- ツールチェーン：`lld-link` が無かったため、`tests/restore_toolchain.py` で復旧してからビルドした（TOOLS.md 通り）。
- 注意：最初のマニフェスト実行で 21 本の ROM が「ROM not found」になった（/tmp が消えて Blargg ROM と dmg-acid2.gb が無くなっていた）。`~/workspace/user/files/gb-test-roms-master.zip` から復旧し、dmg-acid2.gb は KGameBoy リポジトリから取り直した（32,768バイト、md5 `8cd4f8106eea54fee4fdd7fe3edcfb5d`、一致）。復旧後に再測定し、0件になった。**マニフェストの runner は ROM が無い行の比較を飛ばすため、「ROM not found」が 0 であることを確かめてから結果を信じること。**

## 両マニフェスト

`run` を現行 gb.c からリビルドして測定。ベースラインは 0.7.17g の出力。

| | total | pass | fail | no-verdict | regressions | improved | GATE | ROM not found |
|---|---|---|---|---|---|---|---|---|
| 標準 | 163 | 143 | 17 | 3 | 0 | 0 | PASS | 0 |
| CGB | 163 | 143 | 17 | 3 | 0 | 0 | PASS | 0 |

- 判定の列（名前＋判定）は、標準・CGB とも 0.7.17g のものと**完全に同一**（`cut -f1,2` で diff、差分なし）。
- 出力：`tests/manifest_cartapi_std.txt` / `tests/manifest_cartapi_cgb.txt`（PPM は `tests/manifest_cartapi_std/` / `tests/manifest_cartapi_cgb/`）。

## Tobu Girl

`run` で測定。4/4 一致。

| ROM | 600F | 3600F |
|---|---|---|
| tobu.gb | `2df4b015477413849bcf523e043b8a98` | `8b62d5d80a834c28f6e3f328f07211ed` |
| tobudx.gb | `5ef765f81ac36b3a8acaababb879b853` | `53bfe8f1cb32378f788fb8e62b143de9` |

## emu_cart_attach の検査（プローブ）

プローブ：`src/test/probe_cart_attach.c`（`cc -O2 -o probe_cart_attach probe_cart_attach.c` でビルド）。**65/65 PASS、exit 0。**

- `emu_cart_api_version() == 1`。
- `emu_cart_builtin`：組み込み 14 種類が 1（0x00/0x01/0x03/0x05/0x08/0x09/0x0F/0x10/0x13/0x19/0x1E/0xFD/0xFE/0xFF）、非組み込み 5 種類が 0（**0x22**/0x0B/0x15/0x20/0xFC）。
- `emu_cart_attach`：NULL で外せる（1 を返す）。版違い（apiVersion 2）を断る。structSize が小さいもの（sramLoad までしか覆わない）を断る。必須関数のみ（structSize = offsetof(ramPeek)）は通る。必須関数が1つでも NULL なら断る（init/write/ramRead/ramWrite/sramSize/sramSave/sramLoad の7通りすべて）。任意関数が NULL でも通る。structSize 0 を断る。失敗した attach では、前に付いていた表が残る。
- キャッシュ：フル表では `cartExtHas` が4ビットすべて立ち、必須関数のみの表では 0 になる。外すと 0 に戻る。
- 偽の拡張での端から端の確認：合成した 0x22 ROM を開くと `g.mbc == 7`、init が呼ばれる（読み込み時は resetOnly 0、リセット時は 1）、`setBanks` が g.lo/g.hi に反映される、g.ramSize = 256・g.battery = 1、cartWrite/cartRamRead/cartRamWrite が表に委譲される、emu_sram_size/save/load が表に委譲される（256バイト、0xA5）、`emu_cart_input` が傾きを表に渡す、`emu_rumble_active` が表の値（1）を返す、デバッガーの読み出しが `ramPeek`（0x5A）を使う。1フレーム回すと、tick に渡された T サイクルの合計が、進んだサイクル数と**完全に一致**する（通常速度換算）。
- 拡張なしの 0x22 ROM：`g.mbc == 0`（ROMのみ）、3フレーム問題なく動く、振動は 0。

## Go（ホスト側は触っていない）

- `go test -count=1 .`：ok（2.218s）。`GOOS=windows go test -c`：exit 0。go vet は既知の `singleinstance.go:56` のみ。gofmt は clean。

## tick の絶対値の確認（Claude の指摘への回答、2026-12-05、Muse が直接測定）

- Claude の指摘：`rt = g.dbl ? 2 : 4` が「1 M サイクルあたりの通常速度の T サイクル数」なら、渡すべき数は `rt` そのもので、`rt/2` だと半分になってしまうのではないか。確かめ方は、通常速度で1フレーム分の tick を足すと約 70224 になれば正しい。倍速でも同じく約 70224。
- **測定結果：1フレームで fakeTickSum = 70228、dcyc = 70228、呼び出し回数 35114。約 70224 で正しい。**（70224 との差 4 は、フレームの区切りの 1 M サイクル分の丸め。）
- **なぜ `rt/2` で正しいか：** tick は1 M サイクルあたり2回呼ばれる（tickCorePre と tickCorePost）。それぞれが `rt/2` を渡すので、1 M サイクルあたりの合計は `rt` になる。通常速度では rt = 4 なので 1 M サイクルあたり 4、1フレーム（17556 M サイクル）で 70224。倍速では rt = 2 だが、1フレームあたりの M サイクル数が2倍（35112）になるので、合計は同じく 70224。PPU のドット数（1フレーム 70224 ドット）と tick が同じ `rt` ずつ進むため、構造上も一致する。Claude の心配（半分になる）は、呼び出しが2回あることで解消される。

## 残っていること

- **ホスト側（Go）の変更は別作業。** 本体が `cart_*.dll` を読み込み、`emu_cart_builtin` で種類を聞き、`emu_cart_attach` で表を渡し、`emu_cart_input` で傾きを渡す部分は、まだ作っていない。コア側だけでは、拡張 DLL は動かない。
- Claude が残りのテストを通す予定：207本が変わらないこと（この記録の両マニフェストがその一部）、版が違う DLL を断ること、通信プレイでカービィ2台を動かすこと。カービィの画面比較（etc_ver との 4500フレーム一致）と、古い etc_ver のステートの読み込みは、Claude 側の `cart_mbc7.dll` と本体の変更がそろってから。
- 拡張 DLL は手元にないため、API の動作確認は「拡張なしで結果が変わらないこと」と「ヘッダーの約束を `emu_cart_attach` が正しく検査すること」の2点で行った（プローブ 65/65）。本物の `cart_mbc7.dll` を使った確認は Claude 側。
