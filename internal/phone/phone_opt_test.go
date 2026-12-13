package phone

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"tarkovmap/internal/assets"
	"tarkovmap/internal/catalog"
	"tarkovmap/internal/quest"
)

// 这组测试锁「判定修正 + 全库扫描优化」这几条改动的语义：
//   - P1-7：已完成 / 未接取任务的 FIR 不再污染「必交（要战局中找到）」；
//   - P1-8：items.json 里查不到（info == nil）时 Head 保持「数据里查不到」，不能变成「可以卖」；
//   - P1-8：能换/能造（UsedIn）不再挂在 house 分支里；
//   - P2：keysIn 房间号按完整数字匹配、不再把动词短语塞进必带清单；
//   - P2：countIn 不把击杀 / 距离里的数字当物品数量；
//   - P2：FindItems 的相关性排序（完全 > 前缀 > 包含）；
//   - P1-2：sourceStamp 复用文件缓存里的指纹；
//   - P1-3：itemInDesc 的 2-gram 预筛与全库逐条扫描结果完全一致；
//   - P1-12：值钱排行按物品索引缓存，重复调用不重排。

// optJudgeCtx 造一份最小的判定上下文：只包含本文件要断言的东西。
func optJudgeCtx() *JudgeCtx {
	info := &catalog.ItemInfo{ID: "opt-item", Name: "测试物品", Slot: 1, Price: 0}
	return &JudgeCtx{
		selected: map[string]bool{"active": true},
		done:     map[string]bool{"done": true},
		nameOf:   map[string]string{"active": "进行中任务", "done": "已完成任务", "pending": "未接任务"},
		byItem:   map[string][]string{"opt-item": {"done", "pending", "active"}},
		byTask: map[string]map[string]*quest.TaskNeedItem{
			// 已完成的任务要 FIR，但已经交完了 —— 不能把物品顶成「必交」。
			"done":    {"opt-item": {ID: "opt-item", Count: 1, FIR: true}},
			"pending": {"opt-item": {ID: "opt-item", Count: 1, FIR: true}},
			"active":  {"opt-item": {ID: "opt-item", Count: 2}},
		},
		items: &catalog.ItemIndex{ByID: map[string]*catalog.ItemInfo{"opt-item": info}},
	}
}

// TestPhoneJudgeFIRNotPollutedByDone 覆盖 P1-7：
// 已完成任务、未接取任务的 FIR 需求都不能让 Head 变成「必交（要战局中找到）」。
func TestPhoneJudgeFIRNotPollutedByDone(t *testing.T) {
	ctx := optJudgeCtx()
	row := JudgeWithCtx(ctx, "opt-item", "测试物品")
	if row.Verdict != VerdictKeep || row.Head != "留着交任务" {
		t.Fatalf("进行中任务没要求 FIR 时应为 keep/留着交任务，实际 %s/%s", row.Verdict, row.Head)
	}
	if row.FIR {
		t.Error("只有已完成/未接取任务要 FIR 时 row.FIR 必须是 false（否则前端会挂「战中」标签）")
	}
	if len(row.Tasks) != 1 || row.Tasks[0] != "进行中任务 ×2" {
		t.Errorf("Tasks 只应列进行中的那条，实际 %v", row.Tasks)
	}

	// 进行中任务自己要 FIR → 才是 hand/必交。
	ctx.byTask["active"]["opt-item"] = &quest.TaskNeedItem{ID: "opt-item", Count: 2, FIR: true}
	row = JudgeWithCtx(ctx, "opt-item", "测试物品")
	if row.Verdict != VerdictHand || row.Head != "必交（要战局中找到）" || !row.FIR {
		t.Fatalf("进行中任务要 FIR 时应为 hand/必交，实际 %s/%s fir=%v", row.Verdict, row.Head, row.FIR)
	}
}

// TestPhoneJudgeDoneFIROnlyIsSellable：唯一要它的任务已完成（且要 FIR）→ 可以卖，
// 不能因为那条已完成的 FIR 一挂着就永远「必交」。
func TestPhoneJudgeDoneFIROnlyIsSellable(t *testing.T) {
	ctx := optJudgeCtx()
	ctx.selected = map[string]bool{}
	ctx.byItem["opt-item"] = []string{"done"}
	row := JudgeWithCtx(ctx, "opt-item", "测试物品")
	if row.Verdict != VerdictDrop || row.Head != "可以卖" {
		t.Fatalf("只有已完成任务要且要求 FIR 时应为 drop/可以卖，实际 %s/%s", row.Verdict, row.Head)
	}
	if row.FIR || len(row.Tasks) != 0 {
		t.Errorf("已完成任务不该留下 FIR/Tasks：fir=%v tasks=%v", row.FIR, row.Tasks)
	}
}

