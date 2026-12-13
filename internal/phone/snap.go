package phone

// snap.go（原 phone_snap.go）：抓图 → OCR → 物品清单的编排。
//
// 物品索引本体与整套名称/槽位匹配引擎已在 internal/catalog（items.go / match.go），
// 本文件只保留「抓图 → 物品清单」这一段。

import (
	"context"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"tarkovmap/internal/automation"
	"tarkovmap/internal/catalog"
	"tarkovmap/internal/mapstate"
	"tarkovmap/internal/ocr"
	"tarkovmap/internal/quest"
	"tarkovmap/internal/updater"
)

// ScanItem 是识别出来的一件东西。
type ScanItem struct {
	ID    string `json:"id,omitempty"`
	Name  string `json:"name"`
	Count int    `json:"count,omitempty"`
	// Text 是这一行 OCR 的原文，用来在「拿到」页上给用户看「我认的是这行字」。
	// 认错了能一眼看出是 OCR 读歪了还是匹配错了，不然只能靠猜。
	Text string `json:"text,omitempty"`
}

type SnapReply struct {
	OK    bool      `json:"ok"`
	Error string    `json:"error,omitempty"`
	File  string    `json:"file,omitempty"`
	Rows  int       `json:"rows"`
	Total int       `json:"total"`
	New   []LootRow `json:"new"`
	Items []LootRow `json:"items"`
	// Baseline 是老字段，语义是「进这次识别之前基线已经建好了吗」——
	// 为 false 时前端说「第一次抓图只建基线」。老前端（phone.html）还在读它，不许删。
	Baseline bool `json:"baseline"`
	// BaselineBefore / BaselineCreated 把老字段那一句话拆成两个可分辨的事实：
	//   - BaselineBefore：这次识别之前（换局清空之后）是否已经有基线；
	//   - BaselineCreated：这次识别是不是**新建**了基线。
	// 以前只有一个 Baseline，手机端分不清「本来没基线、这次建了」和「本来就没基线、
	// 这次也一件没认出来」，只能靠 new 是否为空猜。
	BaselineBefore  bool  `json:"baselineBefore,omitempty"`
	BaselineCreated bool  `json:"baselineCreated,omitempty"`
	At              int64 `json:"at"`
}

var lastSnap struct {
	sync.Mutex
	reply SnapReply
}

// LastSnap 返回上一次抓图的回包副本（面板的 scannedAt 用它）。
func LastSnap() SnapReply {
	lastSnap.Lock()
	defer lastSnap.Unlock()
	return lastSnap.reply
}

// MatchRows 把一张截图的 OCR 行压成物品列表。
//
// 三条硬规则，都是踩过的坑：
//  1. **一行最多出一件。** 以前一行能扩到 4 件，于是 `6L2ø`（OCR 把 6L23 认残）一次
//     吐出 6L20/6L23/6L23黑红/6L29 四个弹匣，`EXFIL` 吐四件护具 —— 清单比背包长。
//  2. **槽位标签不算物品。** 「臂带」「狗牌」是装备栏的分区名。
//  3. **歧义别名不猜。** 「臂带」在库里对应 6 件不同的臂带，光凭这两个字无从判断，
//     猜一个就是凭空造物品。只有唯一指向的别名才允许精确命中。
func MatchRows(rows []ocr.Row) []ScanItem {
	idx := loadItems()
	if idx == nil {
		return nil
	}
	catalog.InitSlotLabels()
	// 先把所有槽位标签挑出来，后面每行都用它算「我在哪个槽下面」。
	var tags []ocr.Row
	for _, row := range rows {
		if catalog.SlotLabelOf(row.Text) != "" {
			tags = append(tags, row)
		}
	}
	// 拆词兜底只认「规范化后的槽位名」（catalog.SlotCats 的键就是这套写法），
	// 单独摊一份，省得每段重复归一化 + 模糊比对。
	var tagNames []string
	for _, t := range tags {
		if lab := catalog.SlotLabelOf(t.Text); lab != "" {
			tagNames = append(tagNames, lab)
		}
	}
	hits := map[string]*ScanItem{}
	order := []string{}
	for _, row := range rows {
		norm := catalog.NormName(row.Text)
		if quest.RuneLen(norm) < 2 || catalog.DigitsOnly(norm) {
			continue
		}
		if catalog.SlotLabelOf(row.Text) != "" {
			continue
		}
		info := catalog.BestMatchWithSlot(idx, norm, tags, row)
		text := row.Text
		if info == nil {
			// 整行认不出时才拆词：两个标签并排画在同一行时，整行原文在库里必然对不上，
			// 但拆开之后每一半都是完整物品名。整行优先是硬规矩 —— 拆词只作兜底。
			var seg string
			if info, seg = catalog.MatchSplitLabel(idx, tagNames, row); info != nil {
				text = seg
			}
		}
		if info == nil {
			continue
		}
		if _, dup := hits[info.ID]; dup {
			continue
		}
		hits[info.ID] = &ScanItem{ID: info.ID, Name: info.Name, Count: 1, Text: text}
		order = append(order, info.ID)
	}
	out := make([]ScanItem, 0, len(order))
	for _, id := range order {
		out = append(out, *hits[id])
	}
	return out
}

