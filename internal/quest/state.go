package quest

// state.go —— 任务进度（tasks-selected.json）的读写与串行化。
//
// 迁移说明（T09b）：本文件是原根目录 main.go 的 taskIDs / selectedTasksPath / taskState /
// filterTaskIDs / storyIDs / filterStoryIDs / loadTaskState，加上 tasksync.go 的 taskStateMu /
// mutateTaskState / saveTaskState / backupSelectedTasks / keysOf 合并而成。语义逐字保留：
//
//   - 三张账本表（sources / gens / at）读出来一定非 nil —— 老文件没有这几段，
//     而任何一处 `state.Sources[id] = …` 的裸赋值都会 panic（后台截图同步在 goroutine 里，
//     panic 直接带走整个进程）。空 map 不会污染文件：字段都带 omitempty。
//   - 大写键兼容（IDs / Done / Story / StoryDone）：旧版本写的就是大写开头。
//   - 写盘先 .bak 备份、再 fsutil.WriteFileAtomic（唯一临时名 + rename）。
//
// 目录来源走 AppDir()（根包注入 exeFolder）：空串时退回相对文件名，
// 与迁移前 exeFolder == "" 完全一致 —— 绝不隐式读进程工作目录之外的路径。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"tarkovmap/internal/fsutil"
)

// taskIDPattern 是任务 id 的闸门：24 位小写十六进制（BSG 的模板 id）。
var taskIDPattern = regexp.MustCompile(`^[0-9a-f]{24}$`)

// storyIDPattern 是剧情章节目录的闸门：story.json 里的小写短名。
var storyIDPattern = regexp.MustCompile(`^[a-z0-9-]{2,40}$`)

const selectedTasksFile = "tasks-selected.json"

// taskStateKeepBak 是保留的 .bak 份数（备份是兜底手段，不能无限堆）。
const taskStateKeepBak = 5

// SelectedTasksPath 返回进度文件路径：程序目录优先，取不到就是相对文件名。
func SelectedTasksPath() string {
	if dir := AppDir(); dir != "" {
		return filepath.Join(dir, selectedTasksFile)
	}
	return selectedTasksFile
}

// TaskState 是任务勾选状态：ids = 进行中，done = 已完成。
type TaskState struct {
	IDs       []string `json:"ids"`
	Done      []string `json:"done"`
	Story     []string `json:"story,omitempty"`
	StoryDone []string `json:"storyDone,omitempty"`

	// Version 是单调递增的状态版本号（清单 04）。三件事靠它：
	//   - 前端保存时带上自己看到的 Version（baseVersion），后端借此认出「我这份界面是旧的」；
	//   - 轮询带回更旧的版本时前端直接忽略，不再把新勾的覆盖回去；
	//   - 冲突合并后把新的 Version 回给前端，一次往返就对齐。
	// 老文件没有这个键 → 读成 0，写回去时还是 0（omitempty）直到下一次有效写盘。
	Version int64 `json:"version,omitempty"`

	// 下面三样是 v1.1.69 起的「来源 / 代次」账本，老文件里没有，读到 nil 就当空。
	//   Sources：这个 id 是谁写进来的（manual / shot / log / prereq）
	//   Gens：这个 id 属于第几代（-1 = 说不清，清理旧代时不碰）
	//   At：写进来那一刻的日志时间，和 quest-gen.json 的 cutoff 直接字符串比大小
	Sources map[string]string `json:"sources,omitempty"`
	Gens    map[string]int    `json:"gens,omitempty"`
	At      map[string]string `json:"at,omitempty"`
}

