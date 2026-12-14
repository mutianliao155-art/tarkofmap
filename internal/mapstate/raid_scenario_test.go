package mapstate

// 战局场景回放（清单 49）：「入局 → 同局切图 → 掉线重连 → 回菜单 → 下一局」。
//
// 夹具 testdata/raid_scenario/application.log 是一份脱敏的 EFT 应用日志（虚拟时间
// 2026-12-14、虚构 24 位 hex id，不含真实用户名 / 路径 / IP / 账号 ID）。这里把它的
// 5 个阶段按行号分批追加进 t.TempDir() 下的**真实会话目录**
// （log_2026.12.14_10-00-00_1.3.5.1.48982/2026.12.14_10-00-00_1.3.5.1.48982 application.log），
// 每批之后走一遍生产链路：NewestApplicationLog → TailRaid（增量）与 ScanRaid（全量重扫），
// 再用模拟截图（文件名照真实格式：`2026-12-14[10-00]_x, y, z_a, b, c, d_标签.png`）
// 走 LatestWithTime 算 U/V / 朝向 / 楼层。
//
// 为什么判据是「两轮独立回放逐字段一致」而不是「跑一遍不报错」：这条链路全部依赖包级
// 增量状态（raidTail、200ms 截图快照、截图目录索引），漏一次 Reset 就会让第二轮继承
// 第一轮的进度与位置 —— 症状正是「重启后地图/箭头停在上一局」，界面上完全看不出区别。
// 两轮之间还要求 DetectRaid（增量）与 ScanRaid（全量重扫）一致，锁住「重启后重扫」
// 与「开着程序边玩边读」给出同一个答案。

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	// 会话目录名与目录内的日志文件名（全部是虚拟时间 + 虚构版本号）。
	raidScenarioDir    = "log_2026.12.14_10-00-00_1.3.5.1.48982"
	raidScenarioAppLog = "2026.12.14_10-00-00_1.3.5.1.48982 application.log"
	// raidScenarioT0 是基准时刻：夹具里 09:59:58 的 [Transit] 之后，10:00:00 的
	// GameRunned/GameStarted 才算「这一局开始」。
	raidScenarioT0Hour = 10
)

// raidScenarioStage 是一轮回放里某个阶段的结果快照（两轮之间逐字段比对用）。
type raidScenarioStage struct {
	name     string
	raid     Raid
	pos      *Position
	floorKey string
}

// raidScenarioWant 是一个阶段对 Raid 的期望值。
type raidScenarioWant struct {
	id, raid, side, session, phase string
	started, ended                 time.Time
}

// TestRaidScenarioReplay 是清单 49 的主用例：同一份脱敏夹具回放两轮，
// 五个阶段的地图识别 / 局内计时 / 坐标 / 朝向 / 楼层必须逐字段一致。
func TestRaidScenarioReplay(t *testing.T) {
	first := runRaidScenario(t)
	if len(first) != 5 {
		t.Fatalf("回放只产出 %d 个阶段，want 5", len(first))
	}
	wantNames := []string{"阶段1 入局", "阶段2 同局切图", "阶段3 掉线重连", "阶段4 回菜单", "阶段5 下一局"}
	for i, name := range wantNames {
		if first[i].name != name {
			t.Fatalf("第 %d 个阶段是 %q，want %q", i+1, first[i].name, name)
		}
	}

	second := runRaidScenario(t)
	compareRaidStages(t, first, second)
	t.Logf("两轮独立回放一致：%d 个阶段（%s）", len(first), strings.Join(wantNames, " → "))
}

