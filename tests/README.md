# MusashiGB テスト — 再現手順

このディレクトリのテストは、第三者が自分の手元で実行できることを目的としています。
ROM ファイルそのものはリポジトリに含めません。下記の入手先から集めてください。

## 必要なもの

- Linux（または WSL）の C コンパイラ（`cc`）
- Python 3 + Pillow（`.shade` の生成にのみ使用）
- テスト ROM（下記の 4 か所から集める）

## テスト ROM の入手先とフォルダ構成

次の 4 か所から ROM を集め、ひとつの ROM フォルダ（ここでは `roms/` と呼ぶ）
の下に置きます。ファイル名は変えません。ただし `mem_timing-2` の
`mem_timing.gb` だけは、`mem_timing.gb` と名前が重なるため
`mem_timing-2.gb` に変えて置きます。

| 入手先 | 置き場所 |
|---|---|
| Mooneye（<https://github.com/Gekkio/mooneye-test-suite>）をビルドしたもの。ビルド済み ROM は <https://gekkio.fi/files/mooneye-test-suite/> からも取れる | `roms/mooneye/*.gb`（105 本） |
| Mealybug-tearoom-tests（<https://github.com/mattcurrie/mealybug-tearoom-tests>）をビルドしたもの（`build/ppu/*.gb`） | `roms/mealybug/*.gb`（24 本） |
| Blargg テスト集（<http://blargg.8bitalley.com/parodius/gb-tests/>）。`gb-test-roms-master.zip` 相当のもの | `roms/blargg/*.gb` と `roms/blargg/cgb_sound/*.gb`（下記） |
| dmg-acid2（<https://github.com/mattcurrie/dmg-acid2>、v1.0 リリースの `dmg-acid2.gb`） | `roms/dmg-acid2.gb`（1 本） |

Blargg の内訳（`gb-test-roms-master.zip` を展開したものからコピーする）：

| コピー元 | コピー先 |
|---|---|
| `cpu_instrs/cpu_instrs.gb` | `roms/blargg/cpu_instrs.gb` |
| `instr_timing/instr_timing.gb` | `roms/blargg/instr_timing.gb` |
| `mem_timing/mem_timing.gb` | `roms/blargg/mem_timing.gb` |
| `mem_timing-2/mem_timing.gb` | `roms/blargg/mem_timing-2.gb`（名前を変える） |
| `halt_bug.gb` | `roms/blargg/halt_bug.gb` |
| `interrupt_time/interrupt_time.gb` | `roms/blargg/interrupt_time.gb` |
| `dmg_sound/dmg_sound.gb` | `roms/blargg/dmg_sound.gb` |
| `cgb_sound/cgb_sound.gb` | `roms/blargg/cgb_sound.gb` |
| `cgb_sound/rom_singles/*.gb`（12 本） | `roms/blargg/cgb_sound/*.gb` |

DMG 音シングル 13 本は、Blargg テスト集の `dmg_sound/rom_singles/` と
同じ内容です。`roms/blargg-sound/*.gb`（13 本）に置きます。

## 期待画像（.shade）の生成

Mealybug 24 本と dmg-acid2 1 本は、期待画像と実行後の画面を
ピクセル単位で比較します。期待画像は `.shade` ファイルに変換して
`tests/shademaps/` に置きます。リポジトリには生成済みの 25 個が入っています。
再生成するときは次のようにします。

```sh
python3 tests/gen_shademaps.py \
  --mealybug-expected <mealybug-tearoom-tests>/expected/DMG-blob \
  --acid2-ref <dmg-acid2>/img/reference-dmg.png
```

再生成した 25 個が、リポジトリのものとバイト単位で一致することを確かめてください。

## ビルドと実行

```sh
cd src/test
cc -O2 -o run run_testrom.c
```

STD マニフェスト（DMG 寄りの条件）と CGB マニフェストを実行します。
`--romdir` には上で作った ROM フォルダを指定します。

```sh
./run manifest ../../tests/manifest_v0.5.0.tsv out_std --romdir /path/to/roms
./run manifest ../../tests/manifest_v0.5.0_cgb.tsv out_cgb --romdir /path/to/roms
```

### パスの基準

- マニフェストの ROM 欄は、**`--romdir` に対する相対パス**です。
  `--romdir` を省略すると、マニフェストのあるフォルダ（`tests/`）が基準になります。
- マニフェストの期待値（`.shade`）欄は、**マニフェストのあるフォルダに対する
  相対パス**です（`shademaps/*.shade`）。
- 絶対パスはそのまま使えます。
- `--romdir` 自体に相対パスを指定した場合は、その相対パスは**実行ディレクトリ
  （カレントディレクトリ）を基準**に解決されます。絶対パスで指定するのが確実です。
- マニフェストと `--romdir` を絶対パスで指定すれば、どこから実行しても
  同じ結果になります。

## 期待結果（v0.8.6）

```
--- total=163 pass=143 fail=17 no-verdict=3
```

- Mooneye：85/105
- Mealybug-tearoom-tests（DMG）：24/24
- Blargg CPU：6/6、DMG 音シングル：13/13、CGB 音シングル：12/12
- dmg-acid2：PASS（差分 0/23040）

17 FAIL の内訳はブート関連 11 本と非ブート関連 6 本です。
詳しくは README.md の「精度・互換性テスト」を見てください。

## ベースライン比較（GATE）

`--baseline` に既知の出力ファイルを指定すると、退行の有無を確認できます。

```sh
./run manifest ../../tests/manifest_v0.5.0.tsv out_std \
  --romdir /path/to/roms --baseline ../../tests/accuracy_v086_std.txt
./run manifest ../../tests/manifest_v0.5.0_cgb.tsv out_cgb \
  --romdir /path/to/roms --baseline ../../tests/accuracy_v086_cgb.txt
```

退行が 0 本なら `GATE: PASS` になります。`GATE: PASS` は
「全 163 本が合格した」という意味ではなく、「ベースラインとの比較で
退行が 0 本だった」という意味です。

## 注意

- テスト ROM が見つからないと、その行は「ROM not found」となり、
  GATE は FAIL（終了コード 1）になります。実行前に「ROM not found」が
  0 件であることを確認してください。
- 測定条件はブート ROM を使わないものです。ブート ROM は同梱されておらず、
  研究用のものです。
- HuC1 の専用テストは `src/test/huc1_test.c` と `src/test/probe_huc1.c` を
  使います（外部 ROM は不要です）。