// FilterTaskIDs 只留合法的 24 位任务 id；空输入给空切片不是 nil
// （页面拿到 null 会在 .length 上炸）。
func FilterTaskIDs(in []string) []string {
	ids := []string{}
	for _, id := range in {
		if taskIDPattern.MatchString(id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// FilterStoryIDs 只留合法的剧情章节 id；空输入给空切片。
func FilterStoryIDs(in []string) []string {
	ids := []string{}
	for _, id := range in {
		if storyIDPattern.MatchString(id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// LoadTaskState 读任务状态：ids = 进行中，done = 已完成。旧文件只有 ids 也能正常读。
//
// 三张账本表（sources / gens / at）在这里就初始化成空 map，**不留 nil**：
// 老文件里没有这几段，读出来是 nil map，任何一处 `state.Sources[id] = …` 的裸赋值
// 都会 panic（后台截图同步就在 goroutine 里，panic 直接带走整个进程）。
// 空 map 不会污染文件：字段都带 omitempty，空 map 序列化时整段省略，
// 所以「老文件读进来再写出去」的字节形状和以前一样。
func LoadTaskState() TaskState {
	state := TaskState{
		IDs:     []string{},
		Done:    []string{},
		Sources: map[string]string{},
		Gens:    map[string]int{},
		At:      map[string]string{},
	}
	data, err := os.ReadFile(SelectedTasksPath())
	if err != nil || !json.Valid(data) {
		return state
	}
	var stored map[string]json.RawMessage
	if json.Unmarshal(data, &stored) != nil {
		return state
	}
	for _, key := range []string{"ids", "IDs"} {
		var raw []string
		if value, ok := stored[key]; ok && json.Unmarshal(value, &raw) == nil {
			state.IDs = append(state.IDs, raw...)
		}
	}
	for _, key := range []string{"done", "Done"} {
		var raw []string
		if value, ok := stored[key]; ok && json.Unmarshal(value, &raw) == nil {
			state.Done = append(state.Done, raw...)
		}
	}
	for _, key := range []string{"story", "Story"} {
		var raw []string
		if value, ok := stored[key]; ok && json.Unmarshal(value, &raw) == nil {
			state.Story = append(state.Story, raw...)
		}
	}
	for _, key := range []string{"storyDone", "StoryDone"} {
		var raw []string
		if value, ok := stored[key]; ok && json.Unmarshal(value, &raw) == nil {
			state.StoryDone = append(state.StoryDone, raw...)
		}
	}
	state.IDs = FilterTaskIDs(state.IDs)
	state.Done = FilterTaskIDs(state.Done)
	state.Story = FilterStoryIDs(state.Story)
	state.StoryDone = FilterStoryIDs(state.StoryDone)
	// 版本号：老文件没有这个键就保持 0（不破坏任何既有文件的读取）。
	// 只认数字；写成字符串、负数、坏 JSON 都当 0，绝不让一个坏字段把整份进度丢掉。
	for _, key := range []string{"version", "Version"} {
		var raw int64
		if value, ok := stored[key]; ok && json.Unmarshal(value, &raw) == nil && raw > 0 {
			state.Version = raw
			break
		}
	}
	// 账本：老文件里没有这几段，读不到就留上面建好的空 map（表示「来源不明」）。
	if value, ok := stored["sources"]; ok {
		var m map[string]string
		if json.Unmarshal(value, &m) == nil && m != nil {
			state.Sources = m
		}
	}
	if value, ok := stored["gens"]; ok {
		var m map[string]int
		if json.Unmarshal(value, &m) == nil && m != nil {
			state.Gens = m
		}
	}
	if value, ok := stored["at"]; ok {
		var m map[string]string
		if json.Unmarshal(value, &m) == nil && m != nil {
			state.At = m
		}
	}
	return state
}

// taskStateMu 串行化 tasks-selected.json 的「读 → 改 → 写」。
//
// 这个文件有 5 个写者：网页 POST /tasks-selected、POST /close-prereqs、日志同步
// （parseQuestApply）、代次清理（QuestGenCheck）、后台截图同步（applyShot）。
// 它们各自 load → 改 → save，交错执行时后写的人会用**自己那份旧快照**把前一个人的
// 结论整份盖掉（实测：网页刚勾的任务被后台截图同步的旧状态冲回去）。
// 锁只保护这一份内存状态，**不要**在持锁区间里调 LoadTaskState 之外的会再加锁的东西。
var taskStateMu sync.Mutex

// MutateTaskState 在持锁区间里完成 load → fn → save，是上面 5 个写者的唯一入口。
//
// fn 拿到的是**当前文件的最新状态**（每次都在锁内重新读），返回 changed=false 表示
// 这次什么都没改，不写盘（省掉一次备份 + 一次 rename），**也不递增 Version**。
// changed=true 时这里统一 state.Version++ 再落盘 —— 版本号的递增只有这一处，
// 别的写者（日志同步 / 截图同步 / 代次清理 / 前置补全）都不许自己动它。
// fn 里绝对不能再去调 MutateTaskState / 任何持 taskStateMu 的函数 —— 那是自己等自己。
// 已知的嵌套关系：QuestSyncApply 先调 QuestGenCheck 再调 parseQuestApply，两者是
// **先后**两次独立的短锁段，不是嵌套，所以不会死锁；以后改这里要重新确认这一点。
func MutateTaskState(fn func(*TaskState) (bool, error)) error {
	taskStateMu.Lock()
	defer taskStateMu.Unlock()
	state := LoadTaskState()
	changed, err := fn(&state)
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}
	// 只有真正写盘才递增版本号：changed=false 的「什么都没改」不能把版本号推上去，
	// 否则前端会因为版本变了而白重画一次、冲突合并也会被推导成一个不存在的并发写者。
	// 递增发生在锁内、写盘之前，所以 5 个写者的每次有效写盘拿到的版本号严格两两不同。
	state.Version++
	return SaveTaskState(state)
}

// SaveTaskState 先备份现有文件再覆盖写，写坏了还能从 .bak 手工恢复。
// 写本体走 fsutil.WriteFileAtomic（唯一临时名 + rename）：直接 WriteFile 只截断不清空，
// 进程要是写到一半被关掉/断电，这个文件就剩半截 JSON，进度会整份读不出来；而手写固定名
// `path + ".tmp"` 会让并发的两个写者互相截断对方的内容（见 fsutil/atomicfile.go 的说明）。
//
// 调用方必须已经持有 taskStateMu（走 MutateTaskState 就是持锁的）。
func SaveTaskState(state TaskState) error {
	backupSelectedTasks()
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(SelectedTasksPath(), data)
}

// backupSelectedTasks 把当前文件复制成 tasks-selected.json.<时间戳>.bak，只留最近几份。
func backupSelectedTasks() {
	src := SelectedTasksPath()
	data, err := os.ReadFile(src)
	if err != nil {
		return
	}
	stamp := time.Now().Format("20060102-150405")
	// 备份失败只记一行警告：备份是兜底手段，不能因为它写不出去就中断本次保存 ——
	// 那样等于「为了留退路，把正事也停了」。更早的 .bak 还在，真写坏了照样能手工恢复。
	if err := os.WriteFile(src+"."+stamp+".bak", data, 0o644); err != nil {
		fsutil.AppLogf("warn: tasks-selected 备份写失败（%s），本次保存继续：%v", filepath.Base(src), err)
	}

	entries, err := os.ReadDir(filepath.Dir(src))
	if err != nil {
		return
	}
	base := filepath.Base(src) + "."
	var baks []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, base) && strings.HasSuffix(name, ".bak") {
			baks = append(baks, name)
		}
	}
	if len(baks) <= taskStateKeepBak {
		return
	}
	sort.Strings(baks)
	for _, name := range baks[:len(baks)-taskStateKeepBak] {
		_ = os.Remove(filepath.Join(filepath.Dir(src), name))
	}
}

// KeysOf 把 id 集合转成排好序的切片，保证写回的文件稳定可比对。
func KeysOf(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
