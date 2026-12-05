# CH4 トリガ遅延 — 調査報告（2026-12-04）

調査のみ。`src/core/gb.c` は変更していない（調査開始時 md5 `71f373c95daf00d55c38966543630cc5`、
CORE_VERSION "0.7.11"、2952 行）。親が後で実装する。

## 結論（先に）

- CH4 に、矩形波（Phase 5）のような「固定のトリガ遅延＋起動抑制」は**存在しない**。
  実機の CH4 は、トリガ時に **14 ビットのフリーランニング・カウンタをリロードし、LFSR はその
  カウンタの指定ビットの立ち上がりでクロックされる**という構造である（SameBoy モデル）。
  観測される「トリガから最初の音が出るまでの遅れ」は、(1) カウンタの初回リロード値、
  (2) カウンタ位相（アライメント）、(3) フィードバック・ビットが LFSR の bit 0 に到達する
  までの 7 クロック（7 ビット幅）／15 クロック（15 ビット幅）の伝播、の合成である。
- 現行 MusashiGB の CH4 は「周期タイマを `period` にリロードし、毎 `period` T サイクルで
  LFSR を 1 クロックする」という単純モデル（`gb.c:1541-1551, 1595-1602`）で、(1)(2) がない。
  そのため **初回 HIGH（PCM `$F0`）までの時間が、実機／SameBoy より最大で約 1〜2 M サイクル
  遅い疑いがある**（プローブ実測 §5）。定常状態の周期・LFSR アルゴリズム・幅モードは正しい
  （`channel_4_lfsr` 等が Phase 5 で PASS 済み）。
- したがって実装すべきは「遅延の加算」ではなく、**CH4 のクロック源を周期タイマから
  「カウンタ＋アライメント」モデルへ置き換えること**である。ただし SameBoy のモデルは
  2 MHz 単位（apu_cycle = 2 T）の調整を多く含み、M サイクル粒度のコアでは奇数 apu_cycle
  分（= 半 M サイクル）の調整が正確に表現できない。§6 の段階案（フェーズ A：初回リロード
  のみ／フェーズ B：アライメント近似）を参照。
- Pan Docs には CH4 のトリガ遅延を定量的に述べる記述は**ない**（「LFSR はトリガで 0 に
  リセットされる」のみ）。定量的な根拠は SameBoy `apu.c`／`apu.h` と SameSuite の
  `channel_4_*` テストの期待値である。SameBoy 自身も `channel_4_freq_change` には
  FAIL する（SameSuite README）ため、そこを 100% 狙うのは対象外とする。

---

## 1. 現行 gb.c の CH4 実装（行番号付き）

### 1.1 状態

- `Chan` 構造体（`gb.c:104-108`）：`int lfsr, width, period;` のみが CH4 固有。
  `timer` は全チャンネル共通の周波数タイマ（T サイクル単位）。
- `g.chSupp`（`gb.c:179-180`）：Phase 5 で導入した矩形波 CH1/CH2 専用の起動抑制ビット。
  **CH4（bit 3）は使われていない。**
- `reserved[]`（`gb.c:185`）：`uint8_t reserved[1024 - 8*sizeof(int) - 12 - sizeof(uint16_t)]`
  = 978 バイトの空き。新しい CH4 状態はここから切り出せる（`sizeof(GB)=274808` 維持）。

### 1.2 NR43（`$FF22`、gb.c:1534-1540）

```c
case 0xFF22: {
    c = &g.ch[3];
    int div = v & 7, sh = v >> 4;
    c->width = (v & 8) != 0;
    c->period = (div ? div * 16 : 8) << sh;   /* T サイクル単位 */
    break;
}
```

- 周期は Pan Docs の式と一致する。Pan Docs `Audio_Registers.md`（`AUD4POLY`）：
  LFSR クロック周波数 = `262144 / divider / 2^shift` Hz、divider=0 は 0.5 扱い。
  例：div=0, shift=0 → 524288 Hz → 周期 8 T。`c->period=8` ✓。div=1, shift=0 → 16 T ✓。
- **NR43 書き込み時のグリッチは未実装**（SameBoy `nr43_write` 相当なし）。書き込みは
  `period`／`width` の更新のみで、進行中のタイマ・カウンタには触らない。
  これは `channel_4_freq_change` の領域であり、今回の対象外とする（§7 参照）。

### 1.3 NR44 トリガ（`$FF23`、gb.c:1541-1551）

```c
case 0xFF23:
    c = &g.ch[3];
    lengthEnableWrite(c, v, 64);
    if (v & 0x80) {
        c->on = c->dac;
        c->lfsr = 0x7FFF;
        c->timer = c->period;
        envTrigger(c, g.aregs[0x11]);
    }
    break;
```

- トリガ時の処理は 4 つだけ：on=dac、LFSR リセット、タイマ=period、エンベロープ再読込。
- **遅延・抑制は一切ない。** 矩形波の Phase 5 処理（`gb.c:1484-1500`：
  `dly = 6+lf / 4-lf` T サイクル、`chSupp` による最初の duty ステップまでの出力 0 保持）
  に相当するものが CH4 には存在しない。
- `c->lfsr = 0x7FFF` は「反転表現」であることに注意：Pan Docs は「LFSR はトリガで 0 に
  セットされる」と書くが、MusashiGB はハードウェア LFSR のビット反転値を保持している。
  出力は `chanDigital`（`gb.c:1681-1689`）で `(~c->lfsr & 1) ? c->vol : 0` と反転して
  戻すため、観測される PCM は SameBoy（非反転表現、lfsr=0 リセット、出力 `lfsr&1`）
  と一致する。**この表現の違い自体はバグではない。** ただしフィードバックは XOR
  （`gb.c:1597`、`x = (lfsr ^ (lfsr>>1)) & 1`）で、Pan Docs の XNOR と対応するのも
  反転表現のためである（反転ドメインでは XNOR が XOR になる）。幅モードも反転表現で
  正しく動く（`gb.c:1599`、`c->lfsr = (c->lfsr & ~0x40) | (x << 6)`）。
  実装を変更する際はこの反転表現を維持すること（素直に 0 リセットに変えると出力が反転する）。

