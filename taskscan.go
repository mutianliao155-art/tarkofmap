package main

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// 扫任务：把游戏里「任务」界面的截图交给 Windows 自带的 OCR（Windows.Media.Ocr），
// 再把识别出的文字和 tasks.json 里的任务名做模糊匹配。
// 走 OCR 的原因：游戏日志里没有任务数据（全量 grep quest 零命中），任务列表只能从画面读。
// 两个踩过的坑：1) 不能用 StorageFile（桌面进程无该文件访问权限，报「拒绝访问」）；
// 2) 识别结果会在汉字之间插空格，还会把「撤」认成「撇/轍」，所以匹配前要归一化 + 容错距离。

// ocrScript 是 ocr.ps1 的内容，编译时嵌进 exe（改脚本不用再动 Go 字符串）。
// 脚本读两个环境变量：OCR_IMAGE 要识别的图片路径、OCR_SCALE 放大倍数。
//
//go:embed ocr.ps1
var ocrScript string

// ocrTextMarker 把 PowerShell 的诊断输出和识别正文分开；
// ocrRowsMarker 之后每行带 x/y/w/h（制表符分隔），用来把表格里的格子聚成一条任务行。
const ocrTextMarker = "---TEXT---"
const ocrRowsMarker = "---ROWS---"

// utf16LEBase64 把脚本编码成 powershell -EncodedCommand 需要的 UTF-16LE + base64。
// 中文路径通过环境变量传（命令行参数会被 ANSI 弄坏），所以脚本里不出现路径。
func utf16LEBase64(s string) string {
	units := utf16.Encode([]rune(s))
	buf := make([]byte, len(units)*2)
	for i, u := range units {
		buf[i*2] = byte(u)
		buf[i*2+1] = byte(u >> 8)
	}
	return base64.StdEncoding.EncodeToString(buf)
}

// runOcr 跑同一份 PowerShell OCR 脚本，返回完整 stdout（---TEXT--- 正文 + ---ROWS--- 带坐标的行）。
//
// 超时用自己写的 select 兜住，不再指望 exec 内部：powershell 拉起的 WinRT 子进程会
// 继承 stdout 管道句柄，父进程退出后 Run() 会一直等管道关闭；放大重读那张大图时
// 实测 80 秒都不返回，而扫描是串行的，一张卡住后面所有截图全都不再处理
// （2026-11-28 用户就是「截了图程序一点反应都没有」）。这里到点就放弃等待、
// 顺手把进程树打掉，保证一张图最多占用 timeout。
//
// 管道自己建（不把 bytes.Buffer 塞给 cmd.Stdout）：那样 exec 会自己起两个复制 goroutine，
// 而 cmd.Wait() 要等它们读到 EOF —— 孙进程握着写端时 EOF 永远不来，每超时一张图
// 就永久漏两个 goroutine + 两个句柄（日志里看不出任何异常，只是句柄数一直涨）。
// 现在写端只交给子进程、读端在我们手里：到点先杀树，再显式关读端，读取 goroutine 立刻收尾。
func runOcr(path string, timeout time.Duration, scale float64) (string, error) {
	if scale <= 0 {
		scale = 1
	}
	// 全局只放一个 OCR 进来（见 ocrSlots 的说明）。拿不到闸门时也按 timeout 放弃，
	// 免得一次卡死的 OCR 把后面所有调用无限期堵在这里。
	select {
	case ocrSlots <- struct{}{}:
		defer func() { <-ocrSlots }()
	case <-time.After(timeout):
		return "", fmt.Errorf("OCR 排队超时（%s）：另一个识别还在跑", timeout)
	}
	cmd := exec.Command("powershell.exe",
		"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-EncodedCommand", utf16LEBase64(ocrScript))
	// 只用 CREATE_NO_WINDOW，绝对不能再加 SysProcAttr.HideWindow：
	// HideWindow 下发 STARTF_USESHOWWINDOW + SW_HIDE，powershell 在这种启动方式下
	// 起不了 WinRT 的 OCR（进程一直不返回、也不报错），ui_windows.go:837 记的是同一个坑。
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000}
	cmd.Env = append(os.Environ(), "OCR_IMAGE="+path, "OCR_SCALE="+strconv.FormatFloat(scale, 'f', 2, 64))

	outR, outW, err := os.Pipe()
	if err != nil {
		return "", fmt.Errorf("OCR 管道创建失败：%v", err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		outR.Close()
		outW.Close()
		return "", fmt.Errorf("OCR 管道创建失败：%v", err)
	}
	cmd.Stdout, cmd.Stderr = outW, errW
	start := time.Now()
	if err := cmd.Start(); err != nil {
		outR.Close()
		outW.Close()
		errR.Close()
		errW.Close()
		return "", fmt.Errorf("OCR 启动失败：%v", err)
	}
	// 父进程这侧不再需要写端：留给子进程和它拉起的 WinRT 子进程持有，
	// 它们全部退出后读端才会读到 EOF。
	outW.Close()
	errW.Close()

	var mu sync.Mutex
	var out, errBuf bytes.Buffer
	readersDone := make(chan struct{}, 2)
	readInto := func(r *os.File, dst *bytes.Buffer) {
		defer func() { readersDone <- struct{}{} }()
		buf := make([]byte, 32<<10)
		for {
			n, rerr := r.Read(buf)
			if n > 0 {
				mu.Lock()
				dst.Write(buf[:n])
				mu.Unlock()
			}
			if rerr != nil {
				return
			}
		}
	}
	go readInto(outR, &out)
	go readInto(errR, &errBuf)
	// collect 等两个读取 goroutine 收尾，最多等 d，返回等到几个。
	collect := func(d time.Duration) int {
		done := 0
		timer := time.NewTimer(d)
		defer timer.Stop()
		for done < 2 {
			select {
			case <-readersDone:
				done++
			case <-timer.C:
				return done
			}
		}
		return done
	}

	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	var werr error
	select {
	case werr = <-waited:
	case <-time.After(timeout):
		// 超时：先把整棵树打掉（powershell + 它拉起的 WinRT 子进程），再显式关读端。
		// 只 Kill 父进程不够 —— 孙进程继承着写端，读 goroutine 会一直等 EOF，
		// 这个调用就会永久挂着一个 goroutine 和一个句柄（每张超时的图漏一份）。
		go forceKillTree(cmd.Process.Pid)
		_ = cmd.Process.Kill()
		outR.Close()
		errR.Close()
		collect(2 * time.Second)
		mu.Lock()
		partial := out.Len()
		mu.Unlock()
		logEvent("ocr: scale=%.1f 超过 %s 没读完，放弃这一张（已读 %d 字节）", scale, timeout, partial)
		return "", fmt.Errorf("OCR 超时（%s）", timeout)
	}
	// Wait 回来了说明进程已经退出。读取 goroutine 通常早就读到 EOF；
	// 万一还有孙进程握着写端，这里最多再等 500ms 就拿走输出并关掉读端 ——
	// 绝不能为了「读干净」把调用方再卡住（一条输出流写完就在退出前，500ms 足够排空）。
	if collect(500*time.Millisecond) < 2 {
		outR.Close()
		errR.Close()
		collect(time.Second)
	}
	mu.Lock()
	text, errText := out.String(), errBuf.String()
	mu.Unlock()
	logEvent("ocr: scale=%.1f 用时 %s err=%v 输出=%d 字节", scale, time.Since(start).Round(time.Millisecond), werr, len(text))
	if werr != nil {
		return "", fmt.Errorf("OCR 失败：%v %s", werr, firstLine(errText))
	}
	return text, nil
}

