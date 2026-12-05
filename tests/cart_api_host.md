# cart API v1 — ホスト側の実装（0.8.1）

カートリッジ拡張 API（cart API v1）のホスト側（Go）。本体が起動時に
`plugins/cart_*.dll` を読み込み、ROM を開くときにコアの
`emu_cart_builtin` で種類を聞き、組み込みでなければ拡張の表を
`emu_cart_attach` でコアに渡し、DS4 の加速度を毎フレーム
`emu_cart_input(EMU_CART_INPUT_TILT, x, y)` でコアに渡す。
コア側は `tests/cart_api_core.md`（gb.c `ae4d1dc5…`）。

## 版番号 — 0.8.1（2026-12-05）

- カートリッジ拡張の版は **0.8.1**。「次回 0.7.2」はすでに配布済みの版
  （DS4 入力修正、2026-12-03）で番号が重なるため。0.8.0 は中止になった
  MBC7＋DS4 ジャイロ版の番号でもあるため、0.8.1 にした（リコの決定）。
- ホスト側のファイルのコメントの「(cart API v1, 0.7.2)」をすべて
  「(cart API v1, 0.8.1)」に書き換えた（cart.go、cart_test.go、
  cart_windows.go、tilt.go、config.go、plugin.go、main.go、i18n.go、
  tiltwin.go、計 11 か所）。ps4.go の「(v0.7.2, ...)」（DS4 入力修正の
  記録）は歴史として残し、変えていない。
- **版表示そのものはまだ「0.7.17g」のまま**（`CORE_VERSION` は
  gb.c の `"0.7.17g"`、`appVersion` は log.go の `"0.7.17g"`）。
  リリース時に 0.8.1 にする。
- **区別（Claude より）**：ヘッダーの `EMU_CART_API_VERSION 1` は
  **API の版**で、MusashiGB の版番号（0.8.1）とは別のもの。**1 のまま
  変えない。** DLL が確かめるのはこちらの 1 だけ。そのため、0.8.1 の
  あとに MusashiGB の版が上がっても、表の並びや意味を変えない限り、
  同じ cart_mbc7.dll がそのまま使える。ホスト側の
  `emuCartAPIVersion = 1`（cart.go）も 1 のまま。

## 変更したファイルと場所

### 新規（純粋ロジック、Linux でもテスト可）

- `src/host/cart.go`
  - `emuCartAPIVersion = 1`、`emuCartInputTilt = 1`。
  - `cartCore` インターフェース（`Has`/`Call`。`*Plugin` が満たし、
    テストは fake を使う）。
  - `cartExt`（name/path/version/api/handles）、`cartExtFor`（ファイル名順
    で先のものを返す）、`cartTypeOf`（ヘッダー $0147）、`cartAttach`
    （版・拒否の検査）、`cartDetach`（`emu_cart_attach(0)`）。
  - `attachCartExtForROM(core, exts, data) (*cartExt, string)` —
    **ROM を開くたびに付け外しを必ず決める**（注意1を参照）。返すのは
    付けた拡張とログ用の1行（空のときはログなし）。
  - `cartMBCExternal = 7`、`stateMBCOffset = 141920`、
    `stateMagic = 0x53424754`、`stateMBC(b, size) (int, bool)` —
    ステートファイルから g.mbc を読む（注意2を参照）。
- `src/host/tilt.go`
  - `TiltConfig`（AxisX/AxisY、InvertX/InvertY、Gain、Deadzone、
    Smoothing、XInputPad、UseDS4/UseXInput）、`defaultTiltConfig()`
    （axis_x=0、axis_y=2、invert なし、gain=100、deadzone=25、
    smoothing=30、xinput_pad=0、use_ds4=1、use_xinput=1）。
  - `tiltDS4MilliG`（neutral 引き、8192 = 1g、校正した符号）、
    `tiltXInputMilliG`（いっぱいで 1000 ミリg）、`tiltState`、
    `tiltSample`（gain・デッドゾーン・平滑化）、`tiltDeadzone`、
    `tiltCalibRight`（gain = 491520/|D|、10..500 に丸め、この傾きで
    0.6g）、`tiltCalibAway`、`tiltCalibMin = 1500`。
