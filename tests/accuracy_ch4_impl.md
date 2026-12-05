# CH4 トリガ遅延 — 実装記録（2026-12-04）

設計書 `tests/accuracy_ch4_research.md`（611 行）に基づく実装。
ベースラインは PPU フェーズ変更済みの状態（gb.c md5 `b36ed96aa23c69d92c6c1e0b90f4f24e`、
CORE_VERSION "0.7.11"、両マニフェスト 143/17/3 GATE PASS）。
**PPU フェーズ変更（`hwPpuPhase()` と `emu_reset()` 内の `bootMode == 0` ガード）には触れていない。**
CORE_VERSION は上げていない（v0.7.12 の納品は親が行う）。
変更ファイルは `src/core/gb.c` のみ。プローブは `src/test/probe_ch4.c`（新規）、
`src/test/probe_ss_results.c`（新規、SameSuite の WRAM 結果ダンプ用）。

## 0. 測定環境の復旧

- SameBoy（`ea667ad` ではなく現行 master、`/tmp/SameBoy`）と SameSuite（`/tmp/SameSuite`、
  コミット `f15645f`）を再 clone。`/tmp` は揮発性のため消滅していた。
- RGBDS がなかったため 0.9.1（`rgbds-0.9.1-linux-x86_64.tar.xz`）を `/tmp/rgbds/` に復旧。
  SameSuite の `channel_4_*` 13 本を `make` でビルド（全 13 本の `.gb` を確認）。
- SameSuite の判定は `run_testrom.c` の既存ロジック（シリアル Fibonacci `03 05 08 0D 15 22` = PASS、
  `$42`×6 = FAIL）で読み取る。`channel_4_volume_div` は 98 フレーム必要のため 120 フレームで測定。
- ベースライン再確認（実装前）：両マニフェスト 143/17/3 GATE PASS、退行 0（`tests/ppu_phase_raw_*.txt` 基準）。
  SameSuite channel_4_* は **4/13 PASS**（`lfsr`、`lfsr15`、`lfsr_15_7`、`volume_div`）。
  プローブ（`/tmp/probe_ch4`）は調査書 §5.2 と完全一致（通常速度：`$08`→14 M、`$00`→30 M、`$28`→56 M 等）。

## 1. 実装内容（フェーズ A＋B とも最終形）

### 1.1 新しい状態（`GB` 構造体、gb.c:185-192）

`reserved[]` から 8 int を切り出し（式の `8` → `16`）。`sizeof(GB)` = **274808 を維持**。

```c
int ch4Counter;   /* 14-bit counter (0..0x3FFF) */
int ch4CountDown; /* apu_cycles until the counter +1 */
int ch4Align;     /* free-running apu_cycle phase (SameBoy alignment) */
int ch4DmgDelay;  /* Phase C: 未使用（0 のまま。§4 参照） */
int ch4BgActive;  /* background counter running */
int ch4CntActive; /* counter running (DAC on at trigger) */
int ch4DidStep;   /* Phase B: counter stepped during the last trigger's prepare */
int ch4StartedDacDis; /* Phase B: last trigger started with DAC disabled */
```

- 配置は `chSupp` の直後。最初 `reserved[]` の直前に置いたところ、アライメント詰め物 3 バイトで
  `sizeof(GB)` が 274816 になったため移動して復旧した（自己テストで 274808 を確認）。
- `ch4DidStep`／`ch4StartedDacDis` はフェーズ A では 0／DAC 状態の単純な記録として確保し、
  フェーズ B で SameBoy 通りの意味を持たせた。
- 旧ステート読み込み時の互換性：新フィールドは 0。`c->on && c->dac` なのに両フラグが 0 の場合
  （旧ステートを CH4 発音中に読んだ場合）のみ、apuTick 内でバックグラウンド・カウンタを遅延再開する
  互換シムを入れた（新規コードでは到達しない）。

### 1.2 ヘルパー（gb.c:1441-1539）

