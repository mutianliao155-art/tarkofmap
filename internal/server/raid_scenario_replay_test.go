package server

// 战局场景端到端回放（清单 49）：「入局 → 同局切图 → 掉线重连 → 回菜单 → 下一局」。
//
// 与 internal/mapstate/raid_scenario_test.go 的分工：那边钉解析与投影（Raid / U/V /
// 朝向 / 楼层），这边钉**接口面**——同一份脱敏夹具推进真实会话目录
// （log_2026.12.14_10-00-00_1.3.5.1.48982/ 下的 application.log 与
// `2026.12.14_10-00-00_1.3.5.1.48982 output_000.log`）与模拟截图，逐阶段请求
// GET /position、GET /quest-events?apply=1、GET /tasks-selected：
//
//   - /position 的地图、阶段、本局起止时间、位置（U/V/朝向）与 FloorKey；
//   - 任务状态：T_A 由日志交任务进入 done、T_C 由接任务事件进入 ids、T_B 保持 ids；
//     回菜单与进下一局后状态完整保留，且同一批事件不会被重复触发。
//
// 夹具与截图全部在 t.TempDir() 里，任务数据 / 运行态文件走 useTempExeFolder ——
// 绝不读写仓库根的真实 tasks-selected.json、last-map.json（项目红线）。

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tarkovmap/internal/mapstate"
	"tarkovmap/internal/quest"
)

const (
	// 三个虚构任务 id：T_A 本局交掉、T_B 一直进行中、T_C 本局接到。
	scenarioTaskA = "aaaaaaaaaaaaaaaaaaaa0001"
	scenarioTaskB = "bbbbbbbbbbbbbbbbbbbb0002"
	scenarioTaskC = "cccccccccccccccccccc0003"

	// 会话目录与目录内两份日志的文件名（虚拟时间 + 虚构版本号）。
	scenarioLogDir  = "log_2026.12.14_10-00-00_1.3.5.1.48982"
	scenarioAppLog  = "2026.12.14_10-00-00_1.3.5.1.48982 application.log"
	scenarioOutLog  = "2026.12.14_10-00-00_1.3.5.1.48982 output_000.log"
	scenarioFixture = "raid_scenario"
)

// scenarioPosition 是 /position 回包里本用例关心的字段。
type scenarioPosition struct {
	Position    *mapstate.Position
	ID          string
	Phase       string
	Session     string
	Side        string
	FloorKey    string
	Raid        string
	RaidStarted int64
	RaidEnded   int64
	Map         mapstate.Map
}

// scenarioEvents 是 /quest-events?apply=1 回包里本用例关心的字段。
type scenarioEvents struct {
	Added    []scenarioEvent `json:"added"`
	Failed   []scenarioEvent `json:"failed"`
	Accepted []scenarioEvent `json:"accepted"`
	Changed  bool            `json:"changed"`
	Count    int             `json:"count"`
}

type scenarioEvent struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Time string `json:"time"`
}

// scenarioTasks 是 GET /tasks-selected 回包里本用例关心的字段。
type scenarioTasks struct {
	IDs  []string `json:"ids"`
	Done []string `json:"done"`
}

// scenarioRaidLog 是一份「逐阶段追加」的日志：夹具内容切好，按阶段写入。
type scenarioRaidLog struct {
	path  string
	lines []string
	wrote int
}

// appendUpTo 把夹具的第 wrote+1 行到第 n 行（1-based，含）追加到日志文件。
func (l *scenarioRaidLog) appendUpTo(t *testing.T, n int) {
	t.Helper()
	if n < l.wrote || n > len(l.lines) {
		t.Fatalf("追加区间 [%d, %d] 越界（夹具共 %d 行）", l.wrote+1, n, len(l.lines))
	}
	if n == l.wrote {
		return
	}
	body := strings.Join(l.lines[l.wrote:n], "\n") + "\n"
	file, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatalf("打开日志失败：%v", err)
	}
	defer file.Close()
	if _, err := file.WriteString(body); err != nil {
		t.Fatalf("追加日志失败：%v", err)
	}
	l.wrote = n
}

