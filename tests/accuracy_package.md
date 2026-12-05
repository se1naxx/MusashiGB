# MusashiGB 精度パッケージ（accuracy package）— 調査・実装・測定記録

- 日付：2026-12-04
- 対象：v0.7.11（gb.c md5 `71f373c95daf00d55c38966543630cc5`）→ v0.7.12
- 方針：M サイクル構造を保ったままの targeted fix。フル 1T コア書き換えはしない（リコが検討のうえ見送った方針）。
- 結果：両マニフェスト **142/18/3 → 143/17/3、GATE PASS、退行 0**（改善は boot_hwio-dmg0 の 1 本のみ）。SameSuite channel_4_* は 4/13 → 11/13。

## 0. ベースライン

- v0.7.11 再測定（現行 gb.c から `run` を再ビルドして測定）：両マニフェスト 142/18/3 GATE PASS、退行 0（`tests/baseline_v0712_raw_std.txt`／`baseline_v0712_raw_cgb.txt`。v0.7.11 の出力と verdict 163 本すべて同一）。
- 測定中のトラブル：/tmp が消えて Blargg 20 本＋dmg-acid2.gb が欠け、PPU 測定の初回は 122/17/24 になった。`~/workspace/user/files/gb-test-roms-master.zip` から再展開し、dmg-acid2.gb を KGameBoy から再取得（md5 `8cd4f8106eea54fee4fdd7fe3edcfb5d`）して再測定した。欠けた 21 本はテスト環境の問題で、エミュレータの退行ではない（退行 0・改善 1 は欠けた状態でも確定していた）。
- ツールチェーンも /tmp 消滅で失われ、`tests/restore_toolchain.py` で clang-18＋lld-18 を復旧（8 個の .deb、SHA256 照合付き）。v0.7.12 納品時に 2 回目の /tmp 消滅が発生した。

## 1. (2) 機種別 PPU 初期フェーズ — 実装済み、+1 本

調査書：`tests/accuracy_ppu_phase_research.md`（37,558 バイト）。

### 調査結果

- 現行 `emu_reset()` の PPU 初期値は全機種共通で LY=0／dot=0／mode=2（gb.c:2537）。プローブで HW_AUTO〜HW_CGB の全 7 値について確認済み。
- boot_hwio-dmg0 の $FF41 ブロッカーの機構：$FF41 読み取りはリセットからちょうど 4548T 後（LY=9／dot=444／mode=0、STAT=$80）。dmg0 は STAT=$83（mode 3）を期待するため FAIL、dmgABC は $80 を期待するため PASS。
- 機種別フェーズ表：
  - HW_DMG0 → LY=145／dot=94／mode=1（**決定**。Pan Docs LY=$91＋Stage 5 の実ブート実行ハンドオフ測定 (145/94/1)＋合格ウィンドウ（LY=145 が唯一解、dot ∈ [92,264)）の三重の裏付け）
  - HW_DMG／HW_MGB → LY=153／dot=398／mode=1（**暫定**。Stage 5 の実ブート実行ハンドオフ測定が根拠。Pan Docs は LY=$00／STAT=$85 で 58T の食い違いあり。153 ライン目の LY 早期リセットの quirk で説明できる。どちらも boot_hwio-dmgABCmgb は PASS）
  - HW_SGB／SGB2／CGB → **不明**（Pan Docs は ??。SGBはヘッダ依存のパケット転送時間、CGBはヘッダ＋パレット選択による 30 フレーム単位の遅延のため単一値なし。boot_hwio-S/C は STAT/LY をマスクしておりテストも制約しない）
  - HW_AUTO → (0,0,2) のまま（後方互換。デフォルト動作は完全に不変）
- boot_anim=1 の 6T ズレはこの項目では直らない（リセット位相は boot_anim=0 経路だけのもの）。vblank_stat_intr-C も直らない（CGB の位相が決められないため）。

### 実装（親が実施。オプション A：DMG0＋DMG/MGB の両方を適用）

- `hwPpuPhase()` ヘルパーを追加（gb.c:2657、`hwDivc0()` と同じ流儀の static 関数、`g` の外）。`sizeof(GB)` への影響なし（新フィールドなし）。
- `emu_reset()` のブートシーケンスブロックの後に `if (g.bootMode == 0)` ガード付きで適用（gb.c:2780。ブート実行経路は現行と同一）。`g.lycCoinc` は `(g.ly == g.lyc) ? 4 : 0` にし直し。`updateStat()` は呼ばない（`g.statLine` が 1→0 になるため）。
- 変更は gb.c のみ。gb.c md5 `71f373c9…` → `b36ed96aa23c69d92c6c1e0b90f4f24e`。

