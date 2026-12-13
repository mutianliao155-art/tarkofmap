package quest

// 任务日志同步的测试：用真实日志回放，断言「交任务能被认出来、奖励能翻成中文名」。
// 真实日志不在仓库里，靠 TARKOV_LOGS 指定；没设就跳过（和 taskscan_live_test.go 一个套路）。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFakeLog(t *testing.T, dir, name, body string) string {
	t.Helper()
	session := filepath.Join(dir, "log_2026.12.01_13-10-00_1.3.5.1.48982")
	if err := os.MkdirAll(session, 0o755); err != nil {
		t.Fatal(err)
	}
	// 真实日志文件名是 "<时间戳> output_000.log"，别用裸 output_000.log 测，会漏掉前缀处理。
	path := filepath.Join(session, "2026.12.01_13-10-00_1.3.5.1.48982 "+name)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

const sampleOutput = `[2026-12-01 13:10:05.100][INFO] Got notification | ChatMessageReceived
[2026-12-01 13:10:05.101][INFO] {"type":12,"text":"quest started","params":{"templateId":"59689fbd86f7740d137ebfc4 successMessageText 5c0647fdd443bc2504c2d371 0","items":[{"_tpl":"574eb85c245977648157eec3"},{"_tpl":"5696686a4bdc2da3298b456a"}]}}
[2026-11-30 23:41:08.219][INFO] Got notification | ChatMessageReceived
[2026-11-30 23:41:08.220][INFO] {"type":10,"text":"quest started","params":{"l10n":"66631489acf8442f8b05319f description 5c0647fdd443bc2504c2d371 0"}}
[2026-11-30 23:50:00.100][INFO] Got notification | ChatMessageReceived
[2026-11-30 23:50:00.101][INFO] {"type":10,"params":{"templateId":"5c0bbaa886f7746941031d82 failMessageText 5c0647fdd443bc2504c2d371 0"}}
`

func TestParseQuestLines(t *testing.T) {
	events := parseQuestLines(nil, sampleOutput)
	// 三段分别是：交任务（type 12 successMessageText）、接任务（description）、失败（failMessageText）。
	// v1.2.64 起 description 算「接到任务」，不再丢弃 —— 旧版断言「description 不算」是那个 bug 本身。
	if len(events) != 3 {
		t.Fatalf("想要 3 条事件（完成 + 接取 + 失败），拿到 %d 条: %+v", len(events), events)
	}
	done := events[0]
	if done.ID != "59689fbd86f7740d137ebfc4" || done.Kind != questDone {
		t.Fatalf("第一条应是完成事件: %+v", done)
	}
	if done.Time != "2026-12-01 13:10:05" {
		t.Fatalf("时间没取对: %q", done.Time)
	}
	if len(done.Items) != 2 || done.Items[0] != "574eb85c245977648157eec3" {
		t.Fatalf("奖励物品没抓对: %+v", done.Items)
	}
	if events[1].Kind != questAccept || events[1].ID != "66631489acf8442f8b05319f" {
		t.Fatalf("第二条应是接取事件（description）: %+v", events[1])
	}
	if events[2].Kind != questFail || events[2].ID != "5c0bbaa886f7746941031d82" {
		t.Fatalf("第三条应是失败事件: %+v", events[2])
	}
}

