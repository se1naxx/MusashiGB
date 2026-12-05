// 三段階ランブルの強さマッピング (ポータブル、ビルドタグなし)。
//
// ゲームボーイのランブルカートはオン・オフの 1 ビットしか出さない。
// ゲームはそのビットを数フレーム単位で高速にオン・オフすることで
// 擬似的な強弱を表現している (『ポケモンピンボール』では Strong /
// Light / Off の設定があり、ヒットの強さに応じて振動のニュアンスを
// 変えている)。そのため、直近のフレームのオン率 (デューティ比) を
// 見て弱・中・強の 3 段階に変換する。元のゲームボーイにはない段階的
// な振動で、エミュレータによる拡張である。
//
// このファイルは Windows 固有の送信処理 (rumble.go) から分離してあり、
// Linux 上の go test でも検証できる。

package main

// ランブルの段階 (0=オフ、1=弱、2=中、3=強)。rumbleLastSent でも同じ
// 値を使う。
const (
	rumbleOff    = 0
	rumbleWeak   = 1
	rumbleMedium = 2
	rumbleStrong = 3
)

// デューティ比のウィンドウと、段階へのしきい値。
//
// 単発の振動は 2〜30 フレームと短いため、ウィンドウが長いと短いパルス
// が薄まってしまう。8 フレームを既定とする。
//
//   - オン 0 フレーム → オフ
//   - オン 1〜2 フレーム (オン率 1/3 未満) → 弱
//   - オン 3〜5 フレーム (オン率 1/3〜2/3) → 中
//   - オン 6〜8 フレーム (オン率 2/3 超) → 強
const rumbleWindowFrames = 8

// 最低保持時間 (フレーム)。ランブルが 0 → 1 に立ち上がった瞬間に
// タイマーをこのフレーム数にセットし、たとえ 1 フレーム後にゲーム側が
// ビットを 0 に戻しても、ホスト側では最低このフレーム数は ON 状態を
// 維持する。大モーターは偏心ウェイトが重く、静止状態から振動が手に
// 伝わるまで約 30〜50 ms (約 2〜3 フレーム) のタイムラグがあるのに対し、
// バンパーヒットなどの最短の振動は 1〜2 フレーム (約 16.7〜33.3 ms)
// しかない。そのままビットを流すと重りが動き出した瞬間に OFF になって
// 1 回転もできず無振動になるため、4 フレーム (約 65 ms) の保持で
// 大モーターが確実に半回転〜1 回転するようにする。
//
// タイマー延長: タイマーが切れる前に次の ON (段階が 0 以外) が来れば
// タイマーを再セットする (rumbleLeveler.push を参照)。長い振動は
// ON が続く限りタイマーが延長され続けるため、挙動は変わらない。
//
// 8 フレームのウィンドウ自体も短いパルスを引き延ばす (ウィンドウ内に
// ON フレームが残っている間は段階が 0 にならない) ため、通常は
// ウィンドウの方が長く効き、最低保持時間はウィンドウを将来短くした
// 場合などに備えた安全網としても働く。
const rumbleMinHoldFrames = 4

// Xbox のモーター値 (0〜65535)。小モーター = wRightMotorSpeed、
// 大モーター = wLeftMotorSpeed。弱・中・強は両モーターの速度を変えるの
// ではなく、使うモーターを変えることで表現する (弱=小のみ、中=小
// アシスト+大、強=両方)。最終プリセット (作者指定)。
//
//   - 弱の小 40000: 小モーターは軽くて反応が速く、35000〜45000 あたりが
//     実機カートリッジに一番近い「軽快なブルッ」。65535 まで上げると
//     「中」の大モーターよりうるさく・強く感じる逆転現象が起きるため
//     少し抑えめにする。
//   - 中の大 38000 + 小 18000 (アシスト駆動): 大モーターは重りが大きく、
//     低い数値だと立ち上がりが鈍くなる。32768〜42000 あたりにすると、
//     バンパーヒットなどの短い振動でもしっかり手応えがあり、「弱」より
//     明確に重厚になる。小モーターを少し混ぜることで、立ち上がりの最初
//     の 1〜2 フレームは反応の速い小モーターが即座に「ブルッ」と反応し、
//     3 フレーム目以降から大モーターの重い振動が追いついてくるため、
//     体感上の遅延や不発がなくなる。
//   - 強の小 60000・大 55000: 高周波と低周波が合わさった迫力のあるフル
//     振動。両方とも最大にしないのは、暴れすぎを防ぐため。
const (
	xboxWeakSmallMotor   = 40000
	xboxWeakLargeMotor   = 0
	xboxMediumSmallMotor = 18000
	xboxMediumLargeMotor = 38000
	xboxStrongSmallMotor = 60000
	xboxStrongLargeMotor = 55000
)

