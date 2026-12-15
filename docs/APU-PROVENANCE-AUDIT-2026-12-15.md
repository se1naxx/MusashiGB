# Puppy厳密版 APU再判定（2026-12-16、Pan Docsを実装根拠にしない）

基準 `c130788`（Puppy108）から分岐。Pan Docs（Audio／Audio
Registers／Hardware Registers／Power-Up Sequence含む）はAPUの
実装根拠から外し、以下だけを根拠にする。

- 公式 Game Boy Programming Manual ch.3 Sound Functions
  （v1.1、DMG-06-4216-001-B、1999-12-03。文書自体の公式性は
  表紙・奥付・章構成で確認。入手コピーはアーカイブ保管であり、
  入手経路の出所留保を付ける。Gigaleak・ブートROMダンプ・
  出どころ不明資料は却下）
- 特許・データシート（今回はAPU項目で使えるものを確認できず未使用）
- 実機物理観測（今回は新規なし）

他エミュレータ・二次資料・テスト期待値は根拠にしていない。
下表が現行であり、以降の2026-12-15記録は履歴（Pan Docs字面を
根拠にした判定は本節で supersede）。証明台帳
`PUPPY143-PROOF-LEDGER.md` のAPU行も本節で読み替える。
測定は統括が行う（本節では未測定）。スコア低下可。
コントローラ/UI対象外、ランブル保持、時計コード不触。

## マニュアルch.3で裏付け直して保持した項目

| 領域 | 項目 | マニュアル字面 |
|---|---|---|
| 全体 | 4音、ON/OFF、初期化フラグで再起動・長さカウンタ再起動、モードレジスタは出力中も指定可 | §1 |
| ミュート/OFF | env初期値0・DOWNでOFFモード（初期化不要）、初期値0・UP・step0はミュート、Sound3はNR30 bit7=0でOFF、NR32=00ミュート | §1 |
| 停止 | 長さカウンタ満了、sweep加算overflowでONフラグリセット | §1、NR10 |
| 全OFF | NR52 bit7=0で全モードレジスタリセット・出力停止、全OFF中はモードレジスタ設定不可 | §1 |
| CH1 sweep | X(t)=X(t-1)±X(t-1)/2^n、11bit超で停止、n=0不変、ts=pace/128秒・pace0はOFF、NR10=01hで音が出ない場合あり | NR10 |
| CH1/2 | duty 12.5/25/50/75%、長さ(64-tl)/256秒、f=4194304/(8(2048-X))Hz | NR11、NR14 |
| env | step長N/64秒、N=0停止、初期値4bit、envレジスタ単独では出力に反映されず初期化フラグ必須 | NR12 |
| CH3 | 波形RAM FF30-FF3F、4bit×32step（step0が上位ニブル）、長さ(256-tl)/256秒、NR32 00ミュート/01無加工/10右1bit/11右2bit、動作中の初期化で波形RAM破壊の可能性 | §2.3 |
| CH4 | 長さtl 0-63、多項式カウンタ15/7step、NR43分周表（f/8×2,1,1/2..1/7、f=4.194304MHz、シフトクロック×1/2^(s+1)、shift14/15禁止コード） | §2.4 |
| 制御 | NR50出力レベル0最小-7最大＋Vin ON/OFF、NR51 SO1/SO2振り分け、NR52全音ON/OFF＋各ONフラグ、VinはCGBのみ正常使用可 | §2.5、§3 |

## Pan Docs字面だけで維持していたため変更した項目

