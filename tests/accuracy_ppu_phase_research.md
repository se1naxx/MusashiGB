# 精度パッケージ調査 (2) 機種別 PPU 初期フェーズ

- 日付：2026-12-04
- 対象ツリー：`~/workspace/musashigb/`、gb.c md5 `71f373c95daf00d55c38966543630cc5`、CORE_VERSION "0.7.11"、ベースライン両マニフェスト 142/18/3 GATE PASS
- **コードは変更していない（調査・プローブのみ）。** プローブは `/tmp/ppu_phase_probe/` に置いた（`probe_ppu_phase.c`、`probe_dump.c` とバイナリ）。ツリーは汚していない。
- 前提：Core Phase 7（`tests/baseline_phase7.md`、`tests/baseline_phase7_stage5.md`、`tests/phase7_design.md`）、Phase 6 DIV 調査（`tests/baseline_phase6_div.md`）を読んだうえでの調査。

## 0. 結論（要約）

- 現行 `emu_reset()` の PPU 初期値は **全機種共通で LY=0 / dot=0 / mode=2**（gb.c:2537）。プローブで HW_AUTO〜HW_CGB の全 7 値について確認済み（§1）。
- 決められる機種別フェーズは **HW_DMG0 と HW_DMG / HW_MGB のみ**。HW_SGB / HW_SGB2 / HW_CGB は証拠がなく「不明」のまま残す（§2）。
- **HW_DMG0 → LY=145 / dot=94 / mode=1** が決定。根拠は三重：(i) Pan Docs の LY=$91（145）、(ii) Stage 5 の実ブート実行ハンドオフ測定 (145/94/1)、(iii) 今回のプローブで導出した合格ウィンドウ（LY は 145 が唯一解、dot は [92,264)）に測定値 94 が入ること。boot_hwio-dmg0 の $FF41 ブロッカーはこれで解消する見込み（Stage 5 実験 3 でプローブ確認済み）。
- **HW_DMG / HW_MGB → LY=153 / dot=398 / mode=1（暫定）**。Stage 5 の実ブート実行ハンドオフ測定が根拠。ただし Pan Docs は LY=$00 / STAT=$85（153 ライン目の LY 早期リセット）を記録しており、両者は **58T しか違わない**（§2.3）。どちらも boot_hwio-dmgABCmgb は PASS する（現行 (0,0,2) も PASS）。DMG への適用はテスト上は不要で、忠実性のためだけの変更になる。
- **boot_anim=1 の 6T ズレはこの項目では直らない**（リセット位相は boot_anim=0 経路だけのもの。6T はブート実行そのもののタイミング誤差）。**vblank_stat_intr-C も直らない**（CGB の位相が決められないため変更なし。仮に決まっても 4T オーダーの失敗にライン単位の位相を当てるのは宝くじになる）。
- 期待スコア：両マニフェスト 142/18/3 → **143/17/3**（boot_hwio-dmg0 のみ改善、他は不変の見込み）。HW_AUTO は (0,0,2) のままにするため、デフォルト動作は完全に不変。
- 最大のリスクはマニフェスト外：明示的に HW_DMG0 / HW_DMG を選んだとき全ゲームの最初のフレームが VBlank 途中から始まる（とぶガール等の md5 再測定が必要）。マニフェスト内の退行リスクはほぼ boot_hwio-dmgABCmgb の 1 本に限定される（§5）。

## 1. 現行 `emu_reset()` の PPU 初期値（行番号付き）

### 1.1 該当コード（gb.c、v0.7.11）

| 場所 | 内容 |
|---|---|
| gb.c:92–94 | `#define LCD_ON_DOT 4`（LCD オン直後の最初のラインは 452 ドット） |
| gb.c:126–127 | GB 構造体：`uint8_t ... ly, lyc, ...`、`int mode, dot, statLine, winLine, wyTrig, m3len, skipFrame;`（`ly` は uint8_t、`dot`・`mode` は int） |
| gb.c:183 | `reserved[1024 - 8 * sizeof(int) - 12 - sizeof(uint16_t)]`（新フィールドが必要ならここ。**本項目では新フィールドは不要**。下記 §3 参照） |
| gb.c:219–236 | `static int hwSelect = 0;`（g の外。`emu_set_option("hardware", N)`、gb.c:2719–2730、keys[5] の 5 本目） |
| gb.c:2456–2493 | 機種別ヘルパー：`hwJoypSel()`（2456）、`hwDivc0()`（2471）、`hwPlaysBootSound()`（2480）。いずれも `hwSelect` を読む static 関数で、g の外に置く流儀 |
| gb.c:2495 | `EXPORT void emu_reset(void)` |
| gb.c:2533–2534 | `g.divc = hwDivc0(); g.IF = 0x01;` / `g.joypSel = hwJoypSel();`（機種別なのは DIV・JOYP のみ） |
| **gb.c:2537** | **`g.ly = 0; g.dot = 0; g.mode = 2; g.statLine = 1; g.m3len = 172;`** |
| gb.c:2538 | `g.lycCoinc = 4; /* LY=0 == LYC=0 at reset */` |
| gb.c:2536 | `g.lcdc = 0x91; g.stat = 0x00; g.bgp = 0xFC; ...`（LCD はオン、STAT 割り込み要因は全オフ） |
| gb.c:2566–2582 | boot_anim=1 のブートシーケンスブロック：`g.lcdc = 0; g.mode = 0; ... g.divc = 0;`（**ly/dot には触らない**。`g.bootMode = 1 or 2` を立てる） |
| gb.c:1785–1801 | LCD オフ→オン（ioWrite $FF40）：`g.ly = 0; g.dot = LCD_ON_DOT; ... g.mode = 0; g.lcdOnFirst = 1;`（LCD オンはリセットとは別経路で LY=0/dot=4 にリセットされる） |
| gb.c:1259–1340 | `ppuDot()`：dot>=456 で LY 進み、LY=144 で mode=1、LY>153 で LY=0・`lineStart()`（mode=2）。**153 ライン目の LY 早期リセット（§2.3）はモデル化されていない** |

