package server

// 楼层标识（floorKey）与定位接口判层的一致性测试（T12 从根目录迁入本包）。
//
// 背景（v1.3.11 审查复现）：储备站（rezervbase）与街区（tarkovstreets）各有 6 层
// 共用同一张底图（maps/Reserve.svg、maps/StreetsOfTarkov.svg）。旧 floorKey 只返回
// p.Image，于是：
//   1. 6 个楼层的标识完全相同 → floorByKey 只命中 Floors 的第一条（地下），
//      手动选层全部被认成地下（实测两图各有 5 个楼层按钮无法往返命中）；
//   2. /position 用 floor(position.Y) 只按高度判层，丢掉 FloorSamples 的平面+高度
//      联合打分 → 与 ParsePosition（走 FloorAt）不一致（实测储备站 14/95、街区 3/14）。
//
// 这组用例的每一条都配了负控，避免「改了也没人发现」：
//   - TestFloorKeyUniquePerFloor：同一底图的楼层标识必须互不相同，且裸底图路径不再
//     是合法标识（旧实现下这条必红）；
//   - TestPositionRouteUsesFloorAt：手搓一张「高度分不开、样本能分开」的图，验证
//     /position 走的是 FloorAt（旧实现返回第一层，与 FloorAt 不同）；
//   - TestFrontendFloorKeyOfMatchesGo：前端 floorKeyOf 必须与 Go 的 floorKey 同构，
//     两边分叉时这条直接红，而不是等玩家发现按钮高亮错位。
//
// 迁移说明（T12）：本文件从仓库根目录迁来，因此读前端脚本的相对路径要退一层
// （web/app.js → ../../web/app.js）；其余断言一个字没改。

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tarkovmap/internal/mapstate"
)

// syncShot 在 dir 里放一张带 (x, y, z) 的截图，文件名格式与 mapstate.ShotFilename 的正则一致。
func syncShot(t *testing.T, dir string, x, y, z float64) string {
	t.Helper()
	name := fmt.Sprintf("2026-12-13[12-00]_%.6f, %.6f, %.6f_0.00000, 0.74010, 0.00000, 0.67249_16.54 (0).png", x, y, z)
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	// 统一成「刚刚」：/position 会按 since 过滤，mtime 留在过去会让位置为空。
	now := time.Now()
	if err := os.Chtimes(path, now, now); err != nil {
		t.Fatal(err)
	}
	return path
}

// positionResponse 是 /position 回包里这一组用例关心的字段。
type positionResponse struct {
	Position    *mapstate.Position
	Map         mapstate.Map
	ID          string
	FloorKey    string
	ManualFloor string
}

// withMapChoice 把「手动选图」固定成 id，并清掉手动楼层，测试结束后原样还回去。
//
// 这两组状态已迁进 mapstate.Manager，这里走它的并发安全方法，
// 不再直接对匿名全局变量加解锁（旧写法在迁移后已经不存在了）。
func withMapChoice(t *testing.T, id string) {
	t.Helper()
	manager := mapstate.DefaultManager
	oldID, oldRaid := manager.ManualMapState()
	oldMap, oldRaid2, oldImage := manager.ManualFloorState()
	manager.RestoreManualMap(id, "")
	manager.ClearManualFloor()
	t.Cleanup(func() {
		manager.RestoreManualMap(oldID, oldRaid)
		manager.SetManualFloor(oldMap, oldRaid2, oldImage)
	})
}

// newPositionMux 建一套只挂地图路由的 mux；LogConfigErr 非 nil 表示「这台机器没有日志」，
// 于是 /position 完全按手动选图走，不碰真实日志目录。
func newPositionMux(dir string) *http.ServeMux {
	mux := http.NewServeMux()
	RegisterMapRoutes(mux, &AppEnv{Folder: dir, LogConfigErr: os.ErrNotExist})
	return mux
}

// getPosition 打一次 GET /position 并解出关心的字段。
func getPosition(t *testing.T, mux *http.ServeMux) positionResponse {
	t.Helper()
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest("GET", "/position", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("/position HTTP %d", rr.Code)
	}
	var got positionResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatalf("/position 回包不是合法 JSON：%v", err)
	}
	return got
}