// TestRaidScenarioReplayEndToEnd 是本单的端到端判据。
func TestRaidScenarioReplayEndToEnd(t *testing.T) {
	T0 := time.Date(2026, 12, 14, 10, 0, 0, 0, time.Local)
	exeDir := useTempExeFolder(t)
	logsRoot := filepath.Join(exeDir, "Logs")
	shotDir := filepath.Join(exeDir, "shots")
	sessionDir := filepath.Join(logsRoot, scenarioLogDir)
	for _, dir := range []string{sessionDir, shotDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("建目录 %q 失败：%v", dir, err)
		}
	}

	// 运行态目录：mapstate 的 last-map.json 也要落临时目录，否则会写到包目录下
	//（go test 的工作目录就是 internal/server），那是污染。
	mapstate.SetAppDirProvider(func() string { return exeDir })
	mapstate.DefaultManager.ResetRememberedMap()
	mapstate.DefaultManager.ClearManualFloor()
	mapstate.DefaultManager.RestoreManualMap("", "")
	// 包级增量状态：战局尾巴、200ms 截图快照、截图目录索引、楼层防抖。
	resetScenarioState(t, shotDir)
	t.Cleanup(func() {
		resetScenarioState(t, shotDir)
		mapstate.DefaultManager.ResetRememberedMap()
		mapstate.DefaultManager.ClearManualFloor()
		mapstate.DefaultManager.RestoreManualMap("", "")
		mapstate.SetAppDirProvider(func() string { return "" })
	})

	// ---- 最小任务数据：T_A / T_B / T_C，无前置（前置补完成不该介入这条用例） ----
	writeJSON(t, filepath.Join(exeDir, "tasks.json"), map[string]any{
		"tasks": []any{
			map[string]any{"id": scenarioTaskA, "name": "虚构任务甲", "trader": "虚构商人"},
			map[string]any{"id": scenarioTaskB, "name": "虚构任务乙", "trader": "虚构商人"},
			map[string]any{"id": scenarioTaskC, "name": "虚构任务丙", "trader": "虚构商人"},
		},
	})
	writeJSON(t, filepath.Join(exeDir, "items.json"), map[string]any{
		"items":   map[string]any{},
		"barters": []any{},
		"crafts":  []any{},
	})
	// 初始进度：T_A、T_B 进行中，done 为空。
	writeJSON(t, filepath.Join(exeDir, "tasks-selected.json"), map[string]any{
		"ids":  []string{scenarioTaskA, scenarioTaskB},
		"done": []string{},
	})
	quest.ResetQuestGenCache()

	// ---- 日志夹具：application.log 按阶段追加；output_000.log 跟着推进 ----
	appLog := &scenarioRaidLog{
		path:  filepath.Join(sessionDir, scenarioAppLog),
		lines: readScenarioFixture(t, "application.txt", 16),
	}
	outLog := &scenarioRaidLog{
		path:  filepath.Join(sessionDir, scenarioOutLog),
		lines: readScenarioFixture(t, "output.txt", 5),
	}

	h := Handler(shotDir, logsRoot, nil, false)

	// 阶段 1：入局（海关），T0 开局。登录行先落盘，代次截止点才会落在 10:00:00。
	appLog.appendUpTo(t, 6)
	outLog.appendUpTo(t, 1)
	writeScenarioShot(t, shotDir, T0.Add(30*time.Second), 100, 0, 0,
		[4]float64{0, 0.74010, 0, 0.67249}, "海关-入局")
	pos := scenarioGetPosition(t, h)
	scenarioWantRaid(t, "阶段1 入局", pos, "bigmap", mapstate.PhaseRaid, T0, time.Time{})
	scenarioWantShot(t, "阶段1 入局", pos, "bigmap", 100, 0, 0, [4]float64{0, 0.74010, 0, 0.67249})
	if pos.Session != "Pve" || pos.Side != "pmc" {
		t.Errorf("阶段1 入局：Session/Side = %q/%q，want Pve/pmc", pos.Session, pos.Side)
	}
	if events := scenarioApplyEvents(t, h); len(events.Added)+len(events.Accepted)+len(events.Failed) != 0 {
		t.Errorf("阶段1 入局：此时日志里还没有任务事件，不该有任何结论：%+v", events)
	}
	scenarioWantTasks(t, h, "阶段1 入局", []string{scenarioTaskA, scenarioTaskB}, nil)

	// 阶段 2：同局转图（海关 → 森林）。T_A 在这一刻被交掉（output 里 type 12）。
	appLog.appendUpTo(t, 9)
	outLog.appendUpTo(t, 3)
	writeScenarioShot(t, shotDir, T0.Add(8*time.Minute+20*time.Second), -200, 0.5, -100,
		[4]float64{0, 0.38268, 0, 0.92388}, "森林-转图")
	pos = scenarioGetPosition(t, h)
	scenarioWantRaid(t, "阶段2 同局切图", pos, "woods", mapstate.PhaseRaid, T0, time.Time{})
	scenarioWantShot(t, "阶段2 同局切图", pos, "woods", -200, 0.5, -100, [4]float64{0, 0.38268, 0, 0.92388})
	events := scenarioApplyEvents(t, h)
	if len(events.Added) != 1 || events.Added[0].ID != scenarioTaskA {
		t.Fatalf("阶段2 同局切图：应只有 T_A 完成，实际 added=%+v", events.Added)
	}
	if events.Added[0].Kind != "done" {
		t.Errorf("阶段2 同局切图：T_A 的事件类型是 %q，want done", events.Added[0].Kind)
	}
	if events.Added[0].Time != "2026-12-14 10:08:20" {
		t.Errorf("阶段2 同局切图：T_A 事件时间 %q，want 2026-12-14 10:08:20", events.Added[0].Time)
	}
	scenarioWantTasks(t, h, "阶段2 同局切图", []string{scenarioTaskB}, []string{scenarioTaskA})

	// 阶段 3：掉线重连（森林，无 PrepareSelectedProfileLocally）。T_C 在这一刻接到。
	appLog.appendUpTo(t, 12)
	outLog.appendUpTo(t, 5)
	writeScenarioShot(t, shotDir, T0.Add(12*time.Minute+10*time.Second), -150, 1.2, -50,
		[4]float64{0, 0.70711, 0, 0.70711}, "森林-重连")
	pos = scenarioGetPosition(t, h)
	scenarioWantRaid(t, "阶段3 掉线重连", pos, "woods", mapstate.PhaseRaid, T0, time.Time{})
	scenarioWantShot(t, "阶段3 掉线重连", pos, "woods", -150, 1.2, -50, [4]float64{0, 0.70711, 0, 0.70711})
	events = scenarioApplyEvents(t, h)
	if len(events.Accepted) != 1 || events.Accepted[0].ID != scenarioTaskC {
		t.Fatalf("阶段3 掉线重连：应只有 T_C 被接取，实际 accepted=%+v", events.Accepted)
	}
	if len(events.Added)+len(events.Failed) != 0 {
		t.Errorf("阶段3 掉线重连：不该再有完成/失败结论：added=%+v failed=%+v", events.Added, events.Failed)
	}
	scenarioWantTasks(t, h, "阶段3 掉线重连", []string{scenarioTaskB, scenarioTaskC}, []string{scenarioTaskA})

	// 阶段 4：回菜单结算。地图与开局时间保留，结束时间落在 T0+20m。
	appLog.appendUpTo(t, 13)
	pos = scenarioGetPosition(t, h)
	scenarioWantRaid(t, "阶段4 回菜单", pos, "woods", mapstate.PhaseMenu, T0, T0.Add(20*time.Minute))
	// 回菜单不会把最后一张截图删掉：箭头仍停在重连那一刻的位置。
	scenarioWantShot(t, "阶段4 回菜单", pos, "woods", -150, 1.2, -50, [4]float64{0, 0.70711, 0, 0.70711})
	events = scenarioApplyEvents(t, h)
	if len(events.Added)+len(events.Accepted)+len(events.Failed) != 0 {
		t.Errorf("阶段4 回菜单：任务事件不该重复触发：%+v", events)
	}
	scenarioWantTasks(t, h, "阶段4 回菜单", []string{scenarioTaskB, scenarioTaskC}, []string{scenarioTaskA})

	// 阶段 5：新开下一局（储备站）。先放上一局的旧截图，再放本局三层的标定点。
	appLog.appendUpTo(t, 16)
	writeScenarioShot(t, shotDir, T0.Add(22*time.Minute), -75.87, -5.45, 60.45,
		[4]float64{0, 0.5, 0, 0.86603}, "储备站-上一局")
	newShot := writeScenarioShot(t, shotDir, T0.Add(25*time.Minute+20*time.Second), 155.44, 3.37, -157.78,
		[4]float64{0, 0.5, 0, 0.86603}, "储备站-三层")
	pos = scenarioGetPosition(t, h)
	scenarioWantRaid(t, "阶段5 下一局", pos, "rezervbase", mapstate.PhaseRaid, T0.Add(25*time.Minute), time.Time{})
	scenarioWantShot(t, "阶段5 下一局", pos, "rezervbase", 155.44, 3.37, -157.78, [4]float64{0, 0.5, 0, 0.86603})
	if pos.Position == nil || pos.Position.Name != newShot {
		t.Fatalf("阶段5 下一局：应选中本局的截图 %q，实际 %v", newShot, pos.Position)
	}
	if want := "maps/Reserve.svg#key=3"; pos.FloorKey != want {
		t.Errorf("阶段5 下一局：FloorKey = %q，want %q（三维判层要落到三层）", pos.FloorKey, want)
	}
	if pos.Map.Key != "3" {
		t.Errorf("阶段5 下一局：Map.Key = %q，want \"3\"", pos.Map.Key)
	}
	events = scenarioApplyEvents(t, h)
	if len(events.Added)+len(events.Accepted)+len(events.Failed) != 0 {
		t.Errorf("阶段5 下一局：换局不该重放上一局的任务事件：%+v", events)
	}
	scenarioWantTasks(t, h, "阶段5 下一局", []string{scenarioTaskB, scenarioTaskC}, []string{scenarioTaskA})
}

