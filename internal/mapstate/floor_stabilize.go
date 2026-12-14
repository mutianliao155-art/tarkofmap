package mapstate

// 楼层切换防抖（清单 07）。
//
// 背景：储备站 / 街区各有 6 层，同 x/z 上叠着多层标定样本；工厂则是按 Low/High
// 高度带切层。楼梯与坡道交界处，一两厘米的高度抖动就会让自动判层在相邻两层之间
// 来回跳，点位跟着频繁闪烁。这里在 Map.FloorAt 的纯函数之上加一层**有状态**的
// 稳定器：
//
//   - 边界滞回：无样本图（工厂）按高度容差带 0.45m 保持旧层；有样本图在旧层
//     样本仍有效、且新层归一化得分优势 < 0.15 或离旧层样本垂直高度 < 0.6m 时保持旧层；
//   - 切层防抖：非明显跨层（|ΔY| < 2.2m 且平面位移 < 50m）要连续 2 张不同截图
//     指向同一新层，或该候选持续超过 1.5s 才正式切换；明显跨层及时切换；
//   - 换图 / 换局自动清空历史；手动锁层不经过这里（ResolveManualFloor 永远最后覆盖）。
//
// Map.Floor / Map.FloorAt 保持无状态纯函数，签名与行为一个字节都不动。

import (
	"math"
	"strconv"
	"sync"
	"time"
)

const (
	// 无样本多层图（按高度区间判层）的边界高度容差带（米）。
	floorHysteresisHeightBand = 0.45
	// 有样本图：新层归一化得分优势小于它时，视为边界抖动。
	floorSampleHysteresisAdvantage = 0.15
	// 有样本图：离旧层样本的垂直高度差小于它时，视为边界抖动（米）。
	floorSampleHysteresisY = 0.6
	// 明显跨层的垂直高度差（米）：达到它直接切换，不等防抖确认。
	floorDebounceLargeJumpY = 2.2
	// 明显跨层的平面位移（米）：转图 / 跳伞 / 传送时与上一拍位置不连续，立即切换并清空防抖历史。
	// 正常楼梯移动每拍只有几米；真实样本跨层跳点（储备站 #83、街区 #14）平面位移约 77~99 米。
	floorDebounceLargeJumpXZ = 50.0
	// 切层防抖时间窗：候选新层持续超过它才正式切换。
	floorDebounceWindow = 1500 * time.Millisecond
)

// floorStabState 是挂在 Manager 上的一层楼层防抖状态（由 floorStab.mu 保护）。
type floorStabState struct {
	mu       sync.Mutex
	set      bool
	mapID    string
	raidID   string
	key      string     // 当前稳定楼层的 FloorKey
	proj     Projection // 当前稳定楼层的投影
	prevY    float64    // 上一拍观察到的坐标（判断是否明显跨层）
	prevX    float64
	prevZ    float64
	prevTime time.Time

	pendingKey   string    // 正在等待确认的新层
	pendingShot  string    // 上一次计入确认的截图标识（文件名或时间戳）
	pendingCount int       // 已连续看到多少张不同截图指向 pendingKey
	pendingSince time.Time // pendingKey 首次出现的时间
}

func (s *floorStabState) clearPendingLocked() {
	s.pendingKey = ""
	s.pendingShot = ""
	s.pendingCount = 0
	s.pendingSince = time.Time{}
}

func (s *floorStabState) resetLocked() {
	s.set = false
	s.mapID = ""
	s.raidID = ""
	s.key = ""
	s.proj = Projection{}
	s.prevY, s.prevX, s.prevZ = 0, 0, 0
	s.prevTime = time.Time{}
	s.clearPendingLocked()
}

// ResetFloorStabilizer 清空防抖历史（测试、数据热替换、换日志目录时用）。
func (m *Manager) ResetFloorStabilizer() {
	s := &m.floorStab
	s.mu.Lock()
	s.resetLocked()
	s.mu.Unlock()
}

// ResetFloorStabilizer 是 DefaultManager 的包级快捷方式。
func ResetFloorStabilizer() { DefaultManager.ResetFloorStabilizer() }