// TestRaidScenarioFixtureIsSanitized 锁住夹具本身：行数、阶段标记、脱敏格式。
// 阶段划分是按行号写死的，夹具一改就必须同步改用例 —— 这条让它改的时候立刻红。
func TestRaidScenarioFixtureIsSanitized(t *testing.T) {
	lines := raidScenarioLines(t)
	marks := []struct {
		at   int // 1-based 行号
		want string
	}{
		{1, "Session mode: Pve"},
		{2, "TRACE-Matching profileStatus: Role: Usec"},
		{3, "[Transit] Flag:Common, RaidId:111111111111111111111111, Count:0, Locations:bigmap -> "},
		{4, "LocationLoaded"},
		{5, "GameRunned"},
		{6, "GameStarted"},
		{7, "[Transit] Flag:Common, RaidId:222222222222222222222222, Count:1, Locations:bigmap -> woods -> "},
		{10, "LocationLoaded"},
		{13, "PrepareSelectedProfileLocally ProfileId:000000000000000000000001 AccountId:1000001"},
		{14, "[Transit] Flag:Common, RaidId:333333333333333333333333, Count:0, Locations:rezervbase -> "},
		{16, "GameStarted"},
	}
	for _, mark := range marks {
		if !strings.Contains(lines[mark.at-1], mark.want) {
			t.Errorf("夹具第 %d 行应包含 %q，实际 %q", mark.at, mark.want, lines[mark.at-1])
		}
	}
	// 脱敏：每一行都必须以虚拟时间 2026-12-14 开头，且阶段 3（掉线重连）不许出现
	// PrepareSelectedProfileLocally —— 那行在日志里代表「回菜单」，出现就会把重连
	// 误判成新一局，本用例要验证的正是「没有它也不重置计时」。
	for i, line := range lines {
		if !strings.HasPrefix(line, "2026-12-14 ") {
			t.Errorf("夹具第 %d 行不是虚拟时间 2026-12-14：%q", i+1, line)
		}
		if strings.Contains(line, "\\") || strings.Contains(line, "C:") {
			t.Errorf("夹具第 %d 行出现了本机路径：%q", i+1, line)
		}
	}
	for _, line := range lines[9:12] {
		if strings.Contains(line, "PrepareSelectedProfileLocally") {
			t.Errorf("阶段 3（掉线重连）不该有 PrepareSelectedProfileLocally：%q", line)
		}
	}
	// 阶段 4 是唯一一条回菜单行。
	if n := strings.Count(strings.Join(lines, "\n"), "PrepareSelectedProfileLocally"); n != 1 {
		t.Errorf("application.log 里 PrepareSelectedProfileLocally 出现 %d 次，want 1", n)
	}
}

// TestRaidScenarioOutputFixtureLoginStamp 锁住 output.log 的第一行：
// 它是 QuestGenCheck 的「会话启动登录时刻」，缺了它 cutoff 会退成「现在」，
// 后续两条任务事件会整批被判成旧代（端到端用例 internal/server 就靠它）。
func TestRaidScenarioOutputFixtureLoginStamp(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "raid_scenario", "output.txt"))
	if err != nil {
		t.Fatalf("读不到 output.log：%v", err)
	}
	lines := splitLogLines(string(raw))
	if len(lines) != 5 {
		t.Fatalf("output.log 有 %d 行，want 5（2 条通知 + 2 条事件 JSON + 1 条登录行）", len(lines))
	}
	stamp, ok := LogStamp(lines[0])
	if !ok {
		t.Fatalf("output.log 第一行没有日志时间戳：%q", lines[0])
	}
	want := time.Date(2026, 12, 14, 10, 0, 0, 100*int(time.Millisecond), time.Local)
	if !stamp.Equal(want) {
		t.Fatalf("output.log 第一行时间戳是 %v，want %v（会话启动登录时刻必须是 10:00:00）", stamp, want)
	}
	if !strings.Contains(lines[0], "PrepareSelectedProfileLocally ProfileId:000000000000000000000001") {
		t.Fatalf("output.log 第一行应是登录行，实际 %q", lines[0])
	}
}

