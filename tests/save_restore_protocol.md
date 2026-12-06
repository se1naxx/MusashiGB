# セーブ書き戻し（save restore）プロトコル仕様書 — MusashiGB v0.7.11

> 注意：この文書で参照するファームウェアパッチ（`save_restore_firmware.patch`、`save_dump_firmware.patch`）は、0.8.4 から zip には入りません。パッチは別リポジトリ（名前は未決定）で公開する予定です。
>
> 注意（0.8.5）：内蔵ダンパーは削除され、吸い出しはプラグイン経由のみになりました。プロトコル自体はこの文書のとおりで変わりません（`dumper_cheapdumperjp.dll` がこのプロトコルを話す）。ホスト側の呼び出しは `src/host/dumper_plugin.go`（`dumpPluginRunROM` / `dumpPluginRunSave` / `dumpPluginRunRestore`）を参照してください。セーブの保護（`.sav.bak`・全バイト比較）や時計トレーラーの組み立てなど、ホストの仕事も変わっていません。

ホスト実装担当向け。**この文書だけを読んでホスト側（Go, `src/host/`）を実装できること**を目標に書いた。
ファームウェア側の実装は `save_restore_firmware.patch`（`software/DEVICE/src/main.cpp` のみを変更）。
この仕様書の内容はすべて、そのパッチのコードから直接読み取った動作である。

前提パッチ：セーブ吸い出し v2 パッチ（`save_dump_firmware.patch`）が**先に**適用・書き込み済みであること。
リコの Arduino には v2 が書き込み済みで、DQ1&2 のセーブ吸い出しが実機で成功している。
書き戻しパッチは v2 の上に載せる。v2 なしでは動かない（`lastByte`/`sramBanks` の v2 修正に依存する）。

## 0. 概要

- セーブデータ（SRAM / MBC7 EEPROM）の内容を、ホスト PC からカートリッジへ書き戻す。
- 読み出し（`START_DUMP` + `FILE_TYPE_RAM`）の逆操作。**送るバイト列は吸い出した `.sav` ファイルと同一**（バイト順も含む）。
- 1 セッション＝ `IDENTIFY` → `CMD_SEND_DATA(START)` → `CMD_SEND_DATA(DATA)` × N → `CMD_SEND_DATA(END)` → `COMPLETE` / `ERROR`。
- 対象：通常の SRAM（MBC1/2/3/5、MMM01 など）と MBC7 EEPROM。**MBC6 は対象外**（後述 §7）。
- RTC（MBC3 リアルタイムクロック）は書き戻せない。ファームウェアに RTC を書くコードは存在しない。
  `.sav` の 48 バイト RTC トレーラーは送らないこと（§4）。

## 1. トランスポート（吸い出しと同じ）

- シリアル：500000 baud 8N1。パケット形式は吸い出しと同一：
  `0xAA | type | len (2 バイト BE) | payload | checksum (payload の XOR)`。
- ポートを開くと Arduino がリセットされるため、開いてから **約 2 秒待って** `IDENTIFY (0x10)` を送る。
- `IDENTIFY` には空ペイロード。デバイスは `PKT_HANDSHAKE (0x25)` + `"OSCR_JULES_V1"` を返す。
- デバイスからのパケット種別：`PKT_LOG 0x20`、`PKT_DATA 0x21`、`PKT_ERROR 0x22`、
  `PKT_COMPLETE 0x23`、`PKT_PROGRESS 0x24`、`PKT_HANDSHAKE 0x25`。
- ホスト→デバイスのコマンド：`CMD_IDENTIFY 0x10`、`CMD_START_DUMP 0x11`、`CMD_ABORT 0x12`、
  `CMD_SEND_DATA 0x13`（本仕様）。
- チェックサム不一致のパケットはデバイス側 `loop()` が `PKT_ERROR "CS Error"` を返して破棄する。
  ホストは送信パケットのチェックサムを必ず正しく計算すること。
  （吸い出し側と同様、デバイスからの `PKT_ERROR` の中にはチェックサムバイトが 0 のものがある。
  受信時はチェックサム不一致のパケットを破棄して次を読むこと。`dumpReadPacket` と同じ扱い。）

