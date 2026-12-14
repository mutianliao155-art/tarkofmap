package mapstate

// 楼层切换防抖（清单 07）的单元测试。
//
// 覆盖：
//   - 无样本多层图（按 Low/High 高度带判层）的边界容差带 0.45m 内保持旧层；
//   - 有样本图的边界滞回（样本得分优势 < 0.15 或垂直高度差 < 0.6m 保持旧层）；
//   - 明显跨层（垂直 >= 2.2m 或平面瞬移 >= 50m）立即切换；
//   - 非明显跨层需要连续 2 张不同截图或持续 1.5s 才切换；
//   - 换 mapID / raidID 自动清除防抖历史；
//   - 手动锁层由调用方在 StabilizeFloor 之后覆盖（模拟 /position 的调用顺序）。

import (
	"testing"
	"time"
)

func heightBandMap() Map {
	return Map{
		Projection: Projection{Image: "maps/Factory.svg", Width: 100, Height: 100, A: 0.01, D: 0.01},
		Title:      "工厂",
		Floors: []Projection{
			{Image: "maps/Factory.svg", Name: "地下", Group: "Basement", Low: -10000, High: -0.6},
			{Image: "maps/Factory.svg", Name: "地面", Group: "Ground_Floor", Low: -0.6, High: 3.2},
			{Image: "maps/Factory.svg", Name: "二楼", Group: "Second_Floor", Low: 3.2, High: 6.3},
			{Image: "maps/Factory.svg", Name: "三楼", Group: "Third_Floor", Low: 6.3, High: 10000},
		},
	}
}

func sampleMap() Map {
	return Map{
		Projection: Projection{Image: "maps/Reserve.svg", Width: 100, Height: 100, A: 0.01, D: 0.01},
		Title:      "储备站",
		Floors: []Projection{
			{Image: "maps/Reserve.svg", Name: "一层", Key: "1", Low: -10000, High: 22},
			{Image: "maps/Reserve.svg", Name: "二层", Key: "2", Low: 22, High: 25.5},
		},
		FloorSamples: []FloorSample{
			{X: 10, Y: 0, Z: 10, Key: "1"},
			{X: 10, Y: 4, Z: 10, Key: "2"},
		},
		FloorSampleRadius:  8,
		FloorSampleYRadius: 3,
	}
}

// TestStabilizeFloorHeightBandHysteresis：工厂按高度带判层，锁定在「地面」后
// 抬到 3.3（刚过 3.2 边界）仍应保持地面，直到离开 [Low-0.45, High+0.45) 容差带
// 并满足切层防抖才切到二楼。
func TestStabilizeFloorHeightBandHysteresis(t *testing.T) {
	mp := heightBandMap()
	now := time.Date(2026, 12, 14, 19, 0, 0, 0, time.UTC)
	mgr := &Manager{}

	groundKey := FloorKey(mp.Floors[1])
	if got := mgr.StabilizeFloor("factory4_day", "raid1", mp, Position{Y: 2.5, X: 50, Z: 50, Name: "s0.png"}, now); FloorKey(got) != groundKey {
		t.Fatalf("初始层应是地面，实际 %q", FloorKey(got))
	}
	// 3.3 在 3.2 边界外 0.1m，但仍在容差带 [2.75, 3.65) 内 —— 保持地面。
	for i, p := range []Position{
		{Y: 3.3, X: 50, Z: 50, Name: "s1.png"},
		{Y: 3.55, X: 50, Z: 50, Name: "s2.png"},
		{Y: 3.6, X: 50, Z: 50, Name: "s3.png"},
	} {
		got := mgr.StabilizeFloor("factory4_day", "raid1", mp, p, now.Add(time.Duration(i+1)*time.Second))
		if FloorKey(got) != groundKey {
			t.Fatalf("边界容差带内（step %d y=%v）应保持地面，实际 %q", i, p.Y, FloorKey(got))
		}
	}

	// 真正走出容差带（y=4.0，出 [2.75, 3.65) 带），但垂直位移只有 0.4m →
	// 需要防抖确认：第 1 张保持地面。
	if got := mgr.StabilizeFloor("factory4_day", "raid1", mp, Position{Y: 4.0, X: 50, Z: 50, Name: "s4.png"}, now.Add(4*time.Second)); FloorKey(got) != groundKey {
		t.Fatalf("第 1 张候选截图不应立刻切层，实际 %q", FloorKey(got))
	}
	// 同一张截图被重复轮询：不能重复计数。
	if got := mgr.StabilizeFloor("factory4_day", "raid1", mp, Position{Y: 4.0, X: 50, Z: 50, Name: "s4.png"}, now.Add(5*time.Second)); FloorKey(got) != groundKey {
		t.Fatalf("同一张截图重复轮询不应触发确认，实际 %q", FloorKey(got))
	}
	// 第 2 张不同截图：确认切到二楼。
	wantSecond := FloorKey(mp.Floors[2])
	if got := mgr.StabilizeFloor("factory4_day", "raid1", mp, Position{Y: 4.0, X: 50, Z: 50, Name: "s5.png"}, now.Add(6*time.Second)); FloorKey(got) != wantSecond {
		t.Fatalf("连续第 2 张不同截图应切到二楼，实际 %q", FloorKey(got))
	}
}

