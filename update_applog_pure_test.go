package main

// update.go / taskpoints.go 两块纯函数的边界测试：
//   - mapProjection / insideBase / pickFloorImage / pickFloorKey：坐标投影与楼层挑选，
//     错了就是「箭头画在别的楼层」或「点位整体偏移」；全部用手搓 Map，不读 maps.json；
//   - taskPoints 的运行期索引：byMap/byTask 的排序、指针直连 Maps（热替换契约）、
//     跨图拼接顺序与空 receiver 的降级。
//
// applog.go 的 TruncateTail 三组用例已随文件迁到 internal/fsutil/applog_test.go。
//
// 迁移说明（T12）：update.go 已迁进 internal/updater、taskpoints.go 已迁进 internal/quest、
// 类型在 internal/mapstate。桥接层拆除后这里直接 import 三个子包调导出符号，
// 判据（系数顺序、8% 余量边界、右开区间、占位层跳过、指针直连）一个字没动。

import (
	"strconv"
	"strings"
	"testing"

	"tarkovmap/internal/mapstate"
	"tarkovmap/internal/quest"
	"tarkovmap/internal/updater"
)

// TestMapProjectionAffine 锁 u = A*x + B*z + C、v = D*x + E*z + F 的系数顺序。
func TestMapProjectionAffine(t *testing.T) {
	m := mapstate.Map{Projection: mapstate.Projection{A: 2, B: -3, C: 100, D: 0.5, E: 4, F: -7}}
	cases := []struct{ x, z, wantU, wantV float64 }{
		{0, 0, 100, -7},
		{10, 20, 60, 78},
		{-5, 2.5, 82.5, 0.5},
	}
	for _, c := range cases {
		u, v := updater.MapProjection(m, c.x, c.z)
		if u != c.wantU || v != c.wantV {
			t.Errorf("mapProjection(x=%v, z=%v) = (%v, %v)，want (%v, %v)", c.x, c.z, u, v, c.wantU, c.wantV)
		}
	}
}

// TestInsideBaseEdges 覆盖「留 8% 余量」的闭区间边界。
func TestInsideBaseEdges(t *testing.T) {
	cases := []struct {
		u, v float64
		want bool
	}{
		{0.5, 0.5, true},
		{-0.08, 0.5, true},
		{1.08, 0.5, true},
		{0.5, -0.08, true},
		{0.5, 1.08, true},
		{-0.081, 0.5, false},
		{1.081, 0.5, false},
		{0.5, -0.081, false},
		{0.5, 1.081, false},
	}
	for _, c := range cases {
		if got := updater.InsideBase(c.u, c.v); got != c.want {
			t.Errorf("insideBase(%v, %v) = %v，want %v", c.u, c.v, got, c.want)
		}
	}
}

// TestPickFloorImage 覆盖区间命中（右开）、无命中取最近中点、无楼层回整图底图。
func TestPickFloorImage(t *testing.T) {
	m := mapstate.Map{
		Projection: mapstate.Projection{Image: "base.png"},
		Floors: []mapstate.Projection{
			{Image: "f1.png", Low: 0, High: 3},
			{Image: "f2.png", Low: 3, High: 6},
		},
	}
	cases := []struct {
		y    float64
		want string
		why  string
	}{
		{1, "f1.png", "区间内命中"},
		{2.999, "f1.png", "上界之前仍是本层"},
		{3, "f2.png", "Low <= y < High：上界属于下一层"},
		{5.9, "f2.png", "区间内命中第二层"},
		{6, "f2.png", "超出所有区间时取中点最近的层"},
		{-10, "f1.png", "远低于所有层时取中点最近的层"},
	}
	for _, c := range cases {
		if got := updater.PickFloorImage(m, c.y); got != c.want {
			t.Errorf("updater.PickFloorImage(y=%v) = %q，want %q（%s）", c.y, got, c.want, c.why)
		}
	}

	noFloors := mapstate.Map{Projection: mapstate.Projection{Image: "whole.png"}}
	if got := updater.PickFloorImage(noFloors, 42); got != "whole.png" {
		t.Errorf("没有楼层时应整图底图 whole.png，实际 %q", got)
	}
}

