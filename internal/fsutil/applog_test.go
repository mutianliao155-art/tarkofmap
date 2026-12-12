package fsutil

// app.log 的纯函数与落盘回归：
//   - TruncateTail：超限截断时不能把中文 UTF-8 劈成半个字符。
//     优先在换行处切；「整份日志一行都没有换行」的退化分支走裸字节切，但生产代码
//     已按 utf8.RuneStart 退到最近的 rune 边界（见文末用例），两个分支都不会切出半个汉字。
//   - RedactTokens：手机令牌在写日志那一层打码，24 位任务 id 不许被误伤。
//   - LogEvent / LogEventWhenChanged / LogThrottle：写盘落点由 SetAppDirProvider 决定，
//     节流规则「状态变化立即写、无变化 5 分钟一行」。
import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// withAppDir 把日志落点指到临时目录：本包不读 exeFolder，落点靠 provider 注入。
func withAppDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	SetAppDirProvider(func() string { return dir })
	t.Cleanup(func() { SetAppDirProvider(nil) })
	return dir
}

// TestTruncateTailKeepsShortInput 短于上限时原样返回（不能多做一次拷贝或裁掉尾行）。
func TestTruncateTailKeepsShortInput(t *testing.T) {
	data := []byte("启动完成\n小地图就绪\n")
	for _, keep := range []int{len(data), len(data) + 1024} {
		if got := TruncateTail(data, keep); !bytes.Equal(got, data) {
			t.Errorf("keep=%d 时应原样返回，实际 %q", keep, got)
		}
	}
}

// TestTruncateTailStartsAtLineBoundary：超限时只从换行之后开始，
// 即使切点落在中文中间也不能把半截汉字露出来。
func TestTruncateTailStartsAtLineBoundary(t *testing.T) {
	prefix := "旧的一行\n" // 13 字节
	data := []byte(prefix + "第二行：中文内容\n第三行：退出\n")
	// 让 cut = prefix 之后 4 字节 —— 正落在「第二行」的「二」中间。
	keep := len(data) - (len(prefix) + 4)
	got := TruncateTail(data, keep)
	if want := "第三行：退出\n"; string(got) != want {
		t.Fatalf("应从切点之后第一个换行开始，want %q，got %q", want, got)
	}
	if !utf8.Valid(got) {
		t.Fatalf("截断结果必须是合法 UTF-8，实际 %q", got)
	}

	// 切点正好落在换行上：换行后的整行保留。
	if got := TruncateTail([]byte("aaa\nbbb\n"), 5); string(got) != "bbb\n" {
		t.Errorf("切点在换行上时应保留后一行，实际 %q", got)
	}
	// keep=0：返回空，不 panic。
	if got := TruncateTail([]byte("abc\ndef\n"), 0); len(got) != 0 {
		t.Errorf("keep=0 应返回空切片，实际 %q", got)
	}
}

// TestTruncateTailNoNewlineStaysOnRuneBoundary：整份日志一行都没有换行时，
// TruncateTail 走 data[cut:] 的裸字节切法，必须自己退到最近的 rune 边界。
// cut 落在汉字中间就切出半个字符，而这段正是「崩溃前最后几行」—— 乱码出现在最该看的位置。
func TestTruncateTailNoNewlineStaysOnRuneBoundary(t *testing.T) {
	data := []byte("中文中文中文中文") // 每字 3 字节，共 24 字节
	keep := 7                  // cut = 17，落在第 6 个字的第 2 字节
	got := TruncateTail(data, keep)
	if !utf8.Valid(got) {
		t.Fatalf("无换行时也不能切出半个汉字，实际 %q", got)
	}
	if !bytes.HasSuffix(data, got) {
		t.Fatalf("截断结果必须是原文后缀，实际 %q", got)
	}
	if len(got) > keep {
		t.Fatalf("截断后不该比 keep 还长：keep=%d got=%d", keep, len(got))
	}
	// 每个 keep 都过一遍：只要有任何一个切出非法 UTF-8，说明对齐写错了。
	for keep := 1; keep <= len(data); keep++ {
		if g := TruncateTail(data, keep); !utf8.Valid(g) {
			t.Fatalf("keep=%d 切出了非法 UTF-8：%q", keep, g)
		}
	}
}

