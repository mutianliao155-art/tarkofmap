//go:build windows

package winos

import "testing"

// TestMatchRemoteViewer 把匹配规则从进程快照里拆出来之后，这里才能给出确定性断言：
// 不管本机装没装串流软件，大小写、首尾空白、非命中都必须给出固定答案。
// 旧版这个文件只有一个「打印探测结果」的测试，等于没有任何断言。
func TestMatchRemoteViewer(t *testing.T) {
	cases := []struct {
		why      string
		names    []string
		wantName string
		wantOK   bool
	}{
		{"精确命中", []string{"todesk.exe"}, "todesk.exe", true},
		{"大小写不敏感（Windows 进程名本身不分大小写）", []string{"ToDesk.exe"}, "todesk.exe", true},
		{"前面有别的进程也要找到", []string{"explorer.exe", "chrome.exe", "SunloginClient.exe"}, "sunloginclient.exe", true},
		{"首尾空白要裁掉", []string{" todesk.exe "}, "todesk.exe", true},
		{"名字相近但不是登记名（gameviewer.exe ≠ gameviewerserver.exe）", []string{"gameviewer.exe"}, "", false},
		{"普通进程不算命中", []string{"explorer.exe", "TarkovLocalMap.exe", "chrome.exe"}, "", false},
		{"空列表", nil, "", false},
		{"空字符串跳过", []string{"", "  "}, "", false},
	}
	for _, c := range cases {
		name, ok := MatchRemoteViewer(c.names)
		if ok != c.wantOK || name != c.wantName {
			t.Errorf("%s：MatchRemoteViewer(%q) = (%q, %v)，want (%q, %v)",
				c.why, c.names, name, ok, c.wantName, c.wantOK)
		}
	}

	// 负控：表里每个名字都真实命中一次，且把任意一个名字改一个字母就不再命中。
	// 否则「只要进程名非空就命中」这种写坏的实现也能过上面一半用例。
	for _, want := range remoteViewerProcesses {
		if got, ok := MatchRemoteViewer([]string{want}); !ok || got != want {
			t.Fatalf("表里登记的 %q 应命中，实际 (%q, %v)", want, got, ok)
		}
		if _, ok := MatchRemoteViewer([]string{want + ".bak"}); ok {
			t.Errorf("%q 改一个后缀就不该命中（匹配必须整串相等）", want)
		}
	}
}

// TestDetectRemoteViewer 人工核对用：在装有远程串流的机器上应打印出发现的进程名。
// 这条只做探测、不硬断言 —— 本机装没装 ToDesk/向日葵是环境事实，不是代码契约。
func TestDetectRemoteViewer(t *testing.T) {
	name, ok := DetectRemoteViewer()
	t.Logf("DetectRemoteViewer -> name=%q ok=%v", name, ok)
	if !ok {
		t.Logf("（本机没有在跑的远程串流，属正常）")
		return
	}
	if name == "" {
		t.Error("ok=true 时进程名不能为空")
	}
	if _, matched := MatchRemoteViewer([]string{name}); !matched {
		t.Errorf("DetectRemoteViewer 返回了白名单外的名字 %q", name)
	}
}
