// Package automation 是「自动截图」与「截图清理 / HIPS 批处理落盘」两条后台任务的收口处
// （L2：只依赖 Go 标准库、tarkovmap/internal/fsutil 与 tarkovmap/internal/mapstate）。
//
// 从根目录 autoshot.go / cleaner.go / cleaner_purge.go 整段迁过来，两处外部依赖改成注入：
//   - SetAppDirProvider：程序目录（autoshot.json / shotclean.json / shotmarks.json /
//     清理截图.bat 都落在那儿）；
//   - SetScanRunningChecker：全扫任务是否在跑（原来直接调根目录 taskscan_all.go 的
//     allScan.isRunning()）。
//
// Win32 过程在包内自行声明（user32 / kernel32 的 Proc），不再借根目录 winui.go 的包级变量：
// 子包对根目录的依赖为零，根目录 automation_bridge.go 只做类型别名与一行转发。
package automation

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"tarkovmap/internal/fsutil"
	"tarkovmap/internal/mapstate"
)

// Windows 输入与前台窗口相关 API。全部走 user32/kernel32，不引入 cgo。
var (
	user32                        = syscall.NewLazyDLL("user32.dll")
	procGetForegroundWindow       = user32.NewProc("GetForegroundWindow")
	procGetWindowThreadProcessID  = user32.NewProc("GetWindowThreadProcessId")
	procKeybdEvent                = user32.NewProc("keybd_event")
	procMapVirtualKeyW            = user32.NewProc("MapVirtualKeyW")
	kernel32                      = syscall.NewLazyDLL("kernel32.dll")
	procOpenProcess               = kernel32.NewProc("OpenProcess")
	procQueryFullProcessImageName = kernel32.NewProc("QueryFullProcessImageNameW")
	procCloseHandle               = kernel32.NewProc("CloseHandle")
)

const (
	vkSnapshot                     = 0x2C // VK_SNAPSHOT = PrintScreen，读不到绑定时兜底
	keyeventfKeyup                 = 0x0002
	keyeventfExtended              = 0x0001
	processQueryLimitedInformation = 0x1000
	tarkovProcessName              = "escapefromtarkov.exe"
)

// 注入的两个外部依赖：程序目录与「全扫任务是否在跑」。
var (
	appDirMu sync.RWMutex
	appDir   func() string

	scanMu      sync.RWMutex
	scanRunning func() bool
)

// SetAppDirProvider 注入「程序所在目录」的取法（根目录传入的是 exeFolder）。
// 未注入时返回空串：各配置文件退回文件名本身（与迁移前 exeFolder == "" 的分支一致）。
func SetAppDirProvider(fn func() string) {
	appDirMu.Lock()
	appDir = fn
	appDirMu.Unlock()
}

func appDirValue() string {
	appDirMu.RLock()
	fn := appDir
	appDirMu.RUnlock()
	if fn == nil {
		return ""
	}
	return fn()
}

// SetScanRunningChecker 注入「全扫任务是否在跑」的判据（根目录桥接注入 allScan.isRunning）。
// 未注入时默认返回 false：宁可多发一张截图，也不要因为少装一个钩子让自动截图整体失效。
func SetScanRunningChecker(fn func() bool) {
	scanMu.Lock()
	scanRunning = fn
	scanMu.Unlock()
}

func scanIsRunning() bool {
	scanMu.RLock()
	fn := scanRunning
	scanMu.RUnlock()
	if fn == nil {
		return false
	}
	return fn()
}

// EFT 的按键名（Unreal 的 FKey 名）→ Windows 虚拟键码。
var shotKeyVKs = map[string]uintptr{
	"PrintScreen": 0x2C, "ScrollLock": 0x91, "Pause": 0x13, "Escape": 0x1B,
	"SpaceBar": 0x20, "Space": 0x20, "Enter": 0x0D, "Tab": 0x09, "BackSpace": 0x08,
	"LeftArrow": 0x25, "UpArrow": 0x26, "RightArrow": 0x27, "DownArrow": 0x28,
	"Insert": 0x2D, "Delete": 0x2E, "Home": 0x24, "End": 0x23, "PageUp": 0x21, "PageDown": 0x22,
	"KeypadDivide": 0x6F, "KeypadMultiply": 0x6A, "KeypadSubtract": 0x6D, "KeypadAdd": 0x6B,
	"KeypadDecimal": 0x6E, "KeypadEnter": 0x0D,
	"LeftShift": 0x10, "RightShift": 0x10, "LeftControl": 0x11, "RightControl": 0x11,
	"LeftAlt": 0x12, "RightAlt": 0x12,
}

