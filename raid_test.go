package main

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestNormalizeSide(t *testing.T) {
	cases := map[string]string{
		"Pmc": "pmc", "bear": "pmc", "USEC": "pmc",
		"Scav": "scav", "savage": "scav",
		"": "", "boss": "",
	}
	for in, want := range cases {
		if got := normalizeSide(in); got != want {
			t.Fatalf("normalizeSide(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestScanRaidSide(t *testing.T) {
	dir := t.TempDir()
	body := "" +
		"2026-11-19 20:00:00.000 +03:00|0.1|0|TRACE-NetworkGameCreate profileStatus: Side: Scav, Location: bigmap\n" +
		"2026-11-19 20:00:01.000 +03:00|0.1|0|scene preset path:maps/customs_preset.bundle rcid:customs.scenespreset.asset\n"
	path := filepath.Join(dir, "application.log")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := scanRaid(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "bigmap" || got.Side != "scav" {
		t.Fatalf("scanRaid = {ID:%q Side:%q}, want {bigmap scav}", got.ID, got.Side)
	}
}

func TestScanRaidSideFromMatching(t *testing.T) {
	dir := t.TempDir()
	body := "" +
		"2026-11-19 20:05:00.000 +03:00|0.1|0|TRACE-Matching profileStatus: Role: Bear, Location: woods\n" +
		"2026-11-19 20:05:02.000 +03:00|0.1|0|Got notification | UserMatchOver\n"
	path := filepath.Join(dir, "application.log")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := scanRaid(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Side != "" {
		t.Fatalf("after UserMatchOver side should reset, got %q", got.Side)
	}
}

// 增量读：同一份文件分三次追加，每次都只解析新行，状态要一路接得上。
// 这同时证明「开着程序边玩边读」和「重启后整份重扫」结果一致。
func TestTailRaidPhasesIncremental(t *testing.T) {
	raidTail = struct {
		sync.Mutex
		path   string
		offset int64
		rest   string
		state  raid
	}{}
	dir := t.TempDir()
	path := filepath.Join(dir, "application.log")
	appendLines := func(lines ...string) {
		file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if _, err := file.WriteString(strings.Join(lines, "\n") + "\n"); err != nil {
			t.Fatal(err)
		}
	}

	appendLines(
		"2026-11-30 23:13:17.800|1.3.5.1.48982|Info|application|Session mode: Pve",
		"2026-11-30 23:17:09.100|1.3.5.1.48982|Info|application|scene preset path:maps/customs_preset.bundle rcid:bigmap.scenespreset.asset",
		"2026-11-30 23:17:35.721|1.3.5.1.48982|Info|application|LocationLoaded:20.6 real:26.53 diff:5.93",
	)
	got, err := tailRaid(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "bigmap" || got.Session != "Pve" || got.Phase != phaseLoading {
		t.Fatalf("after preset: {ID:%q Session:%q Phase:%q}, want {bigmap Pve loading}",
			got.ID, got.Session, got.Phase)
	}

	appendLines(
		"2026-11-30 23:17:40.112|1.3.5.1.48982|Info|application|[Transit] Flag:Common, RaidId:6b0d9391d739d8cfc6050adc, Count:0, Locations:bigmap -> ",
		"2026-11-30 23:18:20.769|1.3.5.1.48982|Info|application|GameRunned:56.38(12.6) real:71.58(18.34) diff:15.2",
		"2026-11-30 23:18:20.769|1.3.5.1.48982|Info|application|GameStarted:56.38(0) real:71.58(0) diff:15.2",
	)
	got, err = tailRaid(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Phase != phaseRaid || got.Raid != "6b0d9391d739d8cfc6050adc" {
		t.Fatalf("after GameStarted: {Phase:%q Raid:%q}, want {raid 6b0d...}", got.Phase, got.Raid)
	}
	if got.Started.IsZero() {
		t.Fatal("Started should be set after GameStarted")
	}

	appendLines(
		"2026-11-30 23:41:10.315|1.3.5.1.48982|Info|application|PrepareSelectedProfileLocally ProfileId:670f22650dc91bbd690e2b0a AccountId:7492594",
	)
	got, err = tailRaid(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Phase != phaseMenu || got.Ended.IsZero() {
		t.Fatalf("after back to menu: {Phase:%q Ended:%v}, want {menu non-zero}", got.Phase, got.Ended)
	}
	if got.ID != "bigmap" {
		t.Fatalf("map should stay as last raid, got %q", got.ID)
	}

	// 整份重扫必须和增量读出一模一样的结果。
	full, err := scanRaid(path)
	if err != nil {
		t.Fatal(err)
	}
	if full.Phase != got.Phase || !full.Started.Equal(got.Started) || !full.Ended.Equal(got.Ended) {
		t.Fatalf("full scan diverged from incremental: full=%+v tail=%+v", full, got)
	}
}

// 登录时也会打 PrepareSelectedProfileLocally，不能把它当成「本局结束」。
func TestTailRaidMenuLineBeforeRaid(t *testing.T) {
	raidTail = struct {
		sync.Mutex
		path   string
		offset int64
		rest   string
		state  raid
	}{}
	dir := t.TempDir()
	path := filepath.Join(dir, "application.log")
	body := "" +
		"2026-11-30 23:13:17.800|1|Info|application|Session mode: Pve\n" +
		"2026-11-30 23:13:52.907|1|Info|application|PrepareSelectedProfileLocally ProfileId:670f22650dc91bbd690e2b0a AccountId:7492594\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := tailRaid(path)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Ended.IsZero() || got.Phase == phaseMenu {
		t.Fatalf("login-time profile line should not end a raid: %+v", got)
	}
}

// 连续多局：第一局 16:41 开局、16:52 回菜单，第二局 16:58 在森林开局。
// 新局必须按自己的 GameStarted 重新计时，上一局的 Ended 不能残留
// （等价于 v1.3.11 审查报告里的 TestAuditNextRaid）。
func TestApplyLogLineNextRaidResetsTiming(t *testing.T) {
	var r raid
	for _, line := range []string{
		"2026-11-14 16:40:00.000|[Transit] Flag:Common, RaidId:abcdef123, Count:0, Locations:bigmap -> ",
		"2026-11-14 16:41:00.000|GameStarted",
		"2026-11-14 16:52:00.000|PrepareSelectedProfileLocally",
		"2026-11-14 16:57:00.000|[Transit] Flag:Common, RaidId:facdef456, Count:0, Locations:woods -> ",
		"2026-11-14 16:58:00.000|GameStarted",
	} {
		r = applyLogLine(r, line)
	}
	want := time.Date(2026, 11, 14, 16, 58, 0, 0, time.Local)
	if r.ID != "woods" || r.Phase != phaseRaid || !r.Started.Equal(want) || !r.Ended.IsZero() {
		t.Fatalf("新局应从 16:58 开始且没有结束时间，实际地图 %s，阶段 %s，开始 %s，结束 %s",
			r.ID, r.Phase, r.Started, r.Ended)
	}
	if r.Raid != "facdef456" {
		t.Fatalf("新局 RaidId 应是 facdef456，实际 %q", r.Raid)
	}
}

// 同一局内的转图（[Transit] 换了地图和 RaidId，但没回菜单）不能重置本局计时。
func TestApplyLogLineTransitWithinRaidKeepsTiming(t *testing.T) {
	var r raid
	for _, line := range []string{
		"2026-11-14 16:40:00.000|[Transit] Flag:Common, RaidId:aaa111, Count:0, Locations:bigmap -> ",
		"2026-11-14 16:41:00.000|GameStarted",
		"2026-11-14 16:50:00.000|[Transit] Flag:Common, RaidId:bbb222, Count:0, Locations:bigmap -> woods -> ",
		"2026-11-14 16:50:30.000|GameStarted",
	} {
		r = applyLogLine(r, line)
	}
	want := time.Date(2026, 11, 14, 16, 41, 0, 0, time.Local)
	if r.ID != "woods" || r.Phase != phaseRaid || !r.Started.Equal(want) || !r.Ended.IsZero() {
		t.Fatalf("局内转图应保留 16:41 的开局时间，实际地图 %s，开始 %s，结束 %s", r.ID, r.Started, r.Ended)
	}
}

// 上一局回菜单后，新局只打了 scene preset（没有 [Transit]）也要清掉旧的结束时间。
func TestApplyLogLinePresetAfterMenuStartsNewRaid(t *testing.T) {
	var r raid
	for _, line := range []string{
		"2026-11-14 16:40:00.000|scene preset path:maps/customs_preset.bundle rcid:bigmap.scenespreset.asset",
		"2026-11-14 16:41:00.000|GameStarted",
		"2026-11-14 16:52:00.000|PrepareSelectedProfileLocally",
		"2026-11-14 16:57:00.000|scene preset path:maps/woods_preset.bundle rcid:woods.scenespreset.asset",
	} {
		r = applyLogLine(r, line)
	}
	if r.ID != "woods" || r.Phase != phaseLoading {
		t.Fatalf("新局加载阶段应为 woods/loading，实际 %s/%s", r.ID, r.Phase)
	}
	if !r.Started.IsZero() || !r.Ended.IsZero() {
		t.Fatalf("新局加载阶段不应带着上一局的起止时间：开始 %s，结束 %s", r.Started, r.Ended)
	}
	// 接着开局：计时从这条 GameStarted 起算，而不是沿用上一局的 16:41。
	r = applyLogLine(r, "2026-11-14 16:58:00.000|GameStarted")
	want := time.Date(2026, 11, 14, 16, 58, 0, 0, time.Local)
	if r.Phase != phaseRaid || !r.Started.Equal(want) || !r.Ended.IsZero() {
		t.Fatalf("新局开局应是 16:58/raid，实际 %s/%s（结束 %s）", r.Phase, r.Started, r.Ended)
	}
}

// 回菜单后紧跟的加载行（LocationLoaded）也要把上一局的结束时间清掉，
// 否则界面在 loading 阶段还挂着「上一局 xx:xx」。
func TestApplyLogLineLocationLoadedAfterMenuClearsEnded(t *testing.T) {
	var r raid
	for _, line := range []string{
		"2026-11-14 16:40:00.000|[Transit] Flag:Common, RaidId:aaa111, Count:0, Locations:bigmap -> ",
		"2026-11-14 16:41:00.000|GameStarted",
		"2026-11-14 16:52:00.000|PrepareSelectedProfileLocally",
		"2026-11-14 16:57:00.000|LocationLoaded:20.6 real:26.53 diff:5.93",
	} {
		r = applyLogLine(r, line)
	}
	if r.Phase != phaseLoading || !r.Ended.IsZero() || !r.Started.IsZero() || r.Raid != "" {
		t.Fatalf("新局加载阶段应清掉上一局的结束时间与 RaidId，实际 %+v", r)
	}
}

// 增量读与整份重扫在多局连续对战下必须一致：三次追加各覆盖一局的边界。
func TestTailRaidMultiRaidMatchesFullScan(t *testing.T) {
	resetRaidTail(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "application.log")
	batches := [][]string{
		{
			"2026-11-14 16:13:00.000|1|Info|application|Session mode: Pve",
			"2026-11-14 16:40:00.000|1|Info|application|[Transit] Flag:Common, RaidId:aaa111, Count:0, Locations:bigmap -> ",
			"2026-11-14 16:41:00.000|1|Info|application|GameStarted:56.38(0) real:71.58(0) diff:15.2",
		},
		{
			"2026-11-14 16:52:00.000|1|Info|application|PrepareSelectedProfileLocally ProfileId:670f22650dc91bbd690e2b0a",
			"2026-11-14 16:57:00.000|1|Info|application|[Transit] Flag:Common, RaidId:bbb222, Count:0, Locations:woods -> ",
			"2026-11-14 16:58:00.000|1|Info|application|GameRunned:56.38(12.6) real:71.58(18.34) diff:15.2",
			"2026-11-14 16:58:00.000|1|Info|application|GameStarted:56.38(0) real:71.58(0) diff:15.2",
		},
		{
			"2026-11-14 17:20:00.000|1|Info|application|PrepareSelectedProfileLocally ProfileId:670f22650dc91bbd690e2b0a",
		},
	}
	var got raid
	for i, lines := range batches {
		appendLogLines(t, path, lines)
		state, err := tailRaid(path)
		if err != nil {
			t.Fatal(err)
		}
		got = state
		full, err := scanRaid(path)
		if err != nil {
			t.Fatal(err)
		}
		if !sameRaidState(full, got) {
			t.Fatalf("第 %d 次追加后增量与全量不一致：full=%+v tail=%+v", i+1, full, got)
		}
	}
	wantStart := time.Date(2026, 11, 14, 16, 58, 0, 0, time.Local)
	wantEnd := time.Date(2026, 11, 14, 17, 20, 0, 0, time.Local)
	if got.Phase != phaseMenu || got.ID != "woods" || !got.Started.Equal(wantStart) || !got.Ended.Equal(wantEnd) {
		t.Fatalf("第二局应是 woods/16:58 → 17:20/menu，实际 %+v", got)
	}
	if got.Session != "Pve" || got.Raid != "bbb222" {
		t.Fatalf("跨局应保留会话模式、RaidId 属于第二局，实际 Session=%q Raid=%q", got.Session, got.Raid)
	}
}

// resetRaidTail 清掉增量读的全局状态，测试之间不能互相看见对方的进度。
func resetRaidTail(t *testing.T) {
	t.Helper()
	raidTail = struct {
		sync.Mutex
		path   string
		offset int64
		rest   string
		state  raid
	}{}
}

// appendLogLines 往日志尾部追加若干整行。
func appendLogLines(t *testing.T, path string, lines []string) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString(strings.Join(lines, "\n") + "\n"); err != nil {
		t.Fatal(err)
	}
}

// sameRaidState 逐字段比较两份战局状态（时间用 Equal，避免单调时钟位不同）。
func sameRaidState(a, b raid) bool {
	return a.ID == b.ID && a.Raid == b.Raid && a.Side == b.Side &&
		a.Phase == b.Phase && a.Session == b.Session &&
		a.Since.Equal(b.Since) && a.Started.Equal(b.Started) && a.Ended.Equal(b.Ended)
}

// 半行（还没写换行）不能吃掉：下一次追加要接上。
func TestTailRaidPartialLine(t *testing.T) {
	raidTail = struct {
		sync.Mutex
		path   string
		offset int64
		rest   string
		state  raid
	}{}
	dir := t.TempDir()
	path := filepath.Join(dir, "application.log")
	if err := os.WriteFile(path, []byte("2026-11-30 23:13:17.800|1|Info|application|Session mo"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := tailRaid(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Session != "" {
		t.Fatalf("half line should not be parsed yet, got %q", got.Session)
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString("de: Pvp\n"); err != nil {
		t.Fatal(err)
	}
	file.Close()
	got, err = tailRaid(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Session != "Pvp" {
		t.Fatalf("session = %q, want Pvp (half line should be joined)", got.Session)
	}
}
