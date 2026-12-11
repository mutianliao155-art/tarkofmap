package main

// 任务日志同步：从游戏日志（output_*.log）里读「交任务 / 任务失败”，
// 直接把进度写进 tasks-selected.json，不用再截图 OCR。
//
// 日志里的事件长这样（Got notification | ChatMessageReceived 那条 JSON 里的字段）：
//
//	"templateId": "61604635c725987e815b1a46 successMessageText 5c0647fdd443bc2504c2d371 0"
//	              └─ 任务模板 id ─┘ └─ 事件名 ───────┘ └─ 商人 id ───────────┘
//
// 事件名只有三种：successMessageText（交任务成功）、failMessageText（失败/超时）、
// description（详情刷新，不算事件）。"text" 永远是 "quest started"，不能拿来区分。
// 完成通知里还带 items（奖励 stash 快照），同一段 JSON 里的 "_tpl" 用 items.json 查中文名。
//
// **字段顺序不固定**：实测 l10n 字符串里 templateId 可以出现在 successMessageText 后面
// （"a1b2c3… successMessageText 商人 0 a1b2c3…"），所以不能按固定顺序切。
// 这里按「24 位模板 id 后面跟着 事件名」的模式找，一段 JSON 里第一个命中的才是这条事件；
// 同一条记录里 l10n 后面还会再跟一次 "<id> <自身id> <自身id> <版本>"，那种不带事件名、不会误伤。
//
// 为什么不做成「整份重扫」：output_*.log 一局能写几十 MB，每 3 秒读一遍太傻。
// 用字节偏移增量，和 raid.go 的 raidTail 一个套路。

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// questEventRe 抽任务事件：模板 id + 事件名 [+ 商人 id]。
// 兼容两种写法：successMessageText 后面跟商人 id 和序号；failMessageText 一般就到事件名为止。
var questEventRe = regexp.MustCompile(`([0-9a-f]{24}) (successMessageText|failMessageText|description)(?: ([0-9a-f]{24}) (\d+))?`)

// rewardTplRe 抓完成通知里紧跟其后的奖励物品模板 id。
var rewardTplRe = regexp.MustCompile(`"_tpl"\s*:\s*"([0-9a-f]{24})"`)

// questLogStampRe 日志行前缀。两种写法都要认：
//  1. 老格式（2026.11.30 及以前的 output）：  "[2026-11-30 23:41:10.219][INFO] Got notification …"
//  2. 新格式（1.3.5.1.48982 起实测）：        "2026-12-01 21:43:39.900|1.3.5.1.48982|Info|output|…"
// 新格式没有方括号，只锚 `[` 会整份日志一个时间戳都取不到 —— 事件 Time 全空 ⇒ eventLogDay 返回 "" ⇒
// 水线（quest-sync.json）永远抬不上去，每次都把 11.30 以来的会话目录重读一遍。
// 实测：v1.1.29，2026.12.01_21-18-20 那份 output 里 2 条事件 Time 全是空串。
var questLogStampRe = regexp.MustCompile(`(?m)^\x{FEFF}?\[?(\d{4})-(\d{2})-(\d{2}) (\d{2}):(\d{2}):(\d{2})`)

const (
	questDone   = "done"
	questFail   = "fail"
	questAccept = "accept"
)

// questEvent 是日志里的一条任务事件。
type questEvent struct {
	ID     string   `json:"id"`
	Kind   string   `json:"kind"` // done | fail | accept
	Name   string   `json:"name"`
	Trader string   `json:"trader"`
	Time   string   `json:"time"`            // "2026-11-30 23:41:10"
	Wall   string   `json:"-"`               // 同上的紧凑形式，只用于排序
	Items  []string `json:"items,omitempty"` // 奖励物品中文名
	Known  bool     `json:"known"`           // 本地任务库认不认识这个 id
}

// 增量读日志：记住读到哪、当前文件是哪份。
var questTail struct {
	sync.Mutex
	path   string
	offset int64
	rest   string
	head   string // 这条尾巴对应的文件开头 64 字节（识别「同路径内容被整体重写」）
}

// questCache 记住上一次解析出来的事件列表，以及当时每份日志的大小。
// 大小没变就直接回缓存 —— 网页每秒都在问，不能让它在几百 MB 日志上反复扫。
var questCache struct {
	sync.Mutex
	stamp  string // 各日志 文件名|大小|mtime 的指纹
	files  string // 这轮参与轮询的日志路径（路径变了，尾巴也要重读）
	events []questEvent
}

// questLogFiles 列出会话目录里所有任务事件可能落的地方（按时间升序）。
// 新版本写在 output_*.log，2025 年及以前有独立的 notifications_*.log。
// questPollDirs 是网页轮询要看的会话目录数。
// 只盯最新一个会话目录：里面按时间顺序追加着「登录 → 进图 → 交任务 → 回菜单」，
// 交任务那一行写完就一直在，不会因为翻篇而漏；看两个反而会把上一局/上周目的
// 交任务记录反复翻出来。启动预热才需要往回翻（见 questStartupScan 的 40）。
const questPollDirs = 1

// questStartupDirs 启动预热往回看几个会话目录。只用来「把缓存填满、认一下历史」，
// 不写进度，所以多看点无所谓；但也别太大 —— 一个会话目录的 output 能有 20+ MB。
const questStartupDirs = 2

func questLogFiles(root string) []string {
	return questLogFilesLimit(root, questPollDirs)
}

// questLogFilesLimit maxDirs 指定最多看最近几个会话目录。
func questLogFilesLimit(root string, maxDirs int) []string {
	if root == "" {
		return nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var dirs []string
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(strings.ToLower(entry.Name()), "log_") {
			dirs = append(dirs, entry.Name())
		}
	}
	sort.SliceStable(dirs, func(i, j int) bool {
		ti, oki := logDirTime(dirs[i])
		tj, okj := logDirTime(dirs[j])
		if oki && okj && !ti.Equal(tj) {
			return ti.Before(tj)
		}
		return dirs[i] < dirs[j]
	})
	if maxDirs > 0 && len(dirs) > maxDirs {
		dirs = dirs[len(dirs)-maxDirs:] // 默认只看最近两个会话目录，含「上一局」
	}
	var files []string
	for _, dir := range dirs {
		items, err := os.ReadDir(filepath.Join(root, dir))
		if err != nil {
			continue
		}
		for _, item := range items {
			name := strings.ToLower(item.Name())
			if !strings.HasSuffix(name, ".log") {
				continue
			}
			// 文件名是 "<时间戳> output_000.log" 这种，先把 "_000" 序号去掉再看主干。
			base := name
			if i := strings.LastIndexByte(base, '_'); i > 0 {
				base = base[:i]
			}
			if i := strings.IndexByte(base, ' '); i >= 0 {
				base = base[i+1:]
			}
			if base == "notifications" || strings.HasPrefix(base, "output") {
				files = append(files, filepath.Join(root, dir, item.Name()))
			}
		}
	}
	return files
}

// questLogFilesSince 只取「会话日期不早于 since」的日志文件。
// 会话目录名形如 log_2026.11.30_23-13-06_1.3.5.1.48982，日期就写在里面。
// 轮询必须带这个下限：进度文件里记着已经补到哪一天的日志，
// 否则「最近两个会话目录」里只要有旧会话，它那些已经交过的任务会在每轮
// 都因为没有新增字节而被重新视为新事件（症状：进度一动就涨、甚至涨到历史全量）。
func questLogFilesSince(root string, since string) []string {
	return filterQuestLogFilesSince(questLogFiles(root), since)
}

// filterQuestLogFilesSince 是上一条的「列表已经列好」版本。
// questEventsSince 每轮本来就要列一次文件，再套 questLogFilesSince 等于 3 秒扫三遍目录；
// 拆成纯过滤之后它复用同一份列表（同一轮里目录不会在两次读之间变出日志来）。
func filterQuestLogFilesSince(files []string, since string) []string {
	if since == "" {
		return files
	}
	kept := make([]string, 0, len(files))
	for _, path := range files {
		day := logDirDay(filepath.Base(filepath.Dir(path)))
		if day == "" || day >= since {
			kept = append(kept, path)
		}
	}
	return kept
}