// TestRaidScenarioAngleConvention 钉住 quatScreenAngle 的约定本身：
// 它是「四元数 → 屏幕角度」的独立实现，主用例拿它比对 ParsePosition 的 Angle；
// 这里再用两条与 maps.json 数值无关的事实把约定固定住，免得两边一起错。
func TestRaidScenarioAngleConvention(t *testing.T) {
	woods := raidScenarioMaps(t)["woods"]
	// 90° 朝向（q=(0, 0.70711, 0, 0.70711)）：森林的投影 A<0、E>0，屏幕上正好 -90°。
	if got := quatScreenAngle(woods, 0, 0.70711, 0, 0.70711); math.Abs(got+90) > 1e-4 {
		t.Errorf("90° 朝向在森林上的屏幕角度是 %.6f，want -90", got)
	}
	// 单位四元数（朝正前方）：屏幕角度 0°（箭头不旋转，指向屏幕正上方）。
	if got := quatScreenAngle(woods, 1, 0, 0, 0); math.Abs(got) > 1e-4 {
		t.Errorf("单位四元数的屏幕角度是 %.6f，want 0", got)
	}
}

// runRaidScenario 完整回放一轮，返回五个阶段的结果快照。
func runRaidScenario(t *testing.T) []raidScenarioStage {
	t.Helper()
	T0 := time.Date(2026, 12, 14, raidScenarioT0Hour, 0, 0, 0, time.Local)
	lines := raidScenarioLines(t)
	maps := raidScenarioMaps(t)

	root := t.TempDir()
	shotDir := t.TempDir()
	appLog := filepath.Join(root, raidScenarioDir, raidScenarioAppLog)
	if err := os.MkdirAll(filepath.Dir(appLog), 0o755); err != nil {
		t.Fatalf("建会话目录失败：%v", err)
	}
	if err := os.WriteFile(appLog, nil, 0o644); err != nil {
		t.Fatalf("建会话日志失败：%v", err)
	}

	// 每轮前后都把包级增量状态清干净：不清的话第二轮会继承第一轮的 raidTail 与
	// 200ms 截图快照，断言就变成「靠上一轮的结果碰巧对上」。
	ResetRaidTail()
	ClearLatestShotCache()
	DefaultShotIndex.Invalidate(shotDir)
	t.Cleanup(func() {
		ResetRaidTail()
		ClearLatestShotCache()
		DefaultShotIndex.Invalidate(shotDir)
	})

	stages := make([]raidScenarioStage, 0, 5)

	// ---- 阶段 1：入局（海关），T0 开局 ----
	appendLogLines(t, appLog, lines[0:6])
	raid := detectAndFullScan(t, root, appLog)
	checkRaidWant(t, "阶段1 入局", raid, raidScenarioWant{
		id: "bigmap", raid: "111111111111111111111111", side: "pmc", session: "Pve",
		phase: PhaseRaid, started: T0,
	})
	customs := maps["bigmap"]
	quatCustoms := [4]float64{0, 0.74010, 0, 0.67249}
	writeRaidShot(t, shotDir, T0.Add(30*time.Second), 100, 0, 0, quatCustoms, "海关-入局")
	pos, at := raidScenarioShot(t, "阶段1 入局", shotDir, customs, raid.Since)
	if want := T0.Add(30 * time.Second); !at.Equal(want) {
		t.Errorf("阶段1 入局：截图 mtime 是 %v，want %v", at, want)
	}
	checkShotProjection(t, "阶段1 入局", pos, customs, 100, 0, 0, quatCustoms)
	if pos.U <= 0 || pos.U >= 1 || pos.V <= 0 || pos.V >= 1 {
		t.Errorf("阶段1 入局：海关上的 U/V 应在 (0,1) 内，实际 %.6f/%.6f", pos.U, pos.V)
	}
	stages = append(stages, raidScenarioStage{"阶段1 入局", raid, pos, FloorKey(customs.FloorAt(pos.Y, pos.X, pos.Z))})

	// ---- 阶段 2：同局转图（海关 → 森林），计时不重置 ----
	appendLogLines(t, appLog, lines[6:9])
	raid = detectAndFullScan(t, root, appLog)
	checkRaidWant(t, "阶段2 同局切图", raid, raidScenarioWant{
		id: "woods", raid: "222222222222222222222222", side: "pmc", session: "Pve",
		phase: PhaseRaid, started: T0,
	})
	woods := maps["woods"]
	quatWoods := [4]float64{0, 0.38268, 0, 0.92388}
	writeRaidShot(t, shotDir, T0.Add(8*time.Minute+20*time.Second), -200, 0.5, -100, quatWoods, "森林-转图")
	pos, _ = raidScenarioShot(t, "阶段2 同局切图", shotDir, woods, raid.Since)
	checkShotProjection(t, "阶段2 同局切图", pos, woods, -200, 0.5, -100, quatWoods)
	stages = append(stages, raidScenarioStage{"阶段2 同局切图", raid, pos, FloorKey(woods.FloorAt(pos.Y, pos.X, pos.Z))})

	// ---- 阶段 3：掉线重连（森林，无 PrepareSelectedProfileLocally），计时仍不重置 ----
	appendLogLines(t, appLog, lines[9:12])
	raid = detectAndFullScan(t, root, appLog)
	checkRaidWant(t, "阶段3 掉线重连", raid, raidScenarioWant{
		id: "woods", raid: "222222222222222222222222", side: "pmc", session: "Pve",
		phase: PhaseRaid, started: T0,
	})
	quatReconnect := [4]float64{0, 0.70711, 0, 0.70711}
	writeRaidShot(t, shotDir, T0.Add(12*time.Minute+10*time.Second), -150, 1.2, -50, quatReconnect, "森林-重连")
	pos, _ = raidScenarioShot(t, "阶段3 掉线重连", shotDir, woods, raid.Since)
	checkShotProjection(t, "阶段3 掉线重连", pos, woods, -150, 1.2, -50, quatReconnect)
	if math.Abs(pos.Angle+90) > 1e-6 {
		t.Errorf("阶段3 掉线重连：90° 朝向在森林上的角度应是 -90，实际 %.6f", pos.Angle)
	}
	stages = append(stages, raidScenarioStage{"阶段3 掉线重连", raid, pos, FloorKey(woods.FloorAt(pos.Y, pos.X, pos.Z))})

	// ---- 阶段 4：回菜单结算，地图与开始时间保留、结束时间落在 T0+20m ----
	appendLogLines(t, appLog, lines[12:13])
	raid = detectAndFullScan(t, root, appLog)
	checkRaidWant(t, "阶段4 回菜单", raid, raidScenarioWant{
		id: "woods", raid: "222222222222222222222222", side: "pmc", session: "Pve",
		phase: PhaseMenu, started: T0, ended: T0.Add(20 * time.Minute),
	})
	// 回菜单不会删掉截图目录里的最后一张图：箭头仍停在重连那一刻的位置。
	pos, _ = raidScenarioShot(t, "阶段4 回菜单", shotDir, woods, raid.Since)
	if pos == nil || pos.X != -150 {
		t.Fatalf("阶段4 回菜单：位置应停在阶段 3 那张（X=-150），实际 %s", posText(pos))
	}
	stages = append(stages, raidScenarioStage{"阶段4 回菜单", raid, pos, FloorKey(woods.FloorAt(pos.Y, pos.X, pos.Z))})

	// ---- 阶段 5：下一局（储备站三层），先放上一局的旧截图 ----
	appendLogLines(t, appLog, lines[13:16])
	raid = detectAndFullScan(t, root, appLog)
	checkRaidWant(t, "阶段5 下一局", raid, raidScenarioWant{
		id: "rezervbase", raid: "333333333333333333333333", side: "pmc", session: "Pve",
		phase: PhaseRaid, started: T0.Add(25 * time.Minute),
	})
	reserve := maps["rezervbase"]
	// 旧局（回菜单之前拍的）储备站截图：mtime 落在新局的 Started 之前。
	oldName := writeRaidShot(t, shotDir, T0.Add(22*time.Minute), -75.87, -5.45, 60.45, [4]float64{0, 0.5, 0, 0.86603}, "储备站-上一局")
	quatReserve := [4]float64{0, 0.5, 0, 0.86603}
	newName := writeRaidShot(t, shotDir, T0.Add(25*time.Minute+20*time.Second), 155.44, 3.37, -157.78, quatReserve, "储备站-三层")
	pos, _ = raidScenarioShot(t, "阶段5 下一局", shotDir, reserve, raid.Since)
	if pos == nil || pos.Name != newName {
		t.Fatalf("阶段5 下一局：应选中本局的 %q，实际 %s（旧截图 %q 没被 Started 挡住）",
			newName, posText(pos), oldName)
	}
	checkShotProjection(t, "阶段5 下一局", pos, reserve, 155.44, 3.37, -157.78, quatReserve)
	floor := reserve.FloorAt(pos.Y, pos.X, pos.Z)
	if got, want := FloorKey(floor), "maps/Reserve.svg#key=3"; got != want {
		t.Errorf("阶段5 下一局：三维判层得到 %q，want %q（标定点在储备站三层）", got, want)
	}
	// 负控：旧截图本身是**完全合法**的储备站截图（名字能解析、坐标可投影），
	// 它之所以没被选中，唯一的原因是 mtime 早于本局的 Started。
	// 少了这条，「只选中新截图」可能只是碰巧它排在后面 —— 判据会变成空转。
	if ParsePosition(oldName, reserve) == nil {
		t.Fatalf("旧储备站截图的名字应能解析出坐标（否则上面的过滤判据是空转）：%q", oldName)
	}
	oldInfo, err := os.Stat(filepath.Join(shotDir, oldName))
	if err != nil {
		t.Fatalf("旧截图不见了：%v", err)
	}
	if !oldInfo.ModTime().Before(raid.Started) {
		t.Fatalf("前置条件不成立：旧截图 mtime %v 应早于本局开局 %v", oldInfo.ModTime(), raid.Started)
	}
	// 负控：把 since 抬到两张之后（T0+26m），一张都不该拿到。过滤一旦失效，
	// 这里会拿回 mtime 最新的那张（也就是本局那张）—— 判据立刻红。
	if none, _, err := ScanLatestShot(shotDir, reserve, T0.Add(26*time.Minute)); err != nil || none != nil {
		t.Fatalf("T0+26m 之后不该有任何本局截图，实际 %s err=%v", posText(none), err)
	}
	// 快路径与全量扫描必须给出同一张（shot.go 的核心契约，这里在战局场景下再钉一次）。
	entries, err := os.ReadDir(shotDir)
	if err != nil {
		t.Fatalf("读截图目录失败：%v", err)
	}
	allPos, _, err := ScanLatestShotAll(entries, reserve, raid.Since)
	if err != nil {
		t.Fatalf("全量扫描失败：%v", err)
	}
	if allPos == nil || allPos.Name != pos.Name {
		t.Fatalf("全量扫描选中 %s，快路径选中 %s（两条路径必须一致）", posText(allPos), pos.Name)
	}
	stages = append(stages, raidScenarioStage{"阶段5 下一局", raid, pos, FloorKey(floor)})

	return stages
}

