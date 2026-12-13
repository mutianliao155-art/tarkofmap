package quest

// questgen.go —— 任务进度的「代次」（prestige）与「来源」（source）账本。
//
// 迁移说明（T09b）：本文件原在根目录 questgen.go，语义一字未改，只把标识符导出、
// 目录来源换成 AppDir()。
//
// 为什么要有这层：日志里记的是「历史上这一刻交过这个任务」，但它不告诉你是第几代交的。
// 玩家一转生，同一份日志里 0 转时代交掉的几百个任务，会被下一次补历史原样带进新的进度里，
// 表现就是「刚转生，任务列表已经做完了半张」。
//
// 所以进度文件除了 ids / done，还多记两样东西：
//   - sources：每个 id 是**谁**写进来的（manual 手动勾、shot 截图识别、log 日志同步、prereq 前置推理）
//   - gens：每个 id 属于**第几代**（0=没转生过；-1=来源不明的旧数据，清理时一律保留）
// 转生 / 换档时抬 cutoff，把「日志写的、且属于旧代」的结论一次性丢掉；手动和截图的不动。
//
// 这里的 log 指的是**日志推导出来的结论**，不是「玩家的真实进度」——
// 玩家手动勾的永远比日志权威，清理时不能碰。

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// 来源常量。文件里存短串，屏幕上另有一份中文说法（SourceLabel）。
const (
	SrcManual = "manual" // 用户在网页/手机上手点
	SrcShot   = "shot"   // 截图 OCR 认出来的
	SrcLog    = "log"    // 游戏日志里的交任务记录同步进来的
	SrcPrereq = "prereq" // 前置链推理出来的（做了后面的，前面的必然已做）
)

// GenUnknown 表示「这个 id 是哪一代的说不清」：启用代次之前写进文件的数据都归这里。
// 清理旧代时不碰它 —— 拿不准就不删，宁可多留一条，也不能把真实进度抹掉。
const GenUnknown = -1

// GenTimeLayout 是 cutoff 的格式，和日志里的时间前缀一致，可以直接字符串比大小。
const GenTimeLayout = "2006-01-02 15:04:05"

// QuestGenState 存 tasks-selected.json 同级的小文件里的代次信息。
type QuestGenState struct {
	Profile string `json:"profile,omitempty"` // 当前档案 id（日志里 PrepareSelectedProfileLocally 的 ProfileId）
	Gen     int    `json:"gen"`               // 当前第几代，0 = 还没转生
	Cutoff  string `json:"cutoff,omitempty"`  // 这个时刻之前的日志结论算旧代
}

const questGenFile = "quest-gen.json"

func questGenStatePath() string {
	return filepath.Join(AppDir(), questGenFile)
}

// LoadQuestGenState 读代次账本；读不到/坏文件一律按「0 代、没有截止点」处理。
func LoadQuestGenState() QuestGenState {
	st := QuestGenState{Gen: 0}
	raw, err := os.ReadFile(questGenStatePath())
	if err != nil {
		return st
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return QuestGenState{Gen: 0}
	}
	return st
}