// TestFloorKeyShapes 锁死 floorKey 的三段拼法（前端 floorKeyOf 必须逐字符一致）：
// 一层一个文件的图只有底图路径，储备站/街区是 路径#key=楼层号，工厂是 路径#分组名。
func TestFloorKeyShapes(t *testing.T) {
	cases := []struct {
		name string
		p    mapstate.Projection
		want string
		why  string
	}{
		{"空投影", mapstate.Projection{}, "", "没有底图时标识就是空串（无楼层地图）"},
		{"单层图", mapstate.Projection{Image: "maps/Woods.svg"}, "maps/Woods.svg", "一层一个文件，路径本身唯一"},
		{"实验室", mapstate.Projection{Image: "maps/floor-18.png"}, "maps/floor-18.png", "实验室三层三个文件，不需要后缀"},
		{"工厂", mapstate.Projection{Image: "maps/Factory.svg", Group: "Ground_Floor"}, "maps/Factory.svg#Ground_Floor", "同一张 SVG 按分组切层"},
		{"储备站一层", mapstate.Projection{Image: "maps/Reserve.svg", Key: "1"}, "maps/Reserve.svg#key=1", "6 层共用底图，只有楼层号能分开"},
		{"储备站地下", mapstate.Projection{Image: "maps/Reserve.svg", Key: "-1"}, "maps/Reserve.svg#key=-1", "负楼层号原样拼进标识"},
		{"街区三层", mapstate.Projection{Image: "maps/StreetsOfTarkov.svg", Key: "3"}, "maps/StreetsOfTarkov.svg#key=3", "同上"},
		{"两段都有", mapstate.Projection{Image: "x.svg", Key: "2", Group: "Second_Floor"}, "x.svg#key=2#Second_Floor", "顺序定死：路径 → #key= → #分组名"},
	}
	for _, c := range cases {
		if got := mapstate.FloorKey(c.p); got != c.want {
			t.Errorf("%s：floorKey = %q，want %q（%s）", c.name, got, c.want, c.why)
		}
	}
}

// TestFloorKeyUniquePerFloor 是「手动选层能不能往返命中」的根判据：
// 同一张图上每个楼层的标识必须互不相同，且 floorByKey 能按标识查回同一层。
//
// 负控：凡是多层共用一张底图的图，裸底图路径必须不再是合法标识 —— 旧实现下
// floorByKey("maps/Reserve.svg") 会命中第一层（地下），这条会红。
func TestFloorKeyUniquePerFloor(t *testing.T) {
	// 覆盖四类：共用底图 + 楼层号（储备站/街区）、同图分组（工厂日夜）、
	// 一层一个文件（实验室）、多文件且层数最多（破冰船）。
	ids := []string{"rezervbase", "tarkovstreets", "factory4_day", "factory4_night", "laboratory", "icebreaker", "woods"}
	checked := 0
	for _, id := range ids {
		m, ok := mapstate.Maps()[id]
		if !ok {
			t.Fatalf("maps.json 里缺少 %s", id)
		}
		seen := map[string]mapstate.Projection{}
		for i, f := range m.Floors {
			key := mapstate.FloorKey(f)
			if key == "" {
				t.Errorf("%s 第 %d 层（%q）的标识是空串", id, i, f.Name)
				continue
			}
			if prev, dup := seen[key]; dup {
				t.Errorf("%s：%q 与 %q 的楼层标识相同（%q）—— 手动选层无法区分",
					id, prev.Name, f.Name, key)
			}
			seen[key] = f
			back, ok := m.FloorByKey(key)
			if !ok {
				t.Errorf("%s：FloorByKey(%q) 查不到", id, key)
				continue
			}
			if back.Key != f.Key || back.Group != f.Group || back.Image != f.Image {
				t.Errorf("%s：%q 查回了 %q/%q/%q", id, key, back.Image, back.Key, back.Group)
			}
			checked++
		}
		if len(seen) != len(m.Floors) {
			t.Errorf("%s：%d 层只得到 %d 个不同标识", id, len(m.Floors), len(seen))
		}

		// 负控：多层共用底图时，裸底图路径不能再是任何一层的标识。
		byImage := map[string]int{}
		for _, f := range m.Floors {
			byImage[f.Image]++
		}
		for image, n := range byImage {
			if n < 2 {
				continue
			}
			for _, f := range m.Floors {
				if mapstate.FloorKey(f) == image {
					t.Errorf("%s：%d 层共用 %q，但有一层的标识仍是裸路径 —— 会命中第一层",
						id, n, image)
					break
				}
			}
			if p, ok := m.FloorByKey(image); ok && len(m.Floors) > 1 {
				t.Errorf("%s：裸路径 %q 仍被当成合法楼层（查回 %q）", id, image, p.Name)
			}
		}
	}
	if checked < 20 {
		t.Fatalf("只核对了 %d 层，覆盖不足（用例可能失效）", checked)
	}
	t.Logf("核对 %d 个楼层标识（%v）", checked, ids)
}