// filterQuestLogFilesBefore 从已列好的日志列表里取「水线之前最早的**一个**会话目录」：
// 每局都比上一局晚，所以保留水线前一天那一份就够了；再往前的内容上一轮已经吃进进度。
// 收「列表」而不是收 root，理由同 filterQuestLogFilesSince。
func filterQuestLogFilesBefore(files []string, since string) []string {
	var day string
	kept := []string{}
	for i := len(files) - 1; i >= 0; i-- {
		d := logDirDay(filepath.Base(filepath.Dir(files[i])))
		if d == "" {
			continue
		}
		if d >= since {
			// 已经是水线之内的，跳过，继续往前找。
			continue
		}
		if day == "" {
			day = d
		}
		if d != day {
			break
		}
		kept = append(kept, files[i])
	}
	return kept
}

// logDirDay 从会话目录名里取 "2006.01.02" 形式的日期；取不到就返回空串。
func logDirDay(dir string) string {
	name := strings.TrimPrefix(dir, "log_")
	if len(name) < 10 {
		return ""
	}
	day := name[:10]
	for i, r := range day {
		if r == '.' && (i == 4 || i == 7) {
			continue
		}
		if r < '0' || r > '9' {
			return ""
		}
	}
	return day
}

// parseQuestLines 从一段完整文本里抽事件，nextIndex 只用于截断奖励快照的范围。
//
// 三种事件名对应三种语义（v1.2.64 起 description 不再丢弃）：
//
//	successMessageText → 交任务成功（type 12）
//	failMessageText    → 任务失败/超时（type 11）
//	description        → **接到任务**（type 10，同一段 JSON 里 "text" 是 "quest started"）
//
// 之前把 description 当「详情刷新」直接跳过，于是游戏里接的任务永远不会出现在进度里 ——
// 实测 2026.12.06 13:50 接了 8 个任务，日志里 1 条 successMessageText + 8 条 description，
// 进度一条都没动，用户看到的就是「接的任务没有自动读取」。
// 注意 "text" 字段区分不了三类（successMessageText 那边也是 "quest started"），
// 唯一可靠的判据是 templateId 后面那个 l10n 字段名。
func parseQuestLines(state []questEvent, text string) []questEvent {
	return parseQuestLinesRange(state, text, 0, len(text))
}

// parseQuestLinesRange 只收「起点落在 [minStart, maxStart) 里」的事件。
// 给分块流式解析用：一块的 text 前面要带上一块的尾巴（给第一条事件回看时间戳）、
// 后面要带 1200 字节（给最后一条完成事件回看奖励快照），这两段都不能再产出事件，
// 否则同一件事会被解析两遍 —— 靠后的那次没有上下文，时间戳是空的，还会盖掉正确的那条。
func parseQuestLinesRange(state []questEvent, text string, minStart, maxStart int) []questEvent {
	for _, m := range questEventRe.FindAllStringSubmatchIndex(text, -1) {
		if m[0] < minStart || m[0] >= maxStart {
			continue
		}
		field := text[m[4]:m[5]]
		ev := questEvent{ID: text[m[2]:m[3]], Kind: questFail}
		switch field {
		case "successMessageText":
			ev.Kind = questDone
		case "description":
			ev.Kind = questAccept
		default:
			ev.Kind = questFail
		}
		if m[6] >= 0 {
			ev.Trader = text[m[6]:m[7]]
		}
		// 时间：从这条事件往前找最近的日志时间前缀。
		// 一条通知里往往有两行时间戳（Got notification 一行、JSON 一行），取最靠近事件的那个。
		head := text[maxInt(0, m[0]-4096):m[0]]
		if stamp := questLogStampRe.FindAllStringSubmatch(head, -1); len(stamp) > 0 {
			s := stamp[len(stamp)-1]
			ev.Time = s[1] + "-" + s[2] + "-" + s[3] + " " + s[4] + ":" + s[5] + ":" + s[6]
		} else if ev.Time == "" {
			ev.Time = ev.Wall
		}
		if ev.Wall == "" {
			ev.Wall = strings.ReplaceAll(strings.ReplaceAll(ev.Time, "-", ""), ":", "") // 20261130 23410800
		}
		// 奖励物品：完成通知的 items 就在这一段 JSON 后面，往后 1200 字节足够（实测）。
		if ev.Kind == questDone {
			tail := text[m[1]:minInt(len(text), m[1]+1200)]
			for _, r := range rewardTplRe.FindAllStringSubmatch(tail, -1) {
				ev.Items = appendUnique(ev.Items, r[1])
			}
		}
		state = append(state, ev)
	}
	return state
}

func appendUnique(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// questTailNext 让增量尾巴「从头读」这一份文件。
//
// 为什么必须显式做：tailQuestLog 只在「路径变了」或「文件比记得的短」时才从头读。
// 上一局的 output 往往比这一局刚写的长得多，于是指针停在旧文件的大偏移上，
// 新文件一到「文件比 offset 短」这条根本不成立，tail 从头到尾都只读得到空 ——
// 症状就是「进了新局、交了任务，页面完全没反应」。
// 所以「参与轮询的文件组」一变，这里就把 offset 归零，让 tail 走从头读一次。
func questTailNext(path string) {
	if questTail.path != path {
		questTail.path, questTail.offset, questTail.rest = "", 0, ""
		return
	}
	// 同一个文件也要防「内容被就地重写」：按 offset 往后读的话，
	// 新内容如果落在 offset 之前（日志轮转、文件被覆盖、测试里整份重写）就永远读不到；
	// 边读边追加的情况下 offset 处的字节不会变，这条判断不会误伤正常增量。
	if info, err := os.Stat(path); err == nil && questTail.offset > 0 && questTail.offset <= info.Size() {
		file, err := os.Open(path)
		if err == nil {
			stamp := make([]byte, 64)
			n, _ := io.ReadFull(file, stamp)
			file.Close()
			if questTail.head != string(stamp[:n]) {
				questTail.offset, questTail.rest = 0, ""
			}
			questTail.head = string(stamp[:n])
		}
	}
}

// questTailFirstRead 首次见到某个日志时读多少尾巴。8 MB 够覆盖一整局（几百条通知），
// 又比 26 MB 整读省一个数量级。
const questTailFirstRead = 8 << 20

// questBackfillDirs 是「进度还没打过水线」时补历史扫多少个会话目录。
// 只在第一次见到新会话目录时做一次，扫完就有水线了，之后不重复。
// 从 30 降到 5：30 个会话目录 ≈ 几十 MB 日志，补一次要几秒，而这段以前还攥着 questTail 的锁；
// 真要把很久以前的历史补进来走「补历史」那条显式入口（questHistory），不在轮询路径上做。
const questBackfillDirs = 5


// readFrom 读文件 [from, EOF) 这一段；from < 0 按时当 0。
func readFrom(path string, from int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if from < 0 {
		from = 0
	}
	if from > info.Size() {
		from = 0
	}
	if _, err := file.Seek(from, io.SeekStart); err != nil {
		return nil, err
	}
	return io.ReadAll(file)
}

// fileHead 取文件开头 64 字节，用于识别「同一路径但内容被整体重写」。
func fileHead(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return questTail.head
	}
	defer file.Close()
	stamp := make([]byte, 64)
	n, _ := io.ReadFull(file, stamp)
	return string(stamp[:n])
}