// SaveQuestGenState 原子写代次账本（临时名 + rename）。
func SaveQuestGenState(st QuestGenState) error {
	body, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	path := questGenStatePath()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, body, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// SourceLabel 把来源短串翻成人话，给网页上的标签用。
func SourceLabel(src string) string {
	switch src {
	case SrcManual:
		return "手动"
	case SrcShot:
		return "截图"
	case SrcLog:
		return "日志"
	case SrcPrereq:
		return "前置推理"
	}
	return ""
}

// 日志里的档案切换信号。实测格式（1.0.4.6 起都有）：
//
//	2026-12-02 23:00:01.363|1.3.5.1.48982|Info|output|application|PrepareSelectedProfileLocally ProfileId:670f22650dc91bbd690e2b0a AccountId:7492594
//
// 老版本（0.16.x / 1.0.0.x~1.0.2.x）压根不打这行，所以「读不到 ProfileId」是常态，
// 不能因此把整批日志当成别人的存档丢掉 —— 读不到就按「同一档案、只是升级了」处理。
var profileLoginRe = regexp.MustCompile(`(\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2})\.\d+\|[^|]*\|[^|]*\|[^|]*\|application\|PrepareSelectedProfileLocally ProfileId:([0-9a-f]{24})`)

// profileSample 是一次「读到当前档案」的记录。
type profileSample struct {
	At      string // "2026-12-02 23:00:01"
	Profile string
}

// scanProfileLogins 从若干日志文件里抽「谁在哪一刻登录」。
// 只扫最近这些文件，不为了这个把整个 Logs 目录翻一遍。
func scanProfileLogins(paths []string) []profileSample {
	var out []profileSample
	seen := map[string]bool{}
	for _, path := range paths {
		for _, s := range scanProfileLoginsFile(path) {
			key := s.At + "|" + s.Profile
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, s)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At < out[j].At })
	return out
}

const (
	// profileLoginFullReadMax 以内的文件整份读：一次 ReadFile 比逐行扫快得多。
	profileLoginFullReadMax = 2 << 20
	// profileLoginHeadProbe 是大文件先看的那一段：PrepareSelectedProfileLocally
	// 写在会话启动阶段，正常情况下就落在文件头部。
	profileLoginHeadProbe = 512 << 10
)

// profileLoginFileReads 累计「真正打开过多少份日志」，只给单测判断缓存有没有生效用。
var profileLoginFileReads atomic.Int64

// scanProfileLoginsFile 读一份日志里的登录记录。
func scanProfileLoginsFile(path string) []profileSample {
	profileLoginFileReads.Add(1)
	if info, err := os.Stat(path); err == nil && info.Size() > profileLoginFullReadMax {
		return scanProfileLoginsLarge(path)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return profileLoginsInText(string(raw))
}

// profileLoginsInText 从一段文本里抽登录记录（保持「整份读」时期的语义）。
func profileLoginsInText(text string) []profileSample {
	var out []profileSample
	for _, m := range profileLoginRe.FindAllStringSubmatch(text, -1) {
		out = append(out, profileSample{At: m[1], Profile: m[2]})
	}
	return out
}

// scanProfileLoginsLarge 处理 > 2 MB 的日志：先看头部 512 KB（登录行在会话启动阶段），
// 再按行流式扫全文补全 —— 不把整份 20 MB+ 读成一个 string（那会让内存峰值翻倍，
// 而这里每 3 秒就可能被 /quest-events 的轮询踩一次）。
//
// 为什么头部命中之后仍要扫全文：回档案选择界面会再记一行 PrepareSelectedProfileLocally，
// 只认头部就会把「最近一次登录」取成更早的那次，planQuestGen 的 cutoff 跟着偏
// （换档判定就是比 cutoff）。头部探针省的是「常见的短日志/登录在最前面」那条路的
// 大内存分配，不是提前结束的条件。
func scanProfileLoginsLarge(path string) []profileSample {
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	head := make([]byte, profileLoginHeadProbe)
	n, _ := io.ReadFull(file, head)
	out := profileLoginsInText(string(head[:n]))
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return out
	}
	scan := bufio.NewScanner(file)
	scan.Buffer(make([]byte, 64*1024), 8<<20)
	for scan.Scan() {
		line := scan.Text()
		// 先做一次廉价子串判断，再用正则：日志里 99.9% 的行跟登录无关。
		if !strings.Contains(line, "PrepareSelectedProfileLocally") {
			continue
		}
		out = append(out, profileLoginsInText(line)...)
	}
	return out
}