- `src/host/cart_unix.go` — `loadCartExts` のスタブ（DLL は Windows 専用）。
- `src/host/cart_test.go` — 下記のテスト。

### 新規（Windows 専用）

- `src/host/cart_windows.go`
  - `loadCartExts`（`cart_*.dll` を glob・ソートして読む）、
    `loadCartExtDLL`（`cart_api_version`/`cart_handles`/`cart_api` を
    要求。版が 1 でなければ読み込まない。ログに
    「API v%d (core is v%d)」）。
  - `detachCartExt`（セーブを書いたあとに外す）。
  - 傾きの入力元：`tiltSourceFor`（プレイヤーごとに割り当てデバイス
    優先。単独プレイのみ未割り当て時にフォールバック。通信プレイでは
    相手のデバイスを借りない）、`tiltDS4Source`、
    `tiltAnyDS4Source`、`tiltXInputSource`（右スティックのデッドゾーン
    8689）、`xinputRightStick`。
  - `tiltStateFor`、`tiltActive`、`tiltReset`（ROM を開いたとき・
    リセットのとき・タッチパッド短押しで neutral を取り直す。レポートが
    なければ次フレームで自動取得）、`tiltUpdate`（DS4 → neutral 引き・
    ミリg 変換・平滑化。校正中は (0, 0)。入力元なしも (0, 0)）、
    `tiltTick`（1フレームに1回、拡張カートが開いているプレイヤーだけ
    `emu_cart_input` を呼ぶ。符号拡張のため `uintptr(int32(x))`）、
    `tiltTouchTick`（タッチパッド短押しで neutral 取り直し、約1秒長押しで
    校正の開閉。3フレーム未満は無視）。
- `src/host/tiltwin.go` — 校正ダイアログ（モデルレス）。下記の「校正」を参照。

### 変更（既存ファイル）

- `src/host/plugin.go` — `pluginFuncs` に4つのコア関数を追加
  （`emu_cart_api_version`、`emu_cart_builtin`、`emu_cart_attach`、
  `emu_cart_input`。任意扱い：古いコアでは `Call` は 0 を返す）。
  `loadPlugins` は `cart_*.dll` を飛ばす（コアとして読もうとして
  「not a plugin」エラーを毎回出すのをやめる）。
- `src/host/config.go` — `Config.Tilt TiltConfig`。`tilt_axis_x` /
  `tilt_axis_y`（0..2）、`tilt_invert_x` / `tilt_invert_y`、
  `tilt_gain`（10..500）、`tilt_deadzone`（0..500）、
  `tilt_smoothing`（0..100）、`tilt_xinput_pad`（0..3）、
  `tilt_use_ds4` / `tilt_use_xinput` を読む。`saveConfig` は `[tilt]`
  ヘッダー＋ `tilt_*` キーを書く（ヘッダー行は読み込み時に飛ばされる）。
- `src/host/ps4parse.go` — `ps4State` に `ax, ay, az int`（加速度 raw
  int16）と `touch bool` を追加。`parseDS4Report` が入力レポートの
  バイト 19-24（data オフセット +18/+20/+22、USB base 1・Bluetooth
  base 3 の両方）を加速度として読む。タッチパッドはバイト +6 の
  ビット 0x02。
- `src/host/ps4.go` — `ps4AccelForPath(path)`：ボタン用に読んでいる
  同じ Raw Input レポートから最新の加速度＋タッチパッドを返す。採用
  されていない・古い（>1s）デバイスは ok=false。デバイスを二重に
  開かない。
