//go:build windows

package winos

// mini_window.go 顶部有 //go:build windows，本文件必须跟同一个 tag 才能在其它平台
// 不因为引用 MiniWindowState 而编译失败。
//
// 这里只测不碰 Win32 的状态函数：MergeMiniWindowState / clampRange（透明度夹紧）/
// clampInt / hasMiniPosition / 磁盘 JSON 键名。
// 不重复 p2_ux_test.go 已经覆盖的 ClampMiniRect，也不读写根目录的 mini-window.json。

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testAppDir 是 TestMain 建的那个临时目录：用例自己临时换落点时，
// cleanup 必须换回它，而不是换回 nil（nil = 回落 os.Executable 目录，
// 后面再有用例写文件就不在临时目录里了）。
var testAppDir string

// TestMain 把「程序目录」钉到本次测试的临时目录再跑全部用例。
//
// 迁移前这些文件的落点来自根包的 exeFolder，测试跑在仓库根目录 = 一旦哪条用例
// 顺手写了运行态文件，直接污染用户的 mini-window.json / hotkeys.json /
// gamma-state.json。迁进子包后落点只认 SetAppDirProvider，所以在 TestMain 里
// 一次性指到临时目录：本包任何一条用例（现在或以后加的）都不可能写到仓库里去。
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "winos-test-")
	if err != nil {
		os.Exit(m.Run())
		return
	}
	testAppDir = dir
	SetAppDirProvider(func() string { return dir })
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// TestAppDirFollowsProvider 是隔离本身的自检：appDir 必须跟着注入走，
// 且三个运行态文件（mini-window.json / hotkeys.json / gamma-state.json）都落在那里。
// 少了这条，TestMain 里那三行注入失效时上面的用例照样全绿 —— 只是悄悄写回仓库。
func TestAppDirFollowsProvider(t *testing.T) {
	dir := t.TempDir()
	SetAppDirProvider(func() string { return dir })
	t.Cleanup(func() { SetAppDirProvider(func() string { return testAppDir }) })

	if got := appDir(); got != dir {
		t.Fatalf("appDir() = %q，want %q（SetAppDirProvider 没生效）", got, dir)
	}
	for _, path := range []string{miniStatePath(), HotkeyPath(), gammaStatePath()} {
		if !strings.HasPrefix(path, dir) {
			t.Errorf("运行态文件 %q 没落在注入的目录 %q 下", path, dir)
		}
	}
	// 回读磁盘：保存一次必须真的写到那个目录（而不是相对路径落到进程 CWD）。
	if _, err := SaveMiniWindowState(MiniWindowState{Opacity: 0.5, ClickThrough: true}); err != nil {
		t.Fatalf("SaveMiniWindowState 失败：%v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "mini-window.json")); err != nil {
		t.Fatalf("mini-window.json 没写进临时目录 %s：%v", dir, err)
	}
	if _, err := os.Stat("mini-window.json"); err == nil {
		t.Fatal("包目录里出现了 mini-window.json —— 注入失效，落点落回了相对路径")
	}
}

func miniFloatPtr(v float64) *float64 { return &v }
func miniBoolPtr(v bool) *bool        { return &v }
func miniIntPtr(v int) *int           { return &v }

// TestMergeMiniWindowStateKeepsUnspecified 覆盖「所有字段都没带」时状态一字不改：
// 页面只发透明度、热键只发穿透、拖动只发坐标，缺项必须保持原值。
func TestMergeMiniWindowStateKeepsUnspecified(t *testing.T) {
	cur := MiniWindowState{Opacity: 0.92, ClickThrough: true, X: 10, Y: 20}

	if got := MergeMiniWindowState(cur, nil, nil, nil, nil); got != cur {
		t.Errorf("全部 nil 时应原样返回 %+v，实际 %+v", cur, got)
	}
	// 缺项一律原值：nil 指针表示「这次没带这一项」，不能把已有值冲成零值。
}

// TestMergeMiniWindowStateOverridesOnlyGivenFields 逐项验证「只改自己那一段」。
func TestMergeMiniWindowStateOverridesOnlyGivenFields(t *testing.T) {
	cur := MiniWindowState{Opacity: 0.92, ClickThrough: true, X: 10, Y: 20}

	onlyOpacity := MergeMiniWindowState(cur, miniFloatPtr(0.3), nil, nil, nil)
	want := cur
	want.Opacity = 0.3
	if onlyOpacity != want {
		t.Errorf("只改透明度时其余字段不该动：want %+v got %+v", want, onlyOpacity)
	}

	onlyClick := MergeMiniWindowState(cur, nil, miniBoolPtr(false), nil, nil)
	want = cur
	want.ClickThrough = false
	if onlyClick != want {
		t.Errorf("只改穿透时其余字段不该动：want %+v got %+v", want, onlyClick)
	}

	onlyX := MergeMiniWindowState(cur, nil, nil, miniIntPtr(-1920), nil)
	want = cur
	want.X = -1920
	if onlyX != want {
		t.Errorf("只改 x 时其余字段不该动：want %+v got %+v", want, onlyX)
	}

	// y=0 是合法值（窗口贴屏幕顶边），不能被当成「没带」。
	onlyY := MergeMiniWindowState(cur, nil, nil, nil, miniIntPtr(0))
	want = cur
	want.Y = 0
	if onlyY != want {
		t.Errorf("y=0 必须真的写进去：want %+v got %+v", want, onlyY)
	}

	// 一次性带全：每个字段都按请求覆盖。
	all := MergeMiniWindowState(cur, miniFloatPtr(0.5), miniBoolPtr(false), miniIntPtr(-100), miniIntPtr(-200))
	want = MiniWindowState{Opacity: 0.5, ClickThrough: false, X: -100, Y: -200}
	if all != want {
		t.Errorf("全字段覆盖结果不对：want %+v got %+v", want, all)
	}
}

// TestMergeMiniWindowStateDoesNotClamp 明确分工：merge 只负责「盖上」，范围夹紧由
// clampRange 在 loadMiniWindowState / saveMiniWindowState 里做。写在这里是为了防止
// 以后有人把夹紧塞进 merge，导致拖动热路径把 0 位置的合法坐标也改掉。
func TestMergeMiniWindowStateDoesNotClamp(t *testing.T) {
	cur := MiniWindowState{Opacity: 0.92, ClickThrough: true}
	for _, v := range []float64{0, -0.5, 1.5} {
		if got := MergeMiniWindowState(cur, miniFloatPtr(v), nil, nil, nil).Opacity; got != v {
			t.Errorf("merge 不该夹紧透明度：输入 %v，实际 %v", v, got)
		}
	}
}

// TestMiniOpacityClamp 覆盖 miniOpacityMin~miniOpacityMax 的夹紧语义。
// 下界是 0：滑块允许拖到 0%（底板与楼体填充全透，只剩 100% 不透明的墙线/文字线框）。
func TestMiniOpacityClamp(t *testing.T) {
	cases := []struct{ in, want float64 }{
		{-1, miniOpacityMin},
		{0, miniOpacityMin},
		{miniOpacityMin - 1e-9, miniOpacityMin},
		{miniOpacityMin, miniOpacityMin},
		{0.5, 0.5},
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
	if miniOpacityMin != 0 {
		t.Errorf("miniOpacityMin 必须是 0（滑块 min=0，允许纯线框透视），实际 %v", miniOpacityMin)
	}
	// NaN 不是「有效的越界值」，按 gamma.go 的约定落到下界（0），不能原样透传。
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
		st   MiniWindowState
		want bool
	}{
		{MiniWindowState{}, false},
		{MiniWindowState{X: 0, Y: 0}, false},
		{MiniWindowState{X: 10}, true},
		{MiniWindowState{Y: 10}, true},
		{MiniWindowState{X: -1920}, true},
		{MiniWindowState{Y: -200}, true}, // 上副屏的合法负坐标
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
	for _, absent := range []string{`"x"`, `"y"`} {
		if strings.Contains(s, absent) {
			t.Errorf("零值字段不该出现在 JSON 里（%s）：%s", absent, s)
		}
	}

	moved, err := json.Marshal(MiniWindowState{Opacity: 0.5, ClickThrough: false, X: -1920, Y: 300})
	if err != nil {
		t.Fatalf("带位置的状态无法序列化：%v", err)
	}
	s = string(moved)
	for _, key := range []string{`"opacity":0.5`, `"x":-1920`, `"y":300`} {
		if !strings.Contains(s, key) {
			t.Errorf("带位置的状态 JSON 缺 %s：%s", key, s)
		}
	}

	// 回读：磁盘上写的就是这些值，不能被 Unmarshal 改掉。
	var back MiniWindowState
	if err := json.Unmarshal(moved, &back); err != nil {
		t.Fatalf("状态 JSON 无法回读：%v", err)
	}
	if back != (MiniWindowState{Opacity: 0.5, ClickThrough: false, X: -1920, Y: 300}) {
		t.Errorf("回读结果与写入不一致：%+v", back)
	}
}

// TestMiniExStyleNeedsFix 锁住 ≈2s 穿透位看门狗的判据：
// 「样式里有没有 WS_EX_TRANSPARENT」与「期望的 clickThrough」是否一致。
// 四种组合是核心，后面几条追加的是「无关样式位不许参与判定」——
// 一旦判定被写成「任意样式位…」或「ex 非零就修」，置顶位在的时候就会每 2s
// 白刷一次 SetWindowLongPtrW，窗口持续重画（表现为画面闪），且日志刷屏。
func TestMiniExStyleNeedsFix(t *testing.T) {
	const (
		transparent = uintptr(wsExTransparent)
		topmost     = uintptr(wsExTopmost)
		// WS_EX_NOREDIRECTIONBITMAP：视觉托管窗常驻的一位，与穿透判定无关。
		noRedir = uintptr(0x00200000)
	)
	cases := []struct {
		name         string
		ex           uintptr
		clickThrough bool
		want         bool
	}{
		// —— 四种基本组合 ——
		{"带透明位 + 期望穿透 → 已一致", transparent, true, false},
		{"带透明位 + 期望不穿透 → 要多撤一位", transparent, false, true},
		{"无透明位 + 期望穿透 → 要补一位", 0, true, true},
		{"无透明位 + 期望不穿透 → 已一致", 0, false, false},

		// —— 无关样式位存在时不能误判 ——
		{"只有置顶位 + 期望穿透 → 仍要补透明位", topmost, true, true},
		{"只有置顶位 + 期望不穿透 → 无需修", topmost, false, false},
		{"置顶+透明位 + 期望穿透 → 无需修", topmost | transparent, true, false},
		{"置顶+透明位 + 期望不穿透 → 要修", topmost | transparent, false, true},
		{"NOREDIRECTIONBITMAP+透明位 + 期望穿透 → 无需修", noRedir | transparent, true, false},
		{"NOREDIRECTIONBITMAP+透明位 + 期望不穿透 → 要修", noRedir | transparent, false, true},
		{"全套样式位 + 期望穿透 → 无需修", topmost | noRedir | transparent, true, false},
		{"全套样式位 + 期望不穿透 → 要修", topmost | noRedir | transparent, false, true},
		{"除透明位以外全开 + 期望穿透 → 要修", topmost | noRedir, true, true},
		{"除透明位以外全开 + 期望不穿透 → 无需修", topmost | noRedir, false, false},
	}
	for _, c := range cases {
		got := miniExStyleNeedsFix(c.ex, c.clickThrough)
		if got != c.want {
			t.Errorf("%s：miniExStyleNeedsFix(0x%x, %v) = %v，want %v", c.name, c.ex, c.clickThrough, got, c.want)
		}
	}

	// 与常量本身的绑定：判据只认 wsExTransparent 这一位，换位就必须失效。
	if !miniExStyleNeedsFix(uintptr(wsExTopmost), true) {
		t.Error("只有置顶位时不能被当成已穿透")
	}
	if wsExTransparent == wsExTopmost {
		t.Fatal("wsExTransparent 与 wsExTopmost 不能是同位，否则上面的用例失去区分力")
	}
}

// 整窗 alpha 的判定函数 effectiveMiniAlpha 已随「逐像素真透明」改造删除：
// 窗口是视觉托管窗（WS_EX_NOREDIRECTIONBITMAP），浓淡 100% 由页面 CSS 变量决定，
// Go 侧不再计算任何整窗不透明度 —— 所以这里也不再有 TestEffectiveMiniAlpha。

// makeMiniRuntime 在 dir 下放一份 msedgewebview2.exe，返回 dir（模拟一份可用的固定版运行时）。
func makeMiniRuntime(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("建运行时目录 %s 失败：%v", dir, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "msedgewebview2.exe"), []byte("MZ"), 0o644); err != nil {
		t.Fatalf("写 msedgewebview2.exe 失败：%v", err)
	}
	return dir
}

// TestResolveMiniRuntimeDir 锁住固定版运行时的探测优先级与判据：
// txt 覆盖 → <base>\webview2-runtime → extraDirs 共享安全目录；
// 判据统一是「该目录下 msedgewebview2.exe 存在且不是目录」。
// 全部走 resolveMiniRuntimeDirWithFallbacks + t.TempDir()/假的 extraDirs，
// 不触本机真实的 D:\TarkovWebView2Runtime（那目录在本机确实存在，走默认 extraDirs 就测不隔离）。
func TestResolveMiniRuntimeDir(t *testing.T) {
	// b) 只有 <base>\webview2-runtime 命中。
	base := t.TempDir()
	local := makeMiniRuntime(t, filepath.Join(base, "webview2-runtime"))
	if got := resolveMiniRuntimeDirWithFallbacks(base, nil); got != local {
		t.Errorf("本地 webview2-runtime 存在时应返回 %q，实际 %q", local, got)
	}

	// c) 本地没有时落 extraDirs，且取第一个有效的那个。
	empty := t.TempDir()
	extraA := makeMiniRuntime(t, filepath.Join(t.TempDir(), "runtime-a"))
	extraB := makeMiniRuntime(t, filepath.Join(t.TempDir(), "runtime-b"))
	if got := resolveMiniRuntimeDirWithFallbacks(empty, []string{filepath.Join(t.TempDir(), "nope"), extraA, extraB}); got != extraA {
		t.Errorf("应回退到第一个有效的 extraDir %q，实际 %q", extraA, got)
	}

	// a) webview2-runtime.txt 优先于本地目录与 extraDirs。
	override := makeMiniRuntime(t, filepath.Join(t.TempDir(), "override"))
	if err := os.WriteFile(filepath.Join(base, "webview2-runtime.txt"), []byte("  "+override+"  \r\n"), 0o644); err != nil {
		t.Fatalf("写 webview2-runtime.txt 失败：%v", err)
	}
	if got := resolveMiniRuntimeDirWithFallbacks(base, []string{extraA}); got != override {
		t.Errorf("webview2-runtime.txt 应优先，want %q got %q", override, got)
	}

	// a) txt 里直接写 msedgewebview2.exe 全路径也认，返回它所在目录。
	exeFull := filepath.Join(override, "msedgewebview2.exe")
	if err := os.WriteFile(filepath.Join(base, "webview2-runtime.txt"), []byte(exeFull), 0o644); err != nil {
		t.Fatalf("写 txt（exe 全路径）失败：%v", err)
	}
	if got := resolveMiniRuntimeDirWithFallbacks(base, nil); got != override {
		t.Errorf("txt 写 exe 全路径时应返回父目录 %q，实际 %q", override, got)
	}

	// a) txt 指向无效路径（目录里没有 exe）时不能挡住后面的候选。
	if err := os.WriteFile(filepath.Join(base, "webview2-runtime.txt"), []byte(filepath.Join(t.TempDir(), "no-exe")), 0o644); err != nil {
		t.Fatalf("写无效 txt 失败：%v", err)
	}
	if got := resolveMiniRuntimeDirWithFallbacks(base, nil); got != local {
		t.Errorf("无效 txt 应落回本地 webview2-runtime %q，实际 %q", local, got)
	}

	// a) txt 只有空白时不命中。
	if err := os.WriteFile(filepath.Join(base, "webview2-runtime.txt"), []byte("  \r\n  \r\n"), 0o644); err != nil {
		t.Fatalf("写空白 txt 失败：%v", err)
	}
	if got := resolveMiniRuntimeDirWithFallbacks(base, nil); got != local {
		t.Errorf("空白 txt 应落回本地 webview2-runtime %q，实际 %q", local, got)
	}

	// 全都没有：回 ""。
	bare := t.TempDir()
	if got := resolveMiniRuntimeDirWithFallbacks(bare, nil); got != "" {
		t.Errorf("什么都没有时应返回空串，实际 %q", got)
	}

	// 目录在、exe 缺失 → 不算。
	onlyDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(onlyDir, "webview2-runtime"), 0o755); err != nil {
		t.Fatalf("建空运行时目录失败：%v", err)
	}
	if got := resolveMiniRuntimeDirWithFallbacks(onlyDir, nil); got != "" {
		t.Errorf("只有目录没有 msedgewebview2.exe 时应返回空串，实际 %q", got)
	}

	// msedgewebview2.exe 是个目录（IsDir 那条分支，不能当运行时用）。
	dirInstead := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dirInstead, "webview2-runtime", "msedgewebview2.exe"), 0o755); err != nil {
		t.Fatalf("建同名目录失败：%v", err)
	}
	if got := resolveMiniRuntimeDirWithFallbacks(dirInstead, nil); got != "" {
		t.Errorf("msedgewebview2.exe 是目录时应返回空串，实际 %q", got)
	}

	// 空 base：--mini 子进程 exeFolder 为空又拿不到 os.Executable 的极端情况。
	// 此时不拼相对路径，只走 extraDirs。
	if got := resolveMiniRuntimeDirWithFallbacks("", []string{extraB}); got != extraB {
		t.Errorf("空 baseDir 应只走 extraDirs %q，实际 %q", extraB, got)
	}
	if got := resolveMiniRuntimeDirWithFallbacks("", nil); got != "" {
		t.Errorf("空 baseDir 且无 extraDirs 应返回空串，实际 %q", got)
	}
}

