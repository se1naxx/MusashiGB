# 実機ブート限定 divc +6 — 調査記録

- 日付：2026-12-04
- 調査のみ。**gb.c は一切変更していない。**build.sh 未実行、zip 未作成。
- 対象 gb.c md5：`71f373c95daf00d55c38966543630cc5`（v0.7.11、CORE_VERSION "0.7.11"）
- 前提記録：`tests/baseline_phase6_div.md`（Phase 6）、`tests/baseline_phase7.md`（Phase 7）、
  `tests/baseline_phase7_stage5.md`（Phase 7 Stage 5、LCD_ON_DOT 調査＋ +6 実験 4・5）
- 今回のプローブ：`/tmp/divc6_probe/probe_divc6.c`（一時作成。`/tmp` は揮発性のため
  再測定時は作り直すこと。ツリーは汚していない。実ブート ROM は本タスクの禁止事項
  のため取得・作成しておらず、実ブート経路の再測定はしていない。実ブートの数値は
  Phase 6 / Stage 5 の記録を引用する）

## 0. 結論（先に要約）

1. **+6 の定義**：`g.divc` に 6 を加えるオフセット。単位は **T-cycle**（divc の
   1 カウント = 4.194304 MHz クロック 1 個 = 1 T-cycle）。+6 = 6 T-cycle = 1.5 M-cycle
   であり、M サイクル粒度のコアでは「M サイクルを足す」ことでは表現できない
   サブ M サイクルの位相シフトである。
2. **Phase 7 との関係（boot_anim=0 の経路）**：**+6 は Phase 7 ですでに吸収されており、
   さらに上回られている。** Phase 7 の初期値は実ブートのハンドオフ値＋8
   （0x1828→0x1830、0xABC4→0xABCC）で、ウィンドウ中央に置かれている。+6 だけだと
   ウィンドウ下限（0x182E／0xABCA）にしか届かない。したがって boot_anim=0 経路では
   +6 は「Phase 7 の代替」としては成立するが劣る（余裕 0）、「補完」としては成立しない
   （Phase 7 の値に +6 を重ねると 0x1836／0xABD2 になり両方 FAIL — 今回プローブで確認）。
   **マニフェスト（boot_anim=0）の範囲では追加の実装は不要。**
3. **「実機ブート限定」の意味**：+6 が意味を持つのは **`boot_anim=1` かつ実ブート ROM
   実行経路（`bootMode==1`）のみ**。この経路では `emu_reset()` の `hwDivc0()` が
   破棄され（`divc=0` からブートが走る）、ハンドオフ値が 0x1828／0xABC4 になるため
   Phase 7 の吸収は及ばない。Stage 5 実験 4 で、ハンドオフ直後の `divc += 6` により
   boot_div-dmg0／dmgABCmgb が実ブート実行時に両方とも PASS することが確認済み。
   内蔵 bootStub 経路（`bootMode==2`）には適用してはならない（ハンドオフ 0xD3E4 は
   機種非依存でウィンドウ外。+6 しても 0xD3EA で FAIL のまま — 今回プローブで再確認）。
4. **期待効果**：マニフェストのスコアは **+0**（ハーネスは boot_anim=0）。
   動くのは boot_anim=1＋実ブート ROM での boot_div 2 本のみ。boot_hwio は実ブート
   ではすでに両方 PASS（Stage 5 実験 2）のため変化なし。**vblank_stat_intr-C への
   効果は見込めない**（テストが DIV を自分で 0 リセットしてから測るためハンドオフ
   divc は無関係。失敗は STAT 対 VBlank の割り込みディスパッチの約 1 M-cycle の
   ずれで、DIV 位相の問題ではない）。
5. **推奨**：精度パッケージの今回の範囲では **+6 を実装しない**（マニフェスト効果ゼロ、
   実ブート経路のみの「値だけの修正」で根本原因は不明、ウィンドウ下限ちょうどで
   余裕ゼロ）。実装する場合は §5 の条件分岐を厳守し、「実ブート経路のみの
   fudge」であることをコードコメントに明記すること。根本原因が判明して真の修正が
   入ったときは +6 を同時に除去すること（重ねると +12 になって壊れる）。

## 1. +6 の定義と単位

### 1.1 単位：T-cycle（divc 単位と同一）

- `g.divc` は 16 ビットカウンタで、4.194304 MHz クロックを数える
  （gb.c:1968 コメント「divc counts 4.19 MHz clocks: +4 per DMG M-cycle, split +2/+2」、
  `tickCorePre` gb.c:1969 と `tickCorePost` gb.c:1996 で M サイクルあたり +2 ずつ）。