### 1.4 LFSR クロック（`apuTick`、gb.c:1595-1602）

```c
{
    Chan *c = &g.ch[3];
    c->timer -= rt;
    while (c->timer <= 0) {
        c->timer += c->period ? c->period : 8;
        int x = (c->lfsr ^ (c->lfsr >> 1)) & 1;
        c->lfsr = (c->lfsr >> 1) | (x << 14);
        if (c->width) c->lfsr = (c->lfsr & ~0x40) | (x << 6);
    }
}
```

- `apuTick` は CPU 1 M サイクルあたり 1 回呼ばれ（`tickPre`、`gb.c:2006`）、`rt` は
  実時間 T サイクル／M サイクル（通常 4、倍速 2、`gb.c:200`）。タイマは T サイクル単位で、
  倍速でも APU は通常速度で動く（Pan Docs `Audio.md`：「APU のティック長は CGB 倍速の
  影響を受けない」）。この点は正しい。
- 注意点 1：このブロックには `c->on` のチェックが**ない**。チャンネル OFF でも LFSR は
  進み続ける。これは SameBoy の「バックグラウンド・カウンタ」（DAC が生きている間は
  カウンタが回り続ける）を粗く再現している挙動であり、不用意に `on` チェックを
  入れてはいけない。
- 注意点 2：`c->period==0` のときのフォールバックは `8` だが、`period` は NR43=0 でも
  8 になるため実質到達しない（shift 14/15 の「クロックなし」は未実装。Pan Docs：
  shift 14/15 では LFSR はクロックされない。現行は shift=14 で period=131072 T として
  ごく遅く回る。別件として記録するのみで、今回の変更対象ではない）。

### 1.5 出力（`apuTick` 内 `gb.c:1606-1610`、`chanDigital` `gb.c:1681-1689`）

- PCM34 の高ニブル（CH4）は `chanDigital(3)` = `(~c->lfsr & 1) ? c->vol : 0`。
  トリガ直後は `lfsr=0x7FFF`（bit0=1）なので出力は 0。最初の非ゼロ出力が出るのは、
  LFSR の bit0 が 1→0 に反転したとき、すなわちフィードバックの 0（反転表現での 1）が
  bit0 まで伝播したときである（§5 の実測参照）。
- 矩形波のような `chSupp` による明示的な抑制はないが、LFSR の伝播自体が「トリガ直後は
  0 を出し続ける」抑制として働いている。したがって **CH4 に `chSupp` bit 3 を追加する
  だけでは何も変わらない**（トリガ直後の出力は既に 0 である）。必要なのは伝播開始時刻
  （初回クロック）の調整である。

### 1.6 関連する既存の正しい実装（Phase 4）

- 幅モード（NR43 bit 3、7 ビット LFSR）は実装済み（`gb.c:1599`）。Phase 4 記録
  （`tests/baseline_phase4.md`）で「LFSR クロック周期も Phase 0 時点で正しい」と確認済み。
- エクストラ・レングス・クロック（`lengthEnableWrite`、`gb.c:1397-1409`）は CH4 を含む
  全チャンネルで正しく実装済み（Phase 4 で実測確定）。CH4 のトリガ遅延とは別機構であり、
  今回の変更で触らないこと。
- エンベロープ・トリガ（`envTrigger`、`gb.c:1411-1416`）も共通で正しい。

---

## 2. Phase 5 の矩形波モデル（比較対象）

`tests/baseline_core_phase5.md` 修正 2（SameBoy モデル、gb.c:1484-1500、1575、1684）：

- トリガ時、周波数タイマの初回リロードに遅延を加算。非アクティブ→アクティブ時は
  `6 + lf_div` apu_cycle、再トリガ時は `4 - lf_div` apu_cycle。
  1 apu_cycle = 倍速時 2 T、通常時 1 T。MusashiGB では倍速 `12 + 2*lf` T、
  通常 `6 + lf` T（`lf = (g.cycles>>1)&1`、1 MHz 分周器の位相の近似）に換算。
- 起動抑制：非アクティブ→アクティブのトリガで `chSupp` ビットを立て、最初の duty
  ステップまで PCM・音声出力を 0 に保持（SameBoy `sample_surpressed`）。
- 効果：`channel_1_align`／`channel_2_align` 等が PASS（samesuite 6/76 → 18/76）。

**CH4 への安易な流用はできない。** 理由は §1.5 の通り（出力は既に 0 である）ことと、
SameBoy の CH4 には矩形波の `delay`／`sample_surpressed` に相当するフィールドが
**存在しない**ことである。SameBoy `apu.h` の `noise_channel` 構造体にあるのは
`counter_countdown`、`counter`、`alignment`、`dmg_delayed_start` 等であり、
トリガ遅延はこれらの合成として現れる（§3）。

---

## 3. 実機の遅延の形（SameBoy モデル）

出典：2026-12-04 時点の SameBoy master（`/tmp/SameBoy` に clone、コミット `ea667ad`、
2026-11-02）。以下、すべて CGB-E（SameSuite がターゲットにするリビジョン）の挙動。
SameBoy の APU 時間単位は **apu_cycle = 2 MHz 周期 = 2 T サイクル**（`apu.h`：
「APU ticks are 2MHz」）。CPU 1 M サイクル = 通常時 2 apu_cycle、倍速時 1 apu_cycle。

### 3.1 全体像：LFSR は 14 ビット・カウンタのビット立ち上がりでクロックされる

- `GB_apu_run`（`Core/apu.c:1102-1143`）：NR43 の divisor から
  `divisor = (NR43 & 7) << 2`（0 のとき 2）を得て、`counter_countdown` が 0 になるたびに
  14 ビット `counter` を +1 する。カウンタは `divisor` apu_cycle ごとに 1 進む
  （= 512 kHz／divisor… ではなく、divisor=0 で 2 apu_cycle = 4 T ごとに 1 進み、
  1 MHz 相当の刻み）。
- LFSR が 1 クロックするのは、`counter` の bit `shift`（NR43>>4）が 0→1 に立ち上がった
  ときのみ（`apu.c:1114-1131`）。したがって LFSR クロック間隔は
  `divisor * 2^shift` apu_cycle = `(div ? div*16 : 8) << shift` T サイクルで、
  MusashiGB の `period` と一致する（定常状態は同じ）。
