package gym

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// debugLog 把一轮的判读过程写到 exe 目录下的 gym-debug.log（每次开始覆盖）。
// 作用：回答「为什么没点」——每一拍读到了什么、预测成不成、卡在哪一步。
// 200ms 内同样的内容只记一条；带 PLAN / END / CLICK 的行必记。
type debugLog struct {
	mu       sync.Mutex
	f        *os.File
	last     time.Time
	lastBody string
}

func openDebugLog() *debugLog {
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	p := filepath.Join(filepath.Dir(exe), "gym-debug.log")
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return nil
	}
	return &debugLog{f: f}
}

func (d *debugLog) Close() {
	if d == nil || d.f == nil {
		return
	}
	d.mu.Lock()
	_ = d.f.Close()
	d.mu.Unlock()
}

func (d *debugLog) write(s string, force bool) {
	if d == nil || d.f == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	urgent := force || strings.Contains(s, "PLAN") || strings.HasPrefix(s, "END") || strings.HasPrefix(s, "CLICK") || strings.HasPrefix(s, "MISS")
	if !urgent && (now.Sub(d.last) < 200*time.Millisecond || s == d.lastBody) {
		return
	}
	d.last = now
	d.lastBody = s
	_, _ = d.f.WriteString(now.Format("15:04:05.000") + " " + s + "\n")
}

// Trace 是 Engine.Trace 的实现：普通判读行节流到 200ms 一条。
func (d *debugLog) Trace(s string) { d.write(s, false) }

// Note 记一条宿主事件（开始、抓帧错误、结束原因、点击结果），始终写入。
func (d *debugLog) Note(s string) { d.write(s, true) }