- したがって **divc の 1 カウント = 1 T-cycle** であり、「+6 divc」と「+6 T-cycle」は
  同じ量である。タスク指示書の疑問点 (a) の答えは「両者は同じ」。
- +6 = 6 T-cycle = **1.5 M-cycle**。M サイクル粒度のコアでは、命令を 1.5 M-cycle
  だけ長く／短くすることはできない。+6 はカウンタへの直接のオフセットとしてのみ
  実現できるサブ M サイクル位相シフトである。
- `ioRead($FF04)`（gb.c:1695）は `g.divc >> 8` を返す。DIV の読み値は 256 T-cycle
  ごとに +1 される。+6 が DIV 読み値に影響するのは、+6 が 256 の境界を跨ぐ場合のみ
  である。boot_div のウィンドウが 4 T-cycle 幅しかないのは、読み取りの位相が
  境界のすぐ後でなければならないためである（Phase 6 §4.2）。

### 1.2 適用量と根拠となる数値

| | 実ブートのハンドオフ divc（Phase 6 §3.3） | boot_div 要求ウィンドウ（Phase 6 §4.2） | 不足 |
|---|---|---|---|
| DMG0 | 0x1828（DIV=$18、Pan Docs と一致） | [0x182E, 0x1831] | **6 T** |
| DMG ABC | 0xABC4（DIV=$AB、Pan Docs と一致） | [0xABCA, 0xABCD] | **6 T** |

- 両機種ともウィンドウ下限より正確に 6 T 低い。ランダム誤差なら両者で異なるはず
  であり、系統的なオフセットである（Phase 6 §4.3）。
- +6 を加えると 0x1828→**0x182E**、0xABC4→**0xABCA**。ともにウィンドウ下限ちょうど。
  余裕は下側 0 T、上側 3 T である。
- 比較：Phase 7 の初期値は 0x1830／0xABCC。ウィンドウ内での位置は下側から 2 T、
  上側から 1 T（ほぼ中央）。+6 より 2 T だけ余裕が大きい。

### 1.3 「6T ズレ」と +6 の関係 — +6 はそのズレの補正そのものである

- Phase 6 §4.3 の「ブート実行のどこかで 6 T-cycle（1.5 M-cycle）のずれがある」と
  Stage 5 の「boot_anim=1 の 6T オフセット」は同じ 6 T を指している。
  +6 はその 6 T のずれを数値で打ち消す補正であり、**別物ではない**。
- ただし補正であって原因の修正ではない。根本原因は不明のままである。
  有力候補だった「LCD オン直後の最初のラインのドットカウンタ状態」は、Stage 5 実験 1
  の LCD_ON_DOT スイープで仮説が反証された（どの値でも両ブートが同時にウィンドウに
  入らない。ブート ROM は LY ポーリングの待ちループで VBlank を待ち、最初のライン長の
  変化がフレーム単位まで増幅されるため、LCD_ON_DOT は位相のクリーンなノブではない）。
  他の候補（電源投入時の CPU 開始タイミングと DIV 開始のずれ、$FF50 書き込み／
  アンマップのサイクル会計の差）も未検証である（Phase 6 §4.3）。

## 2. Phase 7 の修正との関係 — 吸収済み＋上回っている（boot_anim=0 経路）

### 2.1 算術：Phase 7 = ハンドオフ値 + 8

```
DMG0:    ハンドオフ 0x1828 + 8 = 0x1830  (Phase 7 hwDivc0, gb.c:2471-2474)
DMG ABC: ハンドオフ 0xABC4 + 8 = 0xABCC  (Phase 7 hwDivc0 / 従来値)
```

- Phase 7 のコメント（gb.c:2467-2470）も「divc0=0x1830, centre of the
  boot_div-dmg0 window [0x182E, 0x1831]」と明記している。
- すなわち Phase 7 は、+6 の効果（ウィンドウ下限への到達）に **さらに +2 の
  余裕を足したもの**である。+6 がカバーする範囲は Phase 7 の値に完全に含まれる。

### 2.2 三択の判定

| 関係 | 判定 | 根拠 |
|---|---|---|
| Phase 7 の代替か | 成立するが**劣る** | boot_anim=0 で初期値をハンドオフ+6（0x182E／0xABCA）にしても boot_div は PASS する（今回プローブ C で確認）。ただしウィンドウ下限ちょうどで下側余裕 0 T。Phase 7 の中央値（下側余裕 2 T）のほうが将来の ±1 T のタイミング変化に強い |
| Phase 7 の補完か | **成立しない** | Phase 7 の値に +6 を重ねると 0x1836／0xABD2 になり、両方とも FAIL（今回プローブ C で確認。`FAIL(42)`）。「+6 を足す」操作は Phase 7 の後では有害である |
| Phase 7 と別物か | **実ブート経路では別物** | boot_anim=1＋実ブート経路では hwDivc0() が破棄される（§3 参照）ため、Phase 7 の吸収は及ばない。そこでのみ +6 は独立した意味を持つ |

