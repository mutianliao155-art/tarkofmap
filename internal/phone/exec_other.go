//go:build !windows

package phone

import "os/exec"

// hideWindow 在非 Windows 上是空转发：没有 SysProcAttr 可设。
func hideWindow(cmd *exec.Cmd) *exec.Cmd {
	return cmd
}