## 2. セッションの流れ

```
ホスト                                              デバイス
  | -- IDENTIFY (len 0) -------------------------> |
  | <-- HANDSHAKE "OSCR_JULES_V1" ----------------- |
  | -- CMD_SEND_DATA START ----------------------> | setup_GB()、サイズ照合、RAM 有効化
  | <-- LOG "Starting GB save restore..." --------- |
  | <-- LOG (カート情報: 名前・マッパー等) -------- | setup_GB() / showCartInfo_GB() による
  | <-- PROGRESS (0, total) --------------------- |
  | -- CMD_SEND_DATA DATA (offset 0, 1024B) ------> | 書き込み (+ 読み直し照合)
  | <-- PROGRESS (1024, total) ------------------ |
  | -- CMD_SEND_DATA DATA (offset 1024, ...) -----> |
  | <-- PROGRESS (2048, total) ------------------ |
  |   ... (offset は 0 から連続、最後は端数可) ...   |
  | -- CMD_SEND_DATA END ------------------------> | MBC7: EEPROM 書き込み+照合 / SRAM: RAM 無効化
  | <-- LOG "Save restore finished" ------------- |
  | <-- COMPLETE (len 0) ------------------------ |
  | -- (任意) セーブ吸い出しで再読込して比較 -----> | ホスト側の最終検証 (§6)
```

- `START`〜`END` のあいだ、他のコマンド（`START_DUMP` など）を挟んではいけない。
  セッション中に `START_DUMP` を送ることは想定外。キャンセルには `CMD_ABORT` を使う（§5）。
- 新しい `START` は、途中のセッションが残っていても受け付ける（古いセッションを破棄して最初からやり直す）。
  ただし `START` の直前に `CMD_ABORT` を送る必要はない。

## 3. パケット形式（CMD_SEND_DATA, 0x13）

全フェーズ共通：`payload[0] = 0x03`（`PLATFORM_GB`）。それ以外は `PKT_ERROR "Bad restore packet"`。
`payload[1]` がフェーズ：`0x00` START / `0x01` DATA / `0x02` END。

### 3.1 START（7 バイト）

| バイト | 内容 |
|---|---|
| `[0]` | `0x03`（GB） |
| `[1]` | `0x00`（START） |
| `[2]` | `0x02`（`FILE_TYPE_RAM`）。それ以外は `PKT_ERROR "Bad restore START"` |
| `[3..6]` | 書き戻す総バイト数（u32 BE）。ホストの想定サイズ |

デバイスの動作（順序通り）：

1. `setup_GB()` を呼ぶ（カート情報の再読込。`romType` / `sramBanks` / `lastByte` が決まる）。
   このときカート情報の `LOG` 行が数行流れる。ヘッダチェックサム不良のカートでは
   `LOG "HEADER CHECKSUM ERROR"` が出るが、処理は続く（吸い出しと同じ）。
2. `lastByte == 0`（SRAM なし）→ `PKT_ERROR "Cart has no SRAM"`、セッションは開始しない。
3. `romType == 32`（MBC6）→ `PKT_ERROR "MBC6 restore not supported"`、セッションは開始しない（§7）。
4. デバイス想定サイズを計算する：
   - MBC7（`romType == 34`）：`deviceTotal = lastByte`（256 または 512。`lastByte` はアドレスではなくバイト数）
   - それ以外：`deviceTotal = sramBanks * (lastByte - 0xA000 + 1)`
5. ホストの総バイト数と不一致 → `PKT_ERROR "Size mismatch: host <H> device <D>"`（両方の数値入り）。
   セッションは開始しない。ホストは §4.2 の手順で対処する。
6. 一致 → RAM 有効化（`writeSRAM_GB()` と同じ手順）：
   `readByte_GB(0x0134)`（MBC2 対策）→ MBC1/MBC3/MMM01（`romType <= 4` または `11..13`）は
   `writeByte_GB(0x6000, 1)`（RAM モード）→ `writeByte_GB(0x0000, 0x0A)`（RAM 有効化）→
   `writeByte_GB(0x4000, 0)`（バンク 0 選択）。
   MBC7 の場合はこの時点ではカートに触らない（EEPROM への書き込みは END 時にまとめて行う）。
