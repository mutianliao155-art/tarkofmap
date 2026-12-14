package mapstate

// 截图异常细分诊断（清单 08）的单元测试。
//
// 覆盖全部 6 种异常状态 + 恢复正常后 Code/Message/Hint 自动清空：
//   dir_unreadable / no_screenshots / too_early / no_coords /
//   invalid_coords / map_mismatch / 正常。

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func diagTestMap() Map {
	return Map{
		Projection: Projection{Image: "maps/Test.svg", Width: 1000, Height: 1000, A: 0.001, D: 0.001},
		Title:      "测试图",
		Floors: []Projection{
			{Image: "maps/Test.svg", Name: "地面", Low: -100, High: 100},
		},
	}
}

func writeDiagPNG(t *testing.T, dir, name string, mod time.Time) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("png"), 0o644); err != nil {
		t.Fatalf("写测试 PNG %s 失败：%v", name, err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatalf("改 mtime %s 失败：%v", name, err)
	}
}

func TestInspectShotStatusAllCases(t *testing.T) {
	mp := diagTestMap()
	since := time.Date(2026, 12, 14, 12, 0, 0, 0, time.Local)
	recent := since.Add(5 * time.Minute)
	old := since.Add(-10 * time.Minute)

	// 1) dir_unreadable：未配置 / 目录不存在。
	if got := InspectShotStatus("", mp, since); got.Code != ShotIssueDirUnreadable {
		t.Fatalf("空目录应为 dir_unreadable，实际 %+v", got)
	}
	if got := InspectShotStatus(filepath.Join(t.TempDir(), "不存在的目录"), mp, since); got.Code != ShotIssueDirUnreadable {
		t.Fatalf("不存在目录应为 dir_unreadable，实际 %+v", got)
	}
	if got := InspectShotStatus("", mp, since); got.Message == "" || got.Hint == "" {
		t.Fatalf("dir_unreadable 应带中文说明与处理建议，实际 %+v", got)
	}

	// 2) no_screenshots：目录可读但没有任何 .png。
	empty := t.TempDir()
	if err := os.WriteFile(filepath.Join(empty, "readme.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := InspectShotStatus(empty, mp, since); got.Code != ShotIssueNoScreenshots {
		t.Fatalf("空 PNG 目录应为 no_screenshots，实际 %+v", got)
	}

	// 3) too_early：存在有效坐标截图，但全部早于本局开始时间。
	earlyDir := t.TempDir()
	writeDiagPNG(t, earlyDir, "2026-12-14[11-50]_100, 5, 300_0, 0, 0, 1_old.png", old)
	if got := InspectShotStatus(earlyDir, mp, since); got.Code != ShotIssueTooEarly {
		t.Fatalf("全部早于 since 应为 too_early，实际 %+v", got)
	}

	// 4) no_coords：本局时段内有 .png 但文件名不含坐标。
	noCoordDir := t.TempDir()
	writeDiagPNG(t, noCoordDir, "0成就.png", recent)
	if got := InspectShotStatus(noCoordDir, mp, since); got.Code != ShotIssueNoCoords {
		t.Fatalf("无坐标文件名应为 no_coords，实际 %+v", got)
	}
	// 也覆盖「有坐标格式前缀但解析失败」之外的普通 PNG 与旧坐标截图混合：本局时段内仍 no_coords。
	writeDiagPNG(t, noCoordDir, "2026-12-14[11-50]_100, 5, 300_0, 0, 0, 1_old.png", old)
	if got := InspectShotStatus(noCoordDir, mp, since); got.Code != ShotIssueNoCoords {
		t.Fatalf("本局内只有普通 PNG 应为 no_coords，实际 %+v", got)
	}

	// 5) invalid_coords：坐标格式前缀，但四元数零范数 / 数值非法。
	badDir := t.TempDir()
	writeDiagPNG(t, badDir, "2026-12-14[12-05]_100, 5, 300_0, 0, 0, 0_bad.png", recent)
	if got := InspectShotStatus(badDir, mp, since); got.Code != ShotIssueInvalidCoords {
		t.Fatalf("零范数四元数应为 invalid_coords，实际 %+v", got)
	}
	// 负控：换一张合法坐标截图，必须恢复为空（不再误报 invalid_coords）。
	writeDiagPNG(t, badDir, "2026-12-14[12-06]_100, 5, 300_0, 0, 0, 1_good.png", recent)
	if got := inspectShotStatusWith(NewStrictShotIndex(), badDir, mp, since); !got.OK() {
		t.Fatalf("补一张合法截图后应恢复正常，实际 %+v", got)
	}

	// 6) map_mismatch：有效坐标截图投影到当前地图后越界。
	mismatchDir := t.TempDir()
	// 坐标 (5000, 5, 5000) 在 A=D=0.001 下投影 U/V ≈ 5，越界。
	writeDiagPNG(t, mismatchDir, "2026-12-14[12-07]_5000, 5, 5000_0, 0, 0, 1_far.png", recent)
	if got := InspectShotStatus(mismatchDir, mp, since); got.Code != ShotIssueMapMismatch {
		t.Fatalf("投影越界应为 map_mismatch，实际 %+v", got)
	}

	// 7) 正常：有效坐标且落在地图范围内 → Code/Message/Hint 全为空。
	okDir := t.TempDir()
	writeDiagPNG(t, okDir, "2026-12-14[12-08]_100, 5, 300_0, 0, 0, 1_ok.png", recent)
	got := InspectShotStatus(okDir, mp, since)
	if !got.OK() || got.Code != "" || got.Message != "" || got.Hint != "" {
		t.Fatalf("正常定位应返回全空诊断，实际 %+v", got)
	}
	// 恢复后的自动清空：把越界图换成正常图（同目录、更新 mtime），诊断必须清空。
	writeDiagPNG(t, mismatchDir, "2026-12-14[12-09]_100, 5, 300_0, 0, 0, 1_ok.png", recent)
	if again := inspectShotStatusWith(NewStrictShotIndex(), mismatchDir, mp, since); !again.OK() {
		t.Fatalf("恢复正常后异常字段应自动清空，实际 %+v", again)
	}

	// 8) 边界：since 为零值表示不限时段（全部 PNG 都视为本局内）。
	anyDir := t.TempDir()
	writeDiagPNG(t, anyDir, "2026-12-14[11-50]_100, 5, 300_0, 0, 0, 1_old.png", old)
	if got := InspectShotStatus(anyDir, mp, time.Time{}); !got.OK() {
		t.Fatalf("since 零值应不限时段并恢复正常，实际 %+v", got)
	}
}
