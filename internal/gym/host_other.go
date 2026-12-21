//go:build !windows

package gym

import "errors"

// RunRound 仅在 Windows 上实现（抓屏、前台窗口判定、鼠标输入都是 Win32）。
func RunRound(args []string, rect RectFunc, grab GrabFunc) error {
	if rect == nil || grab == nil {
		return errors.New("gym: 截图适配函数未注入")
	}
	if _, err := ParseArgs(args); err != nil {
		return err
	}
	return errors.New("gym: 健身房自动点击仅支持 Windows")
}
