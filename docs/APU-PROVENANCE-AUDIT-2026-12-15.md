# Puppy143 APU出所付与監査（2026-12-15）

リコ指示: 出所未記録部分は必ずソースを見つけて付与し、スコアが下がっても
問題ない。一次資料で直接付与できない項目でも使える資料は全て使ってよいが、
出所と独立性は分けて記録する。コントローラ/UI/ランブルは対象外。
APU HOLD維持。実機測定・測定ROM作成なし。push/PR/マージなし。
対象: `muse/musashigb-puppy143-2026-12-15` 先頭 `872a380`（143/264）。
隔離worktreeで作業し、この文書と `src/core/gb.c` の変更をコミットする。

## 資料の格付け（独立性を二重に数えない）

- **P（一次資料寄り）**: Pan Docs Audio Registers / Hardware Registers /
  Power-Up Sequence。ただしPan Docs自体は実機測定・ブートROM解析等の集約で
  完全独立ではない。Audio Details章はSameBoy作者出典のため**非独立**として
  根拠に数えない（同趣旨の字面があっても二重裏付けにしない）。
- **W（測定記録）**: gbdev wiki「Gameboy sound hardware」。検証機種
  （DMG-CPU-03/05/06、MGB-LCPU-01、CGB-CPU-02/04/05）明記の実機測定ノート。
  To Doに未確定が明記された項目は未確定のまま扱う。
- **O（公式）**: 公式Programming Manual。意図された動作のみで、サイクル単位
  タイミング・frame sequencer step表・A1相当記述はない（既存記録で確認済み）。
  「sound circuitは倍速にならない」「DIV/TIMAは倍速」のみ使う。
- **未理解**: どの資料にも字面がない。字面置換（素朴値）は導出値ではない。
- 開いていない: 他エミュレータ実装（SameBoy等）、CartReader、
  GBxCart/insideGadgets、WriteBoy、sanni投稿。既存コメント中の言及は
  分類対象として読んだだけで根拠にしていない。

出典URL:
- https://gbdev.io/pandocs/Audio_Registers.html
- https://gbdev.gg8.se/wiki/index.php?title=Gameboy_sound_hardware&oldid=125
- Pan Docs Hardware Registers / Power-Up Sequence（PCM12/34、初期値表）

## 今回コードを変えた項目（字面へ寄せた／死んだ借用を除去）

| # | 項目 | 変更 | 出所・独立性 | 未理解として残る部分 |
|---|---|---|---|---|
| C1 | envelope A1 +1 | trigger時 `fsStep==7` なら envTimer+1 | W Obscure Behavior。P Audio Details同趣旨は非独立で数えない | enableがlevelか抑制か、pace0合成（8+1=9とした）、原点W/E/M1/Pと交絡 |
| C2 | 矩形波trigger低2ビット | timer再装填時に残量mod4を保持 | W Obscure Behavior「low two bits NOT modified」 | 着地位相φ、off中のtimer凍結（現行はon時のみ進行）との合成 |
| C3 | CH3波形破壊窓・破壊元 | `timer<=2`・`(pos+1)>>1` を廃止し、同サイクルfetch・現在バイト `pos>>1` へ | 破壊パターンはW、注意喚起はP。窓の正確さはW To Doで未確定 | 実窓幅、読み/書き差、M-cycle量子化との分離 |
| C4 | WAVE_OFF_MIN=3 / WAVE_TRIG_WIN=2 | define削除 | 出所なし（GBEmu時代） | — |
| C5 | 死んだ借用分岐 | E2b chSupp bit2分岐、Phase5/H3 lf・dly、CH4 didStep代入を除去。フィールドはレイアウト保持のため残置し死蔵と明記 | 借用モデルは独立証明にしない | フィールド自体の出所は借用由来（動作に効かない） |

## 出所を付与した項目（コード変更なし、コメント付与）

