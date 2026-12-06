# テストマニフェストの可搬化（2026-12-06）

## 目的

マニフェスト TSV に絶対パス（`/home/hatch/...`、`/tmp/...`）が入っていたため、
そのままでは第三者に公開できなかった。TSV から絶対パスを排除し、
ROM フォルダをランナー側で指定する方式にした。

## 設計判断

### 相対パスの基準

- **ROM 欄**：`--romdir` に対する相対パス。`--romdir` を省略したときは
  マニフェストのあるフォルダ（`tests/`）が基準になる。
- **期待値（`.shade`）欄**：マニフェストのあるフォルダに対する相対パス
  （`shademaps/*.shade`）。`.shade` はリポジトリに同梱するため、
  利用者の手元では何もしなくてよい。
- 絶対パスはそのまま使える（従来の絶対パス入り TSV も動き続ける）。
- 基準はマニフェストと `--romdir` の場所であり、**実行ディレクトリ
  （カレントディレクトリ）には左右されない**。絶対パスで指定すれば、
  どこから実行しても同じ結果になる。

### 既定動作（`--romdir` 省略時）

マニフェストのあるフォルダを ROM フォルダとみなす。つまり
`tests/mooneye/`、`tests/mealybug/` のように、マニフェストの隣に
ROM フォルダを置けば、オプションなしで実行できる。
従来の絶対パス入り TSV は、絶対パスがそのまま通るため壊れない。

### ROM フォルダ構成（`--romdir` の下）

| フォルダ | 中身 | 入手先 |
|---|---|---|
| `mooneye/` | 105 本 | Mooneye をビルドしたもの |
| `mealybug/` | 24 本 | Mealybug-tearoom-tests `build/ppu/` |
| `blargg-sound/` | 13 本 | DMG 音シングル（`dmg_sound/rom_singles/` と同じ内容） |
| `blargg/` | 8 本 | `gb-test-roms-master` の CPU・音テスト本体 |
| `blargg/cgb_sound/` | 12 本 | `cgb_sound/rom_singles/` |
| `dmg-acid2.gb` | 1 本 | dmg-acid2 v1.0 リリース |

`mem_timing-2/mem_timing.gb` は `mem_timing.gb` と名前が重なるため、
`blargg/mem_timing-2.gb` に変えて置く（中身は同じファイル）。
DMG 音シングルと CGB 音シングルは同名ファイル（`01-registers.gb` など）
を含むため、フォルダを分けてある（`blargg-sound/` と `blargg/cgb_sound/`）。

### ランナーの変更（`src/test/run_testrom.c`）

- `--romdir <dir>` を追加（マニフェストモードのみ。単発モードは従来どおり）。
- `dir_of()`：マニフェストのパスからフォルダ部分を取る。
- `resolve_path()`：絶対パスはそのまま、相対パスは基準と連結する。
- 「ROM not found」の詳細表示は、解決後のパスを出すようにした
  （どこを探したか分かるようにするため）。
- ヘッダコメントと usage に `--romdir` とパスの基準を明記した。

### `gen_shademaps.py` の変更

入力パスがハードコードされていたため、`--mealybug-expected` と
`--acid2-ref` の引数を追加した。既定値は従来のパスと同じなので、
ローカルの従来の使い方は壊れない。

## 検証結果（2026-12-06、gb.c は 0.8.6 のまま、md5 `48d4e1c7…`）

`run` を現行ソースから再ビルドして使用（`src/test/run`、2026-12-06 04:53）。
ROM はコピーで集めた（元の場所は変えていない）。出力先は毎回新しいフォルダ。

### (a) 143/17/3 の再現（`--baseline` なし）

| マニフェスト | 結果 | 終了コード | ROM not found |
|---|---|---|---:|
| STD | total=163 pass=143 fail=17 no-verdict=3 | 0 | 0 件 |
| CGB | total=163 pass=143 fail=17 no-verdict=3 | 0 | 0 件 |

出力の 163 行は参照出力（`tests/accuracy_v086_std.txt` / `_cgb.txt`）と
バイト単位で同一（末尾の GATE 行を除く。`--baseline` なしのため GATE 行は出ない）。