- `src/host/main.go`
  - `idTiltCalib = 363`（LinkAudio 360–362 の次、Lang 370 の前）。
  - `App` に追加：`cartExts []*cartExt`、`cartExt *cartExt`、
    `tilt1, tilt2 tiltState`、`tiltTouchFrames int`、
    `tiltTouchStart time.Time`、`tiltTouchLong bool`、
    `tiltWin` / `tiltStepLabel` / `tiltReadLabel uintptr`、
    `tiltReadTick int`。
  - `main()`：コアのプラグインのあとで cart 拡張を読み込み、ログに
    `cart extension: %s (API v%d)`／`cart extension error: %s`。
  - `loadROM`：`loadBootROMs` のあと、`emu_load_rom` の前に
    `attachCartExtForROM`（付け外しを必ず決める）。読み込み失敗時は
    `detachCartExt`。成功時に `app.cartExt` を設定。ROM が開いたあと
    `tiltReset(1)`。
  - `closeROM`：`writeSRAM()` のあと（拡張の `sram_save` が走る）に
    `detachCartExt`、`app.cartExt = nil`。
  - `loadState`：ステート guard（注意2）。2P 側の結果で OSD を分ける
    （下記）。
  - `emulateFrame`：フレームごとのループ内で `emu_run_frame` の前に
    `tiltTick()`。
  - `run()`：`app.tiltWin` を IsDialogMessage の対象に追加。
    `tiltCalibFrameTick()` を毎イテレーション呼ぶ（ROM なし・一時停止中
    でも校正の表示が生きる）。
  - `command()`：`idTiltCalib` → `tiltCalibOpen()`。`idReset` でも
    `tiltReset(1)`（通信プレイ中は `tiltReset(2)` も）。
  - `buildMenu()`：エミュレーションメニューに「傾きの校正...」を
    `idPadSelect` のあとに追加（常に有効。拡張カートを開く前でも校正でき、
    値は開いたときに使われる）。
- `src/host/link.go`
  - `Player2` に `cartExt *cartExt` を追加。
  - `startLink`：2P の `emu_load_rom` の前に `attachCartExtForROM`
    （1P と同じ表。DLL は1つ、状態はコアごとに別）。失敗時は
    `detachCartExt`。`p2.cartExt` を設定し、`tiltReset(2)`。
    セーブロック取得失敗時（busy）の abort 経路でも `detachCartExt`。
  - `stopLink`：`writeSRAM2()` のあとに `detachCartExt`。
  - `emulateLinked`：フレームごとのループ内でスライスループの前に
    `tiltTick()`（1P・2P 両方）。
  - `loadState2`：ステート guard（注意2）。戻り値を
    `(loaded, refused bool)` に変更。
- `src/host/i18n.go` — 英訳を追加（校正ダイアログの文言、ステート
  guard の文言）。

## Claude からの注意2点（2026-12-05、ホスト側で対応）

### 注意1 — DLL は、その DLL が扱う種類の ROM を開くときだけ付ける

コアは、付いている DLL を「組み込みでない種類」すべてに使う。そのため、
MBC7 の DLL を付けたまま別の種類の ROM（例えばポケットカメラ 0xFC）
を開くと、MBC7 として動いてしまう。

**対応**：`attachCartExtForROM`（cart.go）は、ROM を開くたびに付け外しを
**必ず決める**。扱う拡張が見つかれば付ける。見つからなければ
（組み込みの種類、扱える拡張がない、表を拒否された、ヘッダー種別が
読めない）**`emu_cart_attach(NULL)` で外す**。`closeROM` の外しだけに
頼らない。`loadROM`（1P）と `startLink`（2P）は、開く ROM ごとに
この関数を呼ぶ。

**テスト**：`TestAttachCartExtForROM`（cart_test.go）。fake コアで確認：
拡張の種類（0x22）は表を付ける。組み込みの種類（0x01）は外す
（`emu_cart_attach(0)` が呼ばれる）。扱う拡張がない種類（0xFC）は外す。
表を拒否されたときは、外す（拒否の attach のあとに detach が呼ばれる）。
ヘッダー種別が読めない短い ROM も外す。

### 注意2 — DLL がない状態で etc_ver のステートを読み込むと、バンクが壊れる

落ちはしないが、拡張なしで g.mbc == 7 のステートを読み込むと、コアは
ROM のみとして動き、カートリッジのバンクが壊れたまま遊べる状態になる。

**対応**：ステートを読み込む前に、そのステートが拡張を必要とするかを
確かめる。ステートファイルは GB 構造体そのもの（274,808 バイト）なので、
g.mbc の値を読める。