7. `PKT_PROGRESS (0, deviceTotal)` を返す。これが**デバイスの想定サイズの正式な通知**。
   （8 バイト：`processed u32BE + total u32BE`。吸い出しの `draw_progressbar` と同一形式。）

### 3.2 DATA（6 + N バイト、N >= 1）

| バイト | 内容 |
|---|---|
| `[0]` | `0x03`（GB） |
| `[1]` | `0x01`（DATA） |
| `[2..5]` | このチャンクの開始オフセット（u32 BE）。0 から始めて連続すること |
| `[6..]` | セーブデータ N バイト |

デバイスの動作（順序通り）：

1. セッションが開始されていない → `PKT_ERROR "No restore session"`。
2. `offset != 受信済みバイト数` → RAM を無効化してセッション破棄 → `PKT_ERROR "Offset mismatch"`。
   ホストは **そのチャンクだけ送り直してはいけない**。`START` からやり直すこと。
3. `受信済み + N > total` → RAM を無効化してセッション破棄 → `PKT_ERROR "Restore overflow"`。
   ホストは `START` からやり直すこと。
4. MBC7：データを内部バッファ（512 バイト）にコピーするだけ。カートにはまだ書かない。
5. 通常 SRAM：1 バイトずつ書き込む。
   - バンク境界をまたぐとき `writeByte_GB(0x4000, bank)` でバンク切替
     （`bank = offset / bankSize`、`bankSize = lastByte - 0xA000 + 1`、
     アドレスは `0xA000 + (offset % bankSize)`）。
   - 書き込み直後に同じアドレスを読み直して照合する（デバイス側 verify、§6）。
     不一致はカウントするだけで、セッションは続く（1 バイトの不良で全体を捨てない）。
     MBC2（`romType == 6`）は下位 4 ビットだけを比較する（上位ニブルは `0xF` で読み戻るため）。
6. 受信済みバイト数を進め、`PKT_PROGRESS (受信済み, total)` を返す。

**チャンクサイズ**：データ部は **1024 バイトを推奨**。最大 2048 バイトまで。
デバイスは `loop()` でパケット全体を `malloc` するため、2048 バイトを超えるチャンクは送らないこと
（ペイロード長の上限は `len` フィールド上は 65535 だが、ATmega2560 の 8 KB SRAM では危険）。
最後のチャンクだけ端数（N < 1024）でよい。オフセットは常に「これまでに送った総バイト数」と等しいこと。

### 3.3 END（2 バイト）

| バイト | 内容 |
|---|---|
| `[0]` | `0x03`（GB） |
| `[1]` | `0x02`（END） |

デバイスの動作（順序通り）：

1. セッションが開始されていない → `PKT_ERROR "No restore session"`。
2. `受信済み != total`（足りない）→ RAM を無効化してセッション破棄 → `PKT_ERROR "Incomplete restore"`。
   ホストは `START` からやり直すこと。
3. MBC7：バッファしたイメージを EEPROM へ書き込む（`writeEEPROM_MBC7_GB()` と同一手順）：
   アンロック（EWEN）→ 全消去（ERAL、完了待ち）→ ワード単位で書き込み（各ワード完了待ち）→
   ロック（EWDS）→ RAM アクセス無効化。続けて EEPROM を読み直してバッファと比較する
   （`readEEPROM_MBC7_GB()` と同一の読み出し手順）。不一致があればエラーカウントへ。
   **EEPROM は書き込み前に全消去される**ため、END 処理が失敗すると古いセーブは失われる。
   その場合は書き戻しを最初からやり直せば復旧できる（§7 参照）。
4. 通常 SRAM：`writeByte_GB(0x0000, 0x00)` で RAM を無効化する。
5. エラーカウントが 0 より大きい → `PKT_ERROR "Verify failed: <N> errors"`。
   エラーカウントが 0 → `LOG "Save restore finished"` のあと `PKT_COMPLETE (len 0)`。