// TestStabilizeFloorDebounceWindow：两张不同截图一直不来时，候选持续超过 1.5s 也要切层。
func TestStabilizeFloorDebounceWindow(t *testing.T) {
	mp := heightBandMap()
	now := time.Date(2026, 12, 14, 19, 0, 0, 0, time.UTC)
	mgr := &Manager{}
	groundKey := FloorKey(mp.Floors[1])
	if got := mgr.StabilizeFloor("factory4_day", "raid1", mp, Position{Y: 2.5, X: 50, Z: 50, Name: "s0.png"}, now); FloorKey(got) != groundKey {
		t.Fatalf("初始层应是地面，实际 %q", FloorKey(got))
	}
	// 候选出现（第 1 张），过了 1.4s 仍不确认。
	if got := mgr.StabilizeFloor("factory4_day", "raid1", mp, Position{Y: 4.0, X: 50, Z: 50, Name: "s1.png"}, now.Add(time.Second)); FloorKey(got) != groundKey {
		t.Fatalf("候选刚出现不应立刻切层，实际 %q", FloorKey(got))
	}
	if got := mgr.StabilizeFloor("factory4_day", "raid1", mp, Position{Y: 4.0, X: 50, Z: 50, Name: "s1.png"}, now.Add(2400*time.Millisecond)); FloorKey(got) != groundKey {
		t.Fatalf("候选持续 1.4s 不应切层，实际 %q", FloorKey(got))
	}
	want := FloorKey(mp.Floors[2])
	if got := mgr.StabilizeFloor("factory4_day", "raid1", mp, Position{Y: 4.0, X: 50, Z: 50, Name: "s1.png"}, now.Add(2600*time.Millisecond)); FloorKey(got) != want {
		t.Fatalf("候选持续超过 1.5s 应切层，实际 %q", FloorKey(got))
	}
}

// TestStabilizeFloorLargeJumpSwitchesImmediately：明显跨层（垂直 >= 2.2m）及时切换，不等确认。
func TestStabilizeFloorLargeJumpSwitchesImmediately(t *testing.T) {
	mp := heightBandMap()
	now := time.Date(2026, 12, 14, 19, 0, 0, 0, time.UTC)
	mgr := &Manager{}
	groundKey := FloorKey(mp.Floors[1])
	if got := mgr.StabilizeFloor("factory4_day", "raid1", mp, Position{Y: 0.5, X: 50, Z: 50, Name: "s0.png"}, now); FloorKey(got) != groundKey {
		t.Fatalf("初始层应是地面，实际 %q", FloorKey(got))
	}
	// y 4.5：与上一拍 0.5 相差 4.0m >= 2.2m，直接切到二楼。
	want := FloorKey(mp.Floors[2])
	if got := mgr.StabilizeFloor("factory4_day", "raid1", mp, Position{Y: 4.5, X: 50, Z: 50, Name: "s1.png"}, now.Add(300*time.Millisecond)); FloorKey(got) != want {
		t.Fatalf("明显跨层应立即切换，实际 %q", FloorKey(got))
	}
}