// profileLoginCache 缓存 scanProfileLogins 的结果。
//
// 为什么必须缓存：QuestGenCheck 启动时调一次、之后每次 /quest-events 轮询（3 秒一次）都调，
// 而它一进来就读最近两个会话目录的 output 日志。实测常驻 6.7 MB/s 的读盘，
// 一局游戏下来几百 MB 白读。登录行只在会话启动那一刻写一次，
// 所以「文件路径 + 大小 + mtime」没变 = 结论没变，直接复用。
var profileLoginCache struct {
	sync.Mutex
	stamp   string
	at      time.Time
	samples []profileSample
}

// profileLoginCacheTTL 是缓存的兜底时间窗（指纹已经覆盖「文件真的变了」，这里只防
// 「改了又改回去」这种指纹相同但内容变了的极端情况）。换成变量是为了单测能缩短它。
var profileLoginCacheTTL = 60 * time.Second

// profileLoginStamp 给这批日志算指纹：路径 + 大小 + mtime。
func profileLoginStamp(paths []string) string {
	var b strings.Builder
	for _, p := range paths {
		b.WriteString(p)
		if info, err := os.Stat(p); err == nil {
			b.WriteByte('|')
			b.WriteString(strconv.FormatInt(info.Size(), 10))
			b.WriteByte('|')
			b.WriteString(info.ModTime().String())
		} else {
			b.WriteString("|missing")
		}
		b.WriteByte(';')
	}
	return b.String()
}

// scanProfileLoginsCached 是 QuestGenCheck 用的入口：指纹没变、时间窗内就不碰磁盘。
func scanProfileLoginsCached(paths []string) []profileSample {
	stamp := profileLoginStamp(paths)
	profileLoginCache.Lock()
	if stamp == profileLoginCache.stamp && time.Since(profileLoginCache.at) < profileLoginCacheTTL {
		out := make([]profileSample, len(profileLoginCache.samples))
		copy(out, profileLoginCache.samples)
		profileLoginCache.Unlock()
		return out
	}
	profileLoginCache.Unlock()

	samples := scanProfileLogins(paths)

	profileLoginCache.Lock()
	profileLoginCache.stamp, profileLoginCache.at = stamp, time.Now()
	profileLoginCache.samples = samples
	profileLoginCache.Unlock()
	out := make([]profileSample, len(samples))
	copy(out, samples)
	return out
}

// questGenPlan 是比对「日志里的档/代」与「文件里记的档/代」之后的处理方案。
type questGenPlan struct {
	Action  string // ""（不用动） | "upgrade"（第一次启用代次） | "reset"（换了档案）
	Profile string // 当前档案
	Gen     int    // 当前代
	Cutoff  string // 只把这个时刻之后的日志算成本代（""=不限）
	Reason  string // 给日志和网页看的一句话
	State   QuestGenState
}

