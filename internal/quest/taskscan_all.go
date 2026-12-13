package quest

// 全扫任务：让程序自己「截图 → 滚轮下翻 → 再截图」，把任务列表一页一页扫完。
// 起因：任务列表一屏只放得下 6-7 条，几十个任务要手动截十几张图，太累。
// 前提：游戏窗口在前台，鼠标停要任务列表上（滚轮事件发给光标下面的窗口）；
// 点按钮后有几秒时间切回游戏，中途窗口跑到后台会先等它回来，等不到才中断。
//
// 迁移说明（T09b）：本文件原在根目录 taskscan_all.go。滚轮事件不再借根目录 winui.go 的
// user32 包级变量，改为平台文件 wheel_windows.go / wheel_other.go 自己声明
// （子包对根目录零依赖）；截图与前台检测直接调 internal/automation 的导出函数。

import (
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"time"

	"tarkovmap/internal/automation"
	"tarkovmap/internal/mapstate"
)

const (
	wheelNotch      = 120
	allScanMaxPages = 40
)

// AllScanState 是一次全扫的进度状态（防重入 + 给前端轮询的快照）。
type AllScanState struct {
	mu      sync.Mutex
	running bool
	phase   string
	page    int
	shots   int
	files   []string
	matches map[string]ScanMatch
	unknown int
	// unknowns 留下没对上的原始行（最多 unknownKeep 条）。只报个数的话，
	// 「丢了一条真任务」和「一堆筛选标签噪声」在界面上长得一模一样，没法判断。
	unknowns []string
	err      string
}

// unknownKeep 是保留的原始没对上行的上限，防止整屏噪声把响应撑大。
const unknownKeep = 120

// AllScanReply 是 /scan-tasks-all 的响应形状（字段名与迁移前逐字一致）。
type AllScanReply struct {
	Running  bool        `json:"running"`
	Phase    string      `json:"phase"`
	Page     int         `json:"page"`
	Shots    int         `json:"shots"`
	Files    []string    `json:"files"`
	Matches  []ScanMatch `json:"matches"`
	Unknown  int         `json:"unknown"`
	Unknowns []string    `json:"unknowns"`
	Error    string      `json:"error"`
}

// AllScan 是包级单例（原根目录的 allScan）。
var AllScan = &AllScanState{matches: map[string]ScanMatch{}}

// Start 抢占一次全扫；已经在跑就返回 false。
func (s *AllScanState) Start(phase string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return false
	}
	s.running = true
	s.phase = phase
	s.page = 0
	s.shots = 0
	s.files = nil
	s.matches = map[string]ScanMatch{}
	s.unknown = 0
	s.unknowns = nil
	s.err = ""
	return true
}

// IsRunning 报告全扫是否在跑（/scan-tasks 的 409 与 automation 的自动截图闸门都读它）。
func (s *AllScanState) IsRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

func (s *AllScanState) setPhase(phase string) {
	s.mu.Lock()
	s.phase = phase
	s.mu.Unlock()
}

func (s *AllScanState) addShot(name string, page int) {
	s.mu.Lock()
	s.shots++
	s.page = page
	s.files = append(s.files, name)
	s.mu.Unlock()
}

// addMatch 合并一条命中，返回是不是第一次见到这个任务。
func (s *AllScanState) addMatch(m ScanMatch) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.matches[m.Name]; ok {
		// 同一个任务在不同页可能是「进行中」和「已完成」，以已完成的那次为准。
		better := m.Dist < old.Dist ||
			(m.Dist <= old.Dist && old.Status == "" && m.Status != "") ||
			(m.Status == "done" && old.Status != "done" && m.Dist <= old.Dist)
		if better {
			s.matches[m.Name] = m
		}
		return false
	}
	s.matches[m.Name] = m
	return true
}

func (s *AllScanState) addUnknown(n int) {
	s.mu.Lock()
	s.unknown += n
	s.mu.Unlock()
}

// addUnknownRows 记下没对上的原始行（去重、封顶 unknownKeep）。
func (s *AllScanState) addUnknownRows(rows []string) {
	if len(rows) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := make(map[string]bool, len(s.unknowns)+len(rows))
	for _, r := range s.unknowns {
		seen[r] = true
	}
	for _, r := range rows {
		if seen[r] || len(s.unknowns) >= unknownKeep {
			continue
		}
		seen[r] = true
		s.unknowns = append(s.unknowns, r)
	}
}

func (s *AllScanState) finish(errText string) {
	s.mu.Lock()
	s.running = false
	s.err = errText
	if errText == "" {
		s.phase = "扫描完成"
	}
	s.mu.Unlock()
}

// Snapshot 取一份当前进度快照（深拷贝，调用方拿到后不会再被写者改）。
func (s *AllScanState) Snapshot() AllScanReply {
	s.mu.Lock()
	defer s.mu.Unlock()
	names := make([]string, 0, len(s.matches))
	for name := range s.matches {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]ScanMatch, 0, len(names))
	for _, name := range names {
		out = append(out, s.matches[name])
	}
	files := append([]string(nil), s.files...)
	return AllScanReply{
		Running:  s.running,
		Phase:    s.phase,
		Page:     s.page,
		Shots:    s.shots,
		Files:    files,
		Matches:  out,
		Unknown:  s.unknown,
		Unknowns: append([]string(nil), s.unknowns...),
		Error:    s.err,
	}
}

