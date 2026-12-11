//go:build windows

package main

// 鼠标取价的第二步：从局部截图的 OCR 行里挑出「鼠标旁边那一件」。
//
// 中心优先是这条路和「手机抓一张」唯一的区别：
//   - phoneMatchRows 面对的是一整张装备界面，物品清单越全越好；
//   - 取价面对的是「鼠标指着哪个格子」，必须按**离光标有多近**来选。
//
// 于是排序判据改成 rank = dist - score*0.3（越小越优先）：
// dist 是归一化距离（0~1.4 量级），score 是名字匹配得分（0~1）。
// 权重 0.3 的意思是「0.3 的距离差可以翻转一次满分匹配」——
// 实测光标下的物品名常被 OCR 认残一半（score≈0.67），而画面另一头的完整短名能拿 1.0；
// 0.3 的权重刚好让「光标旁 0.03 处认残的」压过「0.30 处认全的」，又不会让
// 光标旁随便一个噪声行抢走明显正确的那件。
//
// 距离超过 peekMaxDistance(0.36) 的行直接丢弃：那不是「鼠标旁的东西」，
// 而是画面边缘的另一件物品。0.36 归一化后约等于 520 宽图里 187px、360 高图里 130px
// 的偏移 —— 覆盖鼠标所在的格子上下各一格，不再多。

import (
	"image"
	"math"
	"os"
	"time"
	"unsafe"
)

const (
	// peekMaxDistance 是「算鼠标旁边」的归一化距离上限，超了就当画面边缘的无关物品。
	peekMaxDistance = 0.36
	// peekScoreWeight 是名字匹配得分在 rank 里的权重（见文件头说明）。
	peekScoreWeight = 0.3
	// peekOCRTimeout 是一次取价给 OCR 的总预算。取价要快：用户按完热键眼睛还盯着屏幕，
	// 超过两秒就开始怀疑是不是没生效。所以比手机抓图的 25s 短得多。
	peekOCRTimeout = 15 * time.Second
)

// peekResult 是一次取价的结果，直接序列化成 /peek 的 JSON 回包。
//
// Err 非空时其余字段没有意义（Item 为 nil）：前端只显示 Err。
type peekResult struct {
	Item  *phoneItemInfo `json:"item,omitempty"`
	Flea  int64          `json:"flea"`
	Avg24 int64          `json:"avg24"`
	Base  int64          `json:"base"`
	// Text 是认出来的那一行原文，给用户核「我认的是这几个字」。
	Text string `json:"text,omitempty"`
	// Lines 是这次 OCR 一共拿到多少行；Ms 是整次取价耗时（含抓图 + OCR）。
	Lines int    `json:"lines"`
	Ms    int64  `json:"ms"`
	Err   string `json:"error,omitempty"`
}

// peekCandidate 是排序用的中间结构：一行（或一个标签段）算出来的候选。
type peekCandidate struct {
	info  *phoneItemInfo
	text  string
	dist  float64
	score float64
}

