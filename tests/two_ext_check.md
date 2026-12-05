# 2プラグイン同時動作の確認（リコ提案、2026-12-05）

## 提案

リコより：「プラグインが2つ以上あってもきちんと両方動作するかの確認したい」

## すでにあったもの

- `TestCartExtFor`（cart_test.go）：2つの偽拡張（a は $22、b は $22＋$23）で、
  レジストリが種類ごとに正しい DLL を選ぶことを確認済み（先に一致したものを返す）。
- Claude のリンクプレイ確認（2026-12-05）：同じ cart_mbc7.dll を2コアに付け、
  傾きを変えて 3000F 回し、画面と .sav が単体と一致することを確認済み。
  （ただし、これは「同じ DLL の2インスタンス」であって「種類の違う2つの DLL」ではない）

## 今回やったこと（VM 側、2026-12-05）

### 1. ホストの切り替えテストを追加（Go）

- `TestAttachCartExtForROMSwitchExt`（cart_test.go に追加）。
- 2つの偽拡張：extA（api 0x1000、$22＝MBC7）、extB（api 0x2000、$EE＝テンプレート）。
- 同じコアで $22 → $EE → $22 → 内蔵 $01 → $EE と開き、
  毎回正しいテーブルが付き（attach 引数 0x1000／0x2000）、
  内蔵タイプでは外れる（attach 0）ことを確認。
- 結果：PASS。`go test` は **78本**（77本＋新規1本）すべて PASS。

### 2. テンプレート DLL をビルド

- `sdk/cart_template/` の build.sh を実行（clang＋lld）。
- `cart_template.dll`：3,072バイト、md5 `fd1475b573a28f5c98847c76acc99442`。
- テンプレート自身のテスト：**20/20 PASS**。
- 3つの関数を出すことを確認：cart_api_version／cart_handles／cart_api。
- 場所：`sdk/cart_template/cart_template.dll`（ビルド物。配布 zip には含めない）。

### 3. $EE のテスト ROM について（訂正あり）

- **Claude のファイル（Windows 確認に使ったもの）**：`cart_ext_test.gb`。
  multi_ext_check.zip の中の `roms/cart_ext_test.gb`（md5 `e0884834…`）。
  ヘッダタイトルは `"CARTEXT TEST"`（$0134〜）。Claude が作った。
- **Muse のファイル（別物、未使用）**：`tests/cart_ee_test.gb`（32,768バイト、md5 `71cad098…`）。
  musashigb_check.gb の $0147 を $EE に変えたもの。Windows の確認には使っていない。
  Claude のファイルと混ざらないよう、**ゴミ箱に移した**（trash_id `20261205-084031-4bf9fb5fe29c45c1acd0ee6099e75ca0`、2027-01-04 まで復元可能）。
- 2つのファイルは別物。中身が同じとは限らない。比べるときは md5 かタイトル（$0134〜）で区別する。
- 通信プレイの確認も、Claude のファイル（cart_ext_test.gb）でおこなう。

## Windows での確認（リコ／Claude、2026-12-05）

1. plugins フォルダに cart_mbc7.dll と cart_template.dll の両方を置く。
2. カービィ（KORO2 KIRBYKKKJ.gbc、$22）を開く → ログに
   `cart: cart_mbc7.dll attached for type $22`。傾けると転がること。
3. cart_ee_test.gb（$EE）を開く → ログに
   `cart: cart_template.dll attached for type $EE`。「GBEMU CHECK ROM」と表示されること。
4. カービィに戻る → cart_mbc7.dll が再び付くこと（ログで確認）。
5. 両方とも動くこと、切り替えで落ちないこと。

### 結果（2026-12-05、Claude より）— ここまで合格

- **起動：** `cart extension:` の行が2つ出ている（cart_mbc7.dll と cart_template.dll、4〜5行目）。両方の DLL が読み込まれた。
- **テスト ROM：** cart_template が付いている（12行目、種類 $EE）。画面の「OK」とも合っている。
- **そのあとのカービィ：** cart_mbc7 に**付け替わっている**（16行目）。DS4 の入力も届いている（17行目）。テスト ROM のすぐあとに開いているので、「前のカートの状態が残らないか」の確認にもなっている。
- **Tobu Girl：** `attached` の行が出ていない（18行目のあと）。組み込みの種類なので拡張は外れていて、これで正しい。
- prev のログは 17:12 の回で、DLL を戻してステートを読み込んだときのもの。`load state slot 1: ok=true` と正常終了が残っていて、さっきの動画のとおり。

### 残り：通信プレイ — 完了（2026-12-05、リコのスクショ）

- 1P でカービィを開いたまま「通信プレイ（2P）を開始...」で cart_ext_test.gb（Claude のファイル）を選んだ。
- スクショの結果：1P はカービィが動いている（「せってい」画面、タイトルバーに「通信中：キーボード-1P F2で切断」）、**2P の画面に「OK」が出ている**。
- **拡張2つの確認はすべて完了。** 1P（cart_mbc7.dll）と 2P（cart_template.dll）の
  2つの違う拡張が同時に付いて、両方とも動いた。

## 注意

- テンプレート DLL は「雛形」であって、実在のカートリッジではない。
  $EE の ROM は、テンプレートの動きを確かめるためのテスト用 ROM。
- cart_template.dll は sdk/ にビルド物として置いてある。次の版の zip に
  入れるかどうかは未決定（sdk/ に入れるのはガイドと雛形のソースのみ）。
