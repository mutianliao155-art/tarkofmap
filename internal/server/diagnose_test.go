package server

// 一键运行诊断（清单 56）与 /position 截图异常细分（清单 08）的接口测试。
//
// 覆盖：
//   - GET /diagnose 桌面本机 200，返回 6 项结构化检查（id/name/status/summary/detail/hint）；
//   - 手机端（AppEnv.Mobile=true）与局域网非回环来源 403；
//   - 截图路径错误 / 无效截图能指出具体原因（ShotDiagnostic 六类）；
//   - 导出 reportText 不包含本机用户名、完整路径与完整令牌；
//   - /position 的 ShotIssue/ShotCode/ShotHint 在异常时给出、恢复正常后清空。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tarkovmap/internal/fsutil"
	"tarkovmap/internal/mapstate"
)

type diagnoseResponse struct {
	OK     bool `json:"ok"`
	Checks []struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Status  string `json:"status"`
		Summary string `json:"summary"`
		Detail  string `json:"detail"`
		Hint    string `json:"hint"`
	} `json:"checks"`
	ReportText string `json:"reportText"`
}

func newDiagMux(dir, logs string, logErr error, mobile bool) *http.ServeMux {
	mux := http.NewServeMux()
	RegisterSystemRoutes(mux, &AppEnv{Folder: dir, Logs: logs, LogConfigErr: logErr, Mobile: mobile})
	RegisterMapRoutes(mux, &AppEnv{Folder: dir, Logs: logs, LogConfigErr: logErr, Mobile: mobile})
	return mux
}

func diagnoseGet(t *testing.T, mux *http.ServeMux, remote string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/diagnose", nil)
	if remote != "" {
		req.RemoteAddr = remote
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w
}

// TestDiagnoseDesktopReturnsSixChecks：桌面本机 200 + 6 项检查齐备。
func TestDiagnoseDesktopReturnsSixChecks(t *testing.T) {
	dir := useTempExeFolder(t)
	shots := t.TempDir()
	mux := newDiagMux(shots, dir, os.ErrNotExist, false)
	w := diagnoseGet(t, mux, "127.0.0.1:53000")
	if w.Code != http.StatusOK {
		t.Fatalf("GET /diagnose 桌面端应 200，实际 %d：%s", w.Code, w.Body.String())
	}
	var got diagnoseResponse
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("/diagnose 回包不是合法 JSON：%v", err)
	}
	if len(got.Checks) != 7 {
		t.Fatalf("应返回 7 项检查，实际 %d 项", len(got.Checks))
	}
	wantIDs := []string{"screenshot_path", "log_source", "map_source", "coords", "floor", "phone", "data_sources"}
	for i, c := range got.Checks {
		if c.ID != wantIDs[i] {
			t.Errorf("第 %d 项 id = %q，want %q", i, c.ID, wantIDs[i])
		}
		if c.Name == "" || c.Summary == "" {
			t.Errorf("第 %d 项（%s）缺少 name/summary：%+v", i, c.ID, c)
		}
		if c.Status != "ok" && c.Status != "warn" && c.Status != "error" {
			t.Errorf("第 %d 项状态非法：%q", i, c.Status)
		}
	}
	if got.ReportText == "" {
		t.Fatal("reportText 不能为空")
	}
}

// TestDiagnoseMobileAndNonLoopbackForbidden：手机面与非回环来源必须 403。
func TestDiagnoseMobileAndNonLoopbackForbidden(t *testing.T) {
	dir := useTempExeFolder(t)
	shots := t.TempDir()

	mobileMux := newDiagMux(shots, dir, nil, true)
	if w := diagnoseGet(t, mobileMux, "127.0.0.1:53000"); w.Code != http.StatusForbidden {
		t.Fatalf("手机面 GET /diagnose 应 403，实际 %d", w.Code)
	}
	desktopMux := newDiagMux(shots, dir, nil, false)
	if w := diagnoseGet(t, desktopMux, "192.168.1.20:51000"); w.Code != http.StatusForbidden {
		t.Fatalf("局域网来源 GET /diagnose 应 403，实际 %d", w.Code)
	}
}