// questTailAdvance 在锁里推进增量尾巴，返回「这一轮要解析的新文本」。
//
// fresh=true 表示第一次见这份文件（或文件被截短），data 是尾巴那一段的原始字节；
// fresh=false 时 data 是 rest + 新追加字节里**完整的那些行**（末尾半行留在 rest 里等下一轮）。
// 两种情况下 data == nil 都表示「没有新内容」。
//
// 为什么把推进动作单独拆出来：首读那条分支要补历史（scanQuestLogsLimit 会读好几个会话目录），
// 这段以前连同解析一起攥着 questTail 的锁做。拿锁的地方（questEventsSince / questSyncApply）
// 每 3 秒一次，补历史那几百毫秒里别的轮询全卡在这把锁上，页面表现就是「点了没反应」。
// 现在锁只包 stat / seek / read，补历史和正则解析都在锁外。
func questTailAdvance(path string) (data []byte, fresh bool, err error) {
	questTail.Lock()
	defer questTail.Unlock()
	info, err := os.Stat(path)
	if err != nil {
		return nil, false, err
	}
	if questTail.path != path || info.Size() < questTail.offset {
		// 第一次见这个文件（或者文件被截短）：只读尾巴那一段，别把 26 MB 整份读进来 ——
		// /quest-events 每 3 秒一次，一次几百毫秒的整读会把轮询拖到「半天没反应」。
		// 老的 log_<日期>_<时间>_<版本> output_000.log 实测单份 26 MB，前面全是无关行。
		data, err := readFrom(path, info.Size()-questTailFirstRead)
		if err != nil {
			return nil, false, err
		}
		questTail.path, questTail.offset = path, info.Size()
		questTail.rest = ""
		questTail.head = fileHead(path)
		return data, true, nil
	}
	if info.Size() == questTail.offset {
		return nil, false, nil
	}
	questTail.head = fileHead(path)
	file, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer file.Close()
	if _, err := file.Seek(questTail.offset, io.SeekStart); err != nil {
		return nil, false, err
	}
	buf := make([]byte, info.Size()-questTail.offset)
	n, err := io.ReadFull(file, buf)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return nil, false, err
	}
	buf = buf[:n]
	text := questTail.rest + string(buf)
	cut := strings.LastIndexByte(text, '\n')
	if cut < 0 {
		questTail.rest = text
		questTail.offset = info.Size()
		return nil, false, nil
	}
	questTail.rest = text[cut+1:]
	questTail.offset = info.Size()
	return []byte(text[:cut]), false, nil
}

// tailQuestLog 读一份日志新追加的部分，返回新增事件。
// 文件变短（被重建）时从头读；换文件时前面几 MB 一次性读完，够覆盖最近事件。
func tailQuestLog(path string) ([]questEvent, error) {
	data, fresh, err := questTailAdvance(path)
	if err != nil {
		return nil, err
	}
	if data == nil {
		return nil, nil
	}
	if fresh {
		// 新会话是「几行不完整的历史」：如果进度还没打过水线，
		// 先扫最近几个会话目录（内存去重），再把尾巴对齐到最新，
		// 这样「游戏里交了任务但程序当时没开」下次也能补上，且一点不慢。
		// 注意这段在 questTail 的锁外（见 questTailAdvance）。
		if loadStateSyncSince() == "" {
			backfill := decorateQuestEvents(scanQuestLogsLimit(filepath.Dir(filepath.Dir(path)), questBackfillDirs))
			if len(backfill) > 0 {
				questCache.Lock()
				questCache.events = dedupeQuestEvents(append(questCache.events, backfill...))
				questCache.Unlock()
			}
		}
		return parseQuestLines(nil, string(data)+"\n"), nil
	}
	return parseQuestLines(nil, string(data)), nil
}

// scanQuestLogs 全量读一遍（不进增量缓存），给「补历史」和测试用。
// 默认只看最近两个会话目录；第一次启动（缓存为空）时会先看最近 40 个会话目录，
// 把之前几天的交任务记录也吃进来 —— 换电脑/清了记录之后能一次补齐。
func scanQuestLogs(root string) []questEvent {
	return scanQuestLogsLimit(root, 2)
}

// questScanChunk 是补历史时一次喂给 parseQuestLines 的字节数（按行攒满一块就解析）。
// 以前是把整份日志拼进一个 strings.Builder 再一次性解析：单份 26 MB 的 output 要在
// []byte 之外再占 26 MB 常驻内存（还多一次整串拷贝），补历史那几百毫秒里页面是卡的。
const questScanChunk = 512 << 10

const (
	// questScanOverlap 是块与块之间留给 parseQuestLines 回看的上下文长度。
	// 它往前看 4096 字节找最近的日志时间戳；块边界正好切在时间戳行和事件行之间时，
	// 丢了这段上下文 = 那条事件 Time 为空 = eventLogDay 返回空 = 水线抬不上去 = 每轮重读。
	questScanOverlap = 4096
	// questRewardLookahead 是 parseQuestLines 往后看奖励快照的字节数（和里面那个 1200 对齐）。
	// 切块时给已解析的末尾留够这么多，边界上那条完成事件的奖励物品名才不会掉到下一块去。
	questRewardLookahead = 1200
	// questScanLineMax 是单行长度上限。日志里有整段 JSON 的奖励快照，默认 64 KB 会被判成
	// "bufio.Scanner: token too long"，那一行连同里面的任务事件一起消失（静默丢事件）。
	questScanLineMax = 32 << 20
)

func scanQuestLogsLimit(root string, maxDirs int) []questEvent {
	var out []questEvent
	for _, path := range questLogFilesLimit(root, maxDirs) {
		out = scanQuestLogFile(out, path)
	}
	out = dedupeQuestEvents(out)
	// 按日志里的时间排序：先发生的先应用，任务「先失败后成功」之类的顺序才不会乱。
	sort.SliceStable(out, func(i, j int) bool { return out[i].Wall < out[j].Wall })
	return out
}

// scanQuestLogFile 流式读一份日志：按行攒到 questScanChunk 就交给 parseQuestLines，
// 解析过的字节立刻丢掉，内存里只留一块 + 一点回看上下文。
// 结果必须和「整份一次解析」逐条一致（questlog_stream_test.go 钉着这一条）。
func scanQuestLogFile(out []questEvent, path string) []questEvent {
	file, err := os.Open(path)
	if err != nil {
		return out
	}
	defer file.Close()
	scan := bufio.NewScanner(file)
	scan.Buffer(make([]byte, 64*1024), questScanLineMax)
	var body []byte // 还没解析的完整行
	ctx := ""       // 上一块已解析文本的尾巴，只用来给本块第一条事件回看时间戳
	for scan.Scan() {
		body = append(body, scan.Bytes()...)
		body = append(body, '\n')
		if len(body) < questScanChunk+questRewardLookahead {
			continue
		}
		// 切点必须落在换行上（整行边界）：切在半行里会把一条事件劈成两半，两边都解析不出来。
		cut := len(body) - questRewardLookahead
		i := bytes.LastIndexByte(body[:cut], '\n')
		if i < 0 {
			continue // 一整块里没有换行（超长行），等下一行再切
		}
		cut = i + 1
		region := ctx + string(body[:cut])
		text := region + string(body[cut:cut+questRewardLookahead])
		out = parseQuestLinesRange(out, text, len(ctx), len(region))
		ctx = tailContext(region, questScanOverlap)
		body = append(body[:0], body[cut:]...)
	}
	if err := scan.Err(); err != nil {
		// 不静默吞掉：超长行截断和读盘错误都走这里。事件会少几条，但水线照常抬 ——
		// 少了这行日志，剩下的就只有「进度莫名其妙少一条」这种无从下手的排查。
		logEvent("quest sync: 读日志 %s 出错（已解析的行照旧使用，剩 %d 字节未解析）: %v",
			limitedPath(path), len(body), err)
	}
	if len(body) > 0 {
		region := ctx + string(body)
		out = parseQuestLinesRange(out, region, len(ctx), len(region))
	}
	return out
}

