package main

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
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

// imageWidth 读一张图的像素宽度（只解文件头，不解整张图）。
// 切列要靠「格子 x / 图宽」判断左右，所以列 splitColumns 之前必须先拿到原图宽度。
// 读不到（文件不存在、格式不认识、被占用）返回 0 —— 调用方一律按「无从切列」处理，
// 退回整行逐格的旧路径，绝不因为拿不到宽度就把这张图整张丢掉。
func imageWidth(path string) int {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return 0
	}
	return cfg.Width
}

// scanShot 识别一张任务界面截图：优先用带行坐标的匹配（能把任务名和「进行中/已完成」对上），
// 连行坐标都读不到时退回纯文字匹配（只认得出任务名）。
// 如果发现「有行的编号对不上」（OCR 把「化学品 - 3」读成「化 学 品」，数字被吃掉），
// 就把图放大两倍再读一次 —— 带鱼屏那种 3440 宽的截图放大后数字能认出来。
func scanShot(path string, names []string, timeout time.Duration) ([]scanMatch, []string, int, error) {
	rows, err := ocrRows(path, timeout, 1)
	if err == nil && len(rows) > 0 {
		// 宽度只读一次：切列靠「格子 x / 图宽」，1.0 与 2.0 两档 OCR 的坐标都已除回原图，
		// 用的是同一个宽度。读不到宽度（0）时 matchRowTasksW 自动走整行逐格回退。
		width := imageWidth(path)
		matches, unknown := matchRowTasksW(rows, names, width)
		if !digitDoubt(rowTexts(rows), names) {
			return matches, unknown, len(rows), nil
		}
		rows2, err2 := ocrRows(path, timeout, 2)
		if err2 == nil && len(rows2) > 0 {
			matches2, unknown2 := matchRowTasksW(rows2, names, width)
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

// ocrWord 是 ---ROWS--- 里附带的一个词：词框 + 词文本。
// 只在 ocr.ps1 附了词表时才有值（见 ocrRow.Words），用来把「并排画在同一行的两个标签」拆开。
type ocrWord struct {
	X, Y, W, H float64
	Text       string
}

// ocrRow 是一条 OCR 结果和它在截图里的位置（像素）。
type ocrRow struct {
	X, Y, W, H float64
	Text       string
	// Words 是这一行的词表，可选：老脚本（或词数为 0/1、或词表畸形）时恒为 nil，
	// 此时 Text 就是整行原文，行为与改造前完全一致。
	Words []ocrWord
}

// ocr.ps1 把词表附在第 5 列**内部**：<行文本>\x1e W:x,y,w,h \x1f 词 \x1e W:... \x1f 词
// 用控制符而不是新增制表符列，是为了让下面 SplitN(line, "\t", 5) 的切列逻辑一个字节都不用改。
const (
	ocrWordSep      = '\x1e' // 词条分隔
	ocrWordFieldSep = '\x1f' // 词框与词文本的分隔
)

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
	return parseOcrRows(text), nil
}

// parseOcrRows 解析 ---ROWS--- 之后的正文：每行 `x\ty\tw\th\ttext[词表]`。
func parseOcrRows(text string) []ocrRow {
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
		body, words := splitOcrWords(parts[4])
		if body == "" {
			continue
		}
		rows = append(rows, ocrRow{X: x, Y: y, W: w, H: h, Text: body, Words: words})
	}
	return rows
}

// splitOcrWords 从第 5 列里剥出词表。
//
// 判定是**全有或全无**：第 2 段起必须每一段都严格形如 `W:x,y,w,h\x1f词`（4 个合法浮点数 +
// 非空词）。只要有一段不合法，就整体按旧 5 列处理 —— Text 保留整串原文、Words 为 nil。
// 半解析出来的词表会让「按词间距拆并排标签」在错误的坐标上切一刀，比不拆更糟。
func splitOcrWords(raw string) (string, []ocrWord) {
	if !strings.ContainsRune(raw, ocrWordSep) {
		return strings.TrimSpace(raw), nil
	}
	segs := strings.Split(raw, string(ocrWordSep))
	if len(segs) < 2 {
		return strings.TrimSpace(raw), nil
	}
	words := make([]ocrWord, 0, len(segs)-1)
	for _, seg := range segs[1:] {
		w, ok := parseOcrWord(seg)
		if !ok {
			return strings.TrimSpace(raw), nil
		}
		words = append(words, w)
	}
	return strings.TrimSpace(segs[0]), words
}

// parseOcrWord 解析单条 `W:x,y,w,h\x1f词`。任何一个字段不合规就返回 false。
func parseOcrWord(seg string) (ocrWord, bool) {
	i := strings.IndexRune(seg, ocrWordFieldSep)
	if i < 0 {
		return ocrWord{}, false
	}
	head, text := seg[:i], seg[i+1:]
	if !strings.HasPrefix(head, "W:") {
		return ocrWord{}, false
	}
	nums := strings.Split(head[2:], ",")
	if len(nums) != 4 {
		return ocrWord{}, false
	}
	var v [4]float64
	for j, s := range nums {
		f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return ocrWord{}, false
		}
		v[j] = f
	}
	if strings.TrimSpace(text) == "" {
		return ocrWord{}, false
	}
	return ocrWord{X: v[0], Y: v[1], W: v[2], H: v[3], Text: text}, true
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

// 任务界面表格的列位置，按「格子在截图里的相对 x」划分（实测 2560 宽截图上的任务页）。
// 为什么要按列切：整行拼起来之后，任务名左边那几列（类型/类别/地点）里的字会参与
// 任务名匹配，任务名右边那一大块（进度、剩余时间）也会；于是「地点名被认成任务名」
// 和「左边一列残留的『已完成』被当成这一行的状态」都会发生。切列之后只有名称列
// 参与 bestNameInTable、只有状态列决定状态，其余格子只用来拼「未认出行」给人看。
const (
	// colNameMax 是名称列的右边界：x/width 超过这里的不可能是任务名。
	colNameMax = 0.36
	// colStatusLo / colStatusHi 是状态列的水平范围（状态锚点只在这条带子里找）。
	colStatusLo = 0.38
	colStatusHi = 0.58
	// colRightDrop 是右半屏丢弃线：超过这里的格子一律不参与名称候选（进度/时间列）。
	colRightDrop = 0.52
	// colMinWidth 是最小可信宽度：比它窄的图多半是缩略图/被缩放过的图，
	// 相对坐标不再对应真实列位置，宁可不切列、走整行回退。
	colMinWidth = 480
)

// statusAnchorWords 是状态列可能出现的开头词（「进行中！」「已完成 ✓」这类都带尾巴，
// 所以按前缀比，不按整串相等比）。
var statusAnchorWords = []string{"已完成", "进行中", "已失败", "失败", "已放弃", "放弃", "已锁定"}

// rowCols 是一条表格行切列之后的结果：名称列是哪一格、状态列是哪一格。
// Name/Status 是 b.Cells 里格子的指针（nil 表示这一行没认出这一列），Band 留着原行，
// 方便调用方在只切出一列时还能看到整行。
type rowCols struct {
	Name   *ocrRow
	Status *ocrRow
	Band   ocrBand
	Valid  bool
}

// splitColumns 把一条表格行按相对 x 切成「名称列 + 状态列」。
// width 是原图像素宽（imageWidth 读的）；width <= colMinWidth 时直接返回 Valid=false，
// 调用方必须退回整行逐格的旧路径 —— 那种图上的相对坐标不可信。
//
// 名称列不是「第一个像名字的格子」：中间那几列（地点/类别）也可能是 2 个以上的汉字，
// 所以候选要求 x/width <= colNameMax，再按「离这一行中心线最近」挑 —— 有状态锚点时
// 中心线取锚点的纵向中心（同一行的格子纵距最小），没有时才用整行中心。
func splitColumns(b ocrBand, width int) rowCols {
	out := rowCols{Band: b}
	if width <= colMinWidth {
		return out
	}
	w := float64(width)
	// 1) 状态锚点：状态列范围内、文字以状态词开头的那一格。
	for i := range b.Cells {
		c := &b.Cells[i]
		pos := c.X / w
		if pos < colStatusLo || pos > colStatusHi {
			continue
		}
		n := normOCR(c.Text)
		for _, word := range statusAnchorWords {
			if strings.HasPrefix(n, word) {
				out.Status = c
				break
			}
		}
		if out.Status != nil {
			break
		}
	}
	// 2) 名称列：只在中左区域找，取离中心线纵向最近的那一格。
	mid := b.Center
	if out.Status != nil {
		mid = out.Status.Y + out.Status.H/2
	}
	bestDist := math.Inf(1)
	for i := range b.Cells {
		c := &b.Cells[i]
		pos := c.X / w
		// 右半屏（进度/剩余时间）先整块丢掉，再看是否落在名称列里。
		if pos > colRightDrop {
			continue
		}
		if pos > colNameMax {
			continue
		}
		// 单字（「✓」「1」这种）不可能是任务名，参与候选只会把真名字挤掉。
		if runeLen(normOCR(c.Text)) < 2 {
			continue
		}
		d := math.Abs(c.Y + c.H/2 - mid)
		if out.Name == nil || d < bestDist {
			out.Name, bestDist = c, d
		}
	}
	out.Valid = out.Name != nil || out.Status != nil
	return out
}

// statusOf 把一个状态锚点格子翻成 done/active/空。
// 复用 rowStatus 而不是另写一套判定：状态词的识别口径只有一处，
// 两处各写一份必然有一天「整行认得出、切列后认不出」。
func statusOf(anchor *ocrRow) string {
	if anchor == nil {
		return ""
	}
	return rowStatus(anchor.Text)
}

// matchRowTasks 是带状态版的 matchTasks：先按行聚合格子，再在整行文字里找任务名，
// 同时从同一行里读出「进行中 / 已完成」。
//
// 这里是 width=0 的兼容包装：不知道图宽就走整行逐格的老路径，所有既有调用点
// （单测、回放）行为完全不变。真实扫描走 matchRowTasksW，由它带上图宽去切列。
func matchRowTasks(rows []ocrRow, names []string) ([]scanMatch, []string) {
	return matchRowTasksW(rows, names, 0)
}

// matchRowTasksW 是 matchRowTasks 的切列版：width 是原图像素宽（0 表示不知道）。
//
// 切得出名称列时，这一行只拿名称列那一格去比 bestNameInTable，状态只认状态列；
// 切不出来（图太窄、这一行没落进列带里）时退回原来的整行逐格路径 ——
// 宁可多认，也不能因为「切列失败」把整行丢掉。
func matchRowTasksW(rows []ocrRow, names []string, width int) ([]scanMatch, []string) {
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
		// 整行文字只用来记「未认出行」，给人看的时候要能看见这一行全部格子。
		rawParts := make([]string, 0, len(b.Cells))
		for _, cell := range b.Cells {
			rawParts = append(rawParts, cell.Text)
		}
		raw := strings.Join(rawParts, " | ")

		hit := -1
		hitDist := 1 << 30
		hitText := ""
		st := ""
		if cols := splitColumns(b, width); cols.Valid && cols.Name != nil {
			// 切列路径：只有名称列那一格参与匹配。
			// 逐格比整行好 —— 任务名单独占一个格子，整行拼起来会把短名字淹掉；
			// 但不该把旁边几列的字也塞进来当候选（地点「海关」离任务名只差一个字）。
			if line := normOCR(cols.Name.Text); runeLen(line) >= 2 {
				if idx, dist := bestNameInTable(line, tab); idx >= 0 {
					hit, hitDist, hitText = idx, dist, cols.Name.Text
				}
			}
			// 状态只认状态列：名称列左边常有残留的「已完成」字样，
			// 拿整行去 rowStatus 会把这一行判成已完成。
			st = statusOf(cols.Status)
		} else {
			// 回退路径：整行逐格找最像的名字，状态从整行文字里读（原行为）。
			for _, cell := range b.Cells {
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
			st = rowStatus(raw)
		}
		if hit < 0 {
			key := normOCR(raw)
			if !seen[key] && len(unknown) < 40 {
				seen[key] = true
				unknown = append(unknown, raw)
			}
			continue
		}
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