// ---------------------------------------------------------------------------
// 抓图：防重入、目录读取、Context 取消
// ---------------------------------------------------------------------------

const (
	// SnapWait 是按了截图键之后等「新文件出现」的总预算。
	SnapWait = 6 * time.Second
	// snapPoll 是轮询截图目录的间隔。
	snapPoll = 260 * time.Millisecond
	// SnapOCRTimeout 是整次抓图 OCR 的总预算（1.0 + 2.0 两档共享）。
	SnapOCRTimeout = 25 * time.Second
	// errSnapBusy 是「上一张还在认」的固定回包文案：手机连点两下时第二个请求读到的就是它。
	errSnapBusy = "正在识别上一张，请稍候"
)

// snapBusy 是包级「抓图在途」标记，用原子比较交换抢。
//
// 为什么必须有：手机连点两下「抓一张」（或页面重发）时，两个请求都会走
// listShotFiles 取基线、各按一次截图键，于是两次抓图都在等「新截图」：
// 先完成的那次把另一张图的文件也算成自己的，清单里凭空多出上一张的东西，
// 而游戏那边被多按了一次键。抢不到锁就直接拒绝，**绝不再按截图键**。
var snapBusy atomic.Bool

// TryBeginSnap / EndSnap 是这把锁的唯一入口，单测直接驱动它们。
func TryBeginSnap() bool { return snapBusy.CompareAndSwap(false, true) }
func EndSnap()           { snapBusy.Store(false) }

// foregroundFn / pressShotFn 是抓图链路里「碰外部世界」的两步，做成变量是为了
// 单测能在不切游戏窗口、不真的按截图键的前提下走到目录读取 / 取消分支。生产代码不替换。
var (
	foregroundFn = automation.ForegroundTarkov
	pressShotFn  = automation.PressShotKey
)

// snapCanceled 把 ctx 的取消/超时折成手机端能读的一句话；ctx 还活着时返回 nil。
// 文案必须说清「没识别完」：被取消时既没有新截图、也没动清单。
func snapCanceled(ctx context.Context) error {
	switch err := ctx.Err(); err {
	case nil:
		return nil
	case context.DeadlineExceeded:
		return errSnap("抓图超时：没等到/没认完，再点一次「抓一张」")
	default:
		return errSnap("抓图已取消：页面关了或请求断了，抓图没做完，再点一次「抓一张」")
	}
}

// shotNames 读当前截图目录里的文件名集合，作为「按截图键之前已经有哪些图」的基线。
// 读不到目录必须把错误交回去，不能拿空集合硬跑（见 SnapCtx 的说明）。
func shotNames(folder string) (map[string]bool, error) {
	files, err := automation.ListShotFiles(folder)
	if err != nil {
		return nil, err
	}
	names := make(map[string]bool, len(files))
	for _, f := range files {
		names[f.Name] = true
	}
	return names, nil
}

// Scan 按一次截图键，等新文件出来，再 OCR。返回新截图路径。
// 无超时的调用方走这里；要能中途放弃（页面关了 / 请求被取消）就用 SnapCtx。
func Scan(folder string) (string, []ocr.Row, error) {
	return SnapCtx(context.Background(), folder)
}

