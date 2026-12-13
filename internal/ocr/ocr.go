package ocr

// ocr.go —— Windows OCR（Windows.Media.Ocr）执行引擎（目录模块化重构阶段 1，L0 基础设施）。
//
// 以前这套代码散在根目录两处：执行链路（ocrScript / runOcr / ocrSlots / forceKillTree /
// ocrLines / ocrRows / parseOcrRows / splitOcrWords / parseOcrWord / imageWidth / firstLine /
// ocrWord / ocrRow）在 taskscan.go，双档缩放合并（ocrRowsMulti / mergeOCRRowScales /
// ocrMultiMinBudget）在 phone_snap.go。后者的 mergeOCRRowScales 直接调 normPhoneName
// （物品匹配域），于是 phone_snap / taskscan / peek_match 谁也没法脱离根目录共享 OCR 能力。
//
// 现在统一收到这里，并把「哪条文本更完整」这件事改成注入 scoreFn —— 本包因此不再认识
// 任何业务域的归一化函数。
//
// 依赖分层铁律：只许 import Go 标准库与 tarkovmap/internal/fsutil。

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	_ "image/jpeg" // 截图是 png/jpeg：ImageWidth 只解文件头，注册解码器就够
	_ "image/png"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"tarkovmap/internal/fsutil"
)

// TextMarker 把 PowerShell 的诊断输出和识别正文分开；
// RowsMarker 之后每行带 x/y/w/h（制表符分隔），用来把表格里的格子聚成一条任务行。
const TextMarker = "---TEXT---"
const RowsMarker = "---ROWS---"

// MultiMinBudget 是「跑不跑第二档 2.0」的剩余时间下限。
// 第二档只有在整次识别的剩余预算 ≥ 它时才跑；不够就直接用第一档的结果，
// 而不是拿一个「反正会超时」的预算再硬跑一遍。
const MultiMinBudget = 3 * time.Second

// script 是 ocr.ps1 的内容，由宿主在 init() 里注入（编译时 //go:embed 进 exe，改脚本不用再动 Go 字符串）。
// 脚本读两个环境变量：OCR_IMAGE 要识别的图片路径、OCR_SCALE 放大倍数。
//
// 为什么是注入而不是本包自己 embed：ocr.ps1 必须留在仓库根目录（文档与手工复核命令
// 都写 `.\ocr.ps1`），子包 embed 不到父目录的文件。加锁是因为注入发生在 init()、
// 读取发生在工作 goroutine，读写跨 goroutine。
var (
	scriptMu sync.RWMutex
	script   string
)

// SetScript 注入 OCR 脚本正文（根包 init() 里调一次）。
func SetScript(s string) {
	scriptMu.Lock()
	script = s
	scriptMu.Unlock()
}

// currentScript 读一次当前脚本正文。
func currentScript() string {
	scriptMu.RLock()
	s := script
	scriptMu.RUnlock()
	return s
}

// UTF16LEBase64 把脚本编码成 powershell -EncodedCommand 需要的 UTF-16LE + base64。
// 中文路径通过环境变量传（命令行参数会被 ANSI 弄坏），所以脚本里不出现路径。
func UTF16LEBase64(s string) string {
	units := utf16.Encode([]rune(s))
	buf := make([]byte, len(units)*2)
	for i, u := range units {
		buf[i*2] = byte(u)
		buf[i*2+1] = byte(u >> 8)
	}
	return base64.StdEncoding.EncodeToString(buf)
}

// ocrSlots 是 OCR 子进程的全局闸门：同一时刻只允许一个 powershell 在跑。
//
// 为什么必须串行：一次 OCR 要起 powershell + WinRT，单张就是几百毫秒到几秒；
// 以前「全扫」和「抓一张」/后台截图同步会同时各起一个，CPU 抢满、识别变慢，
// 而慢到超时就会被 forceKillTree 打掉，表现为「扫到一半漏任务」。
// 闸门放在 Run 里而不是各个调用点：调用点有六处，漏一处就等于没有。
var ocrSlots = make(chan struct{}, 1)