// TestPhoneJudgeUnknownNotSellable 覆盖 P1-8：库里查不到 ≠ 可以卖。
func TestPhoneJudgeUnknownNotSellable(t *testing.T) {
	ctx := optJudgeCtx()
	row := JudgeWithCtx(ctx, "", "库里根本没有的东西")
	if row.Verdict != VerdictNone || row.Head != "数据里查不到" {
		t.Fatalf("查不到的东西应保持 none/数据里查不到，实际 %s/%s", row.Verdict, row.Head)
	}
	if len(row.Reasons) != 0 {
		t.Errorf("查不到的东西不该挂价格等理由：%v", row.Reasons)
	}

	// 库里有、但任务和藏身处都不要 → 才是「可以卖」。
	ctx.selected = map[string]bool{}
	ctx.byItem["opt-item"] = nil
	ctx.byTask = map[string]map[string]*quest.TaskNeedItem{}
	row = JudgeWithCtx(ctx, "opt-item", "测试物品")
	if row.Verdict != VerdictDrop || row.Head != "可以卖" {
		t.Fatalf("库里有但没人要时应为 drop/可以卖，实际 %s/%s", row.Verdict, row.Head)
	}
}

// TestPhoneJudgeUsedInWithoutHouse 覆盖 P1-8：能换/能造的提示不再依赖 house 索引。
func TestPhoneJudgeUsedInWithoutHouse(t *testing.T) {
	ctx := optJudgeCtx()
	ctx.byItem = nil
	ctx.byTask = nil
	ctx.selected = map[string]bool{}
	ctx.house = nil // 藏身处索引整个拿不到
	ctx.usedIn = map[string][]string{"opt-item": {"换 冰镐", "造 弹药箱", "换 备用件"}}

	row := JudgeWithCtx(ctx, "opt-item", "测试物品")
	found := false
	for _, r := range row.Reasons {
		if strings.HasPrefix(r, "能换/能造：") {
			found = true
			if !strings.Contains(r, "换 冰镐") || !strings.Contains(r, "造 弹药箱") {
				t.Errorf("用途提示内容不对：%q", r)
			}
			if strings.Contains(r, "备用件") {
				t.Errorf("用途最多列 2 条，实际 %q", r)
			}
		}
	}
	if !found {
		t.Fatalf("house 为 nil 时也要显示能换/能造，实际理由 %v", row.Reasons)
	}
}

// TestPhoneKeysInRoomNumberBoundary 覆盖 P2：房间号必须按完整数字匹配。
func TestPhoneKeysInRoomNumberBoundary(t *testing.T) {
	keys := []string{"12号房间钥匙", "1012号房间钥匙"}
	got := keysIn("去 12 号房间看看", keys)
	if len(got) != 1 || got[0] != "12号房间钥匙" {
		t.Fatalf("「12 号房间」只该命中 12 号房间钥匙，实际 %v", got)
	}
	got = keysIn("去 1012 号房间看看", keys)
	if len(got) != 1 || got[0] != "1012号房间钥匙" {
		t.Fatalf("「1012 号房间」只该命中 1012 号房间钥匙，实际 %v", got)
	}
	// 全名命中那一段同样要讲数字边界：描述里直接写全名时，
	// 「12号房间钥匙」是「1012号房间钥匙」的子串，不能被一起列进来。
	got = keysIn("带上1012号房间钥匙", keys)
	if len(got) != 1 || got[0] != "1012号房间钥匙" {
		t.Fatalf("全名「1012号房间钥匙」只该命中 1012 号房间钥匙，实际 %v", got)
	}
	// 两个完整房间号都被提到时两条都要列（不能因为边界检查退化成只认一个）。
	got = keysIn("去 12 号房间拿东西，再去 1012 号房间", keys)
	if len(got) != 2 {
		t.Fatalf("两个完整房间号都该命中，实际 %v", got)
	}
}

// TestPhoneKeysInDropsUnknownPhrase：库里没有的动词短语不再被塞进必带清单。
func TestPhoneKeysInDropsUnknownPhrase(t *testing.T) {
	got := keysIn("找到并带上星尘那个玩意儿的钥匙", nil)
	if len(got) != 0 {
		t.Fatalf("库里没有的名字不该进必带清单，实际 %v", got)
	}
}