// TestRaidScenarioFixtureStaysSanitized 锁住夹具与截图目录的脱敏前提：
// 会话目录名/文件名是虚拟时间与虚构版本号，日志里没有本机路径。
func TestRaidScenarioFixtureStaysSanitized(t *testing.T) {
	if !strings.HasPrefix(scenarioLogDir, "log_2026.12.14_10-00-00_") {
		t.Fatalf("会话目录名必须是虚拟时间：%q", scenarioLogDir)
	}
	if !strings.Contains(scenarioOutLog, " output_000.log") {
		t.Fatalf("output 日志文件名必须是「<时间戳> output_000.log」：%q", scenarioOutLog)
	}
	for _, name := range []string{"application.txt", "output.txt"} {
		raw, err := os.ReadFile(filepath.Join("..", "mapstate", "testdata", scenarioFixture, name))
		if err != nil {
			t.Fatalf("读不到夹具 %s：%v", name, err)
		}
		for i, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
			if line == "" {
				continue
			}
			if strings.Contains(line, "\\") || strings.Contains(line, "C:/") ||
				strings.Contains(line, "/Users/") || strings.Contains(line, "AccountId:7492594") {
				t.Errorf("%s 第 %d 行含真实路径/账号：%q", name, i+1, line)
			}
		}
	}
}

