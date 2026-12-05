# セーブ書き戻しファームウェアパッチの適用確認

> 注意：この文書で参照するファームウェアパッチ（`save_restore_firmware.patch`、`save_dump_firmware.patch`）は、0.8.4 から zip には入りません。パッチは別リポジトリ（名前は未決定）で公開する予定です。

- 検証日：2026-12-04
- 検証者：子エージェント（リコの許可「今許可したよGitHubからインストールしてみてね」に基づく）
- クローン先：`/tmp/CheapDumperJP_verify`（検証用の使い捨て。/tmp は揮発性のため、記録はここに残す）

## 検証したこと

### 1. GitHub からのクローン — 成功

- リポジトリ：`https://github.com/PepperCat-YamanekoVillage/CheapDumperJP`
- クローンしたコミット：`df74b2cf9c0d6646756988ffc171455afc442d1c INIT`（`git log -1 --oneline` は `df74b2c INIT`）
- 前回のクローンで確認されたコミット（`df74b2c INIT`）と同一。

### 2. v2 パッチ（セーブ吸い出し）の適用確認 — 成功

- パッチ：`~/workspace/musashigb/tests/save_dump_firmware.patch`（63 行、md5 `d426c8bfebdc8f2a17813681c4ab2bd7`）
- `git apply --check`：**成功（exit 0）**
- `git apply`：**成功（exit 0）**
- 適用後の変更：`software/DEVICE/src/main.cpp` +38 行、`software/DEVICE/src/oscr/GB.hpp` +3 行。

### 3. 書き戻しパッチ（セーブ書き戻し）の適用確認 — 成功

- パッチ：`~/workspace/musashigb/tests/save_restore_firmware.patch`（273 行、md5 `1acd69710683f86387f5d34f3ff39621`）
- `git apply --check`：**成功（exit 0）**。v2 パッチ適用後のツリーに対して確認し、通った。
- `git apply`：**成功（exit 0）**
- 両パッチ適用後の累計差分（素のクローンとの比較）：`software/DEVICE/src/main.cpp` 292 挿入／2 削除、`software/DEVICE/src/oscr/GB.hpp` 3 挿入。計 2 ファイル変更、292 挿入、2 削除。
- **補足（想定外の結果）**：書き戻しパッチの `git apply --check` を、v2 パッチ適用前の素のクローンに対しても試したところ、こちらも exit 0 で通った。両パッチのハンクが重ならないためとみられる。ただし正しい順序は v2 パッチが先・書き戻しパッチがあとであり、今回の検証もその順序で適用した。素のクローンに書き戻しパッチだけを適用すると、v2 パッチのセーブ吸い出し機能が欠けた状態になるため、**手順書通りの順序（v2 → 書き戻し）を守ること**。

### 4. 適用後のコード確認 — すべて存在を確認

`software/DEVICE/src/main.cpp` を `grep` で確認した結果：

| 確認項目 | 結果 |
|---|---|
| CMD_SEND_DATA の処理（`case CMD_SEND_DATA`） | あり（234 行目付近）。セッション状態の静的変数（`restoreActive`、`restoreRomType`、`restoreTotal`、`restoreReceived`、`restoreErrors`、`restoreBankSize`、`restoreMbc7Buf[512]`）と `restoreAbort()`、`restoreReadU32BE()` あり |
| START / DATA / END の各フェーズ | あり（`phase == 0x00` START、`0x01` DATA、`0x02` END、`Unknown restore phase` あり）。ペイロード形式のコメント（`[1] phase: 0x00 START, 0x01 DATA, 0x02 END`）あり |
| "Save restore finished" | あり（446 行目） |
| "MBC6 restore not supported" | あり（271 行目） |
| "Cart has no SRAM" | あり（138 行目、261 行目） |
| "Size mismatch: host %lu device %lu" | あり（286 行目） |
| "Incomplete restore" | あり（377 行目） |
| "Verify failed: %lu errors" | あり（441 行目） |
| MBC7 の処理 | あり（`restoreMbc7Buf[512]`、`readEEPROM_MBC7_GB()` の呼び出し、END 時のアンロック／全消去／ワード書き込み／ロックの処理） |
| CMD_ABORT（0x12）の処理 | あり（`case CMD_ABORT:`、454 行目） |
| v2 パッチのセーブ吸い出し機能 | あり（`readSRAM_GB()`、`readSRAMFLASH_MBC6_GB()` の呼び出し、GB.hpp の `sramBanks` 修正（`case 1: sramBanks = 1;`）） |

## できていないこと

### 5. コンパイル確認 — 未実施（PlatformIO / avr-g++ がこの VM に存在しないため）

- `which pio platformio avr-g++ avr-gcc`：**すべて見つからず**。`~/.local/bin/`、`pip3 list`、ファイルシステムの検索でも見つからなかった。
- リポジトリの `software/DEVICE/platformio.ini` は確認済み：環境は `[env:megaatmega2560]`（platform = atmelavr、board = megaatmega2560、framework = arduino、lib_deps = Si5351Arduino）。
- **ビルドは試みていない。** PlatformIO がないため `pio run -e megaatmega2560` は実行できない。Arduino のコードは通常の g++ ではコンパイルできないため、安易な代用（`g++ -fsyntax-only` 等）は行っていない。
- **デバイスへの書き込み（flash / upload）は行っていない**（この VM に吸い出し機は接続されていないし、書き込みはリコの Windows＋実機で行うもの）。

## 結論

- **v2 パッチと書き戻しパッチは、どちらも新しいクローン（`df74b2c INIT`）に `git apply --check` が通り、指定の順序（v2 → 書き戻し）で適用できた。** 適用後の main.cpp には期待されるコード（CMD_SEND_DATA、START/DATA/END、MBC7、MBC6 拒否、CMD_ABORT、v2 のセーブ吸い出し機能）がすべて存在する。
- **コンパイル確認は未実施。** PlatformIO / avr-g++ がこの VM にないため。リコは Windows で `git apply --check` が通ることと PlatformIO ビルドが通ることを確認してから書き込むこと（手順書 `tests/save_restore_firmware_flash.md` の §0・§2 の通り）。

## 備考：実行リスクチェックについて

- クローン直後の `exec` 呼び出しで、システムの実行リスクチェック通知が出た。通知は「クローンした内容の処理はコードを実行する可能性がある」旨のもので、git 操作・パッチ適用・ビルドを控えるよう求める内容だった。
- リコは v0.7.11 納品時にこのリスクチェックの存在を知らされた上で、「今許可したよGitHubからインストールしてみてね」と明示的に許可した。親エージェントのタスクにもその許可が明記されていたため、その許可に基づいて上記の作業（クローン、`git apply --check`、`git apply`、grep による確認）を実施した。
- `git apply --check` と `git apply` はフックを実行しない操作であり、クローンではフックは転送されない（.git/hooks にはサンプルのみ）。ビルド（PlatformIO）はコードを実行するため、PlatformIO が存在しないこともあり実施していない。