- **違うのは初回と位相である。** カウンタはトリガ前から（DAC が ON の間は）回り続ける
  バックグラウンド・カウンタであり、トリガはカウンタ値を 0 にしない。トリガがするのは
  `counter_countdown` のリロードと LFSR のリセットだけである。

### 3.2 トリガ時の処理（`GB_IO_NR44`、apu.c:2233-2280）

1. DMG のみ：`(alignment & 3) != 0` ならトリガ全体を延期する（§3.4）。
2. それ以外：`lfsr = 0`（非反転表現）、`prepare_noise_start(gb)` を呼ぶ。
3. `current_volume = NR42>>4`、`current_lfsr_sample = false`（PCM は 0 のまま）、
   `volume_countdown = NR42 & 7`、DAC が ON なら `is_active = true`、
   `update_sample(GB_NOISE, 0, 0)`（トリガ直後の PCM は 0）。

### 3.3 初回リロード（`prepare_noise_start`、apu.c:1293-1440）

トリガ時に `counter_countdown` にセットされる値：

```
counter_countdown = (divisor == 0) ? 6 : divisor * 4 + 6;   /* apu_cycle 単位 */
```

- divisor=0 → 6 apu_cycle = 12 T = 3 M サイクル（通常速度）。
- divisor=1 → 10 apu_cycle = 20 T = 5 M。divisor=2 → 14 apu_cycle = 7 M。
  つまり **初回カウントダウンは `divisor*4+6` apu_cycle で、定常のカウントダウン
  （divisor*4 apu_cycle、divisor=0 は 2）より 6 apu_cycle（= 3 M サイクル）長い**。
  これが「トリガ遅延」の主成分の一つである。
- さらに `alignment & 3`（apu_cycle 単位での累積位相）と divisor、チャンネルが
  アクティブだったか、バックグラウンド・カウント中だったか、倍速か、モデルが
  CGB-C 以下か、によって ±1〜±4 apu_cycle の調整が多数分岐する（apu.c:1348-1428）。
  例：`alignment & 1` かつ divisor≠0 かつ `alignment & 2` なら -3、等。
  これらは「周波数アライメント」テスト（§4）の根拠であり、**個別の分岐の意図は
  SameBoy のコメントにも「TODO: This is weird」「I have no clue where this number
  comes from」とある通り、回路レベルの説明が付いていない経験則**である。
- 特殊ケース：divisor=0 かつ再トリガ時かつ `(alignment & 3)==3` のとき、
  `lfsr = 0x0055` になる（apu.c:1428-1434）。「どこから来た数値か分からないが
  このエッジケースでは確認済み」とのこと。MusashiGB の反転表現では `0x7FAA` 相当。
  頻出しないエッジケースであり、初期実装の対象外でよい。
- 再トリガ直前（`counter_countdown==1` かつ divisor>1）のカウンタ +1 等、再起動時の
  微調整も多数ある（apu.c:1317-1347）。これらもフェーズ B 以降の検討対象。

### 3.4 DMG 限定の遅延開始（`dmg_delayed_start`、apu.c:960-973、2238）

- DMG（非 CGB）でトリガ時に `(alignment & 3) != 0` なら、`dmg_delayed_start = 6`
  （apu_cycle = 12 T = 3 M サイクル）がセットされ、トリガ全体（LFSR リセット、
  `prepare_noise_start`、音量設定、アクティブ化）が **6 apu_cycle 延期**される。
  延期中は `GB_apu_run` がその分だけ先に進み、期限が来たら NR44 への書き込みを
  再実行する（`start_ch4` → `GB_apu_write(NR44, ... | 0x80)`、apu.c:1156-1159）。
- **CGB ではこの延期は存在しない。** SameSuite の CH4 テストは CGB モードで走るため、
  この延期は SameSuite の PASS/FAIL には影響しない。DMG 実機でのみ効く遅延である。
- MusashiGB には `alignment` の概念自体がないため、この分岐は現在再現不能。
  DMG モードの精度を上げる場合にのみ必要。

### 3.5 遅延のまとめ（単位・対象・依存条件）

| 要素 | 量 | 単位 | 対象 | 依存条件 |
|---|---|---|---|---|
| 初回カウントダウン | `divisor*4+6`（divisor=0 は 6） | apu_cycle（2 T） | カウンタの初回リロード。LFSR の初回クロックはさらにカウンタ bit `shift` の立ち上がり待ち | divisor（NR43 下位 3 ビット）のみ。`lf_div` のような速度依存の加算はない（apu_cycle 単位で速度不変） |
| アライメント調整 | ±1〜±4（分岐による） | apu_cycle | 同じく初回カウントダウン | `alignment & 3`（トリガ時点の apu_cycle 位相）、divisor、アクティブ／バックグラウンド状態、倍速、モデル（CGB-C 以下か） |
| DMG 遅延開始 | 6 | apu_cycle（= 3 M） | トリガ全体の延期 | **DMG のみ**、かつ `(alignment & 3) != 0` のとき |
| LFSR 伝播 | 7 クロック（7 ビット幅）／15 クロック（15 ビット幅） | LFSR クロック（= `period` T ごと） | PCM が初めて非ゼロになるまで | 幅モード（NR43 bit 3）、周期 |
| 速度依存 | なし（apu_cycle 単位で不変） | — | — | APU は倍速でも通常速度で動く（Pan Docs）。ただし apu_cycle→M サイクルの換算は倍速で変わる（通常 1 apu=0.5 M、倍速 1 apu=1 M） |

- **「遅延量」は単一の数値ではない。** 観測量である「トリガ→初回 PCM `$F0`」は
  「初回カウントダウン（〜3 M）＋カウンタ bit 立ち上がりまでの待ち（0〜1 周期未満）
  ＋（7 or 15 − 1）周期の伝播」の合成である。矩形波の `6+lf` のような 1 行の加算では
  表現できない。
