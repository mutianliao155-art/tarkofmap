package quest

import (
	"os"
	"path/filepath"
	"testing"
)

// 藏身处等级过滤的口径测试。
// 这批断言锁的是「什么时候不过滤」和「过滤时按设施取级」——这两个搞反了，
// 玩家会看到比实际多得多的数量（电线 124 件），或者干脆一件都不显示。
//
// 缓存重置一律走 ResetHideoutLevels()：迁移前这里直接改 hideoutLevelStore.once/levels，
// 跨包之后那样写不了，语义等价（once=false + levels=nil → 下次现读磁盘）。

// useTempAppDir 把运行态目录指到临时目录，返回目录并登记恢复。
func useTempAppDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	SetAppDirProvider(func() string { return dir })
	t.Cleanup(func() { SetAppDirProvider(func() string { return "../.." }); ResetHideoutLevels() })
	ResetHideoutLevels()
	return dir
}

func TestSanitizeLevels(t *testing.T) {
	in := map[string]int{
		"武器架":   3,
		" 医疗站 ": 2,
		"":      5,
		"靶场":    -1,
		"仓库":    9,
	}
	out := sanitizeLevels(in)
	if out["武器架"] != 3 {
		t.Fatalf("武器架 应保留 3，实际 %d", out["武器架"])
	}
	if out["医疗站"] != 2 {
		t.Fatalf("名子要去空格：医疗站 应保留 2，实际 %v", out)
	}
	if _, ok := out[""]; ok {
		t.Fatal("空名字应被丢掉")
	}
	if _, ok := out["靶场"]; ok {
		t.Fatal("负数等级应被丢掉")
	}
	if out["仓库"] != 6 {
		t.Fatalf("超过 6 级应夹到 6，实际 %d", out["仓库"])
	}
}

func TestFilterHideoutNeeds(t *testing.T) {
	needs := []HideoutNeed{
		{ST: "武器架", Lv: 1, Qty: 5},
		{ST: "武器架", Lv: 2, Qty: 10},
		{ST: "武器架", Lv: 3, Qty: 15},
		{ST: "医疗站", Lv: 1, Qty: 2},
	}
	// 空 levels = 不过滤（老行为），一根都不能少。
	if got := FilterHideoutNeeds(needs, nil); len(got) != 4 {
		t.Fatalf("levels 为空时不应过滤，实际剩 %d 条", len(got))
	}
	if got := FilterHideoutNeeds(needs, map[string]int{}); len(got) != 4 {
		t.Fatalf("空 map 时不应过滤，实际剩 %d 条", len(got))
	}

	// 武器架 2 级、医疗站没设（=0 级，还没盖）→ 只留武器架 1、2 级。
	got := FilterHideoutNeeds(needs, map[string]int{"武器架": 2})
	if len(got) != 2 {
		t.Fatalf("武器架 2 级应只剩 2 条，实际 %d：%v", len(got), got)
	}
	for _, h := range got {
		if h.ST != "武器架" || h.Lv > 2 {
			t.Fatalf("留下了不该留的：%v", h)
		}
	}

	// 1 级只留 1 级。
	got = FilterHideoutNeeds(needs, map[string]int{"武器架": 1})
	if len(got) != 1 || got[0].Lv != 1 {
		t.Fatalf("武器架 1 级应只剩 1 条 1 级，实际 %v", got)
	}

	// 全建成 6 级 → 一条不丢。
	got = FilterHideoutNeeds(needs, map[string]int{"武器架": 6, "医疗站": 6})
	if len(got) != 4 {
		t.Fatalf("全建满时不应丢需求，实际 %d", len(got))
	}
}