// TestStabilizeFloorSampleHysteresis：有样本图（储备站）的边界滞回 + 切层防抖。
func TestStabilizeFloorSampleHysteresis(t *testing.T) {
	mp := sampleMap()
	now := time.Date(2026, 12, 14, 19, 0, 0, 0, time.UTC)
	mgr := &Manager{}
	firstKey := FloorKey(mp.Floors[0])
	secondKey := FloorKey(mp.Floors[1])
	if got := mgr.StabilizeFloor("rezervbase", "raid1", mp, Position{Y: 0, X: 10, Z: 10, Name: "s0.png"}, now); FloorKey(got) != firstKey {
		t.Fatalf("初始层应是一层，实际 %q", FloorKey(got))
	}
	// 前置条件：y=2.1 时 FloorAt 已经转向二层（一层样本得分 3.50、二层 3.17），
	// 但离旧层样本 2.1m > 0.6 且得分优势 0.33 > 0.15 → 不滞回，进入防抖。
	// 高度变化 2.1m < 2.2m，不是明显跨层。
	if want := mp.FloorAt(2.1, 10, 10); FloorKey(want) != secondKey {
		t.Fatalf("前置条件不成立：FloorAt(2.1) 应命中二层，实际 %q", FloorKey(want))
	}
	if got := mgr.StabilizeFloor("rezervbase", "raid1", mp, Position{Y: 2.1, X: 10, Z: 10, Name: "s1.png"}, now.Add(time.Second)); FloorKey(got) != firstKey {
		t.Fatalf("第 1 张候选截图不应立刻切层，实际 %q", FloorKey(got))
	}
	if got := mgr.StabilizeFloor("rezervbase", "raid1", mp, Position{Y: 2.1, X: 10, Z: 10, Name: "s1.png"}, now.Add(1500*time.Millisecond)); FloorKey(got) != firstKey {
		t.Fatalf("同一张截图重复轮询不应确认，实际 %q", FloorKey(got))
	}
	if got := mgr.StabilizeFloor("rezervbase", "raid1", mp, Position{Y: 2.1, X: 10, Z: 10, Name: "s2.png"}, now.Add(2*time.Second)); FloorKey(got) != secondKey {
		t.Fatalf("连续第 2 张不同截图应切到二层，实际 %q", FloorKey(got))
	}

	// 垂直高度差 < 0.6m 的滞回：两层样本只差 0.5m。
	mp2 := sampleMap()
	mp2.FloorSamples = []FloorSample{
		{X: 10, Y: 0, Z: 10, Key: "1"},
		{X: 10, Y: 0.5, Z: 10, Key: "2"},
	}
	mp2.FloorSampleYRadius = 2
	mgr2 := &Manager{}
	if got := mgr2.StabilizeFloor("rezervbase", "raid1", mp2, Position{Y: 0, X: 10, Z: 10, Name: "s0.png"}, now); FloorKey(got) != firstKey {
		t.Fatalf("初始层应是一层，实际 %q", FloorKey(got))
	}
	// y=0.45：FloorAt 命中二层（离二层样本 0.05m），但离旧层样本 0.45 < 0.6 → 滞回保持一层。
	if got := mgr2.StabilizeFloor("rezervbase", "raid1", mp2, Position{Y: 0.45, X: 10, Z: 10, Name: "s1.png"}, now.Add(time.Second)); FloorKey(got) != firstKey {
		t.Fatalf("离旧层样本 0.45m（<0.6）应滞回保持一层，实际 %q", FloorKey(got))
	}
	// y=1.4：离旧层 1.4 > 0.6，但旧层样本仍在 yRadius 内；优势 1.25 > 0.15 → 防抖，2 张切层。
	if got := mgr2.StabilizeFloor("rezervbase", "raid1", mp2, Position{Y: 1.4, X: 10, Z: 10, Name: "s2.png"}, now.Add(2*time.Second)); FloorKey(got) != firstKey {
		t.Fatalf("第 1 张候选不应立刻切层，实际 %q", FloorKey(got))
	}
	if got := mgr2.StabilizeFloor("rezervbase", "raid1", mp2, Position{Y: 1.4, X: 10, Z: 10, Name: "s3.png"}, now.Add(3*time.Second)); FloorKey(got) != secondKey {
		t.Fatalf("连续第 2 张不同截图应切到二层，实际 %q", FloorKey(got))
	}
}

