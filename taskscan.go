package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf16"
)

// 扫任务：把游戏里「任务」界面的截图交给 Windows 自带的 OCR（Windows.Media.Ocr），
// 再把识别出的文字和 tasks.json 里的任务名做模糊匹配。
// 走 OCR 的原因：游戏日志里没有任务数据（全量 grep quest 零命中），任务列表只能从画面读。
// 两个踩过的坑：1) 不能用 StorageFile（桌面进程无该文件访问权限，报「拒绝访问」）；
// 2) 识别结果会在汉字之间插空格，还会把「撤」认成「撇/轍」，所以匹配前要归一化 + 容错距离。

const ocrScript = `$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)
Add-Type -AssemblyName System.Runtime.WindowsRuntime | Out-Null
$null = [Windows.Media.Ocr.OcrEngine, Windows.Foundation, ContentType=WindowsRuntime]
$null = [Windows.Graphics.Imaging.BitmapDecoder, Windows.Foundation, ContentType=WindowsRuntime]
$null = [Windows.Globalization.Language, Windows.Foundation, ContentType=WindowsRuntime]
$asTask = ([System.WindowsRuntimeSystemExtensions].GetMethods() | Where-Object { $_.Name -eq 'AsTask' -and $_.GetParameters().Count -eq 1 -and $_.GetParameters()[0].ParameterType.Name -like 'IAsyncOperation*' })[0]
function Await($op, $t) {
  $task = $asTask.MakeGenericMethod($t).Invoke($null, @($op))
  $task.Wait(-1) | Out-Null
  if ($task.Exception) { $e = $task.Exception; while ($e.InnerException) { $e = $e.InnerException }; throw $e }
  $task.Result
}
$Path = $env:OCR_IMAGE
if (-not $Path -or -not (Test-Path -LiteralPath $Path)) { throw 'image not found' }
$Scale = 1.0
if ($env:OCR_SCALE) { $Scale = [double]$env:OCR_SCALE }
if ($Scale -gt 1.0) {
  # 放大后再识别：带鱼屏 3440x1440 的截图直接读会把「化学品 - 3」的数字吃掉，
  # 只剩「化 学 品」，于是匹配到「化学品 - 1」。放大两倍数字就认出来了。
  Add-Type -AssemblyName System.Drawing
  $srcImg = [System.Drawing.Image]::FromFile($Path)
  $tw = [int]($srcImg.Width * $Scale); $th = [int]($srcImg.Height * $Scale)
  $bigBmp = New-Object System.Drawing.Bitmap $tw, $th
  $gfx = [System.Drawing.Graphics]::FromImage($bigBmp)
  $gfx.InterpolationMode = [System.Drawing.Drawing2D.InterpolationMode]::HighQualityBicubic
  $gfx.DrawImage($srcImg, 0, 0, $tw, $th)
  $gfx.Dispose()
  $srcImg.Dispose()
  $ms = New-Object System.IO.MemoryStream
  $bigBmp.Save($ms, [System.Drawing.Imaging.ImageFormat]::Png)
  $bigBmp.Dispose()
  $ms.Position = 0
} else {
  $bytes = [System.IO.File]::ReadAllBytes($Path)
  $ms = New-Object System.IO.MemoryStream
  $ms.Write($bytes, 0, $bytes.Length)
  $ms.Position = 0
}
$ras = [System.IO.WindowsRuntimeStreamExtensions]::AsRandomAccessStream($ms)
$decoder = Await ([Windows.Graphics.Imaging.BitmapDecoder]::CreateAsync($ras)) ([Windows.Graphics.Imaging.BitmapDecoder])
$bmp = Await ($decoder.GetSoftwareBitmapAsync()) ([Windows.Graphics.Imaging.SoftwareBitmap])
$lang = New-Object Windows.Globalization.Language 'zh-Hans-CN'
$engine = [Windows.Media.Ocr.OcrEngine]::TryCreateFromLanguage($lang)
if (-not $engine) { $engine = [Windows.Media.Ocr.OcrEngine]::TryCreateFromUserProfileLanguages() }
if (-not $engine) { throw 'no ocr engine' }
$res = Await ($engine.RecognizeAsync($bmp)) ([Windows.Media.Ocr.OcrResult])
Write-Output '---TEXT---'
foreach ($line in $res.Lines) { Write-Output $line.Text }
Write-Output '---ROWS---'
foreach ($line in $res.Lines) {
  if ($line.Words.Count -eq 0) { continue }
  $x1 = 1e9; $y1 = 1e9; $x2 = -1.0; $y2 = -1.0
  foreach ($word in $line.Words) {
    $r = $word.BoundingRect
    if ($r.X -lt $x1) { $x1 = $r.X }
    if ($r.Y -lt $y1) { $y1 = $r.Y }
    if (($r.X + $r.Width) -gt $x2) { $x2 = $r.X + $r.Width }
    if (($r.Y + $r.Height) -gt $y2) { $y2 = $r.Y + $r.Height }
  }
  $nums = @()
  foreach ($v in @($x1, $y1, ($x2 - $x1), ($y2 - $y1))) {
    # 坐标按放大倍数除回去：上面聚行用的是原图尺度，不除回来阈值就全错了。
    $nums += (([double]$v) / $Scale).ToString('F1', [System.Globalization.CultureInfo]::InvariantCulture)
  }
  Write-Output (($nums -join [char]9) + [char]9 + $line.Text)
}
`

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
func runOcr(path string, timeout time.Duration, scale float64) (string, error) {
	if scale <= 0 {
		scale = 1
	}
	cmd := exec.Command("powershell.exe",
		"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-EncodedCommand", utf16LEBase64(ocrScript))
	// 只用 CREATE_NO_WINDOW，绝对不能再加 SysProcAttr.HideWindow：
	// HideWindow 下发 STARTF_USESHOWWINDOW + SW_HIDE，powershell 在这种启动方式下
	// 起不了 WinRT 的 OCR（进程一直不返回、也不报错），ui_windows.go:837 记的是同一个坑。
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000}
	cmd.Env = append(os.Environ(), "OCR_IMAGE="+path, "OCR_SCALE="+strconv.FormatFloat(scale, 'f', 2, 64))
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	start := time.Now()
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("OCR 启动失败：%v", err)
	}
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	var err error
	select {
	case err = <-waited:
	case <-time.After(timeout):
		go forceKillTree(cmd.Process.Pid)
		logEvent("ocr: scale=%.1f 超过 %s 没读完，放弃这一张", scale, timeout)
		return "", fmt.Errorf("OCR 超时（%s）", timeout)
	}
	logEvent("ocr: scale=%.1f 用时 %s err=%v 输出=%d 字节", scale, time.Since(start).Round(time.Millisecond), err, out.Len())
	if err != nil {
		return "", fmt.Errorf("OCR 失败：%v %s", err, firstLine(errBuf.String()))
	}
	return out.String(), nil
}