// TestDiagnoseReportsShotPathAndInvalidShot：截图路径错误与无效截图能指出具体原因。
func TestDiagnoseReportsShotPathAndInvalidShot(t *testing.T) {
	dir := useTempExeFolder(t)
	withMapChoice(t, "factory4_day")

	// 路径错误：目录不存在 → screenshot_path error，coords 指出 dir_unreadable。
	missing := filepath.Join(t.TempDir(), "不存在")
	mux := newDiagMux(missing, dir, nil, false)
	w := diagnoseGet(t, mux, "127.0.0.1:53000")
	var got diagnoseResponse
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("/diagnose 回包不是合法 JSON：%v", err)
	}
	var shotCheck, coordCheck *struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Status  string `json:"status"`
		Summary string `json:"summary"`
		Detail  string `json:"detail"`
		Hint    string `json:"hint"`
	}
	for i := range got.Checks {
		switch got.Checks[i].ID {
		case "screenshot_path":
			shotCheck = &got.Checks[i]
		case "coords":
			coordCheck = &got.Checks[i]
		}
	}
	if shotCheck == nil || shotCheck.Status != "error" {
		t.Fatalf("路径不存在应判 screenshot_path=error，实际 %+v", shotCheck)
	}
	if coordCheck == nil || !strings.Contains(coordCheck.Detail, mapstate.ShotIssueDirUnreadable) {
		t.Fatalf("coords 检查应指出 dir_unreadable，实际 %+v", coordCheck)
	}
	if coordCheck.Hint == "" {
		t.Fatal("coords 异常应给出修复建议 hint")
	}

	// 无效截图：带坐标前缀但四元数零范数 → coords 指出 invalid_coords。
	badDir := t.TempDir()
	writeShotWithMod(t, badDir, "2026-12-14[12-05]_100, 5, 300_0, 0, 0, 0_bad.png", time.Now())
	mux2 := newDiagMux(badDir, dir, nil, false)
	w2 := diagnoseGet(t, mux2, "127.0.0.1:53000")
	var got2 diagnoseResponse
	if err := json.Unmarshal(w2.Body.Bytes(), &got2); err != nil {
		t.Fatalf("/diagnose 回包不是合法 JSON：%v", err)
	}
	var found string
	for _, c := range got2.Checks {
		if c.ID == "coords" {
			found = c.Detail
		}
	}
	if !strings.Contains(found, mapstate.ShotIssueInvalidCoords) {
		t.Fatalf("无效截图应指出 invalid_coords，实际 %q", found)
	}
}

