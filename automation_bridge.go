package main

// automation_bridge.go 是 internal/automation 与根目录之间的唯一接缝。
//
// 自动截图与截图清理/HIPS 批处理全部进了子包，但根目录其余文件（routes_system.go /
// heartbeat_windows.go / phone_board.go / phone_snap.go / hotkeys.go /
// main.go / winui.go / ui_windows.go）仍然照旧调 tryAutoShot / pressShotKey / listShotFiles /
// flushShotMarks / itoa 这些名字。（taskscan_all.go 已随 T09b 进 internal/quest，
// 它现在直接调 automation 的导出函数，不再经这里。）
//
// 这里只做三件事：
//  1. init() 把两个外部依赖注入子包：程序目录（exeFolder）、全扫是否在跑（quest.AllScan.IsRunning）。
//     子包因此对根目录零依赖 —— 它自己声明 user32/kernel32 的过程，不再借 winui.go 的包级变量；
//  2. 类型别名：autoShotConfig / autoShotView / shotBinding / shotCleanConfig 等，
//     让调用点与测试里的类型声明一个字都不用改；
//  3. 薄转发函数，签名与迁移前逐字一致；另外保留 itoa（根目录十余个业务文件在用）。

import (
	"strconv"
	"time"

	"tarkovmap/internal/automation"
	"tarkovmap/internal/quest"
)

// procCloseHandle 关句柄，mini_remote.go 与 ui_windows.go 的进程句柄还在用它。
//
// 它原来长在根目录 autoshot.go 顶部那组 Win32 过程里；autoshot.go 迁进 internal/automation
// 之后子包自己声明了一份新的（不依赖根目录），而根目录这两个调用点仍需要一份 ——
// 就放在桥接文件里，不去动 winui.go 的包级变量。
var procCloseHandle = kernel32.NewProc("CloseHandle")

func init() {
	automation.SetAppDirProvider(func() string { return exeFolder })
	automation.SetScanRunningChecker(func() bool { return quest.AllScan.IsRunning() })
}

type (
	autoShotConfig     = automation.AutoShotConfig
	autoShotView       = automation.AutoShotView
	autoShotTestResult = automation.AutoShotTestResult

	// shotBinding 是游戏里「截图」这项实际绑定的键（phone_board.go / phone_snap.go 读 .Name）。
	shotBinding = automation.ShotBinding

	shotCleanConfig = automation.ShotCleanConfig
	shotCleanView   = automation.ShotCleanView
)

// itoa 是根目录十余个业务文件（hideoutlevels.go / prereq.go /
// mobile.go / phone_*.go）一直在用的十进制整数拼接。迁移前它是 cleaner.go 底部那份手写实现，
// 现在直接走标准库：两者对非负整数的输出逐字节一致，负数在新旧两边都没有调用点。
// （tasksync.go / taskscan_all.go 已随 T09b 进 internal/quest，那边用自己的 itoa。）
func itoa(n int) string { return strconv.Itoa(n) }

// ===== 自动截图 =====

func startAutoShot(folder, logs string) { automation.StartAutoShot(folder, logs) }

func tryAutoShot() (bool, string) { return automation.TryAutoShot() }

func autoShotSnapshot() autoShotView { return automation.AutoShotSnapshot() }

func saveAutoShotConfig(cfg autoShotConfig) error { return automation.SaveAutoShotConfig(cfg) }

func pressShotKey() { automation.PressShotKey() }

func refreshShotKey() shotBinding { return automation.RefreshShotKey() }

func currentShotKey() shotBinding { return automation.CurrentShotKey() }

// foregroundTarkov 判断游戏窗口是否在前台（带 300ms 缓存）。
func foregroundTarkov() bool { return automation.ForegroundTarkov() }

func pokeAutoShot() { automation.PokeAutoShot() }

func updateLatestShot(name string) { automation.UpdateLatestShot(name) }

func markAutoShot(t time.Time) { automation.MarkAutoShot(t) }

func markAutoShotFile(name string) { automation.MarkAutoShotFile(name) }

// ===== 截图清理 =====

func listShotFiles(dir string) ([]shotFile, error) { return automation.ListShotFiles(dir) }

func flushShotMarks() bool { return automation.FlushShotMarks() }

func startShotCleaner(dir string) { automation.StartShotCleaner(dir) }

func cleanShotNow(dir string, force bool) shotCleanView { return automation.CleanShotNow(dir, force) }

func shotCleanSnapshot(dir string) shotCleanView { return automation.ShotCleanSnapshot(dir) }

func saveShotCleanConfig(cfg shotCleanConfig) error {
	return automation.SaveShotCleanConfig(cfg)
}

// ===== 清理判据的观测入口（p2_ux_test.go 的回归用例仍按老名字调） =====

func shotMarksPath() string { return automation.ShotMarksPath() }

// resetShotMarks 清掉内存里的标记（含已精确登记的文件名与 dirty 标志）。
// 单测要「从零开始」，但 shotMarks 现在是子包的包级状态，只能经这条口子复位。
func resetShotMarks() { automation.ResetShotMarksForTest() }

// setShotMarksLoaded 直接把「已经读过磁盘」置位（用例要跳过懒加载时用）。
func setShotMarksLoaded(loaded bool) { automation.SetShotMarksLoadedForTest(loaded) }

func isAutoShot(mod time.Time) bool { return automation.IsAutoShot(mod) }

func appendShotMark(times []int64, sec int64, maxLen int) []int64 {
	return automation.AppendShotMark(times, sec, maxLen)
}

func sortShots(files []shotFile) { automation.SortShots(files) }
