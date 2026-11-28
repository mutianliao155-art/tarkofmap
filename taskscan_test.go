package main

import (
	"os"
	"time"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormOCR(t *testing.T) {
	cases := map[string]string{
		"撤 离 点 （ 地 下 室 ）": "撤离点地下室",
		"撇 离 点":         "撤离点",
		"  找到撤离点 ":     "找到撤离点",
		"ZB-1012":       "zb1012",
	}
	for in, want := range cases {
		if got := normOCR(in); got != want {
			t.Fatalf("normOCR(%q)=%q want %q", in, got, want)
		}
	}
}

func TestEditDistanceAndTolerance(t *testing.T) {
	if d := editDistance("撤离点", "撤离点", 3); d != 0 {
		t.Fatalf("same dist=%d", d)
	}
	if d := editDistance("撤离点", "撇离点", 3); d != 1 {
		t.Fatalf("one swap dist=%d", d)
	}
	if d := editDistance("ab", "abcdef", 2); d != 3 {
		t.Fatalf("over cap dist=%d", d)
	}
	if tolerance("影子雇员") != 1 || tolerance("塔科夫式手腕") != 2 {
		t.Fatalf("tolerance drift: %d %d", tolerance("影子雇员"), tolerance("塔科夫式手腕"))
	}
}

func TestMatchTasks(t *testing.T) {
	names := []string{"影子雇员", "储备专家", "小本生意 - 3", "塔科夫式手腕"}
	lines := []string{
		"影子雇员",
		"小 本 生 意 - 3  海关",
		"储备专家 等级 4",
		"塔科夫式手豌",  // 认错一个字
		"找到撤离点",   // 不是任务名
	}
	matches, unknown := matchTasks(lines, names)
	got := map[string]int{}
	for _, m := range matches {
		got[m.Name] = m.Dist
	}
	for _, want := range []string{"影子雇员", "小本生意 - 3", "储备专家", "塔科夫式手腕"} {
		if _, ok := got[want]; !ok {
			t.Fatalf("missed %q, matches=%v unknown=%v", want, matches, unknown)
		}
	}
	if len(unknown) != 1 || !strings.Contains(unknown[0], "找到撤离点") {
		t.Fatalf("unknown=%v", unknown)
	}
}

func TestOCRImage(t *testing.T) {
	if os.Getenv("OCR_TEST") == "" {
		t.Skip("set OCR_TEST=1 to run Windows OCR")
	}
	path := filepath.Join("dev", "shots", "tasks-sample.png")
	if _, err := os.Stat(path); err != nil {
		t.Skip("sample image missing")
	}
	lines, err := ocrLines(path, 30*time.Second, 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("ocr lines: %d", len(lines))
	for _, l := range lines {
		t.Logf("  %s", l)
	}
	matches, unknown := matchTasks(lines, taskNames("."))
	t.Logf("matches: %v", matches)
	t.Logf("unknown: %v", unknown)
	if len(matches) < 4 {
		t.Fatalf("too few matches: %d", len(matches))
	}
}

func TestRowBands(t *testing.T) {
	rows := []ocrRow{
		{X: 10, Y: 100, W: 40, H: 20, Text: "海关"},
		{X: 500, Y: 102, W: 80, H: 20, Text: "进行中!"},
		{X: 300, Y: 100, W: 120, H: 20, Text: "医疗隐私 - 5"},
		{X: 10, Y: 140, W: 40, H: 20, Text: "储备站"},
	}
	got := rowBands(rows)
	if len(got) != 2 {
		t.Fatalf("bands=%v", got)
	}
	if got[0] != "海关 | 医疗隐私 - 5 | 进行中!" || got[1] != "储备站" {
		t.Fatalf("bands=%v", got)
	}
}

func TestRowStatus(t *testing.T) {
	cases := map[string]string{
		"海关 | 医疗隐私 - 5 | 已完成 | 100%": "done",
		// 目标做完但还没交任务：状态列还是「进行中！」+ 100%，必须判 active，点位不能收起来。
		"海关 | 医疗隐私 - 5 | 进 行 中 ! | 100%": "active",
		// OCR 实测会把 100% 认成「1 00 ％」，进度兜底不能因此失效。
		"海关 | 医疗隐私 - 5 | 1 00 ％": "done",
		"海关 | 医疗隐私 - 5 | 24 ％":  "",
		"海关 | 医疗隐私 - 5 | 进 行 中 !": "active",
		"海关 | 医疗隐私 - 5":           "",
	}
	for raw, want := range cases {
		if got := rowStatus(raw); got != want {
			t.Errorf("rowStatus(%q)=%q want %q", raw, got, want)
		}
	}
}

func TestMatchRowTasksStatus(t *testing.T) {
	names := []string{"医疗隐私 - 5", "湿活 - 5"}
	rows := []ocrRow{
		{X: 300, Y: 100, W: 120, H: 20, Text: "医疗隐私 - 5"},
		{X: 600, Y: 100, W: 80, H: 20, Text: "已完成"},
		{X: 300, Y: 140, W: 100, H: 20, Text: "湿活 - 5"},
		{X: 600, Y: 142, W: 80, H: 20, Text: "进行中!"},
	}
	matches, unknown := matchRowTasks(rows, names)
	if len(matches) != 2 {
		t.Fatalf("matches=%v unknown=%v", matches, unknown)
	}
	got := map[string]string{}
	for _, m := range matches {
		got[m.Name] = m.Status
	}
	if got["医疗隐私 - 5"] != "done" || got["湿活 - 5"] != "active" {
		t.Fatalf("statuses=%v", got)
	}
}

func TestOCRRowStatusImage(t *testing.T) {
	if os.Getenv("OCR_TEST") == "" {
		t.Skip("set OCR_TEST=1 to run Windows OCR")
	}
	path := filepath.Join("dev", "shots", "status-sample.png")
	if _, err := os.Stat(path); err != nil {
		t.Skip("sample image missing")
	}
	rows, err := ocrRows(path, 30*time.Second, 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("ocr rows: %d", len(rows))
	names := []string{"情报就是力量", "罪证", "新路线，新机遇", "危机四伏塔科夫"}
	matches, unknown := matchRowTasks(rows, names)
	done, active := 0, 0
	for _, m := range matches {
		t.Logf("  %s [%s] d=%d", m.Name, m.Status, m.Dist)
		switch m.Status {
		case "done":
			done++
		case "active":
			active++
		}
	}
	t.Logf("unknown: %v", unknown)
	if len(matches) < 4 || done < 2 || active < 2 {
		t.Fatalf("matches=%d done=%d active=%d", len(matches), done, active)
	}
}