// TestPickFloorKeyKeepsGroupSuffix：同一张 SVG 按分组切层（工厂）必须带 #分组名，
// 否则四层会解析成同一个图层键。
func TestPickFloorKeyKeepsGroupSuffix(t *testing.T) {
	m := mapstate.Map{
		Projection: mapstate.Projection{Image: "maps/Factory.svg"},
		Floors: []mapstate.Projection{
			{Image: "maps/Factory.svg", Group: "Basement", Low: -10000, High: -0.6},
			{Image: "maps/Factory.svg", Group: "Ground_Floor", Low: -0.6, High: 3.2},
		},
	}
	if got := updater.PickFloorKey(m, 1); got != "maps/Factory.svg#Ground_Floor" {
		t.Errorf("命中地面层时 key 应为路径#分组名，实际 %q", got)
	}
	if got := updater.PickFloorKey(m, -5000); got != "maps/Factory.svg#Basement" {
		t.Errorf("地下层 key 不对：%q", got)
	}
	if got := updater.PickFloorKey(m, 99); got != "maps/Factory.svg#Ground_Floor" {
		t.Errorf("无命中时应取中点最近的层（地面层），实际 %q", got)
	}

	plain := mapstate.Map{
		Projection: mapstate.Projection{Image: "maps/floor-18.png"},
		Floors:     []mapstate.Projection{{Image: "maps/floor-18.png", Low: -0.9, High: 3}},
	}
	if got := updater.PickFloorKey(plain, 0); got != "maps/floor-18.png" {
		t.Errorf("没有 Group 的楼层 key 应就是图片路径，实际 %q", got)
	}
	if got := updater.PickFloorKey(mapstate.Map{}, 0); got != "" {
		t.Errorf("没有楼层时应返回空串，实际 %q", got)
	}
}

// TestPickFloorSkipsZeroPlaceholder 锁兜底路径的同一判据：`Low==0 && High==0` 是占位层，
// 「最近中点」也不能选它 —— 否则高度远离所有真实层时前端会切到一张并不存在的楼层底图。
// 这里的真实层中点（3 / 5）都比占位层中点（0）离 y=-1 更远，旧实现必然返回占位层。
func TestPickFloorSkipsZeroPlaceholder(t *testing.T) {
	m := mapstate.Map{
		Projection: mapstate.Projection{Image: "maps/Lab.svg"},
		Floors: []mapstate.Projection{
			{Image: "second.png", Group: "Second", Low: 2, High: 4},
			{Image: "placeholder.png", Group: "Placeholder", Low: 0, High: 0},
			{Image: "third.png", Group: "Third", Low: 4, High: 6},
		},
	}
	// y=-1：所有真实区间都不命中（-1 < 2）。占位层中点 0 距 1，Second 中点 3 距 4。
	if got := updater.PickFloorImage(m, -1); got != "second.png" {
		t.Errorf("兜底时不该选 0/0 占位层：updater.PickFloorImage(-1) = %q，want second.png", got)
	}
	if got := updater.PickFloorKey(m, -1); got != "second.png#Second" {
		t.Errorf("兜底时不该选 0/0 占位层：updater.PickFloorKey(-1) = %q，want second.png#Second", got)
	}
	// y=100：高过所有真实层，最近真实层是 Third（中点 5）。
	if got := updater.PickFloorImage(m, 100); got != "third.png" {
		t.Errorf("高过所有层时应取最近真实层 third.png，实际 %q", got)
	}
	if got := updater.PickFloorKey(m, 100); got != "third.png#Third" {
		t.Errorf("高过所有层时应取最近真实层 third.png#Third，实际 %q", got)
	}

	// 整张图的楼层全是 0/0 占位层：没有真实高度可依，兜底行为与旧版一致（取第一层），
	// 不允许因为「全跳过」而返回空串/空路径。
	allPlaceholder := mapstate.Map{
		Projection: mapstate.Projection{Image: "a.png"},
		Floors:     []mapstate.Projection{{Image: "a.png"}, {Image: "b.png"}},
	}
	if got := updater.PickFloorImage(allPlaceholder, 42); got != "a.png" {
		t.Errorf("全是占位层时应保持旧兜底（第一层 a.png），实际 %q", got)
	}
	if got := updater.PickFloorKey(allPlaceholder, 42); got != "a.png" {
		t.Errorf("全是占位层时应保持旧兜底（第一层 a.png），实际 %q", got)
	}
}

