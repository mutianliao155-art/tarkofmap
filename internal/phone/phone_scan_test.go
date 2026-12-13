package phone

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tarkovmap/internal/catalog"
	"tarkovmap/internal/ocr"
	"tarkovmap/internal/quest"
)

// phoneScanBaselineShot：AGENTS.md 记的基线图（2026-12-05 17:08 那张装备界面，
// 文件名里带 `_7.01 (0).png`）。只有确实喂了这张图才按绝对值断言 —— 其它真实截图
// 的内容没人量过，只能断下限，否则换一张图就假红。
const (
	phoneScanBaselineDate = "2026-12-05[17-08]"
	phoneScanBaselineTail = "_7.01 (0)"
	phoneScanBaselineRows = 98
	phoneScanBaselineHits = 23
)

type phoneScanRun struct {
	rows  int
	items int
	names []string
	ids   []string
	took  time.Duration
}

func runPhoneScan(path string) (phoneScanRun, []string, error) {
	start := time.Now()
	// 走生产路径（不是单跑 1.0 倍），否则测试和手机看到的不是同一套结果。
	rows, err := ocr.RowsMulti(path, 60*time.Second, func(s string) int {
		return quest.RuneLen(catalog.NormName(s))
	})
	if err != nil {
		return phoneScanRun{}, nil, err
	}
	items := MatchRows(rows)
	run := phoneScanRun{rows: len(rows), items: len(items), took: time.Since(start)}
	texts := make([]string, 0, len(rows))
	for _, r := range rows {
		texts = append(texts, r.Text)
	}
	for _, it := range items {
		run.names = append(run.names, it.Name)
		run.ids = append(run.ids, it.ID)
	}
	return run, texts, nil
}

// TestPhoneScanRealShot 用真实截图回放「抓一张」的识别链路：
// 截图 → OCR（1.0 + 2.0 双档合并）→ 整行匹配物品 → 判决。
//
// 只认 TARKOV_PHONE_SHOT：**不**自动回落 D:\TarkovScreenshots。旧版回落之后，
// 没设变量的机器也会拉起两次 OCR，而且一条断言都没有 —— 命中 0 件照样绿，
// 「只打 log 永远绿」正是这条回归最容易退化的地方。
//
//	$env:TARKOV_PHONE_SHOT='<装备界面 png>'; go test -run TestPhoneScanRealShot -v ./internal/phone
func TestPhoneScanRealShot(t *testing.T) {
	path := os.Getenv("TARKOV_PHONE_SHOT")
	if path == "" {
		t.Skip("没有样本：TARKOV_PHONE_SHOT 未设置（指到一张背包/装备界面 png 才跑；不再自动回落截图目录）")
	}
	if _, err := os.Stat(path); err != nil {
		t.Skipf("截图不在：%v", err)
	}

	// 连跑两遍：OCR 偶发丢字会让命中件数抖动，只跑一遍的断言会时绿时红。
	// 两遍必须给出完全相同的行数、件数与名字序列。
	first, texts, err := runPhoneScan(path)
	if err != nil {
		t.Fatalf("OCR 失败：%v", err)
	}
	second, _, err := runPhoneScan(path)
	if err != nil {
		t.Fatalf("第二遍 OCR 失败：%v", err)
	}

	base := filepath.Base(path)
	t.Logf("截图 %s：第 1 遍 %d 行 OCR / 命中 %d 件 / %dms；第 2 遍 %d 行 / %d 件 / %dms",
		base, first.rows, first.items, first.took.Milliseconds(),
		second.rows, second.items, second.took.Milliseconds())

	idxs := loadItems()
	seen := map[string]bool{}
	for i, name := range first.names {
		if seen[name] {
			continue
		}
		seen[name] = true
		tag := ""
		if idxs != nil {
			if info := idxs.ByID[first.ids[i]]; info != nil {
				tag = fmt.Sprintf(" 价 %d", info.Price)
			}
		}
		t.Logf("  命中：%s（id=%s）%s", name, first.ids[i], tag)
	}

	// 1) 确定性：两遍结果必须一致，否则下面的下限断言本身不可信。
	if first.rows != second.rows || first.items != second.items ||
		strings.Join(first.names, "\x00") != strings.Join(second.names, "\x00") {
		t.Fatalf("连续两遍结果不一致：第 1 遍 %d 行/%d 件，第 2 遍 %d 行/%d 件（OCR 输出不稳定，先查这一步再谈匹配）",
			first.rows, first.items, second.rows, second.items)
	}

	// 2) 下限：这张是「抓一张」的正样本，一行都没读到、或者一件都没认出来，
	//    说明 OCR 链路或匹配器已经崩了 —— 绝不允许 0 命中还绿灯。
	if first.rows == 0 {
		t.Fatalf("OCR 一行都没读到：%s", base)
	}
	if first.items == 0 {
		t.Logf("一行都没命中，前 10 行原文：")
		for i, text := range texts {
			if i >= 10 {
				break
			}
			t.Logf("  [%d] %q", i, text)
		}
		t.Fatalf("命中 0 件（%d 行 OCR）：匹配器或 phone-items 索引坏了，不是数据问题", first.rows)
	}

	// 3) 基线图按 AGENTS.md 记的绝对值断言（改匹配器先跑这条：数字变小=丢件，变大要逐条核）。
	if strings.Contains(base, phoneScanBaselineDate) && strings.Contains(base, phoneScanBaselineTail) {
		if first.rows != phoneScanBaselineRows || first.items != phoneScanBaselineHits {
			t.Errorf("基线图数字变了：%d 行 / %d 件，want %d 行 / %d 件（变小说明丢件，变大要逐条核原文）",
				first.rows, first.items, phoneScanBaselineRows, phoneScanBaselineHits)
		}
	} else {
		t.Logf("非基线图（文件名不含 %s / %s），只断下限", phoneScanBaselineDate, phoneScanBaselineTail)
	}
}