### 3.4 CMD_ABORT（0x12、ペイロードなし）

- 書き戻しセッションをキャンセルする。デバイスはカートの RAM を無効化し、セッションを破棄する。
  **応答パケットはない**（`COMPLETE` も `ERROR` も返らない）。
- セッションがなくても無害（何もしない）。ROM/セーブ吸い出し中の `ABORT` の意味は従来通り（無応答）。

## 4. ホストが送るデータ

### 4.1 サイズとバイト列

- 送るバイト列は `.sav` ファイルの内容そのもの。**吸い出した `.sav` とバイト単位で同一**。
  MBC7 も、吸い出し時のバイト順（ファイルに書かれた順）のまま送ること。
  デバイスは吸い出しと書き戻しで同じバッファ規約を使うため、エンディアン変換は不要。
- `.sav` に 48 バイトの RTC トレーラーが付いている場合（MusashiGB コアの `emu_sram_save` 形式）は、
  **トレーラーを除去してから送ること**。デバイスは SRAM バイトしか書けない。
  RTC の状態は書き戻せない（ゲーム内時計はリスタートする。吸い出し時と同じ制限）。
- ホストの想定サイズは、読み込んだ ROM のヘッダから `gbSRAMSize()` で求めること。
  デバイスの想定サイズとの対応は下表の通り（吸い出しと同じ値。MBC6 だけ扱いが違う）。

| カート種別 | `$0147` | `$0149` | 送るサイズ（`total`） |
|---|---|---|---|
| MBC2 | 5, 6 | — | 512 |
| SRAM 2 KB | 1, 2, 3, 8, 9, 11–13, 15–19, 21–23, 25–29 など | 1 | 0x800 |
| SRAM 8 KB | 同上 | 2（または `$0149==0` かつ type 8/9） | 0x2000 |
| SRAM 32 KB | 同上 | 3 | 0x8000 |
| SRAM 128 KB | 同上 | 4 | 0x20000 |
| SRAM 64 KB | 同上 | 5 | 0x10000 |
| MBC7 EEPROM | 34 | — | 256 または 512（デバイスが決定） |
| MBC6 | 32 | — | **対象外（送らないこと）** |
| SRAM なし | — | 0（type 8/9 以外） | 0（書き戻し不可） |

### 4.2 サイズ不一致時の対処

`START` に対して `PKT_ERROR "Size mismatch: host <H> device <D>"` が返った場合：

- MBC7（`$0147 == 34`）で、デバイスの数値が 256 または 512 の場合：
  ホストの想定は 512 固定の推測値だった可能性がある。**デバイスの数値 `<D>` を正として、
  そのサイズのデータを用意して `START` からやり直す**（`.sav` が 512 バイトなら先頭 `<D>` バイトを使う。
  ただし `.sav` が 256 バイトしかないのにデバイスが 512 を要求する場合は、そもそも別カートの
  セーブの疑いがあるため、やり直さずユーザーに確認を求めること）。
- それ以外の場合：カートと `.sav` の組み合わせが違う（別ゲームのセーブ、別サイズのカートなど）。
  やり直さず、エラーをユーザーに表示して終了すること。
  （`PKT_PROGRESS` の `total` を信じて送るサイズを変える、ということはしないこと。）

## 5. エラー一覧（デバイス → ホスト）

すべて `PKT_ERROR`。ペイロードは ASCII 文字列（NUL 終端なし）。

