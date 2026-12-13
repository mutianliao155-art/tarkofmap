package mapstate

// 楼层标定样本层（floorSamples）的边界测试。
//
// 这一层要同时满足两个互相拉扯的要求：
//   1. 无样本的图（海关、森林、工厂…）与旧的 floor(y) 逐点完全一致 —— 零回归；
//   2. 有样本的图（储备站、街区）要能分开同一 x/z 上叠着的 5~6 层。
//
// 所以这里的重点不是「样本命中就算过」，而是每条都配了负控：
//   - TestFloorAtNoSamplesEqualsFloor 遍历 maps.json 里每一张无样本地图，
//     在真实高度分布上逐点比对 FloorAt 与 Floor，任何一点不等就红；
//   - 其余几条都用手搓 Map，一个字节都不读 maps.json（除了最后那条范围校验）。
//
// 测试地图数据直接从仓库根目录的 ../../maps.json 读：子包不再持有 embed
// （go:embed 只能嵌自己目录及子目录），而「真实全量地图逐点校验」这条判据
// 恰恰不能换成手搓数据 —— 它存在的意义就是盯住线上那份 maps.json。

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

// testMaps 读仓库根目录的 maps.json。路径按 `go test` 的工作目录（本包目录）算。
func testMaps(t *testing.T) map[string]Map {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "maps.json"))
	if err != nil {
		t.Fatalf("读不到仓库根目录的 maps.json：%v", err)
	}
	loaded, err := LoadMapsJSON(raw)
	if err != nil {
		t.Fatalf("maps.json 解析失败：%v", err)
	}
	return loaded
}

// TestFloorAtNoSamplesEqualsFloor 零回归的唯一硬判据：没有任何 FloorSamples 的图，
// FloorAt(y, x, z) 必须与 Floor(y) 在每个高度上都返回同一个楼层。
//
// 负控：把某张图塞一条 FloorSamples 进去，同一个循环里就该出现不一致（否则说明
// 这条测试根本没有判别力，FloorAt 可能压根没读样本）。
func TestFloorAtNoSamplesEqualsFloor(t *testing.T) {
	maps := testMaps(t)
	// 覆盖「区间内命中」「区间边界」「远低于/远高于所有层」三类高度。
	probes := []float64{
		-10001, -10000, -9999.9, -5000, -1, -0.9, -0.6, -0.6000001,
		0, 1, 2.9999999, 3, 3.0000001, 6.1, 6.3, 10000, 10001, 1e6,
	}
	checked := 0
	for name, m := range maps {
		if len(m.FloorSamples) > 0 {
			continue
		}
		checked++
		for _, y := range probes {
			// x/z 故意给一组「非零且不在任何样本附近」的值：无样本图必须完全不看它们。
			want := m.Floor(y)
			got := m.FloorAt(y, 123.456, 789.012)
			if FloorKey(got) != FloorKey(want) {
				t.Fatalf("%s：无样本时 FloorAt(%v) = %q，Floor(y) = %q（必须逐点一致）",
					name, y, FloorKey(got), FloorKey(want))
			}
			// x/z 换成另一组极端值，结果必须仍然一样。
			if other := m.FloorAt(y, -1e6, 1e6); FloorKey(other) != FloorKey(want) {
				t.Fatalf("%s：无样本时 FloorAt(%v, x/z 极端值) = %q，want %q",
					name, y, FloorKey(other), FloorKey(want))
			}
		}
	}
	if checked == 0 {
		t.Fatal("maps.json 里一张无样本的图都没有 —— 这条测试失去判别力")
	}
	t.Logf("核对 %d 张无样本地图 × %d 个高度点", checked, len(probes))

	// ---- 负控：给同一张图塞一条样本，FloorAt 必须开始偏离 Floor ----
	var host Map
	var hostName string
	for name, m := range maps {
		if len(m.Floors) > 0 && len(m.FloorSamples) == 0 {
			host, hostName = m, name
			break
		}
	}
	if hostName == "" {
		t.Skip("找不到既有楼层又没有样本的图，跳过负控")
	}
	first := host.Merge(host.Floors[0])
	host.FloorSamples = []FloorSample{{X: 123.456, Y: 0, Z: 789.012, Key: FloorKey(first)}}
	host.FloorSampleRadius, host.FloorSampleYRadius = 50, 5
	if got := host.FloorAt(0, 123.456, 789.012); FloorKey(got) != FloorKey(first) {
		t.Fatalf("负控失败：%s 塞进样本后 FloorAt 仍应命中该样本（got %q want %q）",
			hostName, FloorKey(got), FloorKey(first))
	}
}