| # | 項目 | 処置 |
|---|---|---|
| N1 | 読みマスクAMASK・NR52未使用bit$70・FF27-2F=$FF | マスク表削除。マニュアルの「網掛け部のみ読める」はテキストコピーから復元できず不明。素朴に最終書込値、NR52は電源＋ONフラグ（未使用bit0）、FF27-2Fはバス素朴値$FF |
| N2 | PCMレジスタ$FF76/$FF77（ニブル順・互換モード可読） | 未実装化。マニュアルch.3のレジスタ表にない。未マップ読み |
| N3 | 初期値表（NR50=$77、NR51=$F3、NR52=$F1/$F0等）・ブートチャイム・機種別NR52 | 全削除。素朴に全レジスタ0・All Sounds OFF・波形RAM0。真の初期状態は不明 |
| N4 | DAC条件 bits3-7全0 | マニュアルOFFモード字面へ：初期値0000かつDOWN（pace不問）でOFF |
| N5 | DIV-APU（DIV bit立ち下がり、電源OFFで不変、DIV書込注記） | DIV結合削除。レート（256/128/64Hz）のみマニュアル。素朴な独立512Hzカウンタ（電源ONで原点0）、相対位相・原点不明。DIV書込は無影響 |
| N6 | sweep paceラッチ・再読タイミング・pace0即時無効 | 削除。NR10をライブ読み（出力中指定可の字面）、書込でタイマ再装填なし（不明） |
| N7 | sweep iteration後の2回目計算 | 削除（マニュアルにない） |
| N8 | sweep trigger手順なし（即時計算なし） | マニュアルNR10=01h注意＋overflow停止から、再起動時に1回計算する素朴形へ。手順詳細は不明 |
| N9 | CH3 2MHz・初回index1・バッファ非補充・最後のサンプル保持・sample=0・電源OFFでsampleリセット | 削除。「長さ・周波数設定はSound1と同じ」の素朴字面読みで同一f式を32stepへ（(2048-X)T/step）、再起動でpos0・sample=step0。真の分周・保持挙動は不明 |
| N10 | CH3再生中の波形RAMアクセス（DMG同サイクル／CGB現在バイト／他$FF・無効） | 削除し素朴に直接アクセス。マニュアルは動作中初期化の破壊可能性のみ（パターン不明・未実装） |
| N11 | 電源OFF時のDMG length例外（保持・書込可） | 削除。全OFF中は設定不可、lengthもリセット。波形RAM保持は素朴選択（不明） |
| N12 | triggerで満了lengthのみ最大値リセット | マニュアル「長さカウンタ再起動」の素朴字面で、長さデータ値へ再装填 |
| N13 | triggerでdutyPos不変、CH4 LFSR不変 | 「再起動」の素朴字面でdutyPos=0、LFSR=$7FFF再装填（値自体は不明プレースホルダ）、CH4タイマ再装填 |
| N14 | NR50音量0-7を1-8・never mute | マニュアルは0最小・7最大のみ。素朴(level+1)/8、利得曲線・SO1/SO2左右対応・Vinは不明／未実装 |
| N15 | CH4 shift14/15で停止 | マニュアルは禁止コードのみ。挙動不明、素朴にクロックなしとして明記 |
| N16 | duty位相表・LFSRタップ/反転/幅位置・env/sweepタイマ初回位相・length enable即時性・freq/duty/NR43書込即時性・アナログ段 | 従来どおり素朴プレースホルダ／ホスト設計として不明明記（根拠をマニュアル範囲へ付け替え） |

## 不明として残るもの

読みマスク、初期状態全般、位相原点・相対位相・評価量子化、
duty位相列、CH3真の分周と再生中アクセス・破壊パターン、
LFSR機構全般、sweep再起動手順、env上限到達後の挙動、
チャンネルOFF中の各タイマ進行、STOP中のAPU挙動、
アナログ段（DAC写像・利得曲線・HPF・Vin）、機種リビジョン差。
反証条件は各項目とも、公式資料の発見または実機物理観測。

コンパイル確認: `cc -fsyntax-only -Wall -Wextra src/core/gb.c`
通過（既存の無関係な警告のみ）。sizeof(GB)・offsetof(mbc)は
レイアウト不変のため不変。

---

# Puppy143 APU出所付与監査（2026-12-15）

## 一次資料のみ訂正（2026-12-15 23:53 JST、リコ訂正）

Puppy環境は一次資料とクリーンルームのみで固定する。一次資料で
根拠確認できるものだけを実装し、裏付けられない挙動は不明と明記
するか実装しない。他エミュレータ・二次資料の知識を実装根拠に
持ち込まない。スコア低下は可。コントローラ/UI/ランブルは対象外。
APU HOLD維持。実機測定・測定ROM作成なし。push/PR/マージなし。

