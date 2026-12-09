//go:build windows

package main

// 全局快捷键：不注册系统热键（RegisterHotKey 要挂在有消息循环的窗口线程上），
// 沿用 gamma.go 那套 40ms 轮询 GetAsyncKeyState 的做法 —— 只在「刚按下的那一拍」触发，
// 对 CPU 没有可见影响，也不用改造现有窗口消息处理。
//
// 以前只有写死的 Ctrl+Alt+0~7 管伽马，用户既看不到完整列表、也不能改。
// 这里把「动作 × 组合键」做成一张表：默认值写在本文件，用户改过的存 hotkeys.json，
// 页面上「全局快捷键」那一节直接读这张表渲染，改完立刻生效（不用重启）。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// hotkeyCombo 是一个组合键。Key 用可读名字（"0".."9" / "A".."Z" / "F1".."F12"），
// 存进 JSON 也是这个名字 —— 存虚拟键码的话，用户手改文件时得先查表，没法用。
type hotkeyCombo struct {
	Ctrl  bool   `json:"ctrl"`
	Alt   bool   `json:"alt"`
	Shift bool   `json:"shift"`
	Key   string `json:"key"`
}

func (c hotkeyCombo) empty() bool { return c.Key == "" }

// label 是给界面看的一行字，顺序固定 Ctrl+Alt+Shift+键。
func (c hotkeyCombo) label() string {
	if c.empty() {
		return "未设置"
	}
	parts := make([]string, 0, 4)
	if c.Ctrl {
		parts = append(parts, "Ctrl")
	}
	if c.Alt {
		parts = append(parts, "Alt")
	}
	if c.Shift {
		parts = append(parts, "Shift")
	}
	parts = append(parts, c.Key)
	return strings.Join(parts, "+")
}

// keyCode 把可读键名换成虚拟键码。只收字母、数字、F1~F12，外加几个常用键。
func keyCode(name string) (int, bool) {
	name = strings.ToUpper(strings.TrimSpace(name))
	if name == "" {
		return 0, false
	}
	if len(name) == 1 {
		ch := name[0]
		switch {
		case ch >= '0' && ch <= '9':
			return int(ch), true
		case ch >= 'A' && ch <= 'Z':
			return int(ch), true
		}
		return 0, false
	}
	if strings.HasPrefix(name, "F") {
		n := 0
		if _, err := fmt.Sscanf(name[1:], "%d", &n); err == nil && n >= 1 && n <= 12 && strings.HasPrefix(name, fmt.Sprintf("F%d", n)) {
			return 0x70 + n - 1, true
		}
	}
	switch name {
	case "SPACE":
		return 0x20, true
	case "TAB":
		return 0x09, true
	case "HOME":
		return 0x24, true
	case "END":
		return 0x23, true
	case "INSERT", "INS":
		return 0x2D, true
	case "DELETE", "DEL":
		return 0x2E, true
	}
	return 0, false
}

// hotkeyAction 是一条可绑定的动作。run 为 nil 表示这条动作由页面自己处理（只在这里登记组合键）。
type hotkeyAction struct {
	ID      string
	Name    string
	Default hotkeyCombo
	run     func()
}

// hotkeyBase 是小地图进程要连的主进程地址，main 启动时填。
var hotkeyBase string