// raidScenarioLines 读夹具 application.log 并切成整行（行数写死在用例里）。
func raidScenarioLines(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "raid_scenario", "application.txt"))
	if err != nil {
		t.Fatalf("读不到夹具 application.log：%v", err)
	}
	lines := splitLogLines(string(raw))
	if len(lines) != 16 {
		t.Fatalf("夹具 application.log 有 %d 行，want 16（阶段划分按行号写死，改夹具必须同步改用例）", len(lines))
	}
	return lines
}

// splitLogLines 把日志文本切成整行，去掉行尾 CR 与末尾空行。
func splitLogLines(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.TrimSuffix(text, "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// raidScenarioMaps 读仓库根的 maps.json（与根包 init() 同一条加载方式），并注入包级
// 地图库 —— CanonicalMapID 要靠它才能把日志里的 bigmap / woods / rezervbase 认出来。
func raidScenarioMaps(t *testing.T) map[string]Map {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "maps.json"))
	if err != nil {
		t.Fatalf("读不到 maps.json：%v", err)
	}
	loaded, err := LoadMapsJSON(raw)
	if err != nil {
		t.Fatalf("maps.json 解析失败：%v", err)
	}
	SetMaps(loaded)
	return loaded
}

// detectAndFullScan 走一遍「增量读」与「整份重扫」，要求两者一致后返回结果。
func detectAndFullScan(t *testing.T, root, appLog string) Raid {
	t.Helper()
	got, err := DetectRaid(root)
	if err != nil {
		t.Fatalf("DetectRaid(%q) 失败：%v", root, err)
	}
	full, err := ScanRaid(appLog)
	if err != nil {
		t.Fatalf("ScanRaid(%q) 失败：%v", appLog, err)
	}
	if !sameRaidState(full, got) {
		t.Fatalf("增量读与整份重扫不一致：tail=%+v full=%+v", got, full)
	}
	return got
}