// resetScenarioState 清掉战局场景用例依赖的全部包级增量状态。
func resetScenarioState(t *testing.T, shotDir string) {
	t.Helper()
	mapstate.ResetRaidTail()
	mapstate.ClearLatestShotCache()
	mapstate.DefaultShotIndex.Invalidate(shotDir)
	mapstate.DefaultManager.ResetFloorStabilizer()
	mapstate.DefaultManager.SetActive("", "")
}

// readScenarioFixture 读夹具并断行数（行数变了说明阶段划分失效）。
func readScenarioFixture(t *testing.T, name string, wantLines int) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "mapstate", "testdata", scenarioFixture, name))
	if err != nil {
		t.Fatalf("读不到夹具 %s：%v", name, err)
	}
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	text = strings.TrimSuffix(text, "\n")
	lines := strings.Split(text, "\n")
	if len(lines) != wantLines {
		t.Fatalf("夹具 %s 有 %d 行，want %d（阶段划分按行号写死）", name, len(lines), wantLines)
	}
	return lines
}

// writeScenarioShot 写一张真实格式的截图（文件名里的分钟与 mtime 一致）。
func writeScenarioShot(t *testing.T, dir string, when time.Time, x, y, z float64, quat [4]float64, tag string) string {
	t.Helper()
	name := fmt.Sprintf("%s_%g, %g, %g_%g, %g, %g, %g_%s.png",
		when.Format("2006-01-02[15-04]"), x, y, z, quat[0], quat[1], quat[2], quat[3], tag)
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("fixture"), 0o644); err != nil {
		t.Fatalf("写截图 %q 失败：%v", name, err)
	}
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatalf("改截图 mtime 失败：%v", err)
	}
	// 写完就作废 200ms 快照与目录索引：下一次 /position 必须看见这张新图。
	scenarioNextPoll(t, dir)
	return name
}