// TestPositionRouteUsesFloorAt 是 /position 判层那条修复的判别力用例。
//
// 手搓一张「高度分不开、标定样本能分开」的图（两层高度区间完全相同）：
//   - Floor(y) 只按高度带命中 → 永远是第一层（旧实现的返回值）；
//   - FloorAt(y, x, z) 按样本 → 二层。
//
// 所以 /position 回包里 Map.Key 必须等于 FloorAt 的结果，否则说明接口又退回只看高度。
func TestPositionRouteUsesFloorAt(t *testing.T) {
	const id = "__sync_floorat_probe"
	probe := mapstate.Map{
		Projection: mapstate.Projection{
			Image: "maps/SyncProbe.svg", Name: "判层探针",
			Width: 100, Height: 100,
			A: 0.01, B: 0, C: 0.5, D: 0, E: 0.01, F: 0.5,
		},
		Title: "判层探针",
		Floors: []mapstate.Projection{
			{Image: "maps/SyncProbe.svg", Name: "一层", Key: "1", Low: -100, High: 100},
			{Image: "maps/SyncProbe.svg", Name: "二层", Key: "2", Low: -100, High: 100},
		},
		FloorSamples: []mapstate.FloorSample{
			{X: 10, Y: 0, Z: 10, Key: "1"},
			{X: 10, Y: 4, Z: 10, Key: "2"},
		},
		FloorSampleRadius:  8,
		FloorSampleYRadius: 3,
	}
	// 往共享地图库里塞一张探针图：Maps() 返回的是同一个 map（引用类型），
	// 与迁移前直接写根包 `maps[id] = probe` 完全等价。
	mapstate.Maps()[id] = probe
	t.Cleanup(func() { delete(mapstate.Maps(), id) })
	withMapChoice(t, id)

	// 前置条件（负控）：旧判层在 y=4 上命中的是「一层」，与 FloorAt 不同。
	if got := probe.Floor(4); got.Key != "1" {
		t.Fatalf("前置条件不成立：floor(4) 应命中一层，实际 %q", got.Key)
	}
	want := probe.FloorAt(4, 10, 10)
	if want.Key != "2" {
		t.Fatalf("前置条件不成立：floorAt(4,10,10) 应命中二层，实际 %q", want.Key)
	}

	dir := t.TempDir()
	syncShot(t, dir, 10, 4, 10)
	got := getPosition(t, newPositionMux(dir))
	if got.ID != id {
		t.Fatalf("手动选图没生效：ID = %q", got.ID)
	}
	if got.Position == nil {
		t.Fatal("/position 没给出位置（截图没被认出来）")
	}
	if got.Map.Key != want.Key {
		t.Errorf("/position 判层 = %q，floorAt = %q（接口必须走三维判层，不能只看高度）",
			got.Map.Key, want.Key)
	}
	if got.FloorKey != mapstate.FloorKey(want) {
		t.Errorf("FloorKey = %q，want %q", got.FloorKey, mapstate.FloorKey(want))
	}

	// 同一位置换成一层的高度：必须跟着样本走回一层（不是永远返回第一层碰巧对上）。
	dir2 := t.TempDir()
	syncShot(t, dir2, 10, 0, 10)
	got = getPosition(t, newPositionMux(dir2))
	if got.Map.Key != "1" {
		t.Errorf("y=0 时应判一层，实际 %q", got.Map.Key)
	}
}

