# CheapDumperJP ファームウェアパッチ — セーブ書き戻し（リストア）

> 注意：この文書で参照するファームウェアパッチ（`save_restore_firmware.patch`、`save_dump_firmware.patch`）は、0.8.4 から zip には入りません。パッチは別リポジトリ（名前は未決定）で公開する予定です。

MusashiGB v0.7.11 用。パッチ本体は `save_restore_firmware.patch`。
**このパッチはセーブの書き戻し（リストア）を追加する。**
セーブ吸い出し（読み取り）は v2 パッチ（`save_dump_firmware.patch`）のまま。

## 0. まず確認：パッチの適用チェックは済んでいます（必読）

このパッチは手作業で作成したものです。2026-12-04 に、リコの許可のもと
フレッシュクローンへの適用確認が済みました（記録：`save_restore_patch_verify.md`）。

- クローン：`https://github.com/PepperCat-YamanekoVillage/CheapDumperJP`、コミット `df74b2c INIT`
- v2 パッチ（`save_dump_firmware.patch`）：`git apply --check` 成功、`git apply` 成功
- 書き戻しパッチ（`save_restore_firmware.patch`）：v2 適用後のツリーに対して
  `git apply --check` 成功、`git apply` 成功。両パッチ適用後の累計差分は
  main.cpp 292 挿入／2 削除、GB.hpp 3 挿入
- 適用後の main.cpp に CMD_SEND_DATA の処理・各フェーズ・MBC7 処理・CMD_ABORT などが
  存在することも grep で確認済み

**補足**：書き戻しパッチの `git apply --check` を、v2 適用前の素のクローンに対しても
試したところ、こちらも通ってしまいました（両パッチのハンクが重ならないため）。
ただし正しい順序は v2 が先・書き戻しがあとです。素のクローンに書き戻しパッチだけを
適用すると、v2 のセーブ吸い出し機能が欠けた状態になります。**手順書通りの順序
（v2 → 書き戻し）を守ってください。**

**PlatformIO でのビルド確認はまだ済んでいません**（この VM に PlatformIO / avr-g++ が
存在しないため）。**書き込む前に、必ずリコの Windows 側で PlatformIO ビルドが
通ることを確認してください。** ビルドエラーが出たら、書き込みはせずに Muse に報告してください。

## 1. 変更内容（1ファイル）

| ファイル | 変更 |
|---|---|
| `software/DEVICE/src/main.cpp` | `CMD_SEND_DATA (0x13)` の空スタブを、書き戻しのステートマシンに置き換え（純増 +249 行）。`CMD_ABORT` 時のセッション破棄も追加。既存の ROM 吸い出し・セーブ吸い出し部分は変更なし |

`GB.hpp` の変更はない（v2 パッチの `case 1` 追加が前提）。

### main.cpp の動作（`CMD_SEND_DATA`、フェーズ方式）

セッションは `START → DATA × N → END` の 3 フェーズ。詳細は `save_restore_protocol.md`。

- `START`（7 バイト `[0x03][0x00][0x02][total BE]`）：
  `setup_GB()` → SRAM なしなら `PKT_ERROR "Cart has no SRAM"` →
  MBC6 なら `PKT_ERROR "MBC6 restore not supported"` →
  サイズ不一致なら `PKT_ERROR "Size mismatch: host <H> device <D>"` →
  一致したら RAM 有効化 → `PKT_PROGRESS (0, total)`。
- `DATA`（`[0x03][0x01][offset BE][データ N バイト]`、N は 1024 推奨・最大 2048）：
  オフセット順に書き込み。1 バイト書くごとに読み直して照合（MBC2 は下位 4 ビットだけ比較）。
  MBC7 は内部バッファにためるだけ。毎回 `PKT_PROGRESS (受信済み, total)` を返す。
- `END`（2 バイト `[0x03][0x02]`）：
  MBC7 は EEPROM のアンロック→全消去→書き込み→読み直し照合。
  通常 SRAM は RAM 無効化。照合エラーがあれば `PKT_ERROR "Verify failed: <N> errors"`、
  なければ `PKT_COMPLETE`。
- `CMD_ABORT`：書き戻しセッションを破棄（RAM 無効化）。応答パケットなし。

### 対象と対象外

- 対象：通常の SRAM（MBC1/2/3/5、MMM01 など）と MBC7 EEPROM（256/512 バイト）。
- **対象外：MBC6**（`romType == 32`）。理由はプロトコル仕様書 §7 参照。
  フラッシュの消去を伴うため、ストリームしながらの書き戻しは危険と判断した。
  MBC6 の吸い出し（読み取り）は v2 のまま使える。

## 2. パッチの適用

**順番が重要**：まず v2 パッチ、次に書き戻しパッチ。

