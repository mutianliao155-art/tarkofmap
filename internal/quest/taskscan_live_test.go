package quest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tarkovmap/internal/ocr"
)

// TestScanRealShots 拿真实截图跑一遍完整识别链路（OCR + 行聚合 + 匹配），
// 用来回答「扫一遍到底能认出多少条、还剩几行没认出来」。
//
// 默认跳过：它要真的拉起 PowerShell 跑 WinRT OCR，一条 3 秒左右。
// 想跑就设环境变量：
//
//	$env:TARKOV_SHOT_DIR="D:\TarkovScreenshots"
//	$env:TARKOV_SHOT_GLOB="2026-11-30[00-2*.png"
//	go test -run TestScanRealShots -v ./...
func TestScanRealShots(t *testing.T) {
	dir := os.Getenv("TARKOV_SHOT_DIR")
	if dir == "" {
		t.Skip("需要 TARKOV_SHOT_DIR 才跑真实截图（会拉起 OCR）")
	}
	pattern := os.Getenv("TARKOV_SHOT_GLOB")
	if pattern == "" {
		pattern = "*.png"
	}
	files, err := filepath.Glob(filepath.Join(dir, pattern))
	if err != nil {
		t.Fatalf("通配符不对：%v", err)
	}
	if len(files) == 0 {
		t.Skipf("没找到截图（目录不存在或不匹配）：%s", filepath.Join(dir, pattern))
	}
	names := TaskNames(".")
	if len(names) == 0 {
		t.Fatal("tasks.json 里的任务名读不出来")
	}
	t.Logf("任务名 %d 个，截图 %d 张", len(names), len(files))

	union := map[string]bool{}
	found, unknownAll := 0, 0
	for _, f := range files {
		matches, unknown, lines, err := ScanShot(f, names, 40*time.Second)
		if err != nil {
			t.Fatalf("%s 识别失败：%v", filepath.Base(f), err)
		}
		found += len(matches)
		unknownAll += len(unknown)
		for _, m := range matches {
			union[m.Name] = true
		}
		got := make([]string, 0, len(matches))
		for _, m := range matches {
			got = append(got, m.Name)
		}
		t.Logf("%-28s 行=%d 命中=%d 未认=%d  %s", filepath.Base(f), lines, len(matches), len(unknown), strings.Join(got, " / "))
		for _, u := range unknown {
			t.Logf("    未认出行：%s", u)
		}
		// 切列诊断（只打 log，不参与断言）：这张图到底有没有走切列、名称列命中了几行。
		// 宽度读不到（imageWidth=0）时会走整行回退，这里的「切列=否」就是那条路径。
		logSplitColumns(t, f)
	}
	t.Logf("合计：命中 %d 次 / 去重后 %d 个任务 / 未认出行 %d 条", found, len(union), unknownAll)
	// 下限断言：这一条是「扫任务」的回归基线。给了真实截图、OCR 也跑通了，
	// 却一条任务都没认出来 —— 那是匹配器/行聚合整条链路崩了（典型：OCR 全是空行、
	// 任务名全落进 unknown），绝不能只打一行 log 就绿灯。
	if found == 0 {
		t.Fatalf("%d 张截图里一条任务都没认出来（未认出行 %d 条）：匹配链路坏了，先看上面每张的「未认出行」", len(files), unknownAll)
	}
}

// logSplitColumns 把一张图的切列情况打出来：图宽、切得出名称列的 band 数、名称列命中数。
// 只 log 不断言 —— 它是给「这张图到底有没有走新路径」用的诊断，不是回归门槛
// （回归门槛还是上面那条「一条都没认出来就失败」）。
// OCR 再跑一遍是故意的：这里要的是和 scanShot 里同一档（scale=1.0）的坐标，
// 且只看日志，多跑一次的代价只在显式设了 TARKOV_SHOT_DIR 时才发生。
func logSplitColumns(t *testing.T, path string) {
	width := ocr.ImageWidth(path)
	rows, err := ocr.Rows(path, 40*time.Second, 1)
	if err != nil || len(rows) == 0 {
		t.Logf("    切列：宽=%d 读不到行坐标（%v），走整行回退", width, err)
		return
	}
	bands := groupBands(rows)
	valid, withName, withStatus := 0, 0, 0
	for _, b := range bands {
		cols := splitColumns(b, width)
		if !cols.Valid {
			continue
		}
		valid++
		if cols.Name != nil {
			withName++
		}
		if cols.Status != nil {
			withStatus++
		}
	}
	t.Logf("    切列：宽=%d band=%d 切出列=%d 名称列=%d 状态列=%d",
		width, len(bands), valid, withName, withStatus)
}