- `ch4StepLfsr()`（gb.c:1441）：旧 apuTick ブロックの LFSR 3 行をそのまま抽出。反転表現を維持
  （フィードバックは XOR、`lfsr=0x7FFF` リセット）。
- `ch4PrepareStart(int wasActive)`（gb.c:1460-1539）：SameBoy `prepare_noise_start` の移植。
  カウンタはリセットしない。`wasActive` はトリガ前の `c->on`（SameBoy は `is_active` を立てる前に
  prepare を呼ぶため、トリガ側で事前に取得して渡す）。
  - CGB は CGB-E（model > CGB_C）として扱い、DMG は model <= CGB_C の分岐を取る。

### 1.3 変更箇所

- `$FF26` 電源 ON（gb.c:1558 付近）：`g.fsStep = 0` と並ぶ場所で CH4 状態 8 個を 0 に初期化。
- NR42（`case 0xFF12/0xFF17/0xFF21`、gb.c:1593）：CH4 の DAC OFF 時に `ch4CntActive`／`ch4BgActive` を落とす。
- NR44 トリガ（`case 0xFF23`、gb.c:1667-1677）：旧 `c->timer = c->period` を廃止し、
  `ch4PrepareStart(wasActive)` を呼ぶ。`c->lfsr` は prepare 内でセットされる
  （`0x7FFF`、またはエッジケースで `0x7FAA`）。トリガ後に `ch4DidStep = (ch4Align & 3) == 2`
  （SameBoy NR44 ハンドラ通り）。`lengthEnableWrite`／`envTrigger` は維持。
- `apuTick` の CH4 ブロック（gb.c:1723-1765）：周期タイマを廃止しカウンタ駆動に置き換え。
  1 回の apuTick は `rt/2` apu_cycle（通常 2、倍速 1）。`ch4Align` を先に進め、
  `ch4CountDown` が尽きるたびにカウンタ +1、bit `shift` の立ち上がりで `ch4StepLfsr()`（`c->on` のときのみ）。
  カウンタは `ch4CntActive || ch4BgActive` の間回る（旧「OFF でもタイマが進む」挙動の維持）。
  shift 14/15 はカウンタが 14 ビットのため立ち上がりが起きず、LFSR は止まる（Pan Docs 通り。
  旧実装は period=131072 T でごく遅く回っていたため、副次的に修正された。テストの対象外）。
  `ch4CountDown == 0`（フェーズ B の調整で到達しうる）は SameBoy の while ループ通り即ステップする。

### 1.4 触っていないもの

- PPU フェーズ変更（`hwPpuPhase` gb.c:2669、`emu_reset` 内ガード gb.c:2780）。
- APU の出力段（pop_reduction、HPF、サンプルアキュムレータ）。
- `lengthEnableWrite`、エンベロープ、フレームシーケンサ、NR43 書込グリッチ（対象外）。

## 2. フェーズ A：初回カウントダウンのみ

### 2.1 実装

`ch4PrepareStart()` は `ch4CountDown = (divisor==0) ? 6 : divisor*4+6` apu_cycle のセットのみ。
アライメント調整なし（`ch4Align` は保持だけ）。フェーズ A 時点の gb.c md5
`292576a5af3606be266b42d5af6718ed`。

### 2.2 測定結果

- **SameSuite channel_4_*：8/13 PASS**（ベースライン 4/13 から +4）。
  新規 PASS：`channel_4_delay`、`channel_4_lfsr_7_15`、`channel_4_lfsr_restart`、
  `channel_4_lfsr_restart_fast`。維持 PASS：`lfsr`、`lfsr15`、`lfsr_15_7`、`volume_div`。
  FAIL のまま：`align`、`equivalent_frequencies`、`extra_length_clocking-cgb0B`、
  `freq_change`、`frequency_alignment`。
- **両マニフェスト：STD 143/17/3、 CGB 143/17/3、GATE PASS、退行 0**（`tests/ppu_phase_raw_*.txt` 基準）。
  `dmg_sound`／`cgb_sound` PASS、シングル 01〜12 全 PASS。