// waitNewShot 等一张新的截图出现（名字不在 seen 里）。
func waitNewShot(folder string, seen map[string]bool, d time.Duration) string {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if shot, ok := newestShotFile(folder); ok && !seen[shot.Name] {
			return shot.Name
		}
		time.Sleep(150 * time.Millisecond)
	}
	return ""
}

// waitForeground 等游戏窗口回到前台。
func waitForeground(d time.Duration) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if automation.ForegroundTarkov() {
			return true
		}
		time.Sleep(300 * time.Millisecond)
	}
	return automation.ForegroundTarkov()
}

// itoa 是包内十进制整数拼接（分层铁律：不能借根目录的 itoa，统一走标准库）。
func itoa(n int) string { return strconv.Itoa(n) }

// newestShotFile 取截图目录里最新的一张 PNG（按「旧 → 新」排序后取最后一个）。
// 原实现走根目录 mapstate_bridge.go 的薄转发（内部就是 automation.ListShotFiles）。
func newestShotFile(dir string) (mapstate.ShotFile, bool) {
	files, err := automation.ListShotFiles(dir)
	if err != nil || len(files) == 0 {
		return mapstate.ShotFile{}, false
	}
	return files[len(files)-1], true
}

// RunAllTaskScan 是全扫的后台循环。
func RunAllTaskScan(folder, dir string) {
	names := TaskNames(dir)
	seen := map[string]bool{}
	if files, err := automation.ListShotFiles(folder); err == nil {
		for _, f := range files {
			seen[f.Name] = true
		}
	}

	// 给玩家时间点完按钮切回游戏。
	time.Sleep(4 * time.Second)
	AllScan.setPhase("等游戏窗口到前台")
	if !waitForeground(35 * time.Second) {
		AllScan.finish("游戏窗口不在前台：点完按钮要把游戏切到前台再等")
		return
	}

	down, idle := 0, 0
	// 一次滚 5 格：任务列表一屏大约 9 行，滚少一点宁可重叠，也不能跨过整行——
	// 跨行就等于把那几行任务整个漏掉，扫完还是少任务。
	step := 5
	prevSet := map[string]bool{}
	noMove := 0
	for page := 1; page <= allScanMaxPages; page++ {
		AllScan.setPhase(fmt.Sprintf("第 %d 页：截图", page))
		automation.PressShotKey()
		automation.MarkAutoShot(time.Now()) // 记成程序自己拍的，清理时按保留策略删，不占满硬盘
		name := waitNewShot(folder, seen, 8*time.Second)
		if name == "" {
			AllScan.finish("按了截图键但没等到新截图：游戏里的截图键是不是改了？")
			return
		}
		// 已经拿到确认的新文件名，精确登记归属：清理时不必再靠时间窗盲猜。
		// 时间戳标记 MarkAutoShot 只作为历史兼容的兜底，不再承担判定职责。
		automation.MarkAutoShotFile(name)
		seen[name] = true
		AllScan.addShot(name, page)

		AllScan.setPhase(fmt.Sprintf("第 %d 页：识别中", page))
		matches, unknown, _, err := ScanShot(filepath.Join(folder, name), names, 25*time.Second)
		if err != nil {
			AllScan.finish("第 " + itoa(page) + " 页识别失败：" + err.Error())
			return
		}
		added := 0
		for _, m := range matches {
			if AllScan.addMatch(m) {
				added++
			}
		}
		AllScan.addUnknown(len(unknown))
		AllScan.addUnknownRows(unknown)

		cur := map[string]bool{}
		for _, m := range matches {
			cur[m.Name] = true
		}
		// 和上一页认出的完全一样：不是「翻到头了」，是滚轮没落到任务列表上。
		// 以前的写法把这种情况当成「没有新任务」，第二页就收工，整张列表只扫了开头。
		// 现在重试一次；还是不动就直接报出来，让人把鼠标挪到任务列表上再点。
		if page > 1 && len(cur) > 0 && sameNameSet(cur, prevSet) {
			noMove++
			if noMove >= 2 {
				AllScan.finish("翻页没反应：把鼠标停到游戏里任务列表那一列上再点「全扫」")
				return
			}
			AllScan.setPhase(fmt.Sprintf("第 %d 页没翻动，重试", page))
			scrollWheel(-step)
			down += step
			time.Sleep(700 * time.Millisecond)
			page-- // 这一页作废，重拍
			continue
		}
		noMove = 0
		prevSet = cur

		// 连续两页都没有新任务，说明到头了（或卡住了），停。
		if page > 1 && added == 0 {
			idle++
		} else {
			idle = 0
		}
		if idle >= 2 {
			break
		}

		scrollWheel(-step)
		down += step
		time.Sleep(700 * time.Millisecond)
		AllScan.setPhase(fmt.Sprintf("第 %d 页：往下翻", page))
		if !automation.ForegroundTarkov() && !waitForeground(30*time.Second) {
			AllScan.finish("扫到一半游戏窗口跑到后台了，先停下")
			return
		}
	}

	// 把列表滚回顶部，别把玩家停在中间。
	if down > 0 && automation.ForegroundTarkov() {
		scrollWheel(down)
	}
	AllScan.finish("")
}

// sameNameSet 两页认出的是不是同一批任务：用来判断滚轮到底把这页翻动了没有。
// 只比名字，不比状态——同一行在两次截图里状态不会变，能当「同一页」的指纹。
func sameNameSet(a, b map[string]bool) bool {
	if len(a) == 0 || len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}
