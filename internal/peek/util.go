//go:build windows

package peek

// util.go —— 本包自用的纯辅助。
//
// 以前 runeLen 来自根目录 taskscan.go（package main），那是「peek → 根目录」
// 反向依赖的一部分。现在包内自带一份，语义与 taskscan.go 的同名函数逐字等价：
// runeLen(s) = len([]rune(s)) —— 与 utf8.RuneCountInString 在合法 UTF-8 上同值，
// 但迁移时按原写法保留，OCR 判分那条路径（ocr.RowsMulti 的 scoreFn）因此逐字未变。

// runeLen 按字符数算长度（中文物品名必须按 rune 而不是 byte 计）。
func runeLen(s string) int { return len([]rune(s)) }
