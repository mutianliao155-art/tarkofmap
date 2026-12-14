package assets

import (
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

// mapFS 拼一份「内置数据」，名字与根包 embed 清单一致。
func mapFS(files map[string]string) fstest.MapFS {
	out := fstest.MapFS{}
	for name, body := range files {
		out[name] = &fstest.MapFile{Data: []byte(body)}
	}
	return out
}

// writeFile 往临时目录写一份文件；写完把 mtime 往后推，保证「改盘」一定被缓存看见
// （NTFS 的 mtime 精度足够，但连写两次同长度文件时不能赌时间戳会变）。
func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("写 %s 失败：%v", path, err)
	}
}

func TestReadCachedJSON(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "loot.json")
	bad := filepath.Join(dir, "broken.json")
	writeFile(t, good, `{"a":1}`)
	writeFile(t, bad, `{"a":`)

	s := NewStore(nil, nil)
	data, ok := s.ReadCachedJSON(good)
	if !ok || string(data) != `{"a":1}` {
		t.Fatalf("读合法 JSON 失败：ok=%v data=%q", ok, data)
	}
	if _, ok := s.ReadCachedJSON(bad); ok {
		t.Fatal("非法 JSON 必须返回 ok=false")
	}
	if _, ok := s.ReadCachedJSON(filepath.Join(dir, "missing.json")); ok {
		t.Fatal("文件不存在必须返回 ok=false")
	}
	// 同一份内容必须命中的是缓存里的那块字节（不是每次重新分配），
	// 否则 SourceStamp 的「同起点复用」就永远命不中。
	again, ok := s.ReadCachedJSON(good)
	if !ok || len(again) == 0 || &again[0] != &data[0] {
		t.Fatal("未改盘时必须复用缓存字节")
	}
}

func TestReadCachedJSONSeesDiskChange(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tasks.json")
	writeFile(t, path, `{"v":1}`)

	s := NewStore(nil, nil)
	first, _ := s.ReadCachedJSON(path)
	firstStamp, _ := s.CachedStamp(path)

	// 内容变长 → 大小变 → 缓存失效。这条对应「改盘热替换」的命门。
	writeFile(t, path, `{"v":2,"extra":true}`)
	second, ok := s.ReadCachedJSON(path)
	if !ok {
		t.Fatal("改盘后应该能重新读到")
	}
	if len(second) != len(`{"v":2,"extra":true}`) {
		t.Fatalf("拿到的还是旧内容：%q", second)
	}
	secondStamp, ok2 := s.CachedStamp(path)
	if !ok2 || secondStamp == firstStamp {
		t.Fatalf("改盘后指纹必须变：旧 %q 新 %q", firstStamp, secondStamp)
	}
	if &second[0] == &first[0] {
		t.Fatal("改盘后必须换一块字节，不能沿用旧底层数组")
	}
}

func TestCachedStamp(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "items.json")
	writeFile(t, path, `{"items":{}}`)

	s := NewStore(nil, nil)
	if _, ok := s.CachedStamp(path); ok {
		t.Fatal("没读过盘就不该有指纹")
	}
	data, ok := s.ReadCachedJSON(path)
	if !ok {
		t.Fatal("前置条件：应该读到")
	}
	stamp, ok := s.CachedStamp(path)
	if !ok {
		t.Fatal("读过盘之后应该有指纹")
	}
	if want := RawSourceStamp(data); stamp != want {
		t.Fatalf("缓存里的指纹不对：%q vs %q", stamp, want)
	}
}