- **Tobu Girl md5：4/4 一致**（600F `2df4b015477413849bcf523e043b8a98`、
  3600F `8b62d5d80a834c28f6e3f328f07211ed`、tobudx 600F `5ef765f81ac36b3a8acaababb879b853`、
  3600F `53bfe8f1cb32378f788fb8e62b143de9`）。
- **コア自己テスト**：フェーズ A 時点では `sizeof(GB)` = 274808 のみ確認（`sizeof_check`）。
  フルの自己テスト（roundtrip／fuzz）は最終バイナリで実行し PASS（§6 参照）。
- **プローブ（初回 HIGH までの M サイクル、NR43 → 初回／再トリガ）**：
  - 通常速度：`08`→15/16、`00`→31/32、`18`→28/30、`28`→54/58、`09`→29/31、`0A`→55/59、
    `0B`→81/81、`1A`→107/107、`38`→106/106、`10`→60/62（旧モデルは 14/30/28/56/28/56/84/112/112/60）。
    再トリガが初回と違うのはカウンタ位相（トリガ時点でカウンタが回り続けているため）によるもので、
    SameBoy モデルでも同じ性質がある。
  - 倍速：`08`→30/32、`00`→62/64、`18`→56/60、`28`→108/108、`09`→58/62、`0A`→110/110、
    `0B`→162/174、`1A`→214/222、`38`→212/220、`10`→120/124。
    apu_cycle 単位で速度不変のため、M サイクル数は通常速度のほぼ 2 倍になる（旧モデルも 2 倍だったが、
    内訳がカウンタ位相依存に変わった）。

### 2.3 測定上の注意（フェーズ A マニフェストの取り違えと対処）

フェーズ A の STD マニフェスト実行中に誤って `run` をフェーズ B 版に再ビルドした。
STD マニフェストの `run` プロセスは再ビルド前に起動済みで、実行中のプロセスは差し替わらないため
STD の結果（143/17/3）はフェーズ A 版のまま有効。CGB マニフェストは再ビルド後に起動してしまい
フェーズ B 版で走ったため、フェーズ A の記録としては無効とした。
対処：フェーズ B 完了後に gb.c をフェーズ A に逆編集し、md5 が `292576a5…` とバイト単位で
一致することを確認してから `/tmp/run_phaseA` をビルドし、CGB マニフェストを再測定した。
結果は 143/17/3 GATE PASS、退行 0（`/tmp/ch4_a/cgb.txt`）。
フェーズ A の両マニフェストは最終的にどちらもフェーズ A バイナリで測定済みである。

## 3. フェーズ B：アライメント分岐

### 3.1 実装

`ch4PrepareStart` を SameBoy `prepare_noise_start`（apu.c:1293-1440）のほぼ全文移植に拡張。
含むもの：カウントダウン==1／==2 時のカウンタ事前 +1、`divisor==0 → 8` の局所書き換え、
`alignment & 1`／`& 2` 分岐（CGB-E／DMG・CGB<=C の両側）、バックグラウンド・カウント・グリッチ、
`div_1_glitch`（-4）、`lfsr=0x0055` エッジケース（反転表現で `0x7FAA`）、`instant_step`（即 LFSR 1 クロック）。
含まないもの：DMG フィードバック・ラッチ（`clock_lfsr` の DMG 側。CGB テストには無関係）、
NR43 書込グリッチ（`nr43_write`。`freq_change` の領域で対象外）。
`ch4DidStep` はカウンタが進むたびに 1 になり、トリガ後に `(ch4Align & 3) == 2` で上書きされる
（SameBoy 通り）。最終 gb.c md5 `8d7553e01eb859225eeb157fdf252204`（3153 行）。

### 3.2 測定結果

