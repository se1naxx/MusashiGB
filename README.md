# MusashiGB

プラグイン方式のゲームボーイ / ゲームボーイカラー エミュレータ（Windows 10/11 64bit）。
カートリッジの吸い出し（ROM・セーブ）→ そのまま起動して遊ぶ → 引っかかったらライブデバッガで調べる、までを 1 本のソフトで。日本語 / 英語の UI。

A plugin-based Game Boy / Game Boy Color emulator for Windows. Dump a cartridge (ROM + save), play it, and inspect it with a live debugger — in one program, with a Japanese UI.

## 名前について

MusashiGB という名前は、作者の愛犬ムサシからとりました。
ムサシの名前がこの先もずっと残るように、という願いをこめています。
どうか、このソフトを悪いことに使わないでください。

## 対応範囲

- ゲームボーイ（白黒）とゲームボーイカラー：倍速モード、VRAM/WRAM バンク、HDMA など
- スーパーゲームボーイ：カラーパレット・ボーダー表示・マルチプレイ（コア側）
- 機種選択：自動 / DMG0 / DMG / MGB / SGB / SGB2 / CGB
- カートリッジ：ROM のみ / MBC1 / MBC1M / MBC2 / MBC3（時計つき）/ MBC30 / MBC5 / TAMA5（時計つき）/ HuC1 / HuC3（時計つき）
- カートリッジ拡張：plugins フォルダに `cart_*.dll` を置くと、その種類のカートリッジが動きます（MBC7 などは別配布のプラグインが必要です）
- 吸い出し機プラグイン：`dumper_*.dll` でカートリッジの ROM・セーブを吸い出せます
- 画面フィルター：内蔵 5 種＋プラグイン（`filter_*.dll`）

## 精度の目安

- 自前マニフェスト（Mooneye・Mealybug・Blargg・dmg-acid2 など全 163 本）：143 本合格
- Mooneye: 82/105　Mealybug-tearoom-tests（DMG）: 24/24　dmg-acid2: 参照画像と完全一致
- Blargg: cpu_instrs / instr_timing / mem_timing / halt_bug / dmg_sound / cgb_sound 合格

## ダウンロード

- 本体：[MusashiGB の Releases](https://github.com/se1naxx/MusashiGB/releases) から最新の zip をダウンロードして展開するだけです。
- プラグイン：公式プラグイン集 [etc_Plug-in の Releases](https://github.com/se1naxx/etc_Plug-in/releases) から zip をダウンロードし、plugins フォルダを MusashiGB のフォルダに上書きしてください。

ROM は同梱されていません。自分で吸い出した ROM を `roms` フォルダに入れて遊んでください。ブート ROM も同梱されていません（自分のダンプを `bios` フォルダに置けます）。

詳しい使い方は zip の中の README.txt（日本語）/ README_EN.txt（英語）を見てください。

## プラグイン

公式プラグイン集 [etc_Plug-in](https://github.com/se1naxx/etc_Plug-in)（ジャイロ操作・吸い出し機）。プラグインの作り方は [etc_Plug-in の PLUGIN_GUIDE.md](https://github.com/se1naxx/etc_Plug-in/blob/main/docs/PLUGIN_GUIDE.md) を参照してください。

## ライセンス

MIT License — KuroiLoliko (MusashiGBProject)
連絡先: otayori@kuroiloliko.com　ホームページ: https://kuroiloliko.com/

APU の一部（CH4 カウンタモデル、矩形波のトリガ遅延＋起動抑制）は SameBoy（Expat ライセンス）から派生しています。詳細は LICENSE-SameBoy.txt を参照してください。