この訂正により、前回監査（コミット `f57f529`）で gbdev wiki の
測定記録（W）を根拠に実装・保持した項目は、一次資料の字面で
裏付けられない限り戻す／未実装／不明明記へ変更した。以下の
項目表が現行であり、末尾の「前回監査の記録」は履歴である。

### 資料の格付け（訂正後）

- **一次資料として使う**: 公式Programming Manual（意図された動作。
  サイクル単位タイミング・frame sequencer step表・A1相当記述は
  ない。「sound circuitは倍速にならない」「DIV/TIMAは倍速」のみ）、
  Pan Docs **Audio**（概要）／**Audio Registers**／**Hardware
  Registers**／**Power-Up Sequence** の字面。
  - 留保: Pan Docs自体は実機測定・ブートROM解析等の集約であり、
    完全独立ではない。「一次資料寄り」として扱い、独立性を
    二重に数えない。
- **根拠に数えない**: Pan Docs **Audio Details**（SameBoy作者出典、
  非独立）、gbdev wiki「Gameboy sound hardware」測定記録、
  他エミュレータ実装、CartReader、GBxCart/insideGadgets、
  WriteBoy、sanni投稿。これら由来の表・規則は今回見直した。
  既存コメント中の言及は分類対象として読んだだけで根拠にしていない。

出典URL:
- https://gbdev.io/pandocs/Audio.html
- https://gbdev.io/pandocs/Audio_Registers.html
- Pan Docs Hardware Registers / Power-Up Sequence（PCM12/34、初期値表）

### 今回戻した／未実装／不明明記にした項目

| # | 項目 | 訂正 | 一次資料の字面・残る不明 |
|---|---|---|---|
| C1 | envelope A1 +1（trigger時 `fsStep==7` で envTimer+1） | **除去**。envTimerはpaceそのまま | Audio Registersは「envelope timer is reset」のみ。+1規則はAudio Details/wikiのみで根拠に数えない。不明 |
| C2 | 矩形波trigger低2ビット保持（残量mod4） | **除去**。timerは `(2048-freq)*4` へ素朴再装填 | 「period divider is set to the contents of AUD1LOW/AUD1HIGH」。低2ビット不変はwikiのみ。不明（着地位相φも不明） |
| C3 | CH3波形破壊パターン（同サイクルfetch・現在バイト複写） | **未実装化**。複写コード自体を削除 | Audio Registersの注意喚起は「generally unpredictable manner」のみ。パターン・窓は不明 |
| D1 | extra length clocking（enable/trigger時の余分クロック、63/255化） | **除去** | length enable即時・triggerで満了timerリセットのみ字面あり。位相依存の余分クロックは不明 |
| D2 | envelope/sweepタイマ period0=8 | **除去**。pace0は無効（字面どおり）、タイマはpaceで数える | AUD1ENV「0 disables」、AUD1SWEEP pace0でiteration無効。0を8と数える規則は不明 |
| D3 | frame sequencer step表（length 0/2/4/6、sweep 2/6、envelope 7） | **表を廃止**。512Hzカウンタの倍数で発火する素朴形（length偶数step、sweep 4の倍数、envelope step0） | レートのみ字面あり（length 256Hz・envelope 64HzはAudio、sweep 128Hz tickはAUD1SWEEP）。相対位相・原点は不明で、素朴形はプレースホルダ |
| D4 | DIV-APUのDIVビット（bit4／倍速bit5立ち下がり） | 構造は保持し**不明明記** | DIV-APUカウンタの存在と電源OFFで不変（AUDENA）、DIV書込でpace前提が崩れる注記（AUD1SWEEP）のみ字面あり。正確なビットは字面になく、512Hz・両速度同一という構造からの素朴選択。絶対位相・速度切替エッジは不明 |
| D5 | sweep trigger手順のうち即時計算（overflow事前判定）とenable条件（pace\|\|shift） | **除去**。shadow=現在period、pace再読、timer=paceの素朴形 | AUD1HIGHはsweepが「several things」をするのみ（詳細章は根拠に数えない）。overflow判定はiteration時（AUD1SWEEP）。trigger時手順の詳細は不明 |
| D6 | negate解除でCH1 off | **除去** | 字面なし。不明 |
| D7 | 電源投入後初回triggerの初duty step抑制（F6） | **除去**（chSuppは死蔵フィールド） | 字面なし。不明 |
| D8 | duty波形位相表（wiki表 00000001等） | **比率のみの素朴表へ**（先頭1/2/4/6 stepが高） | 比率12.5/25/50/75%と「dutyで位相も変わる」はAUD1LEN字面。位相列・dutyPos原点は不明 |
| D9 | CGB波形RAM初期値 00FF繰り返し | **除去**。0埋め素朴値 | Power-Up Sequenceはboot ROMが波形RAMを初期化する（CGB0除く）までで、パターンは字面にない。不明 |
| D10 | DAC写像 0→-1/15→+1、HPF係数・全DAC OFFでコンデンサ保持 | **除去**。素朴なホスト写像（0..15→0..1）のみ、HPFなし | アナログ段の字面なし。不明・未実装（ホスト設計として明記） |
| D11 | 電源ON時のfsStep=0・dutyPos=0、CH4 LFSRリセット値$7FFF・trigger位相、LFSRタップ/反転/幅モード位置 | 値は素朴プレースホルダとして**不明明記** | LFSRは幅選択・クロック式・「shifted out bitが0か音量か」・triggerでリセット（AUD4POLY/AUD4GO）のみ字面あり。タップ等は不明 |
| D12 | 死んだ借用フィールドのコメント（CH4カウンタ、envelope zombie、trigger抑制） | 死蔵と明記（レイアウト保持、動作に効かない） | — |