// TestMiniDataPathsSeparatesFixedRuntime 锁住两件事：
//  1. 固定版（133）与系统 Evergreen（158）不共用数据目录 —— 158 写的高版本 Profile
//     会被 133 判成「版本过高」直接建不出环境；
//  2. browserPath 非空时首选 browserPath + "-data"，与固定版运行时同处一块干净 ACL
//     分区，绝不落在桌面目录下面（桌面父目录会阻断 Chromium LPAC GPU 沙箱遍历，
//     表现为 FATAL: GPU process isn't usable）。
func TestMiniDataPathsSeparatesFixedRuntime(t *testing.T) {
	const runtimeDir = `D:\TarkovWebView2Runtime`
	fixed := miniDataPaths(runtimeDir)
	evergreen := miniDataPaths("")
	if len(fixed) == 0 || len(evergreen) == 0 {
		t.Fatalf("miniDataPaths 不该返回空列表：fixed=%v evergreen=%v", fixed, evergreen)
	}

	// 首选必须是 <browserPath>-data：这是 v1.3.4 的核心。
	wantFirst := runtimeDir + "-data"
	if fixed[0] != wantFirst {
		t.Errorf("固定版首选数据目录应为 %q，实际 %q", wantFirst, fixed[0])
	}
	// 尾部分隔符不能拼出 "D:\TarkovWebView2Runtime\-data"。
	if got := miniDataPaths(runtimeDir + `\`); got[0] != wantFirst {
		t.Errorf("尾部分隔符应被规整：want %q got %q", wantFirst, got[0])
	}

	// Evergreen 保持原便携顺序：<exeDir>\webview2-mini-data 打头。
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("取 os.Executable 失败：%v", err)
	}
	if want := filepath.Join(filepath.Dir(exe), "webview2-mini-data"); evergreen[0] != want {
		t.Errorf("Evergreen 首选应为 %q，实际 %q", want, evergreen[0])
	}
	if strings.Contains(evergreen[0], "fixed") {
		t.Errorf("Evergreen 数据目录名不该带 fixed 标记，实际 %s", evergreen[0])
	}

	// 固定版除首选外的候选都必须带 fixed 标记，且与 Evergreen 的候选不重合。
	for _, path := range fixed[1:] {
		if !strings.Contains(path, "fixed") {
			t.Errorf("固定版候选目录名应带 fixed 标记，实际 %s", path)
		}
	}
	for _, a := range fixed {
		for _, b := range evergreen {
			if a == b {
				t.Errorf("固定版与 Evergreen 的数据目录不能重合：%s", a)
			}
		}
	}
	if len(fixed) < 3 {
		t.Errorf("固定版应保留多条回退候选，实际 %v", fixed)
	}
}
