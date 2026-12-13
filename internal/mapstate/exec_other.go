//go:build !windows

package mapstate

import "os/exec"

// runtimeIsWindows 让 LogsFolder 里的注册表分支只在 Windows 上编译进去。
func runtimeIsWindows() bool { return false }

// hideConsole 在非 Windows 上是空转发：没有 SysProcAttr 可设。
func hideConsole(cmd *exec.Cmd) *exec.Cmd {
	return cmd
}