// extendedKey 判断这个键是不是扩展键（方向键、导航键需要带扩展标志）。
func extendedKey(vk uintptr) bool {
	switch vk {
	case 0x25, 0x26, 0x27, 0x28, 0x2D, 0x2E, 0x24, 0x23, 0x21, 0x22:
		return true
	}
	return false
}

func keyVKOf(name string) (uintptr, bool) {
	if vk, ok := shotKeyVKs[name]; ok {
		return vk, true
	}
	if len(name) == 2 && name[0] == 'F' && name[1] >= '1' && name[1] <= '9' {
		return 0x70 + uintptr(name[1]-'1'), true
	}
	if name == "F10" {
		return 0x79, true
	}
	if name == "F11" {
		return 0x7A, true
	}
	if name == "F12" {
		return 0x7B, true
	}
	if len(name) == 7 && strings.HasPrefix(name, "Keypad") && name[6] >= '0' && name[6] <= '9' {
		return 0x60 + uintptr(name[6]-'0'), true
	}
	digits := map[string]uintptr{"Zero": 0x30, "One": 0x31, "Two": 0x32, "Three": 0x33, "Four": 0x34,
		"Five": 0x35, "Six": 0x36, "Seven": 0x37, "Eight": 0x38, "Nine": 0x39}
	if vk, ok := digits[name]; ok {
		return vk, true
	}
	if len(name) == 1 && name[0] >= 'A' && name[0] <= 'Z' {
		return uintptr(name[0]), true
	}
	return 0, false
}

// AutoShotConfig 会被写进程序目录的 autoshot.json。
type AutoShotConfig struct {
	Enabled bool `json:"enabled"`
	Seconds int  `json:"seconds"`
	Follow  bool `json:"follow"` // 跟随手动截图：先手动截一张，之后自动接管
}

// autoShotState 是给页面轮询的状态。
type autoShotState struct {
	sync.Mutex
	Enabled  bool   `json:"enabled"`
	Seconds  int    `json:"seconds"`
	Shots    int    `json:"shots"`
	Last     string `json:"last"`
	LastFile string `json:"lastFile"`
	Skipped  string `json:"skipped"`
	Error    string `json:"error"`
	Follow   bool
}

var (
	shotState  autoShotState
	shotFolder string
	shotLogs   string
)

func autoShotPath() string {
	if dir := appDirValue(); dir != "" {
		return filepath.Join(dir, "autoshot.json")
	}
	return "autoshot.json"
}

// LoadAutoShotConfig 读 autoshot.json（旧版本没有 follow 键时升级成「跟随手动截图」并打开）。
func LoadAutoShotConfig() AutoShotConfig {
	cfg := AutoShotConfig{Enabled: true, Seconds: 5, Follow: true}
	if data, err := os.ReadFile(autoShotPath()); err == nil {
		var c AutoShotConfig
		if json.Unmarshal(data, &c) == nil {
			cfg = c
			// 旧版本没有 follow 键：这次升级成「跟随手动截图」，并默认打开。
			var raw map[string]json.RawMessage
			if json.Unmarshal(data, &raw) == nil {
				if _, ok := raw["follow"]; !ok {
					cfg.Follow, cfg.Enabled = true, true
				}
			}
		}
	}
	if cfg.Seconds < 2 {
		cfg.Seconds = 2
	}
	if cfg.Seconds > 120 {
		cfg.Seconds = 120
	}
	return cfg
}

// SaveAutoShotConfig 原子写 autoshot.json。
func SaveAutoShotConfig(cfg AutoShotConfig) error {
	data, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(autoShotPath(), data)
}

// foregroundTTL 是「游戏在前台吗」的缓存寿命。
//
// 这个判断要 OpenProcess + QueryFullProcessImageNameW，一次两三个系统调用；
// 而 autoshot 循环（500ms/2s 一拍）和 GET /autoshot（页面 3 秒一轮，还跟着小地图）
// 都在反复问同一个问题。300ms 内复用同一个答案：两个调用方必然吃到对方刚测的那一份，
// 而 300ms 内切出游戏再被判定为「还在前台」，最坏只是多发一张截图，不影响任何判定语义。
const foregroundTTL = 300 * time.Millisecond