- `stateMBC(b, size)`（cart.go）：ステートファイルの g.mbc を読む。
  オフセットは `offsetof(GB, mbc) = 141920`（C プローブで測定、2026-12-05。
  新しいコアのフィールドは `reserved[]`（末尾）から切り出すため、この
  オフセットは安定。gb.c の GB 構造体の並びを変えたら再測定すること）。
  サイズ（`emu_state_size`）と先頭のマジック（"TGBS" = 0x53424754）を
  確かめ、ゴミファイルを拡張のステートと誤認しない。
- `loadState`（1P、main.go）：`stateMBC(b) == 7` かつ `app.cartExt == nil`
  のとき、読み込みを**断る**。ログに残し、メッセージボックスで
  「このステートはカートリッジ拡張を使って保存されています。
  対応する cart_*.dll を plugins フォルダに置いてください。」と出す。
  （Claude の言う「cart_mbc7.dll が必要です」を、汎用の形にした。
  ホストはどの DLL がどの種類を扱うかを知らないため、ファイル名は
  特定しない。）
- `loadState2`（2P、link.go）：同じ guard。戻り値を
  `(loaded, refused bool)` にし、断られたときは loadState が OSD で
  「スロット%d をロードしました（2P側のステートは拡張が必要です）」と
  出す（「2P側のステートなし」とは言わない）。
- 拡張が付いているとき（`app.cartExt != nil` / `p.cartExt != nil`）は
  guard は通る。組み込みの種類のステート（g.mbc が 7 でない）は
  guard の対象外で、そのまま読める。

**テスト**：`TestStateMBC`（cart_test.go）。fake のステート
（274,808 バイト、マジック＋ g.mbc を指定）で確認：mbc 7 / 1 / 0 /
-1 が正しく読める。マジック違い・サイズ違い・サイズ 0・nil は
ok=false。

## 校正ダイアログ（tiltwin.go）

- モデルレスウィンドウ（volwin.go と同じ作り）。クラス
  `MusashiGB TiltCalibWindow`、タイトル「傾きの校正」。
  ゲームは止めない（モーダルにするとメインループが止まり、音声が
  止まるため）。
- 3手順：(1) 水平に置いて「次へ」→ neutral を取る。(2) 右側を下に
  傾けて「次へ」→ `tiltCalibRight`（小さすぎると
  「もう少し大きく傾けてください」と表示してその場に留まる）。
  (3) 上側を奥に倒して「次へ」→ `tiltCalibAway`（同上）。完了で
  `app.cfg.Tilt`（AxisX/InvertX/Gain/AxisY/InvertY）に反映し、
  config.ini に保存。1P の neutral を新しい値にし、
  「傾きの校正が完了しました」と OSD に出す。
- 「中止」ボタン・Esc・×ボタンで中止（値は捨てる。「傾きの校正を
  中止しました」と OSD に出す）。
- 生の加速度表示（X/Y/Z、約6フレームに1回更新）。DS4 がなければ
  「DualShock 4 が見つかりません」。
- 「次へ」は既定ボタン（Enter で進む）。Esc は中止。
- タッチパッド約1秒長押しでも開閉できる（`tiltTouchTick`）。
  **ただし長押しの検出はプレイ中のみ**（`tiltTick` が
  `emulateFrame` / `emulateLinked` から呼ばれるため）。メニュー項目
  「傾きの校正...」はいつでも開ける。
- 校正中は `tiltUpdate` が (0, 0) を返す（ゲームは傾きに反応しない）。

## 新しいテストと結果

`go test -count=1 .`（Linux）：**77 本すべて PASS、0 FAIL**。

