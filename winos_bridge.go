//go:build windows

package main

// winos_bridge.go 是根包与 internal/winos 之间唯一的接缝（T11：Windows 原生层迁出）。
//
// 迁走的九个文件（winui.go / ui_windows.go / mini_window.go / mini_remote.go /
// gamma.go / hotkeys.go / heartbeat_windows.go + 两份单测）原来直接住在 package main，
// 于是它们随手就能摸根目录的 exeFolder、assets、messageBox、flushShotMarks、
// versionLine。现在整层进了 L3 子包 internal/winos，这里补三件事：
//
//  1. init() 注入：程序目录（exeFolder 的函数式快照）、内嵌图标字节、版本文案，
//     并把心跳采集器注册进 internal/fsutil（原来是 heartbeat_windows.go 的 init 做的）；
//  2. 类型别名（= 不是新类型）：gammaParams / gammaPreset / hotkeyCombo / hotkeyAction /
//     hotkeyDispatcher / miniWindowState，让 routes_gamma.go 与 p2_ux_test.go 里的
//     类型声明与复合字面量一个字都不用改；
//  3. 同名薄转发：根目录其余文件（main.go / routes_system.go / routes_gamma.go /
//     p2_ux_test.go）的调用点签名保持逐字不变 —— 单个 commit 的 diff 才审得动。
//
// 依赖方向单向：internal/winos 只认标准库 + go-webview2 + internal/{fsutil,automation,peek}，
// 一个根包符号都不 import；所以这里的注入必须发生在任何窗口/热键/伽马动作之前
// （init 早于 main，也早于所有 handler）。

import (
	"os/exec"

	"tarkovmap/internal/fsutil"
	"tarkovmap/internal/winos"
)

func init() {
	winos.SetAppDirProvider(func() string { return exeFolder })
	winos.SetIconProvider(func() []byte {
		data, err := assets.ReadFile("TarkovLocalMap.ico")
		if err != nil {
			return nil
		}
		return data
	})
	winos.SetVersionLabelProvider(versionLine)
	// 心跳指纹（mini=... hotkeys=... shotPurge=...）由子包采集，写日志的那一层在 fsutil。
	fsutil.SetHeartbeatStatusProvider(winos.ProbeHeartbeatStatus)
}

// ===== 类型别名：零签名破坏 =====

type (
	gammaParams      = winos.GammaParams
	gammaPreset      = winos.GammaPreset
	hotkeyCombo      = winos.HotkeyCombo
	hotkeyAction     = winos.HotkeyAction
	hotkeyDispatcher = winos.HotkeyDispatcher
	miniWindowState  = winos.MiniWindowState
)

// ===== 原生窗口 / 托盘 / 单实例 =====

func messageBox(text, title string) { winos.MessageBox(text, title) }

func fatal(v ...any) { winos.Fatal(v...) }

func hideWindow(cmd *exec.Cmd) *exec.Cmd { return winos.HideWindow(cmd) }

func singleInstance() bool { return winos.SingleInstance() }

func openExternalURL(url string) error { return winos.OpenExternalURL(url) }

func windowMode() bool { return winos.WindowMode() }

func runWindowUI(url string) bool { return winos.RunWindowUI(url) }

func runMiniWindow(base string) bool { return winos.RunMiniWindow(base) }

func ensureActivationEvent() { winos.EnsureActivationEvent() }

func activateRunningInstance() bool { return winos.ActivateRunningInstance() }

func mainTopmost(on bool) (bool, error) { return winos.MainTopmost(on) }

func mainTopmostState() bool { return winos.MainTopmostState() }

func toggleMiniWindow(base string) (bool, error) { return winos.ToggleMiniWindow(base) }

func killMiniProcess() { winos.KillMiniProcess() }

// ===== 小地图状态 =====

func loadMiniWindowState() miniWindowState { return winos.LoadMiniWindowState() }

func saveMiniWindowState(st miniWindowState) (miniWindowState, error) {
	return winos.SaveMiniWindowState(st)
}

func mergeMiniWindowState(cur miniWindowState, opacity *float64, clickThrough *bool, x, y *int) miniWindowState {
	return winos.MergeMiniWindowState(cur, opacity, clickThrough, x, y)
}

func clampMiniRect(x, y, w, h, vx, vy, vw, vh int) (int, int) {
	return winos.ClampMiniRect(x, y, w, h, vx, vy, vw, vh)
}

func resetMiniPosition() (int, int, bool) { return winos.ResetMiniPosition() }

func nudgeMiniWindow(dx, dy int) (int, int, bool) { return winos.NudgeMiniWindow(dx, dy) }

// ===== 显示器伽马 =====

func recoverGammaOnStart() { winos.RecoverGammaOnStart() }

func gammaShutdown() { winos.GammaShutdown() }

func gammaSnapshot() map[string]any { return winos.GammaSnapshot() }

func gammaApplyPreset(id string) (bool, string) { return winos.GammaApplyPreset(id) }

func gammaApplyParams(p gammaParams) (bool, string) { return winos.GammaApplyParams(p) }

func gammaReset() { winos.GammaReset() }

// saveGammaState 目前没有根目录调用点（总开关的落盘已经在 winos.SetHotkeysEnabled 里），
// 但保留这条同名转发：gamma 状态文件是手工排障的入口，以后加路由时不必再想名字。
func saveGammaState() { winos.SaveGammaState() }

func startGammaHotkeys() { winos.StartGammaHotkeys() }

// ===== 全局快捷键 =====

func setHotkeyBase(url string) { winos.SetHotkeyBase(url) }

func hotkeySnapshot() []map[string]any { return winos.HotkeySnapshot() }

func hotkeyConflicts() []string { return winos.HotkeyConflicts() }

func hotkeyPath() string { return winos.HotkeyPath() }

func setHotkey(id string, combo hotkeyCombo) error { return winos.SetHotkey(id, combo) }

func resetHotkeys() { winos.ResetHotkeys() }

func newHotkeyDispatcher(buf int) *hotkeyDispatcher { return winos.NewHotkeyDispatcher(buf) }

func runHotkeyAction(a hotkeyAction) { winos.RunHotkeyAction(a) }

// ===== 心跳 =====

func probeHeartbeatStatus() string { return winos.ProbeHeartbeatStatus() }