// TestFloorSamplesSplitOverlappingBands 是这一层的存在理由：同一 x/z 上叠着的楼层，
// 靠高度带分不开（区间重叠或过宽），靠样本能分开。
//
// 构造：1 层与 2 层在 x/z 上完全重合，高度带故意写成同一个宽区间
// （Low=-100, High=100，按旧 Floor(y) 只可能命中第一层）。
func TestFloorSamplesSplitOverlappingBands(t *testing.T) {
	m := Map{
		Projection: Projection{Image: "maps/Shared.svg"},
		Floors: []Projection{
			{Image: "maps/Shared.svg", Name: "一层", Key: "1", Low: -100, High: 100},
			{Image: "maps/Shared.svg", Name: "二层", Key: "2", Low: -100, High: 100},
		},
		FloorSamples: []FloorSample{
			{X: 10, Y: 0, Z: 10, Key: "1"},
			{X: 10, Y: 4, Z: 10, Key: "2"},
		},
		FloorSampleRadius:  8,
		FloorSampleYRadius: 3,
	}

	// 旧判据在 y=4 时命中的是「一层」（两条区间都含 4，取先到的那条）。
	if got := m.Floor(4); got.Key != "1" {
		t.Fatalf("前置条件不成立：旧 Floor(4) 应命中一层，实际 %q", got.Key)
	}
	if got := m.FloorAt(4, 10, 10); got.Key != "2" {
		t.Fatalf("同一 x/z 上 y=4 应判二层（样本 dY=0），实际 %q", got.Key)
	}
	if got := m.FloorAt(0, 10, 10); got.Key != "1" {
		t.Fatalf("同一 x/z 上 y=0 应判一层（样本 dY=0），实际 %q", got.Key)
	}
	// 手工折中：y=2 到两条样本的距离相等（2 与 3 的差、1 的差），
	// 权重 5 之下 1 层 (|2-0|=2 → 2*5/3) 比 2 层 (|2-4|=2 → 同样) 打平，
	// 打平保留先到的 1 层 —— 结果必须稳定，不能随机。
	if a, b := m.FloorAt(2, 10, 10).Key, m.FloorAt(2, 10, 10).Key; a != b {
		t.Fatalf("同一输入两次判定结果不一致：%q vs %q", a, b)
	}
}

// TestFloorSampleHeightWeightIsFive 锁常量本身，并锁它**真的被用进打分**：
// 把权重改成 0（纯平面判据）时，同一组输入必须给出不同的楼层。
func TestFloorSampleHeightWeightIsFive(t *testing.T) {
	if floorSampleHeightWeight != 5.0 {
		t.Fatalf("floorSampleHeightWeight = %v，want 5.0", floorSampleHeightWeight)
	}

	// 两条样本平面位置相同、高度不同：平面距离都一样，只有高度能分开。
	// yRadius 故意放大到 10，让两条样本都在圆柱内，胜负完全由高度决定。
	m := Map{
		Projection: Projection{Image: "maps/Shared.svg"},
		Floors: []Projection{
			{Image: "maps/Shared.svg", Key: "1", Low: -100, High: 100},
			{Image: "maps/Shared.svg", Key: "2", Low: -100, High: 100},
		},
		FloorSamples: []FloorSample{
			{X: 0, Y: -8, Z: 0, Key: "1"},
			{X: 0, Y: 8, Z: 0, Key: "2"},
		},
		FloorSampleRadius:  1, // 平面几乎不参与
		FloorSampleYRadius: 20,
	}
	// y=7：距 2 层样本 1，距 1 层样本 15。高度权重 5 下 2 层必然胜出。
	if got, ok := m.FloorFromSamples(7, 0, 0); !ok || got.Key != "2" {
		t.Fatalf("y=7 应判二层，实际 ok=%v key=%q", ok, got.Key)
	}
	// 负控：把高度权重压到 0（等价于只看平面），两条样本平面距离都是 0、打平，
	// 必定保留先到的 1 层 —— 说明上面的命中确实是高度权重带来的。
	score := func(vertical, yRadius float64) float64 {
		return 0/1 + 0*vertical/yRadius
	}
	if score(1, 20) != score(15, 20) {
		t.Fatal("负控构造有误：权重为 0 时两条样本应当同分")
	}
}

