package main

import "testing"

func TestRumbleLevelForOnCount(t *testing.T) {
	// 8 フレーム中のオン数 → 段階。しきい値はオン率 1/3 と 2/3。
	want := map[int]int{
		0: rumbleOff,
		1: rumbleWeak, 2: rumbleWeak,
		3: rumbleMedium, 4: rumbleMedium, 5: rumbleMedium,
		6: rumbleStrong, 7: rumbleStrong, 8: rumbleStrong,
	}
	for on, w := range want {
		if got := rumbleLevelForOnCount(on, rumbleWindowFrames); got != w {
			t.Errorf("on=%d: got level %d, want %d", on, got, w)
		}
	}
}

func TestRumbleDutyWindow(t *testing.T) {
	cases := []struct {
		name    string
		pattern [8]bool
		want    int
	}{
		{"2 on -> weak", [8]bool{true, true}, rumbleWeak},
		{"4 on -> medium", [8]bool{true, true, true, true}, rumbleMedium},
		{"7 on -> strong", [8]bool{true, true, true, true, true, true, true}, rumbleStrong},
		{"0 on -> off", [8]bool{}, rumbleOff},
	}
	for _, c := range cases {
		w := rumbleDutyWindow{}
		var got int
		for _, on := range c.pattern {
			got = w.push(on)
		}
		if got != c.want {
			t.Errorf("%s: got level %d, want %d", c.name, got, c.want)
		}
	}
	// スライディング: 7 オン後にオフを 4 回入れるとオン数は 5 になり中。
	w := rumbleDutyWindow{}
	for i := 0; i < 7; i++ {
		w.push(true)
	}
	var got int
	for i := 0; i < 4; i++ {
		got = w.push(false)
	}
	if got != rumbleMedium {
		t.Errorf("slide 7 on + 4 off: got level %d, want medium %d", got, rumbleMedium)
	}
}

func TestRumbleLevelerContinuousOn(t *testing.T) {
	l := newRumbleLeveler()
	// オンが続くと弱 (1〜2) → 中 (3〜5) → 強 (6〜)。
	want := []int{
		rumbleWeak, rumbleWeak,
		rumbleMedium, rumbleMedium, rumbleMedium,
		rumbleStrong, rumbleStrong, rumbleStrong,
	}
	for i, w := range want {
		if got := l.push(true); got != w {
			t.Errorf("frame %d: got level %d, want %d", i+1, got, w)
		}
	}
}

func TestRumbleMotorsFinalPreset(t *testing.T) {
	// Xbox の最終プリセット (小モーター、大モーター)。
	xbox := map[int][2]uint16{
		rumbleOff:    {0, 0},
		rumbleWeak:   {40000, 0},
		rumbleMedium: {18000, 38000},
		rumbleStrong: {60000, 55000},
	}
	for level, w := range xbox {
		s, l := rumbleXboxMotors(level)
		if s != w[0] || l != w[1] {
			t.Errorf("Xbox level %d: got (%d, %d), want (%d, %d)", level, s, l, w[0], w[1])
		}
	}
	// DS4 の最終プリセット (Xbox の値を 257 で割ってスケーリング)。
	// 弱 40000/257=155.64→156、 中 18000/257=70.04→70・38000/257=147.86→148、
	// 強 60000/257=233.46→233、55000/257=214.01→214。
	ds4 := map[int][2]uint8{
		rumbleOff:    {0, 0},
		rumbleWeak:   {156, 0},
		rumbleMedium: {70, 148},
		rumbleStrong: {233, 214},
	}
	for level, w := range ds4 {
		s, l := rumbleDS4Motors(level)
		if s != w[0] || l != w[1] {
			t.Errorf("DS4 level %d: got (%d, %d), want (%d, %d)", level, s, l, w[0], w[1])
		}
	}
	// 割り当て: 弱=小のみ、中=小アシスト+大、強=両方。
	if _, l := rumbleXboxMotors(rumbleWeak); l != 0 {
		t.Errorf("weak: large motor must be 0, got %d", l)
	}
	if s, _ := rumbleXboxMotors(rumbleMedium); s == 0 {
		t.Errorf("medium: small motor is the assist drive, must be non-zero")
	}
	if s, l := rumbleXboxMotors(rumbleStrong); s == 0 || l == 0 {
		t.Errorf("strong: both motors must be on, got (%d, %d)", s, l)
	}
	// デッドゾーン: 大モーターがオンの段階 (中・強) は下限以上。
	for _, level := range []int{rumbleMedium, rumbleStrong} {
		if _, l := rumbleXboxMotors(level); l < xboxLargeMotorMin {
			t.Errorf("Xbox level %d: large motor %d < min %d", level, l, xboxLargeMotorMin)
		}
		if _, l := rumbleDS4Motors(level); l < ds4LargeMotorMin {
			t.Errorf("DS4 level %d: large motor %d < min %d", level, l, ds4LargeMotorMin)
		}
	}
}