// hotkeyActions 返回全部动作（含伽马预设那 7 条 + 还原）。
// 顺序就是页面上的顺序：先常用动作，再伽马。
func hotkeyActions() []hotkeyAction {
	acts := []hotkeyAction{
		// 默认不用 Ctrl+Alt+M：那个组合键在小地图窗口进程里是「切换点击穿透」，
		// 主进程再用同一个键会把窗口直接关掉 —— 用户想穿透结果窗口没了。
		{ID: "mini-toggle", Name: "开关小地图窗口", Default: hotkeyCombo{Ctrl: true, Alt: true, Key: "N"},
			run: func() {
				if hotkeyBase == "" {
					return
				}
				if _, err := toggleMiniWindow(hotkeyBase); err != nil {
					logEvent("hotkey mini-toggle err=%v", err)
				}
			}},
		{ID: "topmost", Name: "主窗口置顶开关（只窗口模式）", Default: hotkeyCombo{Ctrl: true, Alt: true, Key: "T"},
			run: func() {
				on := !mainTopmostState()
				if _, err := mainTopmost(on); err != nil {
					logEvent("hotkey topmost err=%v", err)
				}
			}},
		{ID: "autoshot", Name: "按一次截图键（同「测试截图」）", Default: hotkeyCombo{Ctrl: true, Alt: true, Key: "S"},
			run: func() {
				if ok, reason := tryAutoShot(); !ok {
					logEvent("hotkey autoshot skipped: %s", reason)
				}
			}},
		{ID: "gamma-reset", Name: "还原显示器提亮", Default: hotkeyCombo{Ctrl: true, Alt: true, Key: "0"},
			run: func() { gammaReset() }},
	}
	for i, preset := range gammaPresets {
		if preset.ID == "default" {
			continue
		}
		p := preset
		acts = append(acts, hotkeyAction{
			ID:      "gamma-" + p.ID,
			Name:    "提亮预设：" + p.Name,
			Default: hotkeyCombo{Ctrl: true, Alt: true, Key: fmt.Sprint(i)},
			run:     func() { gammaApplyPreset(p.ID) },
		})
	}
	return acts
}

// ===== 持久化 =====

type hotkeyFile struct {
	Bindings map[string]hotkeyCombo `json:"bindings"`
}

var (
	hotkeyMu    sync.Mutex
	hotkeyState = map[string]hotkeyCombo{}
)

func hotkeyPath() string {
	if exeFolder == "" {
		return "hotkeys.json"
	}
	return filepath.Join(exeFolder, "hotkeys.json")
}

func defaultHotkeys() map[string]hotkeyCombo {
	out := make(map[string]hotkeyCombo)
	for _, a := range hotkeyActions() {
		out[a.ID] = a.Default
	}
	return out
}

// loadHotkeys 读 hotkeys.json：文件里有的覆盖默认，没有的补默认。
// 这样以后新增动作时，老用户的文件不用改也能用上新动作。
func loadHotkeys() {
	state := defaultHotkeys()
	data, err := os.ReadFile(hotkeyPath())
	if err == nil && json.Valid(data) {
		var f hotkeyFile
		if json.Unmarshal(data, &f) == nil {
			for id, combo := range f.Bindings {
				if _, ok := state[id]; !ok {
					continue
				}
				if combo.empty() {
					// 显式存了空键 = 用户把这条关掉了，别用默认值盖回来。
					state[id] = hotkeyCombo{}
					continue
				}
				if _, ok := keyCode(combo.Key); ok {
					state[id] = combo
				}
			}
		}
	}
	hotkeyMu.Lock()
	hotkeyState = state
	hotkeyMu.Unlock()
}

func saveHotkeys() {
	hotkeyMu.Lock()
	bindings := make(map[string]hotkeyCombo, len(hotkeyState))
	for k, v := range hotkeyState {
		bindings[k] = v
	}
	hotkeyMu.Unlock()
	if exeFolder == "" {
		return
	}
	data, err := json.MarshalIndent(hotkeyFile{Bindings: bindings}, "", "  ")
	if err != nil {
		return
	}
	// 原子写：改键一次写一次，半截 JSON 会被 loadHotkeys 当成"没有文件"，
	// 用户的自定义键位静默回到默认。
	_ = writeFileAtomic(hotkeyPath(), data)
}

func hotkeySnapshot() []map[string]any {
	hotkeyMu.Lock()
	current := make(map[string]hotkeyCombo, len(hotkeyState))
	for k, v := range hotkeyState {
		current[k] = v
	}
	hotkeyMu.Unlock()
	out := make([]map[string]any, 0, len(current))
	for _, a := range hotkeyActions() {
		combo := current[a.ID]
		out = append(out, map[string]any{
			"id": a.ID, "name": a.Name,
			"ctrl": combo.Ctrl, "alt": combo.Alt, "shift": combo.Shift, "key": combo.Key,
			"label":   combo.label(),
			"default": a.Default.label(),
			"changed": combo != a.Default,
		})
	}
	return out
}

