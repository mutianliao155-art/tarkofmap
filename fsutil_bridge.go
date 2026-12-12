package main

// fsutil_bridge.go：根目录到 internal/fsutil 与 internal/security 的薄桥接层。
//
// 为什么要有这一层而不是直接改 20+ 个调用文件：本单只负责把基础设施搬进
// internal/，改调用点属于下一批（业务包拆分）。这里保留原有包内签名的一行转发，
// 根目录所有既有调用（writeFileAtomic / logEvent / desktopOnlyHandler …）都不动，
// 单个 commit 的 diff 才审得动。
//
// 另外两件事的落点也在这里：
//   - SetAppDirProvider：根目录单测（TestLogEventRedactsPhoneToken、
//     withTempExeFolder 等）靠直接改 exeFolder 把日志指到临时目录，
//     所以必须传函数而不是字符串快照，写日志那一刻才去读 exeFolder。
//   - openBookmark：它要 hideWindow（Windows 专有），留在根包；
//     fsutil 只提供与平台无关的 SavedURL / ProbeURL。
import (
	"net"
	"net/http"
	"os/exec"
	"time"

	"tarkovmap/internal/fsutil"
	"tarkovmap/internal/security"
)

func init() {
	fsutil.SetAppDirProvider(func() string { return exeFolder })
}

// ===== 原子落盘 =====

func writeFileAtomic(path string, data []byte) error {
	return fsutil.WriteFileAtomic(path, data)
}

func writeFileAtomicNoSync(path string, data []byte) error {
	return fsutil.WriteFileAtomicNoSync(path, data)
}

// ===== app.log =====

func redactTokens(s string) string {
	return fsutil.RedactTokens(s)
}

func logEvent(format string, a ...any) {
	fsutil.LogEvent(format, a...)
}

func appLogf(format string, a ...any) {
	fsutil.AppLogf(format, a...)
}

// heartbeatQuietEvery 是心跳降噪的时间窗，转发子包的常量。
const heartbeatQuietEvery = fsutil.HeartbeatQuietEvery

// logThrottle / appLogThrottle 是心跳单测（p2_ux_test.go）直接构造并替换的节流器。
//
// 保留它们而不是直接转发 fsutil.LogEventWhenChanged，是因为那条 P2 用例用
// `appLogThrottle = &logThrottle{}` 来「清表」：它的断言依赖「被清的就是真正写日志
// 用的那张表」。所以根包这边仍持有自己的那份表，子包内部那份只服务它自己的
// StartHeartbeat（键名不与根包的 task-sync-* 交集，行为与迁移前一致）。
type logThrottle struct{ fsutil.LogThrottle }

func (t *logThrottle) allow(key, fp string, now time.Time, min time.Duration) bool {
	return t.LogThrottle.Allow(key, fp, now, min)
}

var appLogThrottle = &logThrottle{}

// appLogPath 是 app.log 的落点，转发给子包（回落 os.Executable 的逻辑只在那一处）。
func appLogPath() string {
	return fsutil.AppLogPath()
}

func logEventWhenChanged(key, fp string, min time.Duration, format string, a ...any) bool {
	if !appLogThrottle.allow(key, fp, time.Now(), min) {
		return false
	}
	logEvent(format, a...)
	return true
}

func startHeartbeat() {
	fsutil.StartHeartbeat()
}

// ===== url.txt / 本地监听 =====

// listenLocal 用程序目录挑端口（原来 preferredPort 隐式读 exeFolder）。
func listenLocal() (net.Listener, error) {
	return fsutil.ListenLocal(exeFolder)
}

func writeURLFile(rawURL string) {
	fsutil.WriteURLFile(exeFolder, rawURL)
}

func savedURL() string {
	return fsutil.SavedURL(exeFolder)
}

func probeURL(rawURL string) bool {
	return fsutil.ProbeURL(rawURL)
}

// openBookmark 在已经有一份在跑、但窗口叫不出来时，用浏览器打开上次的地址。
// 留在根包是因为 hideWindow 是 Windows 专有助手，不该被拖进纯标准库子包。
func openBookmark() {
	rawURL := savedURL()
	if rawURL == "" {
		return
	}
	_ = hideWindow(exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", rawURL)).Start()
}

// ===== 来源门禁 / 外链校验 =====

func desktopOnly(env *appEnv, r *http.Request) bool {
	return security.DesktopOnly(env != nil && env.mobile, r)
}

func desktopOnlyHandler(env *appEnv, h http.HandlerFunc) http.HandlerFunc {
	return security.DesktopOnlyHandler(env != nil && env.mobile, h)
}

func desktopWriteOnlyHandler(env *appEnv, h http.HandlerFunc) http.HandlerFunc {
	return security.DesktopWriteOnlyHandler(env != nil && env.mobile, h)
}

func safeExternalURL(raw string) (string, bool) {
	return security.SafeExternalURL(raw)
}