// TestStabilizeFloorResetsOnMapOrRaidChange：换 mapID / raidID 清空防抖历史。
func TestStabilizeFloorResetsOnMapOrRaidChange(t *testing.T) {
	mp := heightBandMap()
	now := time.Date(2026, 12, 14, 19, 0, 0, 0, time.UTC)
	mgr := &Manager{}
	groundKey := FloorKey(mp.Floors[1])
	if got := mgr.StabilizeFloor("factory4_day", "raid1", mp, Position{Y: 0, X: 50, Z: 50, Name: "s0.png"}, now); FloorKey(got) != groundKey {
		t.Fatalf("初始层应是地面，实际 %q", FloorKey(got))
	}
	// 立刻换 raidID 且给一个二楼位置：历史已清空，直接采用当前判层。
	want := FloorKey(mp.Floors[2])
	if got := mgr.StabilizeFloor("factory4_day", "raid2", mp, Position{Y: 4.0, X: 50, Z: 50, Name: "s1.png"}, now.Add(time.Second)); FloorKey(got) != want {
		t.Fatalf("换 raidID 后应直接采用新判层，实际 %q", FloorKey(got))
	}
	// 换 mapID 同理。
	if got := mgr.StabilizeFloor("factory4_night", "raid2", mp, Position{Y: 0, X: 50, Z: 50, Name: "s2.png"}, now.Add(2*time.Second)); FloorKey(got) != groundKey {
		t.Fatalf("换 mapID 后应直接采用新判层，实际 %q", FloorKey(got))
	}
	// ResetFloorStabilizer 后也从头开始。
	mgr.ResetFloorStabilizer()
	if got := mgr.StabilizeFloor("factory4_night", "raid2", mp, Position{Y: 4.0, X: 50, Z: 50, Name: "s3.png"}, now.Add(3*time.Second)); FloorKey(got) != want {
		t.Fatalf("重置后应直接采用新判层，实际 %q", FloorKey(got))
	}
}

// TestManualFloorOverridesStabilizer：手动锁层由调用方在自动判层之后覆盖，
// 模拟 /position 的调用顺序：StabilizeFloor → ResolveManualFloor。
func TestManualFloorOverridesStabilizer(t *testing.T) {
	mp := sampleMap()
	now := time.Date(2026, 12, 14, 19, 0, 0, 0, time.UTC)
	mgr := &Manager{}
	auto := mgr.StabilizeFloor("rezervbase", "raid1", mp, Position{Y: 0, X: 10, Z: 10, Name: "s0.png"}, now)
	if FloorKey(auto) != FloorKey(mp.Floors[0]) {
		t.Fatalf("自动判层应为一层，实际 %q", FloorKey(auto))
	}
	manualKey := FloorKey(mp.Floors[1])
	mgr.SetManualFloor("rezervbase", "raid1", manualKey)
	// 位置仍在 y=0（自动判层一层），手动锁层必须覆盖它。
	proj := auto
	if key := mgr.ResolveManualFloor("rezervbase"); key != "" {
		if floor, ok := mp.FloorByKey(key); ok {
			proj = floor
		}
	}
	if FloorKey(proj) != manualKey {
		t.Fatalf("手动锁层应覆盖自动判层，实际 %q", FloorKey(proj))
	}
	// 再走一轮自动防抖，手动锁层仍然覆盖。
	_ = mgr.StabilizeFloor("rezervbase", "raid1", mp, Position{Y: 1.0, X: 10, Z: 10, Name: "s1.png"}, now.Add(time.Second))
	proj = mgr.StabilizeFloor("rezervbase", "raid1", mp, Position{Y: 1.0, X: 10, Z: 10, Name: "s2.png"}, now.Add(2*time.Second))
	if key := mgr.ResolveManualFloor("rezervbase"); key != "" {
		if floor, ok := mp.FloorByKey(key); ok {
			proj = floor
		}
	}
	if FloorKey(proj) != manualKey {
		t.Fatalf("自动防抖后手动锁层仍应生效，实际 %q", FloorKey(proj))
	}
	// 清空手动楼层后恢复自动。
	mgr.ClearManualFloor()
	if key := mgr.ResolveManualFloor("rezervbase"); key != "" {
		t.Fatalf("清空后不应再有手动楼层，实际 %q", key)
	}
}
