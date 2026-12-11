package main

import (
	"testing"
	"unicode/utf8"
)

// 这组测试锁的是 P1-A4 的「预计算」那一半：
// matchInSlotCats / phoneItemInDesc / phoneItemByName / phoneFindItems 现在读的是
// 建库时存下来的 Norm / NormLen / NormShort / NormShortLen，不再在循环里现算。
//
// 只要这四组字段和「现算」逐件一致，那些函数的语义就和改造前一模一样；
// 一旦哪天改了 normPhoneName 却忘了同步建库，这里会立刻红，而不是等某张截图认错物品。

// TestPhoneItemNormsPrecomputed 用**内置的完整 items.json**（走 embed 兜底，不读根目录的真实文件）
// 逐件对账：预计算值必须等于现算值，且字数必须是按 rune 数的。
func TestPhoneItemNormsPrecomputed(t *testing.T) {
	// 空目录 => loadLayerFile 落回二进制里那份，不受根目录覆盖层和别的用例影响。
	raw := loadLayerFile(t.TempDir(), "items.json")
	if len(raw) == 0 {
		t.Fatal("拿不到内置 items.json")
	}
	idx, ok := buildPhoneItems(raw)
	if !ok {
		t.Fatal("内置 items.json 解析失败")
	}
	if len(idx.byID) < 1000 || len(idx.sorted) < 1000 {
		t.Fatalf("前置条件：库里应该有上千件物品，实际 byID=%d sorted=%d", len(idx.byID), len(idx.sorted))
	}

	differs := 0
	check := func(label string, info *phoneItemInfo) {
		t.Helper()
		wantName := normPhoneName(info.Name)
		wantShort := normPhoneName(info.Short)
		if info.Norm != wantName || info.NormLen != utf8.RuneCountInString(wantName) {
			t.Fatalf("%s：Norm 预计算值和现算不一致 %q/%d vs %q/%d（名字 %q）",
				label, info.Norm, info.NormLen, wantName, utf8.RuneCountInString(wantName), info.Name)
		}
		if info.NormShort != wantShort || info.NormShortLen != utf8.RuneCountInString(wantShort) {
			t.Fatalf("%s：NormShort 预计算值和现算不一致 %q/%d vs %q/%d（简称 %q）",
				label, info.NormShort, info.NormShortLen, wantShort, utf8.RuneCountInString(wantShort), info.Short)
		}
		if info.Norm != "" && info.Norm != info.Name {
			differs++
		}
	}
	for id, info := range idx.byID {
		check("byID["+id+"]", info)
	}
	for _, info := range idx.sorted {
		check("sorted["+info.ID+"]", info)
	}
	// 归一化必须真的动过刀：全库里有大量名字带空格/连字符/大写，
	// 如果一件都没变，说明 normPhoneName 被绕过了（那 Norm 就是 Name 的假拷贝）。
	if differs < 100 {
		t.Fatalf("只有 %d 件物品的归一化名与原名不同，看着像没做归一化", differs)
	}
	t.Logf("物品 %d 件 / 别名 %d 条，其中 %d 件的归一化名与原名不同", len(idx.byID), len(idx.sorted), differs)
}

// TestPhoneItemNormsWeirdNames 专挑归一化会改字的几种写法：空格、全角数字、
// 被 OCR 认成汉字「一」的连字符、点号。
func TestPhoneItemNormsWeirdNames(t *testing.T) {
	raw := []byte(`{"items":{
		"a1":{"n":"车 载 急 救 包","s":"急救包"},
		"a2":{"n":"PR-MK2突击型","s":""},
		"a3":{"n":"车载急救包 ２","s":"·"},
		"a4":{"n":"SanDisk Extreme PRO","e":"SSD"}
	}}`)
	idx, ok := buildPhoneItems(raw)
	if !ok {
		t.Fatal("合成 items.json 解析失败")
	}
	cases := map[string]string{
		"a1": "车载急救包",    // 空格全去掉
		"a2": "prmk2突击型", // 大写降下来、连字符去掉
		"a3": "车载急救包2",   // 全角 ２ 折成半角 2
	}
	for id, want := range cases {
		info := idx.byID[id]
		if info == nil {
			t.Fatalf("合成数据里缺 %s", id)
		}
		if info.Norm != want {
			t.Fatalf("%s 的归一化名应该是 %q，实际 %q", id, want, info.Norm)
		}
		if info.NormLen != utf8.RuneCountInString(want) {
			t.Fatalf("%s 的字数不对：%d vs %d", id, info.NormLen, utf8.RuneCountInString(want))
		}
	}
	if got := idx.byID["a4"].Norm; got != "sandiskextremepro" {
		t.Fatalf("英文名归一化不对：%q", got)
	}
	// 别名条目也必须有 Norm：phoneItemInDesc / phoneFindItems 遍历的就是这张表。
	for _, info := range idx.sorted {
		if info.Norm == "" {
			t.Fatalf("别名条目 %s/%q 没有 Norm", info.ID, info.Name)
		}
		if info.NormLen != utf8.RuneCountInString(info.Norm) {
			t.Fatalf("别名条目 %s 的字数不对：%d", info.ID, info.NormLen)
		}
	}
}
