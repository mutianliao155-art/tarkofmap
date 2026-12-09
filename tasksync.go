package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// 截图目录里的任务界面截图会自动识别并写回 tasks-selected.json：
// 不切游戏窗口、不模拟按键，只等游戏自己把 PNG 落到截图目录。
// 阈值故意定得高一点：局内场景截图里几乎不可能命中 3 个以上任务名，
// 宁可不处理，也不要因为一张风景图把进度写错。

const (
	taskSyncInterval = 5 * time.Second
	taskSyncFreshFor = 10 * time.Minute // 只处理最近 10 分钟内的新截图
	taskSyncMinMatch = 3                // 至少命中 3 个任务名才认为是任务界面
	taskSyncKeepBak  = 5                // 保留最近 5 份备份
	// 单张图最多看这么久，超了就跳过，不能让一张图把整条扫描线堵死。
	taskSyncShotBudget = 90 * time.Second
)

// taskSync 是截图监视线程和 HTTP 处理器之间共享的小状态。
var taskSync = struct {
	mu      sync.Mutex
	seen    map[string]bool
	lastAt  time.Time
	lastMsg string
	applied int
}{seen: map[string]bool{}}

// startTaskSync 启动后台扫描：启动那一刻目录里已有的 PNG 全部记为「已读」，
// 这样打开程序不会把历史截图重新扫一遍、也不会把旧进度再写一次。
func startTaskSync(folder, exeDir string) {
	go func() {
		entries, err := os.ReadDir(folder)
		if err == nil {
			for _, e := range entries {
				if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".png") {
					taskSync.seen[e.Name()] = true
				}
			}
		}
		logEvent("task sync: watching %q (%d existing)", folder, len(taskSync.seen))

		ticker := time.NewTicker(taskSyncInterval)
		defer ticker.Stop()
		// 每分钟打一行心跳，把「扫描线还活着吗、这一分钟看到几张新图」写清楚：
		// 以前扫描线程一旦悄悄停掉，日志里只有 alive，看不出是扫描死了还是没图。
		ticks, seenFresh := 0, 0
		for range ticker.C {
			f, _ := syncNewShots(folder, exeDir)
			ticks++
			seenFresh += f
			if ticks%12 == 0 {
				// 指纹里只放「期间新图张数」：有图就会变，立即写；没图说明扫描线闲着，
				// 每 5 分钟一行就够。原来无条件每分钟一行，实测占了 app.log 一半以上（1001/1986）。
				fp := "fresh=" + itoa(seenFresh)
				logEventWhenChanged("task-sync-beat", fp, heartbeatQuietEvery,
					"task sync: 心跳 %d 轮，期间新图 %d 张", ticks, seenFresh)
			}
		}
	}()
}

// syncNewShots 找出还没处理过、且足够新的 PNG，按时间从旧到新逐张处理。
// 返回这一轮看到的待处理张数与实际处理张数，给心跳日志用。
func syncNewShots(folder, exeDir string) (freshCount, doneCount int) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		// 这个循环 5 秒一轮：目录一直不可用（外接盘拔了/路径删了）会让同一句话刷屏。
		// 错误文本作为指纹 —— 首次失败立即写，错误变了立即写，同样的错误 5 分钟一行。
		logEventWhenChanged("task-sync-readerr", err.Error(), heartbeatQuietEvery,
			"task sync: 读截图目录失败: %v", err)
		return 0, 0
	}
	cutoff := time.Now().Add(-taskSyncFreshFor)
	type shot struct {
		name string
		at   time.Time
	}
	var fresh []shot
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".png") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		taskSync.mu.Lock()
		seen := taskSync.seen[e.Name()]
		taskSync.mu.Unlock()
		if seen {
			continue
		}
		if info.ModTime().Before(cutoff) {
			// 太老的图不处理，但记下来，免得每 5 秒再判一次。
			taskSync.mu.Lock()
			taskSync.seen[e.Name()] = true
			taskSync.mu.Unlock()
			continue
		}
		fresh = append(fresh, shot{e.Name(), info.ModTime()})
	}
	sort.Slice(fresh, func(i, j int) bool { return fresh[i].at.Before(fresh[j].at) })
	for _, s := range fresh {
		doneCount++
		logEvent("task sync: 开始处理 %s（待处理 %d 张）", s.name, len(fresh))
		taskSync.mu.Lock()
		taskSync.seen[s.name] = true
		taskSync.mu.Unlock()
		// 每张图单独跑、并且带一个上限：只要有一张卡住（OCR 起 powershell 就会被
		// 卡住，见 taskscan.go 的 runOcr），整个扫描循环就再也不会往下走，
		// 表现成「截了图但程序一点反应都没有」。recover 也要有：goroutine 里
		// panic 会直接把整个进程带走。
		done := make(chan struct{})
		go func(name string) {
			defer close(done)
			defer func() {
				if r := recover(); r != nil {
					logEvent("task sync: %s 处理出错: %v", name, r)
				}
			}()
			applyShot(filepath.Join(folder, name), exeDir)
		}(s.name)
		select {
		case <-done:
		case <-time.After(taskSyncShotBudget):
			logEvent("task sync: %s 超过 %s 还没看完，先跳过（后面的截图照常处理）", s.name, taskSyncShotBudget)
			setTaskSyncMsg(s.name + " 处理超时，已跳过")
		}
	}
	return len(fresh), doneCount
}