| メッセージ | 意味 | ホストの対処 |
|---|---|---|
| `Bad restore packet` | `payload[0] != 0x03` または長さ不足 | ホストのバグ。送らない |
| `Bad restore START` | START の長さ不足、または `fileType != 0x02` | ホストのバグ。送らない |
| `Cart has no SRAM` | カートに SRAM がない（`lastByte == 0`） | ユーザーに表示して終了 |
| `MBC6 restore not supported` | MBC6 カート（§7） | ユーザーに表示して終了 |
| `Size mismatch: host <H> device <D>` | サイズ不一致 | §4.2 参照 |
| `No restore session` | START していないのに DATA/END が来た | `START` からやり直す |
| `Offset mismatch` | DATA のオフセットが受信済みと不一致（セッション破棄済み） | `START` からやり直す |
| `Restore overflow` | 受信済み + N が総量を超過（セッション破棄済み） | `START` からやり直す |
| `Incomplete restore` | END 時点で受信済みが総量未満（セッション破棄済み） | `START` からやり直す |
| `Verify failed: <N> errors` | デバイス側の読み直し照合で N バイト不一致 | カートの接触・抜き差しを確認し、`START` からやり直す |
| `Unknown restore phase` | `phase` が 0x00/0x01/0x02 以外 | ホストのバグ。送らない |
| `CS Error` | パケットのチェックサム不一致（`loop()` から） | そのパケットは破棄された。**セッションの状態は変わらない**
  （START/DATA/END のどれかが届かなかった扱い）。送信側はタイムアウトで気づく。
  DATA パケットのチェックサムエラーの場合、デバイスは受信済みを進めていないため、
  ホストは同じオフセットの DATA を送り直してよい（`Offset mismatch` にはならない）。
  ただし START/END のチェックサムエラーは応答がないため、ホストはタイムアウトで検出して
  `START` からやり直すこと |

エラーが出た場合、デバイスは（`No restore session` / `Bad restore *` / `Unknown restore phase` を除き）
セッションを破棄しているか、開始していない。**エラー後の復旧は常に `START` からのやり直し**。
DATA パケット単位のリトライは、チェックサムエラーでデバイスに届かなかった場合に限る。

## 6. 検証（verify）

二段構え。どちらも実装すること。

1. **デバイス側 verify（自動）**：
   - 通常 SRAM：DATA フェーズで 1 バイト書くごとに読み直して照合。不一致はカウントされ、
     END 時に `Verify failed: <N> errors` として報告される。
   - MBC7：END フェーズで EEPROM 書き込み後に全ワード読み直して照合。同じく END 時に報告される。
2. **ホスト側 verify（必須）**：`COMPLETE` を受け取ったあと、**セーブ吸い出し（`START_DUMP` + `FILE_TYPE_RAM`）
   を実行してカートからセーブを再読込し、送ったバイト列と全バイト比較する**。
   不一致ならユーザーに「書き戻し後の確認で不一致」と表示する（吸い出したデータは残すこと）。
   再吸い出しには既存の `runSaveDumpSessionHeader` がそのまま使える。
   （MBC7 の場合、再吸い出しの期待サイズはデバイスの `PROGRESS total`（256/512）が正。）

## 7. 制限事項（ホスト実装と UI に反映すること）

- **MBC6 は書き戻し対象外**。理由：MBC6 のセーブは 32 KB SRAM + 1 MB フラッシュで、
  フラッシュ側は「セクタ消去→書き込み」の順序で、消去した時点で古いデータが失われる。
  ストリームしながらの消去は、転送が途中で止まると復旧不能な半壊れ状態を作る。
  対象タイトルは事実上 1〜2 本の超レアもの（`romType == 32`）のみで、費用対効果が合わない。
  デバイスは `MBC6 restore not supported` を返す。ホスト側も `$0147 == 32` のカートでは
  書き戻しメニューを出さないか、出した場合は開始前に断ること。**吸い出し（読み取り）は v2 のまま使える。**
- **RTC は書き戻せない**（§0、§4.1）。ポケモンクリスタル等のセーブを書き戻しても、ゲーム内時計はリスタートする。
- **MBC7 は消去してから書く**：END 時に EEPROM 全体を消去（ERAL）してから書き込む。
  END 処理が失敗すると古いセーブは失われるが、書き戻しを最初からやり直せば復旧できる。
  書き戻し中にカートを抜かないよう、UI に注意書きを出すこと。
- **書き戻し中のカート抜き差し・電源断は禁止**：途中まで書かれた SRAM/EEPROM は不定になる。
  復旧は書き戻しのやり直し（SRAM/MBC7 ともに全量を上書きするため、やり直せば直る）。
