//go:build windows

package main

// mini_window.go 顶部有 //go:build windows，本文件必须跟同一个 tag 才能在其它平台
// 不因为引用 miniWindowState 而编译失败。
//
// 这里只测不碰 Win32 的状态函数：mergeMiniWindowState / clampRange（透明度夹紧）/
// clampInt / hasMiniPosition / 磁盘 JSON 键名。
// 不重复 p2_ux_test.go 已经覆盖的 clampMiniRect，也不读写根目录的 mini-window.json。

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func miniFloatPtr(v float64) *float64 { return &v }
func miniBoolPtr(v bool) *bool       { return &v }
func miniIntPtr(v int) *int          { return &v }

// TestMergeMiniWindowStateKeepsUnspecified 覆盖「所有字段都没带」时状态一字不改：
// 页面只发透明度、热键只发穿透、拖动只发坐标，缺项必须保持原值。
func TestMergeMiniWindowStateKeepsUnspecified(t *testing.T) {
	cur := miniWindowState{Opacity: 0.92, ClickThrough: true, X: 10, Y: 20, Capture: false}

	if got := mergeMiniWindowState(cur, nil, nil, nil, nil); got != cur {
		t.Errorf("全部 nil 时应原样返回 %+v，实际 %+v", cur, got)
	}
	// capture 走变参：不传、传空切片、传 nil 指针都表示「没带这一项」。
	if got := mergeMiniWindowState(cur, nil, nil, nil, nil, nil); got != cur {
		t.Errorf("capture 传 nil 指针时不该改状态，实际 %+v", got)
	}
	if got := mergeMiniWindowState(cur, nil, nil, nil, nil, []*bool{}...); got != cur {
		t.Errorf("capture 传空切片时不该改状态，实际 %+v", got)
	}
}

// TestMergeMiniWindowStateOverridesOnlyGivenFields 逐项验证「只改自己那一段」。
func TestMergeMiniWindowStateOverridesOnlyGivenFields(t *testing.T) {
	cur := miniWindowState{Opacity: 0.92, ClickThrough: true, X: 10, Y: 20, Capture: false}

	onlyOpacity := mergeMiniWindowState(cur, miniFloatPtr(0.3), nil, nil, nil)
	want := cur
	want.Opacity = 0.3
	if onlyOpacity != want {
		t.Errorf("只改透明度时其余字段不该动：want %+v got %+v", want, onlyOpacity)
	}

	onlyClick := mergeMiniWindowState(cur, nil, miniBoolPtr(false), nil, nil)
	want = cur
	want.ClickThrough = false
	if onlyClick != want {
		t.Errorf("只改穿透时其余字段不该动：want %+v got %+v", want, onlyClick)
	}

	onlyX := mergeMiniWindowState(cur, nil, nil, miniIntPtr(-1920), nil)
	want = cur
	want.X = -1920
	if onlyX != want {
		t.Errorf("只改 x 时其余字段不该动：want %+v got %+v", want, onlyX)
	}

	// y=0 是合法值（窗口贴屏幕顶边），不能被当成「没带」。
	onlyY := mergeMiniWindowState(cur, nil, nil, nil, miniIntPtr(0))
	want = cur
	want.Y = 0
	if onlyY != want {
		t.Errorf("y=0 必须真的写进去：want %+v got %+v", want, onlyY)
	}

	onlyCapture := mergeMiniWindowState(cur, nil, nil, nil, nil, miniBoolPtr(true))
	want = cur
	want.Capture = true
	if onlyCapture != want {
		t.Errorf("只改 capture 时其余字段不该动：want %+v got %+v", want, onlyCapture)
	}

	// 一次性带全：每个字段都按请求覆盖。
	all := mergeMiniWindowState(cur, miniFloatPtr(0.5), miniBoolPtr(false), miniIntPtr(-100), miniIntPtr(-200), miniBoolPtr(true))
	want = miniWindowState{Opacity: 0.5, ClickThrough: false, X: -100, Y: -200, Capture: true}
	if all != want {
		t.Errorf("全字段覆盖结果不对：want %+v got %+v", want, all)
	}
}

// TestMergeMiniWindowStateDoesNotClamp 明确分工：merge 只负责「盖上」，范围夹紧由
// clampRange 在 loadMiniWindowState / saveMiniWindowState 里做。写在这里是为了防止
// 以后有人把夹紧塞进 merge，导致拖动热路径把 0 位置的合法坐标也改掉。
func TestMergeMiniWindowStateDoesNotClamp(t *testing.T) {
	cur := miniWindowState{Opacity: 0.92, ClickThrough: true}
	for _, v := range []float64{0, -0.5, 1.5} {
		if got := mergeMiniWindowState(cur, miniFloatPtr(v), nil, nil, nil).Opacity; got != v {
			t.Errorf("merge 不该夹紧透明度：输入 %v，实际 %v", v, got)
		}
	}
}