// TestRedactTokens 是打码规则的纯函数用例。
func TestRedactTokens(t *testing.T) {
	token := strings.Repeat("a1b2c3d4", 6) // 48 位 hex，和 phoneConfig 生成的令牌同形
	in := "phone http://192.168.1.5:8769/" + token + "/"
	out := RedactTokens(in)
	if strings.Contains(out, token) {
		t.Fatalf("打码后仍是明文令牌：%s", out)
	}
	if !strings.Contains(out, token[:4]+"***") {
		t.Fatalf("打码结果应保留前 4 位 + ***：%s", out)
	}
	// 短十六进制不是令牌（任务 id 24 位），不许被误伤。
	id := "5bc4776586f774512d07cf05"
	if got := RedactTokens("task " + id); !strings.Contains(got, id) {
		t.Fatalf("24 位任务 id 不该被打码：%s", got)
	}
	// 纯函数：原串不受影响（调用方拿到的还是完整 URL）。
	if in != "phone http://192.168.1.5:8769/"+token+"/" {
		t.Fatal("RedactTokens 改动了入参字符串")
	}
}

// TestLogEventWritesAndRedacts：日志真的落到 provider 给的目录，且每一行都过打码。
func TestLogEventWritesAndRedacts(t *testing.T) {
	dir := withAppDir(t)
	token := strings.Repeat("deadbeef", 6) // 48 位
	LogEvent("phone panel %s", "http://192.168.1.5:8769/"+token+"/phone/")

	raw, err := os.ReadFile(filepath.Join(dir, "app.log"))
	if err != nil {
		t.Fatalf("app.log 没写出来：%v", err)
	}
	text := string(raw)
	if strings.Contains(text, token) {
		t.Fatalf("app.log 里出现明文令牌：%s", text)
	}
	if !strings.Contains(text, token[:4]+"***") {
		t.Fatalf("app.log 里没有打码后的前 4 位：%s", text)
	}
}

// TestLogThrottleRules 锁节流判据：指纹变化立即放行、同指纹按时间窗压着、时钟回拨不吞日志。
func TestLogThrottleRules(t *testing.T) {
	var th LogThrottle
	at := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	const five = 5 * time.Minute

	if !th.Allow("k", "same", at, five) {
		t.Fatalf("首次必须放行")
	}
	if th.Allow("k", "same", at.Add(time.Minute), five) {
		t.Fatalf("指纹没变且不到 5 分钟，必须压掉")
	}
	if !th.Allow("k", "other", at.Add(2*time.Minute), five) {
		t.Fatalf("指纹变化必须立即放行")
	}
	if th.Allow("k", "other", at.Add(6*time.Minute), five) {
		t.Fatalf("指纹没变、只过了 4 分钟，应继续压着")
	}
	if !th.Allow("k", "other", at.Add(7*time.Minute+time.Second), five) {
		t.Fatalf("指纹没变但满 5 分钟，应放行")
	}
	if !th.Allow("k", "other", at.Add(3*time.Minute), five) {
		t.Fatalf("时钟回拨后不能把日志永久吞掉")
	}
}

// TestHeartbeatLogThrottledAndImmediateOnChange：app.log 里只留 2 行心跳。
func TestHeartbeatLogThrottledAndImmediateOnChange(t *testing.T) {
	withAppDir(t)
	ResetLogThrottle()

	if !LogEventWhenChanged("alive", "mini=off hotkeys=true", HeartbeatQuietEvery, "alive %s", "mini=off hotkeys=true") {
		t.Fatalf("首次心跳必须写")
	}
	if LogEventWhenChanged("alive", "mini=off hotkeys=true", HeartbeatQuietEvery, "alive %s", "mini=off hotkeys=true") {
		t.Fatalf("状态没变且不到 5 分钟，不该写")
	}
	if !LogEventWhenChanged("alive", "mini=on hotkeys=true", HeartbeatQuietEvery, "alive %s", "mini=on hotkeys=true") {
		t.Fatalf("小地图开起来属于状态变化，必须立即写")
	}

	raw, err := os.ReadFile(AppLogPath())
	if err != nil {
		t.Fatalf("读 app.log 失败: %v", err)
	}
	if lines := strings.Count(string(raw), "\n"); lines != 2 {
		t.Fatalf("app.log 应只有 2 行心跳，实际 %d 行:\n%s", lines, raw)
	}
}

// TestHeartbeatStatusProvider：注入的采集器就是 StartHeartbeat 用的那一份。
func TestHeartbeatStatusProvider(t *testing.T) {
	t.Cleanup(func() { SetHeartbeatStatusProvider(nil) })
	SetHeartbeatStatusProvider(func() string { return "mini=on hotkeys=false shotPurge=3" })
	if got := currentHeartbeatStatus(); got != "mini=on hotkeys=false shotPurge=3" {
		t.Fatalf("采集器没生效：%q", got)
	}
	SetHeartbeatStatusProvider(nil)
	if got := currentHeartbeatStatus(); got != "no-probe" {
		t.Fatalf("清空后应回落 no-probe，实际 %q", got)
	}
}