func TestTailQuestLogIncremental(t *testing.T) {
	dir := t.TempDir()
	path := writeFakeLog(t, dir, "output_000.log", "")
	questTail.path, questTail.offset, questTail.rest = "", 0, ""

	first := sampleOutput[:strings.Index(sampleOutput, "[2026-11-30 23:50")]
	if err := os.WriteFile(path, []byte(first), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := tailQuestLog(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("第一段应有 2 条事件（完成 + 接取），拿到 %d: %+v", len(got), got)
	}
	if again, _ := tailQuestLog(path); len(again) != 0 {
		t.Fatalf("没新增内容时不该再产生事件: %+v", again)
	}
	rest := sampleOutput[strings.Index(sampleOutput, "[2026-11-30 23:50"):]
	if err := os.WriteFile(path, []byte(first+rest), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err = tailQuestLog(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Kind != questFail {
		t.Fatalf("追加段应只解析出 1 条失败事件，拿到: %+v", got)
	}
}

func TestQuestLogFilesFindsOutput(t *testing.T) {
	dir := t.TempDir()
	writeFakeLog(t, dir, "output_000.log", sampleOutput)
	writeFakeLog(t, dir, "application_000.log", "no quest here")
	files := questLogFiles(dir)
	if len(files) != 1 || !strings.HasSuffix(filepath.Base(files[0]), "output_000.log") {
		t.Fatalf("应只挑 output_*.log，拿到: %v", files)
	}
}

func TestDedupeQuestEvents(t *testing.T) {
	in := []QuestEvent{
		{ID: "a", Kind: questDone},
		{ID: "a", Kind: questDone, Time: "later"},
		{ID: "a", Kind: questFail},
	}
	out := dedupeQuestEvents(in)
	if len(out) != 2 {
		t.Fatalf("同一任务的同类事件应合并，拿到 %d: %+v", len(out), out)
	}
	if out[0].Time != "later" {
		t.Fatalf("应保留最新一条: %+v", out[0])
	}
}

// 真实日志回放：TARKOV_LOGS 指向 D:\Battlestate Games\Logs。
func TestScanRealQuestLogs(t *testing.T) {
	root := os.Getenv("TARKOV_LOGS")
	if root == "" {
		t.Skip("需要 TARKOV_LOGS 才回放真实日志")
	}
	events := scanQuestLogs(root)
	if len(events) == 0 {
		t.Fatalf("%s 里没解析出任务事件", root)
	}
	done, fail := 0, 0
	withItems := 0
	for _, ev := range events {
		switch ev.Kind {
		case questDone:
			done++
		case questFail:
			fail++
		}
		if len(ev.Items) > 0 {
			withItems++
		}
	}
	t.Logf("合计：事件 %d 条（完成 %d / 失败 %d），其中 %d 条带奖励物品", len(events), done, fail, withItems)
	for i, ev := range events {
		if i >= 5 {
			break
		}
		t.Logf("  %s %s %s trader=%s items=%v", ev.Time, ev.Kind, ev.ID, ev.Trader, ev.Items)
	}
}

// 全量读和增量读必须给出一致的结果（和 raid.go 的 TestTailRaidPhasesIncremental 同一个思路）。
func TestQuestTailMatchesFullScan(t *testing.T) {
	root := os.Getenv("TARKOV_LOGS")
	if root == "" {
		t.Skip("需要 TARKOV_LOGS 才回放真实日志")
	}
	files := questLogFiles(root)
	full := dedupeQuestEvents(scanQuestLogsLimit(root, len(files)))
	questTail.path, questTail.offset, questTail.rest = "", 0, ""
	var inc []QuestEvent
	// 只比最新一个会话目录：那是轮询真正盯的文件，更早的会话目录本来就不该被翻出来。
	for _, path := range files {
		got, err := tailQuestLog(path)
		if err != nil {
			t.Fatal(err)
		}
		inc = append(inc, got...)
	}
	inc = dedupeQuestEvents(inc)
	if len(inc) != len(full) {
		t.Fatalf("增量 %d 条 vs 全量 %d 条，不一致", len(inc), len(full))
	}
	for i := range full {
		if full[i].ID != inc[i].ID || full[i].Kind != inc[i].Kind {
			t.Fatalf("第 %d 条不一致：全量 %+v / 增量 %+v", i, full[i], inc[i])
		}
	}
}

// 预热只「认」不「改」：历史 **完成 / 失败** 记录全部记成已应用，启动后第一轮轮询不会把
// 别的存档、别的赛季的任务写进 done（v1.1.2 实测踩过：done 29 → 71）。
//
// 接任务（accept）是**故意例外**：它只往「进行中」的 ids 里加、加了靠 active 判重，
// 天然幂等，所以不标 seen —— 否则「重启前刚接的任务」永远补不进来
// （实测 2026.12.06 13:50 接了 8 个任务，旧版把 description 全丢了，重启后靠这条路补回）。
func TestQuestStartupScanDoesNotApply(t *testing.T) {
	dir := t.TempDir()
	// 运行态目录也指到临时目录：QuestStartupScan 会先对一次代次账（QuestGenCheck），
	// 首次启用会在 AppDir() 下写 quest-gen.json —— 绝不能落到仓库根目录。
	withQuestExeFolder(t, "")
	writeFakeLog(t, dir, "output_000.log", sampleOutput)
	questApplied.Lock()
	questApplied.seen = map[string]bool{}
	questApplied.Unlock()
	questTail.path, questTail.offset, questTail.rest = "", 0, ""

	QuestStartupScan(dir)
	questApplied.Lock()
	seen := len(questApplied.seen)
	questApplied.Unlock()
	if seen != 2 {
		t.Fatalf("预热应把「完成 + 失败」2 条记成已应用（接取不标 seen），实际 %d", seen)
	}
	var fresh []string
	for _, ev := range QuestEvents(dir) {
		if !questAppliedSnapshot(ev.ID + "|" + ev.Kind) {
			fresh = append(fresh, ev.ID+"|"+ev.Kind)
		}
	}
	if len(fresh) != 1 || fresh[0] != "66631489acf8442f8b05319f|"+questAccept {
		t.Fatalf("预热后只该剩那 1 条接任务未应用，实际 %v", fresh)
	}
}

func questAppliedSnapshot(key string) bool {
	questApplied.Lock()
	defer questApplied.Unlock()
	return questApplied.seen[key]
}

// 轮询只看最新一个会话目录：上一局（更早的目录）的交任务记录不能被反复翻出来。
func TestQuestPollOnlyNewestDir(t *testing.T) {
	root := t.TempDir()
	old := filepath.Join(root, "log_2026.11.30_23-13-06_1.3.5.1.48982")
	newer := filepath.Join(root, "log_2026.12.01_22-00-00_1.3.5.1.48982")
	for _, dir := range []string{old, newer} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	body := sampleOutput[:strings.Index(sampleOutput, "[2026-11-30 23:50")]
	if err := os.WriteFile(filepath.Join(old, "old output_000.log"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(newer, "new output_000.log"), []byte("nothing\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	files := questLogFiles(root)
	if len(files) != 1 || !strings.HasSuffix(filepath.Base(files[0]), "new output_000.log") {
		t.Fatalf("轮询应只看最新会话目录，拿到: %v", files)
	}
}