- **電池切れのカート**：書き込み自体はできるが、電源を切るとセーブが消える。
  これはカート側の電池の問題で、書き戻しではどうにもならない。
- デバイスは書き戻しで SD カードを使わない（`readSRAM_GB()` と違い、フォルダ作成や Arduino 内蔵 EEPROM への
  フォルダ番号書き込みは発生しない）。

## 8. タイムアウトの目安

- 500000 baud 8N1 の実効速度は約 50 KB/s。128 KB のセーブは転送だけで約 3 秒。
- `HANDSHAKE` 待ち：5 秒（吸い出しの `dumpHandshakeTimeout` と同じ）。
- パケット間の無応答（ストール）：**15 秒**（吸い出しの `dumpStallTimeout` と同じ）。
  DATA チャンクへの `PROGRESS` 応答が 15 秒なければ、セッションは失敗とみなす。
- セッション全体：**60 秒**。128 KB で 3 秒程度、MBC7（512 B）は EEPROM 書き込み込みで 1 秒程度のため、
  60 秒は十分な余裕。超えたら `CMD_ABORT` を送って終了すること。
- `END` 送信後の応答待ちも同じストール 15 秒／全体 60 秒の枠内で扱うこと。
  （MBC7 の END は EEPROM 消去＋書き込み＋読み直しのため、512 B でも 1 秒程度かかる。）

## 9. 具体例

### 9.1 8 KB セーブ（MBC1、$0149 == 2）の書き戻し

1. `IDENTIFY` → `HANDSHAKE`。
2. `CMD_SEND_DATA` START：`[03 00 02 00 00 20 00]`（total = 0x2000 = 8192）。
3. デバイス：`LOG` 数行 → `PROGRESS (0, 8192)`。
4. `DATA` × 8 回：オフセット `0, 1024, 2048, ..., 7168`、各 1024 バイト。
   応答は毎回 `PROGRESS (1024, 8192)`、`(2048, 8192)`、…、`(8192, 8192)`。
5. `END`：`[03 02]` → `LOG "Save restore finished"` → `COMPLETE`。
6. ホスト：セーブ吸い出しで 8192 バイト再読込 → 送った内容と全バイト比較 → 一致なら完了表示。

### 9.2 MBC7（ポケモンピンボール、512 バイト）の書き戻し

1. `IDENTIFY` → `HANDSHAKE`。
2. `CMD_SEND_DATA` START：`[03 00 02 00 00 02 00]`（total = 512。ホストの推測値）。
3. デバイスが 256 バイト品だった場合：`ERROR "Size mismatch: host 512 device 256"`。
   → ホストは先頭 256 バイトで `START` からやり直す（§4.2）。
   512 バイト品だった場合：`PROGRESS (0, 512)`。
4. `DATA` 1 回：オフセット 0、512 バイト → `PROGRESS (512, 512)`。
5. `END`：`[03 02]` → デバイスが EEPROM 消去→書き込み→読み直し照合 →
   `LOG "Save restore finished"` → `COMPLETE`。
6. ホスト：セーブ吸い出し（期待サイズ 512）で再読込 → 全バイト比較。

## 10. ホスト実装チェックリスト（Go, `src/host/`）

`dumpproto.go`（純粋ロジック、単体テスト可）：

- 定数：`dumpCmdSendData = 0x13`（すでにある）、フェーズ定数
  `dumpRestorePhaseStart = 0x00` / `dumpRestorePhaseData = 0x01` / `dumpRestorePhaseEnd = 0x02` を追加。
- `dumpGBSaveRestoreStartPayload(total int) []byte` — 7 バイト `[0x03, 0x00, 0x02, total BE]`。
- `dumpGBSaveRestoreDataPayload(offset int, chunk []byte) []byte` —
  `[0x03, 0x01, offset BE] + chunk`。chunk は 1024 バイト推奨、最大 2048 バイト。