| テスト | 内容 |
|---|---|
| TestCartExtFor | 最初に扱える拡張を返す。nil を飛ばす |
| TestCartTypeOf | $0147 を読む。短い ROM / nil は ok=false |
| TestCartAttach | 版違い・表の拒否・古いコア・nil を断る。表のポインタが通る |
| TestCartDetach | `emu_cart_attach(0)` を呼ぶ。API なし・nil は何もしない |
| TestAttachCartExtForROM | **新規。注意1**：0x22 は付ける。組み込み（0x01）・扱う拡張なし（0xFC）・拒否・短い ROM は外す（`emu_cart_attach(0)`）。nil コアは何もしない |
| TestStateMBC | **新規。注意2**：mbc 7 / 1 / 0 / -1 が読める。マジック違い・サイズ違い・サイズ 0・nil は ok=false |
| TestTiltDS4MilliG | 水平は 0。軸 0 の 1g は +1000。軸 2 の 0.5g は +500。反転・軸選択 |
| TestTiltXInputMilliG | いっぱいで ~1000。半分で -500。中央は 0 |
| TestTiltDeadzone | 25 以内は 0。100 は 75（符号つき） |
| TestTiltSample | gain・平滑化（30 で 700→910）・デッドゾーンは平滑化の前 |
| TestTiltCalibRight | 右 1g は軸 0・gain 60。逆向きは反転。0.5g は gain 120。小さすぎは ok=false |
| TestTiltCalibAway | 上を奥へは軸 2。左/右の軸は除外。逆向きは反転。小さすぎは ok=false |
| TestTiltConfigRoundTrip | config.ini の往復。`[tilt]` ヘッダーが残る。既定値・範囲外は既定に戻る |
| TestPS4AccelParse | USB レポートのバイト 19-24 を加速度に、タッチパッドを読む。短いレポートは 0。Bluetooth（ID 0x11）も同じ |

fake コア（cart_test.go）は `emu_cart_builtin` にも対応（`builtin`
マップ）。実際の DLL 読み込みは Windows 専用のため、テストでは fake
の表・fake のコアを使う。

## ビルドと Go テストの結果

- `go test -count=1 .`（Linux）：ok（77 本 PASS）。
- `GOOS=windows go test -c`：exit 0。
- `gofmt`：clean。
- `go vet`：既知の警告のみ（`singleinstance.go:56`、unsafe.Pointer）。
- `src/build.sh`：exit 0。コアの自己テスト PASS（state size=274808、
  fuzz bad=0）。
  - exe：`dist/MusashiGB/MusashiGB.exe`、3,101,696 バイト、
    md5 `6e07ad5dc71d6294c62bd2ffbdf0b4cb`
    （0.7.17g の 3,061,760 バイトから増えた。ホストの変更分）。
  - gb.dll：`dist/MusashiGB/plugins/gb.dll`、58,368 バイト、
    md5 `f0c1a3388fb2d1940246db78fd464b5c`（コア側の記録と同じ値。
    gb.dll の md5 は PE タイムスタンプで変わるため参考値）。
  - gb.c：md5 `ae4d1dc5f38cba1c0e321bdf8664922e`（コア側と同一。
    **コアは触っていない**）。

## 両マニフェストの結果

`src/test/run` を現行 gb.c からリビルドして測定。ベースラインは
0.7.17g の出力（`tests/manifest_0717g_std.txt` /
`tests/manifest_0717g_cgb.txt`）。出力は
`tests/manifest_host_std.txt` / `tests/manifest_host_cgb.txt`
（PPM は `tests/manifest_host_std/` / `tests/manifest_host_cgb/`）。

| | total | pass | fail | no-verdict | regressions | improved | GATE | ROM not found |
|---|---|---|---|---|---|---|---|---|
| 標準 | 163 | 143 | 17 | 3 | 0 | 0 | PASS | 0 |
| CGB | 163 | 143 | 17 | 3 | 0 | 0 | PASS | 0 |

- 判定の列（名前＋判定）は、標準・CGB とも 0.7.17g のものと**完全に同一**
  （`cut -f1,2` で diff、差分なし）。

## Tobu Girl の md5

`run` で測定。4/4 一致（0.7.17g と同じ）。

| ROM | 600F | 3600F |
|---|---|---|
| tobu.gb | `2df4b015477413849bcf523e043b8a98` | `8b62d5d80a834c28f6e3f328f07211ed` |
| tobudx.gb | `5ef765f81ac36b3a8acaababb879b853` | `53bfe8f1cb32378f788fb8e62b143de9` |

## 拡張 DLL がない状態でのカービィ

- 実 ROM `KORO2_KIRBYKKKJ.gbc`（1MB、種類 $22、タイトル
  `KORO2 KIRBYKKKJ`）を `run` ハーネス（拡張なし）で 300 フレーム
  動かした：exit 0、落ちずに動く。PPM md5
  `cfc7cea6ad6d38d4d5261906f64fb9e5`。
