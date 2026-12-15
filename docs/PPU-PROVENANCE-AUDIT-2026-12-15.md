# PPU出所付与監査（2026-12-15）

対象: `muse/musashigb-puppy143-2026-12-15` 先頭 `872a380`（Puppy143）。
隔離worktree `~/workspace/musashigb-puppy143-ppu-audit`、ブランチ
`muse/puppy143-ppu-audit-2026-12-15`。push/PR/マージなし。

リコ指示（2026-12-15 23:31〜23:32 JST）: 出所未記録部分は必ずソースを
見つけて付与する。スコアが下がっても問題ない。一次資料で付与できない
ものは不明と明記するか実装しない（23:53訂正で上書き、下記）。
コントローラ操作・UI・ランブルは対象外。

## 資料と独立性

| 資料 | 位置づけ | 範囲 |
|---|---|---|
| Game Boy Programming Manual（公式、v1.12 / DMG-06-4216-001-D、2000-10-10） | 一次資料 | レジスタ意味・意図した動作。dot単位タイミングの記載は検索範囲で確認できず |
| Pan Docs（gbdev.io、commit `728441a`、2026-12-13）Rendering / pixel_fifo / Window / STAT / LCDC / Palettes / Power-Up / Scrolling / OAM / CGB Registers / VDMA / Accessing VRAM and OAM / Interrupt Sources | 一次資料に近い集約 | 字面は使えるが、実機測定・テスト作者・ブートROM解析の集約であり完全な独立証明ではない |
| Mooneye / Mealybug / SameSuite 等のテスト名・既存記録 | 二次資料・測定記録 | 実装根拠に持ち込まない。反証条件・測定対象の特定にのみ使う |
| 自前エミュレータでの実ブート実行測定（初期位相） | 測定記録（モデル依存） | 実装根拠にしない。正確なdotは不明 |
| 他エミュレータ借用モデル | 実装根拠にしない | 戻して不明明記または未実装 |
| GBEmu時代の骨格で記録なし | 出所未記録 | 自作だからクリーンとは主張しない |

他エミュレータ実装、CartReader、GBxCart/insideGadgets、WriteBoy、
sanni投稿は開いていない。

リコの釘（2026-12-15 23:50 JST）: 一次資料で説明できない挙動を、
他のエミュレータがそうしているからという理由だけで確定しない。
143を守る必要も178に近づける必要もない。Puppyが確かめるのは
スコアではなく、根拠を追跡できるエミュレータが成立するか。
他エミュレータ一致だけを根拠に確定していた項目は未確定へ戻す。
本監査では互換モード読み取り集合が該当し、挙動はプレースホルダ
として残すが確定扱いにしない。

リコ補足（2026-12-15 23:51 JST）: 不明なら不明と明記するか、
その場所を使わない。推測で埋めない。

リコ訂正（2026-12-15 23:53 JST）: Puppy環境制約は最初から最後まで
「一次資料とクリーンルームのみ」で固定。変えるのは環境ではなく
実装範囲。一次資料で根拠確認できるものを実装し、裏付けられない
挙動は不明扱いか実装しない。他エミュレータや二次資料知識を実装
根拠に持ち込まない。「使えるものは何でも」ではなく条件の中で
使えるものを使い切る。先の「使える資料は全て」は上書き。
これにより互換モード読み取り集合（借用+テスト由来）はPan Docs
Palettes字面へ戻した（S7）。プレースホルダ値（LY153早期0のdot4、
初期statLine、初期位相の正確なdot）は不明と明記した未確定値であり
確定値として使わない。

## 変更群（単独測定の単位）

| 群 | コミット | 内容 |
|---|---|---|
| S1 | `83698e4` | STAT/LY字面化: regMode 1dot遅延除去、LYC一致4dot非対称遅延除去、一般LY早期（dot454）除去しLY153早期0のみ、LCDオフ時STAT割り込み停止、モノクロSTAT書き込みquirk実装 |
| S2 | `e22aaf1` | LCDオン/オフ字面化: `LCD_ON_DOT 4→0`、初回ラインmode0形状除去（通常mode2から開始）、VBlankで窓Y条件クリア、GBCで窓有効クリア時にY条件リセット |
| S3 | `cd08513` | priming構造化: `FDELAY 5→6`（ダミーfetch）、8ピクセル破棄除去、SCX下位3bitをmode3開始でラッチ、fetcher XをPan Docs式へ、スプライトsample点をPan Docs手順順へ |
| S4 | `776573f` | 窓トリガをカウンタ字面へ（winReady・DMG WX+6・WX=0閾値表除去、WX=166有効）、挿入ピクセル・無効時blankピクセルを出典条件へ、LCDC.0のDMG上書き |
| S5 | `a41838e` | パレット遮断時も自動増加、PPUレジスタ書き込み着地を全モードdot0へ統一、遮断を字面表のみにし死んだ較正分岐除去、スプライトfetch放棄除去 |
| S6 | `95102ee` | 出所ラベルのみ（初期位相・パレット初期値・OPRI）。挙動変更なし |
| S7 | `1c9fe40` | 互換モードパレットを借用集合からPan Docs Palettes字面へ戻す（BGPI/OBPI=$FF、BGPD/OBPD通常・自動増加なし、VBK互換は不明で$FF） |