// checkRaidWant 逐字段比对战局状态。
func checkRaidWant(t *testing.T, stage string, got Raid, want raidScenarioWant) {
	t.Helper()
	if got.ID != want.id {
		t.Errorf("%s：地图 %q，want %q", stage, got.ID, want.id)
	}
	if got.Raid != want.raid {
		t.Errorf("%s：RaidId %q，want %q", stage, got.Raid, want.raid)
	}
	if got.Side != want.side {
		t.Errorf("%s：阵营 %q，want %q", stage, got.Side, want.side)
	}
	if got.Session != want.session {
		t.Errorf("%s：会话模式 %q，want %q", stage, got.Session, want.session)
	}
	if got.Phase != want.phase {
		t.Errorf("%s：阶段 %q，want %q", stage, got.Phase, want.phase)
	}
	if !got.Started.Equal(want.started) {
		t.Errorf("%s：开局时间 %v，want %v（转图 / 重连都不许重置计时）", stage, got.Started, want.started)
	}
	if !got.Ended.Equal(want.ended) {
		t.Errorf("%s：结束时间 %v，want %v", stage, got.Ended, want.ended)
	}
}

// raidScenarioShot 用当前截图目录算一次位置（先清 200ms 快照与目录索引，
// 否则会拿到上一阶段的结果 —— 那正是「箭头停在旧截图上」的现场）。
func raidScenarioShot(t *testing.T, stage, shotDir string, m Map, since time.Time) (*Position, time.Time) {
	t.Helper()
	ClearLatestShotCache()
	DefaultShotIndex.Invalidate(shotDir)
	pos, at, err := LatestWithTime(shotDir, m, since)
	if err != nil {
		t.Fatalf("%s：LatestWithTime 失败：%v", stage, err)
	}
	if pos == nil {
		t.Fatalf("%s：没取到位置（截图没被认出来，since=%v）", stage, since)
	}
	return pos, at
}

