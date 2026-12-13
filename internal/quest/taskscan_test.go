package quest

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"tarkovmap/internal/ocr"
)

func TestNormOCR(t *testing.T) {
	cases := map[string]string{
		"撤 离 点 （ 地 下 室 ）": "撤离点地下室",
		"撇 离 点":           "撤离点",
		"  找到撤离点 ":        "找到撤离点",
		"ZB-1012":         "zb1012",
		"湿 活 - ２":         "湿活2",
		"惩罚者 - ５":         "惩罚者5",
		"１２３":             "123",
	}
	for in, want := range cases {
		if got := normOCR(in); got != want {
			t.Fatalf("normOCR(%q)=%q want %q", in, got, want)
		}
	}
}

// 全角编号是「整行静默丢掉」的老病根：stripDigits/dropFakeDashes 只认 ASCII，
// 于是「湿活 - ２」洗成「湿活２」，多一个字符 → 容差 0 → 不匹配。
func TestFullwidthDigitsMatch(t *testing.T) {
	names := []string{"湿活 - 1", "湿活 - 2", "惩罚者 - 5", "化学品 - 3"}
	lines := []string{"湿 活 - ２", "惩 罚 者 - ５", "化学品 - ３"}
	matches, unknown := matchTasks(lines, names)
	if len(unknown) != 0 {
		t.Fatalf("全角编号被丢了：unknown=%v", unknown)
	}
	got := map[string]bool{}
	for _, m := range matches {
		got[m.Name] = true
	}
	for _, want := range []string{"湿活 - 2", "惩罚者 - 5", "化学品 - 3"} {
		if !got[want] {
			t.Fatalf("missed %q, matches=%v", want, matches)
		}
	}
	if got["湿活 - 1"] {
		t.Fatalf("全角２被认成了 - 1：matches=%v", matches)
	}
}

func TestDigitValueFolding(t *testing.T) {
	for _, r := range "０１２３４５６７８９" {
		if d := digitValue(r); d < 0 || d > 9 {
			t.Fatalf("digitValue(%q)=%d", r, d)
		}
	}
	if digitValue('０') != 0 || digitValue('９') != 9 || digitValue('5') != 5 {
		t.Fatalf("数字折值不对")
	}
	if digitValue('中') != -1 || digitValue('Ⅱ') != -1 {
		t.Fatalf("非十进制数字不该折")
	}
	if got := stripDigits("湿活 - ２"); got != "湿活 - " {
		t.Fatalf("stripDigits 没洗掉全角：%q", got)
	}
	if got := dropFakeDashes("湿活一２"); got != "湿活２" {
		t.Fatalf("dropFakeDashes 没认全角数字：%q", got)
	}
}

func TestEditDistanceAndTolerance(t *testing.T) {
	if d := editDistance("撤离点", "撤离点", 3); d != 0 {
		t.Fatalf("same dist=%d", d)
	}
	if d := editDistance("撤离点", "撇离点", 3); d != 1 {
		t.Fatalf("one swap dist=%d", d)
	}
	if d := editDistance("ab", "abcdef", 2); d != 3 {
		t.Fatalf("over cap dist=%d", d)
	}
	if tolerance("影子雇员") != 1 || tolerance("塔科夫式手腕") != 2 {
		t.Fatalf("tolerance drift: %d %d", tolerance("影子雇员"), tolerance("塔科夫式手腕"))
	}
}

func TestMatchTasks(t *testing.T) {
	names := []string{"影子雇员", "储备专家", "小本生意 - 3", "塔科夫式手腕"}
	lines := []string{
		"影子雇员",
		"小 本 生 意 - 3  海关",
		"储备专家 等级 4",
		"塔科夫式手豌", // 认错一个字
		"找到撤离点",  // 不是任务名
	}
	matches, unknown := matchTasks(lines, names)
	got := map[string]int{}
	for _, m := range matches {
		got[m.Name] = m.Dist
	}
	for _, want := range []string{"影子雇员", "小本生意 - 3", "储备专家", "塔科夫式手腕"} {
		if _, ok := got[want]; !ok {
			t.Fatalf("missed %q, matches=%v unknown=%v", want, matches, unknown)
		}
	}
	if len(unknown) != 1 || !strings.Contains(unknown[0], "找到撤离点") {
		t.Fatalf("unknown=%v", unknown)
	}
}