### 一次資料の字面で保持した項目

| 領域 | 項目 | 字面 |
|---|---|---|
| CH1/2 | 周期divider up-counter、1MHz（4ドットごと）、8サンプル、`(2048-f)`、period書込は現サンプル終了後に効く | AUD1LOW |
| CH1/2 | duty比率12.5/25/50/75%、位相も変わる（列は不明、D8） | AUD1LEN |
| CH1 | sweep式、overflowでoff（pace0でも）、pace再読タイミング、pace0即時無効・非0で即時再読、period0では変化しない | AUD1SWEEP |
| CH1/2/4 | envelope初期音量・方向・pace、pace0無効、DAC条件（bits3-7全0でDAC off）、on中書込はretrigger要 | AUD1ENV |
| 全ch | length 256Hz、64/256でoff、enable即時、triggerで満了timerリセット | Audio、AUD1HIGH等 |
| 全ch | trigger手順（有効化、divider設定、envelope timerリセット、音量設定。DAC offではtrigger無効） | AUD1HIGH/AUD3HIGH/AUD4GO、AUDENA注記 |
| CH3 | 2MHz、32サンプル、volCode 0/100/50/25%（shift）、indexリセット・バッファ非補充・初回index1、最後のサンプル保持（APU offで0）、波形RAMアクセス（DMG同サイクル、CGB現在バイト、他は$FF/無効。AGB未実装） | AUD3LOW/AUD3LEVEL/AUD3HIGH/Wave RAM |
| CH4 | 周期式、div0=0.5、shift14/15で停止、幅15/7bit、lockup注意（状態集合は不明） | AUD4POLY |
| 電源 | OFFでレジスタ消去・読取専用化（AUDENAとDMG length例外）、波形RAM/DIV-APU不変、チャンネルoff条件（length満了/sweep overflow/DAC off、envelope 0ではoffにならない） | AUDENA |
| 読み戻し | AMASK表は字段レイアウトから導出（write-only字段と未使用ビットは1、読める字段は最終書込値）。未使用ビット=1の慣習自体は字面なしで素朴選択と明記。NR52未使用ビット$70、$FF27-2F=$FF | Audio Registers各字段 |
| PCM | $FF76/77 nibble順・CGB・読取専用。互換モード可読性は一次資料なし | Hardware Registers |
| NR50/51 | pan、音量0-7を1-8として扱う、never mute。線形/8・VIN無視はホスト選択 | AUDTERM/NR50 |
| 初期値 | NR50=$77、NR51=$F3、NR52=$F1/$F0 | Power-Up Sequence表 |

### 不明として残る項目（字面置換・素朴値・ホスト設計を分ける）

