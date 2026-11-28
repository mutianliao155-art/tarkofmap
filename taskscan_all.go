package main

import (
	"fmt"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// 全扫任务：让程序自己「截图 → 滚轮下翻 → 再截图」，把任务列表一页一页扫完。
// 起因：任务列表一屏只放得下 6-7 条，几十个任务要手动截十几张图，太累。
// 前提：游戏窗口在前台，鼠标停要任务列表上（滚轮事件发给光标下面的窗口）；
// 点按钮后有几秒时间切回游戏，中途窗口跑到后台会先等它回来，等不到才中断。

const (
	mouseeventfWheel = 0x0800
	wheelNotch       = 120
	allScanMaxPages  = 40
)

var procMouseEvent = user32.NewProc("mouse_event")

// scrollWheel 滚动滚轮：正数向上、负数向下，一格 = 120。
func scrollWheel(notches int) {
	if notches == 0 {
		return
	}
	delta := int32(notches * wheelNotch)
	procMouseEvent.Call(mouseeventfWheel, 0, 0, uintptr(uint32(delta)), 0)
}

type allScanState struct {
	mu      sync.Mutex
	running bool
	phase   string
	page    int
	shots   int
	files   []string
	matches map[string]scanMatch
	unknown int
	err     string
}

var allScan = &allScanState{matches: map[string]scanMatch{}}

type allScanReply struct {
	Running bool        `json:"running"`
	Phase   string      `json:"phase"`
	Page    int         `json:"page"`
	Shots   int         `json:"shots"`
	Files   []string    `json:"files"`
	Matches []scanMatch `json:"matches"`
	Unknown int         `json:"unknown"`
	Error   string      `json:"error"`
}

// start 抢占一次全扫；已经在跑就返回 false。
func (s *allScanState) start(phase string) bool {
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
	s.matches = map[string]scanMatch{}
	s.unknown = 0
	s.err = ""
	return true
}

func (s *allScanState) isRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

func (s *allScanState) setPhase(phase string) {
	s.mu.Lock()
	s.phase = phase
	s.mu.Unlock()
}

func (s *allScanState) addShot(name string, page int) {
	s.mu.Lock()
	s.shots++
	s.page = page
	s.files = append(s.files, name)
	s.mu.Unlock()
}

// addMatch 合并一条命中，返回是不是第一次见到这个任务。
func (s *allScanState) addMatch(m scanMatch) bool {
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

func (s *allScanState) addUnknown(n int) {
	s.mu.Lock()
	s.unknown += n
	s.mu.Unlock()
}

func (s *allScanState) finish(errText string) {
	s.mu.Lock()
	s.running = false
	s.err = errText
	if errText == "" {
		s.phase = "扫描完成"
	}
	s.mu.Unlock()
}

func (s *allScanState) snapshot() allScanReply {
	s.mu.Lock()
	defer s.mu.Unlock()
	names := make([]string, 0, len(s.matches))
	for name := range s.matches {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]scanMatch, 0, len(names))
	for _, name := range names {
		out = append(out, s.matches[name])
	}
	files := append([]string(nil), s.files...)
	return allScanReply{
		Running: s.running,
		Phase:   s.phase,
		Page:    s.page,
		Shots:   s.shots,
		Files:   files,
		Matches: out,
		Unknown: s.unknown,
		Error:   s.err,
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
		if foregroundTarkov() {
			return true
		}
		time.Sleep(300 * time.Millisecond)
	}
	return foregroundTarkov()
}

// runAllTaskScan 是全扫的后台循环。
func runAllTaskScan(folder, dir string) {
	names := taskNames(dir)
	seen := map[string]bool{}
	if files, err := listShotFiles(folder); err == nil {
		for _, f := range files {
			seen[f.Name] = true
		}
	}

	// 给玩家时间点完按钮切回游戏。
	time.Sleep(4 * time.Second)
	allScan.setPhase("等游戏窗口到前台")
	if !waitForeground(35 * time.Second) {
		allScan.finish("游戏窗口不在前台：点完按钮要把游戏切到前台再等")
		return
	}

	down, idle := 0, 0
	for page := 1; page <= allScanMaxPages; page++ {
		allScan.setPhase(fmt.Sprintf("第 %d 页：截图", page))
		pressShotKey()
		markAutoShot(time.Now()) // 记成程序自己拍的，清理时按保留策略删，不占满硬盘
		name := waitNewShot(folder, seen, 8*time.Second)
		if name == "" {
			allScan.finish("按了截图键但没等到新截图：游戏里的截图键是不是改了？")
			return
		}
		seen[name] = true
		allScan.addShot(name, page)

		allScan.setPhase(fmt.Sprintf("第 %d 页：识别中", page))
		matches, unknown, _, err := scanShot(filepath.Join(folder, name), names, 25*time.Second)
		if err != nil {
			allScan.finish("第 " + itoa(page) + " 页识别失败：" + err.Error())
			return
		}
		added := 0
		for _, m := range matches {
			if allScan.addMatch(m) {
				added++
			}
		}
		allScan.addUnknown(len(unknown))

		// 连续两页都没有新任务，说明到头了（或卡住了），停。
		if page > 1 && added == 0 {
			idle++
		} else {
			idle = 0
		}
		if idle >= 2 {
			break
		}

		scrollWheel(-2)
		down += 2
		time.Sleep(700 * time.Millisecond)
		allScan.setPhase(fmt.Sprintf("第 %d 页：往下翻", page))
		if !foregroundTarkov() && !waitForeground(30*time.Second) {
			allScan.finish("扫到一半游戏窗口跑到后台了，先停下")
			return
		}
	}

	// 把列表滚回顶部，别把玩家停在中间。
	if down > 0 && foregroundTarkov() {
		scrollWheel(down)
	}
	allScan.finish("")
}