func TestOCRImage(t *testing.T) {
	if os.Getenv("OCR_TEST") == "" {
		t.Skip("set OCR_TEST=1 to run Windows OCR")
	}
	path := filepath.Join("dev", "shots", "tasks-sample.png")
	if _, err := os.Stat(path); err != nil {
		t.Skip("sample image missing")
	}
	lines, err := ocr.Lines(path, 30*time.Second, 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("ocr lines: %d", len(lines))
	for _, l := range lines {
		t.Logf("  %s", l)
	}
	matches, unknown := matchTasks(lines, TaskNames("."))
	t.Logf("matches: %v", matches)
	t.Logf("unknown: %v", unknown)
	if len(matches) < 4 {
		t.Fatalf("too few matches: %d", len(matches))
	}
}

func TestRowBands(t *testing.T) {
	rows := []ocr.Row{
		{X: 10, Y: 100, W: 40, H: 20, Text: "海关"},
		{X: 500, Y: 102, W: 80, H: 20, Text: "进行中!"},
		{X: 300, Y: 100, W: 120, H: 20, Text: "医疗隐私 - 5"},
		{X: 10, Y: 140, W: 40, H: 20, Text: "储备站"},
	}
	got := rowBands(rows)
	if len(got) != 2 {
		t.Fatalf("bands=%v", got)
	}
	if got[0] != "海关 | 医疗隐私 - 5 | 进行中!" || got[1] != "储备站" {
		t.Fatalf("bands=%v", got)
	}
}

func TestRowStatus(t *testing.T) {
	cases := map[string]string{
		"海关 | 医疗隐私 - 5 | 已完成 | 100%": "done",
		// 目标做完但还没交任务：状态列还是「进行中！」+ 100%，必须判 active，点位不能收起来。
		"海关 | 医疗隐私 - 5 | 进 行 中 ! | 100%": "active",
		// OCR 实测会把 100% 认成「1 00 ％」，进度兜底不能因此失效。
		"海关 | 医疗隐私 - 5 | 1 00 ％":  "done",
		"海关 | 医疗隐私 - 5 | 24 ％":    "",
		"海关 | 医疗隐私 - 5 | 进 行 中 !": "active",
		"海关 | 医疗隐私 - 5":           "",
	}
	for raw, want := range cases {
		if got := rowStatus(raw); got != want {
			t.Errorf("rowStatus(%q)=%q want %q", raw, got, want)
		}
	}
}

func TestMatchRowTasksStatus(t *testing.T) {
	names := []string{"医疗隐私 - 5", "湿活 - 5"}
	rows := []ocr.Row{
		{X: 300, Y: 100, W: 120, H: 20, Text: "医疗隐私 - 5"},
		{X: 600, Y: 100, W: 80, H: 20, Text: "已完成"},
		{X: 300, Y: 140, W: 100, H: 20, Text: "湿活 - 5"},
		{X: 600, Y: 142, W: 80, H: 20, Text: "进行中!"},
	}
	matches, unknown := matchRowTasks(rows, names)
	if len(matches) != 2 {
		t.Fatalf("matches=%v unknown=%v", matches, unknown)
	}
	got := map[string]string{}
	for _, m := range matches {
		got[m.Name] = m.Status
	}
	if got["医疗隐私 - 5"] != "done" || got["湿活 - 5"] != "active" {
		t.Fatalf("statuses=%v", got)
	}
}

// TestSplitColumnsBasic 钉住切列的基本形状：名称列归名称、状态列归状态，
// 中间那几列（地点/类别）即使字数和任务名差不多，也不许抢名称列。
// band 手搓而不走 groupBands，是为了精确控制每个格子的 x/y。
func TestSplitColumnsBasic(t *testing.T) {
	const width = 2560
	b := ocrBand{
		Center: 111,
		Height: 20,
		Cells: []ocr.Row{
			// 名称列：x/width=0.117，cy=110，距中心线 1。
			{X: 300, Y: 100, W: 200, H: 20, Text: "医疗隐私 - 5"},
			// 同列带内的干扰项：cy=106，比名称列更偏离中心线（不该被选）。
			{X: 700, Y: 96, W: 80, H: 20, Text: "海关"},
			// 中间那列（x/width=0.375，超出 colNameMax）：cy=111，正好压中心线。
			// 没有 colNameMax 过滤时它必然抢走名称列 —— 这条用例就是靠它承重的。
			{X: 960, Y: 101, W: 80, H: 20, Text: "储备站"},
			// 状态列：x/width=0.508。
			{X: 1300, Y: 101, W: 90, H: 20, Text: "进行中!"},
		},
	}
	cols := splitColumns(b, width)
	if !cols.Valid {
		t.Fatalf("宽 2560 的图应该切得出列：%+v", cols)
	}
	if cols.Name == nil || cols.Name.Text != "医疗隐私 - 5" {
		t.Fatalf("名称列认错了：%+v", cols.Name)
	}
	if cols.Status == nil || cols.Status.Text != "进行中!" {
		t.Fatalf("状态列认错了：%+v", cols.Status)
	}
	// 地点「海关」自己不能被当成任务（它离任务名只差一个字）。
	if cols.Name.Text == "海关" || cols.Name.Text == "储备站" {
		t.Fatalf("中间列抢走了名称列：%+v", cols.Name)
	}
	if got := statusOf(cols.Status); got != "active" {
		t.Fatalf("statusOf=%q want active", got)
	}
	if got := statusOf(nil); got != "" {
		t.Fatalf("statusOf(nil)=%q want 空", got)
	}
	// 状态锚点也认「已完成」这条：# 状态词表与 rowStatus 共用同一套归一化。
	doneBand := ocrBand{Center: 111, Height: 20, Cells: []ocr.Row{
		{X: 300, Y: 100, W: 200, H: 20, Text: "医疗隐私 - 5"},
		{X: 1300, Y: 101, W: 90, H: 20, Text: "已完成 ✓"},
	}}
	if got := statusOf(splitColumns(doneBand, width).Status); got != "done" {
		t.Fatalf("已完成锚点 statusOf=%q want done", got)
	}
}

// TestSplitColumnsDropsRightHalf 右半屏（进度 / 剩余时间）绝不参与名称候选：
// 这里让右半屏那个格子的纵向位置正好压中心线（距离 0），左侧名称列反而偏 15，
// 只要丢弃线形同虚设，Name 就会指向右侧那个格子。
func TestSplitColumnsDropsRightHalf(t *testing.T) {
	const width = 2560
	b := ocrBand{
		Center: 111,
		Height: 20,
		Cells: []ocr.Row{
			{X: 200, Y: 106, W: 200, H: 20, Text: "医疗隐私 - 5"},  // x/width=0.078, cy=116
			{X: 1400, Y: 101, W: 160, H: 20, Text: "剩余 12 小时"}, // x/width=0.547, cy=111
			{X: 1300, Y: 101, W: 90, H: 20, Text: "进行中!"},      // x/width=0.508 状态列
		},
	}
	cols := splitColumns(b, width)
	if !cols.Valid {
		t.Fatalf("有状态锚点就该 Valid：%+v", cols)
	}
	if cols.Status == nil || cols.Status.Text != "进行中!" {
		t.Fatalf("状态列认错了：%+v", cols.Status)
	}
	if cols.Name == nil || cols.Name.Text != "医疗隐私 - 5" {
		t.Fatalf("右半屏参与了名称候选：选中 %+v", cols.Name)
	}
	// 只有右半屏像名字时，宁可不给名称列（Valid 靠状态锚点撑着），也不许越过丢弃线。
	onlyRight := ocrBand{Center: 111, Height: 20, Cells: []ocr.Row{
		{X: 1400, Y: 101, W: 160, H: 20, Text: "剩余 12 小时"},
		{X: 1300, Y: 101, W: 90, H: 20, Text: "进行中!"},
	}}
	got := splitColumns(onlyRight, width)
	if got.Name != nil {
		t.Fatalf("唯一候选在右半屏，Name 必须是 nil，得到 %+v", got.Name)
	}
	if !got.Valid {
		t.Fatalf("状态锚点还在，Valid 应为 true：%+v", got)
	}
}

// TestSplitColumnsFallback 图宽不可信（读不到 / 窄图）时必须返回 Valid=false，
// 让调用方退回整行逐格：切列失败不等于整张图没有任务。
func TestSplitColumnsFallback(t *testing.T) {
	b := ocrBand{
		Center: 110,
		Height: 20,
		Cells: []ocr.Row{
			{X: 300, Y: 100, W: 200, H: 20, Text: "医疗隐私 - 5"},
			{X: 1300, Y: 101, W: 90, H: 20, Text: "进行中!"},
		},
	}
	for _, width := range []int{0, 400} {
		cols := splitColumns(b, width)
		if cols.Valid {
			t.Fatalf("width=%d 不该切列：%+v", width, cols)
		}
		if cols.Name != nil || cols.Status != nil {
			t.Fatalf("width=%d 不该给出一列：%+v", width, cols)
		}
	}
}

// TestMatchRowTasksWStatusFromStatusColumn 是这次切列改造的验收点：
// 同一 band 在已知真实宽度时，状态只认状态列（名称列左边残留的「已完成」不算数）；
// 拿不到宽度、退回整行匹配时，才会被那段残留字样带成 done。
func TestMatchRowTasksWStatusFromStatusColumn(t *testing.T) {
	const width = 2560
	names := []string{"医疗隐私 - 5"}
	rows := []ocr.Row{
		// 名称列左侧的残留字样：在 colNameMax 内，但纵向偏 10，不抢名称列。
		{X: 60, Y: 90, W: 100, H: 20, Text: "已完成"},
		{X: 300, Y: 100, W: 200, H: 20, Text: "医疗隐私 - 5"}, // cy=110 压中心线
		{X: 1300, Y: 100, W: 90, H: 20, Text: "进行中!"},     // cy=110，状态列
	}

	matches, _ := matchRowTasksW(rows, names, width)
	if len(matches) != 1 {
		t.Fatalf("切列路径应命中 1 条，得到 %v", matches)
	}
	if matches[0].Name != "医疗隐私 - 5" {
		t.Fatalf("名称认错了：%+v", matches[0])
	}
	if matches[0].Status != "active" {
		t.Fatalf("切列后状态该只认状态列（active），得到 %q（左侧残留的「已完成」被读进来了）", matches[0].Status)
	}

	// width=0 = 老路径：整行文字里带「已完成」，rowStatus 判 done —— 这正是要修掉的行为，
	// 这里钉住它，是为了证明切列确实改变了判定，而不是两边碰巧一样。
	fallback, _ := matchRowTasksW(rows, names, 0)
	if len(fallback) != 1 || fallback[0].Status != "done" {
		t.Fatalf("width=0 应退回整行匹配并读成 done，得到 %v", fallback)
	}
	// 兼容包装必须和 width=0 完全一致：所有既有调用点行为不变。
	wrapped, _ := matchRowTasks(rows, names)
	if len(wrapped) != 1 || wrapped[0].Status != fallback[0].Status || wrapped[0].Name != fallback[0].Name {
		t.Fatalf("matchRowTasks 与 matchRowTasksW(width=0) 不一致：%v vs %v", wrapped, fallback)
	}

	// 状态列在、名称列没切出来时，必须走整行逐格回退（不上半个切列）：
	// 这一行的任务名只在右侧那一格里，回退路径仍应认出它 —— 切列失败不等于整行丢掉。
	statusOnly := []ocr.Row{
		{X: 1300, Y: 100, W: 90, H: 20, Text: "进行中!"},
		{X: 1400, Y: 100, W: 160, H: 20, Text: "医疗隐私 - 5"},
	}
	bands := groupBands(statusOnly)
	if len(bands) != 1 {
		t.Fatalf("这几行应聚成 1 条 band，得到 %d", len(bands))
	}
	if cols := splitColumns(bands[0], width); cols.Name != nil || !cols.Valid {
		t.Fatalf("这一行只该切出状态列（Valid=true, Name=nil）：%+v", cols)
	}
	if got, _ := matchRowTasksW(statusOnly, names, width); len(got) != 1 || got[0].Name != "医疗隐私 - 5" {
		t.Fatalf("Name 为 nil 时应回退整行逐格，得到 %v", got)
	}
}

func TestOCRRowStatusImage(t *testing.T) {
	if os.Getenv("OCR_TEST") == "" {
		t.Skip("set OCR_TEST=1 to run Windows OCR")
	}
	path := filepath.Join("dev", "shots", "status-sample.png")
	if _, err := os.Stat(path); err != nil {
		t.Skip("sample image missing")
	}
	rows, err := ocr.Rows(path, 30*time.Second, 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("ocr rows: %d", len(rows))
	names := []string{"情报就是力量", "罪证", "新路线，新机遇", "危机四伏塔科夫"}
	matches, unknown := matchRowTasks(rows, names)
	done, active := 0, 0
	for _, m := range matches {
		t.Logf("  %s [%s] d=%d", m.Name, m.Status, m.Dist)
		switch m.Status {
		case "done":
			done++
		case "active":
			active++
		}
	}
	t.Logf("unknown: %v", unknown)
	if len(matches) < 4 || done < 2 || active < 2 {
		t.Fatalf("matches=%d done=%d active=%d", len(matches), done, active)
	}
}

// 同名任务只写一个 id：以前首次见到就把所有同名候选全勾上，
// 「新起点」一条能变成四条进行中，主界面跟游戏对不上、新增数量也虚高。
func TestPickTaskIDsPicksSingleLowestLevel(t *testing.T) {
	old := taskLevelByID
	defer func() { taskLevelByID = old }()
	taskLevelByID = map[string]int{"a25": 25, "a30": 30, "a35": 35}
	cands := []string{"a25", "a30", "a35"}

	done := map[string]bool{"a25": true}
	active := map[string]bool{}
	got := pickTaskIDs(cands, done, active, false)
	if len(got) != 1 || got[0] != "a30" {
		t.Fatalf("进行中应挑等级最低的未完成段 a30，得到 %v", got)
	}

	// 已经勾着 35 段时保持稳定，不要被改回 30。
	active = map[string]bool{"a35": true}
	got = pickTaskIDs(cands, done, active, false)
	if len(got) != 1 || got[0] != "a35" {
		t.Fatalf("已勾选的应保持，得到 %v", got)
	}

	// 截图显示已完成：挑等级最低那段（最早做的）。
	got = pickTaskIDs(cands, map[string]bool{}, map[string]bool{}, true)
	if len(got) != 1 || got[0] != "a25" {
		t.Fatalf("已完成应挑等级最低 a25，得到 %v", got)
	}

	// 同名同等级的重复条目（PVP/PVE 两版）也只挑一个。
	got = pickTaskIDs([]string{"dup1", "dup2"}, map[string]bool{}, map[string]bool{}, false)
	if len(got) != 1 {
		t.Fatalf("同名重复条目只能写一个，得到 %v", got)
	}
}

// TestBestNameInPrefersNumberedSegment 是「编号被吃掉」那条兜底的单测：
// 游戏里写「惩罚者 - 1」，OCR 只认出「惩罚者」，以前整行被当成没认出来（界面上少一个任务）。
// 现在要求：编号还在时挑编号对得上的那条；编号丢了就按等级最低的分段认。
func TestBestNameInPrefersNumberedSegment(t *testing.T) {
	oldLevels := taskLevelByName
	taskLevelByName = map[string]int{
		"惩罚者 - 1": 0,
		"惩罚者 - 2": 10,
		"湿活 - 5":  8,
	}
	defer func() { taskLevelByName = oldLevels }()

	names := []string{"惩罚者 - 1", "惩罚者 - 2", "湿活 - 5"}
	norm := make([]string, len(names))
	for i, n := range names {
		norm[i] = normOCR(n)
	}

	// 编号还在：必须认成 - 1，不能被「惩罚者」这种前缀抢走。
	idx, _ := bestNameIn(normOCR("惩 罚 者 - 1"), names, norm)
	if idx != 0 {
		t.Fatalf("「惩罚者 - 1」应命中第 0 条，得到 %d", idx)
	}

	// 编号被吃掉：兜底挑等级最低的 - 1，而不是当成没认出来。
	idx, _ = bestNameIn(normOCR("惩 罚 者"), names, norm)
	if idx != 0 {
		t.Fatalf("编号丢失时应兜底到等级最低的「惩罚者 - 1」，得到 %d", idx)
	}

	// 库里还有别的带编号名字，不能把「湿活」误认成「惩罚者」系列。
	idx, _ = bestNameIn(normOCR("湿 活"), names, norm)
	if idx != 2 {
		t.Fatalf("「湿活」应兜底到「湿活 - 5」，得到 %d", idx)
	}
}

// TestBestNameInFakeDash OCR 把「湿活 - 1」的连字符读成汉字「一」，多出一个字，
// 短名字容差是 0，以前直接判不中（页面里那条任务永远扫不到）。这里钉住这个修复。
func TestBestNameInFakeDash(t *testing.T) {
	names := []string{"湿活 - 1", "湿活 - 2", "临行密密缝 - 1"}
	norm := make([]string, len(names))
	for i, n := range names {
		norm[i] = normOCR(n)
	}
	for _, line := range []string{"湿 活 一 1", "湿 活 — 1", "湿 活 - 1"} {
		idx, _ := bestNameIn(normOCR(line), names, norm)
		if idx != 0 {
			t.Fatalf("%q 应命中「湿活 - 1」，得到 %d", line, idx)
		}
	}
	// 名字里真有「一」的不能被删坏：两位数编号读成「一 1」时不参与（那是「11」还是「- 1」说不清）。
	idx, _ := bestNameIn(normOCR("临 行 密 密 缝 一 1"), names, norm)
	if idx != 2 {
		t.Fatalf("「临行密密缝一1」应命中第 2 条，得到 %d", idx)
	}
}

// TestTaskLevelByNameConcurrent：扫描线程（bestNameIn）和「每次扫描前重读 tasks.json」
// （taskNames / taskNameIndex）会同时动 taskLevelByName / taskLevelByID。
//
// 以前这两张表是裸 map：一边遍历一边被整份替换，Go 会抛
// 「fatal error: concurrent map read and map write」—— runtime 级崩溃，recover 接不住。
// 现在读写都走 taskLevelMu。这条测试用 -race 跑最有判别力，但即便不开 -race，
// 「一遍遍整份替换 + 同时遍历」也足以在旧代码上把 fatal error 打出来。
func TestTaskLevelByNameConcurrent(t *testing.T) {
	dir := t.TempDir()
	// 真实的一小份 tasks.json：taskNames / taskNameIndex 都从磁盘读它。
	body := `{"tasks":[
		{"id":"aaaaaaaaaaaaaaaaaaaaaa01","name":"惩罚者 - 1","level":0},
		{"id":"aaaaaaaaaaaaaaaaaaaaaa02","name":"惩罚者 - 2","level":10},
		{"id":"aaaaaaaaaaaaaaaaaaaaaa03","name":"湿活 - 5","level":8},
		{"id":"aaaaaaaaaaaaaaaaaaaaaa04","name":"新起点","level":25},
		{"id":"aaaaaaaaaaaaaaaaaaaaaa05","name":"新起点","level":30}
	]}`
	if err := os.WriteFile(filepath.Join(dir, "tasks.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	taskLevelMu.Lock()
	oldByName, oldByID := taskLevelByName, taskLevelByID
	taskLevelMu.Unlock()
	t.Cleanup(func() {
		taskLevelMu.Lock()
		taskLevelByName, taskLevelByID = oldByName, oldByID
		taskLevelMu.Unlock()
	})

	names := []string{"惩罚者 - 1", "惩罚者 - 2", "湿活 - 5"}
	norm := make([]string, len(names))
	for i, n := range names {
		norm[i] = normOCR(n)
	}

	const rounds = 200
	var wg sync.WaitGroup
	// 写者：模拟「每次扫描前重读任务库」。
	for w := 0; w < 2; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < rounds; i++ {
				if got := TaskNames(dir); len(got) == 0 {
					t.Errorf("taskNames 读不到任务名")
					return
				}
				taskNameIndex(dir)
			}
		}()
	}
	// 读者：模拟并发扫描（编号被吃掉时走 taskLevelByName 的兜底分支）。
	for r := 0; r < 3; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < rounds; i++ {
				if idx, _ := bestNameIn(normOCR("惩 罚 者"), names, norm); idx != 0 {
					t.Errorf("兜底应命中等级最低的「惩罚者 - 1」，得到 %d", idx)
					return
				}
				if got := pickTaskIDs([]string{"aaaaaaaaaaaaaaaaaaaaaa04", "aaaaaaaaaaaaaaaaaaaaaa05"},
					map[string]bool{}, map[string]bool{}, false); len(got) != 1 || got[0] != "aaaaaaaaaaaaaaaaaaaaaa04" {
					t.Errorf("同名任务应挑等级最低的 25 段，得到 %v", got)
					return
				}
			}
		}()
	}
	wg.Wait()
}
