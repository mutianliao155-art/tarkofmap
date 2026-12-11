package main

// app.log：记下启动、退出和致命错误。
// windowsgui 版本没有控制台，进程要是自己退了，事后只能靠这个文件知道为什么。
import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"
	"unicode/utf8"
)

var appLogMu sync.Mutex

// tokenLikeRe 匹配「形似手机令牌」的长十六进制串（phoneConfig 生成的是 24 字节 = 48 个 hex）。
// 任务 id 是 24 位 hex，不会命中；日志里连续 32+ 位 hex 目前只有手机令牌这一种来源。
var tokenLikeRe = regexp.MustCompile(`[0-9a-fA-F]{32,}`)

// redactTokens 把一串文本里形似令牌的部分打码成「前 4 位 + ***」。
//
// 铁律：**只在写日志这一层打码**。redactTokens 是纯函数，返回值不回流到
// phonePanelURL / /mobile-links / 手机网关的前缀匹配 —— 任何「顺手把变量也改了」
// 的写法都会让手机端扫码地址失效（那是真实鉴权凭据，不是日志）。
//
// 为什么放在这里而不是逐个调用点：logEvent 是 app.log 的唯一写入口，
// 在这一层统一打码，以后新加的日志点也不会再漏出明文令牌。
func redactTokens(s string) string {
	return tokenLikeRe.ReplaceAllStringFunc(s, func(m string) string {
		return m[:4] + "***"
	})
}

// appLogPath 返回程序目录下的 app.log；exeFolder 还没算出来时现算一次。
func appLogPath() string {
	dir := exeFolder
	if dir == "" {
		if exe, err := os.Executable(); err == nil {
			dir = filepath.Dir(exe)
		}
	}
	return filepath.Join(dir, "app.log")
}

// truncateTail 保留尾部约 keep 字节，但只在换行处切。
// 直接按字节切会把 UTF-8 汉字劈成半个字符，截断后的第一行永远是乱码，
// 而乱码正好出现在最该看的位置（上一次崩溃前后几行）。
func truncateTail(data []byte, keep int) []byte {
	if len(data) <= keep {
		return data
	}
	cut := len(data) - keep
	if i := bytes.IndexByte(data[cut:], '\n'); i >= 0 {
		return data[cut+i+1:]
	}
	// 一个换行都没有时只能按字节切，但必须先退到最近的 rune 边界：
	// 否则 cut 落在汉字中间就会切出半个字符，而这段正是「崩溃前最后几行」。
	// RuneStart 认的是 UTF-8 首字节（ASCII、0xC2~0xF4）；连续截断的图省事写法
	// （data[cut]&0xC0 == 0x80 才算续字节）在多字节前会被误伤，别换。
	for cut < len(data) && !utf8.RuneStart(data[cut]) {
		cut++
	}
	return data[cut:]
}

// logEvent 追加一行日志；超过 256 KB 先截到后 64 KB，免得无限长。
func logEvent(format string, a ...any) {
	appLogMu.Lock()
	defer appLogMu.Unlock()
	path := appLogPath()
	if fi, err := os.Stat(path); err == nil && fi.Size() > 256*1024 {
		if data, err := os.ReadFile(path); err == nil {
			_ = os.WriteFile(path, truncateTail(data, 64*1024), 0o644)
		}
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	msg := redactTokens(fmt.Sprintf(format, a...))
	line := time.Now().Format("2006-01-02 15:04:05") + " [" + fmt.Sprint(os.Getpid()) + "] " + msg + "\n"
	_, _ = f.WriteString(line)
}

// appLogf 是「往 app.log 记一行」的显式别名。调用方写 appLogf 只是把意图写在名字上：
// 记日志，不弹框、不中断调用方的主流程。实现在 logEvent 一处，别在旁边再造第二份写文件的代码。
func appLogf(format string, a ...any) {
	logEvent(format, a...)
}

// ===== 心跳降噪 =====
//
// 心跳原本是无条件的每分钟一行 alive，task sync 每分钟再一行「心跳 N 轮」。
// 实测 app.log 1986 行里 1024 行是这两类（51.6%：task sync 心跳 1001 + alive 23），
// 而 app.log 超过 256 KB 会从头部截断 —— 重复心跳把有价值的启动/故障历史挤掉了。
//
// 规则：状态指纹变了立刻写（故障、小地图开关、热键总开关都算状态变化），
// 指纹没变就至少隔 heartbeatQuietEvery 才写一行。这样「最后一行的时间 = 进程死掉的时刻」
// 仍然成立（误差上限 5 分钟），日志量却回到每天几十行。
const heartbeatQuietEvery = 5 * time.Minute

// throttleEntry 是某个 key 上一次真正写日志时的指纹与时刻。
type throttleEntry struct {
	fp string
	at time.Time
}

// logThrottle 按 key 记住上次写日志的状态指纹，用来给「周期性但多数时候没变化」的日志降频。
type logThrottle struct {
	mu   sync.Mutex
	last map[string]throttleEntry
}

// allow 判断这一次该不该写：指纹变了 → 立刻 true 并记下新指纹；
// 指纹没变 → 距上次写满 min 才 true。now 由调用方传入，测试可以注入假时钟。
//
// 时钟回拨（now 早于上次记录）时按「该写」处理：否则回拨期间的日志会被永久吞掉，
// 而且 last.at 停在未来，要等真实时间追上去才恢复。
func (t *logThrottle) allow(key, fp string, now time.Time, min time.Duration) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.last == nil {
		t.last = make(map[string]throttleEntry)
	}
	prev, seen := t.last[key]
	if seen && prev.fp == fp && !now.Before(prev.at) && now.Sub(prev.at) < min {
		return false
	}
	t.last[key] = throttleEntry{fp: fp, at: now}
	return true
}

var appLogThrottle = &logThrottle{}

// logEventWhenChanged 写一行带状态指纹的日志：
//   - 指纹和上次不同 → 立即写（状态变化不能等）
//   - 指纹相同 → 至少隔 min 才写一行
//
// 返回是否真的写了。指纹一般直接拼进 format，事后能从日志里看出当时是什么状态。
func logEventWhenChanged(key, fp string, min time.Duration, format string, a ...any) bool {
	if !appLogThrottle.allow(key, fp, time.Now(), min) {
		return false
	}
	logEvent(format, a...)
	return true
}

// heartbeatStatus 由平台层（heartbeat_windows.go）注入：返回当前离散状态的指纹。
// 放在变量里是为了让 applog.go 不依赖 Windows 专有符号，测试也能换成固定串。
var heartbeatStatus = func() string { return "no-probe" }

// startHeartbeat 每分钟看一次状态，只在「状态变了 / 距上次满 5 分钟」时写一行 alive。
// 进程要是突然没了，最后一行的时间仍然是死掉的时刻（误差 ≤ heartbeatQuietEvery）。
func startHeartbeat() {
	go func() {
		for {
			time.Sleep(60 * time.Second)
			fp := heartbeatStatus()
			logEventWhenChanged("alive", fp, heartbeatQuietEvery, "alive %s", fp)
		}
	}()
}