- `dumpGBSaveRestoreEndPayload() []byte` — 2 バイト `[0x03, 0x02]`。
- `runSaveRestoreSession(ctx, rw, save []byte, cb)` — セッション本体：
  `IDENTIFY` → `HANDSHAKE` 待ち → `START` 送信 → `PROGRESS (0, total)` 待ち
  （`LOG` は表示に回す。`ERROR` が来たら即失敗。`Size mismatch` は §4.2 の手順で
  MBC7 の場合のみデバイス数値でリトライ）→ `DATA` を 1024 バイトずつ送信し、
  各応答の `PROGRESS` で受信済みを確認（オフセットと一致しない応答は異常）→
  `END` 送信 → `COMPLETE` 待ち（`ERROR "Verify failed..."` なら失敗）。
  タイムアウトは `dumpHandshakeTimeout`（5 秒）、`dumpStallTimeout`（15 秒）、
  全体 60 秒（新規。吸い出しの `dumpOverallTimeout` 300 秒とは別枠）。
  キャンセル時は `CMD_ABORT` を送る（`runDumpSessionKind` と同じパターン）。
- 送信する `save` は、`.sav` から RTC トレーラー（48 バイト）を除去したもの。
  `emu_sram_load` 形式（`ramSize` + 任意の 48 バイトトレーラー）からの除去は、
  期待サイズ（`gbSRAMSize`）とファイルサイズの差が 48 の場合に先頭 `ramSize` バイトを使う。
  MBC6（type 32）は開始前に拒否する（`runSaveRestoreSession` の冒頭で
  「MBC6 の書き戻しは未対応です」と返す）。

`dumper.go`（Windows、セッション + UI）：

- 書き戻しの入口：メニュー項目（例：「セーブデータの書き戻し」）。対象は**現在ロード中の ROM の `.sav`**
  （`saves/<romBase>.sav`）。ROM がロードされていない場合は先に ROM をロードさせる。
- 書き込み前に確認ダイアログを出すこと（カートのセーブを上書きするため。MBC7 では消去が入るため特に）。
  現在の `.sav` ファイルは書き戻しでは変更しない（読み取りだけ）。
- 成功したら、ホスト側 verify（§6-2）の結果も含めて完了表示する。
  失敗したらデバイスのエラーメッセージをそのまま表示する。

テスト（`dumpproto_test.go`、既存の `dumppty_test.go` パターンでフェイクシリアルを使う）：

- START/DATA/END ペイロードのバイト列。
- 正常セッション：START → DATA × N → END → COMPLETE（`PROGRESS` の受信済みが進むこと）。
- `Size mismatch`（MBC7、512→256）→ デバイス数値でリトライして成功すること。
- `Offset mismatch` → `START` からのやり直しになること（DATA 単体の再送では復旧しないこと）。
- `Verify failed` → エラーとして返ること。
- `Cart has no SRAM` / `MBC6 restore not supported` → 開始前に失敗すること。
- RTC トレーラー付き `.sav`（`ramSize + 48`）→ 48 バイト除去されて送られること。

## 11. 参照（ファームウェア側）

- `software/DEVICE/src/main.cpp`：`handleCommand` の `CMD_SEND_DATA` ケースと
  `restoreActive` / `restoreRomType` / `restoreTotal` / `restoreReceived` / `restoreErrors` /
  `restoreBankSize` / `restoreMbc7Buf` / `restoreReadU32BE()` / `restoreAbort()`。
  RAM 有効化の手順は `oscr/GB.hpp` の `writeSRAM_GB()`（1428 行付近）と同一。
  MBC7 の EEPROM 手順は `writeEEPROM_MBC7_GB()`（1771 行付近）と同一。
  読み直し照合の読み出し手順は `readEEPROM_MBC7_GB()`（1714 行付近）と同一。
- `software/DEVICE/src/Protocol.h`：`CMD_SEND_DATA 0x13`、`FILE_TYPE_RAM 0x02`、
  `PKT_PROGRESS 0x24`（8 バイト：processed u32BE + total u32BE）。
- `software/DEVICE/src/IOShim.cpp`：`draw_progressbar()`（`PKT_PROGRESS` の送信）。
- 研究記録：`tests/save_dump_research.md` の (c)（書き戻しの項）。
- 吸い出し v2 パッチ：`tests/save_dump_firmware.patch`（このパッチの前提）。
