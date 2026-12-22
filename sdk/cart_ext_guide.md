# カートリッジ拡張の作り方（cart API v1）

MusashiGB 0.8.1 以降は、本体が扱わない種類のカートリッジを、`plugins` フォルダに置く
DLL（`cart_*.dll`）で動かせます。この文書は、その DLL を自分で作るための手引きです。

- 約束（API）：`sdk/emu_cart.h`
- 雛形：`sdk/cart_template/cart_template.c`（フォルダごとコピーして書き換えるだけで動く最小の例。`emu_cart.h` の複製も入っているので単体で完結します）
- お手本：`cart_mbc7`（コロコロカービィの MBC7。傾きセンサーと EEPROM。cart_mbc7-v1.0.zip の src）

---

## 1. できること・できないこと

**できること**
- カートリッジのバンク切り替え（ROM・RAM）
- 電池で残るセーブ（.sav の形は自由）
- 時計など、時間で進む部品（`tick`）
- 本体からの入力の受け取り（今は「傾き」だけ）
- 振動（`rumble`）

**できないこと（v1）**
- 本体が自分で扱う種類（MBC1/2/3/5、TAMA5、HuC1、HuC3 など）の置き換え。
  組み込みの種類は本体が優先します。ただし例外として、`cart_handles_rom`
  （2026-12-18 追加、任意）を出して ROM 自体を名乗り出た拡張は、組み込みの
  種類でもその ROM を担当できます（GBメモリ用）。詳しくは `emu_cart.h` の
  冒頭コメントを見てください。
- 画面・音・ボタン入力への直接の介入。
- 傾き以外の入力（カメラの画像など）。新しい入力の種類は、将来 v1 のまま後ろに足せます。

---

## 2. 始め方

1. `sdk/cart_template` フォルダを丸ごとコピーします。
2. `cart_template.c` を `cart_<名前>.c` に名前を変えます。
   **DLL の名前は必ず `cart_` で始めてください。** 本体は `plugins\cart_*.dll` だけを
   拡張として読み込みます。
3. `CART_TYPE` を、動かしたいカートリッジのヘッダー `$0147` の値にします。
4. 「1. どのカートか」〜「5. 表」の順に、中身を書き換えます。
5. テスト（`cart_template_test.c`）を自分のカートに合わせて直し、通します。
6. ビルドして、できた DLL を MusashiGB の `plugins` に置きます。

---

## 3. 守ること

| 規則 | 理由 |
|---|---|
| **変わる値を static 変数やグローバル変数に置かない。** すべて `ctx->state`（64バイト）か `ctx->ram` に置く。 | ステートセーブに自動で入る。通信プレイでは1つの DLL が2台のコアに使われるので、DLL 側に状態があると2台が混ざる。 |
| **libc（memset・printf など）や Windows の関数を使わない。** | 本体のコアと同じく、何にも依存しない DLL にするため。ループで書けば足ります。 |
| **`ctx` の中のポインタは、その呼び出しの間だけ使う。** 取っておかない。 | 次の呼び出しでは別の場所を指していることがある。 |
| **state はバイトの並びで定義する**（`uint8_t` だけの構造体）。 | コンパイラが変わっても同じ並びになり、ステートの互換が保てる。 |
| **state の先頭に目印（magic）と版の番号を置く。** | 中身がまだ 0 の古いステートや、別の版で保存したステートを見分けられる。 |
| **1つの種類は1つの DLL だけが扱う。** | 同じ種類を扱う DLL が2つあると、ファイル名の順で先のものが使われる。 |

---

## 4. 関数の説明

本体（コア）は、必要なときに表の関数を呼びます。どれも `EmuCartCtx *c` を受け取ります。

### `c` の中身

| 名前 | 中身 |
|---|---|
| `state` | 64バイト。ステートセーブに入る。ここに変わる値をすべて置く |
| `ram` / `ramCap` | コアのカートリッジ RAM（128 KiB）。.sav の元。ステートセーブにも入る |
| `rom` / `romSize` | ROM の中身と大きさ（16 KiB 単位に切り上げ） |
| `nowSec` | 本体の時刻（1970年からの秒）。時計のカートで、遊んでいない間の時間を足すのに使う |
| `setBanks(lo, hi)` | `$0000-3FFF` と `$4000-7FFF` に見せる ROM の位置（バイト単位）を決める |
| `setDirty()` | セーブが変わったことを本体に知らせる（本体が3秒ごとに .sav を書く） |

ROM の読み出しはコアが自分で行います。拡張は `setBanks` で「どこを見せるか」を決めるだけです。
見せている位置はコアのステートに入るので、拡張が覚えておく必要はありません。

### 必ず用意するもの

| 関数 | いつ呼ばれるか | すること |
|---|---|---|
| `init(c, resetOnly)` | ROM を開いたとき（0）とリセットのとき（1） | state を電源を入れた直後の値にし、`setBanks` で最初のバンクを決める。RAM はリセットでも消さない。.sav はこのあとに読み込まれる |
| `write(c, a, v)` | `$0000-7FFF` への書き込み | バンクの切り替えなど、カートのレジスタの処理 |
| `ramRead(c, a)` | `$A000-BFFF` の読み出し | RAM か、カートの部品の値を返す。何もなければ `$FF` |
| `ramWrite(c, a, v)` | `$A000-BFFF` への書き込み | RAM に書いたら `setDirty()` を呼ぶ |
| `sramSize(c)` | .sav の大きさを聞かれたとき | バイト数。セーブがなければ 0 |
| `sramSave(c, buf, max)` | .sav を書くとき | `buf` に書いてバイト数を返す。`max` が足りなければ 0 |
| `sramLoad(c, buf, size)` | .sav を読んだとき | `buf` から戻す。成功で 1 |

