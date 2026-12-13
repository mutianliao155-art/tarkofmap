// Package mapstate 是地图投影、三维楼层判层、战局日志解析、截图坐标解析、
// 跟随状态机与「手动选图 / 选层」状态的收口处（L1：只依赖 Go 标准库与
// tarkovmap/internal/fsutil）。
//
// 根目录不再持有这几组匿名全局状态：mapstate_bridge.go 只负责把 maps.json
// 注入进来、并把导出的名字变回原来的小写签名。
package mapstate

import (
	"encoding/json"
	"errors"
	"math"
	"sync"
)

type Projection struct {
	Image, Name              string
	Width, Height, Low, High float64
	A, B, C, D, E, F         float64
	Group                    string
	SvgGroup                 string
	Svg                      string
	// Key 是楼层编号（储备站 "1".."5"/"-1"、街区 "-1".."5"）。旧数据没有它，
	// 此时 FloorByNumber 退回 FloorKey(f)，所以对无样本图完全无影响。
	Key string `json:"Key,omitempty"`
}

// FloorSample 是一条「踩过的地板」标定样本：站在这附近时人在哪一层的证据。
//
// 储备站和街区同一个 x/z 平面上叠着 5~6 层，只靠高度分不出「1 层 vs 负一层管道」，
// 只靠平面分不出「同一栋楼的一楼与二楼」。样本同时给出 (x, y, z) 和它属于哪层，
// 判定规则见 FloorFromSamples：平面在半径内、权重压过高度差的那条胜出。
type FloorSample struct {
	X, Y, Z float64
	Key     string
}

type Map struct {
	Projection
	Title  string
	Floors []Projection
	// FloorSamples 为空时 FloorAt 原样退回 Floor(y)，这是「无样本图 100% 零回归」的唯一保证。
	FloorSamples       []FloorSample `json:"FloorSamples,omitempty"`
	FloorSampleRadius  float64       `json:"FloorSampleRadius,omitempty"`
	FloorSampleYRadius float64       `json:"FloorSampleYRadius,omitempty"`
}

// 地图库由根目录注入：子包不再直接读 assets embed.FS（go:embed 只能嵌自己目录
// 及子目录，maps.json 在仓库根目录），根目录 mapstate_bridge.go 的 init() 读出来
// 之后调 SetMaps 交进来。读写都过锁，热替换（/update-data）时不会读到半截。
var (
	mapsMu  sync.RWMutex
	mapsSet map[string]Map
)

// LoadMapsJSON 解析 maps.json 的字节内容。根目录用它把 embed 里的原件交进来，
// 单测也可以直接读磁盘上的 maps.json。
func LoadMapsJSON(raw []byte) (map[string]Map, error) {
	var out map[string]Map
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, errors.New("maps.json 里没有任何地图")
	}
	return out, nil
}

// SetMaps 注入地图库（根目录启动时调一次，测试里也可以整体换掉）。
func SetMaps(m map[string]Map) {
	mapsMu.Lock()
	mapsSet = m
	mapsMu.Unlock()
}

// Maps 取出当前地图库。返回的是同一个 map，调用方只读；需要写（测试造图）时
// 自己保证不并发。空库返回 nil。
func Maps() map[string]Map {
	mapsMu.RLock()
	defer mapsMu.RUnlock()
	return mapsSet
}

// hasMap 判断这个 id 是不是 maps.json 里的键。
func hasMap(id string) bool {
	mapsMu.RLock()
	defer mapsMu.RUnlock()
	_, ok := mapsSet[id]
	return ok
}

// FloorKey 是「同一张底图上不同楼层」的唯一标识，由三段拼成，每一段都有图在用它：
//
//	Image                    一层一个文件的图（实验室、破冰船）只靠这一段就唯一；
//	Image#key=<Key>          储备站、街区：6 层共用一张 Reserve.svg / StreetsOfTarkov.svg，
//	                         Image 逐字节相同，只有游戏楼层号（"-1"/"1".."5"）能分开；
//	Image#<Group>            工厂：同一张 SVG 里按分组切层，Group 才是层标识；
//	Image#key=<Key>#<Group>  两段都有时按这个顺序拼（目前没有这种图，但规则要定死）。
//
// 少了 #key= 那一段的后果（v1.3.11 审查复现）：储备站/街区 6 个楼层的标识完全一样，
// FloorByKey 只会命中 Floors 的第一条（地下），于是「手动选层」全部被认成地下，
// 前端 6 个楼层按钮的 dataset.key 也全是同一个底图路径。
//
// **前端 web/app.js 的 floorKeyOf(f) 必须与这里逐字符同构**（Image + "#key=" + Key +
// "#" + Group）。两边分叉就会出现「按钮高亮对不上、手动切层与自动判层各说各话」，
// 而这类不一致不会报错，只会静默落到错误的楼层。
func FloorKey(p Projection) string {
	key := p.Image
	if p.Key != "" {
		key += "#key=" + p.Key
	}
	if p.Group != "" {
		key += "#" + p.Group
	}
	return key
}

