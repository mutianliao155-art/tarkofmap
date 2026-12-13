package assets

// etag.go —— 大 JSON 的「强 ETag + 304 Not Modified」（从 routes_task.go 顶部搬进来）。
//
// 搬家的原因只有一条：ETag 的取值必须来自 SourceStamp，而 SourceStamp 在本包里，
// 留着根目录那份就等于把同一套语义写两遍。逻辑本身一字未改。

import (
	"net/http"
	"strings"
)

// ServeJSONWithETag 用「强 ETag + 304 Not Modified」发一份大 JSON。
//
// 白名单里这几份单件不小（task-guides.json 883 KB、items.json 4.5 MB），
// 页面每刷新一次、手机上每 3 秒一轮都在整份重下。带上 ETag 之后浏览器会发
// If-None-Match，内容没变就只回一个 304 空体 —— 省掉的是整份字节，而不是缓存语义。
//
// 两个必须记住的点：
//  1. ETag 来自 SourceStamp(raw)。LoadLayerFile 是「磁盘优先」，所以根目录 JSON 一改内容就变、
//     ETag 立刻跟着变，客户端刷新必然拿到 200 + 新内容。**绝不能**把 ETag 建成「文件名+大小」
//     或者启动时算一次的常量 —— 那会变成「改了 JSON 却收到 304」这种陈旧返回。
//  2. Cache-Control 用 no-cache，不是 no-store：no-store 让浏览器连副本都不许存，
//     每次只能整份重下（ETag 白配）；no-cache 允许存，但每次使用前必须回来问一句，
//     正好配合 304。
func (s *Store) ServeJSONWithETag(w http.ResponseWriter, r *http.Request, raw []byte) {
	etag := `"` + s.SourceStamp(raw) + `"`
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("ETag", etag)
	if ETagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Write(raw)
}

// ETagMatches 判断 If-None-Match 里有没有当前 ETag。
// 请求头是逗号分隔的列表，还可能带 W/ 弱校验前缀（弱比较对 If-None-Match 是合法的）。
func ETagMatches(header, etag string) bool {
	if header == "" {
		return false
	}
	want := strings.TrimPrefix(etag, "W/")
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if part == "*" {
			// RFC 9110：`*` 表示「只要这份资源现在存在」。我们手里就有，按命中处理。
			return true
		}
		if strings.TrimPrefix(part, "W/") == want {
			return true
		}
	}
	return false
}
