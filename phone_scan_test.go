package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestPhoneScanRealShot 用真实截图回放「抓一张」的识别链路：
// 截图 → OCR → 整行匹配物品 → 判决。默认拿 TARKOV_PHONE_SHOT 指定的文件，
// 没给就在 D:\TarkovScreenshots 里挑最新一张；两者都没有就跳过（build.ps1 会跑 go test ./...）。
func TestPhoneScanRealShot(t *testing.T) {
	path := os.Getenv("TARKOV_PHONE_SHOT")
	if path == "" {
		dir := os.Getenv("TARKOV_SCREENSHOTS")
		if dir == "" {
			dir = `D:\TarkovScreenshots`
		}
		files, _ := listShotFiles(dir)
		if len(files) > 0 {
			path = filepath.Join(dir, files[0].Name)
		}
	}
	if path == "" {
		t.Skip("没有截图样本：设 TARKOV_PHONE_SHOT 指到一张背包截图")
	}
	if _, err := os.Stat(path); err != nil {
		t.Skipf("截图不在：%v", err)
	}

	start := time.Now()
	// 走生产路径（不是单跑 1.0 倍），否则测试和手机看到的不是同一套结果。
	rows, err := ocrRowsMulti(path, 60*time.Second)
	if err != nil {
		t.Fatalf("OCR 失败：%v", err)
	}
	items := phoneMatchRows(rows)
	t.Logf("截图 %s：%d 行 OCR，命中 %d 件，用时 %dms", filepath.Base(path), len(rows), len(items), time.Since(start).Milliseconds())

	idxs := loadPhoneItems()
	seen := map[string]bool{}
	for _, it := range items {
		if seen[it.Name] {
			continue
		}
		seen[it.Name] = true
		tag := ""
		if idxs != nil {
			if info := idxs.byID[it.ID]; info != nil {
				tag = fmt.Sprintf(" 价 %d", info.Price)
			}
		}
		t.Logf("  命中：%s（id=%s）%s", it.Name, it.ID, tag)
	}
	if len(rows) > 0 && len(items) == 0 {
		t.Logf("一行都没命中，前 10 行原文：")
		for i, r := range rows {
			if i >= 10 {
				break
			}
			t.Logf("  [%d] %q", i, r.Text)
		}
	}
}