## 項目表

処置: 字面=Pan Docs等の字面へ寄せた／保持=出典範囲内で保持／
未理解=出典なし・導出不能として分離／競合=資料間で食い違う。

| 項目 | 監査前 | ソース有無・引用範囲 | 独立性 | 処置 | 反証条件 |
|---|---|---|---|---|---|
| フレーム154ライン、456dot/ライン、mode2=80、VBlank 4560dot | 同左 | Pan Docs Rendering | 集約 | 保持 | 実機dot掃引 |
| mode3最小172=160+12、SCX%8、窓6、スプライト6〜11 | 合計は合うが内訳が較正（FDELAY5+破棄8+SCX%8、MODE0_EARLY除去後は約178+SCX%8） | Pan Docs Rendering/pixel_fifo: 12dotは2回fetch、1回目はSCX%8ずらし、もう1回は破棄 | 集約 | 字面（S3）: ダミーfetch6+初回fetch6+SCX%8破棄 | SCX掃引でmode3長と初回ピクセル位置を同時測定 |
| fetcher 5step、各2dot、PushはBG FIFO空のとき | 3read実装、Sleep+Push合体 | Pan Docs pixel_fifo | 集約 | 保持（合体明記）。アドレス形成dot/read dotの内訳は未理解 | fetcher/FIFOネットリスト、mid-fetch書き込み摂動 |
| fetcher X式 `((SCX/8)+fetcherX)&$1F`、窓はfetcherX | pos由来の式 | Pan Docs pixel_fifo | 集約 | 字面（S3） | 行中SCX上位bit書き込み掃引 |
| SCX下位3bitはライン開始のみ読む | ライブ比較 | Pan Docs Scrolling | 集約 | 字面（S3、ラッチ） | 行中SCX書き込み掃引 |
| SCY: CGB-D前はbitplaneごと、CGB-D以降は同一Y | 同左（frowラッチ） | Pan Docs Scrolling | 集約 | 保持 | リビジョン別mid-fetch SCY摂動 |
| LCDC fetcher視点（B/D） | ライブ（FIX_P5）だがコメントは較正説明のまま | 出典なし | 未記録 | ライブ保持、コメントは要整理として記録。sample点は未理解 | mid-fetch LCDC摂動、DMG/CGB-C/CGB-D |
| スプライトsample点 | SPR_LO=5/SPR_HI=3（naive段階開始読み） | Pan Docs pixel_fifo手順順（低アドレス取得→終了時高アドレス） | 集約 | 手順順へ（S3、LO=2/HI=1）。正確なdotは未理解 | mid-fetch VRAM/LCDC.2摂動 |
| スプライト総ペナルティ6〜11、wait式 | 同左 | Pan Docs Rendering（タイル内位置式、X=0は常時11） | 集約 | 保持。wait/fetch内訳と`bgN>0`ゲートは未理解 | X/SCX境界掃引 |
| X≥168・通過済みオブジェクトのskip | 同左 | Pan Docs OAM: X=0/X≥168は隠れるが10個に数える | 集約 | 保持。skip時点は未理解 | X境界掃引 |
| CGBはLCDC.1オフでもfetch | 同左 | Pan Docs LCDC/pixel_fifo | 集約 | 保持 | CGB mid-fetch LCDC.1摂動 |
| LCDC.1オフでfetch取消 | DMG即時放棄+再fetch可 | Pan Docs pixel_fifo: 取消し得る、mode3は前命令dot+残差だけ伸びる | 集約 | 放棄除去（S5）。伸び量は未理解 | mid-fetch LCDC.1オフ掃引 |
| OAMスキャン: 先頭10個、LCDC.2で高さ判定 | 分散スキャン（FIX_P9）、オブジェクトごとライブLCDC.2 | Pan Docs OAM | 集約 | 保持。各オブジェクトの判定dotは未理解 | mode2中LCDC.2書き込み掃引 |
| スプライト優先順位（DMG小X→OAM、CGB OAM順） | 同左 | Pan Docs OAM | 集約 | 保持 | — |
| OPRI（$FF6C） | 格納のみ、優先順位に不使用 | Pan Docs CGB Registers: bit0、Non-CGBでは$FF、ブート後効果は未検証と明記 | 集約 | 保持・明記（S6） | OPRI書き込み時期マトリクス実機測定 |
| 窓Y条件: VBlankクリア、ライン開始でWY==LY、GBC窓有効クリアでリセット | VBlankクリアなし、GBCリセットなし | Pan Docs Window | 集約 | 字面（S2） | DMG/CGB窓Y条件マトリクス |
| 窓カウンタ: 0開始、初回ピクセル前に7回、ピクセルごと、WX一致で開始、WX 0〜166 | winReady<5、DMG WX+6、WX=0閾値表、WX=166無効 | Pan Docs Window | 集約 | 字面（S4） | WX掃引（行中書き込み含む） |
| WX=0はfine scroll前に切替、SCX&7>0でmode3が1dot短い | 閾値表+extra | Pan Docs Window/pixel_fifo | 集約 | 字面（S4、ftimerで1dot短縮。実装形は選択） | WX=0×SCX掃引 |
| 窓開始でBG FIFOクリア・fetcherリセット、6dotペナルティ | 同左 | Pan Docs pixel_fifo/Rendering | 集約 | 保持 | — |
| 挿入ピクセル（窓開始後WX変更→再到達で色0） | INSERT_COND=0で無効 | Pan Docs pixel_fifo | 集約 | 出典条件で有効化（S4）。FIFO内位置は未理解 | 行中WX書き換え掃引 |
| 無効時blankピクセル（モノクロ、タイル境界） | noWinGlitchゲート+WX wrap | Pan Docs Window | 集約 | ゲート/wrap除去（S4）。タイル境界定義は未理解 | 窓無効×WX掃引 |
| モノクロWX=166全画面バグ | 未実装 | Pan Docs Window（現象の記載あり） | 集約 | 未実装として記録 | 実機WX=166確認 |
| 窓行カウンタ | winLine=-1開始、開始ごと++ | Pan Docs Window: 内部カウンタ | 集約 | 保持（等価形） | — |
| STATモードbitは現在モード、無効時0 | regMode 1dot遅延 | Pan Docs STAT | 集約 | 字面（S1） | モード遷移dot掃引 |
| LY==LYC常時比較 | 4dot非対称遅延 | Pan Docs STAT | 集約 | 字面（S1） | LYC書き込み/LY遷移掃引 |
| LY153で数dot後にLYが0を報告、LYC=0はライン153早期に一致 | 一般LY早期dot454（全ライン） | Pan Docs STAT/Rendering（正確なdotは「数dot」） | 集約 | LY153のみ（S1）。dot4は未導出プレースホルダ | ライン153開始dot掃引 |
| STAT源OR+立ち上がり、blocking | 同左 | Pan Docs Interrupt Sources | 集約 | 保持 | — |
| LCDオフ中はLCD系割り込み不発 | LYC源はオフでも有効 | Pan Docs Accessing VRAM and OAM | 集約 | 字面（S1） | LCDオン/オフ×STAT掃引 |
| モノクロSTAT書き込みquirk（$FF扱い1Mサイクル、GBC互換なし） | 未実装 | Pan Docs STAT | 集約 | 実装（S1、1Mサイクル間隔は圧縮） | STAT書き込み時期掃引 |
| 初期statLine=1 | 同左 | 出典なし | 未記録 | 未理解として保持・明記（S6） | ブート直後STAT測定 |
| LCDオフ: 即時アクセス可、白画面 | 同左 | Pan Docs LCDC/Accessing | 集約 | 保持。LY/モード0リセット形はnaive | LCDオフ中レジスタ掃引 |
| LCDオン: 即時描画開始、初回フレームblank | dot4開始、初回mode0、skipFrame | Pan Docs LCDC/Accessing。公式マニュアルはCGB白最大2フレーム | 一次+集約でフレーム数が競合 | dot0・通常mode2（S2）、skipFrame=1保持。競合記録 | LCDオン位相掃引、機種別フレーム数 |
| アクセス遮断表（VRAM mode3、OAM mode2/3、CRAM mode3、$FF読み/書き破棄） | 字面表（FIX_P12）+死んだ較正分岐 | Pan Docs Rendering/Palettes/Accessing | 集約 | 字面のみ（S5、死分岐除去）。境界dotは未理解 | モード境界アクセス掃引 |
| パレット自動増加は遮断時も、読みは増加なし | 遮断時は増加なし | Pan Docs Palettes | 集約 | 字面（S5） | 遮断時書き込み後インデックス読み戻し |
| BGパレット白初期化、OBJ未初期化（OBJ0色0先頭$00） | bgpal=$FF、obpal=0 | Pan Docs Palettes | 集約 | 保持・明記（S6）。0埋めは決定論的選択 | — |
| BGP $FC、OBP未初期化、LCDC $91等 | OBP=$FF | Pan Docs Power-Up（OBPは??、$00/$FFが多い） | 集約（boot_hwio由来） | 保持・明記（S6） | — |
| 互換モードパレット（BGPI/OBPI/BGPD/OBPD/VBK） | 借用集合+テスト由来$C8/$D0 | Pan Docs Palettes: BGPI常時$FF・BGPD通常動作（自動増加なし）。VBK互換は一次資料未確認 | 字面のみ | 字面へ戻す（S7）。VBKは不明 | CGB実機互換モード読み書き掃引 |
| 初期位相 DMG0 (145,94,1) | 同左 | Pan Docs LY=$91+自前実ブート測定+通過窓[92,264) | 測定記録（モデル依存） | 保持・明記（S6）。dot94正確値は未導出 | 実機ブート位相測定 |
| 初期位相 DMG/MGB (153,398,1) | 同左 | 自前実ブート測定、Pan Docs LY=$00/STAT=$85と整合 | 測定記録（モデル依存） | 保持・明記（S6） | 同上 |
| 初期位相 AUTO/SGB/CGB (0,0,2) | 同左 | Pan Docs ??（ヘッダ/入力依存） | 未記録 | 未理解として保持 | 機種別ブート位相測定 |
| PPUレジスタ書き込み着地dot | T_*=0だがLCDCのみ+1、CGB/倍速は汎用ストローブ | 出典なし | 未記録 | 全モードdot0統一（S5）。CPU/PPU位相規約自体は未理解 | 書き込み位相掃引 |
| HDMA: 16byte、HBlank開始、8/16Mサイクル、halt中なし、取消し残数 | 同左 | Pan Docs VDMA | 集約 | 保持。発火正確dotは未理解 | HDMA発火dot掃引 |
| 倍速でもdot不変（通常4dot/M、倍速2dot/M） | 同左 | Pan Docs Rendering/STAT | 集約 | 保持 | — |
| STOP中PPU凍結・CGB黒化境界 | regMode==3で黒化なし | Pan Docs pixel_fifo（大枠のみ） | 集約 | 保持。境界とアナログ緩和は未理解（デジタル出典で導出不能） | STOP時期掃引 |
| DMGシェードパレット、CGB色補正、SGBボーダー | ホスト表示 | — | 表示側 | 対象外（UI） | — |