// forceKillTree 异步把 powershell 和它拉起的子进程一起打掉，绝不阻塞调用方。
// taskkill 自己也是控制台程序，不加 CREATE_NO_WINDOW 会在 OCR 超时那一刻闪一个黑框出来。
func forceKillTree(pid int) {
	cmd := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid))
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000}
	_ = cmd.Run()
}

// ocrLines 对一张图跑 Windows OCR，返回按行拆开的识别结果（已去掉首尾空白）。
func ocrLines(path string, timeout time.Duration, scale float64) ([]string, error) {
	text, err := runOcr(path, timeout, scale)
	if err != nil {
		return nil, err
	}
	if i := strings.Index(text, ocrTextMarker); i >= 0 {
		text = text[i+len(ocrTextMarker):]
	}
	if i := strings.Index(text, ocrRowsMarker); i >= 0 {
		text = text[:i]
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(text, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" {
			kept = append(kept, line)
		}
	}
	return kept, nil
}

// scanShot 识别一张任务界面截图：优先用带行坐标的匹配（能把任务名和「进行中/已完成」对上），
// 连行坐标都读不到时退回纯文字匹配（只认得出任务名）。
// 如果发现「有行的编号对不上」（OCR 把「化学品 - 3」读成「化 学 品」，数字被吃掉），
// 就把图放大两倍再读一次 —— 带鱼屏那种 3440 宽的截图放大后数字能认出来。
func scanShot(path string, names []string, timeout time.Duration) ([]scanMatch, []string, int, error) {
	rows, err := ocrRows(path, timeout, 1)
	if err == nil && len(rows) > 0 {
		matches, unknown := matchRowTasks(rows, names)
		if !digitDoubt(rowTexts(rows), names) {
			return matches, unknown, len(rows), nil
		}
		rows2, err2 := ocrRows(path, timeout, 2)
		if err2 == nil && len(rows2) > 0 {
			matches2, unknown2 := matchRowTasks(rows2, names)
			if len(matches2) > len(matches) {
				return matches2, unknown2, len(rows2), nil
			}
		}
		return matches, unknown, len(rows), nil
	}
	lines, err2 := ocrLines(path, timeout, 1)
	if err2 != nil {
		if err != nil {
			return nil, nil, 0, err2
		}
		return nil, nil, 0, err2
	}
	matches, unknown := matchTasks(lines, names)
	return matches, unknown, len(lines), nil
}