func TestRumbleMinHoldShortPulse(t *testing.T) {
	// ランブルビットを 1〜2 フレームだけオンにしてオフにした場合、
	// 振動が少なくとも最低保持時間 (4 フレーム) 続くこと。
	// 1 フレームのパルスは 8 フレームのウィンドウで 8 フレーム + 保持
	// 3 フレーム = 11 フレーム、2 フレームのパルスは 9 フレーム + 保持
	// 3 フレーム = 12 フレーム振動する。
	for _, onFrames := range []int{1, 2} {
		l := newRumbleLeveler()
		vib := 0
		for i := 0; i < 16; i++ {
			if got := l.push(i < onFrames); got != rumbleOff {
				vib++
			}
		}
		if vib < rumbleMinHoldFrames {
			t.Errorf("%d-frame pulse vibrated %d frames, want at least %d", onFrames, vib, rumbleMinHoldFrames)
		}
		want := 10 + onFrames // 11 (1-frame) / 12 (2-frame)
		if vib != want {
			t.Errorf("%d-frame pulse vibrated %d frames, want %d (window tail + hold)", onFrames, vib, want)
		}
	}
}

func TestRumbleMinHoldKeepsLastLevel(t *testing.T) {
	// ホワイトボックステスト: ウィンドウが空 (デューティ比の段階はオフ)
	// でも、最低保持タイマーが残っている間は最後の段階で振動を続け、
	// タイマーが切れたら止まること。
	l := newRumbleLeveler()
	l.heldLevel = rumbleWeak
	l.holdLeft = 2
	// 1 回目: タイマー 2→1、まだ残っている → 保持 (弱)。
	if got := l.push(false); got != rumbleWeak {
		t.Fatalf("hold frame: got level %d, want weak %d", got, rumbleWeak)
	}
	// 2 回目: タイマー 1→0、切れた → オフ。
	if got := l.push(false); got != rumbleOff {
		t.Fatalf("after hold: got level %d, want off", got)
	}
}

func TestRumbleMinHoldTimerExtends(t *testing.T) {
	// タイマー延長: 保持中に次の ON が来ればタイマーが再セットされ、
	// 振動が延長されること。1 フレームのパルスだけなら 11 フレームで
	// 止まるところ、保持中に ON を 1 フレーム入れると 20 フレームまで
	// 伸びる。
	l := newRumbleLeveler()
	vib := 0
	// フレーム 1: オン。
	if got := l.push(true); got == rumbleOff {
		t.Fatal("first on frame: got off")
	}
	vib++
	// フレーム 2〜9: オフ (フレーム 9 でデューティ比の段階がオフに
	// 落ち、保持が始まる)。
	for i := 0; i < 8; i++ {
		if got := l.push(false); got != rumbleOff {
			vib++
		}
	}
	// フレーム 10: 保持中にオン → タイマー延長。
	if got := l.push(true); got == rumbleOff {
		t.Fatal("retrigger during hold: got off")
	}
	vib++
	// フレーム 11 以降: オフにして、止まるまで数える。
	for i := 0; i < 12; i++ {
		if got := l.push(false); got != rumbleOff {
			vib++
		} else {
			break
		}
	}
	// 延長なしなら 11 フレームで止まる。延長されれば 20 フレーム。
	if vib != 20 {
		t.Errorf("timer did not extend: vibrated %d frames, want 20", vib)
	}
}

func TestRumbleMinHoldTailAfterLongEvent(t *testing.T) {
	// 長いイベント (30 フレームオン) では、ON が続く限りタイマーは
	// 延長され続けるため、デューティ比の段階がオフに落ちた後も最低
	// 保持タイマー分 (3 フレーム) だけ振動が続いてから止まる。
	l := newRumbleLeveler()
	for i := 0; i < 30; i++ {
		l.push(true)
	}
	// オフを 8 回入れてウィンドウを空にする。8 回目でデューティ比の
	// 段階がオフに落ちるが、保持タイマーで弱が続く。
	var got int
	for i := 0; i < 8; i++ {
		got = l.push(false)
	}
	if got != rumbleWeak {
		t.Errorf("8th off: got level %d, want weak (hold)", got)
	}
	if got = l.push(false); got != rumbleWeak {
		t.Errorf("9th off: got level %d, want weak (hold)", got)
	}
	if got = l.push(false); got != rumbleWeak {
		t.Errorf("10th off: got level %d, want weak (hold)", got)
	}
	if got = l.push(false); got != rumbleOff {
		t.Errorf("11th off: got level %d, want off (hold expired)", got)
	}
}