// DS4 のモーター値 (0〜255)。Xbox の値を 257 で割ってスケーリングする。
// 弱・中は四捨五入、強は切り捨て (作者指定)。
const (
	// 40000/257 = 155.64 → 四捨五入で 156 (整数除算だと 155 になる)。
	ds4WeakSmallMotor = (xboxWeakSmallMotor + 128) / 257
	ds4WeakLargeMotor = 0
	// 18000/257 = 70.04 → 切り捨てで 70。
	ds4MediumSmallMotor = xboxMediumSmallMotor / 257
	// 38000/257 = 147.86 → 四捨五入で 148 (整数除算だと 147 になる)。
	ds4MediumLargeMotor = (xboxMediumLargeMotor + 128) / 257
	// 60000/257 = 233.46 → 切り捨てで 233。
	ds4StrongSmallMotor = xboxStrongSmallMotor / 257
	// 55000/257 = 214.01 → 切り捨てで 214。
	ds4StrongLargeMotor = xboxStrongLargeMotor / 257
)

// 大モーターのデッドゾーン下限。回りきれず無振動になったり短いパルスに
// 反応が遅れたりするのを防ぐため、大モーターがオンの段階 (中・強) では
// この値以上にする。弱では大モーターは 0 (オフ) なので対象外。
const (
	xboxLargeMotorMin = 16000
	ds4LargeMotorMin  = 62
)

// rumbleLevelForOnCount は、ウィンドウ内のオン・フレーム数から段階を
// 決める純粋関数。しきい値はオン率 1/3 と 2/3。
func rumbleLevelForOnCount(on, window int) int {
	if on <= 0 {
		return rumbleOff
	}
	if on >= window {
		return rumbleStrong
	}
	if 3*on < window {
		return rumbleWeak
	}
	if 3*on <= 2*window {
		return rumbleMedium
	}
	return rumbleStrong
}

// rumbleXboxMotors は、段階に対応する Xbox のモーター値
// (小モーター、大モーター) を返す。
func rumbleXboxMotors(level int) (small, large uint16) {
	switch level {
	case rumbleWeak:
		return xboxWeakSmallMotor, xboxWeakLargeMotor
	case rumbleMedium:
		return xboxMediumSmallMotor, xboxMediumLargeMotor
	case rumbleStrong:
		return xboxStrongSmallMotor, xboxStrongLargeMotor
	default:
		return 0, 0
	}
}

// rumbleDS4Motors は、段階に対応する DS4 のモーター値
// (小モーター、大モーター、0〜255) を返す。
func rumbleDS4Motors(level int) (small, large uint8) {
	switch level {
	case rumbleWeak:
		return ds4WeakSmallMotor, ds4WeakLargeMotor
	case rumbleMedium:
		return ds4MediumSmallMotor, ds4MediumLargeMotor
	case rumbleStrong:
		return ds4StrongSmallMotor, ds4StrongLargeMotor
	default:
		return 0, 0
	}
}

// rumbleDutyWindow は直近 rumbleWindowFrames フレームのランブルビットを
// 保持するスライディングウィンドウ。push するたびにデューティ比から
// 決まった段階を返す。
type rumbleDutyWindow struct {
	slots [rumbleWindowFrames]bool
	pos   int
	on    int
}

func (w *rumbleDutyWindow) push(on bool) int {
	if w.slots[w.pos] {
		w.on--
	}
	w.slots[w.pos] = on
	if on {
		w.on++
	}
	w.pos = (w.pos + 1) % rumbleWindowFrames
	return rumbleLevelForOnCount(w.on, rumbleWindowFrames)
}

// rumbleLeveler は 1 フレームごとのランブルビットをモーターの段階に
// 変換する。デューティ比ウィンドウと最低保持タイマーの両方を適用する。
type rumbleLeveler struct {
	window    rumbleDutyWindow
	heldLevel int // 最後に 0 以外だった段階 (保持中に送る強さ)
	holdLeft  int // 最低保持タイマーの残りフレーム数
}

func newRumbleLeveler() rumbleLeveler {
	return rumbleLeveler{}
}

// push は 1 フレーム分のランブルビットを受け取り、そのフレームに送る
// べき段階を返す。段階が 0 以外のフレームでは最低保持タイマーを
// rumbleMinHoldFrames に再セットする (タイマー延長: ON が続く限り
// タイマーは延長され続ける)。段階がオフに落ちたらタイマーを 1 ずつ
// 減らし、0 になるまでは最後の段階を返し続ける。タイマーが 0 になった
// らモーターを止める (オフを返す)。
func (l *rumbleLeveler) push(on bool) int {
	level := l.window.push(on)
	if level != rumbleOff {
		l.heldLevel = level
		l.holdLeft = rumbleMinHoldFrames
		return level
	}
	// デューティ比の段階はオフ。タイマーが残っている間は最後の段階で
	// 振動を続け、タイマーが切れたら止める。
	if l.holdLeft > 0 {
		l.holdLeft--
		if l.holdLeft > 0 {
			return l.heldLevel
		}
		l.heldLevel = rumbleOff
	}
	return rumbleOff
}