### 2.3 今回のプローブによる確認（v0.7.11 の現行 gb.c、プローブ C）

boot_anim=0、ロード直後に `g.divc` を強制して boot_div を実行：

| hw | divc | 意味 | 結果 |
|---|---|---|---|
| HW_DMG0 | 0x182E | ハンドオフ+6＝ウィンドウ下限 | **PASS** |
| HW_DMG0 | 0x1830 | Phase 7 中央値（対照） | **PASS** |
| HW_DMG0 | 0x1836 | Phase 7+6（二重適用） | **FAIL(42)** |
| HW_DMG | 0xABCA | ハンドオフ+6＝ウィンドウ下限 | **PASS** |
| HW_DMG | 0xABCC | Phase 7／従来値（対照） | **PASS** |
| HW_DMG | 0xABD2 | Phase 7+6（二重適用） | **FAIL(42)** |

- 0x1836／0xABD2 の FAIL は、+6 の重ねがけが boot_div-dmg0 と
  boot_div-dmgABCmgb の 2 本を同時に壊すことを示す。マニフェスト上は
  142/18/3 → 140/20/3 の退行に相当する（v0.7.11 ベースラインでは両方 PASS）。
- なお Phase 6 の実測（B5：0x1830 PASS、ウィンドウ端 0x182E／0x1831 PASS、
  0x182C／0x1832 FAIL）と完全に整合する。

## 3. 「実機ブート限定」の意味 — 3 つの経路の区別

`emu_reset()`（gb.c:2495〜）には、見かけ上 1 本に見えて実は 3 本の経路がある。
+6 が意味を持つのはそのうち 1 本だけである。

### 3.1 経路一覧

| # | 経路 | 条件 | divc の扱い | ハンドオフ divc | +6 の効果 |
|---|---|---|---|---|---|
| 1 | boot_anim=0（ハーネス既定） | `bootAnim==0`、または `BOOT` 環境変数なしでハーネスが `emu_set_option("boot_anim", 0)`（run_testrom.c:227） | `g.divc = hwDivc0()`（gb.c:2533）。PC=$0100 に直接。bootMode=0 | 0x1830（HW_DMG0）／0xABCC（他） | **なし（有害）**。Phase 7 済み。重ねると §2.3 の通り FAIL |
| 2 | boot_anim=1＋**実ブート ROM** | `bootAnim==1` かつ `haveDmgBoot`／`haveCgbBoot`（`emu_load_bootrom` gb.c:2584 で設定。ホストは bios/ フォルダから読む main.go:818-830） | `g.divc = 0`（gb.c:2571）からブート実行。`bootMode=1`（gb.c:2568）。$FF50 書き込みで bootMode=0（gb.c:1833-1848。mode 1 ではレジスタ／PC はブート ROM 自身が設定する） | 0x1828／0xABC4（Phase 6 §3.3） | **あり**。+6 で 0x182E／0xABCA になり boot_div 両方 PASS（Stage 5 実験 4） |
| 3 | boot_anim=1＋**内蔵 bootStub** | `bootAnim==1` かつブート ROM なし | `g.divc = 0`（gb.c:2571）から stub 実行。`bootMode=2`。$FF50 書き込みでレジスタ／PC=$0100 を設定（gb.c:1834-1849） | **0xD3E4**（機種非依存。今回プローブ B で再確認。総 T 18,535,396、LY=145/dot=198） | **なし**。+6 で 0xD3EA のままウィンドウ外。boot_div は FAIL のまま（今回プローブ D で再確認） |

### 3.2 コード上の区別方法

- 経路 2 と経路 3 の区別は **`g.bootMode`**（gb.c:160：0 none、1 real boot ROM mapped、
  2 built-in logo sequence）である。`emu_reset()` 内では `real` 変数
  （gb.c:2565：`int real = g.cgb ? haveCgbBoot : haveDmgBoot;`）が同じ区別を
  すでに計算しており、`g.bootMode = real ? 1 : 2;`（gb.c:2568）と設定される。