- Pan Docs にはこの構造の定量的記述はない。Pan Docs `Audio_details.md` の CH4 節は
  LFSR のアルゴリズムと「トリガで LFSR は 0 になる」こと、Pan Docs `Audio_Registers.md`
  の `AUD4POLY` は周波数式と「shift 14/15 ではクロックされない」ことのみを述べる。
  「トリガ直後の最初の duty ステップは 0 として扱われる」（CH1/CH2）のような
  CH4 向けの記述もない。したがって **定量的な根拠は SameBoy＋SameSuite のみ**であり、
  その旨を本報告に明記する（推測で決めていないことの証跡）。

---

## 4. テスト ROM の期待動作

### 4.1 Blargg 音テスト（退行させてはいけない項目）

- `tests/delivery_v0711_raw_std.txt`／`delivery_v0711_raw_cgb.txt`（v0.7.11 ベースライン）：
  `dmg_sound/dmg_sound PASS`、`cgb_sound/cgb_sound PASS`、シングル 01〜12（DMG・CGB）
  すべて PASS（`singles/03-trigger` を含む）。
- Blargg の `03-trigger` は CH4 については DAC の ON/OFF しかテストしない
  （`dmg_sound/source/03-trigger.s:163-167`）。CH4 のサイクル単位のトリガ遅延は
  **Blargg では測定されない**。したがって CH4 遅延の実装は Blargg を壊す可能性が
  低いが、逆に Blargg が PASS しても遅延が正しいことの証明にはならない。
  退行チェックとしては「dmg_sound／cgb_sound とシングル 01〜12 が PASS のまま」を
  必須条件とし、効果の確認は §8 の SameSuite で行うこと。

### 4.2 SameSuite `channel_4_*`（効果確認の主手段）

出典：`/tmp/SameSuite`（clone、コミット `f15645f`）。全 13 本、CGB モード、PCM34
（`$FF77` 高ニブル）をトリガ後の決まった NOP 数で読んで期待テーブルと比較する。
Phase 5 時点の結果（`tests/baseline_core_phase5.md`）：

| テスト | Phase 5 時点 | 内容と MusashiGB との関係 |
|---|---|---|
| `channel_4_lfsr` | PASS | LFSR アルゴリズム。定常状態は正しい |
| `channel_4_lfsr15` | PASS | 同上（15 ビット） |
| `channel_4_lfsr_15_7` | PASS | 15→7 ビット切替 |
| `channel_4_volume_div` | PASS | エンベロープと DIV（CH4 遅延とは無関係） |
| `channel_4_align` | FAIL（推定） | 倍速でトリガし、NOP 数 0x10〜0x1f＋オフセット 0〜3 で PCM を読む。期待値はオフセットでシフトする。MusashiGB にはアライメント概念がなく、4 行が同一になるため通らない。コメントに「channel 1 ticks at 1MHz」とあるのはコピペ誤りで、実際は CH4 の 1 MHz アライメントを測るテスト |
| `channel_4_delay` | FAIL（推定） | トリガ→初回 `$F0` までの遅延。コメント：「遅延は `sample length + 3` M サイクル。±1 M の可能性あり。詳細は frequency_alignment 参照」。MusashiGB は §5 の通り最大 ~2 M 遅い疑い |
| `channel_4_frequency_alignment` | FAIL（推定） | 同じサンプル長を (divisor, shift) の異なる組合せで表現したとき、初回 `$F0` の出方が違う（"affected"／"not affected" の行がある）。MusashiGB の周期のみのモデルでは同じ周期の組合せは同一結果になるため通らない |
| `channel_4_freq_change` | FAIL（推定） | 再生中の NR43 変更時の挙動。「ロジックは依然不明」とテスト側コメント。**SameBoy 自身も FAIL**（SameSuite README：「SameBoy は CGB-E で `channel_4_freq_change` と `channel_1_sweep_restart_2` 以外すべて PASS」）。追わないこと |
| `channel_4_lfsr_7_15` | FAIL（推定） | 7→15 ビット切替時の LFSR 保持。NR43 書込グリッチ絡みの可能性あり |
| `channel_4_lfsr_restart`／`_fast` | FAIL（推定） | 再トリガ時の LFSR クリア。`_fast` は短間隔での再トリガ。初回カウントダウン／カウンタ位相が効く |
| `channel_4_extra_length_clocking` | FAIL（推定） | CH4 版エクストラ・レングス・クロック（CGB-0B 版）。Phase 4 の CH1 版とは別に CH4 固有の確認が必要 |
| `channel_4_equivalent_frequencies` | FAIL（推定） | 同一周波数の別表現は「開始遅延による off-by-one 以外は同じ出力」になること。開始遅延の再現が前提 |

- 注意：Phase 5 の記録はカテゴリ C として「CH4 のトリガ遅延／LFSR — 9 本」と
  まとめたもので、個別の PASS/FAIL を `ss_results5.txt` に残しているが、当該ファイルは
  `/tmp` にあり現在は消滅している。**本調査では SameSuite ROM のビルド・実行は行って
  いない**（RGBDS がこの VM に存在しないため）。上表の FAIL は Phase 5 の分類に
  基づく推定であり、実装後の再測定で確定させること。
- SameSuite README の実機結果：CPU-CGB-E は全テスト PASS、CPU-CGB-D は
  `channel_1_sweep_restart_2` 以外 PASS。したがって CGB-E をターゲットにするのが正しい。
  MusashiGB は特定リビジョンをエミュレートしていないため、CGB-E（≒ SameBoy の
  デフォルト）の挙動を採用するのが妥当。

---

## 5. プローブ実測（現行 CH4 のトリガ挙動）

### 5.1 方法

- プローブ：`/tmp/probe_ch4.c`（`src/test/probe_pcm.c` の形式を真似たもの。gb.c を
  直接 include し、`apuWrite` で NR42/NR43/NR44 を駆動して `apuTick` を 1 M サイクル
  ごとに呼ぶ。CPU はステップしないため ROM コードは干渉しない）。
- コンパイル：`cc -O2 -o /tmp/probe_ch4 /tmp/probe_ch4.c -lm`。実行時 ROM は
  `/tmp/dmg-acid2.gb` をロードするだけのダミー。
- 測定量：トリガ後、初めて `chanDigital(3) != 0`（= PCM34 が `$F0`）になるまでの
  M サイクル数。通常速度（`rt=4`）、NR42=`$F0`（vol 15、DAC ON）。