// peekMatchRows 从一批 OCR 行里挑出鼠标旁边最可能是「当前指着的东西」的那件，
// 同时返回它对应的那行原文。
//
// 复用 phone_snap.go 已有的全部匹配能力（loadPhoneItems / normPhoneName /
// phoneLabelSegments / bestPhoneMatch / phoneSlotLabelOf），这里**只做选址**，
// 不再造第二套名字匹配 —— 造第二套的下场是两处对同一件物品给出不同名字。
//
// imgW / imgH 是截图的像素尺寸，curX / curY 是光标在那张图里的坐标（同单位）。
func peekMatchRows(rows []ocrRow, imgW, imgH, curX, curY float64) (*phoneItemInfo, string) {
	idx := loadPhoneItems()
	if idx == nil {
		return nil, ""
	}
	initPhoneSlotLabels()
	// 除零必须先挡住：拿 0 当除数会让每个 dist 都是 NaN，而 NaN 参与比较恒为 false，
	// 表现是「所有行都被丢掉」，且不报错。
	if imgW <= 0 || imgH <= 0 {
		return nil, ""
	}

	var best *peekCandidate
	consider := func(text string, cx, cy float64) {
		norm := normPhoneName(text)
		if runeLen(norm) < 2 || phoneDigitsOnly(norm) {
			return
		}
		// 槽位标签（「战术胸挂」「背包」）不是物品，phoneMatchRows 同样跳过它们。
		// 取价时尤其重要：光标常常停在某个槽位名上，那行字的距离分最高，
		// 不挡掉就会把「战术胸挂」当物品报出去。
		if phoneSlotLabelOf(text) != "" {
			return
		}
		dist := math.Hypot((cx-curX)/imgW, (cy-curY)/imgH)
		if dist > peekMaxDistance {
			return
		}
		info := bestPhoneMatch(idx, norm)
		if info == nil {
			return
		}
		score := peekNameScore(norm, info)
		// 严格小于才替换：同分时保留**先到的那一条**（按 OCR 行的原始顺序），
		// 这就是「同分按确定性顺序」——否则光标左右各一件同价物品时，
		// 同一处按两次会换一个结果。
		if best != nil && peekRank(score, dist) >= peekRank(best.score, best.dist) {
			return
		}
		best = &peekCandidate{info: info, text: text, dist: dist, score: score}
	}

	for _, row := range rows {
		// 行中心：OCR 的 X/Y/W/H 是行框，取中心才和「光标指着格子中心」可比。
		cx, cy := row.X+row.W/2, row.Y+row.H/2
		consider(row.Text, cx, cy)
		// 同一行里并排画着两个标签时（「绳索 | 螺钉」），整行原文在库里必然对不上。
		// 拆开逐段试；段的位置用整行中心近似 —— 词框相对行框只偏几个像素，
		// 而距离上限是 0.36，这点误差不影响选址判断。
		segs := phoneLabelSegments(row)
		if len(segs) < 2 {
			continue
		}
		for _, seg := range segs {
			consider(seg, cx, cy)
		}
	}
	if best == nil {
		return nil, ""
	}
	return best.info, best.text
}

// peekNameScore 算「这一行名字和认出来的物品有多贴合」，0~1。
//
// 按 bestPhoneMatch 的命中路径分两档，而不是再算一次编辑距离：
//   - 归一化名正好是库里的某个名字（全名或简称）→ 1.0，最可信；
//   - 只是库名的一段（OCR 读残、或物品名在格子里被截短）→ 0.4 + 0.45×字数比，
//     读得越少越不可信。
func peekNameScore(norm string, info *phoneItemInfo) float64 {
	if info == nil {
		return 0
	}
	longest := 0
	for _, cand := range info.norms() {
		if cand.Text == "" {
			continue
		}
		if cand.Text == norm {
			return 1
		}
		if cand.Len > longest {
			longest = cand.Len
		}
	}
	if longest == 0 {
		return 0
	}
	ratio := float64(runeLen(norm)) / float64(longest)
	if ratio > 1 {
		ratio = 1
	}
	// 0.4 是地板：能走到 bestPhoneMatch 的命中都是库里确实存在的名字，
	// 再低就会输给一个距离更近的纯噪声行。
	return 0.4 + 0.45*ratio
}

// peekRank 是排序键：越小越优先。score 越高、dist 越小，rank 越小。
func peekRank(score, dist float64) float64 {
	return dist - score*peekScoreWeight
}

// peekAtCursor 是整条链路：抓图 → OCR → 选件 → 清理临时文件。
// 只有 HTTP 版 /peek 用它（不弹浮层）；热键版见 peekInteractive。
//
// 临时 PNG 一律 defer os.Remove：peekTempDir() 落在程序目录（火绒只让写那里），
// 每次取价留一张 520×360 的图，一天下来能把程序目录堆满。
func peekAtCursor() peekResult {
	start := time.Now()
	dir := peekTempDir()
	// 上次被强杀留下的孤儿先清掉，避免一天下来几百张。
	peekCleanupStale(dir)

	done := func(res peekResult) peekResult {
		res.Ms = time.Since(start).Milliseconds()
		return res
	}

	pngPath, relX, relY, err := captureAroundCursor(peekCaptureW, peekCaptureH)
	if err != nil {
		return done(peekResult{Err: err.Error()})
	}
	defer os.Remove(pngPath)

	res := peekRecognize(pngPath, relX, relY)
	return done(res)
}