// pureTaskPointsFixture 手搓一份合并库：bigmap 4 点、factory 1 点，覆盖两张图两个任务。
func pureTaskPointsFixture() *quest.TaskPoints {
	return &quest.TaskPoints{
		Updated: "2026-01-02 03:04:05",
		Maps: map[string][]quest.TaskPoint{
			"bigmap": {
				{Task: "t2", Floor: "2", Step: 1, Desc: "b"},
				{Task: "t1", Floor: "1", Step: 2, Desc: "a2"},
				{Task: "t1", Floor: "1", Step: 1, Desc: "a1"},
				{Task: "t1", Floor: "0", Step: 9, Desc: "a0"},
			},
			"factory": {
				{Task: "t2", Desc: "f"},
			},
		},
		Tasks: map[string]string{"t1": "任务一"},
	}
}

// TestTaskPointsBuildIndexOrdersAndAliases 锁三件事：排序、指针直连 Maps、重建幂等。
func TestTaskPointsBuildIndexOrdersAndAliases(t *testing.T) {
	tp := pureTaskPointsFixture()
	tp.BuildIndex()

	got := []string{}
	for _, p := range tp.PointsOn("bigmap") {
		got = append(got, p.Task+"/"+p.Floor+"/"+strconv.Itoa(p.Step))
	}
	want := []string{"t1/0/9", "t1/1/1", "t1/1/2", "t2/2/1"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("bigmap 点位排序不对：got %v want %v", got, want)
	}

	// 指针必须指向 Maps 里的元素本身：热替换数据后前端拿到的 u/v 要立刻是新的。
	// 注意 byMap 是排过序的，不能按下标和 Maps 对齐 —— 只验证「是同一个对象」。
	pts := tp.PointsOn("bigmap")
	inMaps := map[*quest.TaskPoint]bool{}
	for i := range tp.Maps["bigmap"] {
		inMaps[&tp.Maps["bigmap"][i]] = true
	}
	for i, p := range pts {
		if !inMaps[p] {
			t.Fatalf("pointsOn 第 %d 个不是 Maps 元素的指针（%+v）", i, p)
		}
	}
	// 输入里 t1/0/9 是第 4 个元素（Maps 本身不排序），改它必须立刻反映到索引上。
	tp.Maps["bigmap"][3].Desc = "热替换后的描述"
	if tp.PointsOn("bigmap")[0].Desc != "热替换后的描述" {
		t.Error("改 Maps 里的点后索引没跟着变，指针直连契约被破坏")
	}

	// 重建幂等：taskIDs 去重升序、不会把上一轮的 id 留在切片尾部。
	tp.BuildIndex()
	if ids := tp.TaskIDs(); len(ids) != 2 || ids[0] != "t1" || ids[1] != "t2" {
		t.Fatalf("重建后 taskIDs 应为 [t1 t2]，实际 %v", ids)
	}
	if tp.Count() != 5 || len(tp.PointsOn("bigmap")) != 4 {
		t.Fatalf("重建后点数变了：count=%d bigmap=%d", tp.Count(), len(tp.PointsOn("bigmap")))
	}
}

