package main

// ocr_bridge.go：根目录到 internal/ocr 的薄桥接层。
//
// 与 assets_bridge.go 同一个理由：执行引擎（runOcr / ocrSlots / forceKillTree / 行解析）
// 和双档缩放合并都搬进了 internal/ocr，根目录只留一层同签名转发，既有调用点
// （taskscan.go 的 scanShot、phone_snap.go 的抓图、peek_match.go 的光标取价、
// 以及 6 个测试文件）零签名破坏。
//
// 两处必须保持逐字等价的地方：
//   - ocrRowsMulti / mergeOCRRowScales 注入的判分函数是 `runeLen(normPhoneName(s))`。
//     迁移前合并逻辑就是按这个口径择优（「6L23」胜过「6L2ø」），换成别的等价物
//     （比如 utf8.RuneCountInString）在 NFC/NFKC 差异上会给出不同结果。
//   - init() 里把 embed 进来的脚本正文交给子包；不注入的话 Run 会起一个空脚本，
//     表现为「OCR 永远读不到字」。
import (
	"time"

	"tarkovmap/internal/ocr"
)

func init() {
	ocr.SetScript(ocrScript)
}

// ocrWord / ocrRow 是子包类型的别名（不是新类型）：
// 根目录所有 []ocrRow / []ocrWord 的调用与字面量都不用改一行。
type ocrWord = ocr.Word
type ocrRow = ocr.Row

// ===== 执行引擎 =====

func utf16LEBase64(s string) string { return ocr.UTF16LEBase64(s) }

func runOcr(path string, timeout time.Duration, scale float64) (string, error) {
	return ocr.Run(path, timeout, scale)
}

func ocrLines(path string, timeout time.Duration, scale float64) ([]string, error) {
	return ocr.Lines(path, timeout, scale)
}

func ocrRows(path string, timeout time.Duration, scale float64) ([]ocrRow, error) {
	return ocr.Rows(path, timeout, scale)
}

func parseOcrRows(text string) []ocrRow { return ocr.ParseRows(text) }

func imageWidth(path string) int { return ocr.ImageWidth(path) }

func firstLine(s string) string { return ocr.FirstLine(s) }

// ===== 双档缩放合并 =====
//
// scoreFn 必须与迁移前逐字等价：迁移前 mergeOCRRowScales 里写的是
// `runeLen(normPhoneName(r.Text)) > runeLen(normPhoneName(out[dup].Text))`。
func ocrRowScore(s string) int { return runeLen(normPhoneName(s)) }

func ocrRowsMulti(path string, timeout time.Duration) ([]ocrRow, error) {
	return ocr.RowsMulti(path, timeout, ocrRowScore)
}

func mergeOCRRowScales(a, b []ocrRow) []ocrRow {
	return ocr.MergeRowScales(a, b, ocrRowScore)
}
