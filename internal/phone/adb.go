package phone

// adb.go（原 phone_adb.go）：在手机上直接打开面板（走无线调试）。

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

// ---------------------------------------------------------------------------
// 面板地址
// ---------------------------------------------------------------------------

// panelURL 是手机端面板地址，根包 main.go 算出局域网地址后由 mobileAccess 写进来。
//
// 读写都过锁：写点在启动监听之前（happens-before 由 go 语句建立），
// 读点在服务 goroutine 里（/phone/open）。加锁是为了让「单测直接改它」与
// 生产路径共用一个可检查的口子，而不是把顺序正确性押在注释上。
var panelURL struct {
	sync.RWMutex
	value string
}

// PanelURL 返回手机端面板地址（未算出时是空串）。
func PanelURL() string {
	panelURL.RLock()
	defer panelURL.RUnlock()
	return panelURL.value
}

// SetPanelURL 写入手机端面板地址。
func SetPanelURL(u string) {
	panelURL.Lock()
	panelURL.value = u
	panelURL.Unlock()
}

// ---------------------------------------------------------------------------
// adb
// ---------------------------------------------------------------------------

// adbPath 找 adb：环境变量 TARKOV_ADB_PATH 优先，再看通用的 platform-tools 位置，
// 最后退回 PATH（装过 Android Studio / 官方 zip 解压到别处的人多半已经加进 PATH）。
//
// 这里**不许写任何本机个人路径**：以前写死的 D:\dsh\... 与 C:\Users\XOS\... 只在这台机器
// 上存在，别人拿到 exe 一定找不到 adb，报错还指着一个他没有的目录。
func adbPath() string {
	// 环境变量是显式指定：存在且不是目录就认，不做体积门槛（可以是包装脚本）。
	if p := strings.TrimSpace(os.Getenv("TARKOV_ADB_PATH")); p != "" {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	candidates := []string{
		`C:\platform-tools\adb.exe`,
		`D:\platform-tools\adb.exe`,
	}
	// Android SDK 的默认安装位置（Android Studio 装出来的 adb）。
	if local := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); local != "" {
		candidates = append(candidates, filepath.Join(local, "Android", "Sdk", "platform-tools", "adb.exe"))
	}
	for _, p := range candidates {
		// 体积门槛用来跳过 0 字节的占位文件和被杀软拦下的空壳。
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Size() > 1<<20 {
			return p
		}
	}
	if p, err := exec.LookPath("adb"); err == nil {
		return p
	}
	return ""
}

// AdbPath 是 adbPath 的导出名（根包桥接与单测用）。
func AdbPath() string { return adbPath() }

// Devices 列一下当前连着的设备（无线调试那台会出现在这里）。
func Devices(adb string) []string {
	out, err := hideWindow(exec.Command(adb, "devices")).Output()
	if err != nil {
		return nil
	}
	var list []string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "List of devices") {
			continue
		}
		f := strings.Fields(line)
		if len(f) >= 2 && f[1] == "device" {
			list = append(list, f[0])
		}
	}
	return list
}

// OpenOnDevice 把面板地址推到手机上：亮屏、用浏览器打开。
// 手机锁屏时 am start 也会先排队，解锁后自己就弹出来。
//
// **不要再加 `svc power stayon true`**：那是改全局系统设置，会把用户手机的「屏幕常亮」
// 永久打开 —— 拔线、没在充电也一直不灭屏，用户只能自己去设置里找回来。我们要的只是
// 「现在亮一下」，KEYCODE_WAKEUP 就够了。
func OpenOnDevice(url string) (string, error) {
	adb := adbPath()
	if adb == "" {
		return "", errors.New("没找到 adb：把 platform-tools 放到 C:\\platform-tools 或 D:\\platform-tools，装进 PATH，或设环境变量 TARKOV_ADB_PATH 指向 adb.exe")
	}
	devices := Devices(adb)
	if len(devices) == 0 {
		return "", errors.New("adb 没看到手机：先在手机上开「无线调试」并允许这台电脑")
	}
	steps := [][]string{
		{"shell", "input", "keyevent", "KEYCODE_WAKEUP"},
		{"shell", "am", "start", "-a", "android.intent.action.VIEW",
			"-c", "android.intent.category.BROWSABLE", "-d", url},
	}
	var log strings.Builder
	for _, args := range steps {
		cmd := hideWindow(exec.Command(adb, append([]string{"-s", devices[0]}, args...)...))
		out, err := cmd.CombinedOutput()
		log.WriteString(strings.TrimSpace(string(out)))
		log.WriteString("\n")
		if err != nil && strings.Contains(string(out), "Error") {
			return strings.TrimSpace(log.String()), errors.New("推送到手机失败：" + strings.TrimSpace(string(out)))
		}
	}
	return strings.TrimSpace(log.String()), nil
}