```sh
git clone https://github.com/PepperCat-YamanekoVillage/CheapDumperJP.git
cd CheapDumperJP
git apply --check /path/to/save_dump_firmware.patch   # まずチェック（出力なし＝OK）
git apply /path/to/save_dump_firmware.patch            # v2 を適用
git apply --check /path/to/save_restore_firmware.patch # 書き戻しパッチのチェック（出力なし＝OK）
git apply /path/to/save_restore_firmware.patch          # 書き戻しパッチを適用
git diff --stat                                        # main.cpp だけが変わっていることを確認
```

- v2 パッチがすでに適用済みのクローン（または v2 を書き込んだ Arduino のソース）に、
  書き戻しパッチだけを適用してもよい。その場合も `git apply --check` を先に行うこと。
- `git apply --check` が通らなければ書き込みは中止し、Muse に報告すること。
  （このパッチは v2 パッチ適用後の行番号で作られているため、**v2 なしの素のクローンには適用できない**。
  ハンク 2 の行番号がずれて失敗するのが正常。順番を間違えていないか確認すること。）

手動で適用する場合：パッチ内の `+` の行だけを、指定の場所に書き写す。
`main.cpp` は `sendPacket()` の直後（`handleCommand()` の前）と、
`handleCommand()` 末尾の `case CMD_SEND_DATA:` のスタブ部分。

## 3. ビルドと書き込み（PlatformIO）

```sh
cd CheapDumperJP/software/DEVICE
pio run -e megaatmega2560 -t upload
```

- 環境名は `platformio.ini` の `[env:megaatmega2560]`（Arduino Mega 2560）。
  VS Code + PlatformIO の場合はプロジェクトフォルダ `software/DEVICE` を開き、
  いつも通りの Upload ボタンでよい。
- Arduino を USB でつないでから実行すること。COM ポートが違う場合は
  `platformio.ini` に `upload_port` を指定するか、PlatformIO の自動検出に任せる。
- ビルドエラーが出たら、書き込みはせずに内容を Muse に報告すること。

## 4. 動作確認（書き込み後）

ホスト側（MusashiGB）の書き戻し機能は別途実装されるため、ここではファームウェア単体で
確認できる範囲と、ホスト実装後に行う確認を分けて書く。

### 4.1 書き込み直後に確認すること（ファームウェアの退行チェック）

1. ROM 吸い出しを 1 回試し、従来通り動くことを確認する（このパッチは ROM 吸い出しに触っていない）。
2. セーブ吸い出しを 1 回試し、v2 と同じく動くことを確認する
   （例：DQ1&2 でセーブ吸い出しが成功すること。`PKT_PROGRESS` → データ転送 → `PKT_COMPLETE`）。
3. SRAM なしカートでセーブ吸い出しを試すと、エラー `Cart has no SRAM` が出て終了する。

### 4.2 ホスト実装後に確認すること（書き戻しの確認）

1. **DQ1&2 で書き戻し→再吸い出しの比較**：
   DQ1&2 のセーブを吸い出し（A）→ 別名で保存 → 書き戻しでカートに戻す →
   もう一度吸い出し（B）→ A と B がバイト単位で一致すること。
   これが書き戻しの最も基本的な確認。
2. **ポケモンピンボール（MBC7）で書き戻し→再吸い出しの比較**：
   MBC7（512 バイト）の書き戻しが動くこと。EEPROM の消去→書き込み→照合が通ること。
3. **サイズ不一致の確認**：別ゲームのセーブ（サイズ違い）で書き戻しを試すと、
   `Size mismatch: host <H> device <D>` で止まり、カートのセーブが壊れていないこと
   （START 時点では何も書いていないため）。
4. **SRAM なしカートでの確認**：書き戻しを試すと `Cart has no SRAM` で止まること。
5. **MBC6 カートでの確認**（持っていれば）：書き戻しを試すと
   `MBC6 restore not supported` で止まること。吸い出しは従来通り動くこと。

## 5. 制限事項（必ず読むこと）

- **MBC6 の書き戻しはできない**：このパッチは対象外としている。
  吸い出し（読み取り）は v2 のまま使える。
- **RTC（リアルタイムクロック）は書き戻せない**：ファームウェアに MBC3 RTC を書く
  コードは存在しない。ポケットモンスター クリスタルなどのセーブを書き戻しても、
  **ゲーム内時計はリスタートする**（時刻が保存されないため）。これは仕様（吸い出し時と同じ制限）。
- **MBC7 は消去してから書く**：END 時に EEPROM 全体を消去してから書き込む。
  書き戻し中にカートを抜いたり電源を切ったりすると、古いセーブが失われた状態になる。
  その場合は書き戻しを最初からやり直せば復旧できる。
- **書き戻し中のカート抜き差し・電源断は禁止**：途中まで書かれた SRAM/EEPROM は不定になる。
  復旧は書き戻しのやり直し（全量を上書きするため、やり直せば直る）。
- **Arduino の EEPROM への書き込み**：書き戻しでは SD カードを使わないため、
  `readSRAM_GB()` のようなフォルダ番号の書き込みは発生しない。
- **電池切れのカート**：書き込み自体はできるが、電源を切るとセーブが消える。
  カート側の電池の問題で、書き戻しではどうにもならない。