// rowTexts 把带坐标的行摊平成文字，给 digitDoubt 用。
func rowTexts(rows []ocrRow) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Text)
	}
	return out
}

// firstLine 取错误信息的第一行，避免把整段 PowerShell 堆栈塞给页面。
func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return s
}

// scanMatch 是「某一行 OCR 文字 → 某个任务」的一次匹配。
type scanMatch struct {
	Name string `json:"name"`
	Text string `json:"text"`
	Dist int    `json:"dist"`
	// Status 是这一行在游戏里显示的状态：done / active / 空（看不出来）。
	Status string `json:"status,omitempty"`
}

// scanReply 是 /scan-tasks 的响应：读到几行、匹配到哪些任务、哪些行没认出来。
type scanReply struct {
	File    string      `json:"file"`
	Lines   int         `json:"lines"`
	Matches []scanMatch `json:"matches"`
	Unknown []string    `json:"unknown"`
	Millis  int64       `json:"ms"`
}

// taskLevelByName 是任务名 → 等级，专给「编号被 OCR 吃掉」时挑段落用。
// 例：游戏里写着「惩罚者 - 1」，OCR 只认出「惩罚者」，这个名字在库里只对应分段的几条，
// 取等级最低的那段（玩家一般从第一段开始做），总比整条丢掉、界面上少一个任务强。
//
// 读它的是 bestNameIn（HTTP 扫描 + 后台截图同步，多个 goroutine 同时在跑），
// 写它的是 taskNames / taskNameIndex（每次扫描前重读 tasks.json）。
// 以前没有任何保护：一边遍历一边被整份替换，Go 会直接抛
// 「fatal error: concurrent map read and map write」—— 那是 runtime 级别的崩溃，
// recover 接不住，整个程序当场没了。现在读写都走 taskLevelMu。
var taskLevelByName = map[string]int{}

// taskLevelByID 记每个任务的等级（同名任务里有的其实是不同等级的不同章节，
// 「新起点」就有 25/30/35/40 四段）。和 taskLevelByName 共用一把锁：
// 两者都是 taskNameIndex 一次写、扫描线程随时读，锁分开没有意义。
var taskLevelByID = map[string]int{}

// taskLevelMu 保护上面两张「名字/ID → 等级」索引表。
var taskLevelMu sync.RWMutex

// setTaskLevels 整份换掉两张索引表（读 tasks.json 之后调）。
func setTaskLevels(byName map[string]int, byID map[string]int) {
	taskLevelMu.Lock()
	if byName != nil {
		taskLevelByName = byName
	}
	if byID != nil {
		taskLevelByID = byID
	}
	taskLevelMu.Unlock()
}

// taskLevelOfName 取一个任务名的等级（没记过就是 0）。
func taskLevelOfName(name string) int {
	taskLevelMu.RLock()
	lv := taskLevelByName[name]
	taskLevelMu.RUnlock()
	return lv
}

// taskLevelOfID 取一个任务 id 的等级（没记过就是 0）。
func taskLevelOfID(id string) int {
	taskLevelMu.RLock()
	lv := taskLevelByID[id]
	taskLevelMu.RUnlock()
	return lv
}

// ocrSlots 是 OCR 子进程的全局闸门：同一时刻只允许一个 powershell 在跑。
//
// 为什么必须串行：一次 OCR 要起 powershell + WinRT，单张就是几百毫秒到几秒；
// 以前「全扫」和「抓一张」/后台截图同步会同时各起一个，CPU 抢满、识别变慢，
// 而慢到超时就会被 forceKillTree 打掉，表现为「扫到一半漏任务」。
// 闸门放在 runOcr 里而不是各个调用点：调用点有六处，漏一处就等于没有。
var ocrSlots = make(chan struct{}, 1)