// TestPhoneCountInIgnoresKills 覆盖 P2：击杀 / 距离描述里的数字不是物品数量。
func TestPhoneCountInIgnoresKills(t *testing.T) {
	cases := []struct {
		desc string
		want int
	}{
		{"消灭 5 个 Scav", 1},
		{"消灭 5 个 Scav，找到 2 个 硬盘", 2},
		{"找到 3 个 硬盘", 3},
		{"在距离 100 米处消灭 4 个 Scav", 1},
		{"上交战局中找到的 3 个 蓄电池", 3},
		{"使用 2 个 信号棒", 2},
		{"需要 ×4 个 图纸", 4},
	}
	for _, c := range cases {
		if got := countIn(c.desc); got != c.want {
			t.Errorf("countIn(%q) = %d，want %d", c.desc, got, c.want)
		}
	}
}

// TestPhoneFindHitsRelevanceOrdering 覆盖 P2：完全匹配 > 前缀匹配 > 包含匹配。
func TestPhoneFindHitsRelevanceOrdering(t *testing.T) {
	alias := func(id, name string) *catalog.ItemInfo {
		norm := catalog.NormName(name)
		return &catalog.ItemInfo{ID: id, Name: name, Norm: norm, NormLen: utf8.RuneCountInString(norm)}
	}
	idx := &catalog.ItemIndex{
		ByID: map[string]*catalog.ItemInfo{
			"contains": alias("contains", "超级 Eagle 包"),
			"prefix":   alias("prefix", "Eagle 弹药"),
			"exact":    alias("exact", "Eagle"),
		},
		// 模拟建库后的顺序：别名长的在前（contains > prefix > exact）。
		Sorted: []*catalog.ItemInfo{
			alias("contains", "超级 Eagle 包"),
			alias("prefix", "Eagle 弹药"),
			alias("exact", "Eagle"),
		},
	}
	hits := findHits(idx, catalog.NormName("eagle"))
	if len(hits) != 3 {
		t.Fatalf("应有 3 条命中，实际 %d", len(hits))
	}
	want := []string{"exact", "prefix", "contains"}
	for i, w := range want {
		if hits[i].info.ID != w {
			t.Fatalf("相关性排序不对：第 %d 条应为 %s，实际 %s（完整顺序 %v）", i+1, w, hits[i].info.ID, hitIDs(hits))
		}
	}
}

func hitIDs(hits []*findHit) []string {
	out := make([]string, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.info.ID)
	}
	return out
}

// slowItemInDesc 是改造前的全库逐条扫描实现，只用于和预筛版本对账。
func slowItemInDesc(idx *catalog.ItemIndex, desc string) *catalog.ItemInfo {
	nd := catalog.NormName(desc)
	if quest.RuneLen(nd) < 3 {
		return nil
	}
	for _, it := range idx.Sorted {
		nn := it.Norm
		if it.NormLen < 3 {
			continue
		}
		if noiseName(nn) {
			continue
		}
		if asciiOnly(it.Name) && it.NormLen <= 4 {
			continue
		}
		if strings.Contains(nd, nn) {
			if full, ok := idx.ByID[it.ID]; ok {
				return full
			}
			return it
		}
	}
	return nil
}

// TestPhoneItemInDescPrefilterMatchesFullScan 覆盖 P1-3：预筛只减少候选，不改变命中结果。
// 用内置 items.json 建真库，拿真实别名拼描述，逐条与全扫版本对账。
func TestPhoneItemInDescPrefilterMatchesFullScan(t *testing.T) {
	raw := loadLayerFile(t.TempDir(), "items.json")
	if len(raw) == 0 {
		t.Fatal("拿不到内置 items.json")
	}
	idx, ok := catalog.BuildItems(raw)
	if !ok || len(idx.Sorted) < 1000 {
		t.Fatalf("内置 items.json 建库失败：ok=%v sorted=%d", ok, len(idx.Sorted))
	}
	descs := []string{
		"在森林找到并获取第一个单轴光纤陀螺仪",
		"上交战局中找到的 3 个 冰镐",
		"使用MS2000指示器标记第一辆BMP-2步战车",
		"消灭 5 个 Scav，找到 U 盘",
		"塔科夫街区",
		"",
		"取得物品：青铜怀表",
	}
	// 再加一批用真实别名拼出来的句子（分配 step 采样，覆盖长名/短名/英文名）。
	for i := 0; i < len(idx.Sorted); i += 173 {
		descs = append(descs, "在海关找到并获取"+idx.Sorted[i].Name)
	}
	diff := 0
	for _, d := range descs {
		want := slowItemInDesc(idx, d)
		got := itemInDescIdx(idx, d)
		switch {
		case want == nil && got == nil:
		case want == nil || got == nil:
			diff++
			t.Errorf("预筛与全扫不一致（%q）：全扫 %v / 预筛 %v", d, want, got)
		case want.ID != got.ID || want.Name != got.Name:
			diff++
			t.Errorf("预筛命中了不同物品（%q）：全扫 %s/%q / 预筛 %s/%q", d, want.ID, want.Name, got.ID, got.Name)
		}
	}
	if diff > 0 {
		t.Fatalf("共 %d 条描述结果不一致", diff)
	}
}