// Run 跑同一份 PowerShell OCR 脚本，返回完整 stdout（---TEXT--- 正文 + ---ROWS--- 带坐标的行）。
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
func Run(path string, timeout time.Duration, scale float64) (string, error) {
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
		"-EncodedCommand", UTF16LEBase64(currentScript()))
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
		fsutil.LogEvent("ocr: scale=%.1f 超过 %s 没读完，放弃这一张（已读 %d 字节）", scale, timeout, partial)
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
	fsutil.LogEvent("ocr: scale=%.1f 用时 %s err=%v 输出=%d 字节", scale, time.Since(start).Round(time.Millisecond), werr, len(text))
	if werr != nil {
		return "", fmt.Errorf("OCR 失败：%v %s", werr, FirstLine(errText))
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

// Lines 对一张图跑 Windows OCR，返回按行拆开的识别结果（已去掉首尾空白）。
func Lines(path string, timeout time.Duration, scale float64) ([]string, error) {
	text, err := Run(path, timeout, scale)
	if err != nil {
		return nil, err
	}
	if i := strings.Index(text, TextMarker); i >= 0 {
		text = text[i+len(TextMarker):]
	}
	if i := strings.Index(text, RowsMarker); i >= 0 {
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

// ImageWidth 读一张图的像素宽度（只解文件头，不解整张图）。
// 切列要靠「格子 x / 图宽」判断左右，所以列 splitColumns 之前必须先拿到原图宽度。
// 读不到（文件不存在、格式不认识、被占用）返回 0 —— 调用方一律按「无从切列」处理，
// 退回整行逐格的旧路径，绝不因为拿不到宽度就把这张图整张丢掉。
func ImageWidth(path string) int {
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

// FirstLine 取错误信息的第一行，避免把整段 PowerShell 堆栈塞给页面。
func FirstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return s
}

// Word 是 ---ROWS--- 里附带的一个词：词框 + 词文本。
// 只在 ocr.ps1 附了词表时才有值（见 Row.Words），用来把「并排画在同一行的两个标签」拆开。
type Word struct {
	X, Y, W, H float64
	Text       string
}

// Row 是一条 OCR 结果和它在截图里的位置（像素）。
type Row struct {
	X, Y, W, H float64
	Text       string
	// Words 是这一行的词表，可选：老脚本（或词数为 0/1、或词表畸形）时恒为 nil，
	// 此时 Text 就是整行原文，行为与改造前完全一致。
	Words []Word
}

// ocr.ps1 把词表附在第 5 列**内部**：<行文本>\x1e W:x,y,w,h \x1f 词 \x1e W:... \x1f 词
// 用控制符而不是新增制表符列，是为了让下面 SplitN(line, "\t", 5) 的切列逻辑一个字节都不用改。
const (
	wordSep      = '\x1e' // 词条分隔
	wordFieldSep = '\x1f' // 词框与词文本的分隔
)

// Rows 和 Lines 走同一份 PowerShell 脚本，只是读 ---ROWS--- 之后带坐标的那一段。
func Rows(path string, timeout time.Duration, scale float64) ([]Row, error) {
	text, err := Run(path, timeout, scale)
	if err != nil {
		return nil, err
	}
	if i := strings.Index(text, RowsMarker); i >= 0 {
		text = text[i+len(RowsMarker):]
	} else {
		return nil, fmt.Errorf("OCR 没返回行坐标")
	}
	return ParseRows(text), nil
}

// ParseRows 解析 ---ROWS--- 之后的正文：每行 `x\ty\tw\th\ttext[词表]`。
func ParseRows(text string) []Row {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	rows := make([]Row, 0, 128)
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
		body, words := splitWords(parts[4])
		if body == "" {
			continue
		}
		rows = append(rows, Row{X: x, Y: y, W: w, H: h, Text: body, Words: words})
	}
	return rows
}

// splitWords 从第 5 列里剥出词表。
//
// 判定是**全有或全无**：第 2 段起必须每一段都严格形如 `W:x,y,w,h\x1f词`（4 个合法浮点数 +
// 非空词）。只要有一段不合法，就整体按旧 5 列处理 —— Text 保留整串原文、Words 为 nil。
// 半解析出来的词表会让「按词间距拆并排标签」在错误的坐标上切一刀，比不拆更糟。
func splitWords(raw string) (string, []Word) {
	if !strings.ContainsRune(raw, wordSep) {
		return strings.TrimSpace(raw), nil
	}
	segs := strings.Split(raw, string(wordSep))
	if len(segs) < 2 {
		return strings.TrimSpace(raw), nil
	}
	words := make([]Word, 0, len(segs)-1)
	for _, seg := range segs[1:] {
		w, ok := parseWord(seg)
		if !ok {
			return strings.TrimSpace(raw), nil
		}
		words = append(words, w)
	}
	return strings.TrimSpace(segs[0]), words
}

// parseWord 解析单条 `W:x,y,w,h\x1f词`。任何一个字段不合规就返回 false。
func parseWord(seg string) (Word, bool) {
	i := strings.IndexRune(seg, wordFieldSep)
	if i < 0 {
		return Word{}, false
	}
	head, text := seg[:i], seg[i+1:]
	if !strings.HasPrefix(head, "W:") {
		return Word{}, false
	}
	nums := strings.Split(head[2:], ",")
	if len(nums) != 4 {
		return Word{}, false
	}
	var v [4]float64
	for j, s := range nums {
		f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return Word{}, false
		}
		v[j] = f
	}
	if strings.TrimSpace(text) == "" {
		return Word{}, false
	}
	return Word{X: v[0], Y: v[1], W: v[2], H: v[3], Text: text}, true
}

// MergeRowScales 合并两个缩放档位的 OCR 结果。
// 同一位置（±24px）认出的文本，取「分数更高」的那一条 —— 「6L2ø」和「6L23」同时存在时保留后者；
// 位置不同的全留，因为 2.0 档确实能读到 1.0 档漏掉的格子（「绳索」只在 2.0 出现）。
//
// scoreFn 是「哪条文本更可信」的判据，由宿主注入（根包传 normPhoneName 之后的字数，
// 与迁移前逐字等价）。nil 时回落到「去掉首尾空白后的字数」—— 本包不再认识任何业务域归一化函数。
func MergeRowScales(a, b []Row, scoreFn func(string) int) []Row {
	score := func(s string) int {
		if scoreFn == nil {
			return utf8.RuneCountInString(strings.TrimSpace(s))
		}
		return scoreFn(s)
	}
	out := make([]Row, 0, len(a)+len(b))
	out = append(out, a...)
	for _, r := range b {
		dup := -1
		for i, o := range out {
			dx, dy := o.X-r.X, o.Y-r.Y
			if dx < 0 {
				dx = -dx
			}
			if dy < 0 {
				dy = -dy
			}
			if dx <= 24 && dy <= 24 {
				dup = i
				break
			}
		}
		if dup < 0 {
			out = append(out, r)
			continue
		}
		if score(r.Text) > score(out[dup].Text) {
			out[dup] = r
		}
	}
	return out
}

// RowsMulti 跑两档缩放并合并。1.0 是主力（2.0 反而会把长行切碎），
// 但 1.0 会整个吞掉一些格子里的小字（「绳索」），那部分只有 2.0 读得到。
// 两档都跑再按位置合并，比只跑一档稳。
//
// timeout 是**整次抓图的总预算**，两档共享剩余时间：以前两档各自拿满 timeout，
// 抓一张最坏 2×25s = 50s，手机上就是一直转圈直到自己放弃（抓图失败还找不到原因）。
// 第二档只有在剩余预算 ≥ MultiMinBudget 时才跑；不够就直接用第一档的结果，
// 而不是拿一个「反正会超时」的预算再硬跑一遍。
func RowsMulti(path string, timeout time.Duration, scoreFn func(string) int) ([]Row, error) {
	deadline := time.Now().Add(timeout)
	rows, err := Rows(path, timeout, 1)
	if err != nil {
		// 1.0 整个失败（脚本报错 / 图打不开）才值得换 2.0 再试一次。
		if left := time.Until(deadline); left >= MultiMinBudget {
			return Rows(path, left, 2)
		}
		return nil, err
	}
	if left := time.Until(deadline); left >= MultiMinBudget {
		if rows2, err2 := Rows(path, left, 2); err2 == nil && len(rows2) > 0 {
			return MergeRowScales(rows, rows2, scoreFn), nil
		}
	}
	return rows, nil
}
