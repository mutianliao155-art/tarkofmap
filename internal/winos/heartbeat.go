//go:build windows

package winos

import (
	"fmt"

	"tarkovmap/internal/automation"
)

// ProbeHeartbeatStatus 采集心跳指纹：只放「会真正变化」的离散状态
// （小地图窗口在不在 / 热键总开关 / 待清理截图张数）。
//
// 不放时间、内存、goroutine 数这类每拍都变的量 —— 那种指纹永远在变，
// 等于没有节流，日志照样每分钟一行（见 internal/fsutil/applog.go 里那段统计）。
//
// 指纹格式（mini=... hotkeys=... shotPurge=...）是日志契约，p2_ux_test.go 逐段断言，
// 别改顺序、别加字段。
func ProbeHeartbeatStatus() string {
	mini := "off"
	if FindMiniWindow() != 0 {
		mini = "on"
	}
	hot := HotkeysEnabled()
	// 待清理张数走 automation.PendingPurgeCount()：shotClean 的内部锁不再穿出子包。
	pending := automation.PendingPurgeCount()
	return fmt.Sprintf("mini=%s hotkeys=%v shotPurge=%d", mini, hot, pending)
}