### (b) GATE PASS の再現（`--baseline` に参照出力を指定）

| マニフェスト | 結果 | 終了コード |
|---|---|---:|
| STD | total=163 pass=143 fail=17 no-verdict=3 regressions=0 improved=0、GATE: PASS | 0 |
| CGB | total=163 pass=143 fail=17 no-verdict=3 regressions=0 improved=0、GATE: PASS | 0 |

### 厳しい確認 5 項目

1. **ROM フォルダを変更しても TSV を編集せずに済むこと**：PASS。
   別の ROM フォルダ（`/tmp/verify_roms2`、中身は `/tmp/verify_roms` と同一）
   で STD マニフェストを実行し、出力がバイト単位で同一だった。
2. **存在しない ROM は GATE FAIL（終了コード 1）になること**：PASS。
   空の ROM フォルダと、1 本だけ欠けた ROM フォルダの両方で、
   `GATE: FAIL (1 ROM(s) not found)`、終了コード 1 を確認（`--romdir` 指定あり）。
3. **相対パスの基準が明確で、実行ディレクトリに左右されないこと**：PASS。
   `/tmp` から絶対パスで実行した STD マニフェストの出力が、
   `src/test` から実行したものとバイト単位で同一だった。
   既定動作（`--romdir` 省略時はマニフェストのあるフォルダ）も
   小さな TSV で確認済み（ROM が見つかり PASS、終了コード 0）。
4. **`.shade` の生成結果が期待値と一致すること**：PASS。
   `gen_shademaps.py` を動かして 25 個を再生成し、既存の 25 個と
   バイト単位で一致した（`diff -r` で差分なし）。
5. **古いランナーや古い測定結果を誤って使わないこと**：PASS。
   `run` は変更後のソースから再ビルドしたものを使用（タイムスタンプで確認）。
   出力先は検証ごとに新しいフォルダにした。参照出力は
   `tests/accuracy_v086_std.txt` / `_cgb.txt`（0.8.6 検証時のもの）を使用。

## リポジトリ登録の対象リスト（`git add -f` が要るもの）

`.gitignore:76` の `tests/*` で無視されているため、登録には `git add -f` が要る。
**コミットとプッシュはこの作業では行わない。**

| ファイル | 内容 |
|---|---|
| `tests/manifest_v0.5.0.tsv` | STD マニフェスト（相対パス化済み、163 行） |
| `tests/manifest_v0.5.0_cgb.tsv` | CGB マニフェスト（相対パス化済み、163 行） |
| `tests/gen_shademaps.py` | `.shade` 生成スクリプト（引数追加済み） |
| `tests/shademaps/*.shade` | 期待画像 25 個（Mealybug 24 + dmg-acid2 1） |
| `tests/README.md` | 第三者向け再現手順（新規） |
| `tests/tsv_portable.md` | この記録 |

すでに追跡済みの変更：`src/test/run_testrom.c`（`--romdir` 追加、
48 行追加・8 行削除。GATE 修正 47b1356 の上に積む形）。

登録しないもの：ROM ファイル（`.gb`）はリポジトリに入れない
（すでに追跡済みの `tests/cart_ext_test.gb` を除く）。
ブート ROM（`dmg_boot.bin` / `cgb_boot.bin`）は触っていない。

## 備考

- 以前 `tests/README.md` にあった TESTRIS NIRVANA REV 2 のメモは、
  `tests/testris_nirvana_rev2_readme.md` にそのまま移した
  （中身は変えていない。追跡対象外のローカルファイル）。
- 旧 TSV（絶対パス入り）のバックアップは `/tmp/manifest_std_abs_backup.tsv` /
  `/tmp/manifest_cgb_abs_backup.tsv` にある（`/tmp` は揮発性のため消える
  可能性がある）。ただし変換はこの記録の対応表で完全に可逆であり、
  新しい TSV から旧 TSV を復元できる（`blargg/mem_timing-2.gb` は
  `mem_timing-2/mem_timing.gb` に戻す）。
- 検証用の ROM フォルダ（`/tmp/verify_roms`、`/tmp/verify_roms2`）と
  出力（`/tmp/verify_out/`）は一時的なもので、リポジトリには含めない。