func TestBuiltLevel(t *testing.T) {
	if BuiltLevel(map[string]int{"武器架": 3}, "武器架") != 3 {
		t.Fatal("BuiltLevel 取值错")
	}
	if BuiltLevel(map[string]int{"武器架": 3}, " 武器架 ") != 3 {
		t.Fatal("BuiltLevel 应 trim 名字")
	}
	if BuiltLevel(map[string]int{"武器架": 3}, "靶场") != 0 {
		t.Fatal("没设过的设施应返回 0")
	}
	if BuiltLevel(nil, "武器架") != 0 {
		t.Fatal("nil map 应返回 0")
	}
}

func TestSaveLoadHideoutLevels(t *testing.T) {
	// 换成临时目录，别动项目里的 hideout-levels.json。
	dir := useTempAppDir(t)

	if levels := LoadHideoutLevels(); len(levels) != 0 {
		t.Fatalf("没有文件时应为空，实际 %v", levels)
	}
	if err := SaveHideoutLevels(map[string]int{"武器架": 3, "靶场": 2}); err != nil {
		t.Fatalf("save 失败：%v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "hideout-levels.json")); err != nil {
		t.Fatalf("文件没写出来：%v", err)
	}
	levels := LoadHideoutLevels()
	if levels["武器架"] != 3 || levels["靶场"] != 2 {
		t.Fatalf("回读不一致：%v", levels)
	}
	// 写空 = 回到不过滤。
	if err := SaveHideoutLevels(nil); err != nil {
		t.Fatalf("写空失败：%v", err)
	}
	if levels := LoadHideoutLevels(); len(levels) != 0 {
		t.Fatalf("写空后应为空（= 不过滤），实际 %v", levels)
	}
}

// ResetHideoutLevels 必须让「下一次读」重新落盘 —— 这是根目录热重载契约的底座：
// 以前靠直接写 hideoutLevelStore.once=false，现在只能走这个入口。
func TestResetHideoutLevelsReloads(t *testing.T) {
	dir := useTempAppDir(t)
	if err := SaveHideoutLevels(map[string]int{"武器架": 2}); err != nil {
		t.Fatal(err)
	}
	if got := LoadHideoutLevels(); got["武器架"] != 2 {
		t.Fatalf("前置条件：内存副本应是 2，实际 %v", got)
	}
	// 磁盘被改（等价于另一个进程/用例写了新值），不清缓存读不到。
	if err := os.WriteFile(filepath.Join(dir, "hideout-levels.json"), []byte(`{"武器架":5}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := LoadHideoutLevels(); got["武器架"] != 2 {
		t.Fatalf("没有 ResetHideoutLevels 时不该重读磁盘，实际 %v", got)
	}
	ResetHideoutLevels()
	if got := LoadHideoutLevels(); got["武器架"] != 5 {
		t.Fatalf("ResetHideoutLevels 之后应重读磁盘拿到 5，实际 %v", got)
	}
}

func TestHideoutStationsNotEmpty(t *testing.T) {
	st := HideoutStations()
	if len(st) < 20 {
		t.Fatalf("设施名应该从 items.json 反推出 20 个以上，实际 %d：%v", len(st), st)
	}
	for _, name := range st {
		if name == "" {
			t.Fatal("设施名里混进了空串")
		}
	}
	t.Logf("设施 %d 个", len(st))
}

func TestApplyHideoutLevels(t *testing.T) {
	// 电线：任务 10 件 + 藏身处 124 件（12 条需求，最高 6 级）。
	const wire = "5c06779c86f77426e00dd782"
	LoadItemNeeds("../..")
	rows := LoadItemNeedRows()
	var base *ItemNeedRow
	for i := range rows {
		if rows[i].ID == wire {
			base = &rows[i]
			break
		}
	}
	if base == nil {
		t.Skip("items.json 里没有电线，跳过")
	}
	if len(base.Hideout) < 10 {
		t.Fatalf("电线的藏身处需求应 ≥10 条，实际 %d", len(base.Hideout))
	}

	// levels 为空 → 原样返回，一条不动。
	if got := ApplyHideoutLevels(rows, nil); len(got) != len(rows) {
		t.Fatalf("levels 为空时行数不应变：%d → %d", len(rows), len(got))
	}

	// 全部设施都建到 6 级 → 货真价值的还是那 12 条（因为数据里最高就 6 级）。
	all := map[string]int{}
	for _, name := range HideoutStations() {
		all[name] = 6
	}
	full := ApplyHideoutLevels(rows, all)
	var fullWire *ItemNeedRow
	for i := range full {
		if full[i].ID == wire {
			fullWire = &full[i]
			break
		}
	}
	if fullWire == nil {
		t.Fatal("全建成 6 级后电线不该消失")
	}
	if len(fullWire.Hideout) != len(base.Hideout) {
		t.Fatalf("全建满时藏身处条数应不变：%d → %d", len(base.Hideout), len(fullWire.Hideout))
	}

	// 只建武器架 2 级 → 电线的藏身处需求只剩「武器架 2 级 ×10」一条。
	one := ApplyHideoutLevels(rows, map[string]int{"武器架": 2})
	var oneWire *ItemNeedRow
	for i := range one {
		if one[i].ID == wire {
			oneWire = &one[i]
			break
		}
	}
	if oneWire == nil {
		t.Fatal("只建武器架 2 级时电线仍有任务需求，不该消失")
	}
	if len(oneWire.Hideout) != 1 {
		t.Fatalf("只建武器架 2 级时应只剩 1 条，实际 %d：%v", len(oneWire.Hideout), oneWire.Hideout)
	}
	if oneWire.Hideout[0] != "武器架 2 级 ×10" {
		t.Fatalf("应保留「武器架 2 级 ×10」，实际 %q", oneWire.Hideout[0])
	}

	// 只建武器架 1 级 → 电线的藏身处需求为 0（数据里电线最低就是 2 级），
	// 但它还有任务要，所以整行不能消失。
	zero := ApplyHideoutLevels(rows, map[string]int{"武器架": 1})
	var zeroWire *ItemNeedRow
	for i := range zero {
		if zero[i].ID == wire {
			zeroWire = &zero[i]
			break
		}
	}
	if zeroWire == nil {
		t.Fatal("只建 1 级时电线仍有任务需求，不该消失")
	}
	if len(zeroWire.Hideout) != 0 {
		t.Fatalf("只建武器架 1 级时电线不该还有藏身处需求（数据最低 2 级），实际 %v", zeroWire.Hideout)
	}
	t.Logf("电线：全量 %d 条 → 武器架2级 %v → 武器架1级 %v",
		len(base.Hideout), oneWire.Hideout, zeroWire.Hideout)
}

func TestTaskNeedsHideoutFiltered(t *testing.T) {
	// 「肥料」要电线 ×10，藏身处还 124 件。设了等级后接口要标 hideoutFiltered=true。
	useTempAppDir(t)

	const fert = "5c1128e386f7746565181106"
	set := TaskNeedsOf(fert, "肥料")
	if set.HideoutFiltered {
		t.Fatal("没设等级时 hideoutFiltered 应为 false")
	}
	if err := SaveHideoutLevels(map[string]int{"武器架": 2}); err != nil {
		t.Fatal(err)
	}
	set = TaskNeedsOf(fert, "肥料")
	if !set.HideoutFiltered {
		t.Fatal("设了等级后 hideoutFiltered 应为 true")
	}
	var wire *TaskNeedItem
	for i := range set.Items {
		if set.Items[i].Name == "电线" {
			wire = &set.Items[i]
			break
		}
	}
	if wire == nil {
		t.Fatal("肥料里应有电线")
	}
	if wire.HideoutQty != 10 {
		t.Fatalf("只建武器架 2 级时电线应为 10 件（武器架 2 级 ×10），实际 %d", wire.HideoutQty)
	}
	t.Logf("电线：等级过滤后 %d 件（藏身处明细 %v）", wire.HideoutQty, wire.Hideout)
}
