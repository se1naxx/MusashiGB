# MusashiGB

**性格悪く、正確に。**
*Honest to the hardware's quirks.*

プラグイン方式のゲームボーイ / ゲームボーイカラー エミュレータ（Windows 10/11 64bit）。

カートリッジの吸い出し（ROM・セーブ）から、そのまま起動して遊ぶこと、ライブデバッガで動作を調べることまでを1本のソフトで行えます。日本語 / 英語のUIに対応しています。

**最新版：v0.8.8** — [リリースノート](https://github.com/se1naxx/MusashiGB/releases) / [変更履歴](CHANGELOG.txt)

<p align="center"><img src="docs/musashi-icon.jpg" alt="MusashiGB のマスコット、愛犬ムサシ" width="240"></p>

## スクリーンショット

ドラゴンクエストモンスターズ テリーのワンダーランドのタイトル画面です。SGB のフレームとカラーに対応していることが分かります。左の ROM リスト（サイドバー）から ROM を選んで開けます。

| SGB フレームあり・サイドバーあり | SGB フレームあり・サイドバーなし |
|---|---|
| <img src="docs/images/terry_sgb_frame_sidebar.png" width="400"> | <img src="docs/images/terry_sgb_frame.png" width="400"> |
| DMG/CGB モード・サイドバーあり | DMG/CGB モード・サイドバーなし |
| <img src="docs/images/terry_dmg_sidebar.png" width="400"> | <img src="docs/images/terry_dmg.png" width="400"> |

## 名前について

MusashiGB という名前は、作者の愛犬ムサシからとりました。

ムサシの名前がこの先もずっと残るように、という願いをこめています。どうか、このソフトを悪いことに使わないでください。

## 開発について

GBEmu は作者がスクラッチで作りました。MusashiGB は GBEmu を土台に、AI アシスタント（Muse、Claude など）と一緒に開発しています。精度の検証や実機確認は作者が行い、採用する変更は作者が決めています。

### Copyright & AI-Assisted Development Notice

本プロジェクトの設計・仕様策定・デバッグ・動作検証は開発者（se1naxx）が行っていますが、ソースコードの実装には AI によるコード生成（Claude / Muse 等）を活用しています。人間による創作的寄与が認められる範囲については MIT License の下で著作権を保有・許諾し、AI 生成により著作権が発生しない部分についても、MIT License と同様の条件（無保証・自由な利用および改変の許可）で扱うものとします。

## 対応範囲

- ゲームボーイ（白黒）とゲームボーイカラー：倍速モード、VRAM/WRAMバンク、HDMAなど
- スーパーゲームボーイ：カラーパレット・ボーダー表示・マルチプレイ（コア側）。初代 SGB では通信プレイは使えません（リンクポートがないため）。SGB2 なら使えます
- 機種選択：自動 / DMG0 / DMG / MGB / SGB / SGB2 / CGB
- カートリッジ：ROMのみ / MBC1 / MBC1M / MBC2 / MBC3（時計つき）/ MBC30 / MBC5 / TAMA5（時計つき）/ HuC1 / HuC3（時計つき）
- カートリッジ拡張：`plugins` フォルダに `cart_*.dll` を置くと、その種類のカートリッジが動きます（MBC7などは別配布のプラグインが必要です）
- 吸い出し機プラグイン：`dumper_*.dll` でカートリッジのROM・セーブを吸い出せます
- 画面フィルター：内蔵5種＋プラグイン（`filter_*.dll`）

## 更新履歴（最新版 v0.8.8）

- XInput・DualShock 4 のボタン割り当てを変えられるようになりました。これまでは DirectInput の機器だけが変えられました。1P操作設定・2P操作設定のダイアログで、機器を選んでボタンをクリックし、割り当てたいパッドのボタンを押してください。割り当ては `config.ini` の `padmap=` に保存され、再起動後も残ります。割り当てていない機器は今まで通りの固定の割り当てで動きます。左スティックの方向と RT/R2 の早送りは、割り当てに関係なくいつも使えます。
- PPU（画面描画）のタイミングを実機に近づけました。LCD をオンにした直後のタイミング、VBlank の STAT 割り込み、シリアルの分周器、STAT の見え方などを直しています。SGB のブート時間はカートリッジのヘッダの内容で変わることも分かり、ヘッダのセットビット数から求めるモデルを入れました。Mooneye は 89/105 から 97/105 になりました。
- コアの公開関数に、NULL や負の数の引数を弾くチェックを入れました。呼び出し側の誤りでクラッシュしないようにするためです。セーブデータの中身の検証はまだ入っていません。
- SGB システムメニュー（第 1〜2 段）と SGB フレームの見直しは、このバージョンには入れていません。次のバージョンで改めて出します。

詳しい変更履歴は [CHANGELOG.txt](CHANGELOG.txt) を参照してください。

## 精度・互換性テスト

MusashiGB v0.8.8 では、自前のテストマニフェスト163本を使用して検証しています。

以下は、各テストスイートの個別結果と、自前マニフェスト全体の測定結果です。テストごとに判定方法や測定条件は異なります。

| テスト | 結果 |
|---|---:|
| 自前マニフェスト | STD 154 PASS / 6 FAIL / 3 no-verdict、CGB 153 PASS / 7 FAIL / 3 no-verdict |
| Mooneye | 97/105（意図したハードウェア別。STD マニフェスト 96/105、CGB マニフェスト 95/105） |
| Mealybug-tearoom-tests（DMG） | 24/24 |
| Mealybug-tearoom-tests（CGB、別途測定） | CGB-C 11/20、CGB-D 17/20 |
| Blargg CPU tests | 6/6 |
| Blargg DMG sound tests | 13/13 |
| Blargg CGB sound tests | 12/12 |
| dmg_sound | PASS |
| cgb_sound | PASS |
| dmg-acid2 | PASS（参照画像と完全一致） |
| cgb-acid2 | PASS（参照画像と完全一致、カラー補正 OFF） |

### 測定条件

- 自前マニフェストは、ブートROMを使用しない条件で測定しています。
- テストランナーは現行の `gb.c` から再ビルドして実行しています。
- マニフェストはMooneye 105本、Blargg CPU 6本、Blargg DMG音シングル13本、Blargg CGB音シングル12本、dmg_sound 1本、cgb_sound 1本、Mealybug 24本、dmg-acid2 1本の合計163本です。
- 今回の測定では、ベースラインとの比較で退行が0本となり、GATE PASSを確認しています。全163本が合格したという意味ではありません。
- STD マニフェストで 154 PASS / 6 FAIL / 3 no-verdict、CGB マニフェストで 153 PASS / 7 FAIL / 3 no-verdict を確認しています。ただし、CGBマニフェスト内のMealybug 24本はDMG測定の繰り返しであり、CGBモードでの測定ではありません。CGBモードでの Mealybug は別途測定しており、CGB-C 11/20、CGB-D 17/20 です（期待画像のない4本を除く20本中）。
- Mooneye 97/105 は、テストの意図したハードウェア別に数えた結果です。STD マニフェストでは 96/105、CGB マニフェストでは 95/105 です。`vblank_stat_intr-C` は CGB 用カートリッジのため CGB マニフェストの結果（PASS）を使い、`boot_hwio-C`・`unused_hwio-C` は DMG カートリッジを CGB ハードウェアで動かすテストのため STD マニフェストの結果（PASS）を使っています。

### 個別テストの内容

**Mooneye**

現行の測定結果は97/105（意図したハードウェア別）です。ブート関連のテストを含むため、ブートROMを使用しない測定条件での結果です。残る5本は `boot_div-A`、`boot_div-cgb0`、`boot_div-cgbABCDE`、`boot_regs-A`、`intr_2_mode0_timing_sprites`（#38）です。`boot_div-A` と `boot_regs-A` は AGB のモデルが必要なため対象外としており、`boot_div-cgb0` と `boot_div-cgbABCDE` は CGB のモデル分離をしない方針のため対象外です。#38 はモード 3 の長さが1ドット不足する未解決の FAIL で、原因は画素の出力遅れと終了条件の組み合わせだと分かっていますが、小さい修正では直らないため、無理な補正は入れていません。

**Mealybug-tearoom-tests**

DMGの期待画像24枚と、600フレーム実行後の画像をピクセル単位で比較しています。結果は24/24、差分0/23040です。

CGBモードでは、CGB-C の期待画像と比べると 11/20、CGB-D の期待画像と比べると 17/20 です（期待画像のない4本を除く）。残る3本（`tile_sel_change`、`tile_sel_win_change`、`obj_size_change`）は理由の分かる FAIL のままです。実機の CGB-C と CGB-D でも結果が違うため、CGB として1つの数字にはなりません。

**Blargg**

CPUテスト6本、DMG音シングル13本、CGB音シングル12本、およびdmg_sound・cgb_soundの合格を確認しています。

CPUテストには以下を含みます。

- cpu_instrs
- instr_timing
- mem_timing
- mem_timing-2
- halt_bug
- interrupt_time

**dmg-acid2**

600フレーム実行後の画像を参照画像と比較し、差分0/23040を確認しています。

**cgb-acid2**

600フレーム実行後の画像を参照画像と比較し、差分0/23040を確認しています。カラー補正を OFF にして測定しています（参照画像は補正なしのため）。専用のプローブ（`src/test/probe_cgb_acid2.c`）で測定しており、自前マニフェストには入っていません。

### HuC1 専用テスト

HuC1については、合成ROMと専用テストプログラムによる17項目の検証で17/17 checks passedを確認しています。

また、自作プローブによる別途の検証では35/35 PASSを確認しています。

これらは合成ROM・自作プローブによる検証であり、実機カートリッジでの検証結果ではありません。

### 既知の制限・未合格項目

自前マニフェストの FAIL は、STD 6 本、CGB 7 本で、すべて Mooneye です。

STD の6本は以下です。

- boot_div-A
- boot_div-cgb0
- boot_div-cgbABCDE
- boot_regs-A
- intr_2_mode0_timing_sprites（#38、モード 3 の長さが1ドット不足）
- vblank_stat_intr-C（CGB マニフェストでは PASS。CGB 用カートリッジのため）

CGB の7本は以下です。

- boot_div-A
- boot_div-cgb0
- boot_div-cgbABCDE
- boot_hwio-C（STD マニフェストでは PASS。DMG カートリッジを CGB ハードウェアで動かすテストのため）
- boot_regs-A
- intr_2_mode0_timing_sprites（#38）
- unused_hwio-C（STD マニフェストでは PASS。同上）

本READMEに記載する154/163（STD）・153/163（CGB）は、ブートROMを使用しない測定条件での結果です。

## テストの再現方法

### マニフェストランナー

テストランナーは `src/test/run_testrom.c` です。コアの `gb.c` を取り込んでビルドするヘッドレステスト用プログラムです。

ビルド例：

```sh
cd src/test
cc -O2 -o run run_testrom.c
```

実行形式：

```sh
./run manifest <manifest.tsv> <outdir> --romdir <romdir> [--baseline <baseline.tsv>]
```

- `--romdir` は、テストROMを集めたフォルダを指定します。マニフェスト内のROMパスはこのフォルダからの相対パスです。
- `--baseline` を指定すると、ベースライン出力と比較して退行の有無を確認できます。退行が0本なら `GATE: PASS` になります。

マニフェストTSVには、テスト名、ROM、機種、フレーム数、テストスイート、判定方式、期待値を記載しています。

判定方式は主に以下の2種類です。

- `auto`：シリアル出力と期待値を照合
- `image-mealybug` / `image-acid2`：期待画像とピクセル単位で比較

詳しい再現手順（テストROMの入手先とフォルダ構成、STD・CGBそれぞれの実行コマンド）は `tests/README.md` を参照してください。

Mealybugとdmg-acid2の画像判定では、期待画像を `.shade` ファイルに変換して使用します。変換スクリプトは `tests/gen_shademaps.py` です。

**測定時の注意**

1. テストランナーは、測定対象の現行 `gb.c` から毎回ビルドしてください。古いバイナリを使用すると、現在のソースと異なる結果になる可能性があります。
2. テスト ROM が見つからないと「ROM not found」と出て、GATE は FAIL（終了コード 1）になります。
3. 公開されている154/163（STD）・153/163（CGB）の結果は、ブートROMを使用しない条件での測定です。

HuC1専用テストは外部ROMを必要とせず、`src/test/huc1_test.c` と `src/test/probe_huc1.c` を使用します。

## ダウンロード

- 本体： [MusashiGB の Releases](https://github.com/se1naxx/MusashiGB/releases) から最新のzipをダウンロードして展開してください。最新版は v0.8.8 です。
- プラグイン： [etc_Plug-in の Releases](https://github.com/se1naxx/etc_Plug-in/releases) からzipをダウンロードし、`plugins` フォルダをMusashiGBのフォルダに上書きしてください。

ROMは同梱されていません。自分で吸い出したROMを `roms` フォルダに入れて遊んでください。

ブートROMも同梱されていません。使用する場合は、自分で用意したものを `bios` フォルダに置いてください。

詳しい使い方は、zipの中のREADME.txt（日本語）/ README_EN.txt（英語）を見てください。

## プラグイン

公式プラグイン集：[etc_Plug-in](https://github.com/se1naxx/etc_Plug-in)

ジャイロ操作（カートリッジ拡張）・吸い出し機などのプラグインを配布しています。

### プラグインAPI

プラグインAPIは3種類あります。

| API | バージョン | 対応する本体 |
|---|---|---|
| cart（カートリッジ拡張） | v1 | v0.8.1以降 |
| dumper（吸い出し機） | v1 | v0.8.3以降 |
| filter（画面フィルター） | v1 | v0.8.6以降 |

APIの構造体・関数契約は追加のみ（append-only）を原則としています。既存の順序や意味を変更する場合は、APIバージョンを上げる必要があります。

プラグインの作り方は、[etc_Plug-in の PLUGIN_GUIDE.md](https://github.com/se1naxx/etc_Plug-in/blob/main/docs/PLUGIN_GUIDE.md) を参照してください。

## ライセンス

MIT License — KuroiLoliko (MusashiGBProject)

連絡先: otayori@kuroiloliko.com  
ホームページ: <https://kuroiloliko.com/>

APUの一部（CH4カウンタモデル、矩形波のトリガ遅延＋起動抑制）はSameBoy（Expatライセンス）から派生しています。詳細は `LICENSE-SameBoy.txt` を参照してください。

## 寄付について

🐾 MusashiGB を気に入ってくれたら

MusashiGB は、非営利で作っているゲームボーイのエミュレータです。開発者への寄付は受け付けていません。

もし「何かお返ししたいな」と思ってくれたら、代わりに、病気と闘う子どもたちを応援してもらえるとうれしいです。

• 🎗️ St. Jude Children's Research Hospital（セントジュード小児研究病院）
https://www.stjude.org/give.html

寄付をするかどうか、いくらにするかは自由です。寄付しなくても、MusashiGB はすべての機能を使えます。
寄付はセントジュードの公式ページで直接行われます。MusashiGB の開発者がお金を受け取ることはありません。また、MusashiGB はセントジュードとは関係のない、個人のプロジェクトです。

🐾 If you enjoy MusashiGB

MusashiGB is a non-profit Game Boy emulator. We don't accept donations.

If you'd like to give something back, please consider supporting children fighting illness instead:

• 🎗️ St. Jude Children's Research Hospital — https://www.stjude.org/give.html

Donating is completely optional, and every feature of MusashiGB is free. Donations go directly to St. Jude through their official page; the MusashiGB developers never receive any money. MusashiGB is an independent project and is not affiliated with St. Jude.