// tailContext 取 s 末尾至多 n 字节，并对齐到整行开头。
// 为什么要对齐：questLogStampRe 是 (?m)^ 锚定的，从半行中间开始可能凑出假的时间戳；
// 而且事件的时间戳永远在它自己那一行或紧邻的前一行里，只要 ctx 以整行结尾就够用。
func tailContext(s string, n int) string {
	if n >= len(s) {
		return s
	}
	cut := len(s) - n
	if i := strings.IndexByte(s[cut:], '\n'); i >= 0 {
		cut += i + 1
	}
	return s[cut:]
}

// dedupeQuestEvents 同一任务的同一类事件只留最新一条（日志里会重复刷 description，
// 也会有同一条 successMessageText 被写两次的版本差异）。
func dedupeQuestEvents(in []questEvent) []questEvent {
	latest := map[string]questEvent{}
	order := []string{}
	for _, ev := range in {
		key := ev.ID + "|" + ev.Kind
		if _, ok := latest[key]; !ok {
			order = append(order, key)
		}
		latest[key] = ev
	}
	out := make([]questEvent, 0, len(order))
	for _, key := range order {
		out = append(out, latest[key])
	}
	return out
}

// questEvents 是网页轮询的入口：文件没变就回缓存，变了才增量读。
func questEvents(root string) []questEvent {
	return questEventsSince(root, "")
}

// questEventsSince 只关心 since（含）之后开始的会话日志。
// 为什么要下限：进度文件里记着「已经补到哪一天」，没有它的话，最近两个会话目录里
// 那个旧会话的已交任务会在每轮都因为没有新增字节被当成新事件，进度会莫名其妙地涨。
// seen（内存里的去重表）扛不住这件事：程序一重启它就空了。
func questEventsSince(root string, since string) []questEvent {
	// 不管有没有水线，先单独把「轮询要盯的最新那份」读一遍。
	// 为什么必须在这里做：questSyncApply 里那次预热可能落在另一个 goroutine 里，
	// 而 questEventsSince 一进来就把 questCache.stamp 标成新指纹、读文件失败时又直接 continue，
	// 于是这一轮缓存没写、尾巴也没动；下一轮指纹没变 → 走缓存 → 永远补不上。
	// 放在这里就不会被跳过：不管指纹命中不命中，这份文件的尾巴每轮都对齐一次。
	//
	// 目录只列这一次：以前这里和下面各列一遍（带水线时还有第三遍，经 questLogFilesSince /
	// questLogFilesBefore 各扫一次），3 秒一次的轮询在扫同一个目录 3 遍。
	all := questLogFiles(root)
	if len(all) > 0 {
		added, err := tailQuestLog(all[len(all)-1])
		if err != nil {
			logEvent("quest sync: 读日志失败 %s: %v", limitedPath(all[len(all)-1]), err)
		}
		if len(added) > 0 {
			// 这里读到的事件要立刻进缓存：后面指纹命中会直接回缓存，
			// 不回填的话「这一轮读到、下一轮被缓存盖掉」，事件就再也见不到了。
			questCache.Lock()
			questCache.events = dedupeQuestEvents(append(questCache.events, added...))
			if len(questCache.events) > 300 {
				questCache.events = questCache.events[len(questCache.events)-300:]
			}
			questCache.Unlock()
		}
	}
	files := all
	if since != "" {
		files = filterQuestLogFilesSince(all, since)
		// 保留「水线之前最早那一个会话目录」：水线只能证明「之前的事件都处理过」，
		// 不能证明「那一局已经结束」。如果不留它，下一局一落盘就把上一局挤出候选，
		// 尾巴跟着跳走，上一局中途交的任务就再也读不到了。
		if prev := filterQuestLogFilesBefore(all, since); len(prev) > 0 {
			files = append(prev, files...)
		}
		// 没文件可用（新会话还没落盘 / 缓存是空的）时不要停在缓存上：
		// 缓存可能是好几代之前的旧文件，拿它「兜底」会把新会话的内容一直挡住。
		// 这里退几步：先按水线要，要不到就退成「所有文件」，再不行才用缓存。
		if len(files) == 0 {
			if len(all) > 0 {
				files = all
			} else {
				questCache.Lock()
				out := make([]questEvent, len(questCache.events))
				copy(out, questCache.events)
				questCache.Unlock()
				return decorateQuestEvents(out)
			}
		}
	}
	fingerprint := ""
	for _, path := range files {
		if info, err := os.Stat(path); err == nil {
			fingerprint += path + "|" + strconv.Itoa(int(info.Size())) + "|" + info.ModTime().String() + ";"
		}
	}
	// 参与轮询的「那一组文件」本身也算指纹的一部分：换了会话目录（上一局 → 这一局）
	// 时新日志是从头开始写的，增量尾巴必须重新全量读一遍。
	// 漏了它就会一路空转：新会话的文件比尾巴记得的短、或者指针停在别的文件末尾，
	// 于是每轮都拿不到任何事件 —— 实测「进了新局、交了任务，页面就是没反应」就是这个。
	fingerprint += "|" + strings.Join(files, ",")
	questCache.Lock()
	if len(files) > 0 && fingerprint == questCache.stamp {
		events := questCache.events
		questCache.Unlock()
		return decorateQuestEvents(events)
	}
	questCache.stamp = fingerprint
	questCache.Unlock()

	events := []questEvent{}
	for _, path := range files {
		// 增量只读「当前盯的那份文件」的尾巴：
		//   - 换文件（新会话）：从尾巴一段开始读，前面 26 MB 无关行不必解析；
		//   - 同一文件追加：从那时机 offset 接着读到底。
		// 多文件共用一条尾巴只会互相搅（指针来回跳、还要在 26 MB 上重读）。
		questTail.Lock()
		questTailNext(path)
		questTail.Unlock()
		added, err := tailQuestLog(path)
		if err != nil || len(added) == 0 {
			continue
		}
		events = append(events, added...)
	}
	// 增量会和上一次的缓存叠加，避免「重启后刚读到一半」时列表是空的。
	questCache.Lock()
	questCache.events = dedupeQuestEvents(append(questCache.events, events...))
	// 只留最近的 300 条，别无限长。
	if len(questCache.events) > 300 {
		questCache.events = questCache.events[len(questCache.events)-300:]
	}
	out := make([]questEvent, len(questCache.events))
	copy(out, questCache.events)
	questCache.Unlock()

	return decorateQuestEvents(out)
}

// decorateQuestEvents 把 id 翻成任务名、商人名、奖励物品名。缓存里存的是原始 id，
// 每次出口都按当前任务库/物品库重新翻译 —— 覆盖层 JSON 热替换后名字会立刻跟上。
func decorateQuestEvents(in []questEvent) []questEvent {
	out := make([]questEvent, len(in))
	copy(out, in)
	lib := loadQuestLibrary(exeFolder)
	items := loadItemNames()
	questLibraryMu.RLock()
	defer questLibraryMu.RUnlock()
	for i := range out {
		if name, ok := lib.name[out[i].ID]; ok && name != "" {
			out[i].Name = name
			out[i].Known = true
		}
		if out[i].Trader != "" {
			// 先按「id → 商人」查；tasks.json 里没有这个 id 就退到 update.go 的静态表；
			// 都没有就留原样（日志里本来就是 id，显示出来也不至于空白）。
			if name, ok := lib.trader[out[i].ID]; ok && name != "" {
				out[i].Trader = name
			} else if name, ok := traderNames[out[i].Trader]; ok && name != "" {
				out[i].Trader = name
			}
		}
		if len(out[i].Items) > 0 {
			named := make([]string, 0, len(out[i].Items))
			for _, id := range out[i].Items {
				if n, ok := items[id]; ok && n != "" {
					named = append(named, n)
				}
			}
			out[i].Items = named
		}
	}
	return out
}