// StabilizeFloor 计算自动判层结果，并在楼梯/坡道边界处抑制楼层抖动。
//
// 语义保证：
//   - 第一次观察（或换 mapID / raidID 后）直接采用 Map.FloorAt 的结果；
//   - 候选层与当前稳定层相同 → 清掉待确认状态，直接返回；
//   - 明显跨层（垂直 >= 2.2m 或平面瞬移 >= 50m）→ 立即切换；
//   - 否则先过边界滞回（保持旧层），再过切层防抖（连续 2 张不同截图 / 1.5s）；
//   - 手动锁层不在这里处理：调用方拿到返回值后再用 ResolveManualFloor 覆盖。
func (m *Manager) StabilizeFloor(mapID, raidID string, mp Map, pos Position, now time.Time) Projection {
	if now.IsZero() {
		now = time.Now()
	}
	auto := mp.FloorAt(pos.Y, pos.X, pos.Z)
	// 单层图（没有 Floors 条目）不存在切层抖动，保持零状态、零额外开销。
	if len(mp.Floors) == 0 {
		return auto
	}
	candKey := FloorKey(auto)

	s := &m.floorStab
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.set || s.mapID != mapID || s.raidID != raidID {
		s.set = true
		s.mapID, s.raidID = mapID, raidID
		s.key, s.proj = candKey, auto
		s.prevY, s.prevX, s.prevZ = pos.Y, pos.X, pos.Z
		s.prevTime = now
		s.clearPendingLocked()
		return auto
	}

	// 候选层没变：清掉待确认状态，更新上一拍位置。直接返回本次的新投影（地图数据
	// 热替换后字段可能更新，不能永远返回旧副本）。
	if candKey == s.key {
		s.proj = auto
		s.prevY, s.prevX, s.prevZ = pos.Y, pos.X, pos.Z
		s.prevTime = now
		s.clearPendingLocked()
		return auto
	}

	jumpY := math.Abs(pos.Y - s.prevY)
	jumpXZ := math.Hypot(pos.X-s.prevX, pos.Z-s.prevZ)
	largeJump := jumpY >= floorDebounceLargeJumpY || jumpXZ >= floorDebounceLargeJumpXZ

	heldByHysteresis := false
	if !largeJump {
		if len(mp.FloorSamples) > 0 {
			heldByHysteresis = heldBySampleHysteresis(mp, s.key, auto, pos)
		} else {
			heldByHysteresis = heldByHeightBandHysteresis(mp, s.key, pos.Y)
		}
	}

	switched := false
	if largeJump {
		// 明显跨层（上下整层楼梯、跳落、转图）：及时切换，不等防抖确认。
		s.key, s.proj = candKey, auto
		s.clearPendingLocked()
		switched = true
	} else if !heldByHysteresis {
		shotID := pos.Name
		if shotID == "" {
			// 没有文件名时用时间戳当「截图身份」：每次调用视作一张新截图。
			shotID = strconv.FormatInt(now.UnixNano(), 10)
		}
		if s.pendingKey != candKey {
			s.pendingKey = candKey
			s.pendingShot = shotID
			s.pendingCount = 1
			s.pendingSince = now
		} else if shotID != s.pendingShot {
			// 同一张截图被 /position 反复轮询时不能重复计数。
			s.pendingShot = shotID
			s.pendingCount++
		}
		confirmed := s.pendingCount >= 2 || (!s.pendingSince.IsZero() && now.Sub(s.pendingSince) >= floorDebounceWindow)
		if confirmed {
			s.key, s.proj = candKey, auto
			s.clearPendingLocked()
			switched = true
		}
	} else {
		// 边界滞回期间不累计候选：没真正离开旧层容差带就不该开始防抖计时。
		s.clearPendingLocked()
	}

	s.prevY, s.prevX, s.prevZ = pos.Y, pos.X, pos.Z
	s.prevTime = now
	if switched {
		return auto
	}
	return s.proj
}

// heldByHeightBandHysteresis 是无样本多层图（工厂）的边界容差：
// 只要 Y 仍落在旧楼层 [Low - 0.45, High + 0.45) 的容差带内，保持旧层。
func heldByHeightBandHysteresis(mp Map, prevKey string, y float64) bool {
	floor, ok := mp.FloorByKey(prevKey)
	if !ok {
		return false
	}
	return y >= floor.Low-floorHysteresisHeightBand && y < floor.High+floorHysteresisHeightBand
}

// floorSampleKeyOf 给出楼层条目在 FloorSamples 里对应的 Key：
// 与 FloorByNumber 的匹配规则保持一致 —— 楼层有 Key 就用它，旧数据没 Key 时退回 FloorKey。
func floorSampleKeyOf(f Projection) string {
	if f.Key != "" {
		return f.Key
	}
	// 旧数据没有 Key 时，FloorSamples 里写的楼层号等于 FloorKey(f)（与 FloorByNumber 回退一致）。
	return FloorKey(f)
}

// floorSampleBest 在指定楼层号（样本 Key）里，找当前位置圆柱内归一化得分最低的样本。
// 返回 (score, sampleY, ok)；ok=false 表示该层没有任何样本落在有效半径内。
func floorSampleBest(mp Map, sampleKey string, y, x, z float64) (float64, float64, bool) {
	radius := mp.FloorSampleRadius
	if radius <= 0 {
		radius = floorSampleRadiusDefault
	}
	yRadius := mp.FloorSampleYRadius
	if yRadius <= 0 {
		yRadius = floorSampleYRadiusDefault
	}
	bestScore := math.Inf(1)
	bestY := 0.0
	found := false
	for _, sample := range mp.FloorSamples {
		if sample.Key == "" || sample.Key != sampleKey {
			continue
		}
		planar := math.Hypot(x-sample.X, z-sample.Z)
		if planar > radius {
			continue
		}
		vertical := math.Abs(y - sample.Y)
		if vertical > yRadius {
			continue
		}
		score := planar/radius + floorSampleHeightWeight*vertical/yRadius
		if score < bestScore {
			bestScore, bestY, found = score, sample.Y, true
		}
	}
	return bestScore, bestY, found
}

// heldBySampleHysteresis 是有样本多层图（储备站 / 街区）的边界滞回：
// 旧稳定层仍在有效样本半径内，且（新层样本得分优势 < 0.15 或离旧层样本垂直高度 < 0.6m）
// 时，认为处于楼梯过渡边界，保持旧层。
func heldBySampleHysteresis(mp Map, prevKey string, cand Projection, pos Position) bool {
	prevFloor, ok := mp.FloorByKey(prevKey)
	if !ok {
		return false
	}
	prevScore, prevBestY, ok := floorSampleBest(mp, floorSampleKeyOf(prevFloor), pos.Y, pos.X, pos.Z)
	if !ok {
		return false
	}
	// 垂直高度差小于 0.6 米：就在旧层标定样本脚边（楼梯上下沿），直接视为边界抖动。
	if math.Abs(pos.Y-prevBestY) < floorSampleHysteresisY {
		return true
	}
	// 新层样本归一化得分优势：candScore 越小越占优，prevScore-candScore 是新层优势。
	candScore, _, ok := floorSampleBest(mp, floorSampleKeyOf(cand), pos.Y, pos.X, pos.Z)
	if !ok {
		return false
	}
	return prevScore-candScore < floorSampleHysteresisAdvantage
}