### 測定結果

- 両マニフェスト **143/17/3、GATE PASS、退行 0、改善 1**（boot_hwio-dmg0 のみ）。`tests/ppu_phase_raw_std.txt`／`ppu_phase_raw_cgb.txt`。
- Tobu Girl（既定 HW_AUTO）：4/4 一致（600F `2df4b015…`、3600F `8b62d5d8…`、tobudx 600F `5ef765f8…`、3600F `53bfe8f1…`）。
- HW_DMG0／HW_DMG 明示選択時の tobu.gb（参考記録。HW_AUTO ではないため納品条件外）：
  - HW_DMG0：600F 一致（`2df4b015…`）、3600F は異なる（`b84fb8742f7790ce0ff67e0db4379c1d`）。最初のフレームが VBlank 途中（LY=145）から始まるため、ゲームのフレーム位相が約 0.88 フレームずれてスクロール位置がわずかに違う。PPM の内容を確認：同じ 4 色、色ごとのピクセル数もほぼ同一（第 3 色が 2725 対 2720 の 5 ピクセル差）。有効なゲーム画面で、描画の欠陥ではない。実機の DMG0 でも同じことが起きる想定通りの挙動。
  - HW_DMG：600F・3600F とも一致（`2df4b015…`／`8b62d5d8…`）。
- リスク（記録通り）：dmg0 の dot 窓の下端がタイト（94 は下端 92 から 2 ドットしか余裕がない）。将来 `rd()` の T-phase 等が 2 ドット以上変わると再 FAIL する。

## 2. (1) CH4 トリガ遅延 — 実装済み（フェーズ A＋B）、SameSuite 4/13 → 11/13

調査書：`tests/accuracy_ch4_research.md`（611 行）。実装記録：`tests/accuracy_ch4_impl.md`。

### 調査結果

- **遅延の形**：矩形波のような固定遅延は存在しない。SameBoy モデル（コミット `ea667ad` を精読）では、CH4 は 14 ビットのフリーランニング・カウンタを持ち、LFSR はそのカウンタのビット立ち上がりでクロックされる。トリガがするのはカウントダウンのリロード（`divisor*4+6` apu_cycle）と LFSR リセットだけ。観測される「トリガ→初回 HIGH」は (1) 初回カウントダウン、(2) カウンタ位相（アライメント）、(3) フィードバックの 7／15 クロックの伝播、の合成。DMG 限定の `dmg_delayed_start`（トリガ全体を 6 apu_cycle = 3 M 延期）もある。Pan Docs には定量的記述がなく、定量根拠は SameBoy＋SameSuite のみ。
- **現行実装**：NR44 トリガ（gb.c:1541-1551）は遅延・抑制なし。`apuTick` の CH4 ブロック（gb.c:1595-1602）は周期タイマの単純モデル。幅モード・周期式・エクストラレングスクロックは正しい（Phase 4 で確定済み）。
- **プローブ実測**：現行の初回 HIGH はちょうど 7×period／15×period。SameSuite `channel_4_delay` の期待値との概算では、周期が長いほど遅れが広がり、`$28` 行で約 2 M 遅い疑い（±1〜2 M の不確かさあり）。

### 実装（フェーズ A＋B。PPU フェーズ変更には触れていない）

- 周期タイマを SameBoy の「14 ビット・カウンタ＋カウントダウン＋アライメント」モデルへ置き換え。
- 新状態 8 int を `reserved[]` から切り出し（gb.c:185-192。`ch4Counter`、`ch4CountDown`、`ch4Align`、`ch4DmgDelay`、`ch4BgActive`、`ch4CntActive`、`ch4DidStep`、`ch4StartedDacDis`）。配置は `chSupp` の直後（最初 `reserved[]` の直前に置いたところアライメント詰め物 3 バイトで sizeof(GB) が 274816 になったため移動して復旧）。**`sizeof(GB)` = 274808 を維持**。
- 変更箇所：`apuWrite` の NR43/NR44、`apuTick` の CH4 ブロック、NR42 の DAC OFF 処理、NR52 電源 ON 初期化。ヘルパー `ch4StepLfsr()`、`ch4PrepareStart()` を追加。CGB は CGB-E として扱う。
- フェーズ A：初回カウントダウンのみ（`ch4CountDown = (divisor==0) ? 6 : divisor*4+6`）。フェーズ A 時点の gb.c md5 `292576a5af3606be266b42d5af6718ed`。
- フェーズ B：`prepare_noise_start` のほぼ全文移植（`alignment & 3` 分岐、カウンタ事前 +1、`divisor==0 → 8`、`lfsr=0x0055` エッジケース等）。最終 gb.c md5 `8d7553e01eb859225eeb157fdf252204`（3153 行）。
- APU の出力段（pop_reduction、HPF、サンプルアキュムレータ）は無改変。PPU フェーズ変更は無改変。