// applyShot 识别一张截图；认出来是任务界面就合并进 tasks-selected.json。
func applyShot(path, exeDir string) {
	names, byName := taskNameIndex(exeDir)
	if len(names) == 0 {
		// 这里以前是静默 return，结果「截图了没反应」时完全看不出是任务列表没读到。
		logEvent("task sync: %s 读不到任务列表（目录 %s），跳过", filepath.Base(path), exeDir)
		return
	}
	logEvent("task sync: %s 任务名 %d 个，开始 OCR", filepath.Base(path), len(names))
	matches, _, _, err := scanShot(path, names, 25*time.Second)
	if err != nil {
		setTaskSyncMsg("识别失败：" + filepath.Base(path) + " · " + firstLine(err.Error()))
		logEvent("task sync: %s 识别失败: %s", filepath.Base(path), firstLine(err.Error()))
		return
	}
	if len(matches) < taskSyncMinMatch {
		// 不是任务界面（局内场景图）或者任务太少，不写。
		// 这里必须留日志：以前是静默跳过，用户看到「截图了没反应」时根本查不出是这一条。
		setTaskSyncMsg(filepath.Base(path) + " · 只认出 " + itoa(len(matches)) + " 个任务，没写")
		logEvent("task sync: %s matches=%d 少于 %d 个，跳过", filepath.Base(path), len(matches), taskSyncMinMatch)
		return
	}
	// 前置链：能接到这个任务，说明它前面那一串必然已经做完了。这里往前推到底。
	//
	// 认错章节的风险已经由 taskscan.go 的 digitsAgree 挡掉了（名字里的编号必须完全
	// 一致，否则当没认出来）。这里剩下 dist>0 的命中只是「-」被读成「一」这种标点
	// 差异，任务身份是准的，所以也要当推前置的证据。以前只让 dist=0 参与，
	// 结果「化学品 - 3」是靠放大才认出（dist=1），一直没能把「化学品 - 2」推成完成。
	graph := loadQuestGraph(exeDir)
	// 截图认出来的记成 shot：转生清理旧代时同样保留 —— 那是玩家当下这一屏的真实状态。
	shotAt := questNowStamp()
	shotGen := questCurrentGen()

	// 整段「读 → 改 → 写」都在 taskStateMu 里：后台截图同步是 5 个写者之一，
	// 以前它拿着一份可能已经过期的快照 save，会把网页刚勾的进度整份盖回去。
	added, finished := 0, 0
	var prereqAdded []string
	weak := map[string]bool{}
	err = mutateTaskState(func(state *taskState) (bool, error) {
		ids := map[string]bool{}
		for _, id := range state.IDs {
			ids[id] = true
		}
		done := map[string]bool{}
		for _, id := range state.Done {
			done[id] = true
		}
		added, finished = 0, 0
		for _, m := range matches {
			cands := byName[m.Name]
			if len(cands) == 0 {
				continue
			}
			// 有几个任务同名（例如 PVP/PVE 两版，或「新起点」这种章节复用），
			// 截图只给名字，所以先认当前状态里已经记着的那个；都没有才全都写。
			for _, id := range pickTaskIDs(cands, done, ids, m.Status == "done") {
				if m.Status == "done" {
					if !done[id] {
						finished++
					}
					done[id] = true
					delete(ids, id)
					continue
				}
				if done[id] {
					continue // 已经标过完成的不回退成进行中
				}
				if !ids[id] {
					added++
				}
				ids[id] = true
			}
		}
		seeds := map[string]bool{}
		for _, m := range matches {
			for _, id := range pickTaskIDs(byName[m.Name], done, ids, m.Status == "done") {
				seeds[id] = true
				if m.Dist > 0 {
					weak[id] = true
				}
			}
		}
		prereqAdded, _ = closePrereqs(graph, seeds, done, ids)
		if len(seeds) > 0 {
			logEvent("task sync: %s 证据 %s → 补前置 %d 个", filepath.Base(path), graph.describe(keysOf(seeds), 6), len(prereqAdded))
		}
		for id := range done {
			// 已经完成的任务不该还挂在「进行中」。
			delete(ids, id)
		}
		if added == 0 && finished == 0 && len(prereqAdded) == 0 {
			return false, nil
		}
		state.IDs = keysOf(ids)
		state.Done = keysOf(done)
		for _, m := range matches {
			for _, id := range pickTaskIDs(byName[m.Name], done, ids, m.Status == "done") {
				// 走 markSourceForce：它会先把 Sources / Gens / At 三张表初始化好。
				// 以前这里是裸赋值 `state.Sources[id] = srcShot`，老文件（还没有来源账本）
				// 读出来是 nil map，这一行在后台 goroutine 里直接 panic，把整个进程带走 ——
				// 而且 applyShot 外面虽然有 recover，panic 前那一刻的进度已经丢了。
				markSourceForce(state, id, srcShot, shotAt)
				state.Gens[id] = shotGen
			}
		}
		for _, id := range prereqAdded {
			markSource(state, id, srcPrereq, shotAt)
			state.Gens[id] = shotGen
		}
		return true, nil
	})
	if err != nil {
		setTaskSyncMsg("保存失败：" + firstLine(err.Error()))
		return
	}
	if added == 0 && finished == 0 && len(prereqAdded) == 0 {
		// 这条以前也静默：图认出来了、但进度没有任何变化（同一张图反复截、
		// 任务早已记过），用户和排查的人都看不到「它其实处理过了」。
		setTaskSyncMsg(filepath.Base(path) + " · 认出 " + itoa(len(matches)) + " 个，无变化")
		logEvent("task sync: %s matches=%d added=0 finished=0 prereq=0 无变化", filepath.Base(path), len(matches))
		return
	}
	// 走到这里说明任务进度真的变了（上面那条「无变化」的早退已经 return 了）。
	// 手机面板的「本局任务」整份数据都建在这份状态上，3 秒缓存必须立刻作废 ——
	// 不然截图同步已经把任务写进去了，手机上还要再等几秒才显示。
	invalidatePhoneBoardCache()
	taskSync.mu.Lock()
	taskSync.applied++
	taskSync.mu.Unlock()
	msg := filepath.Base(path) + " · 新接 " + itoa(added) + " · 完成 " + itoa(finished)
	if len(prereqAdded) > 0 {
		msg += " · 补前置 " + itoa(len(prereqAdded))
	}
	setTaskSyncMsg(msg)
	logEvent("task sync: %s matches=%d added=%d finished=%d prereq=%d weak=%d",
		filepath.Base(path), len(matches), added, finished, len(prereqAdded), len(weak))
	if len(prereqAdded) > 0 {
		logEvent("task sync: 前置补完成 %s", graph.describe(prereqAdded, 8))
	}
}

