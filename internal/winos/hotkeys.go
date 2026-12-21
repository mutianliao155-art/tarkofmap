//go:build windows

package winos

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

	"tarkovmap/internal/automation"
	"tarkovmap/internal/peek"
)

// HotkeyCombo 是一个组合键。Key 用可读名字（"0".."9" / "A".."Z" / "F1".."F12"），
// 存进 JSON 也是这个名字 —— 存虚拟键码的话，用户手改文件时得先查表，没法用。
type HotkeyCombo struct {
	Ctrl  bool   `json:"ctrl"`
	Alt   bool   `json:"alt"`
	Shift bool   `json:"shift"`
	Key   string `json:"key"`
}

func (c HotkeyCombo) empty() bool { return c.Key == "" }

// Label 是给界面看的一行字，顺序固定 Ctrl+Alt+Shift+键。
func (c HotkeyCombo) Label() string {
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

// keyCode 把可读键名换成虚拟键码。支持字母、数字、小键盘、F1~F12，外加几个常用键。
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
	if strings.HasPrefix(name, "NUMPAD") {
		rest := name[len("NUMPAD"):]
		if len(rest) == 1 && rest[0] >= '0' && rest[0] <= '9' {
			return 0x60 + int(rest[0]-'0'), true
		}
		switch rest {
		case "MULTIPLY", "MUL":
			return 0x6A, true
		case "ADD":
			return 0x6B, true
		case "SUBTRACT", "SUB":
			return 0x6D, true
		case "DECIMAL", "DEC":
			return 0x6E, true
		case "DIVIDE", "DIV":
			return 0x6F, true
		case "ENTER":
			return 0x0D, true
		}
		return 0, false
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

// HotkeyAction 是一条可绑定的动作。run 为 nil 表示这条动作由页面自己处理（只在这里登记组合键）。
type HotkeyAction struct {
	ID      string
	Name    string
	Default HotkeyCombo
	Run     func()
}

// hotkeyBase 是小地图进程要连的主进程地址，main 启动时经 SetHotkeyBase 填。
var hotkeyBase string

// SetHotkeyBase 记下主进程的监听地址：mini-toggle 那条动作要拿它去起/停小地图子进程。
// 迁移前是根目录 main.go 直接赋值 `hotkeyBase = url`（同一个包，随便写）；
// 迁包之后状态留在子包里，只能经这个入口写。
func SetHotkeyBase(url string) {
	hotkeyBase = url
}

// hotkeyActions 返回全部动作（含伽马预设那 7 条 + 还原）。
// 顺序就是页面上的顺序：先常用动作，再伽马。
func hotkeyActions() []HotkeyAction {
	acts := []HotkeyAction{
		// 默认不用 Ctrl+Alt+M：那个组合键在小地图窗口进程里是「切换点击穿透」，
		// 主进程再用同一个键会把窗口直接关掉 —— 用户想穿透结果窗口没了。
		{ID: "mini-toggle", Name: "开关小地图窗口", Default: HotkeyCombo{Ctrl: true, Alt: true, Key: "N"},
			Run: func() {
				if hotkeyBase == "" {
					return
				}
				if _, err := ToggleMiniWindow(hotkeyBase); err != nil {
					logEvent("hotkey mini-toggle err=%v", err)
				}
			}},
		{ID: "topmost", Name: "主窗口置顶开关（只窗口模式）", Default: HotkeyCombo{Ctrl: true, Alt: true, Key: "T"},
			Run: func() {
				on := !MainTopmostState()
				if _, err := MainTopmost(on); err != nil {
					logEvent("hotkey topmost err=%v", err)
				}
			}},
		{ID: "autoshot", Name: "按一次截图键（同「测试截图」）", Default: HotkeyCombo{Ctrl: true, Alt: true, Key: "S"},
			Run: func() {
				if ok, reason := automation.TryAutoShot(); !ok {
					logEvent("hotkey autoshot skipped: %s", reason)
				}
			}},
		{ID: "gamma-reset", Name: "还原显示器提亮", Default: HotkeyCombo{Ctrl: true, Alt: true, Key: "0"},
			Run: func() { GammaReset() }},
		// 鼠标取价：收起旧浮层 → 抓光标周围一小块屏幕 → 立刻亮「识别中…」→
		// OCR 认出鼠标指着的那件物品 → 卡片换成结果（失败也换，换成错误提示）。
		// 顺序在 peek.Interactive 里，别在这里拆开重排：浮层与抓屏互相污染（见那里的注释）。
		//
		// 日志照样保留一份出口：浮层 6 秒就没了，用户回头想核「刚才认的是哪件、
		// 三个价是多少、耗了多久、为什么失败」只能查 app.log。
		//
		// 默认 Ctrl+Alt+Z：与伽马那 0~7 和 N/T/S 都不撞，也不占游戏常用的 F 键。
		{ID: "peek", Name: "鼠标取价（光标处的物品价格）", Default: HotkeyCombo{Ctrl: true, Alt: true, Key: "Z"},
			Run: func() {
				res := peek.Interactive()
				if res.Err != "" {
					logEvent("hotkey peek failed: %s", res.Err)
					return
				}
				logEvent("hotkey peek %s flea=%d avg24=%d base=%d text=%q lines=%d %dms",
					res.Item.Name, res.Flea, res.Avg24, res.Base, res.Text, res.Lines, res.Ms)
			}},
	}
	for i, preset := range GammaPresets {
		if preset.ID == "default" {
			continue
		}
		p := preset
		acts = append(acts, HotkeyAction{
			ID:      "gamma-" + p.ID,
			Name:    "提亮预设：" + p.Name,
			Default: HotkeyCombo{Ctrl: true, Alt: true, Key: fmt.Sprint(i)},
			Run:     func() { GammaApplyPreset(p.ID) },
		})
	}
	return acts
}

// ===== 持久化 =====

type hotkeyFile struct {
	Bindings map[string]HotkeyCombo `json:"bindings"`
}

var (
	hotkeyMu    sync.Mutex
	hotkeyState = map[string]HotkeyCombo{}
)

func HotkeyPath() string {
	if appDir() == "" {
		return "hotkeys.json"
	}
	return filepath.Join(appDir(), "hotkeys.json")
}

func defaultHotkeys() map[string]HotkeyCombo {
	out := make(map[string]HotkeyCombo)
	for _, a := range hotkeyActions() {
		out[a.ID] = a.Default
	}
	return out
}

// loadHotkeys 读 hotkeys.json：文件里有的覆盖默认，没有的补默认。
// 这样以后新增动作时，老用户的文件不用改也能用上新动作。
func loadHotkeys() {
	state := defaultHotkeys()
	data, err := os.ReadFile(HotkeyPath())
	if err == nil && json.Valid(data) {
		var f hotkeyFile
		if json.Unmarshal(data, &f) == nil {
			for id, combo := range f.Bindings {
				if _, ok := state[id]; !ok {
					continue
				}
				if combo.empty() {
					// 显式存了空键 = 用户把这条关掉了，别用默认值盖回来。
					state[id] = HotkeyCombo{}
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
	bindings := make(map[string]HotkeyCombo, len(hotkeyState))
	for k, v := range hotkeyState {
		bindings[k] = v
	}
	hotkeyMu.Unlock()
	if appDir() == "" {
		return
	}
	data, err := json.MarshalIndent(hotkeyFile{Bindings: bindings}, "", "  ")
	if err != nil {
		return
	}
	// 原子写：改键一次写一次，半截 JSON 会被 loadHotkeys 当成"没有文件"，
	// 用户的自定义键位静默回到默认。
	_ = writeFileAtomic(HotkeyPath(), data)
}

func HotkeySnapshot() []map[string]any {
	hotkeyMu.Lock()
	current := make(map[string]HotkeyCombo, len(hotkeyState))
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
			"label":   combo.Label(),
			"default": a.Default.Label(),
			"changed": combo != a.Default,
		})
	}
	return out
}

// SetHotkey 写一条动作的组合键并落盘。空 combo 表示「这条不绑定」。
func SetHotkey(id string, combo HotkeyCombo) error {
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
			return fmt.Errorf("不支持的键：%s（支持字母、数字、小键盘、F1~F12、Space/Tab/Home/End/Insert/Delete）", combo.Key)
		}
	}
	hotkeyMu.Lock()
	hotkeyState[id] = combo
	hotkeyMu.Unlock()
	saveHotkeys()
	return nil
}

func ResetHotkeys() {
	hotkeyMu.Lock()
	hotkeyState = defaultHotkeys()
	hotkeyMu.Unlock()
	saveHotkeys()
}

// HotkeyConflicts 找出重复绑定：同一个组合键挂到两个动作上时，只有先命中的那个会跑，
// 界面上必须提示出来，否则用户会以为「改了没用」。
func HotkeyConflicts() []string {
	seen := map[string][]string{}
	for _, a := range hotkeyActions() {
		hotkeyMu.Lock()
		combo := hotkeyState[a.ID]
		hotkeyMu.Unlock()
		if combo.empty() {
			continue
		}
		seen[combo.Label()] = append(seen[combo.Label()], a.Name)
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

// StartHotkeys 起轮询。总开关还是 gamma-state 里的 hotkeys 那个字段，
// 页面上从「热键 Ctrl+Alt+0~7」改叫「全局快捷键总开关」。
func StartHotkeys() {
	loadHotkeys()
	// 后台 worker 串行执行动作；轮询循环只负责判断，不再被截图/HTTP 卡住。
	go hotkeyDispatch.Run(RunHotkeyAction)
	go func() {
		prev := map[string]bool{}
		for {
			time.Sleep(40 * time.Millisecond)
			if !HotkeysEnabled() {
				prev = map[string]bool{}
				continue
			}
			hotkeyMu.Lock()
			snapshot := make(map[string]HotkeyCombo, len(hotkeyState))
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
				if combo.empty() || a.Run == nil {
					continue
				}
				vk, ok := keyCode(combo.Key)
				if !ok {
					continue
				}
				down := keyDown(vk) && modsOK["ctrl"] == combo.Ctrl && modsOK["alt"] == combo.Alt &&
					modsOK["shift"] == combo.Shift
				if down && !prev[a.ID] {
					// 只入队、不在这里跑：动作再慢也不耽误下一次采样。
					hotkeyDispatch.Submit(a)
				}
				prev[a.ID] = down
			}
		}
	}()
}

// ===== 动作派发 =====
//
// 轮询 goroutine 每 40ms 采样一次键位，命中就同步跑动作 —— 而动作里有两个是会阻塞的：
// 截图要等 70ms 让游戏落盘（autoshot.go），mini-toggle 要发 HTTP 起/停子进程（可达秒级）。
// 同步执行期间不再采样，紧随其后的按键直接被吞掉（按了 Ctrl+Alt+N 再按 Ctrl+Alt+S，
// 第二下没反应），长按还会把轮询线程占住。
//
// 现在改成「轮询线程只判断、动作丢后台」：带缓冲队列 + 按动作防重入。
// 同一个动作还在排队/执行时不再入队，长按既不会堆 goroutine，也不会把消息循环堵住。
const hotkeyQueueCap = 4

// HotkeyDispatcher 把动作从轮询线程挪到后台执行，Submit 永不阻塞。
type HotkeyDispatcher struct {
	queue   chan HotkeyAction
	mu      sync.Mutex
	pending map[string]bool
}

func NewHotkeyDispatcher(buf int) *HotkeyDispatcher {
	if buf < 1 {
		buf = 1
	}
	return &HotkeyDispatcher{queue: make(chan HotkeyAction, buf), pending: map[string]bool{}}
}

// Submit 尝试把动作丢进队列，永不阻塞。返回 false 表示这次没排上：
// 该动作已经在排队/执行中（防长按堆积），或者队列被别的动作占满了。
func (d *HotkeyDispatcher) Submit(a HotkeyAction) bool {
	d.mu.Lock()
	if d.pending[a.ID] {
		d.mu.Unlock()
		return false
	}
	d.pending[a.ID] = true
	d.mu.Unlock()
	select {
	case d.queue <- a:
		return true
	default:
		d.release(a.ID)
		return false
	}
}

func (d *HotkeyDispatcher) release(id string) {
	d.mu.Lock()
	delete(d.pending, id)
	d.mu.Unlock()
}

// run 是后台 worker：串行执行（伽马预设的先后顺序必须保持），
// 每个动作结束都释放重入占位。动作自己的 panic 由 RunHotkeyAction 兜住，
// 不会把 worker 带走。
func (d *HotkeyDispatcher) Run(exec func(HotkeyAction)) {
	for a := range d.queue {
		exec(a)
		d.release(a.ID)
	}
}

// hotkeyDispatch 是全局唯一的那条派发队列。
var hotkeyDispatch = NewHotkeyDispatcher(hotkeyQueueCap)

// RunHotkeyAction 单条动作的 panic 不能把整个轮询协程带走 —— 否则一个动作出错，
// 后面所有快捷键（包括还原提亮）全哑，用户还找不到原因。
func RunHotkeyAction(a HotkeyAction) {
	defer func() {
		if r := recover(); r != nil {
			logEvent("hotkey %s panic: %v", a.ID, r)
		}
	}()
	a.Run()
}
