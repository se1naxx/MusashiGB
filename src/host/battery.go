// Real Battery の電池切れ演出（0.8.7）— ホスト側の音の部分。
//
// 画面のフェードは Real Battery プラグイン（filter API v1）がやる。
// プラグインは FilterApi.batteryLevel で「画面の見え方」を 0〜1000 で
// 返す（1000 = 通常、0 = 完全に白へフェード済み）。本体は独自のタイ
// マーでフェードしない：このファイルの関数だけが batteryLevel を音に
// 反映させる。プラグインは視覚フェードと同じ曲線で batteryLevel を返
// す（10 分おためしでは、最初の約 9 分は 1000 のまま、最後の約 1 分で
// 1000 から 0 になる）ので、画面と音が同期する。電池の残量そのもの
// （直線的に減る値）ではない。
//
// 音量は batteryVolume で batteryLevel/1000 を掛けるだけ。電池が切
// れた瞬間（前回 >0 から今回 0 への遷移）には batteryClickDue が真に
// なり、ホストが batteryClickSamples() の短いクリック音を一度だけ鳴
// らす。電池切れ時はゲーム音の実効音量が 0 なので、クリックだけが聞
// こえる。
//
// このファイルは純粋関数だけ（プラットフォーム非依存）なので、Linux
// でも単体テストできる。音声 Push への配線は filter_windows.go
// （appNoteBatteryLevel）と main.go / link.go / dbgwin.go。

package main

// batteryLevelFull is the battery level for "no fade" (1000).
// A plugin that has no batteryLevel is treated as this value.
const batteryLevelFull uint32 = 1000

// batteryVolume scales the configured volume (0..100) by the battery
// level (0..1000): full level leaves it unchanged, 0 silences it.
// Integer math only — no float is involved anywhere in this path.
func batteryVolume(vol int, level uint32) int {
	if level >= batteryLevelFull {
		return vol
	}
	return vol * int(level) / int(batteryLevelFull)
}

// batteryClickDue reports whether the battery just died: the level
// fell from above 0 to 0. The caller keeps the previous level and
// plays the click once when this returns true.
func batteryClickDue(prev, level uint32) bool {
	return prev > 0 && level == 0
}

// batteryClickLen is the click length in stereo frames (~8 ms at
// 48 kHz): short enough to sound like a "プチッ" pop, long enough
// to carry the noise burst.
const batteryClickLen = 384

// batteryClickSamples synthesises the "プチッ" click: ~8 ms of white
// noise with a sharp exponential decay (first sample near full scale,
// inaudible by the end). Stereo interleaved, same sample on both
// channels. Deterministic (fixed-seed xorshift) so tests can check
// its shape. Pushed through app.audio.Push like any other chunk, so
// the configured volume (not the battery-faded one) applies.
func batteryClickSamples() []int16 {
	out := make([]int16, batteryClickLen*2)
	state := uint32(0x12345678) // fixed seed: deterministic
	amp := 30000.0
	for i := 0; i < batteryClickLen; i++ {
		// xorshift32 white noise, -1..1.
		state ^= state << 13
		state ^= state >> 17
		state ^= state << 5
		n := float64(int32(state)) / 2147483648.0
		s := int16(n * amp)
		out[i*2] = s
		out[i*2+1] = s
		amp *= 0.985 // ~e^-5.8 over the burst: silent by the end
	}
	return out
}