var foregroundCache struct {
	sync.Mutex
	at    time.Time
	value bool
	valid bool
}

// ForegroundTarkov reports whether the focused window belongs to the game.
// 结果带 300ms 缓存（见 foregroundTTL），系统调用只在缓存过期时才做。
func ForegroundTarkov() bool {
	now := time.Now()
	foregroundCache.Lock()
	if foregroundCache.valid && now.Sub(foregroundCache.at) < foregroundTTL {
		value := foregroundCache.value
		foregroundCache.Unlock()
		return value
	}
	foregroundCache.Unlock()

	value := queryForegroundTarkov()

	foregroundCache.Lock()
	foregroundCache.at, foregroundCache.value, foregroundCache.valid = now, value, true
	foregroundCache.Unlock()
	return value
}

// queryForegroundTarkov 是真正去问 Windows 的那一份（无缓存）。
func queryForegroundTarkov() bool {
	hwnd, _, _ := procGetForegroundWindow.Call()
	if hwnd == 0 {
		return false
	}
	var pid uint32
	procGetWindowThreadProcessID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 {
		return false
	}
	h, _, _ := procOpenProcess.Call(processQueryLimitedInformation, 0, uintptr(pid))
	if h == 0 {
		return false
	}
	defer procCloseHandle.Call(h)
	buf := make([]uint16, syscall.MAX_PATH)
	size := uint32(len(buf))
	ok, _, _ := procQueryFullProcessImageName.Call(h, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if ok == 0 {
		return false
	}
	name := strings.ToLower(filepath.Base(syscall.UTF16ToString(buf[:size])))
	return name == tarkovProcessName
}

// ShotBinding 是游戏里「截图」这一项实际绑定的键。
type ShotBinding struct {
	Name string
	VK   uintptr
	Scan uintptr
}

var shotKey struct {
	sync.RWMutex
	b ShotBinding
}

func controlIniPath() string {
	base := os.Getenv("APPDATA")
	if base == "" {
		return ""
	}
	return filepath.Join(base, "Battlestate Games", "Escape from Tarkov", "Settings", "Control.ini")
}

type controlFile struct {
	KeyBindings []struct {
		KeyName  string `json:"keyName"`
		Variants []struct {
			KeyCode []string `json:"keyCode"`
		} `json:"variants"`
	} `json:"keyBindings"`
}

// RefreshShotKey 从游戏设置里读出「截图」绑的键。读不到就退回 PrintScreen。
func RefreshShotKey() ShotBinding {
	binding := ShotBinding{Name: "PrintScreen", VK: vkSnapshot}
	path := controlIniPath()
	if path != "" {
		if data, err := os.ReadFile(path); err == nil {
			var cfg controlFile
			if json.Unmarshal(data, &cfg) == nil {
				for _, b := range cfg.KeyBindings {
					if b.KeyName != "MakeScreenshot" {
						continue
					}
					for _, v := range b.Variants {
						for _, name := range v.KeyCode {
							if name == "" {
								continue
							}
							if vk, ok := keyVKOf(name); ok {
								binding = ShotBinding{Name: name, VK: vk}
								goto found
							}
						}
					}
				}
			}
		}
	}
found:
	scan, _, _ := procMapVirtualKeyW.Call(binding.VK, 0) // MAPVK_VK_TO_VSC
	binding.Scan = scan
	shotKey.Lock()
	shotKey.b = binding
	shotKey.Unlock()
	return binding
}

// CurrentShotKey 读当前缓存的截图键绑定，没读过就先读一次（迁移前的 currentShotKey）。
func CurrentShotKey() ShotBinding {
	shotKey.RLock()
	b := shotKey.b
	shotKey.RUnlock()
	if b.Name == "" {
		return RefreshShotKey()
	}
	return b
}

// PressShotKey 替玩家按一次游戏里绑定的截图键。
func PressShotKey() {
	b := CurrentShotKey()
	flags := uintptr(0)
	if extendedKey(b.VK) {
		flags |= keyeventfExtended
	}
	procKeybdEvent.Call(b.VK, b.Scan, flags, 0)
	time.Sleep(70 * time.Millisecond)
	procKeybdEvent.Call(b.VK, b.Scan, flags|keyeventfKeyup, 0)
}

// autoShotObserve 是按下截图键之后观察新落盘 PNG 的时长。
//
// 必须严格小于最小自动截图间隔（3 秒），否则下一拍的自动截图落盘会撞进上一拍的观察窗末尾，
// 触发 len(added) >= 2 被当成「归属不明」放弃登记；同时全程守满整个观察窗（不提前 break），
// 保证并发手动截图落盘时仍能被 len(added) >= 2 拦截。
// 变量而不是常量：单测要把它压到几百毫秒，否则每条用例都要白等。
var autoShotObserve = 2 * time.Second

// shotPNGNames 只列文件名，不逐个 stat：它在每次按键前后各取一次，
// 目录里可能有几百张图，这条路径不该为每张都拿一遍 FileInfo。
func shotPNGNames(folder string) (map[string]bool, error) {
	if folder == "" {
		return nil, os.ErrNotExist
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil, err
	}
	names := make(map[string]bool, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".png") {
			continue
		}
		names[e.Name()] = true
	}
	return names, nil
}

