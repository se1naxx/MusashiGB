# SameBoy ライセンス表記の追加 — v0.7.13

- 対応日：2026-12-04
- 対象バージョン：v0.7.13（$83 差し戻しと合わせて納品）
- 背景：v0.7.12 は SameBoy から移植した APU コードを、ライセンス表記なしで配布してしまっていた。Expat ライセンスの条件（著作権表示とライセンス文の添付）を満たすため、表記を追加した。
- MusashiGB 自体のライセンスを新たに決める作業ではない（リコの判断が必要なため対象外）。SameBoy の表記追加のみ。

## 追加したもの

| # | ファイル | 内容 |
|---|---|---|
| 1 | `LICENSE-SameBoy.txt`（ツリーのルート、`README.txt` と同じ場所） | 冒頭 2 行の派生元・移植範囲の説明＋ Expat ライセンス全文。zip のトップレベルに入れること（下記「zip への同梱」参照）。md5 `4a0583b77dae86b3c78a017dfb7008d2`、1,585 バイト |
| 2 | `README.txt`（末尾の「■ ライセンス」節、352 行目） | 「APU の一部（CH4 カウンタモデル、矩形波のトリガ遅延＋起動抑制）は SameBoy（Expat ライセンス）から派生しています。詳細は LICENSE-SameBoy.txt を参照してください。」 |
| 3 | `README_EN.txt`（末尾の「LICENSE」節、290〜292 行目） | 英語版の同旨の言及（`See LICENSE-SameBoy.txt for details.`） |
| 4 | `src/core/gb.c`（`ch4PrepareStart` 直前のコメント、1448〜1451 行目） | 「Derived from SameBoy (https://github.com/LIJI32/SameBoy, commit ea667ad, Core/apu.c: prepare_noise_start). Copyright (c) 2015-2026 Lior Halphon, Expat License — see LICENSE-SameBoy.txt.」を追加。コメントのみ。コードの動作は変えていない（下記「動作不変の証明」参照） |

## 移植範囲の確認結果

`grep -i sameboy src/core/gb.c`（全 20 件）＋ `tests/accuracy_ch4_impl.md`＋ `/tmp/SameBoy/Core/apu.c` との突き合わせで特定した。移植元はすべて SameBoy の `Core/apu.c`（Expat ライセンスの対象。iOS／HexFiend ではない）。

### (a) CH4 カウンタモデル（accuracy_ch4 Phase A/B）— 移植の中心

- `ch4PrepareStart()`（gb.c:1463。コメント 1448〜1462 行目）：SameBoy `prepare_noise_start`（apu.c:1293〜1440）のほぼ全文移植。14 ビット・カウンタ＋カウントダウン＋アライメントのモデル。カウンタはリセットしない、countdown のみ再読み込み、LFSR は 0x7FFF（端数ケースで 0x7FAA）。
- 状態フィールド（gb.c:181〜192 行目）：`ch4Counter`、`ch4CountDown`、`ch4Align`、`ch4DmgDelay`、`ch4BgActive`、`ch4CntActive`、`ch4DidStep`、`ch4StartedDacDis`。`reserved[]` からの切り出し。
- 関連箇所：NR52 電源 ON 時の初期化（gb.c:1559）、NR42 DAC OFF 時のカウンタ停止（gb.c:1595）、NR44 ハンドラでの `ch4PrepareStart` 呼び出しと `did_step_counter`（gb.c:1675〜1679）、`apuTick` の CH4 ブロック（gb.c:1726〜。SameBoy `GB_apu_run` 相当）。
- **移植しなかったもの**（記録として明記）：DMG フィードバック・ラッチ、NR43 書き込みグリッチ、`dmg_delayed_start`（SameBoy のバグであることを実証済みのため、文字通りの移植は有害として見送り。`tests/accuracy_ch4_impl.md` §4.2 参照）。

### (b) 矩形波トリガ遅延＋起動抑制（Phase 5）— SameBoy モデル

- NR14/NR19 トリガ時の遅延＋ `chSupp` セット（gb.c:1611〜1626 行目）、最初の duty ステップでの抑制解除（gb.c:1708）、出力段での抑制（gb.c:1771、1849）。SameBoy の `sample_surpressed`（apu.c:464、1039、1927、1963、1968、1989 行目）に相当。状態フィールド `chSupp`（gb.c:179〜180 行目）。

### (c) 移植コードではない言及（表記の対象外）

- gb.c:279 の SGB パケット受信コメント（「like bgb/SameBoy/mGBA」— 挙動の類似の言及のみ。コードの移植ではない）。
- gb.c:1838〜1840 の CGB PCM レジスタ・コメント（SameSuite テストと SameBoy memory.c をニブル順の出典として挙げているのみ。レジスタ自体はハードウェア挙動の実装）。

### iOS／HexFiend 由来のコード

- **なし。** `src/` 全体で `hexfiend` は 0 件、`gb.c` 内で `iOS` は 0 件。移植元は `Core/apu.c` のみのため、iOS ディレクトリの追加条件（デジタルマーケットプレイス配布には Lior Halphon の書面許可が必要）は今回の対象外。

## ライセンス文の照合結果

- 出典：`/tmp/SameBoy/LICENSE`（clone は `https://github.com/LIJI32/SameBoy.git`、HEAD `ea667ad79aa28409f034b1fd6da7304e1844750d`＝コミット `ea667ad`。タスク記載の出典と一致）。
- `LICENSE-SameBoy.txt` 内のライセンス文は、`/tmp/SameBoy/LICENSE` の Expat ブロックおよびタスク記載のライセンス文と **1 文字単位で一致**（Python での比較で確認。1,076 バイト。Copyright 年号 2015-2026、綴り `Lior Halphon` を含む）。
- 冒頭の派生元説明は、上記の移植範囲（a）＋（b）に合わせて記載した。

## zip への同梱

- `src/build.sh` は `dist/MusashiGB/`（exe・gb.dll・bios/README.md）のみを作り、`README.txt`／`README_EN.txt` のコピーは行わない。v0.7.12 の zip（`MusashiGB-v0.7.12/README.txt` がトップレベル）も、README は親のステージング工程でツリーのルートからコピーされている。
- そのため `LICENSE-SameBoy.txt` はツリーのルート（`README.txt` と同じ場所）に置いた。**zip 作成時（親の工程）は、`README.txt`／`README_EN.txt` と同じ手順で `LICENSE-SameBoy.txt` を zip のトップレベル（`MusashiGB-v0.7.13/LICENSE-SameBoy.txt`）に入れること。** `src/build.sh` の実行では dist の確認はできないため、最終確認（`unzip -l`）は親に任せる。
- `dist/MusashiGB/` には置いていない（dist には README.txt もなく、ビルド成果物の置き場所ではないため）。

## 動作不変の証明（gb.c はコメントのみの変更）

- gb.c の変更は `ch4PrepareStart` 直前のコメントへの 3 行追加のみ。技術内容のコメントは変えていない。
- `cc -E -P -DGB_FREESTANDING`（行マーカーなしでプリプロセス）したトークンストリームの md5 は、変更前後で同一（`d543ededdfc9719b70d473b1bd2bff38`）。C のコメントはプリプロセスで除去されるため、コンパイル後のコードはバイト単位で同一。
- gb.c md5：変更前 `04f4b676595e746dd432dc85a9f4824a` → 変更後 `8b5b38527aa022c6c1b919646b58381a`（コメント 3 行分の差のみ）。行数 3153 → 3156。
- README.txt md5：`b467c22baf9ce350e23558beca961594`（v0.7.12 記録値）→ `30b9864e55ad5d5ef0bab1069be47686`。README_EN.txt md5：`008daf871cdc916c1a1e87f666dc0e1d` → `89140f4af3fb9e469426723226d2920d`。

## ⚠️ 行番号のずれ（他の記録への影響）

- 今回のコメント 3 行追加により、**gb.c の 1448 行目より後ろの行番号はすべて +3 ずれた**。他の記録ファイルの gb.c 行番号は、以下の通り読み替えること。
- `tests/sc83_revert.md` の「`src/core/gb.c:1919` の 1 行のみ：`serialTimer`」→ **現在は gb.c:1922**（コード自体は変わっていない。`$83` 差し戻しは適用済みのまま）。
- `tests/accuracy_ch4_impl.md` の「`ch4PrepareStart`（gb.c:1460-1539）」→ **現在は gb.c:1463〜**。
- `tests/baseline_delivery_v0712.md` の gb.c 行番号（`hwPpuPhase()` gb.c:2657、`emu_reset()` gb.c:2780、状態フィールド gb.c:185-192 等）もすべて +3。
- 1448 行目より前の行番号（状態フィールド gb.c:179〜192、SGB コメント gb.c:279、CORE_VERSION 41 行目等）は変わっていない。