- **SameSuite channel_4_*：11/13 PASS**（フェーズ A 8/13 から +3）。
  新規 PASS：`channel_4_align`、`channel_4_equivalent_frequencies`、`channel_4_frequency_alignment`。
  残る FAIL は §5 の 2 本のみ。
- **両マニフェスト：STD 143/17/3、CGB 143/17/3、GATE PASS、退行 0**。
  `dmg_sound`／`cgb_sound` PASS、シングル 01〜12 全 PASS。
- **Tobu Girl md5：4/4 一致**（フェーズ A と同じ値。最終バイナリで再測定済み）。
- **コア自己テスト：PASS**（state size 274808、load=1、roundtrip OK、fuzz bad=0、600 frames 649 fps）。
- **プローブ（初回 HIGH までの M サイクル）**：
  - 通常速度：`08`→15/16、`00`→31/32、`18`→28/44、`28`→54/72、`09`→29/30、`0A`→53/58、
    `0B`→79/80、`1A`→105/106、`38`→106/120、`10`→60/76。
    再トリガのばらつきがフェーズ A より大きいのは、アライメント調整と `lfsr=0x0055` エッジケース
    （再トリガ・divisor 0・`(align&3)==3` で LFSR 初期値が変わり、初回 HIGH が遅れる）が効くため。
  - 倍速：`08`→32/64、`00`→64/96、`18`→58/62、`28`→110/110、`09`→58/64、`0A`→110/108、
    `0B`→162/172、`1A`→214/220、`38`→214/222、`10`→122/126。
    奇数 apu_cycle の調整は倍速では M サイクル整数で正確に表現できる（設計書 §6.4 通り）。
    倍速の再トリガ値が大きく振れるのも同じエッジケースによる。
- ホームブリューのスポットチェック（最終バイナリ、600F）：Dangan GB、Minitris GB、Demotronic は
  クラッシュ・フリーズなし（画面進行を確認）。

## 4. フェーズ C：DMG 遅延開始 — 実装しない

### 4.1 判断

**実装しない。**理由は「効果が測れない」だけでなく、設計書の前提そのものが誤りだと実証できたため。

### 4.2 実証：SameBoy の `dmg_delayed_start` は奇数アライメントで無限再延期になる

SameBoy コア単体をビルドし、APU を直接駆動するプローブ（`/tmp/sb_probe.c`、DMG-B モデル）で確認した。
NR42=`$F0`、NR43=`$08`、NR44 トリガ、トリガ時の `(alignment & 3)` を 0〜3 に振った結果：

| トリガ時の `(align&3)` | 結果 |
|---|---|
| 0 | 即トリガ（delay 0、active=1、countdown=6） |
| 2 | 6 apu_cycle（3 M）後にトリガが発火 |
| **1** | **発火しない**。delay が 6→1 まで減った次のステップで 6 に戻り、以後 6 apu_cycle ごとにリセットを繰り返す（30 apu_cycle 観測しても active=0 のまま） |
| **3** | **1 と同じく発火しない**（無限再延期） |

原因はコードの構造そのもの：遅延 6 apu_cycle の間に `alignment` も 6 進むため、再実行時の
`(alignment & 3)` は `(X+6) & 3 = (X+2) & 3` になり、X が奇数なら再び 0 にならず、再延期が永久に続く。
実機では CH4 トリガが位相によって永久に発火しないことはあり得ない（DMG のゲームのノイズ音の
半分が鳴らなくなる）ため、これは SameBoy のバグ（少なくともこの経路のモデル化の誤り）である。
設計書 §6.5 の「SameBoy に従って実装する」という前提は、このままでは成立しない。

### 4.3 残る選択肢（未検証のため採用しない）

- 固定 6 apu_cycle 遅らせてから無条件に発火する（再チェックなし）：`(align&3)==2` の場合と一致し、
  ハードウェア的にもっとも plausible だが、実機の証拠がない推測である。