// observeNewShotFile 在后台短暂观察截图目录，把「确认是本程序产出的那一张」登记进 shotmarks。
//
// 只认「窗口内恰好出现 1 张新增 PNG」。0 张（游戏没写盘/写慢了）或 ≥2 张
// （玩家恰好也按了截图键、或有别的程序往目录里丢图）都无法确定哪张是我们的，
// 一律不登记 —— 未登记的文件在 RunShotClean 里走 fail-closed 判据，宁可留着占硬盘。
func observeNewShotFile(folder string, before map[string]bool) {
	if folder == "" || before == nil {
		return
	}
	go func() {
		deadline := time.Now().Add(autoShotObserve)
		var added []string
		for {
			if names, err := shotPNGNames(folder); err == nil {
				added = added[:0]
				for name := range names {
					if !before[name] {
						added = append(added, name)
					}
				}
				if len(added) >= 2 {
					return // 归属不明：期间混进了别的 PNG，一个都不登记
				}
			}
			if !time.Now().Before(deadline) {
				break
			}
			time.Sleep(150 * time.Millisecond)
		}
		if len(added) == 1 {
			MarkAutoShotFile(added[0])
		}
	}()
}

// TryAutoShot 发一次截图，返回 (是否发出, 没发的原因)。
func TryAutoShot() (bool, string) {
	if scanIsRunning() {
		return false, "全扫任务进行中，不额外发截图"
	}
	if !ForegroundTarkov() {
		return false, "游戏窗口不在前台"
	}
	if CurrentShotKey().Name == "" {
		return false, "读不到游戏截图键设置"
	}
	// 按键前拍个文件名快照：按完之后只有「快照里没有的名字」才可能是这次产生的。
	before, err := shotPNGNames(shotFolder)
	if err != nil {
		before = nil // 取不到快照就别猜，时间戳照记，清理时 fail-closed 会保住它
	}
	PressShotKey()
	MarkAutoShot(time.Now())
	observeNewShotFile(shotFolder, before)
	shotState.Lock()
	shotState.Shots++
	shotState.Last = time.Now().Format("15:04:05")
	shotState.Error = ""
	shotState.Unlock()
	return true, ""
}

// inRaidNow 用日志缓存判断是否在局内。DetectRaid 只解析新追加的行，轮询很便宜。
func inRaidNow() bool {
	if shotLogs == "" {
		return false
	}
	active, err := mapstate.DetectRaid(shotLogs)
	if err != nil || active.ID == "" {
		return false
	}
	// 日志能明确读到阶段时以阶段为准：回到菜单（PrepareSelectedProfileLocally）就停，
	// 不用再等 70 分钟兜底。读不到阶段（老版本日志）仍旧按时间猜。
	switch active.Phase {
	case mapstate.PhaseRaid:
		return true
	case mapstate.PhaseMenu:
		return false
	}
	// 没有可靠的「退出战局」日志信号，用地图时长兜底：超过 70 分钟就不再自动发，
	// 免得回到藏身处以后每几秒还在截图。
	if !active.Since.IsZero() && time.Since(active.Since) > 70*time.Minute {
		return false
	}
	return true
}

// startAutoShot 起一个后台循环，按 autoshot.json 的间隔发截图。
//
// 空转频率分两档：开着的时候 500ms 一拍（跟随模式要尽快看到玩家的手动截图），
// 关着的时候 2000ms 一拍 —— 关掉自动截图后这一圈什么都不做，再每秒问两次就是在白烧 CPU。
const (
	autoShotIdle    = 500 * time.Millisecond
	autoShotIdleOff = 2000 * time.Millisecond
)