### 5.2 結果（通常速度・初回トリガ）

| NR43 | 意味 | period | 初回 PCM≠0 まで | クロック数換算 |
|---|---|---|---|---|
| `$08` | div0, shift0, 7bit | 8 T = 2 M | **14 M** | 7 クロック |
| `$00` | div0, shift0, 15bit | 8 T = 2 M | **30 M** | 15 クロック |
| `$18` | div0, shift1, 7bit | 16 T = 4 M | **28 M** | 7 クロック |
| `$28` | div0, shift2, 7bit | 32 T = 8 M | **56 M** | 7 クロック |
| `$09` | div1, shift0, 7bit | 16 T = 4 M | **28 M** | 7 クロック |
| `$0A` | div2, shift0, 7bit | 32 T = 8 M | **56 M** | 7 クロック |
| `$0B` | div3, shift0, 7bit | 48 T = 12 M | **84 M** | 7 クロック |
| `$1A` | div1, shift1, 7bit | 64 T = 16 M | **112 M** | 7 クロック |
| `$38` | div3, shift1, 7bit | 64 T = 16 M | **112 M** | 7 クロック |
| `$10` | div0, shift1, 15bit | 16 T = 4 M | **60 M** | 15 クロック |

- 再トリガ（200 M 動作後に再トリガ）も同一結果（`$08` → 14 M、`$00` → 30 M）。
  現行モデルにはトリガ履歴の依存がない。
- 解釈：初回 LFSR クロックはトリガからちょうど 1 周期後（timer=period を `rt` ずつ
  減らすため。例：period=8 T なら 2 回目の `apuTick` でクロック）。PCM が初めて
  非ゼロになるのは、フィードバックが bit0 に到達する 7／15 クロック目である。
  すなわち現行の「初回 HIGH までの時間」は **ちょうど 7×period／15×period** である。
- SameSuite `channel_4_delay` の期待値との突き合わせ（概算。LDH／LD の実行時間と
  PCM サンプリング位置に ±1〜2 M の不確かさがあるため「疑い」として扱う）：
  - `$08` 行：nops=13（+読込 ~2 M）で `$F0` を期待。MusashiGB は 14 M で境界上。
  - `$00` 行：nops=29（+読込 ~2 M）で `$F0` を期待。MusashiGB は 30 M で境界上。
  - `$18` 行：nops=26（+読込 ~2 M）で `$F0` を期待。MusashiGB は 28 M で境界上。
  - `$28` 行：nops=52（+読込 ~2 M）で `$F0` を期待。MusashiGB は **56 M で約 2 M 遅い**。
  - 周期が長いほどずれが広がるのは、SameBoy モデルでは初回クロックが「1 周期後」
    ではなく「初回カウントダウン（divisor*4+6 apu_cycle）＋カウンタ bit 立ち上がり
    待ち」であり、7／15 クロックの伝播の起点が早いためと整合する。
  - ただし **この突き合わせは確定的ではない**。正確な判定は SameSuite ROM の
    ビルド・実行による（§8）。プローブが確定させたのは「現行の初回 HIGH は
    ちょうど N×period である」という事実のみである。

### 5.3 プローブで分かった副次的事実

- `apuTick` の CH4 ブロックは `on` を見ないため、トリガ前の `timer` も進み続ける。
  ただしトリガで `timer=period` にリセットされるため、トリガ前の位相は初回
  クロック時刻に影響しない（= アライメントがないことの裏返し）。
- 倍速時の実測は行っていない。`rt=2` では同じ T サイクル数のタイマが半分の
  M サイクル数で進むため、初回 HIGH は M サイクル数で半分になる見込み。
  SameBoy モデルでは apu_cycle 単位で速度不変のため、倍速でも初回カウントダウンは
  同じ apu_cycle 数（= M サイクル数では通常時の 2 倍）になる。**現行 MusashiGB の
  倍速時の初回 HIGH（M サイクル数）は SameBoy と異なる可能性がある**が、未実測
  （§9 の未解決点）。

---

## 6. コード変更案

### 6.1 方針

CH4 のクロック源を「周期タイマ」から SameBoy の「14 ビット・カウンタ＋
`counter_countdown`＋`alignment`」へ置き換える。定常周期は変えない（`period` の
式は維持し、LFSR クロック間隔の検証に使う）。矩形波のような固定遅延の加算はしない。

### 6.2 新しい状態（`reserved[]` から切り出す、gb.c:185）

978 バイトの空きがある。以下を `GB` 構造体の末尾付近（`chSupp` 等と並ぶ場所）に
名前付きフィールドとして切り出す。`sizeof(GB)` は変えないこと。

```c
int ch4Counter;      /* 14 ビット・カウンタ（0..0x3FFF）。LFSR は bit shift の立ち上がりでクロック */
int ch4CountDown;    /* カウンタが次に +1 するまでの残り（apu_cycle 単位で保持するのが理想。§6.4 参照） */
int ch4Align;        /* apu_cycle 単位の累積位相（alignment）。トリガ時の (alignment & 3) が調整分岐に使われる */
int ch4DmgDelay;     /* DMG 遅延開始の残り（apu_cycle 単位。0 = なし） */
int ch4BgActive;     /* バックグラウンド・カウンタ動作中（DAC ON 由来）。現行の「OFF でも進む」挙動の置換え */
int ch4CntActive;    /* カウンタ動作中（DAC ON）。NR42=0 でクリアされる */
```

- `ch4Counter`／`ch4CountDown` は `Chan` には入れない（`Chan` は全チャンネル共通で
  CH4 専用フィールドを増やすと他チャンネルのレイアウトに影響するため、GB 直下に
  置くのが安全。`chSupp` が GB 直下にあるのと同じ方針）。
- 旧セーブデータとの互換性：`reserved[]` からの切り出しは既存の `chSupp`／`cgb72`
  等と同方式で、読み込んだ旧ステートでは新フィールドは 0 になる。0 初期値でも
  動作が破綻しない設計にすること（カウンタ 0、カウントダウン 0 → 初回は
  `prepare` 相当の初期化が走る、等）。