// taskNames 从 tasks.json 里取任务名（与页面用同一份数据，程序目录的文件优先）。
func taskNames(dir string) []string {
	var payload struct {
		Tasks []struct {
			Name  string `json:"name"`
			Level int    `json:"level"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(loadTasks(dir), &payload); err != nil {
		return nil
	}
	levels := make(map[string]int, len(payload.Tasks))
	names := make([]string, 0, len(payload.Tasks))
	for _, t := range payload.Tasks {
		if strings.TrimSpace(t.Name) != "" {
			names = append(names, t.Name)
			if old, ok := levels[t.Name]; !ok || t.Level < old {
				levels[t.Name] = t.Level
			}
		}
	}
	taskLevelMu.Lock()
	taskLevelByName = levels
	taskLevelMu.Unlock()
	sort.Strings(names)
	return names
}

// ocrFix 把 OCR 常见的错字、异体字拉回正常写法。
var ocrFix = strings.NewReplacer(
	"撇", "撤", "轍", "撤", "撖", "撤", "撤離", "撤离",
	"〇", "0", "Ｏ", "0", "ｌ", "1", "丨", "1",
)

// foldDigits 把全角数字（０-９）和其它 Unicode 十进制数字统一折成半角 ASCII。
// 任务名里的编号被 OCR 认成全角时，stripDigits 与 dropFakeDashes 都按 ASCII 判，
// 折不掉就会多出字符 → 容差 0 → 整行静默丢掉（「湿活 - ２」就是这么丢的）。
func foldDigits(s string) string {
	if !strings.ContainsFunc(s, func(r rune) bool { return r > 0x7f && unicode.IsDigit(r) }) {
		return s
	}
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		if r > 0x7f && unicode.IsDigit(r) {
			// 只有 0-9 十个数字有 ASCII 对应物；罗马数字、上标等不算编号，也一并折掉。
			if d := digitValue(r); d >= 0 {
				return '0' + rune(d)
			}
			return -1
		}
		return r
	}, s)
}

// digitValue 取一个 Unicode 十进制数字的值（'０'→0、'５'→5）；非十进制数字返回 -1。
// unicode 包没有 DigitValue，只能自己按 unicode.Digit 的块表反推：每个数字块的起始就是 0。
func digitValue(r rune) int {
	if r >= '0' && r <= '9' {
		return int(r - '0')
	}
	if r < 0x80 || !unicode.IsDigit(r) {
		return -1
	}
	for _, t := range []*unicode.RangeTable{unicode.Digit} {
		for _, rt := range t.R16 {
			if rt.Stride == 1 && r >= rune(rt.Lo) && r <= rune(rt.Hi) {
				if v := int(r - rune(rt.Lo)); v < 10 {
					return v
				}
			}
		}
		for _, rt := range t.R32 {
			if rt.Stride == 1 && r >= rune(rt.Lo) && r <= rune(rt.Hi) {
				if v := int(r - rune(rt.Lo)); v < 10 {
					return v
				}
			}
		}
	}
	return -1
}

// normOCR 归一化：只留文字和数字并转小写（OCR 会在汉字间插空格、把标点认成杂符）。
func normOCR(s string) string {
	s = ocrFix.Replace(s)
	s = foldDigits(s)
	var b strings.Builder
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			continue
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// runeLen 按字符数算长度（中文任务名必须按 rune 而不是 byte 计）。
func runeLen(s string) int { return len([]rune(s)) }

// editDistance 计算两个字符串的编辑距离；超过 cap 就提前返回 cap+1，省得白算。
//
// 先用 utf8.RuneCountInString 做长度差剪枝：编辑距离至少是字数差，差超过 cap 时
// 连 []rune 都不用转。扫描时是「每条 OCR 行 × 几百个候选名字」，绝大多数候选在这一步
// 就被淘汰，省下的是成片的临时切片（以前每次调用都现转两份 []rune + 两个 DP 切片）。
func editDistance(a, b string, cap int) int {
	la, lb := utf8.RuneCountInString(a), utf8.RuneCountInString(b)
	if d := la - lb; d > cap || -d > cap {
		return cap + 1
	}
	if a == b {
		return 0
	}
	return editDistanceRunes([]rune(a), []rune(b), cap)
}

// editDistanceRunes 是 editDistance 的「已转好 []rune」版本：给在循环外预转一次的
// 调用方（bestNameIn 的任务名表、matchInSlotCats 的槽位类别）复用，避免重复转换。
// 语义与 editDistance(a, b, cap) 完全一致（含长度差剪枝与超 cap 提前返回 cap+1）。
func editDistanceRunes(ar, br []rune, cap int) int {
	if d := len(ar) - len(br); d > cap || -d > cap {
		return cap + 1
	}
	prev := make([]int, len(br)+1)
	cur := make([]int, len(br)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ar); i++ {
		cur[0] = i
		minRow := cur[0]
		for j := 1; j <= len(br); j++ {
			cost := 1
			if ar[i-1] == br[j-1] {
				cost = 0
			}
			v := prev[j-1] + cost
			if x := prev[j] + 1; x < v {
				v = x
			}
			if x := cur[j-1] + 1; x < v {
				v = x
			}
			cur[j] = v
			if v < minRow {
				minRow = v
			}
		}
		if minRow > cap {
			return cap + 1
		}
		prev, cur = cur, prev
	}
	if prev[len(br)] > cap {
		return cap + 1
	}
	return prev[len(br)]
}

// tolerance 是允许的编辑距离：任务名越长，越能容忍认错的字。
// 必须按归一化后的名字算——否则「湿活 - 5」这种带空格/连字符的名字会被当成 6 个字，
// 短得像「一5」的碎片也能凑进来（踩过：把「医疗隐私 - 5」的尾号认成一条名叫「湿活 - 5」的任务）。
func tolerance(name string) int {
	n := runeLen(name)
	switch {
	case n < 4:
		return 0
	case n < 6:
		return 1
	case n < 10:
		return 2
	default:
		return 3
	}
}


// mergeDigitFragments 把「只剩一个尾号」的行并回上一行。
// 游戏任务列表里的「医疗隐私 - 5」经常被 OCR 拆成「医疗隐私」+「一 5」两行，
// 尾号单独一行就再也对不上任务名了。
func mergeDigitFragments(lines []string) []string {
	merged := make([]string, 0, len(lines))
	for _, raw := range lines {
		n := normOCR(raw)
		digitOnly := runeLen(n) <= 2 && strings.ContainsAny(n, "0123456789")
		if digitOnly && len(merged) > 0 {
			prev := normOCR(merged[len(merged)-1])
			if !strings.ContainsAny(prev, "0123456789") && runeLen(prev) >= 2 {
				merged[len(merged)-1] += " " + raw
				continue
			}
		}
		merged = append(merged, raw)
	}
	return merged
}

// matchTasks 把 OCR 行和任务名配对：先看包含关系（OCR 常把任务名和等级/地图粘在一行），
// 再用编辑距离兜底。命中多个任务时取距离最小的；同一任务只保留最准的那一行。
func matchTasks(lines, names []string) ([]scanMatch, []string) {
	lines = mergeDigitFragments(lines)
	normNames := make([]string, len(names))
	for i, n := range names {
		normNames[i] = normOCR(n)
	}
	tab := newScanNameTable(names, normNames)
	best := map[string]scanMatch{}
	unknown := make([]string, 0, len(lines))
	seenUnknown := map[string]bool{}
	// mergeDigitFragments 只调一次：上面已经合并过了，再套一层纯属重复劳动
	//（以前这里写成 `range mergeDigitFragments(lines)`，等于每行都重算一遍）。
	for _, raw := range lines {
		line := normOCR(raw)
		if runeLen(line) < 2 {
			continue
		}
		idx, dist := bestNameInTable(line, tab)
		if idx < 0 {
			if !seenUnknown[line] {
				seenUnknown[line] = true
				unknown = append(unknown, raw)
			}
			continue
		}
		pick := scanMatch{Name: names[idx], Text: raw, Dist: dist}
		if prev, ok := best[pick.Name]; !ok || pick.Dist < prev.Dist {
			best[pick.Name] = pick
		}
	}
	matches := make([]scanMatch, 0, len(best))
	for _, m := range best {
		matches = append(matches, m)
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].Dist != matches[j].Dist {
			return matches[i].Dist < matches[j].Dist
		}
		return matches[i].Name < matches[j].Name
	})
	if len(unknown) > 40 {
		unknown = unknown[:40]
	}
	return matches, unknown
}

// scanNameTable 是「归一化后的任务名表」：bestNameIn 每扫一行都要用到的东西全在这里算好。
//
// 以前 bestNameIn 在 `for _, nn := range normNames` 循环里现算 runeLen(nn)、tolerance(nn)、
// digitRuns(nn)、stripDigits(nn)，还要 editDistance 现转 []rune —— 一条 OCR 行 × 几百个名字，
// 全是同一份数据的重复劳动。一次扫描几百行，这里省下的是几十万次小分配。
type scanNameTable struct {
	names  []string
	norm   []string
	runes  [][]rune
	length []int
	toler  []int
	// digitRuns 是名字里的编号段（digitsAgree 用）；hasDigit 是它的快捷判断。
	digitRuns [][]string
	hasDigit  []bool
	// stripped 是 stripDigits 之后的样子（「编号被整条吃掉」那条兜底比对用）。
	stripped []string
}

func newScanNameTable(names, normNames []string) *scanNameTable {
	n := len(normNames)
	tab := &scanNameTable{
		names:     names,
		norm:      normNames,
		runes:     make([][]rune, n),
		length:    make([]int, n),
		toler:     make([]int, n),
		digitRuns: make([][]string, n),
		hasDigit:  make([]bool, n),
		stripped:  make([]string, n),
	}
	for i, nn := range normNames {
		rs := []rune(nn)
		tab.runes[i] = rs
		tab.length[i] = len(rs)
		tab.toler[i] = tolerance(nn)
		tab.digitRuns[i] = digitRuns(nn)
		tab.hasDigit[i] = len(tab.digitRuns[i]) > 0
		tab.stripped[i] = stripDigits(nn)
	}
	return tab
}

// bestNameIn 在一串归一化文字里找最像的任务名，返回任务名下标和编辑距离；找不到返回 -1。
// 先看包含关系（OCR 常把任务名和等级/地点粘在一行），再用编辑距离兜底。
// 批量比对（一条屏幕几百行）请自己建一次 scanNameTable 再调 bestNameInTable。
func bestNameIn(line string, names, normNames []string) (int, int) {
	return bestNameInTable(line, newScanNameTable(names, normNames))
}

// bestNameInTable 是 bestNameIn 的本体，名字表由调用方在循环外建好。
func bestNameInTable(line string, tab *scanNameTable) (int, int) {
	// OCR 经常把任务名里的连字符认成汉字「一」：「湿活 - 1」→「湿活一1」。
	// 多出来一个字，编辑距离就从 0 变成 1，短名字（容差 0）直接判不中，
	// 界面上就凭空少一条任务。先把「数字前面那个假一」去掉再比。
	if alt := dropFakeDashes(line); alt != line {
		if i, d := bestNameInTable(alt, tab); i >= 0 {
			return i, d
		}
	}
	lineRunes := []rune(line)
	// 这一行的编号段只切一次，不必对每个候选名字重切。
	lineRuns := digitRuns(line)
	idx, best := -1, 1<<30
	for i, nn := range tab.norm {
		if nn == "" {
			continue
		}
		// 名字里的编号必须对得上。Windows OCR 会把「化学品 - 3」读成「化 学 品」，
		// 数字直接吃掉；这时候按编辑距离「化学品」离「化学品 - 1/2/3/4」都是 1，
		// 于是随机挑中一章（踩过：「化学品 - 3」被写成「化学品 - 1」，
		// 界面上的进度就永远对不上）。缺编号的严格比对放到下面的兜底里单独处理。
		if !digitsAgreeRuns(lineRuns, tab.digitRuns[i]) {
			continue
		}
		limit := tab.toler[i]
		dist := 1 << 30
		if line == nn {
			dist = 0
		} else if tab.length[i] >= 4 && strings.Contains(line, nn) {
			dist = 0
		} else {
			dist = editDistanceRunes(lineRunes, tab.runes[i], limit)
		}
		// 距离一样时挑名字更长的那个：「惩 罚 者 - 1」这一格既能被「惩罚者」包含，
		// 也能和「惩罚者 - 1」完全相等；先到先得会让没有编号的那条抢走，
		// 于是游戏里在做 - 1，界面上勾成了别的段。
		if dist <= limit && (dist < best || (dist == best && (idx < 0 || tab.length[i] > tab.length[idx]))) {
			idx, best = i, dist
		}
	}
	if idx >= 0 {
		return idx, best
	}
	// 兜底：整条编号被吃掉（「惩罚者 - 1」读成「惩罚者」）。严格比对会把这一行当没认出来，
	// 界面上就凭空少一个任务 —— 这正是「扫一遍能漏掉几条」的来源。
	// 这里按「去掉数字后同名」找候选：有分段就取等级最低的一段（玩家一般从第一段做起）。
	ls := stripDigits(line)
	if ls == "" || ls != line {
		return -1, best
	}
	cand, candLevel := -1, 0
	// 只有这条兜底路径会读 taskLevelByName，持读锁遍历即可（写者是 taskNames）。
	taskLevelMu.RLock()
	defer taskLevelMu.RUnlock()
	for i, nn := range tab.norm {
		if nn == "" || !tab.hasDigit[i] {
			continue
		}
		if tab.stripped[i] != ls {
			continue
		}
		lv := 0
		if i < len(tab.names) {
			lv = taskLevelByName[tab.names[i]]
		}
		if cand < 0 || lv < candLevel {
			cand, candLevel = i, lv
		}
	}
	if cand >= 0 {
		return cand, 1
	}
	return -1, best
}

// stripDigits 去掉字符串里的阿拉伯数字（含 OCR 认回来的全角数字，normOCR 已归一化成半角）。
func stripDigits(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return -1
		}
		if d := digitValue(r); d >= 0 {
			return -1
		}
		return r
	}, s)
}

// dropFakeDashes 去掉「紧跟着数字的那个一」——OCR 把「湿活 - 1」的连字符读成汉字「一」，
// 于是「湿活一1」既不是「湿活1」也不在容差内。只删「一 后面紧跟数字」这一种，
// 名字里真有的「一」（first blood 那类）不会被误伤。
func dropFakeDashes(s string) string {
	rs := []rune(s)
	out := make([]rune, 0, len(rs))
	for i, r := range rs {
		if r == '一' || r == '—' || r == '–' || r == '－' {
			if i+1 < len(rs) && digitValue(rs[i+1]) >= 0 {
				continue
			}
		}
		out = append(out, r)
	}
	return string(out)
}

// digitRuns 把字符串里每一段连续数字切出来（「ab12c3」→ ["12","3"]）。
// 全角数字按数值折成半角再切，否则「１２」会被当成没编号，让 digitsAgree 放行。
func digitRuns(s string) []string {
	var runs []string
	var cur []rune
	for _, r := range s {
		if d := digitValue(r); d >= 0 {
			cur = append(cur, '0'+rune(d))
			continue
		}
		if len(cur) > 0 {
			runs = append(runs, string(cur))
			cur = cur[:0]
		}
	}
	if len(cur) > 0 {
		runs = append(runs, string(cur))
	}
	return runs
}

// digitsAgree 判断 OCR 文本里的编号和任务名里的编号是否一致。
// 任务名没有编号 → 不限制；任务名有编号而 OCR 文本没有 → 不一致（数字被吃掉了）。
func digitsAgree(line, name string) bool {
	return digitsAgreeRuns(digitRuns(line), digitRuns(name))
}

// digitsAgreeRuns 是 digitsAgree 的「编号段已经切好」版本：
// want（名字那侧的编号段）由 scanNameTable 预先算好，got（这一行）一次切完给所有候选复用。
func digitsAgreeRuns(got, want []string) bool {
	if len(want) == 0 {
		return true
	}
	if len(got) != len(want) {
		return false
	}
	for i := range want {
		if want[i] != got[i] {
			return false
		}
	}
	return true
}

// digitDoubt 判断这一屏有没有「本来能靠编辑距离认出来、却被编号不一致拦下」的行。
// 有的话说明 OCR 把数字吃掉了，值得放大重读一次。
func digitDoubt(texts, names []string) bool {
	normNames := make([]string, len(names))
	for i, n := range names {
		normNames[i] = normOCR(n)
	}
	tab := newScanNameTable(names, normNames)
	for _, t := range texts {
		line := normOCR(t)
		if runeLen(line) < 2 {
			continue
		}
		lineRunes := []rune(line)
		lineRuns := digitRuns(line)
		for i, nn := range tab.norm {
			if nn == "" || digitsAgreeRuns(lineRuns, tab.digitRuns[i]) {
				continue
			}
			limit := tab.toler[i]
			if editDistanceRunes(lineRunes, tab.runes[i], limit) <= limit {
				return true
			}
		}
	}
	return false
}

// ocrRow 是一条 OCR 结果和它在截图里的位置（像素）。
type ocrRow struct {
	X, Y, W, H float64
	Text       string
}

// ocrRows 和 ocrLines 走同一份 PowerShell 脚本，只是读 ---ROWS--- 之后带坐标的那一段。
func ocrRows(path string, timeout time.Duration, scale float64) ([]ocrRow, error) {
	text, err := runOcr(path, timeout, scale)
	if err != nil {
		return nil, err
	}
	if i := strings.Index(text, ocrRowsMarker); i >= 0 {
		text = text[i+len(ocrRowsMarker):]
	} else {
		return nil, fmt.Errorf("OCR 没返回行坐标")
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	rows := make([]ocrRow, 0, 128)
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 5)
		if len(parts) != 5 {
			continue
		}
		x, errX := strconv.ParseFloat(parts[0], 64)
		y, errY := strconv.ParseFloat(parts[1], 64)
		w, errW := strconv.ParseFloat(parts[2], 64)
		h, errH := strconv.ParseFloat(parts[3], 64)
		if errX != nil || errY != nil || errW != nil || errH != nil {
			continue
		}
		body := strings.TrimSpace(parts[4])
		if body == "" {
			continue
		}
		rows = append(rows, ocrRow{X: x, Y: y, W: w, H: h, Text: body})
	}
	return rows, nil
}

// rowBands 把 OCR 行按纵坐标聚成「表格里的一行」，每行内按 x 从左到右拼起来。
// 任务界面一行有 7 个格子（商人/类型/类别/任务/地点/状态/进度），OCR 会把它们当成 7 条独立的行；
// 只有聚成一条，任务名才会和右边的「进行中 / 已完成」出现在同一串文字里。
// ocrBand 是表格里的一行：同一纵向位置上的一组格子，按 x 从左到右排好。
type ocrBand struct {
	Center float64
	Height float64
	Cells  []ocrRow
}

// groupBands 按纵坐标把 OCR 行聚成表格行。
func groupBands(rows []ocrRow) []ocrBand {
	sorted := append([]ocrRow(nil), rows...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Y != sorted[j].Y {
			return sorted[i].Y < sorted[j].Y
		}
		return sorted[i].X < sorted[j].X
	})
	var bands []ocrBand
	for _, r := range sorted {
		cy := r.Y + r.H/2
		placed := false
		for i := range bands {
			tol := bands[i].Height * 0.6
			if tol < 6 {
				tol = 6
			}
			if math.Abs(cy-bands[i].Center) <= tol {
				bands[i].Cells = append(bands[i].Cells, r)
				placed = true
				break
			}
		}
		if !placed {
			h := r.H
			if h < 1 {
				h = 1
			}
			bands = append(bands, ocrBand{Center: cy, Height: h, Cells: []ocrRow{r}})
		}
	}
	for i := range bands {
		sort.Slice(bands[i].Cells, func(a, b int) bool { return bands[i].Cells[a].X < bands[i].Cells[b].X })
	}
	return bands
}

// rowBands 把表格行拼成一行文字（从左上到右下，用 | 分隔格子），用来给人看/给 unknown 列表用。
func rowBands(rows []ocrRow) []string {
	bands := groupBands(rows)
	out := make([]string, 0, len(bands))
	for _, b := range bands {
		parts := make([]string, 0, len(b.Cells))
		for _, r := range b.Cells {
			parts = append(parts, r.Text)
		}
		out = append(out, strings.Join(parts, " | "))
	}
	return out
}

// rowStatus 从一整行文字里判断任务状态。
// 游戏里进行中的任务显示橙色「进行中！」；目标全做完但还没去商人处交任务时，
// 状态列仍然是「进行中！」而进度会变成 100% —— 这是「待交付」，在地图上仍要保留点位。
// 所以判定顺序必须是：状态列的字优先，进度百分比只在状态列没认出来时兜底。
// 进度兜底要容忍 OCR 的排版：实测把「100%」认成「1 00 ％」（数字间空格 + 全角百分号）。
func rowStatus(raw string) string {
	n := normOCR(raw)
	switch {
	case strings.Contains(n, "已完成"):
		return "done"
	case strings.Contains(n, "进行中"):
		return "active"
	case progress100(raw):
		return "done"
	}
	return ""
}

// progress100 判断这一行是不是显示 100% 进度（容忍全角百分号、数字间空格）。
func progress100(raw string) bool {
	s := strings.ReplaceAll(raw, "％", "%")
	s = strings.ReplaceAll(s, " ", "")
	s = strings.ReplaceAll(s, "\u00a0", "")
	return strings.Contains(s, "100%")
}

// matchRowTasks 是带状态版的 matchTasks：先按行聚合格子，再在整行文字里找任务名，
// 同时从同一行里读出「进行中 / 已完成」。
func matchRowTasks(rows []ocrRow, names []string) ([]scanMatch, []string) {
	normNames := make([]string, len(names))
	for i, n := range names {
		normNames[i] = normOCR(n)
	}
	// 名字表一次扫描建一次：几百个格子 × 几百个任务名都共用它。
	tab := newScanNameTable(names, normNames)
	bands := groupBands(rows)
	best := map[string]scanMatch{}
	seen := map[string]bool{}
	unknown := make([]string, 0, len(bands))
	for _, b := range bands {
		if len(b.Cells) == 0 {
			continue
		}
		// 状态在整行里找（任务名和状态是同一行的两个格子）。
		rawParts := make([]string, 0, len(b.Cells))
		hit := -1
		hitDist := 1 << 30
		hitText := ""
		for _, cell := range b.Cells {
			rawParts = append(rawParts, cell.Text)
			// 逐格匹配：任务名单独占一个格子，整行拼起来反而会把短名字淹掉。
			line := normOCR(cell.Text)
			if runeLen(line) < 2 {
				continue
			}
			idx, dist := bestNameInTable(line, tab)
			if idx < 0 {
				continue
			}
			if dist < hitDist {
				hit, hitDist, hitText = idx, dist, cell.Text
			}
		}
		raw := strings.Join(rawParts, " | ")
		if hit < 0 {
			key := normOCR(raw)
			if !seen[key] && len(unknown) < 40 {
				seen[key] = true
				unknown = append(unknown, raw)
			}
			continue
		}
		st := rowStatus(raw)
		m := scanMatch{Name: names[hit], Text: hitText, Dist: hitDist, Status: st}
		cur, ok := best[m.Name]
		if !ok || m.Dist < cur.Dist || (m.Dist == cur.Dist && cur.Status == "" && m.Status != "") {
			best[m.Name] = m
		}
	}
	matches := make([]scanMatch, 0, len(best))
	for _, m := range best {
		matches = append(matches, m)
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].Dist != matches[j].Dist {
			return matches[i].Dist < matches[j].Dist
		}
		return matches[i].Name < matches[j].Name
	})
	return matches, unknown
}