// TestDiagnoseReportRedactsUserAndPathsAndTokens：报告里不能出现本机用户名、
// 完整路径（带盘符）与完整令牌。
func TestDiagnoseReportRedactsUserAndPathsAndTokens(t *testing.T) {
	dir := useTempExeFolder(t)
	shots := t.TempDir()
	logs := t.TempDir()

	// 造一份 48 位十六进制令牌与一个含用户名的本机目录。
	token := strings.Repeat("deadbeef", 6)
	if err := os.WriteFile(filepath.Join(dir, "phone-token.txt"), []byte(token+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	user := strings.TrimSpace(os.Getenv("USERNAME"))
	home, _ := os.UserHomeDir()
	if user == "" {
		user = "NoSuchUser"
	}

	mux := newDiagMux(shots, logs, nil, false)
	// 先在回包可见的文本里制造用户名/路径：Detail 里只应出现占位符。
	w := diagnoseGet(t, mux, "127.0.0.1:53000")
	var got diagnoseResponse
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("/diagnose 回包不是合法 JSON：%v", err)
	}
	report := got.ReportText
	if strings.Contains(report, token) {
		t.Fatalf("报告里出现完整令牌：%s", report)
	}
	if user != "" && len(user) >= 3 && strings.Contains(report, user) {
		t.Fatalf("报告里出现用户名 %q：%s", user, report)
	}
	if home != "" && strings.Contains(report, home) {
		t.Fatalf("报告里出现用户主目录 %q：%s", home, report)
	}
	// 盘符绝对路径：报告里任何形如 X:\... 的片段都不允许（占位符 <目录> 不含盘符）。
	for _, line := range strings.Split(report, "\n") {
		for i := 0; i+2 < len(line); i++ {
			if ((line[i] >= 'a' && line[i] <= 'z') || (line[i] >= 'A' && line[i] <= 'Z')) &&
				line[i+1] == ':' && (line[i+2] == '\\' || line[i+2] == '/') {
				t.Fatalf("报告里出现完整盘符路径：%s", line)
			}
		}
	}
	// 占位符与打码后的令牌前缀仍在。
	if !strings.Contains(report, "<程序目录>") || !strings.Contains(report, "<截图目录>") {
		t.Fatalf("报告应使用脱敏占位符（<程序目录>/<截图目录>）：%s", report)
	}
	if !strings.Contains(report, token[:4]+"***") {
		t.Fatalf("报告应显示打码后的令牌前缀：%s", report)
	}
	// 6 项检查里的 phone 项也不能漏出完整令牌。
	for _, c := range got.Checks {
		if strings.Contains(c.Detail, token) || strings.Contains(c.Summary, token) {
			t.Fatalf("phone 检查漏出完整令牌：%+v", c)
		}
	}
	_ = fsutil.RedactTokens // 依赖显式引用：打码走 fsutil.RedactTokens
}

// TestPositionShotIssueFieldAndAutoClear：/position 异常时给出 ShotIssue/ShotCode/ShotHint，
// 恢复正常截图定位后这些字段自动清空（omitempty）。
func TestPositionShotIssueFieldAndAutoClear(t *testing.T) {
	withMapChoice(t, "factory4_day")

	// 1) 目录不可读 → ShotCode=dir_unreadable，ShotIssue/ShotHint 非空。
	missing := filepath.Join(t.TempDir(), "不存在")
	muxMissing := newPositionMux(missing)
	got := getPositionDiag(t, muxMissing)
	if got.ShotCode != mapstate.ShotIssueDirUnreadable {
		t.Fatalf("目录不可读应返回 ShotCode=dir_unreadable，实际 %q（%+v）", got.ShotCode, got)
	}
	if got.ShotIssue == "" || got.ShotHint == "" {
		t.Fatalf("ShotIssue/ShotHint 不能为空：%+v", got)
	}
	// 兼容性：Error 字段仍保留。
	if got.Error == "" {
		t.Fatalf("Error 字段应保持兼容（目录不可读时非空），实际 %q", got.Error)
	}

	// 2) 本局还没截图：目录可读 + 一张早于 since 的有效截图 → too_early。
	// （通过手动选图、LogConfigErr 非 nil 使 active.Since 为零值 → since 不限时段，
	// 因此这里用「无坐标文件名」构造 no_coords 更可控。）
	noCoord := t.TempDir()
	if err := os.WriteFile(filepath.Join(noCoord, "0成就.png"), []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
	got = getPositionDiag(t, newPositionMux(noCoord))
	if got.ShotCode != mapstate.ShotIssueNoCoords {
		t.Fatalf("无坐标 PNG 应返回 ShotCode=no_coords，实际 %q（%+v）", got.ShotCode, got)
	}
	// 无效坐标（四元数零范数）→ invalid_coords。
	badDir := t.TempDir()
	writeShotWithMod(t, badDir, "2026-12-14[12-05]_100, 5, 300_0, 0, 0, 0_bad.png", time.Now())
	got = getPositionDiag(t, newPositionMux(badDir))
	if got.ShotCode != mapstate.ShotIssueInvalidCoords {
		t.Fatalf("零范数四元数应返回 ShotCode=invalid_coords，实际 %q（%+v）", got.ShotCode, got)
	}
	// 地图不匹配（坐标投影越界）→ map_mismatch。
	farDir := t.TempDir()
	writeShotWithMod(t, farDir, "2026-12-14[12-07]_5000, 5, 5000_0, 0, 0, 1_far.png", time.Now())
	got = getPositionDiag(t, newPositionMux(farDir))
	if got.ShotCode != mapstate.ShotIssueMapMismatch {
		t.Fatalf("投影越界应返回 ShotCode=map_mismatch，实际 %q（%+v）", got.ShotCode, got)
	}

	// 3) 恢复正常：同一套 mux，目录里补一张合法坐标截图（更新 mtime）→ 字段自动清空。
	okDir := t.TempDir()
	writeShotWithMod(t, okDir, "2026-12-14[12-08]_0, 5, 0_0, 0, 0, 1_ok.png", time.Now())
	muxOK := newPositionMux(okDir)
	got = getPositionDiag(t, muxOK)
	if got.Position == nil {
		t.Fatalf("合法截图应能定位，实际 %+v", got)
	}
	if got.ShotCode != "" || got.ShotIssue != "" || got.ShotHint != "" {
		t.Fatalf("恢复正常后 ShotIssue/ShotCode/ShotHint 应清空，实际 %+v", got)
	}
	// 用与 noCoord 同一目录恢复（新图落盘后）也应清空。
	writeShotWithMod(t, noCoord, "2026-12-14[12-09]_0, 5, 0_0, 0, 0, 1_ok.png", time.Now())
	mapstate.ClearLatestShotCache()
	got = getPositionDiag(t, newPositionMux(noCoord))
	if got.ShotCode != "" || got.ShotIssue != "" || got.ShotHint != "" {
		t.Fatalf("同目录恢复正常后异常字段应自动清空，实际 %+v", got)
	}
}

// TestDataSourcesRouteAndDiagnose：清单 23 —— /data-sources 与 /diagnose 的 data_sources
// 检查项能识别缺失 / 损坏 / 旧版磁盘文件并给出实际采用的数据版本与来源；手机端 403。
func TestDataSourcesRouteAndDiagnose(t *testing.T) {
	dir := useTempExeFolder(t)
	shots := t.TempDir()

	// 缺失：目录里只有损坏的 loot.json 与旧版 tasks.json，其余核心文件全部缺失。
	if err := os.WriteFile(filepath.Join(dir, "loot.json"), []byte(`{"broken":`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tasks.json"), []byte(`{"updated":"2020-01-01","tasks":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	mux := newDiagMux(shots, dir, nil, false)
	req := httptest.NewRequest(http.MethodGet, "/data-sources", nil)
	req.RemoteAddr = "127.0.0.1:53000"
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /data-sources 桌面端应 200，实际 %d：%s", w.Code, w.Body.String())
	}
	var payload struct {
		Assets []struct {
			Name     string `json:"name"`
			Source   string `json:"source"`
			Reason   string `json:"reason"`
			Version  string `json:"version"`
			Checksum string `json:"checksum"`
			Size     int64  `json:"size"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("/data-sources 回包不是合法 JSON：%v", err)
	}
	if len(payload.Assets) == 0 {
		t.Fatal("/data-sources 应返回核心数据文件列表")
	}
	if strings.Contains(w.Body.String(), dir) {
		t.Fatalf("/data-sources 不应泄露本机目录绝对路径：%s", w.Body.String())
	}
	byName := map[string]int{}
	for i, a := range payload.Assets {
		byName[a.Name] = i
		if a.Checksum == "" || a.Version == "" {
			t.Errorf("%s 缺少版本或校验值：%+v", a.Name, a)
		}
	}
	lootIdx, ok := byName["loot.json"]
	if !ok {
		t.Fatal("/data-sources 缺少 loot.json")
	}
	loot := payload.Assets[lootIdx]
	if loot.Source != "embed" || loot.Reason != "corrupt" {
		t.Fatalf("损坏的 loot.json 应记为 embed+corrupt，实际 %+v", loot)
	}
	taskIdx, ok := byName["tasks.json"]
	if !ok {
		t.Fatal("/data-sources 缺少 tasks.json")
	}
	tasks := payload.Assets[taskIdx]
	if tasks.Source != "disk" || tasks.Reason != "stale" || tasks.Version != "2020-01-01" {
		t.Fatalf("旧版 tasks.json 应记为 disk+stale+2020-01-01，实际 %+v", tasks)
	}

	// /diagnose 的 data_sources 项必须为 warn 并列出具体文件与处理建议。
	diag := diagnoseGet(t, mux, "127.0.0.1:53000")
	if diag.Code != http.StatusOK {
		t.Fatalf("GET /diagnose 应 200，实际 %d", diag.Code)
	}
	var got diagnoseResponse
	if err := json.Unmarshal(diag.Body.Bytes(), &got); err != nil {
		t.Fatalf("/diagnose 回包不是合法 JSON：%v", err)
	}
	var dataCheck *struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Status  string `json:"status"`
		Summary string `json:"summary"`
		Detail  string `json:"detail"`
		Hint    string `json:"hint"`
	}
	for i := range got.Checks {
		if got.Checks[i].ID == "data_sources" {
			dataCheck = &got.Checks[i]
		}
	}
	if dataCheck == nil {
		t.Fatal("/diagnose 缺少 data_sources 检查项")
	}
	if dataCheck.Status != "warn" {
		t.Fatalf("存在缺失/损坏/旧版时 data_sources 应为 warn，实际 %+v", dataCheck)
	}
	for _, want := range []string{"loot.json", "corrupt", "tasks.json", "stale", "2020-01-01"} {
		if !strings.Contains(dataCheck.Detail, want) {
			t.Errorf("data_sources 明细缺 %q：%s", want, dataCheck.Detail)
		}
	}
	if dataCheck.Hint == "" {
		t.Error("data_sources 异常时应有处理建议 hint")
	}

	// 手机端访问 /data-sources 必须 403。
	mobileMux := newDiagMux(shots, dir, nil, true)
	mreq := httptest.NewRequest(http.MethodGet, "/data-sources", nil)
	mreq.RemoteAddr = "127.0.0.1:53000"
	mw := httptest.NewRecorder()
	mobileMux.ServeHTTP(mw, mreq)
	if mw.Code != http.StatusForbidden {
		t.Fatalf("手机端 GET /data-sources 应 403，实际 %d", mw.Code)
	}
}

type positionDiagResponse struct {
	Position                   *mapstate.Position
	Error, ShotIssue, ShotCode string
	ShotHint                   string
	ID                         string
}

func getPositionDiag(t *testing.T, mux *http.ServeMux) positionDiagResponse {
	t.Helper()
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest("GET", "/position", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("/position HTTP %d", rr.Code)
	}
	var got positionDiagResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatalf("/position 回包不是合法 JSON：%v", err)
	}
	// omitempty 的行为：字段为空时 JSON 里不应出现键。
	var raw map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &raw); err != nil {
		t.Fatalf("/position 回包不是合法 JSON：%v", err)
	}
	if got.ShotCode == "" {
		for _, key := range []string{"ShotIssue", "ShotCode", "ShotHint"} {
			if _, ok := raw[key]; ok {
				t.Fatalf("异常字段为空时 %q 不应出现在 JSON 里：%s", key, rr.Body.String())
			}
		}
	}
	return got
}

func writeShotWithMod(t *testing.T, dir, name string, mod time.Time) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("png"), 0o644); err != nil {
		t.Fatalf("写测试截图 %s 失败：%v", name, err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatalf("改 mtime %s 失败：%v", name, err)
	}
	return path
}