- ホスト側の attach の流れは `TestAttachCartExtForROM` で確認済み
  （0x22 で扱う拡張がなければ nil を返し、detach する）。
- コア側のプローブ（`probe_cart_attach.c`、65/65）でも、拡張なしで
  0x22 の ROM が ROM のみ（g.mbc == 0）として 3 フレーム動くことを
  確認済み。

## 残っていること（Claude 側の確認）

本物の `cart_mbc7.dll` は手元にないため、拡張 DLL を使った動作確認は
できない。ホスト側の確認は「拡張なしで結果が変わらないこと」と
「DLL の読み込み・版の検査・attach/detach の流れが正しいこと」の
2点で行った。以下は Claude が本物の DLL で確認する（Claude の確認順序
どおり）：

1. **カービィの画面比較** — 本流のコアで同じ 4500 フレームを動かし、
   画面と .sav が etc_ver と完全に一致すること。
2. **etc_ver のステート読み込み** — etc_ver で保存したステートを本流の
   コアで読み込み、そこから先の画面と .sav が一致すること。
   （ホスト側の注意2の guard は、拡張が付いていないときだけ断る。
   cart_mbc7.dll が付いていれば通る。）
3. **207本** — DLL なしで、0.7.17g と結果が同じか。
   （ホスト側の両マニフェストは 143/17/3 で同一を確認済み。207本は
   Claude 側の全テスト。）
4. **版違いの DLL** — 版 2 の DLL と表が短い DLL を置いて、本体が
   断ることを見る。DLL がないときに etc_ver のステートを読むと、
   断るか案内が出ることも確かめる。（ホスト側は版 1 以外を読み込まず、
   ステート guard で断ることをコードとテストで確認済み。Windows での
   実動作は Claude 側。）
5. **通信プレイのカービィ2台** — それぞれ別の傾きで動くか。
   （ホスト側は 2P にも同じ表を付け、tilt はプレイヤーごとに読む。
   実動作は Claude 側。Go の実際の読み込み（DLL の読み込みと DS4）は
   Windows でしか動かないため、Claude の側ではコードを読んで確かめ、
   実機での確認はリコにお願いすることになる。）

## 補足・注意

- **Windows ビルドが壊れていた問題**：この作業の開始時、
  `cart_windows.go` が参照する App / Player2 のフィールド
  （cartExts、cartExt、tilt1/tilt2、tiltTouchFrames など）と
  tiltwin.go が未実装で、`GOOS=windows go test -c` が通らなかった。
  今回の作業で main.go / link.go の統合と tiltwin.go を含めて実装し、
  Windows コンパイルが通るようになった（exit 0）。
- **attach のログ**：`attachCartExtForROM` はログ用の1行も返す。
  付けたときは `cart: <dll> attached for type $XX`、拒否されたときは
  `cart: <dll> not attached for type $XX (<理由>)`。組み込みの種類・
  扱う拡張なし・ヘッダー種別なしのときはログなし（静かに外す）。
- **`emu_cart_input` を呼ぶのは拡張カートを開いている間だけ**
  （`tiltTick` が `app.cartExt` / `p2.cartExt` を確かめる）。
  拡張がないときは呼ばない。
- **DS4 を開くのは拡張カートを開いている間だけ**（`tiltReset` /
  `tiltUpdate` は `tiltActive` を確かめる）。探すのは開いたときと
  リセットのときだけ（毎フレーム探さない）。ただし校正ダイアログの
  読み取り（`tiltCalibAccel`）は、校正中は DS4 を読む（校正のため）。
- **MBC7 のコードは書いていない・触っていない**。ホストに入るのは、
  DLL の読み込みと、汎用の入力（傾き）の受け渡しだけ。
  `/tmp/cart_mbc7_v1/cart_mbc7.c`、`cart_mbc7_test.c`、
  `kirby_compare.c` は読んでいない。
- **zip は作っていない**（指示どおり）。

## Claude の指摘への対応 — Bluetooth DS4 とワイヤレスアダプター（2026-12-05）