// TestSourceStampReusesFileCache 覆盖 P1-2：ReadCachedJSON 把指纹存进 Store 的缓存项，
// sourceStamp 对同一份字节返回同一个戳；文件真变了就换新戳。
func TestSourceStampReusesFileCache(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "stamp-probe.json")
	if err := os.WriteFile(path, []byte(`{"a":1}`), 0o644); err != nil {
		t.Fatalf("写探针文件失败：%v", err)
	}
	data, ok := currentStore().ReadCachedJSON(path)
	if !ok {
		t.Fatal("ReadCachedJSON 读不到探针文件")
	}
	want := assets.RawSourceStamp(data)
	if got := sourceStamp(data); got != want {
		t.Fatalf("sourceStamp 复用缓存后结果不对：%q vs %q", got, want)
	}
	// 只读检查走 Store.CachedStamp，不再直接摸匿名全局 fileCache 的字段。
	if stamp, okEnt := currentStore().CachedStamp(path); !okEnt || stamp != want {
		t.Fatalf("assetStore 没存下指纹：ok=%v stamp=%q want=%q", okEnt, stamp, want)
	}

	// 换内容（长度也变，确保不靠 mtime 抖动）→ 必须重新算。
	if err := os.WriteFile(path, []byte(`{"a":12345}`), 0o644); err != nil {
		t.Fatalf("改写探针文件失败：%v", err)
	}
	data2, ok := currentStore().ReadCachedJSON(path)
	if !ok {
		t.Fatal("改写后 ReadCachedJSON 读不到")
	}
	if got, want2 := sourceStamp(data2), assets.RawSourceStamp(data2); got != want2 {
		t.Fatalf("换内容后 sourceStamp 不对：%q vs %q", got, want2)
	}
	if sourceStamp(data2) == want {
		t.Fatal("内容变了指纹却没变")
	}
}

// TestPhoneValueRankingCached 覆盖 P1-12：排行按物品索引缓存，且过滤/排序规则不变。
func TestPhoneValueRankingCached(t *testing.T) {
	it := func(id, name, cat string, slot int, price int64, lootable bool) *catalog.ItemInfo {
		return &catalog.ItemInfo{ID: id, Name: name, Cat: cat, Slot: slot, Price: price, Lootable: lootable}
	}
	v1 := it("v1", "值钱一号", "杂项", 1, 300000, true)
	v2 := it("v2", "值钱二号", "杂项", 2, 300000, true)
	melee := it("m1", "冰镐", "近战武器", 2, 0, true)
	key := it("k1", "宿舍钥匙", "钥匙", 1, 900000, true)
	cheap := it("c1", "便宜货", "杂项", 1, 1000, true)
	unpickable := it("u1", "鲨鱼匕首", "近战武器", 1, 900000, false)
	idx := &catalog.ItemIndex{ByID: map[string]*catalog.ItemInfo{
		"v1": v1, "v2": v2, "m1": melee, "k1": key, "c1": cheap, "u1": unpickable,
	}}
	rank := valueRanking(idx)
	if rank != valueRanking(idx) {
		t.Fatal("同一份物品索引应复用同一份排行缓存")
	}
	if len(rank.vals) != 2 || rank.vals[0].it.ID != "v1" || rank.vals[1].it.ID != "v2" {
		t.Fatalf("值钱排行应只留 v1/v2 且按每格价排序，实际 %v", rank.vals)
	}
	if len(rank.melee) != 1 || rank.melee[0].it.ID != "m1" || rank.melee[0].per != 0 {
		t.Fatalf("近战排行应只留能捡的 m1（per=0 也保留），实际 %v", rank.melee)
	}
}