### 1.2 プローブ実測：全機種共通であることの確認

プローブ `/tmp/ppu_phase_probe/probe_ppu_phase.c`（gb.c を直接 include し、`emu_set_option("hardware", hw)` → `emu_load_rom` → 直後に `g.ly/g.dot/g.mode` 等を読む。`boot_anim=0` に設定）。DMG ヘッダ ROM（boot_hwio-dmg0.gb）での結果：

```
RESET dmg-hdr hw=0 cgb=0 ly=0 dot=0 mode=2 lcdc=$91 stat=$00 lycCoinc=$04 divc=$ABCC IF=$01 joypSel=$30 lcdOnFirst=0 m3len=172 statLine=1
RESET dmg-hdr hw=1 cgb=0 ly=0 dot=0 mode=2 ... divc=$1830 ... joypSel=$00 ...
RESET dmg-hdr hw=2 cgb=0 ly=0 dot=0 mode=2 ... divc=$ABCC ... joypSel=$00 ...
RESET dmg-hdr hw=3 cgb=0 ly=0 dot=0 mode=2 ... divc=$ABCC ... joypSel=$00 ...
RESET dmg-hdr hw=4 cgb=0 ly=0 dot=0 mode=2 ... divc=$ABCC ... joypSel=$30 ...
RESET dmg-hdr hw=5 cgb=0 ly=0 dot=0 mode=2 ... divc=$ABCC ... joypSel=$30 ...
RESET dmg-hdr hw=6 cgb=0 ly=0 dot=0 mode=2 ... divc=$ABCC ... joypSel=$30 ...
```

CGB ヘッダ ROM（boot_hwio-C.gb）でも hw=0〜6 すべて `ly=0 dot=0 mode=2`（cgb フラグと divc だけが hw に応じて変わる）。

**確認：PPU 初期値 (LY/dot/mode/lcdc/stat/lycCoinc/statLine/m3len/lcdOnFirst) は機種によらず完全に共通。機種別なのは divc（HW_DMG0 のみ 0x1830）と joypSel のみ。** すなわち「`emu_reset()` は全機種で同じ初期状態」というタスクの前提は正しい。

### 1.3 読み取り時点の実測：なぜ $FF41 で止まるのか（今回のプローブ）

同じプローブで、`LD A,(HL)`（opcode $7E）の実行直前に HL=$FF41 / $FF44 である瞬間を検出し、実行前の LY/dot/mode と読んだ値を記録した（boot_anim=0、ハーネスと同じ hw 選択）：

```
SCAN dmg0   hw=1 reset ly=0 dot=0 mode=2 divc=$1830 cycles=0
dmg0   ev41 #1 cycles=4548 ly=9 dot=444 mode=0 read=$80   <- 期待 $83、ここで FAIL（serial BBBBBB）
SCAN dmgABC hw=2 reset ly=0 dot=0 mode=2 divc=$ABCC cycles=0
dmgABC ev41 #1 cycles=4548 ly=9 dot=444 mode=0 read=$80   <- 期待 $80、PASS
dmgABC ev44 #1 cycles=4752 ly=10 dot=192 mode=3 read=$0A  <- 期待 $0A、PASS
```

- 両テストとも $FF41 読み取りは**リセットからちょうど 4548T 後**、$FF44 読み取りは **4752T 後**（204T = 3 レジスタ分の走査）。読み取り経路が同一のため、両テストの読み取り時点の (LY, dot, mode) はリセット位相だけで決まる。
- 現行リセット (0,0,2) では読み取り時は LY=9 / dot=444 / mode=0（STAT=$80）。dmgABC の期待 ($80, LY=$0A) には一致するが、dmg0 の期待 (STAT=$83 = mode 3、LY=$01) には一致しない。**これが boot_hwio-dmg0 の $FF41 ブロッカーの機構である。**

## 2. 機種別の初期フェーズ表

### 2.1 表

