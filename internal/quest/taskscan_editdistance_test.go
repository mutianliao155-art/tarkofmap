package quest

import "testing"

// 这组测试锁的是 P1-A6：taskscan 的编辑距离。
//
// 改造点只有两条（长度差剪枝 + 预转 []rune），但它是「扫一遍任务列表」的核心判据 ——
// 距离算错一个字，界面上的任务就会落到隔壁那一章，所以边界要逐条钉住。

func TestEditDistanceRunesMatchesEditDistance(t *testing.T) {
	pairs := [][2]string{
		{"", ""},
		{"", "abc"},
		{"a", "b"},
		{"撤离点", "撤离点"},
		{"撤离点", "撇离点"},
		{"湿活 - 1", "湿活 - 2"},
		{"塔科夫神射手 - 5", "塔科夫神射手 - 5"},
		{"塔科夫神射手 - 5", "塔科夫神射手-5"},
		{"惩罚者 - 1", "惩罚者"},
		{"ab", "abcdef"},
		{"abcdef", "ab"},
		{"化学 品", "化学品 - 3"},
		{"Pr一mk2突击型", "PR-MK2突击型"},
		{"短", "很长很长很长很长很长"},
		{"ABC", "abc"},
	}
	for _, p := range pairs {
		for _, cap := range []int{0, 1, 2, 3, 5, 100} {
			want := editDistance(p[0], p[1], cap)
			got := editDistanceRunes([]rune(p[0]), []rune(p[1]), cap)
			if want != got {
				t.Fatalf("editDistance(%q,%q,cap=%d)=%d，预转 rune 版给了 %d", p[0], p[1], cap, want, got)
			}
		}
	}
}

func TestEditDistanceBounds(t *testing.T) {
	cases := []struct {
		a, b string
		cap  int
		want int
	}{
		// 完全相等：任何 cap 都是 0。
		{"撤离点", "撤离点", 0, 0},
		{"ABC", "abc", 1, 2}, // 真实距离 3（三处大小写都不同）> cap → cap+1
		// 已知距离正好等于 cap：必须返回真实距离，不是 cap+1。
		{"撤离点", "撇离点", 1, 1},
		{"ab", "abc", 1, 1},
		// 超过 cap：一律 cap+1（调用方只关心「是否 <= cap」）。
		{"撤离点", "撇离点", 0, 1},
		{"ab", "abcdef", 2, 3},
		{"ab", "abcdef", 3, 4},
		{"ab", "abcdef", 10, 4},
		// 长度差剪枝：差值 10、cap 3 → 直接 cap+1，不进 DP。
		{"短", "很长很长很长很长很长", 3, 4},
		// 空串边界：距离就是另一侧的长度。
		{"", "", 0, 0},
		{"", "abc", 3, 3},
		{"", "abc", 2, 3},
		{"abc", "", 5, 3},
		// 单字替换 / 插入 / 删除各一例。
		{"湿活", "湿货", 1, 1},
		{"湿活", "湿活1", 1, 1},
		{"湿活1", "湿活", 1, 1},
	}
	for _, c := range cases {
		if got := editDistance(c.a, c.b, c.cap); got != c.want {
			t.Fatalf("editDistance(%q,%q,cap=%d) = %d，想要 %d", c.a, c.b, c.cap, got, c.want)
		}
		if got := editDistanceRunes([]rune(c.a), []rune(c.b), c.cap); got != c.want {
			t.Fatalf("editDistanceRunes(%q,%q,cap=%d) = %d，想要 %d", c.a, c.b, c.cap, got, c.want)
		}
	}
}

// TestEditDistanceSymmetric：剪枝不能只对「左边更长」成立。
func TestEditDistanceSymmetric(t *testing.T) {
	pairs := [][2]string{
		{"塔科夫神射手 - 5", "塔科夫神射手 - 6"},
		{"短名", "很长的名字"},
		{"", "x"},
		{"惩罚者", "惩 罚 者 - 1"},
	}
	for _, p := range pairs {
		for _, cap := range []int{1, 2, 3, 8} {
			ab := editDistance(p[0], p[1], cap)
			ba := editDistance(p[1], p[0], cap)
			if ab != ba {
				t.Fatalf("不对称：%q/%q cap=%d 给出 %d 与 %d", p[0], p[1], cap, ab, ba)
			}
		}
	}
}
