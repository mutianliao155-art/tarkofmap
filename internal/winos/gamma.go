//go:build windows

package winos

// 显示器伽马：直接改显示器的查找表（gamma ramp），不碰游戏文件、不注入进程。
// 夜图、室内、雾天太黑时把暗部抬起来，退出程序或点「还原」立刻恢复。
//
// 只走 gdi32 的 SetDeviceGammaRamp：
//
//	EnumDisplayDevicesW 枚举接在桌面上的显示器 → CreateDC("DISPLAY", 设备名)
//	→ SetDeviceGammaRamp(HDC, WORD[3][256]) → DeleteDC
//
// 这张表和显卡驱动里的亮度/对比度是同一层，被任务管理器强杀时不会自动还原，
// 所以启动时先按 gamma-state.json 还原一次（RecoverGammaOnStart）。

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"unsafe"
)

const (
	rampEntries = 768 // 3 通道 × 256

	displayDeviceAttached = 0x00000001
	displayDevicePrimary  = 0x00000004

	vkControl = 0x11
	vkMenu    = 0x12
	vkShift   = 0x10
)

var (
	gdi32 = syscall.NewLazyDLL("gdi32.dll")

	procEnumDisplayDevicesW = user32.NewProc("EnumDisplayDevicesW")
	procGetAsyncKeyState    = user32.NewProc("GetAsyncKeyState")
	procCreateDCW           = gdi32.NewProc("CreateDCW")
	procDeleteDC            = gdi32.NewProc("DeleteDC")
	procSetDeviceGammaRamp  = gdi32.NewProc("SetDeviceGammaRamp")
	procGetDeviceGammaRamp  = gdi32.NewProc("GetDeviceGammaRamp")
)

// displayDeviceW 对应 Win32 的 DISPLAY_DEVICEW。字段顺序不能改，cb 必须填结构大小。
type displayDeviceW struct {
	cb           uint32
	deviceName   [32]uint16
	deviceString [128]uint16
	stateFlags   uint32
	deviceID     [128]uint16
	deviceKey    [128]uint16
}

// ===== 参数与预设 =====

type GammaParams struct {
	Gamma       float64 `json:"gamma"`       // 越大暗部越亮，1 是不处理
	Brightness  float64 `json:"brightness"`  // 整体加减亮度
	Contrast    float64 `json:"contrast"`    // 1 是不处理，小于 1 压对比
	Temperature float64 `json:"temperature"` // 负偏冷、正偏暖
}

var defaultGammaParams = GammaParams{Gamma: 1, Brightness: 0, Contrast: 1, Temperature: 0}

type GammaPreset struct {
	ID     string      `json:"id"`
	Name   string      `json:"name"`
	Note   string      `json:"note"`
	Params GammaParams `json:"params"`
}

// GammaPresets 是按实战场景调好的几档，数值取自同类工具的常用区间：
// gamma 0.4~2.6、brightness ±0.3、contrast 0.4~1.6、temperature ±1。
var GammaPresets = []GammaPreset{
	{ID: "default", Name: "原始", Note: "不做处理（等于还原）", Params: defaultGammaParams},
	{ID: "soft", Name: "轻度提亮", Note: "整体抬一点，色调不变", Params: GammaParams{Gamma: 1.15, Brightness: 0.02, Contrast: 1.03}},
	{ID: "forest", Name: "森林 / 林地", Note: "树线阴影里也能看清人", Params: GammaParams{Gamma: 1.35, Brightness: 0.04, Contrast: 1.06, Temperature: 0.05}},
	{ID: "night", Name: "夜战", Note: "最黑的一档，暗处细节最多", Params: GammaParams{Gamma: 1.55, Brightness: 0.06, Contrast: 1.02}},
	{ID: "flat", Name: "去灰", Note: "压低对比，雾天/雪地不发白", Params: GammaParams{Gamma: 1.25, Contrast: 0.94}},
	{ID: "sharp", Name: "冷色清晰", Note: "偏冷，边缘更跳", Params: GammaParams{Gamma: 1.10, Brightness: 0.01, Contrast: 1.10, Temperature: -0.25}},
	{ID: "warm", Name: "暖色护眼", Note: "偏暖，久看不刺眼", Params: GammaParams{Gamma: 1.05, Contrast: 0.98, Temperature: 0.35}},
}