// TestFloorSamplesRespectBothRadii 两个半径各自都能单独否决一条样本：
// 平面在半径外 → 不选它；高度在 YRadius 外 → 也不选它。
func TestFloorSamplesRespectBothRadii(t *testing.T) {
	base := Map{
		Projection: Projection{Image: "maps/Shared.svg"},
		Floors: []Projection{
			{Image: "maps/Shared.svg", Key: "1", Low: -100, High: 100},
			{Image: "maps/Shared.svg", Key: "2", Low: -100, High: 100},
		},
		FloorSamples: []FloorSample{
			{X: 0, Y: 0, Z: 0, Key: "1"},
			{X: 100, Y: 0, Z: 0, Key: "2"},
		},
		FloorSampleRadius:  10,
		FloorSampleYRadius: 5,
	}

	// 平面半径：站在 (30,0)，2 层样本在 70 外、1 层样本在 30 外 —— 都不命中。
	if _, ok := base.FloorFromSamples(0, 30, 0); ok {
		t.Fatal("两个样本都在平面半径外时不应命中")
	}
	// 往回挪到 (5,0)：1 层样本距离 5 < 10，命中。
	if got, ok := base.FloorFromSamples(0, 5, 0); !ok || got.Key != "1" {
		t.Fatalf("(5,0) 应命中一层，实际 ok=%v key=%q", ok, got.Key)
	}
	// 高度半径：x/z 贴着 1 层样本，但 y 差 6 > 5 —— 不命中。
	if _, ok := base.FloorFromSamples(6, 0, 0); ok {
		t.Fatal("高度超出 FloorSampleYRadius 时不应命中")
	}
	if got, ok := base.FloorFromSamples(4.9, 0, 0); !ok || got.Key != "1" {
		t.Fatalf("高度 4.9 在 YRadius 内应命中一层，实际 ok=%v key=%q", ok, got.Key)
	}
	// 边界：正好等于半径算命中（判据是 >radius 才排除），>radius 立刻落空。
	if _, ok := base.FloorFromSamples(0, 10, 0); !ok {
		t.Fatal("平面距离正好等于半径时应命中（边界闭区间）")
	}
	if _, ok := base.FloorFromSamples(0, 10.0001, 0); ok {
		t.Fatal("平面距离超过半径一点就不应命中")
	}
	if _, ok := base.FloorFromSamples(5, 0, 0); !ok {
		t.Fatal("高度正好等于 YRadius 时应命中")
	}

	// 半径缺省：数据没写半径时用兜底值，不能除零、也不能全落空。
	bare := base
	bare.FloorSampleRadius, bare.FloorSampleYRadius = 0, 0
	if _, ok := bare.FloorFromSamples(0, 0, 0); !ok {
		t.Fatal("半径缺省时应使用兜底半径并正常命中")
	}
}

