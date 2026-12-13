//go:build windows

package winos

// config_test.go —— 宿主注入点与标题拼法的回归。
//
// 窗口标题在迁移前后必须逐字一致：迁移前是 appName + " v" + appVersion（只有版本号），
// 迁移后版本文案由根桥接注入 versionLine()，而它在正式构建里带 buildStamp
// （"v1.3.12 (2026-12-13T22:45)"）。少了下面这条断言，标题会凭空多一截时间戳。

import "testing"

func TestWindowTitleMatchesLegacyFormat(t *testing.T) {
	cases := []struct {
		why   string
		label string
		want  string
	}{
		{"正式构建带 buildStamp：标题只取版本号，不许把时间戳带进去",
			"v1.3.12 (2026-12-13T22:45)", "塔科夫本地地图 v1.3.12"},
		{"手工构建没有 buildStamp，长度也是版本号", "v1.3.12", "塔科夫本地地图 v1.3.12"},
		{"provider 没注入或返回空串时只剩程序名（不能拼出尾随空格）", "", "塔科夫本地地图"},
		{"只有空白也算没给", "   ", "塔科夫本地地图"},
	}
	for _, c := range cases {
		label := c.label
		SetVersionLabelProvider(func() string { return label })
		if got := windowTitle(); got != c.want {
			t.Errorf("%s：windowTitle() = %q，want %q", c.why, got, c.want)
		}
	}
	SetVersionLabelProvider(nil)
	if got := windowTitle(); got != appName {
		t.Errorf("清掉 provider 之后 windowTitle() 应退回 %q，实际 %q", appName, got)
	}
}

// TestIconProviderEmptyIsSafe：没注入图标时必须返回 nil 而不是 panic ——
// 根桥接在 assets 读失败时会传 nil，窗口要照样能开（只是图标退成系统默认）。
func TestIconProviderEmptyIsSafe(t *testing.T) {
	SetIconProvider(nil)
	if got := iconBytes(); got != nil {
		t.Fatalf("没注入图标时应返回 nil，实际 %d 字节", len(got))
	}
	SetIconProvider(func() []byte { return []byte{1, 2, 3} })
	if got := iconBytes(); len(got) != 3 {
		t.Fatalf("注入的图标没有被取回：%v", got)
	}
	SetIconProvider(nil)
}