// scenarioNextPoll 模拟「下一次轮询」：清掉 200ms 截图快照与目录索引。
//
// 生产环境里两个 750ms 轮询者共用同一份 200ms 快照（shot.go 的 latestShotCacheTTL），
// 所以刚落盘的截图最多晚一拍出现；用例是连着发请求的，不清就会一直拿到上一阶段的图 ——
// 那正是「箭头停在上一张截图上」的现场，但不是本用例要判的东西。
func scenarioNextPoll(t *testing.T, shotDir string) {
	t.Helper()
	mapstate.ClearLatestShotCache()
	mapstate.DefaultShotIndex.Invalidate(shotDir)
}

// scenarioGetPosition 打一次 GET /position。
func scenarioGetPosition(t *testing.T, h http.Handler) scenarioPosition {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/position", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /position HTTP %d，body=%q", rec.Code, rec.Body.String())
	}
	var got scenarioPosition
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("GET /position 回包不是合法 JSON：%v，body=%q", err, rec.Body.String())
	}
	return got
}

// scenarioApplyEvents 打一次 GET /quest-events?apply=1（网页每 3 秒轮询的就是它）。
func scenarioApplyEvents(t *testing.T, h http.Handler) scenarioEvents {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/quest-events?apply=1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /quest-events?apply=1 HTTP %d，body=%q", rec.Code, rec.Body.String())
	}
	var got scenarioEvents
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("/quest-events 回包不是合法 JSON：%v，body=%q", err, rec.Body.String())
	}
	return got
}

// scenarioWantRaid 比对 /position 里的地图、阶段与本局起止时间。
func scenarioWantRaid(t *testing.T, stage string, got scenarioPosition, id, phase string, started, ended time.Time) {
	t.Helper()
	if got.ID != id {
		t.Errorf("%s：ID = %q，want %q", stage, got.ID, id)
	}
	if got.Phase != phase {
		t.Errorf("%s：Phase = %q，want %q", stage, got.Phase, phase)
	}
	if want := mapstate.UnixMilli(started); got.RaidStarted != want {
		t.Errorf("%s：RaidStarted = %d，want %d（%v）", stage, got.RaidStarted, want, started)
	}
	if want := mapstate.UnixMilli(ended); got.RaidEnded != want {
		t.Errorf("%s：RaidEnded = %d，want %d（%v）", stage, got.RaidEnded, want, ended)
	}
}

