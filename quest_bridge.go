package main

// quest_bridge.go：根目录到 internal/quest 的薄桥接层（T09b）。
//
// 这一次迁进 internal/quest 的是任务域的最后一块：任务状态持久化（state.go）、
// 代次与来源账本（questgen.go）、任务日志增量同步（questlog.go）、任务界面 OCR 匹配
// （taskscan.go）、全扫自动化（taskscan_all.go + wheel_*.go）与后台截图同步（tasksync.go）。
//
// 根目录只留三层东西：
//  1. init() 里的两个注入：任务进度变更的失效通知（notifyStateMutated）、
//     官方商人 id 对照表（updater.TraderNames）—— 子包不能 import 根目录 / updater，
//     只能由这里交进去。数据加载器与程序目录的注入仍在 quest_data_bridge.go（T09a）。
//  2. 类型别名与常量：taskState / questEvent / scanMatch / scanReply / allScanReply，
//     srcManual / srcShot / srcLog / srcPrereq，genUnknown —— 根目录尚未迁出的
//     phone 域文件（phone_board.go / phone_judge.go / phone_picks.go / phone_snap.go）与
//     15 份单测里的 struct 字面量、字段访问一行都不用改。
//  3. 同签名的薄转发函数。所有既有调用点（routes_task.go / main.go / automation_bridge.go /
//     phone_*.go / ocr_bridge.go / 测试）保持原样，单个 commit 的 diff 才审得动。
//
// 依赖方向只有一个：root → internal/quest。子包对根目录零依赖。

import (
	"time"

	"tarkovmap/internal/quest"
)

func init() {
	// 任务进度 / 代次账本被改写后的失效通知：迁移前 questlog.go 与 tasksync.go 直接调
	// 根目录的 notifyStateMutated()，现在子包只喊 quest.notifyStateMutated()，由这里接上。
	quest.SetOnStateMutated(notifyStateMutated)
	// 官方商人 id → 中文名：迁移前 questlog.go 查的是 updater_bridge.go 的 traderNames。
	// 传函数而不是 map 快照：与其余 provider 同一个理由（测试可随时替换）。
	quest.SetTraderNamesProvider(func() map[string]string { return traderNames })
}

// 类型别名：以下这些在根目录继续沿用旧名字。
type (
	taskState    = quest.TaskState
	questEvent   = quest.QuestEvent
	scanMatch    = quest.ScanMatch
	scanReply    = quest.ScanReply
	allScanReply = quest.AllScanReply
)

// 来源 / 代次常量：文件与日志里的短串，名字保持迁移前的小写写法。
const (
	srcManual = quest.SrcManual
	srcShot   = quest.SrcShot
	srcLog    = quest.SrcLog
	srcPrereq = quest.SrcPrereq

	genUnknown = quest.GenUnknown
)

// runeLen 按字符数算长度。ocr_bridge.go 的 ocrRowScore、phone_board.go / phone_snap.go
// 与 phone_opt_test.go / phone_snap_unit_test.go 都在调它 —— 子包实现，这里只转发。
func runeLen(s string) int { return quest.RuneLen(s) }

// ===== 任务状态（tasks-selected.json）=====

func selectedTasksPath() string { return quest.SelectedTasksPath() }

func filterTaskIDs(in []string) []string { return quest.FilterTaskIDs(in) }

func filterStoryIDs(in []string) []string { return quest.FilterStoryIDs(in) }

func loadTaskState() taskState { return quest.LoadTaskState() }

func mutateTaskState(fn func(*taskState) (bool, error)) error { return quest.MutateTaskState(fn) }

func saveTaskState(state taskState) error { return quest.SaveTaskState(state) }

func keysOf(m map[string]bool) []string { return quest.KeysOf(m) }

// ===== 代次与来源账本 =====

func questCurrentGen() int { return quest.QuestCurrentGen() }

func questNowStamp() string { return quest.QuestNowStamp() }

func markSource(state *taskState, id, src, gen string) { quest.MarkSource(state, id, src, gen) }

// ===== 日志同步 =====

func loadQuestLibrary(dir string) *quest.QuestLibrary { return quest.LoadQuestLibrary(dir) }

func questEvents(root string) []questEvent { return quest.QuestEvents(root) }

func questSyncApply(root string) quest.QuestSyncResult { return quest.QuestSyncApply(root) }

func questStartupScan(root string) { quest.QuestStartupScan(root) }

// limitedPath 只留路径最后一段：/quest-events 的回包要带「哪一份日志」。
// 迁移前它长在根目录 questlog.go 底部，现在实现跟日志层一起进了子包。
func limitedPath(p string) string { return quest.LimitedPath(p) }

// ===== OCR 扫描 / 全扫 / 截图同步 =====

func taskNames(dir string) []string { return quest.TaskNames(dir) }

func scanShot(path string, names []string, timeout time.Duration) ([]scanMatch, []string, int, error) {
	return quest.ScanShot(path, names, timeout)
}

func runAllTaskScan(folder, dir string) { quest.RunAllTaskScan(folder, dir) }

func startTaskSync(folder, exeDir string) { quest.StartTaskSync(folder, exeDir) }
