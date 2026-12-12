//go:build windows

package main

import (
	"fmt"

	"tarkovmap/internal/fsutil"
)

// probeHeartbeatStatus 采集心跳指纹：只放「会真正变化」的离散状态
// （小地图窗口在不在 / 热键总开关 / 待清理截图张数）。
//
// 不放时间、内存、goroutine 数这类每拍都变的量 —— 那种指纹永远在变，
// 等于没有节流，日志照样每分钟一行（见 internal/fsutil/applog.go 里那段统计）。
func probeHeartbeatStatus() string {
	mini := "off"
	if findMiniWindow() != 0 {
		mini = "on"
	}
	gammaState.Lock()
	hot := gammaState.hotkeys
	gammaState.Unlock()
	shotClean.Lock()
	pending := shotClean.PendingCount
	shotClean.Unlock()
	return fmt.Sprintf("mini=%s hotkeys=%v shotPurge=%d", mini, hot, pending)
}

func init() {
	fsutil.SetHeartbeatStatusProvider(probeHeartbeatStatus)
}