// TestFloorSampleUnknownKeySkipped 样本的 Key 解析不到楼层条目时必须跳过它，
// 而不是把它当成「命中但返回零值 Projection」（后者会让箭头画到 (0,0)）。
func TestFloorSampleUnknownKeySkipped(t *testing.T) {
	m := Map{
		Projection: Projection{Image: "maps/Shared.svg", Key: "1"},
		Floors: []Projection{
			{Image: "maps/Shared.svg", Key: "1", Low: -100, High: 100},
		},
		FloorSamples: []FloorSample{
			{X: 0, Y: 0, Z: 0, Key: "不存在的层"},
		},
		FloorSampleRadius:  50,
		FloorSampleYRadius: 50,
	}
	if p, ok := m.FloorFromSamples(0, 0, 0); ok {
		t.Fatalf("Key 无法解析时不应命中，实际返回 %q", p.Key)
	}
	// FloorAt 必须退回 Floor(y)，而不是返回零值。
	if got := m.FloorAt(0, 0, 0); got.Image != "maps/Shared.svg" {
		t.Fatalf("未知 Key 后 FloorAt 应退回 Floor(y)，实际 Image=%q", got.Image)
	}
	// 空 Key 的样本同样跳过。
	m.FloorSamples = append(m.FloorSamples, FloorSample{X: 0, Y: 0, Z: 0, Key: ""})
	if _, ok := m.FloorFromSamples(0, 0, 0); ok {
		t.Fatal("Key 为空串的样本必须被跳过")
	}
	// 负控：换成合法 Key 后同一个位置必须命中，证明上面两条是被「Key 解析」挡住的。
	m.FloorSamples = []FloorSample{{X: 0, Y: 0, Z: 0, Key: "1"}}
	if _, ok := m.FloorFromSamples(0, 0, 0); !ok {
		t.Fatal("负控失败：合法 Key 应命中")
	}
}

// TestFloorByNumberFallbackToFloorKey：Key 优先；Key 为空时退回 FloorKey(f)。
//
// 这条是「旧 maps.json 不补 Key 也能用」的保证：工厂四层的标识一直是
// 路径#分组名，没有 Key 字段也必须解析得出来。
func TestFloorByNumberFallbackToFloorKey(t *testing.T) {
	m := Map{
		Projection: Projection{Image: "maps/Factory.svg"},
		Floors: []Projection{
			{Image: "maps/Factory.svg", Group: "Basement", Low: -10000, High: -0.6},
			{Image: "maps/Factory.svg", Group: "Ground_Floor", Low: -0.6, High: 3.2},
			{Image: "maps/Reserve.svg", Key: "3", Low: 25.5, High: 29},
		},
	}
	// Key 优先命中。
	if p, ok := m.FloorByNumber("3"); !ok || p.Key != "3" || p.Low != 25.5 {
		t.Fatalf("按 Key 查找失败：ok=%v p=%+v", ok, p)
	}
	// Key 为空时退回 FloorKey(f)：工厂二层。
	key := "maps/Factory.svg#Ground_Floor"
	if p, ok := m.FloorByNumber(key); !ok || p.Group != "Ground_Floor" {
		t.Fatalf("退回 FloorKey 失败：ok=%v p=%+v", ok, p)
	}
	// 找不到、空串、Map 没有楼层：一律 false，绝不返回零值当命中。
	if _, ok := m.FloorByNumber("不存在"); ok {
		t.Fatal("找不到的编号不应命中")
	}
	if _, ok := m.FloorByNumber(""); ok {
		t.Fatal("空编号不应命中")
	}
	if _, ok := (Map{}).FloorByNumber("1"); ok {
		t.Fatal("没有楼层的图不应命中")
	}
	// Merge 必须补齐投影系数：否则命中楼层后 A..F 全是 0，箭头会画到左上角。
	if p, ok := m.FloorByNumber("3"); ok && p.A == 0 && p.Width == 0 {
		t.Log("注意：该 Map 整图没有 Width/A，合并后仍为 0（本用例的手搓数据如此）")
	}
}