// TestPositionRouteMatchesFloorAtOnRealData 等价于 v1.3.11 审查的 TestAuditFloors：
// 储备站 95 条、街区 14 条标定样本逐条比对 /position 与 FloorAt 的判层结果。
func TestPositionRouteMatchesFloorAtOnRealData(t *testing.T) {
	want := map[string]int{"rezervbase": 95, "tarkovstreets": 14}
	for _, id := range []string{"rezervbase", "tarkovstreets"} {
		m, ok := mapstate.Maps()[id]
		if !ok {
			t.Fatalf("maps.json 里缺少 %s", id)
		}
		if len(m.FloorSamples) != want[id] {
			t.Fatalf("%s：标定样本 %d 条，want %d（数据被改过？）", id, len(m.FloorSamples), want[id])
		}
		withMapChoice(t, id)
		bad := 0
		for i, s := range m.FloorSamples {
			dir := t.TempDir()
			syncShot(t, dir, s.X, s.Y, s.Z)
			got := getPosition(t, newPositionMux(dir))
			if got.ID != id || got.Position == nil {
				t.Fatalf("%s 第 %d 条样本：/position 无效（ID=%q pos=%v）", id, i, got.ID, got.Position)
			}
			expect := m.FloorAt(s.Y, s.X, s.Z)
			if got.Map.Key != expect.Key {
				bad++
				if bad == 1 {
					t.Logf("%s 样本 (%g, %g, %g)：floorAt=%q，/position=%q",
						id, s.X, s.Y, s.Z, expect.Key, got.Map.Key)
				}
			}
		}
		if bad != 0 {
			t.Errorf("%s：接口与三维判层不一致 %d/%d", id, bad, len(m.FloorSamples))
		}
	}
}

// TestManualFloorRoundTrip 是「手动选层按钮往返命中」的判据：把每层的 floorKey
// 发给 POST /manual-floor，随后 GET /position 的 FloorKey / ManualFloor / Map.Key
// 必须都指向那一层 —— 前端按钮的 dataset.key 用的就是同一个 floorKey。
func TestManualFloorRoundTrip(t *testing.T) {
	for _, id := range []string{"rezervbase", "tarkovstreets", "factory4_day", "laboratory", "icebreaker"} {
		m, ok := mapstate.Maps()[id]
		if !ok {
			t.Fatalf("maps.json 里缺少 %s", id)
		}
		if len(m.Floors) < 2 {
			continue
		}
		withMapChoice(t, id)
		dir := t.TempDir()
		syncShot(t, dir, 0, 0, 0)
		mux := newPositionMux(dir)
		if got := getPosition(t, mux); got.ID != id {
			t.Fatalf("%s：手动选图没生效（ID=%q）", id, got.ID)
		}

		for _, f := range m.Floors {
			key := mapstate.FloorKey(f)
			rr := httptest.NewRecorder()
			mux.ServeHTTP(rr, httptest.NewRequest("POST", "/manual-floor?id="+key, nil))
			if rr.Code != http.StatusNoContent {
				t.Fatalf("%s：POST /manual-floor?id=%q 返回 %d（楼层标识不被接受）", id, key, rr.Code)
			}
			got := getPosition(t, mux)
			if got.ManualFloor != key {
				t.Errorf("%s：ManualFloor = %q，want %q", id, got.ManualFloor, key)
			}
			if got.FloorKey != key {
				t.Errorf("%s：FloorKey = %q，want %q", id, got.FloorKey, key)
			}
			if got.Map.Key != f.Key || got.Map.Group != f.Group {
				t.Errorf("%s：Map.Key/Group = %q/%q，want %q/%q",
					id, got.Map.Key, got.Map.Group, f.Key, f.Group)
			}
		}

		// 「自动」按钮（空 id）必须把手动楼层清掉，下一拍回到自动判层。
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, httptest.NewRequest("POST", "/manual-floor?id=", nil))
		if rr.Code != http.StatusNoContent {
			t.Fatalf("%s：清空手动楼层返回 %d", id, rr.Code)
		}
		if got := getPosition(t, mux); got.ManualFloor != "" {
			t.Errorf("%s：清空后 ManualFloor 仍为 %q", id, got.ManualFloor)
		}

		// 负控：底图路径（旧标识）不能再被当成合法楼层。
		if len(m.Floors) > 1 && m.Floors[0].Image == m.Floors[1].Image {
			rr := httptest.NewRecorder()
			mux.ServeHTTP(rr, httptest.NewRequest("POST", "/manual-floor?id="+m.Image, nil))
			if rr.Code != http.StatusBadRequest {
				t.Errorf("%s：裸底图路径 %q 仍被接受（HTTP %d），手动选层会落到第一层",
					id, m.Image, rr.Code)
			}
		}
	}
}