// SnapCtx 是抓图本体，带 Context 取消/超时：
//   - 在途互斥锁在 listShotFiles / pressShotKey **之前**抢，抢不到立刻回「正在识别上一张」；
//   - 等新截图的轮询循环里每次等待都 select ctx.Done()，取消立即退出；
//   - OCR 前后各查一次 ctx，取消就不把结果交回去（handler 因此不会 IngestRows）；
//   - ctx 的 deadline 比内置预算更早时以 ctx 为准，OCR 也只拿剩余时间。
func SnapCtx(ctx context.Context, folder string) (string, []ocr.Row, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	// 锁只能在这一层抢：Scan 已经委托过来，两个入口共用同一把锁，
	// 若外面再加一层就是自己等自己。
	if !TryBeginSnap() {
		return "", nil, errSnap(errSnapBusy)
	}
	defer EndSnap()

	if err := snapCanceled(ctx); err != nil {
		return "", nil, err
	}
	if !foregroundFn() {
		return "", nil, errSnap("游戏不在前台：先切回游戏再点「抓一张」")
	}
	// 读不到目录就直接报错。以前 err != nil 时带着空 before 继续，于是目录里最近那张
	// 旧图（或上一张刚抓的）会被当成「这次新出的」去 OCR —— 用户看到「抓了张旧图」，
	// 回包却一切正常，这是最坏的一种静默。
	before, err := shotNames(folder)
	if err != nil {
		return "", nil, errSnap("读不到截图目录：" + err.Error())
	}
	if automation.CurrentShotKey().Name == "" {
		automation.RefreshShotKey()
	}
	pressShotFn()
	deadline := time.Now().Add(SnapWait)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	var newest string
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return "", nil, snapCanceled(ctx)
		case <-time.After(snapPoll):
		}
		files, err := automation.ListShotFiles(folder)
		if err != nil {
			return "", nil, errSnap("读不到截图目录：" + err.Error())
		}
		var best mapstate.ShotFile
		for _, f := range files {
			if before[f.Name] {
				continue
			}
			if best.Name == "" || f.Mod.After(best.Mod) {
				best = f
			}
		}
		if best.Name != "" {
			newest = filepath.Join(folder, best.Name)
			automation.UpdateLatestShot(best.Name)
			break
		}
	}
	if err := snapCanceled(ctx); err != nil {
		return "", nil, err
	}
	if newest == "" {
		return "", nil, errSnap("按了截图键，但 6 秒内没有新截图：检查游戏里截图键是否可用")
	}
	if err := snapCanceled(ctx); err != nil {
		return newest, nil, err
	}
	budget := SnapOCRTimeout
	if d, ok := ctx.Deadline(); ok {
		if left := time.Until(d); left < budget {
			budget = left
		}
	}
	if budget <= 0 {
		if err := snapCanceled(ctx); err != nil {
			return newest, nil, err
		}
		return newest, nil, errSnap("抓图超时：没剩下时间做识别，再点一次「抓一张」")
	}
	// 判分函数必须与迁移前逐字等价：合并逻辑按 runeLen(NormName(...)) 择优
	//（「6L23」胜过「6L2ø」）。换成别的等价物（比如 RuneCountInString 直接吃原文）
	// 在空格/连字符/大小写上会给出不同结果。
	rows, err := ocr.RowsMulti(newest, budget, func(s string) int {
		return quest.RuneLen(catalog.NormName(s))
	})
	if err != nil {
		return newest, nil, errSnap("OCR 失败：" + err.Error())
	}
	// OCR 期间被取消（页面关了 / 请求超时）：结果丢掉，别让调用方把它并进清单。
	if err := snapCanceled(ctx); err != nil {
		return newest, nil, err
	}
	if len(rows) == 0 {
		return newest, nil, errSnap("这一张没认出字：界面可能是纯图标的")
	}
	return newest, rows, nil
}

type errSnap string

func (e errSnap) Error() string { return string(e) }

// phoneSeen 记「这一局已经记过账的物品键」（ID+Name），与 phone-loot.json 的
// 400 条滑动窗口解耦。
//
// 为什么不能只拿文件里的条目当「已知」：phone-loot.json 只保留最新 400 条
// （否则一局几百张图会把文件撑到几 MB），更早的条目会被截掉。截断后的下一次抓图
// 若只按文件内容判「新增」，那件早已记过账的旧东西就会被重新 append 一遍，
// 手机「拿到」页报一次「刚拿到」—— 这就是「截断复活」。
// 这份集合只参与「是不是新增」的判断：不显示、不落盘、换局清空。
var seen struct {
	mu   sync.Mutex
	raid string
	keys map[string]bool
}

// LootMaxItems 是 phone-loot.json 里保留的条目上限（最新 N 条）。
const LootMaxItems = 400

// seenKeysForRaidLocked 返回本局「已经记过账的物品键」集合，换局时重建。
// 调用方必须已持 lootStore 锁（为的是与 UpdateLootForRaid 的换局判断同拍），
// 且**只读**它：本批新键要等写盘成功之后由 rememberSeen 并入，
// 否则写盘失败时改了内存集合，用户重试会被静默吞掉。
func seenKeysForRaidLocked(raidID string) map[string]bool {
	seen.mu.Lock()
	defer seen.mu.Unlock()
	if seen.keys == nil || seen.raid != raidID {
		seen.raid = raidID
		seen.keys = map[string]bool{}
	}
	return seen.keys
}