// peekInteractive 是热键那条链路：收起旧浮层 → 抓屏 → **立刻**亮「识别中…」→
// OCR 与匹配 → 换成结果卡。返回值同时给调用方打日志用。
//
// 三处顺序都是必需的，不能挪：
//  1. hidePeekCard 必须在抓屏之前 —— 上一次的卡片还挂在屏幕上的话，
//     BitBlt(CAPTUREBLT) 会把「跳蚤 12,000」这些字一起抓进图里，
//     OCR 认到的就不是游戏里的物品名了。它还顺手等了一帧合成时间。
//  2. showPeekLoading 必须在抓屏**之后** —— 同一条理由，只是方向相反：
//     卡片一出现就也不能进图。这两条挤出的时间窗就是「抓完屏的那一瞬间」。
//  3. showPeekResult 在识别之后无条件调用（失败也调）：用户按完热键眼睛还盯着准星，
//     没有卡片就分不清「没认出来」和「热键没生效」。
func peekInteractive() peekResult {
	start := time.Now()
	dir := peekTempDir()
	peekCleanupStale(dir)

	// 光标位置要在抓屏前取一次：它决定卡片贴哪儿，也决定 loading 卡片贴哪儿。
	cx, cy, haveCursor := peekCursorPos()
	if !haveCursor {
		cx, cy = 0, 0
	}

	hidePeekCard()

	done := func(res peekResult) peekResult {
		res.Ms = time.Since(start).Milliseconds()
		showPeekResult(cx, cy, res)
		return res
	}

	pngPath, relX, relY, err := captureAroundCursor(peekCaptureW, peekCaptureH)
	if err != nil {
		return done(peekResult{Err: err.Error()})
	}
	defer os.Remove(pngPath)

	// 屏幕已经抓完，浮层现在出现不会污染这张图。
	showPeekLoading(cx, cy)

	res := peekRecognize(pngPath, relX, relY)
	return done(res)
}

// peekCursorPos 取光标在虚拟桌面里的坐标。取不到返回 ok=false（卡片落在主屏左上角）。
func peekCursorPos() (int, int, bool) {
	var pt winPoint
	if ok, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); ok == 0 {
		return 0, 0, false
	}
	return int(pt.X), int(pt.Y), true
}

// peekRecognize 在已经落盘的局部截图上跑 OCR 与选件。
// pngPath 的生命周期由调用方负责（两个入口都是 defer os.Remove）。
//
// relX / relY 是光标在这张图里的相对位置（0~1），由 captureAroundCursor 给出。
func peekRecognize(pngPath string, relX, relY float64) peekResult {
	rows, err := ocrRowsMulti(pngPath, peekOCRTimeout)
	if err != nil {
		return peekResult{Err: "OCR 失败：" + err.Error()}
	}
	res := peekResult{Lines: len(rows)}
	if len(rows) == 0 {
		res.Err = "鼠标旁边没认出字：把准星移到物品名字上再按一次"
		return res
	}

	// 截图真实尺寸要在读图时拿 —— 贴边夹取后实际宽高比 peekCaptureW/H 小，
	// 用常量算相对坐标会让光标位置整体偏移。
	imgW, imgH := peekImageSize(pngPath)
	if imgW <= 0 || imgH <= 0 {
		imgW, imgH = peekCaptureW, peekCaptureH
	}
	info, text := peekMatchRows(rows, float64(imgW), float64(imgH), relX*float64(imgW), relY*float64(imgH))
	if info == nil {
		res.Err = "鼠标旁边没认出可识别的物品"
		return res
	}
	res.Item, res.Flea, res.Avg24, res.Base, res.Text = info, info.Flea, info.Avg24, info.Base, text
	return res
}

// peekImageSize 读 PNG 头拿宽高（DecodeConfig 只解头，不解整张位图）。
// 读失败返回 0,0，调用方退回常量尺寸。
func peekImageSize(path string) (int, int) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}
