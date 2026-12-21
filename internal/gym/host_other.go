//go:build !windows

package gym

import "errors"

// RunRound is only implemented on Windows.
func RunRound(args []string, rect RectFunc, grab GrabFunc) error {
	if rect == nil || grab == nil {
		return errors.New("gym: 截图适配函数未注入")
	}
	if _, err := parseGymArgs(args); err != nil {
		return err
	}
	return errors.New("gym: 健身房只读节拍提示仅支持 Windows")
}