| 機種 | LY | dot | mode | 状態 | 根拠 |
|---|---|---|---|---|---|
| HW_DMG0 | **145** | **94** | **1** | **決定** | Pan Docs LY=$91（§2.2）＋ Stage 5 実ブート実行ハンドオフ測定 (145/94/1) ＋ 合格ウィンドウの唯一解（§2.4） |
| HW_DMG | **153** | **398** | **1** | **暫定** | Stage 5 実ブート実行ハンドオフ測定 (153/398/1)。ただし Pan Docs は LY=$00 / STAT=$85 で、58T の食い違いあり（§2.3）。どちらもテストは PASS する |
| HW_MGB | **153** | **398** | **1** | **暫定**（DMG と同一） | MGB のブート ROM は DMG と 1 バイトしか違わない（$FF50 への書き込み値 $01→$FF。Pan Docs Power-Up Sequence）。DIV・LY・STAT の Pan Docs 値は DMG と同一 |
| HW_SGB | — | — | — | **不明** | Pan Docs は ??（ブート時間がヘッダ依存）。boot_hwio-S は STAT/LY をマスクしており制約なし（§2.5） |
| HW_SGB2 | — | — | — | **不明** | SGB と同一の理由（Pan Docs ??、テストも同一マスク） |
| HW_CGB | — | — | — | **不明** | Pan Docs は ??（ブート時間がヘッダ＋パレット選択依存）。boot_hwio-C は STAT/LY をマスクしており制約なし（§2.5） |
| HW_AUTO | 0 | 0 | 2 | **現行維持（変更しない）** | 後方互換。AUTO 時のデフォルト動作は完全に不変にする（Phase 7 の決定と同じ方針） |

付随する初期値（位相と一緒に設定しなければならないもの）：

| 項目 | DMG0 / DMG / MGB の場合 | 現行 (0,0,2) の場合 | 備考 |
|---|---|---|---|
| `g.lycCoinc` | **0**（LY≠0＝LYC=0 なので不一致） | 4 | gb.c:2538 は `LY=0 == LYC=0` を前提に 4 を直書きしている。位相を変えるなら `(g.ly == g.lyc) ? 4 : 0` にすること |
| `g.statLine` | **1 のまま**（変更しない） | 1 | STAT 要因は全オフ（stat=0）なので updateStat() の line は 0。statLine=1 は「ゲームが後で STAT 要因を有効にしたときの最初のエッジを抑制する」ためのプリセット。ここで updateStat() を呼んではならない（statLine が 0 になり、最初の STAT エッジ挙動が変わる） |
| `g.lcdOnFirst` | **0 のまま** | 0 | リセットは LCD オンイベントではない。最初のラインの Mode 2 スキップは LCD オン時のみのもの |
| `g.m3len` | 172 のまま | 172 | 変更なし |
| `g.IF` | 0x01 のまま | 0x01 | VBlank IF セット。Pan Docs の IF=$E1 の下位ビットと一致（上位ビットは ioRead のマスクで 1 になる） |
| `g.stat` | 0x00 のまま | 0x00 | STAT 割り込み要因は全オフ。読み取り値は `0x80 | lycCoinc | mode` で決まる |

### 2.2 Pan Docs のハンドオフ値（Power-Up Sequence、「Console state after boot ROM hand-off」）

Pan Docs `src/Power_Up_Sequence.md` のハードウェアレジスタ表（PC=$0100 時点、Mooneye boot_hwio + 追加テストによる）：

| レジスタ | DMG0 | DMG / MGB | SGB / SGB2 | CGB / AGB |
|---|---|---|---|---|
| DIV ($FF04) | $18 | $AB | ?? | ?? |
| STAT ($FF41) | **$81** | **$85** | ?? | ?? |
| LY ($FF44) | **$91 (=145)** | **$00** | ?? | ?? |
| JOYP / NR52 | $CF / $F1 | $CF / $F1 | $C7 or $CF / $F0 | $C7 or $CF / $F1 |

- STAT の解釈：$81 = mode 1（VBlank）＋ 一致なし（bit2=0）。LY=145・LYC=0 と整合する。$85 = mode 1 ＋ 一致あり（bit2=1）。LY=0・LYC=0 と整合する。
- **DMG0 は Pan Docs と Stage 5 測定が完全に一致する（LY=145）。DMG は食い違う（Pan Docs LY=0 に対し Stage 5 測定は LY=153）。** 次節で調停する。
- Mooneye の期待値テーブル（テストが実際に読む値。読み取りは $0100 から約 10.5 ライン後、§1.3 の 4548T/4752T に対応）：

| テスト | $FF40 行（$FF40 LCDC, $FF41 STAT, $FF42 SCY, $FF43 SCX, $FF44 LY, …） | 備考 |
|---|---|---|
| boot_hwio-dmg0 | mask `%11111101`、STAT=**$83**、LY=**$01** | `acceptance/boot_hwio-dmg0.s` |
| boot_hwio-dmgABCmgb | mask `%11111101`、STAT=**$80**、LY=**$0A** | `acceptance/boot_hwio-dmgABCmgb.s` |
| boot_hwio-S | mask `%00110101`（LCDC・STAT・LY を**スキップ**）、LY は比較しない | `acceptance/boot_hwio-S.s` |
| boot_hwio-C | mask `%00110101`（同上） | `misc/boot_hwio-C.s` |

### 2.3 DMG の 58T の食い違いの調停（Pan Docs LY=0 vs Stage 5 測定 LY=153/dot=398）