// rememberSeen 在事务**写盘成功之后**才把本批键并入本局已见集合。
func rememberSeen(raidID string, keys []string) {
	if len(keys) == 0 {
		return
	}
	seen.mu.Lock()
	defer seen.mu.Unlock()
	if seen.keys == nil || seen.raid != raidID {
		seen.raid = raidID
		seen.keys = map[string]bool{}
	}
	for _, k := range keys {
		seen.keys[k] = true
	}
}

// ResetSeen 清掉这份内存集合（单测用：它跨用例存活，不清会互相串）。
func ResetSeen() {
	seen.mu.Lock()
	seen.raid = ""
	seen.keys = nil
	seen.mu.Unlock()
}

// trimLootItems 只保留最新 LootMaxItems 条，并另开一份切片。
// 另开一份是因为 items[len-N:] 与整份 items 共享底层数组，内存里会一直挂着
// 被截掉的那几百条（一局下来就是几千条）。
func trimLootItems(items []LootSaved) []LootSaved {
	if len(items) <= LootMaxItems {
		return items
	}
	out := make([]LootSaved, LootMaxItems)
	copy(out, items[len(items)-LootMaxItems:])
	return out
}

// IngestRows 把识别结果并进已拿清单：第一次只建基线，之后只把新增的标成「刚拿到」。
//
// 判决（认出来的是什么东西、值不值得留）先算好 —— 它只读 tasks / 进度，不碰清单；
// 真正改清单的部分交给 UpdateLootForRaid 在**一次**持锁事务里做：
// 「换局判断 + 清空 + 写入」原子完成，避免和另一局的抓图 / 手机上的 +1 互相盖掉。
func IngestRows(raidID string, rows []ocr.Row, tf *updater.TasksFile, state quest.TaskState) SnapReply {
	items := MatchRows(rows)
	now := time.Now().Unix()
	reply := SnapReply{OK: true, Rows: len(rows), Total: len(items), At: now}
	judged := make([]LootRow, len(items))
	// 判定上下文建一次：一张截图几十上百条，每条都重建三张 map + 全表扫任务索引就是这里的热点。
	jctx := BuildJudgeCtx(tf, state)
	for i, it := range items {
		judged[i] = JudgeWithCtx(jctx, it.ID, it.Name)
		judged[i].Count = it.Count
		judged[i].Text = it.Text
	}
	reply.Items = judged

	// 写盘成功之后才并进「已见」集合的键（见 seen 的说明）。
	var addSeen []string
	_, err := UpdateLootForRaid("", raidID, func(f *LootFile) {
		// known 收两份：文件里还在的条目 + 本局所有记过账的键（跨 400 条截断保留）。
		// 另开一份局部 map，别直接往 seen 里写：事务失败时它不该被污染。
		knownKeys := seenKeysForRaidLocked(raidID)
		known := make(map[string]bool, len(knownKeys)+len(f.Items))
		for k := range knownKeys {
			known[k] = true
		}
		for _, old := range f.Items {
			known[old.ID+old.Name] = true
		}
		// 进入 fn 时 f.Baseline 已经是「换局之后」的状态：换局会把它重置成 false。
		baselineBefore := f.Baseline
		reply.Baseline = baselineBefore
		reply.BaselineBefore = baselineBefore
		reply.BaselineCreated = !baselineBefore
		reply.New = nil
		for i, it := range items {
			key := it.ID + it.Name
			switch {
			case baselineBefore && !known[key]:
				judged[i].Fresh = true
				reply.New = append(reply.New, judged[i])
				f.Items = append(f.Items, LootSaved{ID: it.ID, Name: it.Name, Count: it.Count, At: now, Text: it.Text})
				known[key] = true
				addSeen = append(addSeen, key)
			case !baselineBefore:
				// 建基线：只记账，不报新增
				f.Items = append(f.Items, LootSaved{ID: it.ID, Name: it.Name, Count: it.Count, At: now, Text: it.Text})
				known[key] = true
				addSeen = append(addSeen, key)
			}
		}
		if !baselineBefore {
			f.Baseline = true
		}
		f.Items = trimLootItems(f.Items)
	})
	// Fresh 标记是在锁里定的，回填给响应里的那批行。
	reply.Items = judged
	if err != nil {
		reply.Error = "已拿清单没写下去：" + err.Error()
	} else {
		rememberSeen(raidID, addSeen)
	}
	lastSnap.Lock()
	lastSnap.reply = reply
	lastSnap.Unlock()
	return reply
}
