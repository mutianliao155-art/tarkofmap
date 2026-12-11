package main

import (
	"sync"
	"time"
)

// 跟随模式：先等玩家自己按一次截图键（截图里带坐标 = 在局内），之后程序按间隔接管；
// 连续三张截图都没有坐标（说明已经回到藏身处 / 菜单）就停，等下一次手动截图再接手。
//
// 判定只看文件名：有坐标的截图名里是 "x, y, z_四元数"，菜单里的截图只有一段时间数字。

const (
	followMissLimit   = 3
	followSettleWait  = 4 * time.Second  // 按完键等游戏写盘的时间
	followArmFreshness = 90 * time.Second // 手动截图得是这一分半内的，避免用旧截图开局
)

// shotHasCoords 判断截图文件名里有没有坐标（不依赖地图，纯看命名）。
func shotHasCoords(name string) bool {
	return filename.MatchString(name)
}

// newestShotFile 返回目录里最新的 PNG 与是否找到。
func newestShotFile(dir string) (shotFile, bool) {
	files, err := listShotFiles(dir)
	if err != nil || len(files) == 0 {
		return shotFile{}, false
	}
	return files[len(files)-1], true
}

type followStep int

const (
	followIdle followStep = iota
	followPress
	followDisarm
)

type followMachine struct {
	sync.Mutex
	armed    bool
	misses   int
	note     string
	lastSeen string
	pending  bool
	baseline string
	since    time.Time
	lastPress time.Time
}

func (f *followMachine) reset() {
	f.Lock()
	f.armed, f.misses, f.note = false, 0, ""
	f.pending, f.baseline = false, ""
	f.lastSeen = ""
	f.lastPress = time.Time{}
	f.Unlock()
}

// observe 用当前截图目录里的文件推进状态机，返回该做什么。
// canPress 表示此刻能不能按键（游戏在前台）。
func (f *followMachine) observe(files []shotFile, now time.Time, interval time.Duration, canPress bool) followStep {
	if len(files) == 0 {
		return followIdle
	}
	newest := files[len(files)-1]

	f.Lock()
	defer f.Unlock()

	// 1. 先结算上一次按键的结果。
	if f.pending {
		switch {
		case newest.Name != f.baseline:
			f.pending = false
			if shotHasCoords(newest.Name) {
				f.misses = 0
			} else {
				f.misses++
			}
		case now.Sub(f.since) > followSettleWait:
			// 游戏没写新文件（键没生效或切出去了）：也算一次失败。
			f.pending = false
			f.misses++
		default:
			return followIdle // 还在等写盘
		}
	}

	// 2. 连续三张没有坐标 → 停止接管。
	if f.armed && f.misses >= followMissLimit {
		f.armed = false
		f.note = "连续 " + itoa(followMissLimit) + " 张截图没有坐标，已停止；再手动截一张会继续"
		f.misses = 0
		return followDisarm
	}

	// 3. 没接管时，等一次带坐标的新截图（必须是刚拍的，免得拿旧图开局）。
	if !f.armed {
		fresh := now.Sub(newest.Mod) < followArmFreshness
		if newest.Name != f.lastSeen && fresh && shotHasCoords(newest.Name) {
			f.armed = true
			f.misses = 0
			f.note = ""
			f.lastPress = now // 手动那张已经管用了，隔一个间隔再发
			f.lastSeen = newest.Name
			return followIdle
		}
		f.lastSeen = newest.Name
		return followIdle
	}

	// 4. 接管中：到点且游戏在前台就发一张。
	if !canPress || now.Sub(f.lastPress) < interval {
		return followIdle
	}
	f.pending = true
	f.baseline = newest.Name
	f.since = now
	f.lastPress = now
	return followPress
}

func (f *followMachine) snapshot() (armed bool, misses int, note string) {
	f.Lock()
	defer f.Unlock()
	return f.armed, f.misses, f.note
}

var follow followMachine