- 経路 1 と経路 2/3 の区別は **`bootAnim`** static（gb.c:203、既定 1）と
  `emu_reset()` 内の `if (bootAnim && (real || !g.cgb || dual))`（gb.c:2567）である。
  経路 1 ではこのブロックに入らず、`g.divc = hwDivc0()`（gb.c:2533）がそのまま残る。
  経路 2/3 ではブロック内で `g.divc = 0`（gb.c:2571）に上書きされ、hwDivc0() は破棄される。
- すなわち「実機ブート経路」はコード上 **`bootAnim==1 && real==1
  （＝bootMode==1）`** と定義できる。`bootAnim==1` だけでは不十分
  （stub 経路を含む）だし、`haveDmgBoot` だけでも不十分
  （boot_anim=0 ならブート ROM はロードされても実行されない）である。
- ホスト側の既定値は `BootAnim: true, Bios: true`（config.go:46）なので、
  **bios/ フォルダにブート ROM を置いたユーザーは既定で経路 2 を通る**。
  マニフェスト（boot_anim=0）は経路 2 を一切カバーしていない。
  これが「マニフェスト +0 でも +6 が完全に無意味とは言えない」唯一の理由である。
  ただし経路 2 で boot_div が通ることの実ゲームへの恩恵はない（§4 参照）。

### 3.3 今回のプローブによる確認（プローブ A・B・D）

- A（boot_anim=0、ロード直後の divc）：HW_DMG0 → 0x1830、HW_AUTO／DMG／MGB／
  SGB／SGB2／CGB → 0xABCC。`hwDivc0()`（gb.c:2471-2474）通り。
- B（boot_anim=1、ブート ROM なし、stub ハンドオフ）：HW_DMG0／HW_DMG ともに
  divc=**0xD3E4**、総 T **18,535,396**、LY=145／dot=198／mode=1、PC=$0100。
  Stage 5 実験 5 の値と完全一致。機種によらず同一である。
- D（stub ハンドオフで divc+=6）：0xD3E4→**0xD3EA**、boot_div は両機種とも
  **FAIL(42)** のまま。stub 経路への +6 は無効であることが再確認できた。

### 3.4 CGB／SGB への一般化は未測定

- +6 の測定があるのは DMG0／DMG のみである。CGB ブート ROM（0x900）の
  ハンドオフ divc、boot_div-cgb0／cgbABCDE、boot_div-S／boot_div2-S／boot_div-A
  の要求ウィンドウはいずれも未測定で、v0.7.11 ベースラインでは全て FAIL のまま
  である。+6 を CGB／SGB 経路に一般化する根拠はない。
- 参考：boot_div-S のソースコメントによれば、SGB／SGB2 のブート ROM の長さは
  ヘッダバイト（グローバルチェックサムを含む）に依存するため、テスト ROM ごとに
  ハンドオフが変わりうる。DMG のように機種共通の +6 になるとは限らない。

## 4. boot_div-dmg0／boot_hwio-dmgABCmgb（現在 PASS）と boot_anim=1 の 6T ズレとの関係

- **boot_div-dmg0／boot_div-dmgABCmgb（v0.7.11 で PASS）は boot_anim=0 の
  成果である。** Phase 7 Stage 3 の機種別 divc0（0x1830／0xABCC）により、
  ハーネス経路でウィンドウ内に入っている。boot_anim=1 の 6T ズレとは無関係に
  PASS している。
- **boot_anim=1 の 6T ズレは、同じ 2 本のテストを実ブート実行時に FAIL させる
  別の顔である。** 実ブート ROM を実行しても（Pan Docs の DIV 値 $18／$AB は
  出るのに）boot_div は両方とも FAIL する（Phase 6 §4.3、Stage 5 実験 1
  ベースライン再現）。+6 はこの顔に対する補正である。
- **boot_hwio-dmgABCmgb（v0.7.11 で PASS）は +6 と無関係である。**
  boot_hwio は DIV の「値」（256 T 幅）を問うだけで位相を問わないため、6 T の
  ずれは値の中に吸収される（Phase 6 §4.3 末尾）。実ブート実行時も
  boot_hwio-dmg0／dmgABCmgb は両方とも PASS する（Stage 5 実験 2）。
  +6 を適用しても boot_hwio の合否は変わらない。
- **boot_hwio-dmg0（v0.7.11 で FAIL）は +6 では動かない。** ブロッカーは
  $FF41（STAT）／$FF44（LY）の PPU 位相であり（Phase 7 Stage 4）、
  機種別初期 PPU 位相（Stage 5 実験 3）が別途必要である。DIV 位相とは別課題。

## 5. 具体的なコード変更案（実装する場合のみ）

**前提：§0 の推奨は「実装しない」である。** 以下は、親が実ブート経路の
boot_div 修正をあえて行うと判断した場合の、条件を間違えないための設計書である。
`sizeof(GB)` への影響はない（定数 6 のみ。新フィールド不要。`reserved[]` も不要）。

