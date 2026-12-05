# BIOS フォルダ / BIOS folder

## 日本語

このフォルダは、ユーザーが**自分で正規にダンプした**ゲームボーイの BIOS（ブート ROM）を置く場所です。

**MusashiGB は BIOS を同梱しません。** ブート ROM の配布は日本では違法のため、MusashiGB には BIOS ファイルは含まれていません。BIOS ファイルをこのフォルダに置かないでください、という意味ではなく、**自分でダンプした BIOS をここに置く**ためのフォルダです。

### 対応するファイル名とサイズ

| ファイル名 | 対象 | サイズ |
|---|---|---|
| `dmg_boot.bin` / `DMG_ROM.bin` / `dmg.bin` | DMG（初代ゲームボーイ） | 256 バイト |
| `cgb_boot.bin` / `CGB_ROM.bin` / `cgb.bin` | CGB（ゲームボーイカラー） | 2304 バイト |

上記のいずれかのファイルがこのフォルダにあると、MusashiGB は起動時にそれを読み込み、ブート ROM として使います。DMG 用と CGB 用の両方を置くこともできます（ゲームの種類に応じて使い分けられます）。

### BIOS がない場合

BIOS ファイルがない場合は、MusashiGB は**内蔵のブート再実装**（Nintendo ロゴの表示と起動時のレジスタ初期化）で動作します。ゲームは通常通り遊べます。

### BIOS を使わないようにするには

`config.ini` に `bios=0` と書くと、フォルダに BIOS ファイルがあっても読み込まず、内蔵のブート再実装で動作します。既定値は `bios=1`（BIOS があれば使う）です。

### 注意

- BIOS ファイルは、**自分が所有するゲームボーイ本体から自分でダンプしたもの**だけを使ってください。他人から入手した BIOS ファイルや、インターネットからダウンロードした BIOS ファイルは使わないでください。
- BIOS ファイルを MusashiGB の配布物に含めたり、他人に渡したりしないでください。

---

## English

This folder is where you place a BIOS (boot ROM) that **you dumped yourself** from your own Game Boy.

**MusashiGB does not bundle a BIOS.** Distributing boot ROMs is illegal in Japan, so no BIOS file is included with MusashiGB. This folder exists so that you can place a BIOS you dumped yourself.

### Supported file names and sizes

| File name | Target | Size |
|---|---|---|
| `dmg_boot.bin` / `DMG_ROM.bin` / `dmg.bin` | DMG (original Game Boy) | 256 bytes |
| `cgb_boot.bin` / `CGB_ROM.bin` / `cgb.bin` | CGB (Game Boy Color) | 2304 bytes |

If any of the above files are present in this folder, MusashiGB loads them at startup and uses them as the boot ROM. You can place both a DMG and a CGB BIOS; the appropriate one is used depending on the game.

### When no BIOS is present

If no BIOS file is present, MusashiGB runs with its **built-in boot reimplementation** (Nintendo logo display and boot-time register initialization). Games play normally.

### To disable BIOS use

Write `bios=0` in `config.ini` and MusashiGB will not load BIOS files even if they are present in this folder, using the built-in boot reimplementation instead. The default is `bios=1` (use a BIOS if present).

### Note

- Only use a BIOS file that **you dumped yourself from a Game Boy you own**. Do not use BIOS files obtained from other people or downloaded from the internet.
- Do not include BIOS files in MusashiGB distributions or give them to other people.
