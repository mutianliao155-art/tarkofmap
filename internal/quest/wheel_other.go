//go:build !windows

package quest

// wheel_other.go —— 非 Windows 平台上的滚轮空实现。
//
// 全扫本来只在 Windows 上有意义（游戏与 Win32 都只在那一边），这里给出同签名的
// 空实现，让「只在 Windows 上编译」不成为包级的硬约束（go vet ./... 在别的平台也能过）。
func scrollWheel(notches int) {}