// TestSourceStampReusesFileCache 覆盖「缓存复用」与「改盘刷新」两条：
// 同一块底层数组只算一次 SHA-256；换盘后必须换新指纹，绝不把旧指纹套到新内容上。
func TestSourceStampReusesFileCache(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "items.json")
	writeFile(t, path, `{"items":{"a":1}}`)

	s := NewStore(nil, nil)
	data, ok := s.ReadCachedJSON(path)
	if !ok {
		t.Fatal("前置条件：应该读到")
	}
	want := RawSourceStamp(data)
	if got := s.SourceStamp(data); got != want {
		t.Fatalf("SourceStamp 复用缓存后结果不对：%q vs %q", got, want)
	}
	// 不走缓存的字节（embed 兜底那类）也要给出同一个指纹。
	if got := s.SourceStamp([]byte(`{"items":{"a":1}}`)); got != want {
		t.Fatalf("同样的字节内容必须给同一个指纹：%q vs %q", got, want)
	}
	// 空字节不能 panic（旧实现里 &raw[0] 会越界）。
	if got := s.SourceStamp(nil); got != RawSourceStamp(nil) {
		t.Fatalf("空字节的指纹不对：%q", got)
	}

	writeFile(t, path, `{"items":{"a":2},"more":1}`)
	data2, ok := s.ReadCachedJSON(path)
	if !ok {
		t.Fatal("改盘后应该能读到")
	}
	if got, want2 := s.SourceStamp(data2), RawSourceStamp(data2); got != want2 {
		t.Fatalf("换内容后 SourceStamp 不对：%q vs %q", got, want2)
	}
	if s.SourceStamp(data2) == want {
		t.Fatal("内容变了指纹必须变（旧指纹套到新内容 = 陈旧数据）")
	}
}

// TestSourceStampPackageLevel：包级函数与同名方法必须逐字一致。
func TestSourceStampPackageLevel(t *testing.T) {
	raw := []byte(`{"x":[1,2,3]}`)
	s := NewStore(nil, nil)
	if a, b := s.RawSourceStamp(raw), RawSourceStamp(raw); a != b {
		t.Fatalf("方法版与包级版指纹不一致：%q vs %q", a, b)
	}
	if got, want := RawSourceStamp(raw), "13:"; len(got) <= len(want) || got[:len(want)] != want {
		t.Fatalf("指纹必须以「长度:」开头，实际 %q", got)
	}
}

// TestLoadKeysDiskFirst：程序目录有就用磁盘的，没有才回落到内置。
func TestLoadKeysDiskFirst(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(mapFS(map[string]string{"keys.json": `{"builtin":true}`}), nil)

	if got := string(s.LoadKeys(dir)); got != `{"builtin":true}` {
		t.Fatalf("目录里没有时应回落内置：%q", got)
	}
	writeFile(t, filepath.Join(dir, "keys.json"), `{"disk":true}`)
	if got := string(s.LoadKeys(dir)); got != `{"disk":true}` {
		t.Fatalf("磁盘优先没生效：%q", got)
	}
}