- `lfsr`／`period`／`timer`（`Chan` 内）は残す。`timer` は CH4 では使わなくなる
  （カウンタが置き換える）が、フィールド自体は残してよい（他チャンネルと共有のため
  削除不可）。`timer` に `period` を入れ続ける必要はない。

### 6.3 変更箇所（関数・行付近）

**(a) `apuWrite` の `case 0xFF22`（NR43、gb.c:1534-1540）**
- `period`／`width` の更新は維持する。
- 追加：SameBoy `GB_IO_NR43`（apu.c:2196-2231）のうち、**カウントダウン再読込時の
  調整のみ**をフェーズ B で検討する。NR43 書込グリッチ（`nr43_write`、apu.c:1443-）
  はフェーズ対象外（§7）。初期実装では NR43 書込は `period`／`width` の更新のみに
  留める。

**(b) `apuWrite` の `case 0xFF23`（NR44 トリガ、gb.c:1541-1551）**
- `lengthEnableWrite`／`envTrigger` は維持する。
- `c->lfsr = 0x7FFF` は維持する（反転表現。§1.3）。
- `c->timer = c->period` をやめ、代わりに `prepare_noise_start` 相当を呼ぶ：
  - `ch4Counter` はリセットしない（バックグラウンド・カウンタは回り続ける）。
  - `ch4CountDown = (divisor==0) ? 6 : divisor*4+6`（apu_cycle 単位。§6.4 の
    換算に注意）。divisor は `(NR43 & 7)`。
  - `ch4Align` に応じた ±調整（apu.c:1348-1428 の分岐。フェーズ B）。
  - `ch4CntActive = (NR42 & 0xF8) != 0`、`ch4BgActive = 1`。
  - DMG かつ `(ch4Align & 3) != 0` のとき：トリガ本体を延期し
    `ch4DmgDelay = 6`（apu_cycle）をセットする（§6.5）。CGB では延期しない。
- `c->on = c->dac` は維持する。トリガ直後の PCM は 0 のまま（`lfsr=0x7FFF` のため
  自動的に 0）。`chSupp` bit 3 の追加は不要（§1.5）。

**(c) `apuTick` の CH4 ブロック（gb.c:1595-1602）— 置き換えの中心**
- 現行の `timer -= rt; while (timer <= 0) { timer += period; LFSR 1 クロック; }`
  をやめ、以下のカウンタ駆動にする（SameBoy `GB_apu_run` apu.c:1102-1143 相当を
  M サイクル粒度に落としたもの）：
  1. 1 回の `apuTick` あたりの apu_cycle 数は通常 2、倍速 1（`rt` は T サイクル数
     なので `rt/2`）。この分だけ `ch4Align += rt/2` し、`ch4CountDown` を減らす。
  2. `ch4CountDown` が 0 以下になったら `ch4Counter = (ch4Counter+1) & 0x3FFF` し、
     `ch4CountDown += (divisor ? divisor*4 : 2)`（apu_cycle 単位。定常値。
     SameBoy の `divisor = (NR43&7)<<2`、0 のとき 2）。
  3. `ch4Counter` の bit `shift`（NR43>>4）が 0→1 に立ち上がったら LFSR を
     1 クロックする（現行の `gb.c:1597-1599` の 3 行をそのまま使う）。
     ただし shift 14/15 のときはクロックしない（Pan Docs。現行の未実装分も
     ここで直せる）。
  4. `ch4DmgDelay > 0` のときは 1. の前に減らし、0 になったら延期していた
     トリガ本体を実行する（§6.5）。
- カウンタが進む条件は `ch4CntActive || ch4BgActive`（SameBoy と同じ）。
  現行の「OFF でも進む」挙動を維持するため、電源 ON かつ DAC ON の間は
  バックグラウンドで回し続ける。NR42 書込で DAC が OFF になったら両フラグを
  落とす（SameBoy `GB_IO_NR42`、apu.c:2179-2200 相当。`case 0xFF21` の CH4 分岐、
  gb.c:1467-1472 に追加）。
- `chanDigital(3)`（gb.c:1681-1689）と `apuTick` 内の出力計算（gb.c:1606-1610）は
  変更不要（LFSR 表現は維持するため）。

**(d) APU 電源 ON/OFF（`apuWrite` の `$FF26`、gb.c:1433-1446）**
- 電源 ON 時（`g.fsStep = 0` と並ぶ場所）に `ch4Counter = 0; ch4CountDown = 0;
  ch4Align = 0; ch4DmgDelay = 0; ch4BgActive = 0; ch4CntActive = 0;` を
  初期化する（SameBoy `GB_apu_init` は apu 全体を memset 0 する）。
- 電源 OFF 時の既存処理（レジスタクリア等）は触らない。ただし `ch4CntActive` は
  DAC OFF と同じ扱いで落とすこと。

### 6.4 M サイクル粒度での表現（最大の注意点）

- SameBoy の時間単位 apu_cycle は **2 T = 半 M サイクル（通常速度）** である。
  `apuTick` は 1 M サイクルに 1 回しか呼ばれないため、奇数 apu_cycle の調整は
  そのままでは表現できない。
  - 偶数 apu_cycle の量は M サイクル整数に換算できる：初回カウントダウン
    `divisor*4+6` は常に偶数（6, 10, 14, …）→ 3, 5, 7, … M サイクル。
    定常カウントダウン `divisor*4`（0 のとき 2）も偶数 → 整数 M。
    したがって **フェーズ A（初回リロードのみ）は M サイクル粒度で正確に表現できる。**
  - 奇数 apu_cycle の調整（アライメント分岐の ±1, ±3）は半 M サイクル単位であり、
    M サイクル粒度では **±0.5 M の誤差**を伴って丸めるしかない。
    Phase 5 の矩形波では `lf = (g.cycles>>1)&1`（`g.cycles` は T サイクル単位の
    カウンタ、`gb.c:1995` で `rt/2` ずつ進む）で 1 MHz 分周器の位相を近似した。
    CH4 でも同じ手が使える：`ch4Align` を apu_cycle 単位（= `g.cycles` の半分に相当）
    で保持し、`apuTick` 内で `rt/2` ずつ進める。`ch4CountDown` の残りが奇数の
    とき、減算は `apuTick` 呼び出し単位（2 apu_cycle）で行い、端数は次回に持ち越す
    形にすれば、誤差は最大 1 apu_cycle（= 0.5 M）に収まる。
  - 倍速時は 1 M サイクル = 1 apu_cycle なので、奇数調整も正確に表現できる。
    フェーズ B のアライメント調整は倍速で先に検証し、通常速度では丸め誤差を
    許容する、という進め方が現実的。