// Merge 把楼层条目里没写的投影字段补齐成整张图的值。
// maps.json 里 Floors 只写 Image/Name/Low/High（工厂再加 Group/SvgGroup），
// A..F、Width、Height 都继承整图 —— 不补齐就会出现 0,0 的箭头。
func (m Map) Merge(f Projection) Projection {
	if f.Image == "" {
		f.Image = m.Image
	}
	if f.Svg == "" {
		f.Svg = m.Svg
	}
	if f.Width == 0 {
		f.Width = m.Width
	}
	if f.Height == 0 {
		f.Height = m.Height
	}
	if f.A == 0 && f.B == 0 && f.C == 0 && f.D == 0 && f.E == 0 && f.F == 0 {
		f.A, f.B, f.C, f.D, f.E, f.F = m.A, m.B, m.C, m.D, m.E, m.F
	}
	return f
}

func (m Map) FloorByKey(key string) (Projection, bool) {
	for _, floor := range m.Floors {
		if FloorKey(floor) == key {
			return m.Merge(floor), true
		}
	}
	return Projection{}, false
}

func (m Map) Floor(y float64) Projection {
	best := m.Projection
	distance := math.Inf(1)
	for _, floor := range m.Floors {
		if y >= floor.Low && y < floor.High {
			return m.Merge(floor)
		}
		gap := math.Max(floor.Low-y, y-floor.High)
		if gap < distance {
			best, distance = floor, gap
		}
	}
	return m.Merge(best)
}

// floorSampleHeightWeight 是高度差在样本打分里的权重。
//
// 为什么必须压过平面距离：储备站的四层楼在 x/z 上几乎完全重叠，同一根经纬度上
// 站着 1 层和 3 层两个样本，若只按平面距离取最近，切层会在楼层之间随机跳。
// 高度差 ×5 之后，y 差 0.5 就相当于平面偏了 2.5 个半径单位，楼层由高度主导；
// 而平面距离本身仍然参与打分（否则隔着半张图的两个高度相近处会互相抢）。
const floorSampleHeightWeight = 5.0

// 样本半径缺省值：数据里没写 FloorSampleRadius/YRadius 时用它，避免除零。
const (
	floorSampleRadiusDefault  = 40.0
	floorSampleYRadiusDefault = 5.0
)

// FloorAt 是 ParsePosition 唯一入口：有标定样本就先按样本判层，没有就原样退回 Floor(y)。
//
// 「没有 FloorSamples 的图与旧版逐点一致」这条不是靠测出来，而是靠这里的早退保证的：
// len(m.FloorSamples) == 0 时一个分支都不进，直接 return m.Floor(y)。
func (m Map) FloorAt(y, x, z float64) Projection {
	if p, ok := m.FloorFromSamples(y, x, z); ok {
		return p
	}
	return m.Floor(y)
}

// FloorFromSamples 用「踩过的地板」样本判层：平面在 FloorSampleRadius 内、
// 高度在 FloorSampleYRadius 内取加权最近的样本，再把它换算成楼层条目。
//
// 打分 = dxz/radius + heightWeight * |dy|/yRadius —— 两个半径都归一化，
// 所以「圆柱外」的样本一律不参与，两个半径各自都能单独否决一条样本。
// 完全相同分数时保留先到的那条（maps.json 里的书写顺序），保证结果稳定可复现。
func (m Map) FloorFromSamples(y, x, z float64) (Projection, bool) {
	if len(m.FloorSamples) == 0 {
		return Projection{}, false
	}
	radius := m.FloorSampleRadius
	if radius <= 0 {
		radius = floorSampleRadiusDefault
	}
	yRadius := m.FloorSampleYRadius
	if yRadius <= 0 {
		yRadius = floorSampleYRadiusDefault
	}
	best, bestScore := -1, math.Inf(1)
	for i, s := range m.FloorSamples {
		if s.Key == "" {
			continue
		}
		dx, dz := x-s.X, z-s.Z
		planar := math.Hypot(dx, dz)
		if planar > radius {
			continue
		}
		vertical := math.Abs(y - s.Y)
		if vertical > yRadius {
			continue
		}
		score := planar/radius + floorSampleHeightWeight*vertical/yRadius
		if score < bestScore {
			best, bestScore = i, score
		}
	}
	if best < 0 {
		return Projection{}, false
	}
	return m.FloorByNumber(m.FloorSamples[best].Key)
}

// FloorByNumber 按楼层编号找楼层条目：Key 非空优先，为空退回 FloorKey(f)。
//
// 为什么要有这条：FloorSamples 里写的是游戏楼层号（"1"、"-1"），而 Floor 条目
// 历史上只有 Image/Group 可以当标识。新数据把编号写进 Key；对还没补 Key 的旧图，
// FloorKey(f) 恰好就是它原来的唯一标识（图层文件路径，或 路径#分组名），行为不变。
func (m Map) FloorByNumber(num string) (Projection, bool) {
	if num == "" {
		return Projection{}, false
	}
	for _, floor := range m.Floors {
		if floor.Key != "" && floor.Key == num {
			return m.Merge(floor), true
		}
	}
	for _, floor := range m.Floors {
		if floor.Key == "" && FloorKey(floor) == num {
			return m.Merge(floor), true
		}
	}
	return Projection{}, false
}