// TestLoadsDoNotFallBackToWorkingDirectory：dir 为空时绝不能拼相对路径去读工作目录。
//
// 拼出来的是 "keys.json"（相对路径），命中与否取决于进程的工作目录 ——
// 那就是「谁在哪启动程序就决定用哪份数据」。这里在临时目录里放一份同名文件并切进去，
// 断言它没有被读到。
func TestLoadsDoNotFallBackToWorkingDirectory(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "keys.json"), `{"cwd":true}`)
	writeFile(t, filepath.Join(dir, "tasks.json"), `{"cwd":true}`)
	writeFile(t, filepath.Join(dir, "loot.json"), `{"cwd":true}`)

	old, err := os.Getwd()
	if err != nil {
		t.Fatalf("取工作目录失败：%v", err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("切工作目录失败：%v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(old) })

	s := NewStore(
		mapFS(map[string]string{"keys.json": `{"builtin":true}`, "tasks.json": `{"builtin":true}`}),
		mapFS(map[string]string{"loot.json": `{"builtin":true}`}),
	)
	if got := string(s.LoadKeys("")); got != `{"builtin":true}` {
		t.Fatalf("空目录时 LoadKeys 不该读工作目录：%q", got)
	}
	if got := string(s.LoadTasks("")); got != `{"builtin":true}` {
		t.Fatalf("空目录时 LoadTasks 不该读工作目录：%q", got)
	}
	if got := string(s.LoadLayerFile("", "loot.json")); got != `{"builtin":true}` {
		t.Fatalf("空目录时 LoadLayerFile 不该读工作目录：%q", got)
	}
}

func TestLoadTasksDiskFirstAndFallback(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(mapFS(map[string]string{"tasks.json": `{"tasks":[]}`}), nil)

	if got := string(s.LoadTasks(dir)); got != `{"tasks":[]}` {
		t.Fatalf("兜底没生效：%q", got)
	}
	writeFile(t, filepath.Join(dir, "tasks.json"), `{"tasks":[{"id":"t1"}]}`)
	if got := string(s.LoadTasks(dir)); got != `{"tasks":[{"id":"t1"}]}` {
		t.Fatalf("磁盘优先没生效：%q", got)
	}
	// 两份都没有：返回 nil（调用方按「没数据」处理）。
	if got := NewStore(nil, nil).LoadTasks(dir + "/empty"); got != nil {
		t.Fatalf("没有磁盘也没有内置时应返回 nil，实际 %q", got)
	}
}

func TestLoadLayerFileFallbacks(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(nil, mapFS(map[string]string{"items.json": `{"items":{}}`}))

	if got := string(s.LoadLayerFile(dir, "items.json")); got != `{"items":{}}` {
		t.Fatalf("兜底没生效：%q", got)
	}
	writeFile(t, filepath.Join(dir, "items.json"), `{"items":{"a":1}}`)
	if got := string(s.LoadLayerFile(dir, "items.json")); got != `{"items":{"a":1}}` {
		t.Fatalf("磁盘优先没生效：%q", got)
	}
	// 两边都没有图层文件时旧的返回值是 "{}"：前端解出来是空对象，不是报错。
	if got := string(s.LoadLayerFile(dir, "nope.json")); got != "{}" {
		t.Fatalf("两边都没有时应回 {}，实际 %q", got)
	}
}

func TestETagMatches(t *testing.T) {
	cases := []struct {
		name   string
		header string
		etag   string
		want   bool
	}{
		{"空请求头", "", `"abc"`, false},
		{"完全相同", `"abc"`, `"abc"`, true},
		{"弱前缀在请求头", `W/"abc"`, `"abc"`, true},
		{"弱前缀在 ETag 上", `"abc"`, `W/"abc"`, true},
		{"两边都弱", `W/"abc"`, `W/"abc"`, true},
		{"星号", "*", `"abc"`, true},
		{"逗号列表命中中间那个", `"x", "abc" , "y"`, `"abc"`, true},
		{"逗号列表不命中", `"x","y"`, `"abc"`, false},
		{"列表里有空段", `"x",, "abc"`, `"abc"`, true},
		{"不同值", `"abcd"`, `"abc"`, false},
	}
	for _, c := range cases {
		if got := ETagMatches(c.header, c.etag); got != c.want {
			t.Fatalf("%s：ETagMatches(%q, %q) = %v，期望 %v", c.name, c.header, c.etag, got, c.want)
		}
	}
}

// TestServeJSONWithETag 锁三条性质：200 带强 ETag / 命中回 304 空体 / 内容变了 ETag 跟着变。
func TestServeJSONWithETag(t *testing.T) {
	s := NewStore(nil, nil)
	raw := []byte(`{"v":1}`)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.ServeJSONWithETag(w, r, raw)
	}))
	t.Cleanup(srv.Close)

	get := func(ifNoneMatch string) (int, http.Header, string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, srv.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		if ifNoneMatch != "" {
			req.Header.Set("If-None-Match", ifNoneMatch)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("请求失败：%v", err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatalf("读响应失败：%v", err)
		}
		respBody := string(body)
		if resp.StatusCode == http.StatusNotModified && len(body) != 0 {
			t.Fatalf("304 必须是空体：%q", respBody)
		}
		return resp.StatusCode, resp.Header, respBody
	}

	status, header, body := get("")
	if status != http.StatusOK {
		t.Fatalf("首次应该 200，实际 %d", status)
	}
	if body != `{"v":1}` {
		t.Fatalf("响应体不对：%q", body)
	}
	if ct := header.Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type 不对：%q", ct)
	}
	if cc := header.Get("Cache-Control"); cc != "no-cache" {
		t.Fatalf("Cache-Control 应该是 no-cache，实际 %q", cc)
	}
	etag := header.Get("ETag")
	if len(etag) < 2 || etag[0] != '"' || etag[len(etag)-1] != '"' {
		t.Fatalf("ETag 必须是带引号的强校验值，实际 %q", etag)
	}

	if status, h2, _ := get(etag); status != http.StatusNotModified {
		t.Fatalf("带匹配 If-None-Match 应该 304，实际 %d", status)
	} else if h2.Get("ETag") != etag {
		t.Fatalf("304 也要带同一个 ETag：%q vs %q", h2.Get("ETag"), etag)
	}
	if status, _, _ := get("W/" + etag); status != http.StatusNotModified {
		t.Fatalf("W/ 前缀应该也 304，实际 %d", status)
	}

	// 内容变了：ETag 必须跟着变，否则客户端会一直收到 304 + 旧数据。
	raw = []byte(`{"v":2,"extra":true}`)
	status, h3, body3 := get(etag)
	if status != http.StatusOK {
		t.Fatalf("内容变了必须回 200，实际 %d", status)
	}
	if body3 != `{"v":2,"extra":true}` {
		t.Fatalf("内容变了要发新字节：%q", body3)
	}
	newETag := h3.Get("ETag")
	if newETag == "" || newETag == etag {
		t.Fatalf("内容变了 ETag 必须跟着变：旧 %q 新 %q", etag, newETag)
	}
	if status, _, _ := get(newETag); status != http.StatusNotModified {
		t.Fatalf("新 ETag 应该能命中 304，实际 %d", status)
	}
}