// checkShotProjection 比对截图解析出的坐标与朝向。
func checkShotProjection(t *testing.T, stage string, pos *Position, m Map, x, y, z float64, quat [4]float64) {
	t.Helper()
	if pos == nil {
		t.Fatalf("%s：没有位置", stage)
	}
	if pos.X != x || pos.Y != y || pos.Z != z {
		t.Errorf("%s：坐标是 (%.2f, %.2f, %.2f)，want (%.2f, %.2f, %.2f)", stage,
			pos.X, pos.Y, pos.Z, x, y, z)
	}
	want := quatScreenAngle(m, quat[0], quat[1], quat[2], quat[3])
	if math.Abs(pos.Angle-want) > 1e-9 {
		t.Errorf("%s：朝向 %.6f°，按四元数应为 %.6f°", stage, pos.Angle, want)
	}
}

// quatScreenAngle 独立算一遍「四元数朝向在屏幕上的角度」。
//
// 刻意不调 ParsePosition 反推：它同时算 U/V，拿它的输出证明它的输出等于自己。
// 公式与 ParsePosition 同构但分开写：q=(0,b,0,d) 时前向量是 (2bd, 1-2b²)，
// 投影到屏幕方向后角度 = atan2(dx, -dy)。约定本身由
// TestRaidScenarioAngleConvention 用两条与数据无关的事实钉住。
func quatScreenAngle(m Map, a, b, c, d float64) float64 {
	norm := math.Sqrt(a*a + b*b + c*c + d*d)
	if norm == 0 {
		return 0
	}
	a, b, c, d = a/norm, b/norm, c/norm, d/norm
	fx, fz := 2*(a*c+b*d), 1-2*(a*a+b*b)
	dx, dy := (m.A*fx+m.B*fz)*m.Width, (m.D*fx+m.E*fz)*m.Height
	return math.Atan2(dx, -dy) * 180 / math.Pi
}