// itemNamesCache 从 items.json 里读「24 位模板 id → 中文名」，只为把奖励物品翻成人话。
// items.json 是 {updated,source,cats:[类别名],<id>:{n:中文名,…}} 的结构 —— 顶层既有
// 字符串（updated/source）也有数组（cats），所以先解成 RawMessage 再逐个试。
//
// 以前它挂在 sync.Once 上：/update-data 或手工换掉 items.json 之后，奖励物品名要等重启 exe
// 才跟上（和 itemNeedIndex / taskFIR 那批是同一类 bug —— 进程内数据索引必须能热替换）。
// 现在按 sourceStamp 判重，并且**失败态不写缓存**：启动瞬间正好读到 items.json 的半截中间态，
// 下一次请求会自己重试，而不是把「一个名字都没有」钉死一整局。
var itemNamesCache struct {
	sync.Mutex
	stamp string
	names map[string]string
}

func loadItemNames() map[string]string {
	raw := loadLayerFile(exeFolder, "items.json")
	gem := sourceStamp(raw)
	itemNamesCache.Lock()
	defer itemNamesCache.Unlock()
	if itemNamesCache.names != nil && itemNamesCache.stamp == gem {
		return itemNamesCache.names
	}
	names := parseItemNames(raw)
	if names == nil {
		// 解析失败 / 一件物品都没解出来：不写 stamp（下次请求重试）。
		// 上一次成功的结果还在就先接着用，免得一次抖动把所有奖励物品名清空。
		if itemNamesCache.names != nil {
			return itemNamesCache.names
		}
		return map[string]string{}
	}
	itemNamesCache.names, itemNamesCache.stamp = names, gem
	return names
}

// parseItemNames 把 items.json 解成 id → 中文名；什么都解不出来时返回 nil（交给调用方判失败）。
func parseItemNames(raw []byte) map[string]string {
	obj := decodeObjectLenient(raw)
	if len(obj) == 0 {
		logEvent("quest sync: items.json 解析失败（%d 字节）", len(raw))
		return nil
	}
	// 物品表在 obj["items"] 里（{id:{n:中文名,e:英文,…}}）；早期版本是 id 直接挂顶层，两种都认。
	table := obj
	if inner, ok := obj["items"]; ok {
		if nested := decodeObjectLenient(inner); len(nested) > 0 {
			table = nested
		}
	}
	names := map[string]string{}
	for id, body := range table {
		if !taskIDs.MatchString(id) {
			continue
		}
		var item struct {
			N string `json:"n"`
		}
		if json.Unmarshal(body, &item) == nil && item.N != "" {
			names[id] = item.N
		}
	}
	if len(names) == 0 {
		return nil
	}
	logEvent("quest sync: 物品名 %d 条", len(names))
	return names
}

// questLibOnce 只管「先载一次」。
// 为什么不能只靠一次性的解析：saveTaskState 会重写磁盘上的 tasks.json，
// 而这份索引要把 id 翻成任务名，写盘之后必须能拿到最新内容。
// 但 1 MB JSON 每次请求都解一遍太浪费，所以用「源字节指纹」判重：源变了才重新解析。
// v1.1.2 实测踩过：解析结果被 sync.Once 钉死，写盘之后 /quest-events 的 name 全空、known 全 false。
var questLibOnce sync.Once

// loadQuestLibrary 返回「24 位任务 id → 中文名 + 商人」的索引。数据源和 prereq.go 的
// loadQuestGraph 一样（loadTasks → tasks.json），只是那边只要 id 和前置、这边要名字。
func loadQuestLibrary(dir string) questLibrary {
	raw := loadTasks(dir)
	gem := sourceStamp(raw)
	questLibOnce.Do(func() {
		parseIntoQuestLibrary(raw, gem)
	})
	if gem != questLibraryStamp() {
		parseIntoQuestLibrary(raw, gem)
	}
	return questLibraryCache
}

// parseIntoQuestLibrary 解析并整体换掉缓存（写锁；读的一方拿 RLock 查 map）。
func parseIntoQuestLibrary(raw []byte, gem string) {
	fresh := parseQuestLibrary(raw)
	questLibraryMu.Lock()
	questLibraryCache.name = fresh.name
	questLibraryCache.trader = fresh.trader
	questLibraryCache.stamp = gem
	questLibraryMu.Unlock()
}

func questLibraryStamp() string {
	questLibraryMu.RLock()
	defer questLibraryMu.RUnlock()
	return questLibraryCache.stamp
}

type questLibrary struct {
	name   map[string]string
	trader map[string]string
	stamp  string
}

// questLibraryMu 护着 questLibraryCache 的字段：读方查 map、写方整体换掉，必须串行。
// 锁放这里而不是结构体里 —— 结构体要按值返回（名字表很小，拷贝比指针干净），
// 结构体里带 RWMutex 再按值返回会被 vet 判成「return copies lock value」。
var questLibraryMu sync.RWMutex

var questLibraryCache questLibrary

// sourceStamp 给一份字节算指纹：长度 + sha256 前 16 字节。1 MB 的 tasks.json 算一次约 1 毫秒，
// 解开成 map 要几十毫秒，所以按指纹判重是划算的。
//
// **指纹跟着文件缓存走**：readCachedJSON 读盘时把 stamp 一起存进 fileCacheEntry，
// 这里按「同一块底层数组」把它捞出来复用。原因是一轮 /phone/board 会对同一份 4.5 MB 的
// items.json 调好几次（loadPhoneItems / loadItemNeeds / loadTaskNeedIndex 各自判重），
// 每次重算 SHA-256 就是好几毫秒白烧，手机面板 3 秒一刷直接变成持续 CPU。
//
// 只认「同起点、同长度」的底层数组：fileCache 里的 data 一旦被替换就是新分配的字节，
// 旧指针不会原地改内容，所以不会把旧指纹套到新内容上。embed 兜底的数据不在缓存里，
// 照旧现算（它没有 (path, size, mtime) 可挂）。
func sourceStamp(raw []byte) string {
	if len(raw) == 0 {
		return rawSourceStamp(raw)
	}
	fileCache.RLock()
	for path, ent := range fileCache.entries {
		if len(ent.data) != len(raw) || &ent.data[0] != &raw[0] {
			continue
		}
		if ent.stamp != "" {
			stamp := ent.stamp
			fileCache.RUnlock()
			return stamp
		}
		fileCache.RUnlock()
		stamp := rawSourceStamp(raw)
		fileCache.Lock()
		if cur, ok := fileCache.entries[path]; ok && len(cur.data) == len(raw) && &cur.data[0] == &raw[0] {
			cur.stamp = stamp
			fileCache.entries[path] = cur
		}
		fileCache.Unlock()
		return stamp
	}
	fileCache.RUnlock()
	return rawSourceStamp(raw)
}

// rawSourceStamp 是不走缓存的原始指纹计算（readCachedJSON 写缓存时也用它）。
func rawSourceStamp(raw []byte) string {
	sum := sha256.Sum256(raw)
	return strconv.Itoa(len(raw)) + ":" + hex.EncodeToString(sum[:16])
}