// scenarioWantShot 比对位置、投影与楼层：期望值直接由 maps.json 的投影系数重算，
// 所以数据重新生成后这条不会假红，但选错截图 / 换错图 / 判错层一定红。
func scenarioWantShot(t *testing.T, stage string, got scenarioPosition, id string, x, y, z float64, quat [4]float64) {
	t.Helper()
	m, ok := mapstate.Maps()[id]
	if !ok {
		t.Fatalf("maps.json 里缺少 %s", id)
	}
	if got.Position == nil {
		t.Fatalf("%s：/position 没给出位置", stage)
	}
	if got.Position.X != x || got.Position.Y != y || got.Position.Z != z {
		t.Errorf("%s：坐标 (%v, %v, %v)，want (%v, %v, %v)", stage,
			got.Position.X, got.Position.Y, got.Position.Z, x, y, z)
	}
	wantU := m.A*x + m.B*z + m.C
	wantV := m.D*x + m.E*z + m.F
	if math.Abs(got.Position.U-wantU) > 1e-9 {
		t.Errorf("%s：U = %v，want %v", stage, got.Position.U, wantU)
	}
	if math.Abs(got.Position.V-wantV) > 1e-9 {
		t.Errorf("%s：V = %v，want %v", stage, got.Position.V, wantV)
	}
	if wantU <= 0 || wantU >= 1 || wantV <= 0 || wantV >= 1 {
		t.Errorf("%s：期望的 U/V (%v, %v) 不在 (0,1) 内 —— 截图坐标与地图不匹配", stage, wantU, wantV)
	}
	wantAngle := scenarioAngle(m, quat)
	if math.Abs(got.Position.Angle-wantAngle) > 1e-9 {
		t.Errorf("%s：Angle = %v，want %v（四元数朝向）", stage, got.Position.Angle, wantAngle)
	}
	wantFloor := mapstate.FloorKey(m.FloorAt(y, x, z))
	if got.FloorKey != wantFloor {
		t.Errorf("%s：FloorKey = %q，want %q", stage, got.FloorKey, wantFloor)
	}
}

// scenarioAngle 由四元数算屏幕朝向（与 mapstate.ParsePosition 同一公式，独立写一遍）。
func scenarioAngle(m mapstate.Map, quat [4]float64) float64 {
	a, b, c, d := quat[0], quat[1], quat[2], quat[3]
	norm := math.Sqrt(a*a + b*b + c*c + d*d)
	a, b, c, d = a/norm, b/norm, c/norm, d/norm
	fx, fz := 2*(a*c+b*d), 1-2*(a*a+b*b)
	dx, dy := (m.A*fx+m.B*fz)*m.Width, (m.D*fx+m.E*fz)*m.Height
	return math.Atan2(dx, -dy) * 180 / math.Pi
}

// scenarioWantTasks 比对任务状态：ids / done 必须精确等于期望集合（顺序无关）。
func scenarioWantTasks(t *testing.T, h http.Handler, stage string, wantIDs, wantDone []string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/tasks-selected", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("%s：GET /tasks-selected HTTP %d，body=%q", stage, rec.Code, rec.Body.String())
	}
	var got scenarioTasks
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("%s：/tasks-selected 回包不是合法 JSON：%v，body=%q", stage, err, rec.Body.String())
	}
	if diff := scenarioSetDiff(wantIDs, got.IDs); diff != "" {
		t.Errorf("%s：ids = %v，want %v（%s）", stage, got.IDs, wantIDs, diff)
	}
	if diff := scenarioSetDiff(wantDone, got.Done); diff != "" {
		t.Errorf("%s：done = %v，want %v（%s）", stage, got.Done, wantDone, diff)
	}
}

// scenarioSetDiff 报告两个 id 集合的差异；完全一致返回空串。
func scenarioSetDiff(want, got []string) string {
	set := func(in []string) map[string]bool {
		out := make(map[string]bool, len(in))
		for _, id := range in {
			out[id] = true
		}
		return out
	}
	w, g := set(want), set(got)
	var missing, extra []string
	for id := range w {
		if !g[id] {
			missing = append(missing, id)
		}
	}
	for id := range g {
		if !w[id] {
			extra = append(extra, id)
		}
	}
	if len(missing) == 0 && len(extra) == 0 {
		return ""
	}
	return fmt.Sprintf("少了 %v，多了 %v", missing, extra)
}