- 次の aligned 位相まで待つ（遅延量を `(-X) mod 4` にする）：SameBoy の固定 6 と矛盾する。
- いずれも DMG の検証手段（SameSuite は CGB、DMG の CH4 テスト ROM なし）がないため、
  実装しても「推測を入れた」以上の検証ができない。`ch4DmgDelay` フィールドは 0 のまま確保だけしてある。
- **注意：文字通りの SameBoy 移植は有害である。** `(align&3)` が奇数の DMG トリガが永久に鳴らなくなる
  ため、絶対にそのまま移植してはいけない。

## 5. 残る未解決点

1. **`channel_4_freq_change` FAIL**：再生中の NR43 変更時の挙動。SameBoy 自身も FAIL
   （SameSuite README）。NR43 書込グリッチ（`nr43_write`、非決定的・リビジョン依存）の領域で対象外。
   結果ダンプ（`probe_ss_results`）：期待テーブルに対し 32 バイト中 24 バイトが `$00`（無音側）。
2. **`channel_4_extra_length_clocking-cgb0B` FAIL**：CGB-0B 限定のエクストラ・レングス・クロック。
   期待値は NR44=`$00` 書き込みでもレングスが減る（`$F8`→`$F0` が 24 バイト中 16 バイト）が、
   MusashiGB は全 24 バイト `$F8`（レングスが減らない）。
   これは CH4 トリガ遅延ではなくレングス・カウンタ／フレームシーケンサの機構で、
   かつ **CGB-0B の旧リビジョン挙動**（テスト名・コメントに明記。「CGB-C で修正された」）。
   MusashiGB は CGB-E をターゲットにしており、現行の `lengthEnableWrite`
   （新規 enable が 1 のときのみエクストラ・クロック）は CGB-C 以降の正しい挙動である。
   SameBoy もノイズ・チャンネルには CGB-B 例外を実装していない（`apu.c:2263` は `value & 0x40` を要求。
   矩形波のみ `apu.c:2025` に `model <= CGB_B` 例外がある）ため、SameBoy（CGB-E）でも
   このテストは通らないはずで、README の「CGB-E ですべて PASS」はこのリビジョン限定テストを
   含まないものと解釈する。**CGB-E ターゲットでは FAIL が正しい**ため、修正対象外とする。
3. **DMG フィードバック・ラッチ未移植**：SameBoy `clock_lfsr` の DMG 側（立ち下がりでラッチ）。
   CGB テストには影響しない。DMG の CH4 検証手段がないため未着手。
4. **NR43 書込グリッチ未移植**：上記 1 と同じ理由。
5. **フェーズ B の再トリガばらつき**：プローブで再トリガの初回 HIGH が初回より最大 ~18 M 遅れる
   ケースがある（`$28` 通常速度：54→72、`$08` 倍速：32→64）。SameBoy モデルの帰結であり、
   SameSuite の `lfsr_restart`／`restart_fast` は PASS しているため、モデル通りと判断する。
   ただし実機での再トリガの初回 HIGH の分布は未測定。
6. **旧ステートの互換シム**：§1.1 の遅延再開シムは新規コードでは到達しない経路。旧ステートを
   CH4 発音中に読んだ場合のみ発動する。動作確認はしていない（旧ステートの用意がないため）。

## 6. 最終状態（フェーズ B 完了時）

- gb.c md5 `8d7553e01eb859225eeb157fdf252204`（3153 行）、CORE_VERSION "0.7.11"（未変更）。
- `sizeof(GB)` = 274808（自己テストで確認）。
- SameSuite channel_4_*：**11/13 PASS**（ベースライン 4/13 → フェーズ A 8/13 → フェーズ B 11/13）。
- 両マニフェスト：**STD 143/17/3、CGB 143/17/3、GATE PASS、退行 0、改善 0**。
- Tobu Girl md5：4/4 一致。
- コア自己テスト：PASS（state size 274808、load=1、roundtrip OK、fuzz bad=0）。
- PPU フェーズ変更は無改変。APU 出力段は無改変。`c->timer` の CH4 用途は廃止（フィールド自体は残置）。