// parseQuestLibrary 解析 tasks.json：{updated, tasks:[{id,name,trader:<商人中文名字符串>,…}]}。
// trader 在这一版数据里就是字符串（"治疗师"/"BTR 司机"），别按对象解 —— 早期我用结构体解过一次，
// json 直接整份报错，任务名一条都出不来。
func parseQuestLibrary(raw []byte) questLibrary {
	lib := questLibrary{name: map[string]string{}, trader: map[string]string{}}
	var payload struct {
		Tasks []struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Trader string `json:"trader"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		logEvent("quest sync: tasks.json 解析失败: %v", err)
		return lib
	}
	for _, it := range payload.Tasks {
		if it.ID == "" || it.Name == "" {
			continue
		}
		lib.name[it.ID] = it.Name
		if it.Trader != "" {
			lib.trader[it.ID] = it.Trader
		}
	}
	logEvent("quest sync: 任务名 %d 条", len(lib.name))
	return lib
}

// decodeObjectLenient 把 JSON 对象解成 key → 原始值，遇到值无法解析的键就跳过。
// 小地图顶层的 cats 是字符串数组、每个物品是对象，用 map[string]json.RawMessage 就行；
// 但如果某个物品字段类型不对（联网抓的数据常见），整体 Unmarshal 会直接失败，
// 这里退化成「解析到第一个错误位置就断开、保留已解析的部分」。
func decodeObjectLenient(raw []byte) map[string]json.RawMessage {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err == nil {
		return obj
	}
	// 退回逐键解析：按 "," 粗切太脆，改用 json.Decoder 流式读。
	obj = map[string]json.RawMessage{}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	if _, err := dec.Token(); err != nil { // 左花括号
		return obj
	}
	for dec.More() {
		keyToken, err := dec.Token()
		if err != nil {
			break
		}
		key, _ := keyToken.(string)
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			break
		}
		obj[key] = value
	}
	return obj
}

// questSyncApply 把日志里的事件落到 tasks-selected.json：完成 → done，失败 → 从进行中拿掉。
// 返回这次真的改了什么，网页拿它弹提示。
type questSyncResult struct {
	Added    []questEvent `json:"added"`             // 新变成已完成
	Failed   []questEvent `json:"failed"`            // 新标记失败
	Accepted []questEvent `json:"accepted,omitempty"` // 新接到的任务（进了「进行中」，没碰 done）
	Unlocks  []questUnlock `json:"unlocks,omitempty"` // 这次交任务顺带解锁的后续任务
	// SkippedOld > 0 表示「日志里看到的结论属于旧代，没写进进度」。
	// 换档/转生以后玩家会觉得「我交了任务为什么没勾」，靠这个数在页面上解释一句。
	SkippedOld int    `json:"skippedOld,omitempty"`
	Changed    bool   `json:"changed"`
	File       string `json:"file"`
	Count      int    `json:"count"`
}

// questUnlock 是「交完这个任务，后续有哪些能做了」中的一条。
// 只报「前置全部完成」的任务，不报还差好几条的 —— 那种报出来没用。
type questUnlock struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Trader  string `json:"trader"`  // 商人名，中文
	TraderL string `json:"traderL"` // 商人要的忠诚等级，0 = 不限制
	Level   int    `json:"level"`   // 玩家等级要求，0 = 不限制
	After   string `json:"after"`   // 刚完成的那个前置任务名
}

// questNowStamp 取当前时刻的日志格式（"2006-01-02 15:04:05"），用来标记来源与代次。
func questNowStamp() string {
	return time.Now().Format(genTimeLayout)
}

// questCurrentGen 取当前代次；读不到就是 0（还没转生过）。
func questCurrentGen() int {
	st := loadQuestGenState()
	if st.Gen < 0 {
		return 0
	}
	return st.Gen
}

// questCutoff 取「当前代的起点时刻」：这之前的日志结论算旧代，不再往进度里写。
// 没有记录时返回空串（不过滤）—— 老用户第一次升级不该被凭空截断。
func questCutoff() string {
	return loadQuestGenState().Cutoff
}

// questGenCheck 在启动和每次轮询时对一次账：
//   - 文件里还没有代次记录 → 记下「从这一刻起算本代」，并把老日志里那批未经确认的
//     日志来源结论摘掉（保留手动的、截图的、以及本来就说不清来源的）。
//   - 日志里出现了别的档案 id → 换档，抬 cutoff，摘掉上一个档写进来的日志结论。
//
// 返回被摘掉的 id 个数，给日志用。
func questGenCheck(root string) int {
	st := loadQuestGenState()
	// 只看最近两个会话目录的应用日志：档案 id 就在 PrepareSelectedProfileLocally 那行。
	// 走带缓存的入口：这里每次 /quest-events 轮询（3 秒一次）都会被踩一次，
	// 而它一进来就要读两份可能几十 MB 的 output 日志（实测常驻 6.7 MB/s 读盘）。
	// 缓存键是「文件路径 + 大小 + mtime」，没变就直接复用；带 60 秒兜底时间窗。
	samples := scanProfileLoginsCached(questLogFilesLimit(root, questStartupDirs))
	plan := planQuestGen(st, samples, time.Now())
	if plan.Action == "" {
		return 0
	}
	dropped := 0
	if plan.Action == "upgrade" || plan.Action == "reset" || plan.Cutoff != "" {
		// 读 → 摘 → 写在 taskStateMu 里一次做完（和网页勾选 / 截图同步是同一份文件）。
		// 这里**不能**再嵌一层 mutateTaskState：dropStaleGen 是纯函数，只需要拿到当前状态。
		var gone []string
		err := mutateTaskState(func(state *taskState) (bool, error) {
			gone = dropStaleGen(state, plan.Cutoff)
			if len(gone) == 0 {
				return false, nil
			}
			state.Done = keysOf(sliceToSet(state.Done))
			state.IDs = keysOf(sliceToSet(state.IDs))
			return true, nil
		})
		if err != nil {
			logEvent("quest gen: 摘旧代失败: %v", err)
		} else if len(gone) > 0 {
			dropped = len(gone)
			// 摘掉旧代结论 = 任务列表变了，手机面板下一屏必须是新的。
			invalidatePhoneBoardCache()
		}
	}
	// sweep 是每轮都要做的幂等复核，别每 3 秒刷一行日志。
	if plan.Action != "sweep" || dropped > 0 {
		if err := saveQuestGenState(plan.State); err != nil {
			logEvent("quest gen: 写 %s 失败: %v", questGenFile, err)
			return dropped
		}
		logEvent("quest gen: %s（档案 %s 第 %d 代，截止 %s，摘掉旧代结论 %d 条）",
			plan.Reason, shortProfile(plan.State.Profile), plan.State.Gen, plan.State.Cutoff, dropped)
	}
	return dropped
}

// shortProfile 只留档案 id 的前 8 位，日志里够认人又不刷屏。
func shortProfile(id string) string {
	if len(id) <= 8 {
		return id
	}
	return id[:8]
}

func sliceToSet(list []string) map[string]bool {
	m := make(map[string]bool, len(list))
	for _, v := range list {
		m[v] = true
	}
	return m
}

// questStartupScan 进程启动时先全量读一遍最近的会话目录，把缓存状态建起来；
// 重启后第一次轮询不会「重新发现」上一局的完成事件，也就不会把已完成的任务再报一次。
// 只读不写 —— 启动时不动用户的进度文件，写回交给网页轮询时那一轮。
//
// 历史交任务记录全部记成「已应用」，**包括成功的**：那些进度玩家在游戏/程序里
// 早就勾过了，启动时再补一遍只会把别的存档、别的赛季、程序库里根本没有的任务
// （Fence / 新赛季那约 10%）一股脑塞进 done，进度条和点位层跟着乱
// （v1.1.2 实测：done 从 29 涨到 71，ids 被砍到 50）。
// 真要补历史进度，走「全扫」那条路，不要放在开机自动跑。
func questStartupScan(root string) {
	if root == "" {
		return
	}
	// 先对一次代次账：首次启用会在这里记下 cutoff 并摘掉老日志那批未经确认的结论。
	questGenCheck(root)
	events := scanQuestLogsLimit(root, questStartupDirs)
	questApplied.Lock()
	if questApplied.seen == nil {
		questApplied.seen = map[string]bool{}
	}
	for _, ev := range events {
		// 完成 / 失败：历史里这些结论已经过时或者已被玩家手动处置过，重放会把进度搞乱，
		// 一律记为「已应用」。
		// 接任务（accept）反过来要放行：它只往 ids 里加，且加了以后靠 active 判重，
		// 天然幂等。而且「重启前刚接的任务」只有靠这条路才能补进来 ——
		// 实测 2026.12.06 13:50 接了 8 个任务，旧版把 description 全丢了，
		// 必须让新版本在启动后把这 8 条补进「进行中」。
		if ev.Kind == questAccept {
			continue
		}
		questApplied.seen[ev.ID+"|"+ev.Kind] = true
	}
	questApplied.Unlock()
	// 增量尾巴也顺手对齐到最新一份日志，之后每次都只读新增的字节。
	if path, err := questEventsPath(root); err == nil {
		if _, err := tailQuestLog(path); err == nil {
			logEvent("quest sync: 增量尾巴对齐 %s", limitedPath(path))
		}
	}
	questCache.Lock()
	questCache.events = events
	if len(questCache.events) > 300 {
		questCache.events = questCache.events[len(questCache.events)-300:]
	}
	questCache.Unlock()
	logEvent("quest sync: 启动预热 %d 条任务事件，全部记为已应用（不写进度）", len(events))
}

// 已经应用过的事件（同一任务的同一类事件只处理一次，防每次轮询都报「任务完成」）。
var questApplied struct {
	sync.Mutex
	seen map[string]bool
}

func questSyncApply(root string) questSyncResult {
	// 先把增量尾巴读干净，再取事件列表：页面每 3 秒问一次，如果先取缓存再读尾巴，
	// 紧跟着追加的那几行会落在两轮之间被跳过（实测：13:47:25 那条 fail 就漏报过）。
	// 用「轮询真正关心的那份文件」（受 waterline 过滤），不是最近两天里的任意一份：
	// 否则会跳过新会话、跑去预读一份旧日志，把尾巴指针拽过去，
	// 之后再看新文件时又因为「路径变了」从中间读，接上来的内容反而丢了。
	// 每轮顺手对一次账：转生/换档在游戏里刚发生，这里最快发现。
	questGenCheck(root)
	since := loadStateSyncSince()
	files := questLogFilesSince(root, since)
	if len(files) > 0 {
		path := files[len(files)-1]
		// 先让它按「路径变了 / 开头变了」判断该不该从头读，再单独读这份文件的尾巴。
		questTail.Lock()
		questTailNext(path)
		questTail.Unlock()
		added, err := tailQuestLog(path)
		if err == nil {
			// 预热读到的事件必须立刻进缓存。
			// 以前这里 `if _, err := tailQuestLog(path)` 把整批丢掉了：尾巴已经前进到文件末尾，
			// 紧接着 questEventsSince 再读同一份文件只会拿到 0 条（路径和开头都没变、offset 已到 size），
			// 于是「这一轮读到的事件」既不进列表也进不了进度，永久丢失，直到进程重启。
			// v1.1.29 实测：游戏里交了「主钥匙」，/quest-events 一直是 52 条、不含它，重启才补上。
			if len(added) > 0 {
				questCache.Lock()
				questCache.events = dedupeQuestEvents(append(questCache.events, added...))
				if len(questCache.events) > 300 {
					questCache.events = questCache.events[len(questCache.events)-300:]
				}
				questCache.Unlock()
			}
			questCache.Lock()
			questCache.stamp = "" // 让 questEvents 重新回放缓存
			questCache.Unlock()
		}
	}
	events := questEventsSince(root, since)
	// 旧代的日志结论不往进度里写：这些事件确实发生过，但发生在转生之前 / 别的档里。
	// 顺手记个数，页面上才能解释「交了任务为什么没勾」。
	kept := questFilterByCutoff(events, questCutoff())
	skipped := len(events) - len(kept)
	events = kept
	result := parseQuestApply(root, events)
	result.SkippedOld = skipped
	if result.Changed {
		// 水线抬到「这轮处理过的事件所属的最新那天」，不是「当前会话那天」：
		// 新会话刚开、还没交任务时抬到今天，就等于把今天之前的都作废，
		// 紧接着追加上来的事件会整段落在水线之下被跳过（实测踩过）。
		day := ""
		watermarked := append(append(append([]questEvent{}, result.Added...), result.Failed...), result.Accepted...)
		for _, ev := range watermarked {
			if stamp := eventLogDay(ev); stamp > day {
				day = stamp
			}
		}
		if day != "" && day > since {
			saveStateSyncSince(day)
		}
	}
	return result
}

// eventLogDay 取事件自己日志里的日期（"2026-12-01 14:11:06" → "2026.12.01"）。
// 用事件日期而不是「轮询时最新那个目录的日期」当水线，手头这份进度才是可核对的。
func eventLogDay(ev questEvent) string {
	if len(ev.Time) < 10 {
		return ""
	}
	day := ev.Time[:10]
	if day[4] != '-' || day[7] != '-' {
		return ""
	}
	return day[0:4] + "." + day[5:7] + "." + day[8:10]
}

// questFilterByCutoff 丢掉 cutoff 之前的日志事件。
// cutoff 是「本代起点」，格式和事件时间一样（"2026-12-03 00:31:22"），直接比字符串。
func questFilterByCutoff(events []questEvent, cutoff string) []questEvent {
	if cutoff == "" || len(events) == 0 {
		return events
	}
	kept := make([]questEvent, 0, len(events))
	for _, ev := range events {
		if ev.Time != "" && ev.Time < cutoff {
			continue
		}
		kept = append(kept, ev)
	}
	return kept
}

// stateFileNoSync 记「进度已经补到哪一天的会话日志」，存 tasks-selected.json 的同级文件。
// 没有它的话，「最近两个会话目录里的旧会话」会每轮都被当成新事件重放。
const stateFileNoSync = "quest-sync.json"

func loadStateSyncSince() string {
	raw := loadLayerFile(exeFolder, stateFileNoSync)
	var payload struct {
		Since string `json:"since"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return ""
	}
	return payload.Since
}