// planQuestGen 决定这一轮要不要抬 cutoff（以及抬到哪）。
//
// 语义：
//   - 文件里还没有 cutoff → 第一次启用（upgrade）：截止点放在「读到的最近一次登录」，
//     读不到就打现在。这样老日志（含 0 转时代那批）不会被当成当前代的结论。
//   - 档案 id 变了 → 换档（reset）：抬到最近一次登录。
//   - 其它情况什么都不做，返回 Action=""。
func planQuestGen(st QuestGenState, samples []profileSample, now time.Time) questGenPlan {
	plan := questGenPlan{State: st}
	latestProfile, latestAt := "", ""
	for _, s := range samples {
		if s.At >= latestAt {
			latestAt, latestProfile = s.At, s.Profile
		}
	}
	plan.Profile = latestProfile
	if latestProfile == "" {
		plan.Profile = st.Profile
	}
	plan.Gen = st.Gen
	genChanged := st.Gen != plan.Gen

	// 截止点取「最近一次登录」：它之后的日志才算本代。
	// 读不到登录行（老版本日志 / 日志目录不在）时退回「现在」，
	// 但这会把升级前的日志全判成旧代 —— 只有连档案都没记过时才敢这么做。
	stamp := latestAt
	if stamp == "" && st.Profile == "" {
		stamp = now.Format(GenTimeLayout)
	}

	floor := stamp

	if st.Cutoff == "" && st.Profile == "" {
		plan.Action = "upgrade"
		plan.Cutoff = floor
		plan.Reason = "首次启用代次记录"
		plan.State = QuestGenState{Profile: plan.Profile, Gen: st.Gen, Cutoff: plan.Cutoff}
		return plan
	}
	if latestProfile != "" && st.Profile != "" && latestProfile != st.Profile {
		plan.Action = "reset"
		plan.Cutoff = floor
		plan.Reason = "换成了另一个档案"
		plan.State = QuestGenState{Profile: latestProfile, Gen: st.Gen, Cutoff: plan.Cutoff}
		return plan
	}
	if st.Profile == "" && latestProfile != "" {
		// 老版本没记过档案，现在读到了：补上，但不改 cutoff（那会把日志结论整批作废）。
		plan.Action = "profile"
		plan.Cutoff = st.Cutoff
		plan.Reason = "补记当前档案"
		plan.State = QuestGenState{Profile: latestProfile, Gen: st.Gen, Cutoff: st.Cutoff}
		return plan
	}
	// 换过的档案 / 别的代次：只要还挂着 cutoff，就再对一次账。
	// 这里不能只看 Action —— 上次摘了一半就崩、或者账本里还有没标代的旧条目，
	// 都得靠每轮重扫补掉；dropStaleGen 是幂等的，没有可摘的就什么都不做。
	//
	// 返回值只反映「截止点 / 档案 / 代次」要不要落盘；清理本身由 QuestGenCheck 每轮做。
	if st.Cutoff != "" && plan.State.Cutoff == st.Cutoff && genChanged == false &&
		plan.State.Profile == st.Profile {
		plan.Action = "sweep"
		plan.Cutoff = st.Cutoff
		return plan
	}
	return plan
}

// currentGenOf 取「当前代次」的兜底实现：dropStaleGen 是纯函数，不带外部状态，
// 所以按 QuestGenState 读一次（读失败就是 0 代）。
func currentGenOf(*TaskState) int {
	return QuestCurrentGen()
}

// dropStaleGen 把「由日志/前置推理写进来、且属于旧代」的条目从进度里摘掉。
// 手动勾的和截图识别的**一律保留** —— 它们是玩家自己看着办的，比日志权威。
// gen 缺失（变启用代次之前的数据）也保留：拿不准就不删。
//
// 返回被摘掉的 id（已完成 + 进行中），给日志和网页提示用。
func dropStaleGen(state *TaskState, cutoff string) []string {
	if state == nil || cutoff == "" {
		return nil
	}
	old := func(id string) bool {
		// 代次号只用来区分「说不清」（-1）和「明确属于某代」；真正决定新旧的是下面那个
		// 写入时刻 at —— cutoff 一抬（换档 / 转生）它立刻过期，不需要有人去改代次号。
		switch state.Sources[id] {
		case SrcLog, SrcPrereq:
		default:
			return false
		}
		if g, ok := state.Gens[id]; ok && g != GenUnknown {
			// 有明确代次号：比当前代旧就摘（-1 之外的整数才算数）。
			// **但 cutoff 已经抬到写入时刻之后时，这条也过期了** —— 换档/转生就是这么工作的，
			// 而代次号只有玩家手动「升一代」才会变，不能只靠它。
			if g < currentGenOf(state) {
				return true
			}
			if at := state.At[id]; at == "" || at < cutoff {
				return true
			}
			return false
		}
		// 没标代次的（账本上线前写进来的）：用写入时刻判 —— 早于 cutoff 就是旧代。
		at := state.At[id]
		if at != "" && at >= cutoff {
			return false
		}
		return true
	}
	var dropped []string
	keepIDs := state.IDs[:0]
	for _, id := range state.IDs {
		if old(id) {
			dropped = append(dropped, id)
			continue
		}
		keepIDs = append(keepIDs, id)
	}
	state.IDs = keepIDs
	keepDone := state.Done[:0]
	for _, id := range state.Done {
		if old(id) {
			dropped = append(dropped, id)
			continue
		}
		keepDone = append(keepDone, id)
	}
	state.Done = keepDone
	for _, id := range dropped {
		delete(state.Sources, id)
		delete(state.Gens, id)
		delete(state.At, id)
	}
	return dropped
}