// setHotkey 写一条动作的组合键并落盘。空 combo 表示「这条不绑定」。
func setHotkey(id string, combo hotkeyCombo) error {
	known := false
	for _, a := range hotkeyActions() {
		if a.ID == id {
			known = true
			break
		}
	}
	if !known {
		return fmt.Errorf("未知动作：%s", id)
	}
	if !combo.empty() {
		if _, ok := keyCode(combo.Key); !ok {
			return fmt.Errorf("不支持的键：%s（只支持字母、数字、F1~F12）", combo.Key)
		}
	}
	hotkeyMu.Lock()
	hotkeyState[id] = combo
	hotkeyMu.Unlock()
	saveHotkeys()
	return nil
}

func resetHotkeys() {
	hotkeyMu.Lock()
	hotkeyState = defaultHotkeys()
	hotkeyMu.Unlock()
	saveHotkeys()
}

// hotkeyConflicts 找出重复绑定：同一个组合键挂到两个动作上时，只有先命中的那个会跑，
// 界面上必须提示出来，否则用户会以为「改了没用」。
func hotkeyConflicts() []string {
	seen := map[string][]string{}
	for _, a := range hotkeyActions() {
		hotkeyMu.Lock()
		combo := hotkeyState[a.ID]
		hotkeyMu.Unlock()
		if combo.empty() {
			continue
		}
		seen[combo.label()] = append(seen[combo.label()], a.Name)
	}
	var out []string
	for label, names := range seen {
		if len(names) > 1 {
			sort.Strings(names)
			out = append(out, label+" → "+strings.Join(names, "、"))
		}
	}
	sort.Strings(out)
	return out
}

// ===== 轮询 =====

// startHotkeys 起轮询。总开关还是 gamma-state 里的 hotkeys 那个字段，
// 页面上从「热键 Ctrl+Alt+0~7」改叫「全局快捷键总开关」。
func startHotkeys() {
	loadHotkeys()
	go func() {
		prev := map[string]bool{}
		for {
			time.Sleep(40 * time.Millisecond)
			gammaState.Lock()
			enabled := gammaState.hotkeys
			gammaState.Unlock()
			if !enabled {
				prev = map[string]bool{}
				continue
			}
			hotkeyMu.Lock()
			snapshot := make(map[string]hotkeyCombo, len(hotkeyState))
			for k, v := range hotkeyState {
				snapshot[k] = v
			}
			hotkeyMu.Unlock()
			modsOK := make(map[string]bool, 4)
			for label, dip := range map[string]bool{
				"ctrl": keyDown(vkControl), "alt": keyDown(vkMenu), "shift": keyDown(vkShift),
			} {
				modsOK[label] = dip
			}
			for _, a := range hotkeyActions() {
				combo := snapshot[a.ID]
				if combo.empty() || a.run == nil {
					continue
				}
				vk, ok := keyCode(combo.Key)
				if !ok {
					continue
				}
				down := keyDown(vk) && modsOK["ctrl"] == combo.Ctrl && modsOK["alt"] == combo.Alt &&
					modsOK["shift"] == combo.Shift
				if down && !prev[a.ID] {
					runHotkeyAction(a)
				}
				prev[a.ID] = down
			}
		}
	}()
}

// runHotkeyAction 单条动作的 panic 不能把整个轮询协程带走 —— 否则一个动作出错，
// 后面所有快捷键（包括还原提亮）全哑，用户还找不到原因。
func runHotkeyAction(a hotkeyAction) {
	defer func() {
		if r := recover(); r != nil {
			logEvent("hotkey %s panic: %v", a.ID, r)
		}
	}()
	a.run()
}