// writeRaidShot 写一张真实格式的截图，文件名里的分钟与 mtime 一致（真实截图就是这样落盘的）。
func writeRaidShot(t *testing.T, dir string, when time.Time, x, y, z float64, quat [4]float64, tag string) string {
	t.Helper()
	name := fmt.Sprintf("%s_%g, %g, %g_%g, %g, %g, %g_%s.png",
		when.Format("2006-01-02[15-04]"), x, y, z, quat[0], quat[1], quat[2], quat[3], tag)
	writeShotFile(t, dir, name, when)
	return name
}

// compareRaidStages 逐字段比对两轮回放的结果。
func compareRaidStages(t *testing.T, first, second []raidScenarioStage) {
	t.Helper()
	if len(first) != len(second) {
		t.Fatalf("两轮阶段数不同：%d vs %d", len(first), len(second))
	}
	for i := range first {
		a, b := first[i], second[i]
		stage := fmt.Sprintf("第 %d 个阶段（%s）", i+1, a.name)
		if a.name != b.name {
			t.Errorf("%s：阶段名 %q vs %q", stage, a.name, b.name)
		}
		if a.raid.ID != b.raid.ID {
			t.Errorf("%s：地图 %q vs %q", stage, a.raid.ID, b.raid.ID)
		}
		if a.raid.Raid != b.raid.Raid {
			t.Errorf("%s：RaidId %q vs %q", stage, a.raid.Raid, b.raid.Raid)
		}
		if a.raid.Side != b.raid.Side {
			t.Errorf("%s：阵营 %q vs %q", stage, a.raid.Side, b.raid.Side)
		}
		if a.raid.Session != b.raid.Session {
			t.Errorf("%s：会话模式 %q vs %q", stage, a.raid.Session, b.raid.Session)
		}
		if a.raid.Phase != b.raid.Phase {
			t.Errorf("%s：阶段 %q vs %q", stage, a.raid.Phase, b.raid.Phase)
		}
		if !a.raid.Since.Equal(b.raid.Since) {
			t.Errorf("%s：Since %v vs %v", stage, a.raid.Since, b.raid.Since)
		}
		if !a.raid.Started.Equal(b.raid.Started) {
			t.Errorf("%s：Started %v vs %v", stage, a.raid.Started, b.raid.Started)
		}
		if !a.raid.Ended.Equal(b.raid.Ended) {
			t.Errorf("%s：Ended %v vs %v", stage, a.raid.Ended, b.raid.Ended)
		}
		if (a.pos == nil) != (b.pos == nil) {
			t.Errorf("%s：位置一边有一边没有（%s vs %s）", stage, posText(a.pos), posText(b.pos))
			continue
		}
		if a.pos == nil {
			continue
		}
		if a.pos.Name != b.pos.Name {
			t.Errorf("%s：选中的截图 %q vs %q", stage, a.pos.Name, b.pos.Name)
		}
		if a.pos.X != b.pos.X || a.pos.Y != b.pos.Y || a.pos.Z != b.pos.Z {
			t.Errorf("%s：坐标 (%v, %v, %v) vs (%v, %v, %v)", stage,
				a.pos.X, a.pos.Y, a.pos.Z, b.pos.X, b.pos.Y, b.pos.Z)
		}
		if a.pos.U != b.pos.U || a.pos.V != b.pos.V {
			t.Errorf("%s：U/V %v/%v vs %v/%v", stage, a.pos.U, a.pos.V, b.pos.U, b.pos.V)
		}
		if a.pos.Angle != b.pos.Angle {
			t.Errorf("%s：朝向 %v vs %v", stage, a.pos.Angle, b.pos.Angle)
		}
		if a.floorKey != b.floorKey {
			t.Errorf("%s：楼层标识 %q vs %q", stage, a.floorKey, b.floorKey)
		}
	}
}