### 5.1 候補 1（推奨）：リセット時に `divc = 6` からブートを開始する

場所：`emu_reset()` 内のブートシーケンスブロック（gb.c:2565-2571 付近）。

```c
/* 現行コード（gb.c:2567-2571） */
if (bootAnim && (real || !g.cgb || dual)) {
    g.bootMode = real ? 1 : 2;
    ...
    g.divc = 0;
```

変更案（概念）：

```c
    /* 実ブート ROM 経路のみ divc +6（Phase 6/Stage 5 の 6T オフセットの補正）。
       bootMode==2（内蔵 bootStub）には適用しない。boot_anim=0 の経路は
       ここに入らないため hwDivc0() には影響しない。 */
    g.divc = (real ? 6 : 0);
```

- 利点：ブート実行中のすべての `divc` 増加が通常の tick 経路（`divChange` 付き）
  を通るため、TIMA／APU フレームシーケンサのエッジがスキップされる心配がない。
  ブート ROM は実行中に DIV を読まないため（Stage 5 §5 の記録による）、
  開始時の +6 はハンドオフ時の +6 と等価になる。
- 前提の注意：**「ブート ROM は実行中に DIV を読まない／タイマー割り込みを
  使わない」という前提は Stage 5 の記録によるもので、今回の調査では
  実ブート ROM を扱っていないため再確認していない。** 実装前にブート ROM ソース
  での確認が望ましい（DMG ブート ROM は LY ポーリングとロゴスクロールが中心で、
  DIV／TIMA を使う経路は見当たらない、というのが Stage 5 の判断である）。

### 5.2 候補 2：$FF50 書き込み時（ハンドオフ直後）に `divc += 6` する

場所：`ioWrite` の `$FF50` ハンドラ（gb.c:1833-1848 付近）。

```c
/* 現行コード（gb.c:1833-1846） */
if (g.bootMode && v) {
    if (g.bootMode == 2) {
        /* built-in sequence done: ... */
        ...
        g.sp = 0xFFFE; g.pc = 0x0100;
    }
    g.bootMode = 0;
}
```

変更案（概念）：

```c
if (g.bootMode && v) {
    if (g.bootMode == 1) {
        /* 実ブート ROM 経路のみ divc +6（6T オフセットの補正）。
           bootMode==2（stub）には適用しない。 */
        uint16_t old = g.divc;
        g.divc = (uint16_t)(g.divc + 6);
        divChange(old, g.divc); /* エッジの取りこぼし防止のため必須 */
    }
    if (g.bootMode == 2) {
        ...
    }
    g.bootMode = 0;
}
```

- 利点：ブート実行中の DIV 位相には一切触れない（ブート ROM の動作への
  影響ゼロ）。ハンドオフ後の状態だけを調整する、最も保守的な位置である。
- 注意：`divChange(old, g.divc)` の呼び出しが必須である。直接 `g.divc += 6`
  だけだと、+6 が TAC ビット／フレームシーケンサビット（`divChange` gb.c:1645
  参照：TACB ビットの立下りで `incTima()`、0x1000／0x2000 の立下りで
  `frameSeq()`）の立下りを跨いだ場合に TIMA 増加／フレームシーケンスが
  1 回スキップされる。ハンドオフ値 0x1828→0x182E／0xABC4→0xABCA では
  境界を跨がないため実害はないが、将来のハンドオフ値の変化に備えて
  `divChange` 経由にすること。
- 注意 2：$FF50 の書き込みは M サイクルの途中（tickPre +2 の後・tickPost +2 の前）
  で処理される。+6 はその M サイクル内のカウンタ値に加わるだけで、PPU／CPU の
  タイミングには影響しない。

### 5.3 候補 3（やってはならない例）：`hwDivc0()` に +6 を足す

```c
/* NG 例：Phase 7 の値に重ねると壊れる */
static uint16_t hwDivc0(void) {
    if (hwSelect == HW_DMG0) return 0x1830 + 6; /* 0x1836 → boot_div-dmg0 FAIL */
    return 0xABCC + 6;                          /* 0xABD2 → boot_div-dmgABCmgb FAIL */
}
```

- §2.3 のプローブで両方 FAIL を確認済み。絶対にこの形で実装しないこと。
- 同様に、経路の区別なしに `emu_reset()` の `g.divc = 0` を `g.divc = 6` に
  変えるだけでは、stub 経路にも +6 が入る（無害だが無意味。§3.3 D 参照）。
  `real` による条件分岐が必須である。