- `g.cycles` は T サイクル単位である（`tickCorePre` で `rt/2` ずつ 2 回加算され、
  1 M サイクルで +4（通常）／+2（倍速））。`ch4Align` は `g.cycles>>1` と等価な
  apu_cycle カウンタとして扱えるが、APU 電源 OFF でも `g.cycles` は進み続けるため、
  **専用の `ch4Align` を持つこと**（`g.cycles` からの導出はしない）。

### 6.5 DMG 遅延開始の扱い

- `ch4DmgDelay` は `apuTick` の CH4 ブロックの先頭で処理する。残りが 0 になった
  M サイクルで、延期していたトリガ本体（LFSR リセット＋初回カウントダウン設定＋
  音量設定＋アクティブ化）を実行する。延期中は `c->on` を立てないこと
  （SameBoy は `prepare_noise_start` ごと延期するため）。
- CGB ではこの分岐に入らない（`if (!g.cgb && (ch4Align & 3) != 0)`）。
  SameSuite は CGB モードのため、この実装の有無は SameSuite の結果に影響しない。
  DMG 実機精度のための追加分として、フェーズ A とは別に実装・検証するのがよい。

### 6.6 段階案（推奨）

- **フェーズ A（小・安全・効果が測りやすい）**：初回カウントダウンのみ実装する。
  トリガ時に `ch4CountDown = divisor*4+6` apu_cycle（= 整数 M サイクル）をセットし、
  カウンタ bit 立ち上がりで LFSR をクロックする。アライメント調整は入れない
  （`ch4Align` は保持だけして分岐には使わない）。これで `channel_4_delay` と
  `channel_4_lfsr_restart`／`_fast` の改善が見込める。`channel_4_align` と
  `channel_4_frequency_alignment` は通らないまま残る見込み。
- **フェーズ B（アライメント）**：`prepare_noise_start` の `alignment & 3` 分岐を
  移植する。奇数 apu_cycle の調整は §6.4 の丸めで実装し、倍速で先に検証する。
  `channel_4_align`／`channel_4_frequency_alignment`／
  `channel_4_equivalent_frequencies` の改善が見込める。
- **フェーズ C（任意・後回し）**：DMG 遅延開始（`ch4DmgDelay`）。DMG モードの
  テスト手段がないため、実装しても検証が難しい。SameSuite では測れない。
- **対象外**：NR43 書込グリッチ（`nr43_write`、LFSR の部分シフト等）、
  `channel_4_freq_change`（SameBoy 自身が FAIL）、shift 14/15 の「クロックなし」
  以外の NR43 周りの特殊ケース、LFSR=0x0055 の特殊ケース（フェーズ B でも任意）。

---

## 7. 決められなかった点・曖昧な点（正直な記録）

1. **初回カウントダウンの「+6」の内訳は不明。** SameBoy の `divisor*4+6` の
   「+6」が回路的に何を表すか（分周器のリセット遅延か、トリガ信号の伝播か）は
   SameBoy のソースにも説明がない。数値としては複数のテストで確認済み
   （SameBoy が SameSuite を PASS する）ため採用してよいが、根拠は「SameBoy が
   そうしている」以上のものではない。
2. **アライメント分岐の多くは経験則で、回路説明がない。** `prepare_noise_start`
   の ±1〜±4 の分岐には SameBoy 自身が「TODO: This is weird」「I have no clue
   where this number comes from」と書いているものがある。CGB-C 以下と CGB-D/E で
   分岐が分かれる箇所もあり、MusashiGB は特定リビジョンを再現していないため、
   **どのリビジョンの分岐を採用するかの選択が必要**。推奨は CGB-E（SameBoy の
   デフォルト、SameSuite が PASS するリビジョン）。CGB-C 以下の分岐は採用しない。
3. **DMG の `dmg_delayed_start` の適用条件が CGB にも及ぶかは未確認。**
   SameBoy は DMG のみに限定しているが、Pan Docs には記述がない。DMG 限定として
   実装する（SameBoy に従う）。
4. **LFSR の初期値の表現。** Pan Docs は「トリガで 0」と書くが、MusashiGB は
   反転表現で `0x7FFF` を使っている。両者は観測上等価である（§1.3）。ただし
   SameBoy の特殊ケース `lfsr=0x0055` を移植する場合は反転表現への換算
   （`0x7FAA`）が必要であり、未検証である。
5. **gb-from-scratch の独立実装と周期が合わない。** `gb-from-scratch/src/apu.c`
   の `noise_period_tc` は div0/shift0 で 64 T を返すが、Pan Docs の周波数式と
   SameBoy と MusashiGB は 8 T で一致する。gb-from-scratch 側の式は
   「524288/r（r=8）」という旧式の誤用と思われるが、**本調査では gb-from-scratch
   を正として扱っていない**。MusashiGB の `period` は正しいと判断する。
   （gb-from-scratch の実装者への確認事項として残す。）
6. **SameSuite の個別 PASS/FAIL は未実測。** Phase 5 の分類に基づく推定であり、
   RGBDS がないため本調査では ROM をビルド・実行していない（§8）。
   `channel_4_delay` の「最大 ~2 M 遅い」はプローブと期待テーブルの概算の
   突き合わせであり、確定ではない。
7. **倍速時の初回 HIGH は未実測。** プローブは通常速度のみ。倍速では
   SameBoy モデルと MusashiGB 現行モデルで M サイクル数の換算が異なる
   可能性がある（§5.3）。フェーズ A の実装後に倍速プローブで確認すること。
8. **NR43 書込グリッチの範囲が不明。** SameBoy の `nr43_write` は「非決定的で
   リビジョン・個体依存」と明言しており、完全な再現は SameBoy でもできていない。
   フェーズ対象外としたが、`channel_4_lfsr_7_15`／`channel_4_freq_change` が
   これに依存する場合は、フェーズ A/B では通らないまま残る。