- Stage 5 の測定（`tests/baseline_phase7_stage5.md` §2–§4）：実ブート ROM（dmg.bin、SHA256 照合済み）をコアで実行し、PC=$0100 かつ bootMode=0 になった瞬間を記録。dmg0: LY=145/dot=94/mode=1、dmg: LY=153/dot=398/mode=1。boot_anim=0 でリセット位相をこのハンドオフ値で上書きすると boot_hwio-dmg0 / dmgABCmgb が両方とも PASS（対照実験：誤った位相では FAIL）。
- Pan Docs の DMG 値 LY=$00 / STAT=$85 は、「153 ライン目の LY 早期リセット」で説明できる。Pan Docs `src/STAT.md`：「line 153 lasts for the usual 456 dots, but LY starts reporting $00 only a few dots into it」、`src/Rendering.md`：「LY is reset to 0 early shortly after that line begins, even though VBlank lasts until the end of the line」、`src/Interrupt_Sources.md`：「an LY=LYC interrupt with LYC=0 is requested shortly after line 153 begins」。すなわち実機では、ライン 153 の最初の数ドットで LY が 153→0 に戻るが mode は 1（VBlank）のままライン末まで続く。**LY=0 かつ mode=1（STAT=$85）という組み合わせは、この数ドットの窓でのみ観測される。**
- 計算：Stage 5 測定の (153, 398) から **58T 進むと (LY=0, dot=0)** になる（398+58=456 でライン繰り上がり）。つまり Pan Docs の LY=0 は、Stage 5 の測定点から 58T 後（＝ライン 153 の LY 早期リセット直後）とぴったり一致する。両者は「58T の PPU 位相誤差」を挟んで同じ位相を指している。
- この 58T は、boot_div の 6T オフセット（Phase 6 §4.3：実ブートのハンドオフ divc がウィンドウ下限より正確に 6T 低い）と同じ**ブート実行の T-cycle 位相誤差の家族**だが、別物である。6T はブート総時間の誤差として DIV（mod 65536）に現れたもの。58T は（総時間 − LCD オン時刻）の誤差として PPU 位相（mod 70224）に現れたもの。LCD オン時刻の誤差（LCD_ON_DOT=4 の当否を含む）が両者の差（約 52T）を説明しうるが、実機との比較なしには特定できない。LCD_ON_DOT スイープでは 6T は吸収できなかったことが Stage 5 で実測済み。
- **注意：MusashiGB の PPU モデルは 153 ライン目の LY 早期リセット自体を実装していない**（`ppuDot()` は dot=456 で LY を 153→0 にし `lineStart()` で mode=2 にする。LY=0 かつ mode=1 という状態は、リセット時の初期値としてしか表現できない）。したがって Pan Docs 通りの DMG ハンドオフを完全に再現するには、位相表とは別にこの quirk のモデル化が必要になる。本項目の範囲外として記録する。
- 結論：DMG の位相は (153,398,1) を暫定の第一候補とし、Pan Docs リテラルな代替案 (0,0,1)（LY=0・mode=1・dot≈0、「数ドット」のため dot は推定）を併記する。**両方とも boot_hwio-dmgABCmgb は PASS する**（(0,0,1) は読み取り時点の LY/dot が現行 (0,0,2) と同一になるため、§1.3 の実測がそのまま PASS を裏付ける）。DMG への位相適用はテスト上は不要で、忠実性のためだけの変更である（§4）。

### 2.4 合格ウィンドウの導出（今回のプローブによる裏付け）

§1.3 の実測（$FF41 読み取りはリセットから 4548T 後、$FF44 読み取りは 4752T 後）から、リセット位相 (LY0, dot0) が満たすべき条件を導出する。mode 3 は dot ∈ [80, 80+m3len=252)、mode 0 は dot ∈ [252, 456)、mode 2 は dot ∈ [0, 80)。4548T = 9 ライン (4104T) + 444T、4752T = 10 ライン (4560T) + 192T。

- **dmg0**（STAT=$83 = mode 3、LY=$01 が必要）：
  - dot0 < 12 の場合：$FF41 読み取り時の dot = dot0+444 ≥ 444 → mode 0。不可。
  - 12 ≤ dot0 < 264 の場合：$FF44 読み取り時の LY = LY0+10 ≡ 1 (mod 154) → **LY0=145**。$FF41 読み取り時の dot = dot0−12 ∈ [80,252) → **dot0 ∈ [92,264)**。
  - dot0 ≥ 264 の場合：$FF44 の LY = LY0+11 ≡ 1 → LY0=144 だが、$FF41 の dot = dot0−12 ≥ 252 → mode 0。不可。
  - **唯一解：LY0=145、dot0 ∈ [92,264)。** Stage 5 測定の dot=94 はこの窓に入る（下端から 2 ドットの余裕しかない。§5 R3 参照）。
- **dmgABCmgb**（STAT=$80 = mode 0、LY=$0A が必要）：
  - **(LY0=0, dot0 ∈ [0,12))** または **(LY0=153, dot0 ∈ [264,456))** の二つの領域が合格する。現行 (0,0) は前者、Stage 5 測定 (153,398) は後者（下端から 134 ドット、上端から 58 ドットの余裕）。
  - すなわち Mooneye テストだけでは DMG のハンドオフ位相を一意に決められない（1 フレームの不定性がある）。(153,398) の根拠はテストではなく Stage 5 の実ブート実行測定である。

### 2.5 SGB / SGB2 / CGB が「不明」である理由