### 5.4 条件分岐の候補とリスク評価

| 適用条件 | 対象経路 | リスク |
|---|---|---|
| `bootMode==1` のみ（候補 1・2） | 実ブート経路のみ | **最も安全**。マニフェスト（boot_anim=0）・stub 経路に影響なし。CGB 実ブートのハンドオフが未測定のため、CGB への適用は別途測定が必要（DMG のみに限定するか、CGB も同じ +6 かは未決定 — §7 参照） |
| `bootAnim==1` のみ（bootMode の区別なし） | 実ブート＋stub | stub にも +6 が入る。boot_div は変わらず FAIL（§3.3 D）で実害はないが、「直した」ことにならないうえに全ゲームのブート直後 DIV 位相が 6 T ずれる。採用しないこと |
| 無条件（`hwDivc0()+6` や `emu_reset` 直後の `divc+=6`） | 全経路 | **マニフェスト退行**。boot_div 2 本が FAIL に戻る（§2.3）。採用しないこと |
| `hwSelect==HW_DMG0/HW_DMG` のみ | 機種で区別 | +6 は両機種で同じ量であり機種による区別は不要。かえって HW_AUTO 時の実ブート（既定）に適用されなくなる。採用しないこと |

## 6. 期待される効果とその根拠

| 対象 | 期待される変化 | 根拠 |
|---|---|---|
| boot_div-dmg0（boot_anim=1＋実ブート） | FAIL → PASS | Stage 5 実験 4 でプローブ確認済み（0x1828→0x182E、0xABC4→0xABCA、両方 PASS） |
| boot_div-dmgABCmgb（boot_anim=1＋実ブート） | FAIL → PASS | 同上 |
| 両マニフェスト（boot_anim=0） | **変化なし（+0）** | ハーネスは boot_anim=0 で経路 1 を通る。+6 の適用条件（bootMode==1）に当たらない |
| boot_hwio-dmg0／dmgABCmgb（実ブート） | 変化なし（すでに PASS） | Stage 5 実験 2。DIV の値だけを問うテストは 6 T のずれを吸収する |
| boot_hwio-dmg0（boot_anim=0） | 変化なし（FAIL のまま） | ブロッカーは PPU 位相（$FF41／LY）。別課題（機種別初期 PPU 位相） |
| vblank_stat_intr-C | **変化なし（FAIL のまま）** | 下記参照 |
| 実ゲーム | 変化なし（実質） | 商用ゲームはブート直後の DIV 位相（256 T 幅のうち 6 T）に依存しない。+6 は DIV 読み値の境界を跨ぐ場合にのみ 1 カウントの違いを生む |

### 6.1 vblank_stat_intr-C に効果がない理由（2 重の根拠）

1. **テストが DIV を自分でリセットする。** `misc/ppu/vblank_stat_intr-C.s` は
   各ラウンドの計測開始直前に `ldh (<DIV), a` で DIV に書き込む
   （同ソース 72・102・135・165 行目付近）。gb.c:1762 の通り、$FF04 への
   書き込みは書き込み値によらず `g.divc = 0` にする。したがってブート時の
   divc オフセットは計測開始前に消去され、測定値に一切影響しない。
2. **失敗の原因が DIV 位相ではない。** このテストは VBlank 割り込みと
   LY=144 の STAT Mode 2 割り込みの間のサイクル数を DIV をストップウォッチ
   として測るもので、期待値との差は E=$01（約 1 M-cycle＝4 T の
   STAT 対 VBlank のディスパッチのずれ）である。divc のオフセットは
   PPU の LY／dot／mode のタイミングや STAT 割り込みの発生時刻を動かさない
   ため、このずれを解消できない。Stage 5 §8 でも「LCD_ON_DOT 経由の解消は不可」
   とされ、T-cycle 単位のコア側トレースが必要と記録されている。
   （設計書 §4.2 の「約 1M のずれは LCD オン直後のライン長・モード遷移の
   2T〜4T ずれが原因の可能性」という言及は仮説であり、Stage 5 で LCD_ON_DOT
   経由の道は閉じている。+6 とは別の未解決項目である。）

### 6.2 boot_anim=1 の 6T ズレへの効果

- +6 は boot_anim=1 の 6T ズレの**数値的な補正そのもの**である（§1.3）。
  実ブート経路で boot_div が通るようになる、という意味では「解消」する。
- しかし根本原因は不明のままなので、「6T ズレを解消した」とは言えない。
  正確には「6T ズレの影響を boot_div の判定から隠した」である。
  将来、真の原因（電源投入時の開始タイミングや $FF50 の会計など）が判明して
  修正された場合、+6 は **同時に除去しなければならない**。除去し忘れると
  +12 T のずれになり、boot_div は再び FAIL する（ウィンドウ上限を 8 T 超える）。
  実装する場合はこの結合をコードコメントと TODO.md に明記すること。