// forceKillTree 异步把 powershell 和它拉起的子进程一起打掉，绝不阻塞调用方。
func forceKillTree(pid int) {
	_ = exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid)).Run()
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

// taskNames 从 tasks.json 里取任务名（与页面用同一份数据，程序目录的文件优先）。
func taskNames(dir string) []string {
	var payload struct {
		Tasks []struct {
			Name string `json:"name"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(loadTasks(dir), &payload); err != nil {
		return nil
	}
	names := make([]string, 0, len(payload.Tasks))
	for _, t := range payload.Tasks {
		if strings.TrimSpace(t.Name) != "" {
			names = append(names, t.Name)
		}
	}
	sort.Strings(names)
	return names
}

// ocrFix 把 OCR 常见的错字、异体字拉回正常写法。
var ocrFix = strings.NewReplacer(
	"撇", "撤", "轍", "撤", "撖", "撤", "撤離", "撤离",
	"〇", "0", "Ｏ", "0", "ｌ", "1", "丨", "1",
)

// normOCR 归一化：只留文字和数字并转小写（OCR 会在汉字间插空格、把标点认成杂符）。
func normOCR(s string) string {
	s = ocrFix.Replace(s)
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
func editDistance(a, b string, cap int) int {
	ar, br := []rune(a), []rune(b)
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
	best := map[string]scanMatch{}
	unknown := make([]string, 0, len(lines))
	seenUnknown := map[string]bool{}
	for _, raw := range mergeDigitFragments(lines) {
		line := normOCR(raw)
		if runeLen(line) < 2 {
			continue
		}
		idx, dist := bestNameIn(line, normNames)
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

// bestNameIn 在一串归一化文字里找最像的任务名，返回任务名下标和编辑距离；找不到返回 -1。
// 先看包含关系（OCR 常把任务名和等级/地点粘在一行），再用编辑距离兜底。
func bestNameIn(line string, normNames []string) (int, int) {
	idx, best := -1, 1<<30
	for i, nn := range normNames {
		if nn == "" {
			continue
		}
		// 名字里的编号必须对得上。Windows OCR 会把「化学品 - 3」读成「化 学 品」，
		// 数字直接吃掉；这时候按编辑距离「化学品」离「化学品 - 1/2/3/4」都是 1，
		// 于是随机挑中一章（踩过：「化学品 - 3」被写成「化学品 - 1」，
		// 界面上的进度就永远对不上）。缺编号一律当没认出来。
		if !digitsAgree(line, nn) {
			continue
		}
		limit := tolerance(nn)
		dist := 1 << 30
		if line == nn {
			dist = 0
		} else if runeLen(nn) >= 4 && strings.Contains(line, nn) {
			dist = 0
		} else {
			dist = editDistance(line, nn, limit)
		}
		if dist <= limit && dist < best {
			idx, best = i, dist
		}
	}
	return idx, best
}

// digitRuns 把字符串里每一段连续数字切出来（「ab12c3」→ ["12","3"]）。
func digitRuns(s string) []string {
	var runs []string
	var cur []rune
	for _, r := range s {
		if r >= '0' && r <= '9' {
			cur = append(cur, r)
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
	want := digitRuns(name)
	if len(want) == 0 {
		return true
	}
	got := digitRuns(line)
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
	for _, t := range texts {
		line := normOCR(t)
		if runeLen(line) < 2 {
			continue
		}
		for _, nn := range normNames {
			if nn == "" || digitsAgree(line, nn) {
				continue
			}
			limit := tolerance(nn)
			if editDistance(line, nn, limit) <= limit {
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
			idx, dist := bestNameIn(line, normNames)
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


