package mapstate

// 跟随模式：先等玩家自己按一次截图键（截图里带坐标 = 在局内），之后程序按间隔接管；
// 连续三张截图都没有坐标（说明已经回到藏身处 / 菜单）就停，等下一次手动截图再接手。
//
// 判定只看文件名：有坐标的截图名里是 "x, y, z_四元数"，菜单里的截图只有一段时间数字。

import (
	"strconv"
	"sync"
	"time"
)

const (
	followMissLimit    = 3
	followSettleWait   = 4 * time.Second  // 按完键等游戏写盘的时间
	followArmFreshness = 90 * time.Second // 手动截图得是这一分半内的，避免用旧截图开局
)

// ShotFile 是截图目录里的一个 PNG。
//
// Size 只有根目录的截图清理（cleaner.go 的「保留最近 Keep 张」）在用，
// 扫描与跟随判定完全不看它 —— 放在同一个结构里是为了让根目录的
// `type shotFile = mapstate.ShotFile` 别名一句顶掉原来那份本地定义。
type ShotFile struct {
	Name string
	Mod  time.Time
	Size int64
}

type FollowStep int

const (
	FollowIdle FollowStep = iota
	FollowPress
	FollowDisarm
)

type FollowMachine struct {
	sync.Mutex
	armed     bool
	misses    int
	note      string
	lastSeen  string
	pending   bool
	baseline  string
	since     time.Time
	lastPress time.Time
}

// Reset 回到「没接管」的初始状态。
func (f *FollowMachine) Reset() {
	f.Lock()
	f.armed, f.misses, f.note = false, 0, ""
	f.pending, f.baseline = false, ""
	f.lastSeen = ""
	f.lastPress = time.Time{}
	f.Unlock()
}

// Observe 用当前截图目录里的文件推进状态机，返回该做什么。
// canPress 表示此刻能不能按键（游戏在前台）。
func (f *FollowMachine) Observe(files []ShotFile, now time.Time, interval time.Duration, canPress bool) FollowStep {
	if len(files) == 0 {
		return FollowIdle
	}
	newest := files[len(files)-1]

	f.Lock()
	defer f.Unlock()

	// 1. 先结算上一次按键的结果。
	if f.pending {
		switch {
		case newest.Name != f.baseline:
			f.pending = false
			if ShotHasCoords(newest.Name) {
				f.misses = 0
			} else {
				f.misses++
			}
		case now.Sub(f.since) > followSettleWait:
			// 游戏没写新文件（键没生效或切出去了）：也算一次失败。
			f.pending = false
			f.misses++
		default:
			return FollowIdle // 还在等写盘
		}
	}

	// 2. 连续三张没有坐标 → 停止接管。
	if f.armed && f.misses >= followMissLimit {
		f.armed = false
		f.note = "连续 " + strconv.Itoa(followMissLimit) + " 张截图没有坐标，已停止；再手动截一张会继续"
		f.misses = 0
		return FollowDisarm
	}

	// 3. 没接管时，等一次带坐标的新截图（必须是刚拍的，免得拿旧图开局）。
	if !f.armed {
		fresh := now.Sub(newest.Mod) < followArmFreshness
		if newest.Name != f.lastSeen && fresh && ShotHasCoords(newest.Name) {
			f.armed = true
			f.misses = 0
			f.note = ""
			f.lastPress = now // 手动那张已经管用了，隔一个间隔再发
			f.lastSeen = newest.Name
			return FollowIdle
		}
		f.lastSeen = newest.Name
		return FollowIdle
	}

	// 4. 接管中：到点且游戏在前台就发一张。
	if !canPress || now.Sub(f.lastPress) < interval {
		return FollowIdle
	}
	f.pending = true
	f.baseline = newest.Name
	f.since = now
	f.lastPress = now
	return FollowPress
}

// Snapshot 读当前状态给页面轮询。
func (f *FollowMachine) Snapshot() (armed bool, misses int, note string) {
	f.Lock()
	defer f.Unlock()
	return f.armed, f.misses, f.note
}

// DefaultFollow 是包级默认实例：根目录的 follow 变量指向它。
var DefaultFollow FollowMachine