// shotWake 提前叫醒后台循环：关着的时候它是 2 秒一拍，
// 用户点「开启自动截图」不该还要等满这 2 秒才生效。
var shotWake = make(chan struct{}, 1)

// PokeAutoShot 提前叫醒后台循环（页面点「开启自动截图」后立刻认新配置）。
func PokeAutoShot() {
	select {
	case shotWake <- struct{}{}:
	default:
	}
}

// shotWait 等一拍，期间被 PokeAutoShot 叫醒就立刻返回。
func shotWait(d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
	case <-shotWake:
	}
}

// StartAutoShot 启动自动截图后台循环（folder 是截图目录，logs 是游戏日志目录）。
func StartAutoShot(folder, logs string) {
	shotFolder, shotLogs = folder, logs
	RefreshShotKey()
	cfg := LoadAutoShotConfig()
	shotState.Lock()
	shotState.Enabled, shotState.Seconds, shotState.Follow = cfg.Enabled, cfg.Seconds, cfg.Follow
	shotState.Unlock()
	follow := &mapstate.DefaultFollow
	follow.Reset()

	go func() {
		next := time.Now()
		idle := autoShotIdle
		for {
			shotWait(idle)
			shotState.Lock()
			enabled, seconds, followMode := shotState.Enabled, shotState.Seconds, shotState.Follow
			shotState.Unlock()
			if !enabled {
				idle = autoShotIdleOff
				follow.Reset()
				next = time.Now()
				shotState.Lock()
				shotState.Skipped = ""
				shotState.Unlock()
				continue
			}
			idle = autoShotIdle
			interval := time.Duration(seconds) * time.Second

			if followMode {
				// 跟随模式：等玩家自己截一张（带坐标），之后按间隔接管；
				// 连续三张没有坐标（已经回藏身处/菜单）就停。
				//
				// 这里必须走 ListShotFilesFresh（每次真的重新枚举目录）：跟随模式 500ms
				// 一拍，判的就是「有没有刚落盘的新图」。共享索引的「目录 mtime 没变就不读」
				// 这条捷径在某些文件系统上会看不到刚写进来的文件，一旦漏看，玩家的手动
				// 截图就不算数、接管要晚一拍甚至一直不接管。Fresh 只跳过那条捷径，
				// 已知条目的元数据仍然复用，所以它不会退化成逐张 stat。
				files, err := ListShotFilesFresh(shotFolder)
				if err != nil {
					continue
				}
				switch follow.Observe(files, time.Now(), interval, ForegroundTarkov()) {
				case mapstate.FollowPress:
					ok, reason := TryAutoShot()
					shotState.Lock()
					if !ok {
						shotState.Skipped = reason
					} else {
						shotState.Skipped = ""
					}
					shotState.Unlock()
				case mapstate.FollowDisarm:
					_, _, note := follow.Snapshot()
					shotState.Lock()
					shotState.Skipped = note
					shotState.Unlock()
				}
				continue
			}

			// 老模式：在局内、游戏在前台就按间隔发。
			if time.Now().Before(next) {
				continue
			}
			next = time.Now().Add(interval)
			if !inRaidNow() {
				shotState.Lock()
				shotState.Skipped = "不在局内"
				shotState.Unlock()
				continue
			}
			ok, reason := TryAutoShot()
			shotState.Lock()
			if !ok {
				shotState.Skipped = reason
			} else {
				shotState.Skipped = ""
			}
			shotState.Unlock()
		}
	}()
}

// AutoShotView 是 /autoshot 的响应。
type AutoShotView struct {
	Enabled  bool   `json:"enabled"`
	Seconds  int    `json:"seconds"`
	Shots    int    `json:"shots"`
	Last     string `json:"last"`
	LastFile string `json:"lastFile"`
	Skipped  string `json:"skipped"`
	Error    string `json:"error"`
	InRaid   bool   `json:"inRaid"`
	Game     bool   `json:"game"`
	Key      string `json:"key"`
	Follow   bool   `json:"follow"`
	Armed    bool   `json:"armed"`
	Misses   int    `json:"misses"`
	Note     string `json:"note"`
}