// MarkSource 记一条「这个 id 是谁写进来的、属于哪一代、什么时候」。
//
// 优先级：manual / shot（玩家自己确认的）> log / prereq（自动推的）> 空（老数据，说不清）。
// 已经在文件里的手动/截图标记永远不会被日志覆盖 —— 玩家点过的就是点过了。
//
// 「老数据保持来源不明」这条只管 **zip 起来的回填**（见 backfillSource）：
// 日志同步这一刻写进去的结论，当前代次是明确的，必须敢标 SrcLog，
// 否则转生以后它和手动勾的混在一起，永远分不出来。
func MarkSource(state *TaskState, id, src, gen string) {
	markSourceBackfill(state, id, src, gen, false)
}

// backfillSource 给「来源账本上线之前就存在」的条目补分类：只改说不清的那些。
func backfillSource(state *TaskState, id, src, gen string) {
	markSourceBackfill(state, id, src, gen, true)
}

// markSourceForce 是日志同步专用的：它读到的是「此刻这一条」，来源不容置疑，
// 所以直接覆盖成 SrcLog（只保留 manual：玩家自己的勾永不降级）。
// 用 MarkSource 的话，老数据（sources 里还是空）会被当成「来源不明」跳过，
// 结果每交一个老任务都留不下账，转生后清不干净。
func markSourceForce(state *TaskState, id, src, gen string) {
	if state == nil || id == "" {
		return
	}
	if state.Sources[id] == SrcManual || state.Sources[id] == SrcShot {
		return
	}
	if state.Sources == nil {
		state.Sources = map[string]string{}
	}
	if state.Gens == nil {
		state.Gens = map[string]int{}
	}
	if state.At == nil {
		state.At = map[string]string{}
	}
	state.Sources[id] = src
	state.Gens[id] = parseGen(gen)
	if state.At[id] == "" || gen != "" {
		state.At[id] = gen
	}
}

func markSourceBackfill(state *TaskState, id, src, gen string, backfill bool) {
	if state == nil || id == "" {
		return
	}
	if state.Sources == nil {
		state.Sources = map[string]string{}
	}
	if state.Gens == nil {
		state.Gens = map[string]int{}
	}
	if state.At == nil {
		state.At = map[string]string{}
	}
	prev := state.Sources[id]
	switch {
	case prev == SrcManual || prev == SrcShot:
		// 玩家自己确认过的来源更权威，不降级。
		return
	case prev == src && !backfill:
		// 已经标好了，别每轮都改写时刻（时刻要留在「第一次写进来」那天）。
		return
	case backfill && prev != "":
		// 回填只补「还空着」的，已经有来源的（比如日志写进来的）不动。
		return
	case prev == "" && (src == SrcLog || src == SrcPrereq):
		if backfill && prev == "" && state.Sources[id] != "" {
			return
		}
	}
	state.Sources[id] = src
	g, ok := state.Gens[id]
	if !ok || g == GenUnknown {
		state.Gens[id] = parseGen(gen)
	}
	if state.At[id] == "" || !backfill && state.Sources[id] == src && g == GenUnknown {
		state.At[id] = gen
	}
}

// parseGen 从 "0" / "1" 这种字符串取代次；取不到按「说不清」处理。
func parseGen(s string) int {
	if s == "" {
		return GenUnknown
	}
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return GenUnknown
		}
		n = n*10 + int(r-'0')
		if n > 99 {
			return GenUnknown
		}
	}
	return n
}