func saveStateSyncSince(day string) {
	body, err := json.MarshalIndent(map[string]string{"since": day}, "", "  ")
	if err != nil {
		return
	}
	if err := os.WriteFile(filepath.Join(exeFolder, stateFileNoSync), body, 0o644); err != nil {
		logEvent("quest sync: 写 %s 失败: %v", stateFileNoSync, err)
		return
	}
	logEvent("quest sync: 进度补到 %s 之前的日志（%s）", day, stateFileNoSync)
}

// parseQuestApply 把事件列表落到进度上，返回这次改了什么。
// 和 questSyncApply 分开是为了让「取哪些事件」和「怎么落」两件事各自可测。
func parseQuestApply(root string, events []questEvent) questSyncResult {
	result := questSyncResult{File: limitedPath(root), Count: len(events)}

	// 「这条日志事件是不是已经被算进进度里」的唯一判据是**进度本身**，不是内存里的 seen 表：
	// 完成事件按「进度里有这个任务吗」判，失败事件按「它还在进行中吗」判。
	// 早先用 seen 表当判据，配合启动预热的「全标记已应用」，把「日志里这一刻的真实状态」
	// 和「内存里记没记过」搅在一起，结果是新追加的完成事件一次都进不了进度。
	// 现在的语义：日志说的是自己的历史，进度是现在的状态 —— 日志里完成而进度里还没有就补上，
	// 已经有了就什么都不做（既不重复报，也不撤销玩家手动勾的）。
	//
	// seen 的提交时机（v1.2.87 修）：以前在遍历事件时就地写 questApplied.seen[key] = true，
	// 一旦后面 saveTaskState 失败（火绒锁文件、磁盘满），这条失败/接取事件就**永久丢了**：
	// 内存里已标记「报过」，下一次轮询不会重放，而进度文件里什么都没留下。
	// 现在先把要提交的 key 收集起来，**写盘成功之后**才批量提交。
	//
	// 整段「读 → 改 → 写」在 taskStateMu 里（和网页勾选 / 截图同步串行），
	// 锁的顺序是 taskStateMu → questApplied；反过来没有（questStartupScan 只拿 questApplied），
	// 所以不会死锁。注意 parseQuestApply 和 questGenCheck 是**先后**两次短锁段，
	// 由 questSyncApply 依次调用，不是嵌套。
	var pendingSeen []string
	var unlockIdx *unlockIndex
	err := mutateTaskState(func(state *taskState) (bool, error) {
		done := map[string]bool{}
		for _, id := range state.Done {
			done[id] = true
		}
		active := map[string]bool{}
		for _, id := range state.IDs {
			active[id] = true
		}
		// 先把「这些 key 之前报过没有」一次性取出来，别在整个遍历里攥着 questApplied 的锁。
		questApplied.Lock()
		if questApplied.seen == nil {
			questApplied.seen = map[string]bool{}
		}
		reported := make(map[string]bool, len(events))
		for _, ev := range events {
			if ev.Kind == questFail || ev.Kind == questAccept {
				reported[ev.ID+"|"+ev.Kind] = questApplied.seen[ev.ID+"|"+ev.Kind]
			}
		}
		questApplied.Unlock()
		pendingSeen = pendingSeen[:0]
		for _, ev := range events {
			key := ev.ID + "|" + ev.Kind
			// 失败 / 接任务事件只报一次：这两类没有「进度里有没有」这种可判据的现状，
			// 只能靠 seen 防重。启动预热已经把历史事件全标成 seen，所以历史里的接任务
			// 不会在重启后被重放成一堆「进行中」（v1.1.2 踩过：done 从 29 涨到 71）。
			wasReported := reported[key]
			if ev.Kind == questFail || ev.Kind == questAccept {
				pendingSeen = append(pendingSeen, key)
			}
			switch ev.Kind {
			case questAccept:
				if wasReported {
					continue
				}
				// 接任务：写进「进行中」。两条不做的事：
				//   - 不碰 done（接了就完成的推论是错的）；
				//   - 已完成的任务不再加回 ids（同一任务二次接取只在换档后发生，
				//     那种情况 questGenCheck 会先抬 cutoff 把旧的 done 摘掉）。
				if done[ev.ID] || active[ev.ID] {
					continue
				}
				active[ev.ID] = true
				result.Accepted = append(result.Accepted, ev)
			case questFail:
				if wasReported {
					continue
				}
				// 失败事件和完成事件一个道理：日志说的是「这一刻发生过什么」。
				// 任务在不在 ids 里都先报一次，ids 里有才顺带拿掉。
				delete(active, ev.ID)
				result.Failed = append(result.Failed, ev)
			default:
				// 完成事件：进度里没有就补（不写 seen —— 下次轮询靠 done 判重）。
				if done[ev.ID] {
					continue
				}
				done[ev.ID] = true
				delete(active, ev.ID)
				result.Added = append(result.Added, ev)
			}
		}
		if len(result.Added) == 0 && len(result.Failed) == 0 && len(result.Accepted) == 0 {
			return false, nil
		}
		// 交完任务，它的前置必然也做完了 —— 和手动勾选走同一套推理。
		var justDone []string
		if len(result.Added) > 0 {
			graph := loadQuestGraph(exeFolder)
			seeds := map[string]bool{}
			for _, ev := range result.Added {
				seeds[ev.ID] = true
				justDone = append(justDone, ev.ID)
			}
			// 先按「交任务之前」的 done 算解锁：同一轮交掉两条前置时，
			// 用写回之后的 done 去看，后续任务永远「前置已齐」，永远漏报。
			unlockIdx = loadUnlockIndex(exeFolder)
			result.Unlocks = unlockIdx.unlockedBy(justDone, done, active, 6)
			closePrereqs(graph, seeds, done, active)
		}
		state.Done = keysOf(done)
		state.IDs = keysOf(active)
		// 日志同步进来的记成 log，并打上「哪一代」。转生后这些会被 dropStaleGen 摘掉，
		// 手动勾的和截图识别的不会。
		gen := questCurrentGen()
		for _, ev := range result.Added {
			// forceLog 是给日志同步开的后门：这一条确实是「此刻从日志读到的交任务」，
			// 和老数据的「来源不明」不是一回事 —— 必须敢标 srcLog，否则转生后
			// 它和手动勾的混在一起，永远分不出来该清谁。
			markSourceForce(state, ev.ID, srcLog, ev.Time)
			state.Gens[ev.ID] = gen
		}
		for _, ev := range result.Accepted {
			// 接任务同样记 log + 代次：换档之后这一代接的也不该继续挂着。
			// 走 markSourceForce 而不是手写 —— 它已经保证「manual / shot 永不降级成 log」，
			// 也顺手把 at 填上（dropStaleGen 靠 at 和 cutoff 比大小清旧代）。
			markSourceForce(state, ev.ID, srcLog, ev.Time)
			state.Gens[ev.ID] = gen
		}
		for _, ev := range result.Failed {
			// 失败事件也要落账本，但**不能降级**：已经手勾 / 截图确认过的不动。
			// 以前这里是 `if _, ok := state.Sources[ev.ID]; !ok { state.Sources[...] = srcLog }` ——
			// 老文件读出来 Sources 是 nil map，这一行直接 panic（现在 loadTaskState 已经
			// 保证非 nil，但走 markSourceForce 才是一处收口：nil 保护 + manual/shot 不降级）。
			markSourceForce(state, ev.ID, srcLog, ev.Time)
			if _, ok := state.Gens[ev.ID]; !ok || state.Gens[ev.ID] == genUnknown {
				state.Gens[ev.ID] = gen
			}
		}
		return true, nil
	})
	if err != nil {
		// 写盘失败：pendingSeen 一条都不提交，下一次轮询会把同一批事件重新报出来。
		logEvent("quest sync: save failed: %v", err)
		return result
	}
	// 写盘成功才提交 seen（失败事件/接取事件各报一次）。
	if len(pendingSeen) > 0 {
		questApplied.Lock()
		if questApplied.seen == nil {
			questApplied.seen = map[string]bool{}
		}
		for _, key := range pendingSeen {
			questApplied.seen[key] = true
		}
		questApplied.Unlock()
	}
	if len(result.Added) == 0 && len(result.Failed) == 0 && len(result.Accepted) == 0 {
		// 这一轮没有任何新结论（全是已报过 / 进度里已经有）：没写盘，也就没有 Changed。
		return result
	}
	// 日志交任务/接任务都改了进度，手机面板要立刻反映（不然用户会以为没同步上再点一次）。
	invalidatePhoneBoardCache()
	result.Changed = true
	logEvent("quest sync: done=%d fail=%d accept=%d (events=%d)",
		len(result.Added), len(result.Failed), len(result.Accepted), len(events))
	for _, ev := range result.Added {
		logEvent("quest sync: 完成 %s %s", ev.ID, ev.Name)
	}
	for _, ev := range result.Accepted {
		logEvent("quest sync: 接到 %s %s", ev.ID, ev.Name)
	}
	if line := unlockIdx.describe(result.Unlocks); line != "" {
		logEvent("quest sync: %s", line)
	}
	return result
}

