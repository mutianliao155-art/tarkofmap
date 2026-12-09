package main

import (
	"errors"
	"os"
	"os/exec"
	"strings"
)

// ---------------------------------------------------------------------------
// 在手机上直接打开面板（走无线调试）
// ---------------------------------------------------------------------------

// phonePanelURL 是手机端面板地址，main 里算出局域网地址后写进来。
var phonePanelURL string

// phoneAdb 找 adb：先看这台机器上已有的 platform-tools，再退回 PATH。
func phoneAdb() string {
	for _, p := range []string{
		`D:\dsh\GKD\tools\platform-tools\adb.exe`,
		`C:\platform-tools\adb.exe`,
		`C:\Users\XOS\platform-tools\adb.exe`,
		`D:\platform-tools\adb.exe`,
	} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Size() > 1<<20 {
			return p
		}
	}
	if p, err := exec.LookPath("adb"); err == nil {
		return p
	}
	return ""
}

// phoneDevices 列一下当前连着的设备（无线调试那台会出现在这里）。
func phoneDevices(adb string) []string {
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

// phoneOpenOnDevice 把面板地址推到手机上：亮屏、别自动灭、用浏览器打开。
// 手机锁屏时 am start 也会先排队，解锁后自己就弹出来。
func phoneOpenOnDevice(url string) (string, error) {
	adb := phoneAdb()
	if adb == "" {
		return "", errors.New("没找到 adb：把 platform-tools 放到 C:\\platform-tools 或装进 PATH")
	}
	devices := phoneDevices(adb)
	if len(devices) == 0 {
		return "", errors.New("adb 没看到手机：先在手机上开「无线调试」并允许这台电脑")
	}
	steps := [][]string{
		{"shell", "svc", "power", "stayon", "true"},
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