// TestFloorByNumberStillMatchesKey 锁住「按楼层号找层」这条没有被标识规则带坏：
// 标定样本写的是游戏楼层号（"1"/"-1"），必须仍然按 floor.Key 命中，不受 #key= 影响。
func TestFloorByNumberStillMatchesKey(t *testing.T) {
	for _, id := range []string{"rezervbase", "tarkovstreets"} {
		m := mapstate.Maps()[id]
		for _, s := range m.FloorSamples {
			got, ok := m.FloorByNumber(s.Key)
			if !ok {
				t.Fatalf("%s：FloorByNumber(%q) 失败", id, s.Key)
			}
			if got.Key != s.Key {
				t.Errorf("%s：FloorByNumber(%q) 查回 %q", id, s.Key, got.Key)
			}
			// 反过来：楼层号不是楼层标识，别把两者混成同一个字段。
			if mapstate.FloorKey(got) == s.Key {
				t.Errorf("%s：楼层标识退化成裸楼层号 %q（前端 floorKeyOf 对不上）", id, s.Key)
			}
		}
	}
}

// TestFrontendFloorKeyOfMatchesGo 是前后端标识规则的静态契约：
// web/app.js 的 floorKeyOf(f) 必须与 mapstate.FloorKey 同构。
// 两边分叉时按钮高亮与手动切层会静默错位，不会报错 —— 所以在这里挡。
func TestFrontendFloorKeyOfMatchesGo(t *testing.T) {
	// 本文件在 internal/server/ 下，所以这里是 ../../web/app.js（迁移前是 web/app.js）。
	src, err := os.ReadFile(filepath.Join("..", "..", "web", "app.js"))
	if err != nil {
		t.Fatalf("读不到 web/app.js：%v", err)
	}
	js := string(src)
	const decl = "function floorKeyOf("
	if n := strings.Count(js, decl); n != 1 {
		t.Fatalf("web/app.js 里 floorKeyOf 定义了 %d 次，必须只有一处", n)
	}
	start := strings.Index(js, decl)
	open := strings.Index(js[start:], "{")
	if open < 0 {
		t.Fatal("floorKeyOf 没有函数体")
	}
	depth, end := 0, -1
	for i := start + open; i < len(js); i++ {
		switch js[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				end = i
			}
		}
		if end >= 0 {
			break
		}
	}
	if end < 0 {
		t.Fatal("floorKeyOf 函数体没有闭合")
	}
	body := js[start : end+1]
	for _, need := range []string{"f.Image", "f.Key", "f.Group", "#key="} {
		if !strings.Contains(body, need) {
			t.Errorf("floorKeyOf 里缺少 %q —— 与后端 floorKey 不同构（%s）", need, body)
		}
	}
	// 负控：旧写法必须已经消失，否则说明改回来了但没删干净。
	if strings.Contains(js, "(f.Image || '') + (f.Group ? '#' + f.Group : '')") {
		t.Error("web/app.js 里还留着旧的 floorKeyOf 写法（只拼 Group，丢掉 Key）")
	}
}