### 必要なときだけ用意するもの（いらなければ表に 0）

| 関数 | 中身 |
|---|---|
| `ramPeek(c, a)` | デバッガーのメモリ表示用。`ramRead` と同じ値を、**何も変えずに**返す。用意しないと、デバッガーには `$FF` と表示される |
| `tick(c, tcycles)` | 時間が進んだ分。**通常速度の T サイクル**（1秒 = 4,194,304）。倍速モードでも同じ単位。時計のカートで使う |
| `input(c, kind, x, y)` | 本体からの入力。`EMU_CART_INPUT_TILT` は傾き（ミリg、0 が水平。+x は右側が下、+y は上側が奥）。本体が1フレームに1回呼ぶ |
| `rumble(c)` | 振動の状態。1 = オン。本体が DS4 を振動させる |

---

## 5. 表と、DLL が出す3つの関数

```c
static const EmuCartApi api = {
    EMU_CART_API_VERSION, sizeof(EmuCartApi),
    tInit, tWrite, tRamRead, tRamWrite, tSramSize, tSramSave, tSramLoad,
    tRamPeek, 0 /* tick */, 0 /* input */, 0 /* rumble */
};
EXPORT uint32_t cart_api_version(void) { return EMU_CART_API_VERSION; }
EXPORT int cart_handles(uint8_t cartType) { return cartType == CART_TYPE; }
EXPORT const EmuCartApi *cart_api(void) { return &api; }
```

- 表の先頭の2つ（API の版と表の大きさ）は、このまま書いてください。本体はこの2つで、
  古い DLL や形の合わない DLL を見分けます。
- `cart_handles` は、扱える種類なら 1 を返します。複数の種類を扱ってもかまいません。

---

## 6. ビルド

どの方法でも、**C ランタイムをつながない**のが要点です。

### Visual Studio

「x64 Native Tools Command Prompt for VS」を開いて、`build_msvc.bat` を実行します。中身は次の2行です。

```
cl /nologo /O2 /GS- /W3 /c cart_template.c
link /nologo /DLL /NODEFAULTLIB /ENTRY:_DllMainCRTStartup /OUT:cart_template.dll cart_template.obj
```

- `/GS-` と `/NODEFAULTLIB` で、C ランタイムを使わない DLL になります。
- リンクで `unresolved external symbol memset`（または `memcpy`）と出たら、大きな配列や
  構造体をまとめて初期化・コピーしている所があります。ループで書き直してください。

### MinGW-w64

`build_mingw.bat`：

```
gcc -O2 -shared -nostdlib -ffreestanding -fno-builtin -o cart_template.dll cart_template.c -Wl,-e,_DllMainCRTStartup
```

### Linux / macOS（clang + lld）

`build.sh`。Windows 用の DLL を作り、そのあとテストも動かします。

---

## 7. テスト

`cart_template_test.c` は、**MusashiGB なしで**拡張を試すための小さな台です。コアの役
（64バイトの state、RAM、`setBanks`、`setDirty`）をまねて、ゲームと同じ順で読み書きします。

```
cc -o cart_template_test cart_template_test.c
./cart_template_test
```

自分のカートでは、少なくとも次のことを確かめてください。
- バンクを切り替えると、`$4000-7FFF` に正しいバンクが見える
- RAM の読み書きと、`setDirty` が呼ばれること
- .sav を保存して読み戻すと同じになること
- **state の64バイトを保存して戻すと、カートが同じ状態に戻ること**（ステートセーブ）
- リセット（`init(c, 1)`）でレジスタが戻り、RAM は残ること

---

## 8. MusashiGB で確かめる

`plugins` に DLL を置いて起動し、ROM を開いたら、`logs\musashigb.log` を見ます。

| ログ | 意味 |
|---|---|
| `cart extension: cart_xxx.dll (API v1)` | 読み込めた |
| `cart: cart_xxx.dll attached for type $EE` | その ROM に使われている |
| `cart extension error: cart_xxx.dll: no cart_api` など | 3つの関数のどれかが出ていない |
| `... API v2 (core is v1)` | API の版が合わない |
| `cart: ... not attached for type $EE (core refused the table)` | 表の先頭の2つが正しくない、または必ず用意する関数が欠けている |

何もログが出ない場合は、DLL の名前が `cart_` で始まっているか、`plugins` に置いたかを確かめてください。

---

## 9. 版の約束

- `EMU_CART_API_VERSION` は **API の版**で、MusashiGB の版（0.8.1 など）とは別です。
  MusashiGB が新しくなっても、API の版が 1 のままなら、同じ DLL がそのまま使えます。
- v1 のまま増えるのは、表の**後ろに足す**任意の関数だけです。並びや意味が変わるときは、
  API の版が 2 になり、古い DLL は本体が読み込みを断ります。
- 古い本体に新しい DLL を置いたときも、本体は自分が知っている範囲の関数しか使いません。

---

## 10. 配る前に

- **ROM は同梱しない**でください。
- 説明書に、対応するカートリッジ（`$0147` の値とソフト名）と、必要な MusashiGB の版を書いてください。
- セーブ（.sav）の形を書いておくと、ほかのエミュレータとの行き来がしやすくなります。
- **安全について：** DLL は MusashiGB の中でそのまま動くプログラムです。本体には、中身が安全かを
  確かめる手段はありません。使う人には、信頼できる作者の DLL だけを入れるよう伝えてください。
  ソースを一緒に配ると、確かめてもらいやすくなります。