---

## 8. 検証方法

### 8.1 効果確認（主）

- **SameSuite `channel_4_*` 13 本のビルドと実行。**
  - ソースは `/tmp/SameSuite`（本調査で clone 済み。`/tmp` は揮発性のため、
    実装時に再 clone すること。コミット `f15645f`）。
  - ビルドには RGBDS が必要。この VM には存在しないため、実装時に導入するか、
    親が別環境でビルドすること。ビルド方法は SameSuite の `Makefile` 参照。
  - 実行は `src/test/run` のマニフェスト外で、Phase 5 と同じく `probe_ss.c`
    形式のプローブ（`src/test/probe_ss.c` を参考に、`/tmp` に専用プローブを
    置くこと）でシリアル／画面結果を比較する。Phase 5 は `ss_results5.txt`
    に結果を残していた（現在は消滅）。
  - 期待される改善：フェーズ A で `channel_4_delay`、`channel_4_lfsr_restart`、
    `channel_4_lfsr_restart_fast` が改善。フェーズ B で `channel_4_align`、
    `channel_4_frequency_alignment`、`channel_4_equivalent_frequencies` が改善。
    `channel_4_freq_change` は SameBoy でも FAIL のため改善を期待しない。
    `channel_4_lfsr`／`lfsr15`／`lfsr_15_7`／`volume_div` は PASS を維持すること。
- **プローブによる直接確認（`/tmp/probe_ch4.c`、本調査で作成済み）。**
  - 同じプローブを実装後に再実行し、初回 PCM≠0 までの M サイクル数が
    SameSuite `channel_4_delay` の期待値に近づいたことを確認する。
  - 倍速時（`rt=2`）の初回 HIGH も追加で測定すること（§7-7）。
  - プローブは `/tmp` にあるため、再実行時に再作成が必要な場合は本ファイル
    §5.1 の方法を参照。

### 8.2 退行チェック（必須）

- **両マニフェスト 142 PASS／18 FAIL／3 判定なし、GATE PASS を維持すること。**
  特に以下は実装後に退行させてはいけない：
  - `dmg_sound/dmg_sound` PASS、`cgb_sound/cgb_sound` PASS（両マニフェスト）。
  - シングル 01〜12（DMG・CGB）すべて PASS（`03-trigger` を含む）。
  - `tests/delivery_v0711_raw_std.txt`／`delivery_v0711_raw_cgb.txt` との
    テスト単位での `diff` で退行 0 を確認すること。
- **コア自己テスト**：`src/test/test.c`（state size 274808、fuzz bad=0 等）。
  `sizeof(GB)` が 274808 のままであることを `sizeof_check` で確認すること。
- **とぶガール**：600F／3600F の描画が変わらないこと（音声は CH4 を使うため、
  600F のクレジット画面でのフリーズ・クラッシュがないことを確認）。
- **ホームブリュー互換性**：CH4 は多くのゲームで効果音に使われるため、可能なら
  `tests/homebrew_compat.md` の 8 本のうち音声ありのもの（とぶガール、Dangan GB、
  Minitris GB、Demotronic 等）でクラッシュ・無音化がないことを確認する。
  （音の正確性までは求めない。遅延は可聴域に影響しないサブミリ秒の差である。）

### 8.3 検証の限界

- SameSuite は CGB モードの PCM レジスタを使うテストのため、DMG 遅延開始
  （フェーズ C）の効果は SameSuite では測れない。DMG での検証手段はないため、
  フェーズ C は実装しても「SameBoy に従った」以上の検証ができない。
- Blargg 音テストは CH4 のサイクル単位の遅延を測定しないため、Blargg PASS は
  退行チェックにはなるが効果確認にはならない。

---

## 9. 参考資料

- `src/core/gb.c`（2952 行、md5 `71f373c95daf00d55c38966543630cc5`、CORE_VERSION "0.7.11"）
- `tests/baseline_phase4.md`（APU Phase 4：幅モード実装済み、エクストラ・レングス・クロック正しいと実測確定）
- `tests/baseline_core_phase5.md`（Phase 5：矩形波トリガ遅延＋起動抑制の SameBoy モデル、samesuite 18/76、CH4 カテゴリ C の分類）
- `tests/delivery_v0711_raw_std.txt`／`delivery_v0711_raw_cgb.txt`（ベースライン：dmg_sound／cgb_sound PASS、シングル全 PASS）
- Pan Docs `reference/pandocs-master/src/Audio.md`（「APU のティック長は倍速の影響を受けない」、トリガの一般説明）
- Pan Docs `reference/pandocs-master/src/Audio_details.md`（CH4 の LFSR アルゴリズム、「LFSR はトリガで 0」、PCM レジスタ、Obscure Behavior）
- Pan Docs `reference/pandocs-master/src/Audio_Registers.md`（`AUD4POLY` 周波数式 `262144/divider/2^shift`、shift 14/15 でクロックなし、`AUD4GO` トリガ項目）
- SameBoy `Core/apu.c`／`Core/apu.h`（`/tmp/SameBoy`、コミット `ea667ad`、2026-11-02）：
  `prepare_noise_start`（apu.c:1293-1440）、`GB_IO_NR44`（apu.c:2233-2280）、
  `GB_apu_run` のノイズ・カウンタ部（apu.c:1102-1143）、`dmg_delayed_start`
  （apu.c:960-973）、矩形波トリガ遅延（apu.c:1954-1979、比較用）
- SameSuite `apu/channel_4/*.asm`（`/tmp/SameSuite`、コミット `f15645f`）：
  `channel_4_align.asm`、`channel_4_delay.asm`、`channel_4_frequency_alignment.asm`、
  `channel_4_freq_change.asm`、`channel_4_lfsr*.asm`、`channel_4_extra_length_clocking-cgb0B.asm`、
  `channel_4_equivalent_frequencies.asm`、および `apu/README.md`（実機・SameBoy の結果）
- `gb-from-scratch/src/apu.c`（独立実装。CH4 周期の式が Pan Docs／SameBoy と合わない
  ため本調査では正としていない。§7-5 参照）
- プローブ：`/tmp/probe_ch4.c`（本調査で作成、`/tmp` は揮発性）