- **Pan Docs の表が ??**：「Since this boot ROM's duration depends on the header's contents, a general answer can't be given」（SGB）／「depends on the header's contents (and the player's inputs in compatibility mode)」（CGB）。単一の値は存在しない。
  - SGB：ブート ROM はヘッダ全体を SNES BIOS へパケット転送する。セット bit の転送はリセット bit より 1 サイクル速いため、ブート時間はヘッダ内容に依存する。さらにパケットごとに 4 VBlank 待ちが入る。
  - CGB：ブート ROM は互換パレット選択のためにユーザーのボタン入力を待ちうる（選択するたびにアニメーション終了が 30 フレーム延びる）。DMG 互換モードでも同様。したがってハンドオフ位相はヘッダ＋入力次第で大きく変わる。
- **テストも制約しない**：boot_hwio-S / boot_hwio-C は $FF40 行のマスク `%00110101` で LCDC・STAT・LY を比較対象外にしている（§2.2 の表）。boot_div-S / boot_div2-S / boot_div-cgb0 / boot_div-cgbABCDE は DIV の位相だけを問う（LY は問わない）。boot_regs-sgb/sgb2 は CPU レジスタだけを問う。
- **実ブート実行による測定値も本ツリーの記録に存在しない**：Stage 5 で測定されたのは DMG0 / DMG のみ。SGB/CGB ブート ROM の実行測定は行われていない（本タスクでも実ブート ROM を実行して調べることはしない方針のため、新規に測定しない）。
- よって SGB/SGB2/CGB の位相は **決めない**。現行 (0,0,2) のまま残す。将来、実ブート実行でハンドオフ三つ組 (LY, dot, divc) が測定できたときに初めて値を入れられる。

## 3. 具体的なコード変更案（親の実装用）

### 3.1 方針

- `hwJoypSel()` / `hwDivc0()` / `hwPlaysBootSound()`（gb.c:2456–2493）と同じ流儀：**g の外の static ヘルパー**で、配置は `emu_reset()`（gb.c:2495）の直前。**`sizeof(GB)=274808` は変わらない。`reserved[]` の切り出しは不要。** 位相はリセット時の既定値であり、ゲームの状態ではないため、state save/load（.gs1）にも影響しない（`hwSelect` と同じ扱い）。
- 変更箇所は **`emu_reset()` 内の 2 か所だけ**：(i) gb.c:2537 付近の初期値設定、(ii) boot_anim=1 ブロックの後に置くガード。**boot_anim=1 経路（実ブート ROM / 内蔵 bootStub が走る場合）は一切変更しない。**

### 3.2 変更案（概念コード）

```c
/* Per-hardware PPU phase at $0100 (LY/dot/mode). The boot ROM hands off
 * mid-VBlank on DMG0/DMG/MGB (LY=145/153); the reset state must reproduce
 * that phase so boot_hwio reads STAT/LY correctly. HW_AUTO keeps the
 * current (0,0,2) for backward compatibility. SGB/SGB2/CGB have no
 * evidence (Pan Docs "??", boot_hwio masks STAT/LY) and keep (0,0,2). */
static void hwPpuPhase(uint8_t *ly, int *dot, int *mode) {
    switch (hwSelect) {
    case HW_DMG0:
        *ly = 145; *dot = 94; *mode = 1;
        return;
    case HW_DMG:
    case HW_MGB:
        *ly = 153; *dot = 398; *mode = 1;
        return;
    default: /* HW_AUTO, HW_SGB, HW_SGB2, HW_CGB */
        *ly = 0; *dot = 0; *mode = 2;
        return;
    }
}
```

`emu_reset()` 内（gb.c:2537 付近、現行コード）：

```c
g.ly = 0; g.dot = 0; g.mode = 2; g.statLine = 1; g.m3len = 172;
g.lycCoinc = 4; /* LY=0 == LYC=0 at reset */
```

↓（置き換え案。boot ブロックの**後**に置く。理由は §3.3）：

```c
g.ly = 0; g.dot = 0; g.mode = 2; g.statLine = 1; g.m3len = 172;
g.lycCoinc = 4; /* LY=0 == LYC=0 at reset */
/* ... (既存の LCDC・APU 初期値・CH1 トリガは変更なし) ... */
/* power-on boot sequence (既存ブロック。変更なし) */
if (bootAnim && (real || !g.cgb || dual)) {
    /* ... 既存通り ... */
}
/* No boot code ran (boot_anim=0, or no boot ROM for this mode):
   $0100 state is the post-boot handoff state, so reproduce the
   per-hardware PPU phase. When boot code ran, the handoff phase
   emerges from execution; do not override it. */
if (g.bootMode == 0) {
    hwPpuPhase(&g.ly, &g.dot, &g.mode);
    g.lycCoinc = (g.ly == g.lyc) ? 4 : 0;
}
```

### 3.3 なぜ `g.bootMode == 0` ガードが必要か

- boot_anim=1 ブロックは `g.lcdc = 0; g.mode = 0; ... g.divc = 0;` とするが **`g.ly` / `g.dot` には触らない**（gb.c:2571）。もし位相をブロックの前に適用すると、ブート実行開始時の LY/dot が 145/94 になってしまう。LCD オフ中は `ppuTickN()` が何もしないため大半は無害だが、ブートコードが LCD オン前に LY を読めば誤った値を返す（実機の電源投入直後・LCD オフ時の LY は 0）。ブートブロックの後に `g.bootMode == 0` でガードすれば、boot_anim=1 経路は現行とバイト単位で同一に保てる。
- `g.bootMode` は memset で 0 になり、ブートブロックが走った場合のみ 1（実ブート ROM）または 2（内蔵 bootStub）になる。ガード条件として十分である。
- **してはならないこと**：位相適用時に `updateStat()` を呼ぶこと（stat=0 なので line=0 になり、`g.statLine` が 1→0 に変わって最初の STAT エッジ挙動が変わる）。`g.statLine = 1` はそのまま残す。`g.lcdOnFirst`（0 のまま）、`g.skipFrame`（0 のまま）、`g.m3len`（172 のまま）も触らない。

### 3.4 HW_AUTO の場合の扱い

- `hwPpuPhase()` の default（HW_AUTO を含む）は現行値 (0,0,2) を返す。**HW_AUTO 選択時（＝デフォルトのユーザー体験、及びマニフェストの AUTO 行）は何も変わらない。** 変更が効くのは `emu_set_option("hardware", N)` で HW_DMG0 / HW_DMG / HW_MGB を明示的に選択した場合だけである。
- ハーネスは既に機種を明示選択している（`src/test/run_testrom.c` の `hw_for_test()`：boot_hwio-dmg0 / boot_div-dmg0 → HW_DMG0、boot_hwio-dmgABCmgb / boot_div-dmgABCmgb → HW_DMG）。したがってハーネス側の変更は不要。

### 3.5 最小変更オプション（親の判断用）

- **オプション A（推奨・忠実性重視）**：DMG0 (145,94,1) ＋ DMG/MGB (153,398,1) の両方を適用する。
- **オプション B（最小変更）**：DMG0 (145,94,1) のみを適用し、DMG/MGB は (0,0,2) のままにする。boot_hwio-dmgABCmgb は現行でも PASS しており、DMG の位相はテスト上は不要だからである。DMG の 58T の不確かさ（§2.3）を抱えたまま広げるより、確実な DMG0 だけを先に進める考え方。
- どちらでもマニフェストのスコア見込みは同じ（§4）。違いは「HW_DMG/HW_MGB を選んだユーザーの最初のフレームが実機準拠かどうか」だけである。

## 4. 期待される効果

### 4.1 boot_hwio-dmg0 の $FF41（本項目の主対象）— 動く見込みが高い

- 機構は §1.3 と §2.4 で確定している：読み取り時点はリセットから 4548T/4752T 後で固定され、リセット位相 (145,94) はその時点を LY=1/dot=82/mode=3（STAT=$83）と LY=1（LY=$01）に置く。Stage 5 実験 3 で、boot_anim=0 でリセット位相をハンドオフ値で上書きすると boot_hwio-dmg0 が **PASS** になることがプローブ確認済み（誤った位相では FAIL、という否定的対照実験つき）。
- 期待スコア：両マニフェスト 142/18/3 → **143/17/3**（boot_hwio-dmg0 のみ +1）。CGB マニフェストでも boot_hwio-dmg0 は HW_DMG0 選択で走るため同じく +1。
- boot_hwio-dmgABCmgb は PASS のまま（現行 (0,0,2) でも PASS、(153,398,1) でも Stage 5 で PASS 確認済み）。

### 4.2 boot_anim=1 の 6T ズレ — 動かない（期待効果なし）

- 6T ズレは**ブート実行そのもの**のタイミング誤差である（Phase 6 §4.3：実ブート ROM のハンドオフ divc が両機種ともウィンドウ下限より正確に 6T 低い）。リセット位相は boot_anim=0 経路の初期値であり、boot_anim=1 では §3.3 のガードにより一切適用されない。したがって 6T には影響しない。
- LCD_ON_DOT スイープで 6T を吸収できないことは Stage 5 実験 1 で実測済み（設計 §4.2 の仮説は反証された。ブート ROM は LY ポーリングの待ちループで VBlank を待つため、最初のライン長の変化がフレーム単位まで増幅される）。6T の解消には、T-cycle 単位のブート実行トレース（M サイクル粒度のコアの範囲外）か、Stage 5 実験 4 の divc +6 オフセット（実ブート経路のみ、未実装の検証済み候補）が必要であり、いずれも本項目の範囲外である。
- 付記：§2.3 の 58T（PPU 位相の食い違い）も同じ家族の未解決誤差だが、6T とは別物である（DIV に現れる総時間誤差 vs PPU 位相に現れる LCD オン時刻込みの誤差）。混同しないこと。

### 4.3 vblank_stat_intr-C（E=$01）— 動かない（期待効果なし）

- テストの内容（`misc/ppu/vblank_stat_intr-C.s`）：CGB 専用。STAT mode 2 割り込みを有効にし、VBlank 割り込みと STAT 割り込み（LY=144）の発火時刻の差を DIV 読み取りで測る。CGB では STAT が VBlank より 1 サイクル早く発火することが期待される（DMG 版 -GS では同時）。現状は round4（E）の DIV が期待 $00 に対し $01（約 1 M-cycle＝4T オーダーのズレ）。
- 本項目で CGB の位相は決められない（§2.5）ため、**CGB のリセット状態は変更なし**。したがってこのテストへの影響はゼロである。
- 仮に将来 CGB のハンドオフ三つ組が測定できたとしても、ライン単位の位相変更は PPU-DIV 相対位相を (ΔLY×456＋Δdot) mod 256 だけずらす。4T オーダーの失敗に対して 456T 刻みの変更を当てるのは宝くじであり、方向も予測できない。Stage 5 §8 の結論通り、根本原因の特定には T-cycle 単位のコア側トレースが必要である（LCD_ON_DOT 経由の解消は不可と判明済み）。
- なおこのテストは LCD を一度も切り替えない（LCD オンはリセット時のまま）。リセット位相が PPU-DIV 相対位相を決める、という意味では位相の影響を受けるテストではあるが、与えるべき値が存在しないため本項目では手が出ない。

### 4.4 その他のテストへの波及（期待効果なし）

- boot_div-dmg0 / boot_div-dmgABCmgb：DIV だけを問うテストで、LY/dot は読まない。リセット位相の変更は DIV（divc）に影響しないため、合否は変わらない（両方とも現行 PASS のまま）。
- boot_div-S / boot_div2-S / boot_div-cgb0 / boot_div-cgbABCDE / boot_div-A：同上（DIV のみ）。SGB/CGB の DIV 位相は本項目の範囲外。
- boot_regs-*：CPU レジスタだけを問うテストで、PPU 位相は読まない。合否は変わらない（boot_regs-dmg0 / boot_regs-mgb は CPU レジスタの不一致で FAIL のまま。§6 参照）。

## 5. リスク

### 5.1 現在 PASS のテストが退行しうるもの

| テスト | 退行リスク | 根拠・備考 |
|---|---|---|
| boot_hwio-dmgABCmgb（現在 PASS） | **低〜中。実装時に必ず再測定すること** | (153,398,1) は Stage 5 で PASS 確認済みだが、合格領域は (153,[264,456))（§2.4）。実装がこの領域を外すと FAIL になる。オプション B（DMG は変更しない）を選べばリスクはゼロになる |
| boot_hwio-S（現在 PASS） | なし | STAT/LY をマスクしており、SGB の位相は変更しない（不明のため現行維持） |
| boot_hwio-C（現在 FAIL） | なし（FAIL のまま） | 同上。CGB の位相は変更しない |
| dump_boot_hwio（現在 PASS） | なし | $FF00–$FF7F をダンプするが、判定はシリアルに出るフィボナッチ・バイト（03 05 08 0D 15 22）による。プローブで確認：11F 実行後の serialLen=6、内容は fib そのもの。ダンプ内容は判定に使われない（ダンプ値は分岐に入らない）ため、位相変更で判定は変わらない。ダンプされる STAT/LY のバイト自体は変わる |
| vblank_stat_intr-GS（現在 PASS） | なし | DMG 版。ハーネスでは HW_AUTO で走るためリセット位相は不変。毎ラウンド VBlank 割り込みに同期するため、仮に位相が変わってもフレーム内測定には影響しない |
| Mealybug 24/24・dmg-acid2（マニフェスト内、画像判定） | なし（マニフェスト上） | ハーネスでは HW_AUTO で走るためリセット位相は不変。ただし HW_DMG0/HW_DMG を明示選択して走らせた場合は別（§5.2） |
| boot_div-dmg0 / dmgABCmgb（現在 PASS） | なし | DIV のみ。§4.4 参照 |
| boot_regs-sgb/sgb2（現在 PASS） | なし | CPU レジスタのみ。SGB の位相は変更しない |

### 5.2 マニフェスト外のリスク（本項目で最大のもの）

- **明示的に HW_DMG0 / HW_DMG / HW_MGB を選んだとき、全ゲームの最初のフレームが VBlank 途中（LY=145/153）から始まる。** 現行は LY=0 から始まる。定常状態ではゲームは VBlank 割り込みに同期するため動作は変わらないはずだが、最初のフレームだけは「9 ライン分の VBlank の残り＋新しいフレーム」という部分フレームになる。
  - 影響を受けうる測定：とぶガールの 600F/3600F md5（ハーネスは固定 T-cycle 数＝フレーム数を回すため、ゲーム側の VBlank カウントが 599/600 でずれてキャプチャが 1 ゲームフレームずれる可能性がある）、NIRVANA / GB TIMING TORTURE rev8/rev9 の画面比較、Mealybug の HW_DMG0/HW_DMG 明示選択時の実行。
  - **HW_AUTO（デフォルト）では何も変わらない**ため、通常のユーザー体験・マニフェスト・とぶガール既定測定には影響しない。実装時の再測定は、(a) 両マニフェスト、(b) HW_DMG0/HW_DMG 明示選択時のとぶガール md5、(c) HW_DMG0/HW_DMG 明示選択時の Mealybug 24/24、の 3 点を行うこと。
- **dmg0 の dot 窓の下端がタイト**：合格窓は dot ∈ [92,264) で、測定値 94 は下端から 2 ドットしか余裕がない（§2.4）。将来、`rd()` の T-phase やテスト ROM プロローグの命令タイミングが 2 ドット以上変わると、dmg0 は再び FAIL になる。この 2 ドットの余裕のなさは、真のハンドオフ dot が 94 より大きい（例：§2.3 の 58T ずれが DMG0 にもあれば真値は ~152）可能性を示唆しているが、測定がないため 94 を採用するしかない。記録として残す。

### 5.3 実装上の罠（§3.3 の再掲）

- `g.bootMode == 0` ガードなしに位相を適用すると、boot_anim=1 経路のブート実行開始時 LY/dot が変わる（現在は memset 由来の 0/0）。実ブート ROM・内蔵 bootStub のハンドオフ測定が変わるため、必ずガードすること。
- 位相適用時に `updateStat()` を呼ばないこと（`g.statLine` が 1→0 になる）。`g.lycCoinc` は `(g.ly == g.lyc) ? 4 : 0` で設定し直すこと（gb.c:2538 の直書き 4 は LY=0 前提）。
- 内蔵 bootStub のハンドオフ（Stage 5 実験 5：LY=145/dot=198、divc=0xD3E4）は bootStub 自体の近似によるもので、リセット位相とは無関係である。混同しないこと。

## 6. 決められなかった点

1. **DMG のハンドオフ位相の 58T の食い違い**（§2.3）：(153,398,1)（Stage 5 の実ブート実行測定）と (0,0,1)（Pan Docs リテラル。153 ライン目の LY 早期リセット直後）のどちらが真値か。両方とも boot_hwio-dmgABCmgb は PASS する。真値を決めるには実機のハンドオフ直後の LY/dot/mode の実測（T-cycle 単位のトレース）が必要で、ブート ROM を同梱しない方針のもとでは本 VM では得られない。暫定で (153,398,1) を第一候補とした（このエミュレータのタイミングモデル内で検証済みだから）。
2. **SGB / SGB2 の位相**：Pan Docs ??、テストは STAT/LY をマスク、実ブート実行測定なし。ヘッダ依存のため単一値が存在しない可能性が高い（パケット転送の bit 依存タイミング＋ 4 VBlank 待ち／パケット）。ヘッダごとの値を決める枠組み自体がない。
3. **CGB の位相**：同上。さらにパレット選択による 30 フレーム単位の遅延が入るため、ハンドオフ位相は入力依存でもある。CGB の divc（boot_div-cgb0/cgbABCDE の DIV 位相）も未解決のまま。
4. **DMG0 の真のハンドオフ dot**：合格窓 [92,264) のどこでもテストは通る。Stage 5 測定の 94 を採用したが、真値が 94 であることのハードウェア側の裏付けはない（Pan Docs は dot を与えない）。下端から 2 ドットの余裕しかない点は §5.2 の通り。
5. **153 ライン目の LY 早期リセットのモデル化**：実機ではライン 153 の最初の数ドットで LY が 0 に戻るが mode は 1 のままである。MusashiGB はこの quirk をモデル化していない（LY=0 と mode=1 の同時成立がありえない実装になっている）。DMG ハンドオフの完全な再現にはこの quirk の実装が別途必要。本項目の範囲外。
6. **DMG/MGB への位相適用の要否**（オプション A vs B、§3.5）：テスト上は不要で忠実性のためだけの変更。親エージェントの判断に委ねる。
7. **boot_regs-dmg0 / boot_regs-mgb の FAIL**：PPU 位相とは別の問題（CPU レジスタ）。DMG0 は B=$FF/E=$C1/H=$84/L=$03/F=0、MGB は A=$FF が Pan Docs の期待値だが、現行 `emu_reset()` は DMG 値（B=0/E=$D8/H=$01/L=$4D/A=$01/F=$B0）を全 DMG ファミリーに使っている。`hwBootRegs()` は SGB/SGB2 専用。本項目では扱わない（調査担当の範囲外）。将来の別項目として、機種別ブートレジスタ（DMG0/MGB）の対応が考えられる。

## 7. 参考資料

- `tests/baseline_phase7.md`（Stage 4：$FF41 ブロッカーの発見、Stage 5：機種別初期 PPU 位相のプローブ確認）
- `tests/baseline_phase7_stage5.md`（実験 1：LCD_ON_DOT スイープと 6T、実験 2：実ブート ROM での boot_hwio 両 PASS、実験 3：機種別初期 PPU 位相、実験 4：divc +6、実験 5：bootStub、§8：vblank_stat_intr-C）
- `tests/phase7_design.md`（§1.5：LCD オン直後の最初のライン、§3：機種別初期値テーブル、§4.2：LCD_ON_DOT 調査計画）
- `tests/baseline_phase6_div.md`（§3.3：DMG0 ブートは DMG より 1,404,004 T-cycle 長い、§4.2：boot_div ウィンドウ [0x182E,0x1831]/[0xABCA,0xABCD]、§4.3：6T オフセット）
- Pan Docs `src/Power_Up_Sequence.md`（ハンドオフ時のレジスタ表、9 種のブート ROM、SGB/CGB ブートの説明）、`src/STAT.md`（ライン 153 の LY 早期リセット）、`src/Rendering.md`（ライン 153 の注記、モード長）、`src/Interrupt_Sources.md`（LYC=0 割り込みがライン 153 開始直後に来ること）
- Mooneye ソース：`acceptance/boot_hwio-dmg0.s`、`acceptance/boot_hwio-dmgABCmgb.s`、`acceptance/boot_hwio-S.s`、`misc/boot_hwio-C.s`、`misc/ppu/vblank_stat_intr-C.s`、`acceptance/ppu/vblank_stat_intr-GS.s`、`utils/dump_boot_hwio.s`、`common/lib/quit_dump_mem.s`
- ベースライン：`tests/delivery_v0711_raw_std.txt` / `delivery_v0711_raw_cgb.txt`（142/18/3、boot_hwio-dmg0 FAIL、boot_hwio-dmgABCmgb PASS、vblank_stat_intr-C FAIL）
- プローブ：`/tmp/ppu_phase_probe/probe_ppu_phase.c`（リセット状態＋ $FF41/$FF44 読み取り時点の実測）、`/tmp/ppu_phase_probe/probe_dump.c`（dump_boot_hwio の判定機構の確認）。いずれも gb.c を直接 include する方式で、ツリーは変更していない。