func findGammaPreset(id string) (GammaPreset, bool) {
	for _, preset := range GammaPresets {
		if preset.ID == id {
			return preset, true
		}
	}
	return GammaPreset{}, false
}

// ===== 曲线与寻址 =====

func clampRange(v, low, high float64) float64 {
	if math.IsNaN(v) {
		return low
	}
	if v < low {
		return low
	}
	if v > high {
		return high
	}
	return v
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// buildRamp 把四个参数压成 3×256 的查找表。
// 顺序：先 gamma（pow(v, 1/gamma)，所以 gamma>1 时暗部抬起来），
// 再对比（绕 0.5 缩放），再亮度，最后按色温给三个通道各加一点偏移。
func buildRamp(p GammaParams) [rampEntries]uint16 {
	var ramp [rampEntries]uint16
	gamma := clampRange(p.Gamma, 0.4, 2.6)
	brightness := clampRange(p.Brightness, -0.3, 0.3)
	contrast := clampRange(p.Contrast, 0.4, 1.6)
	temperature := clampRange(p.Temperature, -1, 1)

	for i := 0; i < 256; i++ {
		v := float64(i) / 255
		if gamma != 1 {
			v = math.Pow(v, 1/gamma)
		}
		v = (v-0.5)*contrast + 0.5
		v += brightness
		r := clamp01(v + temperature*0.06)
		g := clamp01(v + temperature*0.015)
		b := clamp01(v - temperature*0.05)
		ramp[i] = uint16(r*65535 + 0.5)
		ramp[256+i] = uint16(g*65535 + 0.5)
		ramp[512+i] = uint16(b*65535 + 0.5)
	}
	return ramp
}

// monitorNames 返回所有接在当前桌面上的显示器设备名（\\.\DISPLAY1 这种）。
func monitorNames() []string {
	names := make([]string, 0, 2)
	for i := uint32(0); i < 16; i++ {
		var dd displayDeviceW
		dd.cb = uint32(unsafe.Sizeof(dd))
		ok, _, _ := procEnumDisplayDevicesW.Call(0, uintptr(i), uintptr(unsafe.Pointer(&dd)), 0)
		if ok == 0 {
			break
		}
		if dd.stateFlags&displayDeviceAttached == 0 {
			continue
		}
		if name := syscall.UTF16ToString(dd.deviceName[:]); name != "" {
			names = append(names, name)
		}
	}
	return names
}

func applyRampToMonitor(name string, ramp *[rampEntries]uint16) error {
	driver, err := syscall.UTF16PtrFromString("DISPLAY")
	if err != nil {
		return err
	}
	device, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	hdc, _, _ := procCreateDCW.Call(uintptr(unsafe.Pointer(driver)), uintptr(unsafe.Pointer(device)), 0, 0)
	if hdc == 0 {
		return fmt.Errorf("CreateDC(%s) 失败", name)
	}
	defer procDeleteDC.Call(hdc)
	if ok, _, callErr := procSetDeviceGammaRamp.Call(hdc, uintptr(unsafe.Pointer(ramp))); ok == 0 {
		// HDR 打开、部分虚拟机、远程桌面会话里系统会拒绝改查找表，这里如实报出来。
		return fmt.Errorf("SetDeviceGammaRamp(%s) 被系统拒绝：%v", name, callErr)
	}
	return nil
}

// ===== 状态 =====

var gammaState struct {
	sync.Mutex
	applied  bool
	preset   string
	params   GammaParams
	monitors int
	err      string
	hotkeys  bool
}

func init() {
	gammaState.preset = "default"
	gammaState.params = defaultGammaParams
	gammaState.hotkeys = true
}

// HotkeysEnabled 读全局快捷键总开关（存在 gamma-state.json 的 hotkeys 字段里）。
//
// 这一个是「状态」，不是「快捷键表」：/hotkeys 的 GET/POST 回包都要它，
// heartbeat 的指纹也要它。以前根目录直接 gammaState.Lock() 读字段，迁包之后
// 状态留在子包里，只能经这两个导出的存取器取 —— 加锁语义原样保留。
func HotkeysEnabled() bool {
	gammaState.Lock()
	enabled := gammaState.hotkeys
	gammaState.Unlock()
	return enabled
}

// SetHotkeysEnabled 改总开关并落盘。页面勾选框与 Ctrl+Alt+0~7 走的是同一个值。
func SetHotkeysEnabled(on bool) {
	gammaState.Lock()
	gammaState.hotkeys = on
	gammaState.Unlock()
	SaveGammaState()
}

type gammaStateFile struct {
	Applied  bool        `json:"applied"`
	Preset   string      `json:"preset"`
	Params   GammaParams `json:"params"`
	Hotkeys  bool        `json:"hotkeys"`
	Monitors int         `json:"monitors"`
}

func gammaStatePath() string {
	if appDir() == "" {
		return "gamma-state.json"
	}
	return filepath.Join(appDir(), "gamma-state.json")
}

func loadGammaStateFile() gammaStateFile {
	st := gammaStateFile{Preset: "default", Params: defaultGammaParams, Hotkeys: true}
	data, err := os.ReadFile(gammaStatePath())
	if err != nil || !json.Valid(data) {
		return st
	}
	_ = json.Unmarshal(data, &st)
	if st.Preset == "" {
		st.Preset = "default"
	}
	return st
}

func SaveGammaState() {
	gammaState.Lock()
	st := gammaStateFile{
		Applied:  gammaState.applied,
		Preset:   gammaState.preset,
		Params:   gammaState.params,
		Hotkeys:  gammaState.hotkeys,
		Monitors: gammaState.monitors,
	}
	gammaState.Unlock()
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil || appDir() == "" {
		return
	}
	// 原子写：这个文件是启动时 RecoverGammaOnStart 的输入，半截 JSON 会被
	// loadGammaStateFile 判为无效、直接当默认值，表现为"上次的伽马没还原"。
	_ = writeFileAtomic(gammaStatePath(), data)
}

// gammaApply 把参数写到每一台显示器，返回成功的显示器数量。
func gammaApply(p GammaParams) (int, error) {
	ramp := buildRamp(p)
	names := monitorNames()
	if len(names) == 0 {
		return 0, fmt.Errorf("没有找到已接入桌面的显示器")
	}
	applied := 0
	var lastErr error
	for _, name := range names {
		if err := applyRampToMonitor(name, &ramp); err != nil {
			lastErr = err
			logEvent("gamma: %v", err)
			continue
		}
		applied++
	}
	if applied == 0 {
		if lastErr == nil {
			lastErr = fmt.Errorf("显示器写入全部失败")
		}
		return 0, lastErr
	}
	return applied, nil
}

// GammaApplyPreset 套用一个预设；返回状态。
func GammaApplyPreset(id string) (bool, string) {
	preset, ok := findGammaPreset(id)
	if !ok {
		return false, "没有这个预设"
	}
	applied, err := gammaApply(preset.Params)
	gammaState.Lock()
	gammaState.preset = preset.ID
	gammaState.params = preset.Params
	gammaState.monitors = applied
	if err != nil {
		gammaState.err = err.Error()
		gammaState.applied = false
	} else {
		gammaState.err = ""
		gammaState.applied = preset.ID != "default"
	}
	message := gammaState.err
	gammaState.Unlock()
	SaveGammaState()
	logEvent("gamma: preset=%s monitors=%d err=%q", preset.ID, applied, message)
	return err == nil, message
}

// GammaApplyParams 用界面上的四个滑块直接调。
func GammaApplyParams(p GammaParams) (bool, string) {
	applied, err := gammaApply(p)
	gammaState.Lock()
	gammaState.preset = "custom"
	gammaState.params = p
	gammaState.monitors = applied
	if err != nil {
		gammaState.err = err.Error()
		gammaState.applied = false
	} else {
		gammaState.err = ""
		gammaState.applied = true
	}
	message := gammaState.err
	gammaState.Unlock()
	SaveGammaState()
	logEvent("gamma: custom %.2f/%.2f/%.2f/%.2f monitors=%d err=%q",
		p.Gamma, p.Brightness, p.Contrast, p.Temperature, applied, message)
	return err == nil, message
}

// GammaReset 还原成显示器原始查找表。
func GammaReset() {
	applied, err := gammaApply(defaultGammaParams)
	gammaState.Lock()
	gammaState.applied = false
	gammaState.preset = "default"
	gammaState.params = defaultGammaParams
	gammaState.monitors = applied
	gammaState.err = ""
	if err != nil {
		gammaState.err = err.Error()
	}
	gammaState.Unlock()
	SaveGammaState()
	logEvent("gamma: reset monitors=%d err=%v", applied, err)
}

func GammaSnapshot() map[string]any {
	gammaState.Lock()
	defer gammaState.Unlock()
	return map[string]any{
		"applied":  gammaState.applied,
		"preset":   gammaState.preset,
		"params":   gammaState.params,
		"monitors": gammaState.monitors,
		"error":    gammaState.err,
		"hotkeys":  gammaState.hotkeys,
		"presets":  GammaPresets,
		"limits": map[string]any{
			"gamma":       []float64{0.4, 2.6},
			"brightness":  []float64{-0.3, 0.3},
			"contrast":    []float64{0.4, 1.4},
			"temperature": []float64{-1, 1},
		},
	}
}

// GammaShutdown 在正常退出路径上还原；没应用过就不碰，免得白写一遍查找表。
func GammaShutdown() {
	gammaState.Lock()
	applied := gammaState.applied
	gammaState.Unlock()
	if applied {
		GammaReset()
	}
}

// RecoverGammaOnStart 处理「上次被强杀／断电」的遗留：查找表还挂着偏色，先还原。
// 正常的退出路径会自己还原，这条只在异常退出后起作用。
func RecoverGammaOnStart() {
	st := loadGammaStateFile()
	gammaState.Lock()
	gammaState.hotkeys = st.Hotkeys
	gammaState.Unlock()
	if !st.Applied {
		return
	}
	applied, err := gammaApply(defaultGammaParams)
	gammaState.Lock()
	gammaState.applied = false
	gammaState.preset = "default"
	gammaState.params = defaultGammaParams
	gammaState.monitors = applied
	gammaState.Unlock()
	SaveGammaState()
	logEvent("gamma: 上次未还原，已恢复默认 monitors=%d err=%v", applied, err)
}

// keyDown 查一个虚拟键当前是否按下。GetAsyncKeyState 返回 SHORT，
// 高位 0x8000 是「按下」，所以按 int16 取符号判断，别直接和 uintptr 比。
func keyDown(vk int) bool {
	r, _, _ := procGetAsyncKeyState.Call(uintptr(vk))
	return int16(r) < 0
}

// StartGammaHotkeys 保留旧入口只为兼容调用点；真正的轮询已经搬到同目录 hotkeys.go 的
// StartHotkeys（同一套 GetAsyncKeyState 轮询，但组合键可配、动作可扩展）。
// 两套同时跑会让同一个键触发两次，所以这里只做一次转调。
func StartGammaHotkeys() {
	StartHotkeys()
}
