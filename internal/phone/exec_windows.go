//go:build windows

package phone

import (
	"os/exec"
	"syscall"
)

// hideWindow 让从 GUI 子系统拉起的控制台程序（adb.exe）不弹黑框。
//
// 只设 CreationFlags = CREATE_NO_WINDOW (0x08000000)，**不设 HideWindow**：
// STARTF_USESHOWWINDOW + SW_HIDE 会把子进程的「首次显示」强制成隐藏，
// 一旦某个真需要窗口的进程复用这条 helper 就永远显示不出来。
//
// 子包不许反向依赖根目录 winui.go 的 hideWindow，所以这里单独一份平台实现
// （与 internal/mapstate/exec_windows.go 的 hideConsole 同一个理由、同一种写法）。
func hideWindow(cmd *exec.Cmd) *exec.Cmd {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000}
	return cmd
}
