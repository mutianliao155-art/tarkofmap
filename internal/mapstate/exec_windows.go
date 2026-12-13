//go:build windows

package mapstate

import (
	"os/exec"
	"syscall"
)

// runtimeIsWindows 让 LogsFolder 里的注册表分支只在 Windows 上编译进去。
func runtimeIsWindows() bool { return true }

// hideConsole 让从 GUI 子系统拉起的控制台程序（reg.exe 之类）不弹黑框。
//
// 只设 CreationFlags = CREATE_NO_WINDOW (0x08000000)，**不设 HideWindow**：
// STARTF_USESHOWWINDOW + SW_HIDE 会把子进程的「首次显示」强制成隐藏，
// 一旦某个真需要窗口的进程复用这条 helper 就永远显示不出来。
//
// 子包不许反向依赖根目录 winui.go 的 hideWindow，所以这里单独一份平台实现。
func hideConsole(cmd *exec.Cmd) *exec.Cmd {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000}
	return cmd
}