func questEventsPath(root string) (string, error) {
	files := questLogFiles(root)
	if len(files) == 0 {
		return "", errors.New("没找到游戏日志目录或日志文件")
	}
	return files[len(files)-1], nil
}

// questHistory 是「补历史」那条路：往回翻 maxDirs 个会话目录，按类型分类列出记录，
// 让玩家自己决定认哪几条 —— 不在启动时偷偷改进度。
// 分组：new = 还没动过的、done = 进度里已经勾上的、active = 进度里正在做的、unknown = 任务库没有的。
func questHistory(root string, maxDirs int) map[string][]questEvent {
	if maxDirs <= 0 {
		maxDirs = 20
	}
	out := map[string][]questEvent{}
	state := loadTaskState()
	done, active := map[string]bool{}, map[string]bool{}
	for _, id := range state.Done {
		done[id] = true
	}
	for _, id := range state.IDs {
		active[id] = true
	}
	for _, ev := range decorateQuestEvents(scanQuestLogsLimit(root, maxDirs)) {
		key := "new"
		if !ev.Known {
			key = "unknown"
		} else if done[ev.ID] {
			key = "done"
		} else if active[ev.ID] {
			key = "active"
		}
		out[key] = append(out[key], ev)
	}
	return out
}

func limitedPath(p string) string {
	if p == "" {
		return ""
	}
	return filepath.Base(p)
}