| 領域 | 項目 | 出所 |
|---|---|---|
| CH1/2 | 周期 `(2048-f)*4`、1MHz格子、8step、duty比率 | P AUD1LOW、W Square Wave |
| CH1/2 | duty波形位相表 DUTY | W Square Wave表（Pは比率のみ） |
| CH1 | sweep式・overflowでoff・pace再読・pace0即時無効 | P NR10 |
| CH1 | sweep trigger手順（shadow/timer/enable/即時計算） | W Frequency Sweep |
| CH1 | negate解除でoff（negUsed） | W Obscure Behavior |
| CH1/2/4 | envelope pace・方向・初期音量、pace0無効、DAC条件 | P NRx2 |
| CH1/2/4 | envelope/sweepタイマ period0=8 | W Obscure Behavior（F4/F5既存） |
| 全ch | length 64/256、NRx1即時再装填、満了でoff | W Length Counter、P |
| 全ch | extra length clocking（次step述語） | W Obscure Behavior。CGB-02変種は未実装と明記 |
| 全ch | trigger手順一式、DAC offでも手順後にoff | W Trigger Event、P各NRx4 |
| CH3 | 周期 `(2048-f)*2`、2MHz、pos0・バッファ非補充、初回index1 | P NR33/NR34/Wave RAM、W Wave Channel |
| CH3 | volCode shift（0/100/50/25%） | P NR32、W表（code0はshift4相当を0出力で実装） |
| CH3 | 波形RAMアクセス（DMG同サイクル、CGB現在バイト、他は$FF/無効） | P Wave RAM（F2既存）。AGB扱いは未実装 |
| CH3 | CGB波形RAM初期値 00FF繰り返し | W Power Control（F3既存） |
| CH4 | 周期式・div0=0.5・shift14/15停止 | P NR43（divisor表はWと一致） |
| CH4 | LFSR骨格・幅モードbit6・出力反転・trigger全1 | W Noise Channel |
| DIV-APU | DIV bit4（倍速bit5）立ち下がり512Hz | P、O（音声非倍速＋DIV倍速から必然） |
| DIV-APU | step表 length/sweep/envelope相対位相 | W Frame Sequencer |
| DIV-APU | ON時次step0、dutyリセット、CH3バッファ0 | W Power Control（原点の数え方は未理解） |
| 電源 | OFFでレジスタ消去・波形RAM/DIV-APU不変、DMG length保持・OFF中書込可、CGB lengthはON時0 | P NR52、W Power Control/Differences |
| 読み戻し | AMASK表、NR52 $70、$FF27-2F=$FF | W Register Reading |
| PCM | $FF76/77 nibble順・CGB・読取専用 | P Hardware Registers。互換モード可読性は一次資料なし |
| DAC | 0→-1、15→+1、off→0 | W Channel DAC。最終ピン極性は未理解 |
| HPF | 係数0.999958/0.998943、レート換算、全DAC OFFで保持 | W Mixer（F8既存） |
| NR50/51 | pan、音量0-7を1-8として扱う、never mute | P NR50/NR51。線形/8・VIN無視はホスト/アナログ選択 |
| 初期値 | NR50=$77、NR51=$F3、NR52=$F1/$F0 | P Power-Up Sequence表 |
| 初回duty | 電源投入後初回triggerの初stepを0として再生 | W Obscure Behavior（F6既存）。範囲（NR52 ONごと）は未理解 |
| NRx2 | on中書込はretrigger要、キャッシュ更新停止 | P NR12（F7既存）。ゾンビ規則は機種差で未理解 |

## 未理解として残した項目（字面置換・素朴値・ホスト設計を分ける）

### 位相原点・評価量子化（本丸、264行に直接効く）
- apuTickはM-cycle一括（通常4T/倍速2T）。書き込みはtickPre後（M-cycle
  前半終わり）に着地する規約。格子（矩形1MHz/CH3 2MHz/DIV-APU 512Hz）の
  絶対位相φ、読みと書きの着地差、frameSeqとapuTickの同M-cycle順序は
  資料にない。F1（CH3+6除去）・F2（窓3除去）の喪失15/2行はこの補償と
  分離できていない（既存RESULT/CANNOT）。
