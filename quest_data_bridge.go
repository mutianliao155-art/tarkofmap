package main

// quest_data_bridge.go：根目录到 internal/quest 的薄桥接层（T09a）。
//
// 迁进 internal/quest 的是「纯数据与需求索引层」这一滩：
//   - 任务前置图（prereq.go）、后继解锁（unlock.go 与原 questlog.go 里的 questUnlock）、
//     FIR 判定表（taskfir.go）、任务物品清单（taskneeds.go）、物品需求画像（itemneeds.go）、
//     藏身处已建等级（hideoutlevels.go）与任务点位库（taskpoints.go）。
//
// 根目录只留两层东西：
//  1. 类型别名（不是新类型）：根目录尚未迁出的 phone 域文件与 14 份单测里的
//     `*taskPoint` / `*taskNeedItem` 字面量、复合字面量、字段访问一行都不用改，而且它们
//     读到的就是 quest 包那份表本身（不是拷贝）；
//  2. 同签名的转发函数：所有既有调用点（routes_task / questlog / tasksync / phone_* ）
//     保持原样，单个 commit 的 diff 才审得动。
//
// 唯一的形状变化是少数标识符从私有改成导出（describe → Describe、byTask → ByTask、
// hideoutOf → HideoutOf …），因为 Go 的跨包访问只能看见导出标识符。本单已把根目录
// 所有调用点与用例一并改成导出名。
//
// 依赖方向只有一个：root → internal/quest。本文件是**唯一**把 defaultAssetStore 与
// exeFolder 交给子包的地方（init 里注入），子包自己一个项目内包都不该 import 根包。
import (
	"tarkovmap/internal/quest"
)

func init() {
	// 为什么传函数而不是 exeFolder 的快照：根目录单测（useTempExeFolder / withTaskState）
	// 靠直接改 exeFolder 把数据与运行态文件指到临时目录，传字符串会在那一刹那失准。
	quest.SetAssetStore(defaultAssetStore)
	quest.SetAppDirProvider(func() string { return exeFolder })
}

// 类型别名：以下这些在根目录继续沿用旧名字。
type (
	questGraph       = quest.QuestGraph
	unlockIndex      = quest.UnlockIndex
	unlockTask       = quest.UnlockTask
	questUnlock      = quest.Unlock
	taskFIRFile      = quest.TaskFIRFile
	taskNeedItem     = quest.TaskNeedItem
	hideoutNeed      = quest.HideoutNeed
	taskNeedSet      = quest.TaskNeedSet
	taskNeedSnap     = quest.TaskNeedSnap
	itemNeeds        = quest.ItemNeeds
	itemNeedRow      = quest.ItemNeedRow
	hideoutLevelView = quest.HideoutLevelView
	taskPoints       = quest.TaskPoints
	taskPoint        = quest.TaskPoint
)

// ===== 前置图 =====

func loadQuestGraph(dir string) *questGraph { return quest.LoadQuestGraph(dir) }

func closePrereqs(g *questGraph, seeds, done, active map[string]bool) (added, unactivated []string) {
	return quest.ClosePrereqs(g, seeds, done, active)
}

func copyIDSet(in map[string]bool) map[string]bool { return quest.CopyIDSet(in) }

// ===== 后继解锁 =====

func loadUnlockIndex(dir string) *unlockIndex { return quest.LoadUnlockIndex(dir) }

// loadUnlockIndexRaw 给单测喂合成 JSON 用（绕开按路径走的缓存）。
func loadUnlockIndexRaw(raw []byte) *unlockIndex { return quest.LoadUnlockIndexRaw(raw) }

// ===== FIR 判定 =====

func loadTaskFIR() { quest.LoadTaskFIR() }

func needFIR(taskID, itemID string) bool { return quest.NeedFIR(taskID, itemID) }

// firForItem 没有任务要时第二返回值是 nil（接口的 `"tasks":null` 就靠它）。
func firForItem(itemID string) (bool, []string) { return quest.FIRForItem(itemID) }

func firTaskNames(itemID string, n int) []string { return quest.FIRTaskNames(itemID, n) }

// firMeta 是 /task-fir 不带 item 时的元信息（迁移前叫 firMeta，保持调用点不动）。
func firMeta() (tasks, pairs, items int) { return quest.FIRStats() }

// ===== 任务物品清单 =====

func loadTaskNeedIndex() { quest.LoadTaskNeedIndex() }

func taskNeedSnapshot() taskNeedSnap { return quest.TaskNeedSnapshot() }

func taskNeedByTask() map[string]map[string]*taskNeedItem { return quest.TaskNeedByTask() }

func taskNeedsOf(taskID, name string) taskNeedSet { return quest.TaskNeedsOf(taskID, name) }

func taskNeedsWithItems() []string { return quest.TaskNeedsWithItems() }

// ===== 物品需求画像 =====

func loadItemNeeds(dir string) *itemNeeds { return quest.LoadItemNeeds(dir) }

func loadItemNeedRows() []itemNeedRow { return quest.LoadItemNeedRows() }

// ===== 藏身处等级 =====

func loadHideoutLevels() map[string]int { return quest.LoadHideoutLevels() }

func saveHideoutLevels(in map[string]int) error { return quest.SaveHideoutLevels(in) }

func hideoutFilterOn(levels map[string]int) bool { return quest.HideoutFilterOn(levels) }

func builtLevel(levels map[string]int, station string) int { return quest.BuiltLevel(levels, station) }

func filterHideoutNeeds(needs []hideoutNeed, levels map[string]int) []hideoutNeed {
	return quest.FilterHideoutNeeds(needs, levels)
}

func hideoutStations() []string { return quest.HideoutStations() }

func hideoutLine(h hideoutNeed) string { return quest.HideoutLine(h) }

func applyHideoutLevels(rows []itemNeedRow, levels map[string]int) []itemNeedRow {
	return quest.ApplyHideoutLevels(rows, levels)
}

// ===== 任务点位库 =====

func loadTaskPoints() *taskPoints { return quest.LoadTaskPoints() }