Claude のホスト側確認（5つすべて合格）のあと、直す点1つと小さな提案1つに対応した。**ホスト（Go）のみ。gb.c は触っていない（ae4d1dc5 のまま）。**

### Bluetooth DS4：傾きが黙って 0 になる問題
- **問題**：Windows で DS4 をブルートゥースでつなぐと、加速度の入っていない短いレポートが届く。今までのコードは、それを「加速度 0 の DS4」として扱っていた。そのため、傾きが効かないのに XInput への切り替えも起きず、校正画面も「X: 0 Y: 0 Z: 0」のまま「もう少し大きく傾けてください」を繰り返すことになっていた。
- **修正**：
  - `ps4State` に `hasAccel bool` を足した。`parseDS4Report` で加速度のバイト（base+18〜+23）を実際に読んだときだけ true になる（ps4parse.go）。
  - `ps4AccelForPath` は、加速度データがないとき ok=false を返すようにした（ps4.go）。これで、傾きの元として「加速度 0」ではなく「傾きの元なし」になる。
  - `tiltAnyDS4Source` は、加速度データのない DS4 を飛ばすようにした（cart_windows.go）。これで、デバイスを割り当てていない単独プレイでは XInput への切り替えが起きる。
  - 校正画面は、DS4 はつながっているのに加速度データがないとき「USB で接続してください」と出すようにした（tiltwin.go、i18n.go に英訳 "Connect via USB" を追加）。DS4 が見つからないときは従来どおり「DualShock 4 が見つかりません」。
  - 判定に使う `ps4NoAccelDS4()`（ps4.go）を足した。採用済みで新しいレポートがある DS4 があり、どれも加速度データを持っていないときに true を返す。
- **テスト**：`TestPS4AccelParse` に hasAccel の確認を足した（USB・短いレポート・Bluetooth（加速度あり）・短い Bluetooth レポートの4通り）。短い Bluetooth レポートはボタンは読めるが hasAccel=false になることを確認。
- **注意**：デバイスを割り当て済みの DS4（1P/2P に割り当てたもの）で加速度データがない場合、`tiltSourceFor` は従来どおり tilt なし（tiltSourceNone）を返す。XInput への切り替えは、デバイスを割り当てていない単独プレイのフォールバック経路でのみ起きる。割り当て済みの Bluetooth DS4 を使っている人は、校正画面の「USB で接続してください」を見て USB につなぎ替えることになる。

### ワイヤレスアダプター（PID 0x0BA0）
- **問題**：etc_ver は DS4 のワイヤレスアダプター（PID 0x0BA0）も受け付けていたが、ps4.go は 05C4 と 09CC だけだった。アダプターを使っていた人は、0.8.1 で傾きが使えなくなる。
- **修正**：`ps4ProductWA = 0x0BA0` を足し、PID の確認3か所（ps4IsDS4、採用時の確認、デバイス変更時の確認）に含めた（ps4.go）。コメントの PID 表記も 0x05C4/0x09CC/0x0BA0 にそろえた。

### 確認結果（修正後、Muse が再確認済み）
- `go test -count=1 .`：**77本 PASS、0 FAIL**（TestPS4AccelParse の hasAccel 確認を含む）。
- `GOOS=windows go test -c`：exit 0。gofmt clean。go vet は既知の singleinstance.go:56 のみ。
- `src/build.sh`：exit 0（ツールチェーンを tests/restore_toolchain.py で復旧してから実行）。コア自己テスト PASS（fuzz bad=0）。exe 3,102,208バイト（md5 `c2465e0cd9d038ea1e25fddb2523d68d`）、gb.dll 58,368バイト。**gb.c は ae4d1dc5 のまま（コア不変）**。マニフェストはコア（gb.c）のみで決まるため、0.8.1 の記録（143/17/3、GATE PASS）はそのまま有効。

### 残っている提案（次に gb.c を触るとき）
- `_Static_assert(offsetof(GB, mbc) == 141920, ...)` を gb.c に足す（Claude の提案）。構造体の並びが変わったときにビルドが止まる。今は、本体の定数（stateMBCOffset = 141920）を手で測り直す運用。今回は gb.c を変えないため、コアの再検証を避ける目的で見送った。