- DIV-APU ON時原点W/E/M1/P、OFF中step進行、速度切替瞬間のエッジ生成、
  STOP中（DIV凍結・APU進行）のframe sequencer凍結は、DIV由来という
  前提からの推論であって字面ではない。
- duty書込の即時反映（pendDuty==duty）、freq書込が次サンプルから効く形は
  PのDELAY注記と整合するが、着地ドットは未理解。
- CH4 trigger位相・分周器リセット範囲（W To Do明記）、NR43書込即時性、
  幅モード切替時のLFSR扱い・lockup条件集合。
- sweep shift/方向の即時性、pace0→非0の再装填有無、period0切替の
  余分クロック（W To Do）。
- envelope上下限到達後の自動更新停止フラグとNRx2書込の相互作用、
  ゾンビ規則の機種差（DMGはWが「crazy」と明記、CGB-05も別）。
- チャンネルoff中（length満了/DAC off/電源off）の各タイマ・duty・LFSR
  進行有無。現行はon時のみ周波数タイマ進行、frameSeq系はpower時のみ
  全ch進行という素朴形で、W「各ユニットは常時動いている」とは未照合。

### 初期値・リセット範囲
- DMG波形RAM初期値（個体差、Wは1個体例のみ。入れていない）。
- init表の副作用: Pan Docs初期値表の読み値をapuWriteで流し込むため、
  length/duty/freq等の内部状態は読み値からの派生であり実機内部値の
  主張ではない。aregs上書き（$BF等）も読み戻し整合のための細工。
- ブートチャイムtrigger後のduty位相（CGB dutyPos=0は素朴値）、
  bootAnim経路でaregsだけ消して内部状態が残る形。
- 電源OFF→ONで残る内部状態の列挙（vol/envTimer/timer/shadow/pos/LFSR等）。
  現行はレジスタ消去の再帰書込＋dutyPos/sample/fsStepリセットのみ。
- lfsr初期値$7FFFを全chに入れる形（CH4以外は無意味）、timer/vol等の0初期値。

### アナログ・ホスト設計（264行外、実機機構と主張しない）
- DAC最終ピン極性、ミキサー抵抗比、NR50実効利得曲線、VIN利得・無視、
  DAC OFFフェード時定数（現行即時0）、SGB HPF係数・SGBクロック差。
- popReduction既定OFFは聴感判断（リコ決定事項）、/4・24000・クランプ・
  sampleAcc平均化・放出位相・バッファ溢れ破棄はホスト設計。
- hpfChargeのexp近似・キャッシュ初期値0.996は実装都合。

### 機種リビジョン差（単一モデルで名乗れない）
- CGB-02 extra length変種、ゾンビ規則（CGB-02/04・CGB-05・DMG）、
  波形アクセス/破壊（DMG/MGB系 vs CGB系は実装、AGB・SGBは未実装）、
  HPF係数（DMG vs MGB/CGBのみ）、PCM互換モード可読性。

## 測定

測定層: 公式判定のheadless再現（harness.c + manifest.tsv 264行）。
公式ハーネス自体ではない。基準はPuppy143統合版143/264
（strict140/261、PASS140/FAIL121/INFO3）。
単独感度は合算しない。

| 版 | official | strict | 獲得 | 喪失 | 判定フレーム変化 |
|---|---|---|---|---|---|
| 基準 Puppy143 | 143/264 | 140/261 | — | — | — |
| C1+C2+C3同時（C4/C5は死蔵除去） | 143/264 | 140/261 | 0 | 0 | 0 |
| C1単独（A1 +1） | 143/264 | 140/261 | 0 | 0 | 0 |
| C2単独（低2ビット保持） | 143/264 | 140/261 | 0 | 0 | 0 |
| C3単独（波形破壊同サイクル化） | 143/264 | 140/261 | 0 | 0 | 0 |

退行しないことは正しいことの証明ではない。C1–C3は264行では
ほぼ観測されておらず、根拠は資料の字面である。sizeof(GB)=274904、
offsetof(mbc)=141920は不変。