// TestTaskPointsLookupEdges 覆盖空 receiver、未知图、空任务 id、跨图拼接顺序。
func TestTaskPointsLookupEdges(t *testing.T) {
	tp := pureTaskPointsFixture()
	tp.BuildIndex()

	if got := tp.PointsOn("nope"); got != nil {
		t.Errorf("未知图应返回 nil，实际 %d 条", len(got))
	}
	if got := tp.PointsOf("", ""); got != nil {
		t.Errorf("空任务 id 应返回 nil，实际 %d 条", len(got))
	}
	if got := tp.PointsOf("t1", "bigmap"); len(got) != 3 {
		t.Errorf("t1 在 bigmap 应有 3 个点，实际 %d", len(got))
	}
	if got := tp.PointsOf("t1", "factory"); got != nil {
		t.Errorf("t1 不在 factory，应为 nil，实际 %d 条", len(got))
	}
	// 任务 id 非空但库里没有：不限图的分支返回空切片（非 nil），调用方按长度判空。
	if got := tp.PointsOf("nope", ""); len(got) != 0 {
		t.Errorf("不存在的任务应返回 0 条，实际 %d 条", len(got))
	}

	// 不限图时按图 id 升序拼接：bigmap 在 factory 之前。
	all := tp.PointsOf("t2", "")
	if len(all) != 2 {
		t.Fatalf("t2 应跨 2 张图共 2 个点，实际 %d", len(all))
	}
	if all[0].Desc != "b" || all[1].Desc != "f" {
		t.Errorf("跨图拼接顺序应按图 id 升序（bigmap → factory），实际 %q,%q", all[0].Desc, all[1].Desc)
	}

	var nilTP *quest.TaskPoints
	if got := nilTP.PointsOn("bigmap"); got != nil {
		t.Errorf("nil receiver 的 pointsOn 应返回 nil，实际 %d 条", len(got))
	}
	if got := nilTP.PointsOf("t1", ""); got != nil {
		t.Errorf("nil receiver 的 pointsOf 应返回 nil，实际 %d 条", len(got))
	}
}

// TestTaskPointsCountInfoAndName 覆盖 /task-points 的元信息与任务名兜底。
func TestTaskPointsCountInfoAndName(t *testing.T) {
	tp := pureTaskPointsFixture()
	tp.BuildIndex()

	if got := tp.Count(); got != 5 {
		t.Errorf("count() 应为 5，实际 %d", got)
	}
	info := tp.Info()
	if info.Count != 5 || info.Updated != "2026-01-02 03:04:05" {
		t.Errorf("info 的 count/updated 不对：%+v", info)
	}
	if info.Maps["bigmap"] != 4 || info.Maps["factory"] != 1 || len(info.Maps) != 2 {
		t.Errorf("info.Maps 每图计数不对：%+v", info.Maps)
	}
	if got := tp.TaskPointName("t1"); got != "任务一" {
		t.Errorf("任务名应取 Tasks 表，实际 %q", got)
	}
	if got := tp.TaskPointName("t2"); got != "t2" {
		t.Errorf("Tasks 里没有的任务应回退成 id，实际 %q", got)
	}
	var nilTP *quest.TaskPoints
	if got := nilTP.TaskPointName("t9"); got != "t9" {
		t.Errorf("nil receiver 应回退成 id，实际 %q", got)
	}

	// 空库：buildIndex 不 panic，info.Maps 是空 map 而不是 nil（前端不需要额外判空）。
	empty := &quest.TaskPoints{}
	empty.BuildIndex()
	if empty.Count() != 0 || len(empty.PointsOn("x")) != 0 {
		t.Errorf("空库不该有点：count=%d", empty.Count())
	}
	ei := empty.Info()
	if ei.Maps == nil || len(ei.Maps) != 0 || ei.Count != 0 {
		t.Errorf("空库的 info 应是空 map / count 0，实际 %+v", ei)
	}
}