## 7. リスク

### 7.1 現在 PASS のテストを壊さないための条件

- **絶対条件：boot_anim=0 経路（`hwDivc0()` の値）に +6 を足さないこと。**
  0x1836／0xABD2 は両方とも FAIL（§2.3）。マニフェストで 2 本の退行になる。
- **絶対条件：stub 経路（bootMode==2）に適用しないこと。** 効果はないが、
  「実機ブート限定」の条件を曖昧にすると、将来の CGB stub や SGB stub の
  ハンドオフ値の議論と混線する。
- **ウィンドウ下限ちょうどであることの脆弱性。** +6 は下側余裕 0 T で着地する。
  将来、ブート実行タイミングに ±1 T でも変化を与える修正（CPU 命令タイミング、
  PPU、LCD_ON_DOT、$FF50 の会計など）が入ると、ハンドオフが 0x1827 以下に
  なって再び FAIL する。Phase 7 の中央値（下側余裕 2 T）と比べて脆い。
  したがって +6 を実装するなら、boot_div（実ブート）の回帰測定を
  「ブート実行タイミングに触れる変更」のたびに行う必要がある。
  （ただし現状、実ブート ROM を使う回帰測定はハーネスに存在しない。
  ハーネスは boot_anim=0 固定である。実ブート経路の回帰は手動プローブに頼る
  ことになり、測定の仕組み自体が未整備である。）

### 7.2 適用条件を間違えた場合の帰結

| 間違い | 帰結 |
|---|---|
| `hwDivc0()+6`（Phase 7 に重ねる） | boot_div-dmg0／dmgABCmgb が FAIL に戻る。マニフェスト 2 本退行（142→140 相当） |
| 無条件の `divc+=6`（全経路） | 同上＋ stub 経路の全ゲームのブート直後 DIV 位相が 6 T ずれる（実害はほぼないが無意味） |
| `bootAnim==1` のみ（stub 含む） | マニフェストへの影響なし。stub の boot_div は FAIL のまま。害はほぼないが「直した」ことにならない |
| CGB／SGB に無条件で一般化 | ハンドオフ値・ウィンドウとも未測定のため、効果不明。CGB の boot_div-cgb0／cgbABCDE は現在 FAIL のままであり、+6 が改善するか悪化させるかは測定なしには分からない |

### 7.3 その他のリスク

- **根本原因不明の fudge であること。** 設計書 §4.2 項目 3 も「これは『値だけの
  修正』であり、Phase 6 で『値だけの修正』が通らないことが確認されているため、
  慎重に検討する」と警告している（ただし Phase 6 §4.4 の「値だけの修正が通らない」
  とは、DMG0 の位相を無視して下位バイトだけ 0xCC にした修正のことで、+6 のような
  位相を合わせるオフセットとは別物である。混同しないこと）。
- **タイマー／APU への波及（小さいがゼロではない）。** divc は DIV 読みのほか、
  TAC（`divChange` gb.c:1645：TACB ビットの立下りで TIMA 増加）と APU フレーム
  シーケンサ（0x1000／0x2000 ビットの立下りで `frameSeq()`）の駆動にも使われる。
  +6 はこれらのエッジ時刻を最大 6 T ずらす。ブート直後の 1 回だけのずれであり、
  ゲームへの実害はほぼないが、候補 2 で実装する場合は `divChange` 経由が必須
  （§5.2）。候補 1 では tick 経路を通るため問題ない。
- **将来の真の修正との二重計上。** §6.2 参照。除去忘れは boot_div の再 FAIL を招く。

## 8. 決められなかった点

1. **6T ズレの根本原因。** LCD_ON_DOT 仮説は Stage 5 で反証された。残る候補
   （電源投入時の CPU 開始タイミング、$FF50 の会計、最初のラインのドットカウンタ
   状態）は未検証。T-cycle 精度の調査が必要であり、M サイクル粒度のコアの
   範囲を超える可能性がある（TODO.md の「T-cycle 位相オフセット（アプローチ A）」
   の項目に関連）。
2. **ブート ROM が実行中に DIV／タイマーを使うかどうか。** 候補 1（リセット時
   `divc=6`）の等価性の前提。Stage 5 の記録では「ブート ROM は実行中に DIV を
   読まない」とされているが、今回の調査では実ブート ROM を扱っていないため
   再確認していない。実装前にブート ROM ソースでの確認が必要。