## 測定

測定系: 既存headless再現（harness
`~/workspace/goals/apu-2/hidden_files/magic5-2026-12-15/harness.c`、
manifest `~/workspace/.apu-official-full/manifest.tsv`、264行）。
公式判定そのものではない。単独は合算しない。

- ベース `872a380`: official 143/264、strict 140/261、
  PASS140/FAIL121/INFO3（実測）。
- 同時（S1〜S7）: official 141/264、strict 138/261、
  PASS138/FAIL123/INFO3。獲得3行
  （mooneye intr_2_0_timing / intr_2_mode0_timing /
  intr_2_oam_ok_timing）、喪失5行（blargg oam_bug/1-lcd_sync、
  mooneye stat_lyc_onoff、mooneye sprite_priority、Mealybug
  m3_lcdc_obj_size_change_scx (DMG)、m3_lcdc_win_en_change_multiple
  (DMG)）。143維持は目的ではない（23:50・23:53指示）。
- 単独（各群のみをベースへ適用、合算しない）:
  S1 142/264（喪失 stat_lyc_onoff）、
  S2 141/264（喪失 oam_bug/1-lcd_sync、stat_lyc_onoff）、
  S3 143/264（獲得 intr_2系3行、喪失 sprite_priority、
  m3_lcdc_obj_size_change_scx、m3_lcdc_win_en_change_multiple）、
  S4 142/264（喪失 m3_lcdc_win_en_change_multiple）、
  S5 142/264（喪失 m3_lcdc_obj_size_change_scx）、
  S6 143/264（行差なし、ラベルのみ）、
  S7 143/264（行差なし）。
  S2/S4/S5/S7単独は依存箇所を最小限つないだ適用であり、
  同時結果が主結果。

## 残る未理解・競合（要約）

1. LY153早期0の正確なdot（プレースホルダ4）。
2. fetcherアドレス形成/read dot、LCDC/SCY sample点、スプライト
   sample点の正確なdot。
3. スプライトfetch取消しの伸び量、wait/fetch内訳、`bgN>0`ゲート。
4. 窓挿入ピクセルのFIFO内位置、無効時blankのタイル境界定義、
   モノクロWX=166バグ未実装。
5. LCDオン初回blankフレーム数（Pan Docs 1フレーム／公式マニュアル
   CGB最大2フレーム）、LCDオフ中カウンタ挙動。
6. 互換モードパレット読み書き（資料競合、借用集合保持）。
7. 初期位相の正確なdot（DMG0/DMG・MGB）とSGB/CGB位相、初期statLine。
8. CPU/PPU書き込みストローブ位相規約、HDMA発火dot、STOP黒化境界。
