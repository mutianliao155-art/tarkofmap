package main

// catalog_bridge.go：根目录到 internal/catalog 的薄桥接层。
//
// 物品索引本体（ItemInfo / ItemIndex / BuildItems / LoadItems / NormName）与整套
// 名称·槽位匹配引擎已经搬进 internal/catalog，根目录只留两层东西：
//   1. 类型别名（不是新类型）：根目录尚未迁出的 phone 域文件与单测里的
//      *phoneItemInfo / *phoneItemIndex 字面量、复合字面量、字段访问一行都不用改，
//      而且它们读到的就是 catalog 那张表本身（不是拷贝）；
//   2. 同签名的转发函数：所有既有调用点（phone_board / phone_judge / phone_picks /
//      phone_snap / routes_phone / ocr_bridge 的判分函数）保持原样。
//
// 唯一的形状变化是索引字段从私有改成导出（byID → ByID 等），因为 Go 的跨包访问
// 只能看见导出标识符。本单已把根目录所有调用点与用例一并改成导出名。
//
// 为什么 loadPhoneItems 的参数是 exeFolder 而不是常量：单测靠直接改 exeFolder
// （useTempExeFolder）把物品库指到临时目录，所以这里必须传函数式的当前值。
import (
	"tarkovmap/internal/catalog"
)

// 类型别名：以下三种在根目录继续沿用旧名字。
type (
	phoneItemInfo  = catalog.ItemInfo
	phoneNameNorm  = catalog.NameNorm
	phoneItemIndex = catalog.ItemIndex
)

// ===== 物品索引 =====

// loadPhoneItems 读 exeFolder 下的 items.json（磁盘优先、embed 兜底）并缓存。
func loadPhoneItems() *phoneItemIndex {
	return catalog.LoadItems(defaultAssetStore, exeFolder)
}

// buildPhoneItems 是纯解析入口（单测直接喂合成 JSON，不碰磁盘）。
func buildPhoneItems(raw []byte) (*phoneItemIndex, bool) {
	return catalog.BuildItems(raw)
}

// phonePickPrice 取「PVE 优先、没数才退回 PVP」的单个口径价格。
func phonePickPrice(pve, pv int64) int64 {
	return catalog.PickPrice(pve, pv)
}

// normPhoneName 把 OCR 读出来的「车 载 急 救 包」压成「车载急救包」。
func normPhoneName(s string) string {
	return catalog.NormName(s)
}

func isASCIIAlnum(r rune) bool {
	return catalog.IsASCIIAlnum(r)
}

// ===== 名称 / 槽位匹配引擎 =====

func initPhoneSlotLabels() {
	catalog.InitSlotLabels()
}

func phoneSlotLabelOf(text string) string {
	return catalog.SlotLabelOf(text)
}

func phoneDigitsOnly(s string) bool {
	return catalog.DigitsOnly(s)
}

func phoneLabelSegments(r ocrRow) []string {
	return catalog.LabelSegments(r)
}

func phoneLabelLooksName(seg string) bool {
	return catalog.LabelLooksName(seg)
}

func phoneMatchSplitLabel(idx *phoneItemIndex, tags []string, row ocrRow) (*phoneItemInfo, string) {
	return catalog.MatchSplitLabel(idx, tags, row)
}

func matchInAnySlot(idx *phoneItemIndex, norm string, tags []string) *phoneItemInfo {
	return catalog.MatchInAnySlot(idx, norm, tags)
}

func bestPhoneMatchWithSlot(idx *phoneItemIndex, norm string, tags []ocrRow, row ocrRow) *phoneItemInfo {
	return catalog.BestMatchWithSlot(idx, norm, tags, row)
}

func matchInSlotCats(idx *phoneItemIndex, norm, hint string) *phoneItemInfo {
	return catalog.MatchInSlotCats(idx, norm, hint)
}

func bestPhoneMatch(idx *phoneItemIndex, norm string) *phoneItemInfo {
	return catalog.BestMatch(idx, norm)
}

func phoneSlotHint(tags []ocrRow, row ocrRow) string {
	return catalog.SlotHint(tags, row)
}

func phonePickBySlot(idx *phoneItemIndex, ids []string, hint string) *phoneItemInfo {
	return catalog.PickBySlot(idx, ids, hint)
}

func phonePickCrossCat(hits []*phoneItemInfo) *phoneItemInfo {
	return catalog.PickCrossCat(hits)
}
