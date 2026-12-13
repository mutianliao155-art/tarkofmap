package main

import (
	"testing"
	"unicode/utf8"

	"tarkovmap/internal/catalog"
)

// 这组测试锁的是 P1-A4 的「预计算」那一半：
// matchInSlotCats / phoneItemInDesc / phoneItemByName / phoneFindItems 现在读的是
// 建库时存下来的 Norm / NormLen / NormShort / NormShortLen，不再在循环里现算。
//
// 只要这四组字段和「现算」逐件一致，那些函数的语义就和改造前一模一样；
// 一旦哪天改了 normPhoneName 却忘了同步建库，这里会立刻红，而不是等某张截图认错物品。
//
// 迁移说明（T12）：catalog_bridge.go / assets_bridge.go 拆除后，本文件直接调
// internal/catalog 与 internal/assets 的导出符号（BuildItems / NormName /
// (*Store).LoadLayerFile）。它验证的仍是「根包读到的字段与同一份归一化函数一致」。

// TestPhoneItemNormsPrecomputed 用**内置的完整 items.json**（走 embed 兜底，不读根目录的真实文件）
// 逐件对账：预计算值必须等于现算值，且字数必须是按 rune 数的。
func TestPhoneItemNormsPrecomputed(t *testing.T) {
	// 空目录 => LoadLayerFile 落回二进制里那份，不受根目录覆盖层和别的用例影响。
	// 用 defaultAssetStore（根目录 main.go 里那份，两份 embed 都注入了）保证走的是同一条兜底路径。
	raw := defaultAssetStore.LoadLayerFile(t.TempDir(), "items.json")
	if len(raw) == 0 {
		t.Fatal("拿不到内置 items.json")
	}
	idx, ok := catalog.BuildItems(raw)
	if !ok {
		t.Fatal("内置 items.json 解析失败")
	}
	if len(idx.ByID) < 1000 || len(idx.Sorted) < 1000 {
		t.Fatalf("前置条件：库里应该有上千件物品，实际 byID=%d sorted=%d", len(idx.ByID), len(idx.Sorted))
	}

	differs := 0
	check := func(label string, info *catalog.ItemInfo) {
		t.Helper()
		wantName := catalog.NormName(info.Name)
		wantShort := catalog.NormName(info.Short)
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
	for id, info := range idx.ByID {
		check("byID["+id+"]", info)
	}
	for _, info := range idx.Sorted {
		check("sorted["+info.ID+"]", info)
	}
	// 归一化必须真的动过刀：全库里有大量名字带空格/连字符/大写，
	// 如果一件都没变，说明 NormName 被绕过了（那 Norm 就是 Name 的假拷贝）。
	if differs < 100 {
		t.Fatalf("只有 %d 件物品的归一化名与原名不同，看着像没做归一化", differs)
	}
	t.Logf("物品 %d 件 / 别名 %d 条，其中 %d 件的归一化名与原名不同", len(idx.ByID), len(idx.Sorted), differs)
}