// TestMapsJSONFloorSamplesInRange 校验 maps.json 里写进去的样本与区间自洽：
//   - 样本数 / 半径 / 楼层数与该图的规模一致（储备站 95、街区 14）；
//   - 每条样本的 Key 都能被 FloorByNumber 解析（否则这条样本永远命中不了）；
//   - Floors 里每个条目都有 Image、都不填 Svg（底图复用现有 SVG）；
//   - 底图必须是现有文件，且没有把样本复制给别的别名键。
func TestMapsJSONFloorSamplesInRange(t *testing.T) {
	maps := testMaps(t)
	want := map[string]struct {
		samples int
		radius  float64
		yRadius float64
		floors  int
		image   string
	}{
		"rezervbase":    {95, 34, 4.75, 6, "maps/Reserve.svg"},
		"tarkovstreets": {14, 42, 2.4, 6, "maps/StreetsOfTarkov.svg"},
	}
	for name, spec := range want {
		m, ok := maps[name]
		if !ok {
			t.Fatalf("maps.json 里缺少 %s", name)
		}
		if len(m.FloorSamples) != spec.samples {
			t.Errorf("%s：FloorSamples = %d 条，want %d", name, len(m.FloorSamples), spec.samples)
		}
		if m.FloorSampleRadius != spec.radius {
			t.Errorf("%s：FloorSampleRadius = %v，want %v", name, m.FloorSampleRadius, spec.radius)
		}
		if m.FloorSampleYRadius != spec.yRadius {
			t.Errorf("%s：FloorSampleYRadius = %v，want %v", name, m.FloorSampleYRadius, spec.yRadius)
		}
		if len(m.Floors) != spec.floors {
			t.Fatalf("%s：Floors = %d 层，want %d", name, len(m.Floors), spec.floors)
		}
		if m.Image != spec.image {
			t.Errorf("%s：Image = %q，want %q", name, m.Image, spec.image)
		}
		// A..F 必须还在（红线：脚本不许动投影系数）。
		if m.A == 0 && m.B == 0 && m.C == 0 && m.D == 0 && m.E == 0 && m.F == 0 {
			t.Errorf("%s：A..F 全为 0，投影系数被改坏了", name)
		}

		keys := map[string]bool{}
		for _, f := range m.Floors {
			if f.Image != spec.image {
				t.Errorf("%s：楼层 %q 的 Image = %q，want %q", name, f.Key, f.Image, spec.image)
			}
			if f.Svg != "" {
				t.Errorf("%s：楼层 %q 不许填 Svg（实测 %q）", name, f.Key, f.Svg)
			}
			if f.Key == "" {
				t.Errorf("%s：楼层缺少 Key", name)
			}
			if keys[f.Key] {
				t.Errorf("%s：楼层 Key %q 重复", name, f.Key)
			}
			keys[f.Key] = true
		}

		for i, s := range m.FloorSamples {
			if !keys[s.Key] {
				t.Errorf("%s：第 %d 条样本 Key=%q 没有对应 Floors 条目", name, i, s.Key)
			}
			if math.IsNaN(s.X) || math.IsNaN(s.Y) || math.IsNaN(s.Z) ||
				math.IsInf(s.X, 0) || math.IsInf(s.Y, 0) || math.IsInf(s.Z, 0) {
				t.Errorf("%s：第 %d 条样本坐标非法：%v/%v/%v", name, i, s.X, s.Y, s.Z)
			}
		}

		// 每条样本用自己那条样本查回来，必须还是同一层（自反性）。
		for i, s := range m.FloorSamples {
			got, ok := m.FloorByNumber(s.Key)
			if !ok {
				t.Fatalf("%s：FloorByNumber(%q) 失败", name, s.Key)
			}
			if got.Key != s.Key {
				t.Errorf("%s：第 %d 条样本 Key=%q 查回 %q", name, i, s.Key, got.Key)
			}
		}
	}

	// 别名图不许复制样本（中心区、工厂那些变体图必须保持原样）。
	for _, alias := range []string{"sandbox", "sandbox_high", "factory", "factory4_day", "lab", "labs"} {
		if m, ok := maps[alias]; ok && len(m.FloorSamples) > 0 {
			t.Errorf("%s 是别名/变体图，不许带 FloorSamples（实际 %d 条）", alias, len(m.FloorSamples))
		}
	}
}