func setTaskSyncMsg(msg string) {
	taskSync.mu.Lock()
	taskSync.lastMsg = msg
	taskSync.lastAt = time.Now()
	taskSync.mu.Unlock()
}

// taskLevelByID / taskLevelByName 与保护它们的 taskLevelMu 都定义在 taskscan.go：
// 扫描线程（bestNameIn）与截图同步（pickTaskIDs）读的是同一份索引。

// pickTaskIDs 在「同名任务」的候选里挑出这次该更新的**一个** id。
//
// 以前这里首次见到就把所有同名 id 全写进去：游戏里只显示一个「新起点」，
// 程序里却多出 3 个进行中；主界面任务列表跟游戏对不上、新增数量也虚高。
// 截图只给名字，所以现在按下面顺序只挑一个：
//  1. 已经在进行中的（同一页反复扫到时保持稳定）；
//  2. 截图显示「进行中」：不在已完成里、等级最低的那个（链式任务当前段）；
//  3. 截图显示「已完成」：等级最低的那个（最早那段最可能刚做完）。
func pickTaskIDs(cands []string, done, active map[string]bool, wantDone bool) []string {
	if len(cands) == 0 {
		return nil
	}
	lowest := func(list []string) string {
		best := list[0]
		bestLevel := taskLevelOfID(best)
		for _, id := range list[1:] {
			if lv := taskLevelOfID(id); lv < bestLevel {
				best, bestLevel = id, lv
			}
		}
		return best
	}
	var inDone, inActive, rest []string
	for _, id := range cands {
		switch {
		case active[id]:
			inActive = append(inActive, id)
		case done[id]:
			inDone = append(inDone, id)
		default:
			rest = append(rest, id)
		}
	}
	if len(inActive) > 0 {
		return []string{lowest(inActive)}
	}
	if !wantDone && len(rest) > 0 {
		return []string{lowest(rest)}
	}
	if len(inDone) > 0 {
		return []string{lowest(inDone)}
	}
	return []string{lowest(rest)}
}