### 測定結果

- **SameSuite channel_4_*：4/13 → 8/13（フェーズ A）→ 11/13（フェーズ B）**。
  - ベースライン 4/13 PASS：`lfsr`、`lfsr15`、`lfsr_15_7`、`volume_div`。
  - フェーズ A で新規 PASS：`delay`、`lfsr_7_15`、`lfsr_restart`、`restart_fast`。
  - フェーズ B で新規 PASS：`align`、`equivalent_frequencies`、`frequency_alignment`。
  - 残る FAIL 2 本はいずれも対象外（下記）。
- **両マニフェスト：フェーズ A・B とも 143/17/3、GATE PASS、退行 0**（`tests/ppu_phase_raw_*.txt` 基準）。`dmg_sound`／`cgb_sound` PASS、シングル 01〜12 全 PASS。
- **Tobu Girl md5：4/4 一致**（フェーズ A・B とも。最終バイナリで再測定済み）。
- **コア自己テスト：PASS**（state size 274808、roundtrip OK、fuzz bad=0）。
- ホームブリューのスポットチェック（最終バイナリ、600F）：Dangan GB、Minitris GB、Demotronic はクラッシュ・フリーズなし。
- 測定上の注意：フェーズ A の STD マニフェスト実行中に誤って `run` をフェーズ B 版に再ビルドした。STD プロセスは再ビルド前に起動済みのため結果は有効。CGB はフェーズ A の gb.c を md5 一致で再現して別バイナリ（`/tmp/run_phaseA`）で再測定し、143/17/3 を確認した。

### フェーズ C（DMG 遅延開始）— 実装しない（SameBoy のバグを実証）

- SameBoy コア単体をビルドして APU を直接駆動するプローブで実証：SameBoy の `dmg_delayed_start` はトリガ時の `(alignment & 3)` が 1 または 3 のとき**無限再延期になり、トリガが永久に発火しない**（delay が 6→1 まで減った直後に 6 に戻るのを 30 apu_cycle 観測）。`(align&3)==2` のときだけ 6 apu_cycle 後に発火する。実機で CH4 トリガが位相によって永久に鳴らないことはあり得ないため、これは SameBoy のバグである。
- 設計書の「SameBoy に従う」という前提は成立しないため、文字通りの移植は有害（DMG の CH4 が半分鳴らなくなる）として見送った。`ch4DmgDelay` フィールドは 0 のまま確保だけしてある。正しい実機挙動（固定 6 apu_cycle 遅延して無条件発火、等）は推測の域を出ないため、DMG 検証手段が得られるまで保留。
- **注意：文字通りの SameBoy 移植は有害である。`(align&3)` が奇数の DMG トリガが永久に鳴らなくなるため、絶対にそのまま移植してはいけない。**

### 残る SameSuite FAIL 2 本（対象外）

- `channel_4_freq_change`：SameBoy 自身も FAIL。NR43 書込グリッチの領域。
- `channel_4_extra_length_clocking-cgb0B`：CGB-0B 限定の旧リビジョン挙動を問うテストで、CGB-E ターゲットでは FAIL が正しい（SameBoy のノイズ・チャンネルにも CGB-B 例外はない）。レングス機構の問題で CH4 遅延とは別件。

## 3. (3) 実機ブート限定 divc +6 — 実装しない

調査書：`tests/accuracy_divc6_research.md`（33,419 バイト、455 行）。

### 調査結果