- 位相原点・評価量子化: apuTickはM-cycle一括（通常4T/倍速2T）。
  格子（矩形1MHz/CH3 2MHz/DIV-APU 512Hz）の絶対位相φ、読みと
  書きの着地差、frameSeqとapuTickの同M-cycle順序、DIV-APU原点、
  OFF中step進行、速度切替瞬間のエッジ生成、STOP中のframe
  sequencer挙動は字面にない。
- duty書込・freq書込・NR43書込・sweep shift/方向の即時性と
  着地ドット。triggerでdutyPosがリセットされるか。
- envelope上下限到達後の自動更新停止とNRx2書込の相互作用、
  ゾンビ規則（未実装）。
- チャンネルoff中の各タイマ・duty・LFSR進行有無。現行はon時のみ
  周波数タイマ進行、frameSeq系はpower時のみ全ch進行という素朴形。
- DMG波形RAM初期値、CGB初期パターン（D9）、init表の副作用
  （読み値をapuWriteで流し込むため内部状態は読み値からの派生）、
  ブートチャイム後のduty位相、電源OFF→ONで残る内部状態の列挙。
- アナログ・ホスト設計（264行外）: DAC最終極性、ミキサー抵抗比、
  NR50実効利得曲線、VIN利得、HPF（未実装）、popReduction、
  /4・24000・クランプ・sampleAcc平均化・放出位相。
- 機種リビジョン差: 波形アクセス/破壊（AGB・SGB未実装）、
  PCM互換モード可読性、その他リビジョン別規則は単一モデルで
  名乗れない。

### 測定（訂正後）

測定層: 公式判定のheadless再現（harness.c + manifest.tsv 264行）。
公式ハーネス自体ではない。基準は訂正前 `f57f529`。
単独感度は合算しない。

| 版 | official | strict | PASS/FAIL/INFO | 獲得 | 喪失 |
|---|---|---|---|---|---|
| 基準 `f57f529`（訂正前） | 143/264 | 140/261 | 140/121/3 | — | — |
| 一次資料のみ訂正（C1–C3戻し＋D1–D12） | 127/264 | 124/261 | 124/137/3 | 0 | 16 |

喪失16行: blargg dmg_sound/cgb_sound の 03-trigger・04-sweep・
05-sweep_details・06-overflow_on_trigger・07-len_sweep_period_sync
（各2行で10行）、samesuite channel_3_stop_div、channel_4_lfsr・
channel_4_lfsr15・channel_4_lfsr_15_7・channel_4_volume_div、
div_write_trigger_volume。判定フレームだけ変わった行は0。
帰属の切り分け（訂正版へ旧規則を1群だけ戻すablation、合算不可）:
旧step表の位相だけ戻すと130/264（07-len_sweep_period_sync×2と
div_write_trigger_volumeが回復）、sweep trigger即時計算＋negate解除
だけ戻すと129/264（06-overflow_on_trigger×2が回復）、extra length
clocking＋period0=8＋A1だけ戻すと130/264（03-trigger×2と
channel_3_stop_divが回復）。残り8行（04-sweep・05-sweep_details各2行、
channel_4系4行）は単群では回復せず、群の相互作用として未帰属。

退行しないことは正しいことの証明ではない。sizeof(GB)=274904、
offsetof(mbc)=141920は不変。

---

## 前回監査の記録（履歴、訂正で supersede）

以下は `f57f529` 時点の記録。W（gbdev wiki測定記録）を根拠として
使った判断は上記訂正で置き換えられた。測定値も訂正前のものである。

リコ指示（当時）: 出所未記録部分は必ずソースを見つけて付与し、
スコアが下がっても問題ない。一次資料で直接付与できない項目でも
使える資料は全て使ってよいが、出所と独立性は分けて記録する。
対象: `muse/musashigb-puppy143-2026-12-15` 先頭 `872a380`（143/264）。

当時の変更: C1 envelope A1 +1、C2 矩形波trigger低2ビット保持、
C3 CH3波形破壊を同サイクルfetch・現在バイトへ字面化、C4
WAVE_OFF_MIN/WAVE_TRIG_WIN削除、C5 死んだ借用分岐除去。
測定（当時）: 基準143/264、同時143/264、C1/C2/C3単独各143/264
（獲得0・喪失0、strict140/261）。