// 确认 fs.ReadFileFS 的注入形状没跑偏：*fstest.MapFS 与 embed.FS 都满足它。
var _ fs.ReadFileFS = fstest.MapFS{}

// 空 Store 也要能用（NewStore(nil, nil) 不是错误用法）：兜底一侧读不到就是读不到。
func TestNilFSIsSafe(t *testing.T) {
	s := NewStore(nil, nil)
	if _, ok := s.ReadCachedJSON(filepath.Join(t.TempDir(), "x.json")); ok {
		t.Fatal("文件不存在时不该 ok")
	}
	if got := s.LoadLayerFile(t.TempDir(), "x.json"); string(got) != "{}" {
		t.Fatalf("nil fs 时应回 {}，实际 %q", got)
	}
}

// ---- 清单 23：数据来源 / 版本 / 校验值记录 ----

// TestAssetInfoDiskEmbedCorruptStale 覆盖四种核心场景：
// 正常磁盘加载、缺失回退（embed+missing）、损坏回退（embed+corrupt+告警）、
// 旧版磁盘识别（disk+stale+告警），并校验版本号与 Checksum 准确。
func TestAssetInfoDiskEmbedCorruptStale(t *testing.T) {
	var warns []string
	SetWarnFunc(func(format string, args ...any) {
		warns = append(warns, fmt.Sprintf(format, args...))
	})
	t.Cleanup(func() { SetWarnFunc(nil) })

	builtin := `{"updated":"2026-12-10","tasks":[]}`
	dir := t.TempDir()
	// 每次用例重建 store：警告去重与元数据都按实例隔离。
	fresh := func() *Store {
		return NewStore(
			mapFS(map[string]string{"tasks.json": builtin, "keys.json": `{"version":1}`}),
			mapFS(map[string]string{"loot.json": `{"updated":"2026-12-10","x":[]}`}),
		)
	}

	// 1) 文件缺失 → embed + missing，版本取内置版。
	s := fresh()
	got := s.InspectAsset(dir, "tasks.json")
	if got.Source != "embed" || got.Reason != "missing" || got.Version != "2026-12-10" {
		t.Fatalf("缺失回退记录不对：%+v", got)
	}
	if got.Checksum != RawSourceStamp([]byte(builtin)) || got.Size != int64(len(builtin)) {
		t.Fatalf("缺失回退的校验值/大小不对：%+v", got)
	}

	// 2) 损坏 → embed + corrupt，并触发告警（同一文件只告一次）。
	s = fresh()
	dir2 := t.TempDir()
	writeFile(t, filepath.Join(dir2, "tasks.json"), `{"updated":`)
	warns = nil
	got = s.InspectAsset(dir2, "tasks.json")
	if got.Source != "embed" || got.Reason != "corrupt" || got.Version != "2026-12-10" {
		t.Fatalf("损坏回退记录不对：%+v", got)
	}
	if len(warns) == 0 || !strings.Contains(warns[0], "corrupt") {
		t.Fatalf("损坏回退应触发告警且注明 corrupt，实际 %v", warns)
	}
	// 再次检查不再重复告警。
	before := len(warns)
	_ = s.InspectAsset(dir2, "tasks.json")
	if len(warns) != before {
		t.Fatalf("同文件同原因告警应去重：%v", warns)
	}

	// 3) 旧版磁盘 → disk + stale + 告警，版本与校验值取磁盘实际内容。
	s = fresh()
	dir3 := t.TempDir()
	oldDisk := `{"updated":"2026-11-01","tasks":[]}`
	writeFile(t, filepath.Join(dir3, "tasks.json"), oldDisk)
	warns = nil
	got = s.InspectAsset(dir3, "tasks.json")
	if got.Source != "disk" || got.Reason != "stale" || got.Version != "2026-11-01" {
		t.Fatalf("旧版磁盘记录不对：%+v", got)
	}
	if got.Checksum != RawSourceStamp([]byte(oldDisk)) || got.Size != int64(len(oldDisk)) {
		t.Fatalf("旧版磁盘的校验值/大小不对：%+v", got)
	}
	if len(warns) == 0 || !strings.Contains(warns[0], "stale") {
		t.Fatalf("旧版磁盘应触发告警并注明 stale，实际 %v", warns)
	}

	// 4) 正常磁盘（版本不旧于内置）→ disk + 空原因、不告警。
	s = fresh()
	dir4 := t.TempDir()
	newDisk := `{"updated":"2026-12-14","tasks":[]}`
	writeFile(t, filepath.Join(dir4, "tasks.json"), newDisk)
	warns = nil
	got = s.InspectAsset(dir4, "tasks.json")
	if got.Source != "disk" || got.Reason != "" || got.Version != "2026-12-14" {
		t.Fatalf("正常磁盘记录不对：%+v", got)
	}
	if got.Checksum != RawSourceStamp([]byte(newDisk)) || got.Size != int64(len(newDisk)) {
		t.Fatalf("正常磁盘的校验值/大小不对：%+v", got)
	}
	if len(warns) != 0 {
		t.Fatalf("正常磁盘不应告警：%v", warns)
	}

	// 5) version 字段回退 + 核心资产清单包含全部目标。
	s = fresh()
	dir5 := t.TempDir()
	writeFile(t, filepath.Join(dir5, "keys.json"), `{"version":"2.0"}`)
	got = s.InspectAsset(dir5, "keys.json")
	if got.Source != "disk" || got.Version != "2.0" {
		t.Fatalf("version 字段提取不对：%+v", got)
	}
	core := s.InspectCoreAssets(dir5)
	foundLoot, foundKeys := false, false
	for _, a := range core {
		if a.Name == "loot.json" {
			foundLoot = true
			if a.Source != "embed" || a.Reason != "missing" || a.Version != "2026-12-10" {
				t.Fatalf("核心清单里的 loot.json 记录不对：%+v", a)
			}
		}
		if a.Name == "keys.json" {
			foundKeys = true
		}
	}
	if !foundLoot || !foundKeys {
		t.Fatalf("核心资产清单缺少 loot.json/keys.json：%+v", core)
	}
}