// AutoShotSnapshot 汇总状态给页面轮询：是否在局内、游戏是否在前台。
func AutoShotSnapshot() AutoShotView {
	shotState.Lock()
	view := AutoShotView{
		Enabled:  shotState.Enabled,
		Seconds:  shotState.Seconds,
		Shots:    shotState.Shots,
		Last:     shotState.Last,
		LastFile: shotState.LastFile,
		Skipped:  shotState.Skipped,
		Error:    shotState.Error,
		Key:      CurrentShotKey().Name,
		Follow:   shotState.Follow,
	}
	followMode := shotState.Follow
	shotState.Unlock()
	view.InRaid = inRaidNow()
	view.Game = ForegroundTarkov()
	if followMode {
		view.Armed, view.Misses, view.Note = mapstate.DefaultFollow.Snapshot()
	}
	return view
}

// AutoShotTestResult 是 /autoshot/test 的响应。
type AutoShotTestResult struct {
	OK     bool   `json:"ok"`
	Reason string `json:"reason"`
	Shots  int    `json:"shots"`
}

// AutoShotShots 是「已经发了多少张」的计数（/autoshot/test 回包用）。
func AutoShotShots() int {
	shotState.Lock()
	defer shotState.Unlock()
	return shotState.Shots
}

// ApplyAutoShotConfig 把新配置写进内存状态：Reset 跟随状态机、刷新快捷键并叫醒后台循环。
//
// 这是 /autoshot 的 POST 分支原来那一段持锁动作的收口 —— 路由不再直接摸 shotState。
func ApplyAutoShotConfig(cfg AutoShotConfig) {
	shotState.Lock()
	shotState.Enabled, shotState.Seconds, shotState.Follow = cfg.Enabled, cfg.Seconds, cfg.Follow
	shotState.Skipped, shotState.Error = "", ""
	shotState.Unlock()
	mapstate.DefaultFollow.Reset()
	RefreshShotKey()
	// 关掉自动截图时后台循环是 2 秒一拍，这里捅一下让它立刻认新配置。
	PokeAutoShot()
}

// UpdateLatestShot 记录最近一张截图，只用于状态显示。
func UpdateLatestShot(name string) {
	shotState.Lock()
	shotState.LastFile = name
	shotState.Unlock()
}

// ---- 下面的导出只为根目录的迁移期适配（p2_ux_test.go / p2_ux_test.go 里的内部状态断言）----
//
// 这些名字原本是 cleaner.go 的包内函数与匿名全局状态。截图清理的状态机进了子包之后，
// 根目录那份「退出前落盘」「时钟回拨下不丢新图」的回归用例仍然只该有一条实现路径，
// 所以把最小的一组观测/复位入口导出，而不是在根目录复制第二份 shotMarks。

// ShotMarksPath 是 shotmarks.json 的落点（程序目录）。
func ShotMarksPath() string { return shotMarksPath() }

// ResetShotMarksForTest 清掉内存里的标记（含已精确登记的文件名与 dirty 标志）。
func ResetShotMarksForTest() {
	shotMarks.Lock()
	shotMarks.times = nil
	shotMarks.files = nil
	shotMarks.loaded = false
	shotMarks.dirty = false
	shotMarks.lastSave = time.Time{}
	shotMarks.Unlock()
}

// SetShotMarksLoadedForTest 直接把「已经读过磁盘」置位（用例要跳过懒加载时用）。
func SetShotMarksLoadedForTest(loaded bool) {
	shotMarks.Lock()
	shotMarks.loaded = loaded
	shotMarks.Unlock()
}

// IsAutoShot 判断某个文件的修改时间是否落在某次自动按键附近（单点查询用）。
//
// 注意：这只是「落窗」这一层的判据，单独用它判定归属会被相邻按键的重叠窗口骗到
// （3 秒/5 秒间隔时窗口首尾相连，整段时间里任何 PNG 都落窗）。真正决定删不删的是
// shotAutoNames 的碰撞检测。
func IsAutoShot(mod time.Time) bool { return isAutoShot(mod) }

// AppendShotMark 把 sec 放进已按升序排好的标记列表并保持升序（时钟回拨时做一次插入）。
func AppendShotMark(times []int64, sec int64, maxLen int) []int64 {
	return appendShotMark(times, sec, maxLen)
}

// SortShots 把截图按「旧 → 新」排好（主键是文件名里的游戏时间，不是 mtime）。
func SortShots(files []mapstate.ShotFile) { sortShots(files) }

// itoa 在子包里只服务 cleaner.go 的「删了 N 张」文案；根目录那份仍是历史实现。
func itoa(n int) string { return strconv.Itoa(n) }