- **+6 の定義**：`g.divc` に 6 を加えるオフセット。divc は 4.194304 MHz クロックを数えるカウンタ（`tickCorePre/Post` で M サイクルあたり +2 ずつ）なので、1 カウント = 1 T-cycle。+6 = 6 T-cycle = 1.5 M-cycle で、M サイクル粒度のコアでは命令を足すことでは表現できないサブ M サイクル位相シフトである。実ブートのハンドオフ値（DMG0 0x1828／DMG 0xABC4）は boot_div の要求ウィンドウ（[0x182E, 0x1831]／[0xABCA, 0xABCD]）の下限より正確に 6 T 低く、+6 はその 6T ズレの数値的な補正そのもの（別物ではない）。ただし根本原因は不明（LCD_ON_DOT 仮説は Stage 5 で反証済み）。
- **Phase 7 との関係**：boot_anim=0 経路では **+6 は Phase 7 ですでに吸収され、さらに上回られている**。Phase 7 の初期値はハンドオフ値+8（0x1830／0xABCC）でウィンドウ中央にあり、+6 だけだとウィンドウ下限（余裕 0 T）にしか届かない。代替としては成立するが劣り、補完としては成立しない。プローブで確認：0x182E／0xABCA は PASS だが、Phase 7 値に +6 を重ねた 0x1836／0xABD2 は両方 FAIL。実ブート経路（boot_anim=1＋実ブート ROM）では `emu_reset()` で `hwDivc0()` が破棄され `divc=0` からブートが走るため Phase 7 の吸収は及ばず、そこでのみ +6 は独立した意味を持つ（Stage 5 実験 4 で両 boot_div PASS を確認済み）。
- **「実機ブート限定」の意味**：コード上の区別は `bootMode==1`（実ブート ROM 実行中）である。`bootAnim==1` だけでは不十分（内蔵 bootStub＝`bootMode==2` を含む）。stub のハンドオフは機種非依存の 0xD3E4 で、+6 しても 0xD3EA で boot_div は FAIL のまま（今回プローブで再確認）。ホスト既定は BootAnim=true／Bios=true なので、bios/ にブート ROM を置いたユーザーは既定で実ブート経路を通る。マニフェスト（boot_anim=0）はこの経路をカバーしていない。
- **変更案（実装する場合のみ）**：候補 1＝リセット時に実ブート経路のみ `divc=6` から開始（`emu_reset()` の `g.divc = 0` を `real ? 6 : 0` に）。候補 2＝$FF50 ハンドラで `bootMode==1` のときのみ `divc+=6`（`divChange` 経由が必須）。`hwDivc0()+6` は NG（2 本退行）。新フィールド不要で `sizeof(GB)` への影響なし。
- **期待効果とリスク**：マニフェスト効果は **+0**（ハーネスは boot_anim=0）。動くのは boot_anim=1＋実ブート ROM での boot_div 2 本のみ。boot_hwio は実ブートで既に PASS のため変化なし。**vblank_stat_intr-C への効果はなし**——テストが計測前に `ldh (<DIV),a` で DIV を 0 リセットするためハンドオフ divc は無関係で、失敗は STAT 対 VBlank の割り込みディスパッチの約 1 M-cycle のずれ（PPU 側）だから。最大のリスクは適用条件の間違い（Phase 7 への重ねがけで boot_div 2 本が FAIL に戻る）と、ウィンドウ下限ちょうど（下側余裕 0 T）の脆さ。将来真の原因修正が入ったとき +6 の除去忘れは +12 T になって再 FAIL する。

### 結論

**実装しない。** マニフェスト範囲では「+6 は Phase 7 ですでに吸収されており、追加の実装は不要」。実ブート経路のみの補正として残るが、効果は boot_div 2 本のみで実ゲームへの恩恵はなく、根本原因不明の fudge であるため、今回の精度パッケージでは実装しない。

## 4. 最終スコア

- 両マニフェスト：**143 PASS／17 FAIL／3 判定なし、GATE PASS、退行 0**（v0.7.11 の 142/18/3 から +1。改善は boot_hwio-dmg0 のみ）。
- 残る 17 FAIL：ブート ROM 関連 11 本＋非ブート 6 本（vblank_stat_intr-C、hblank_ly_scx_timing-GS、intr_2_mode0_timing_sprites、lcdon_timing-GS、lcdon_write_timing-GS、unused_hwio-C。vblank_stat_intr-C は PPU 位相・divc のいずれでも動かないことを確認済み）。
- SameSuite channel_4_*：11/13 PASS（ベースライン 4/13 から +7）。
- Tobu Girl md5：4/4 一致。コア自己テスト PASS。Go ユニットテスト 49 PASS／1 SKIP／0 FAIL。