// TestMiniOpacityClamp 覆盖 miniOpacityMin~miniOpacityMax 的夹紧语义。
func TestMiniOpacityClamp(t *testing.T) {
	cases := []struct{ in, want float64 }{
		{-1, miniOpacityMin},
		{0, miniOpacityMin},
		{miniOpacityMin - 1e-9, miniOpacityMin},
		{miniOpacityMin, miniOpacityMin},
		{0.92, 0.92},
		{1, miniOpacityMax},
		{1.5, miniOpacityMax},
		{2, miniOpacityMax},
	}
	for _, c := range cases {
		if got := clampRange(c.in, miniOpacityMin, miniOpacityMax); got != c.want {
			t.Errorf("clampRange(%v, %v, %v) = %v，want %v", c.in, miniOpacityMin, miniOpacityMax, got, c.want)
		}
	}
	// NaN 不是「有效的越界值」，按 gamma.go 的约定落到下界（0.05），不能原样透传。
	if got := clampRange(math.NaN(), miniOpacityMin, miniOpacityMax); got != miniOpacityMin {
		t.Errorf("NaN 应夹到 miniOpacityMin=%v，实际 %v", miniOpacityMin, got)
	}
	// 默认状态本身必须落在合法区间内，否则一启动就会被夹。
	if defaultMiniWindowState.Opacity < miniOpacityMin || defaultMiniWindowState.Opacity > miniOpacityMax {
		t.Errorf("默认透明度 %v 不在 [%v, %v] 内", defaultMiniWindowState.Opacity, miniOpacityMin, miniOpacityMax)
	}
}

// TestHasMiniPosition 是「0,0 表示还没拖过」的判据：任一分量非零都算记住过位置。
func TestHasMiniPosition(t *testing.T) {
	cases := []struct {
		st   miniWindowState
		want bool
	}{
		{miniWindowState{}, false},
		{miniWindowState{X: 0, Y: 0}, false},
		{miniWindowState{X: 10}, true},
		{miniWindowState{Y: 10}, true},
		{miniWindowState{X: -1920}, true},
		{miniWindowState{Y: -200}, true}, // 上副屏的合法负坐标
	}
	for _, c := range cases {
		if got := hasMiniPosition(c.st); got != c.want {
			t.Errorf("hasMiniPosition(%+v) = %v，want %v", c.st, got, c.want)
		}
	}
}

// TestClampInt 覆盖 clampInt 的三条分支与「low > high」的极端情况。
func TestClampInt(t *testing.T) {
	cases := []struct{ v, low, high, want int }{
		{-5, 0, 10, 0},
		{0, 0, 10, 0},
		{5, 0, 10, 5},
		{10, 0, 10, 10},
		{11, 0, 10, 10},
		{-3000, -1920, 1920, -1920},
		{7, 10, 0, 10}, // low > high：按注释返回 low
	}
	for _, c := range cases {
		if got := clampInt(c.v, c.low, c.high); got != c.want {
			t.Errorf("clampInt(%d, %d, %d) = %d，want %d", c.v, c.low, c.high, got, c.want)
		}
	}
}

// TestMiniWindowStateJSONKeys 锁住 mini-window.json / /mini/state 的字段名：
// 页面和小地图进程都按这些键读，改键名等于让它们在磁盘上互相看不懂。
func TestMiniWindowStateJSONKeys(t *testing.T) {
	def, err := json.Marshal(defaultMiniWindowState)
	if err != nil {
		t.Fatalf("默认状态无法序列化：%v", err)
	}
	s := string(def)
	for _, key := range []string{`"opacity":0.92`, `"clickThrough":true`} {
		if !strings.Contains(s, key) {
			t.Errorf("默认状态 JSON 缺 %s：%s", key, s)
		}
	}
	// omitempty：0 / false 的字段不落盘，读回来由 merge 补。
	for _, absent := range []string{`"x"`, `"y"`, `"capture"`} {
		if strings.Contains(s, absent) {
			t.Errorf("零值字段不该出现在 JSON 里（%s）：%s", absent, s)
		}
	}

	moved, err := json.Marshal(miniWindowState{Opacity: 0.5, ClickThrough: false, X: -1920, Y: 300, Capture: true})
	if err != nil {
		t.Fatalf("带位置的状态无法序列化：%v", err)
	}
	s = string(moved)
	for _, key := range []string{`"opacity":0.5`, `"x":-1920`, `"y":300`, `"capture":true`} {
		if !strings.Contains(s, key) {
			t.Errorf("带位置的状态 JSON 缺 %s：%s", key, s)
		}
	}

	// 回读：磁盘上写的就是这些值，不能被 Unmarshal 改掉。
	var back miniWindowState
	if err := json.Unmarshal(moved, &back); err != nil {
		t.Fatalf("状态 JSON 无法回读：%v", err)
	}
	if back != (miniWindowState{Opacity: 0.5, ClickThrough: false, X: -1920, Y: 300, Capture: true}) {
		t.Errorf("回读结果与写入不一致：%+v", back)
	}
}