3. **CGB／SGB／AGB のハンドオフ値とウィンドウ。** DMG0／DMG 以外は未測定。
   +6 を DMG 以外に適用してよいかは決められない。CGB ブート ROM（0x900）の
   ハンドオフ divc の測定が別途必要。
4. **+6 を実装する価値の判断。** マニフェスト効果はゼロで、恩恵を受けるのは
   boot_anim=1＋実ブート ROM という構成で boot_div を走らせる場合のみである。
   実ゲームへの効果はない。判断に委ねる（本調査の推奨は「実装しない」）。
5. **実ブート経路の回帰測定の仕組み。** ハーネスは boot_anim=0 固定で、
   実ブート経路の boot_div を継続的に測定する仕組みがない。+6 を実装するなら
   測定方法（実ブート ROM の用意・プローブの常設化）も別途決める必要がある。

## 9. 測定ログ（今回のプローブ）

プローブ：`/tmp/divc6_probe/probe_divc6.c`（gb.c を include して直接 `g.divc` 等を読む。
gb.c 無変更、md5 `71f373c95daf00d55c38966543630cc5`）。

```
A. boot_anim=0, divc right after emu_load_rom (boot_div-dmg0):
   hw=0 divc=0xABCC / hw=1 divc=0x1830 / hw=2..6 divc=0xABCC (pc=$0100, bootMode=0)
B. boot_anim=1, no boot ROM (bootMode=2 stub) handoff:
   hw=1 handoff divc=0xD3E4 DIV=$D3 cycles=18535396 ly=145 dot=198 mode=1 pc=$0100
   hw=2 handoff divc=0xD3E4 (同一。総 T・LY/dot も同一)
D. stub handoff divc+=6: 0xD3E4 -> 0xD3EA, boot_div verdict FAIL(42) (両機種)
C. boot_anim=0, forced divc then boot_div:
   hw=1 0x182E (handoff+6) PASS / 0x1830 (Phase7) PASS / 0x1836 (Phase7+6) FAIL(42)
   hw=2 0xABCA (handoff+6) PASS / 0xABCC (Phase7) PASS / 0xABD2 (Phase7+6) FAIL(42)
```

## 10. 参考資料

- `tests/baseline_phase6_div.md`（Phase 6。ウィンドウ導出、実ブート測定、6T の発見）
- `tests/baseline_phase7.md`（Phase 7。Stage 3 の機種別 divc0、Stage 5 の要約）
- `tests/baseline_phase7_stage5.md`（Phase 7 Stage 5。実験 1 LCD_ON_DOT スイープ、
  実験 2 実ブートでの boot_hwio PASS、実験 4 ハンドオフ +6 で boot_div 両方 PASS、
  実験 5 stub ハンドオフ 0xD3E4）
- `tests/phase7_design.md` §4.2（手法②の調査計画。項目 3 に +6 の代替案が
  「ブート開始時の divc に +6 のオフセット」として記載されている）
- gb.c：`hwDivc0()` gb.c:2471-2474、`emu_reset()` gb.c:2495-2582
  （`g.divc = hwDivc0()` gb.c:2533、`g.divc = 0` gb.c:2571）、
  `$FF50` ハンドラ gb.c:1833-1848、`emu_load_bootrom` gb.c:2584-2589、
  `divChange` gb.c:1645、`ioRead($FF04)` gb.c:1695、`$FF04` 書き込み gb.c:1762、
  `tickCorePre/Post` gb.c:1969／1996、`bootAnim` gb.c:203
- ホスト：`src/host/config.go:46`（BootAnim: true, Bios: true）、
  `src/host/main.go:818-830`（loadBootROMs、bios/ フォルダ）、
  `src/test/run_testrom.c:227`（`BOOT` 環境変数がなければ boot_anim=0）
- Mooneye ソース：`acceptance/boot_div-dmg0.s`、`acceptance/boot_div-dmgABCmgb.s`
  （`acceptance/boot_div-S.s` は SGB のブート長がヘッダ依存である旨のコメントあり）、
  `misc/ppu/vblank_stat_intr-C.s`（DIV をストップウォッチとして使う。計測前に
  `ldh (<DIV), a` で 0 リセット）
- ベースライン：`tests/delivery_v0711_raw_std.txt`／`delivery_v0711_raw_cgb.txt`
  （142/18/3。boot_div-dmg0／dmgABCmgb・boot_hwio-dmgABCmgb・boot_hwio-S は PASS。
  boot_div-A／S／cgb0／cgbABCDE／div2-S、boot_hwio-C／dmg0、vblank_stat_intr-C は FAIL）