// taskNameIndex 读 tasks.json，返回任务名列表和「名字 → id 列表」映射（用于写回）。
func taskNameIndex(dir string) ([]string, map[string][]string) {
	var payload struct {
		Tasks []struct {
			ID    string `json:"id"`
			Name  string `json:"name"`
			Level int    `json:"level"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(loadTasks(dir), &payload); err != nil {
		return nil, nil
	}
	seen := make(map[string]bool, len(payload.Tasks))
	names := make([]string, 0, len(payload.Tasks))
	byName := make(map[string][]string, len(payload.Tasks))
	levels := make(map[string]int, len(payload.Tasks))
	for _, t := range payload.Tasks {
		if strings.TrimSpace(t.Name) == "" {
			continue
		}
		if !seen[t.Name] {
			seen[t.Name] = true
			names = append(names, t.Name)
		}
		byName[t.Name] = append(byName[t.Name], t.ID)
		levels[t.ID] = t.Level
	}
	setTaskLevels(nil, levels)
	sort.Strings(names)
	return names, byName
}

// taskStateMu 串行化 tasks-selected.json 的「读 → 改 → 写」。
//
// 这个文件有 5 个写者：网页 POST /tasks-selected、POST /close-prereqs、日志同步
// （parseQuestApply）、代次清理（questGenCheck）、后台截图同步（applyShot）。
// 它们各自 load → 改 → save，交错执行时后写的人会用**自己那份旧快照**把前一个人的
// 结论整份盖掉（实测：网页刚勾的任务被后台截图同步的旧状态冲回去）。
// 锁只保护这一份内存状态，**不要**在持锁区间里调 loadTaskState 之外的会再加锁的东西。
var taskStateMu sync.Mutex

// mutateTaskState 在持锁区间里完成 load → fn → save，是上面 5 个写者的唯一入口。
//
// fn 拿到的是**当前文件的最新状态**（每次都在锁内重新读），返回 changed=false 表示
// 这次什么都没改，不写盘（省掉一次备份 + 一次 rename）。
// fn 里绝对不能再去调 mutateTaskState / 任何持 taskStateMu 的函数 —— 那是自己等自己。
// 已知的嵌套关系：questSyncApply 先调 questGenCheck 再调 parseQuestApply，两者是
// **先后**两次独立的短锁段，不是嵌套，所以不会死锁；以后改这里要重新确认这一点。
func mutateTaskState(fn func(*taskState) (bool, error)) error {
	taskStateMu.Lock()
	defer taskStateMu.Unlock()
	state := loadTaskState()
	changed, err := fn(&state)
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}
	return saveTaskState(state)
}

// saveTaskState 先备份现有文件再覆盖写，写坏了还能从 .bak 手工恢复。
// 写本体走 writeFileAtomic（唯一临时名 + rename）：直接 WriteFile 只截断不清空，进程要是
// 写到一半被关掉/断电，这个文件就剩半截 JSON，进度会整份读不出来；而手写固定名
// `path + ".tmp"` 会让并发的两个写者互相截断对方的内容（见 atomicfile.go 的说明）。
//
// 调用方必须已经持有 taskStateMu（走 mutateTaskState 就是持锁的）。
func saveTaskState(state taskState) error {
	backupSelectedTasks()
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return writeFileAtomic(selectedTasksPath(), data)
}

// backupSelectedTasks 把当前文件复制成 tasks-selected.json.<时间戳>.bak，只留最近几份。
func backupSelectedTasks() {
	src := selectedTasksPath()
	data, err := os.ReadFile(src)
	if err != nil {
		return
	}
	stamp := time.Now().Format("20060102-150405")
	// 备份失败只记一行警告：备份是兜底手段，不能因为它写不出去就中断本次保存 ——
	// 那样等于「为了留退路，把正事也停了」。更早的 .bak 还在，真写坏了照样能手工恢复。
	if err := os.WriteFile(src+"."+stamp+".bak", data, 0o644); err != nil {
		appLogf("warn: tasks-selected 备份写失败（%s），本次保存继续：%v", filepath.Base(src), err)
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
	if len(baks) <= taskSyncKeepBak {
		return
	}
	sort.Strings(baks)
	for _, name := range baks[:len(baks)-taskSyncKeepBak] {
		_ = os.Remove(filepath.Join(filepath.Dir(src), name))
	}
}

// keysOf 把 id 集合转成排好序的切片，保证写回的文件稳定可比对。
func keysOf(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

