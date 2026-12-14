package server

// diagnose.go —— 一键运行诊断与脱敏报告导出（清单 56）。
//
// GET /diagnose 只给本机桌面用（security.DesktopOnlyHandler 保护）：依次输出
// 截图路径、日志来源、选图依据、坐标解析、楼层判定、手机连接 6 项结构化检查，
// 同时生成一份纯文本 reportText 供「复制脱敏报告」按钮使用。
//
// 脱敏规则（reportText 必须严格遵守）：
//   - 隐藏当前 Windows 用户名与用户目录前缀（USERNAME / UserHomeDir 替换为 *** / ~）；
//   - 隐藏完整本机目录绝对路径：只保留脱敏后的末尾目录名，形如
//     `<截图目录>\Screenshots`、`<日志目录>`、`<程序目录>`；
//   - 所有 32+ 位十六进制令牌经 fsutil.RedactTokens 打码为「前 4 位***」。

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"tarkovmap/internal/fsutil"
	"tarkovmap/internal/mapstate"
	"tarkovmap/internal/phone"
	"tarkovmap/internal/security"
)

// DiagnoseCheck 是诊断报告里的一项检查。
type DiagnoseCheck struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Status  string `json:"status"` // ok | warn | error
	Summary string `json:"summary"`
	Detail  string `json:"detail"`
	Hint    string `json:"hint"`
}

// DiagnoseReport 是 GET /diagnose 的回包。
type DiagnoseReport struct {
	OK         bool            `json:"ok"`
	At         string          `json:"at"`
	Checks     []DiagnoseCheck `json:"checks"`
	ReportText string          `json:"reportText"`
}

// redactPathTail 把本机绝对路径脱敏成「占位前缀 + 末尾目录名」。
// 完整盘符 + 用户名路径永远不出现在报告里。
func redactPathTail(prefix, path string) string {
	clean := strings.TrimSpace(path)
	if clean == "" {
		return prefix
	}
	clean = strings.TrimRight(clean, `\/`)
	base := filepath.Base(clean)
	if base == "." || base == string(filepath.Separator) || base == clean {
		return prefix
	}
	// 去掉盘符/根，只留末尾一段（例如 D:\TarkovScreenshots → TarkovScreenshots）。
	base = filepath.Base(strings.ReplaceAll(clean, "/", string(filepath.Separator)))
	if base == "" || base == "." {
		return prefix
	}
	return prefix + string(filepath.Separator) + base
}

// redactDiagnoseText 执行报告级脱敏：用户名、用户主目录、盘符路径与长十六进制令牌。
func redactDiagnoseText(text string) string {
	out := text
	// 1) 令牌打码（前 4 位***）。
	out = fsutil.RedactTokens(out)
	// 2) 当前用户名（USERNAME 可能很短，只替换完整词边界；用简单全替换更严格）。
	if user := strings.TrimSpace(os.Getenv("USERNAME")); user != "" {
		out = strings.ReplaceAll(out, user, "***")
	}
	// 3) 用户主目录前缀 → ~。
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		out = strings.ReplaceAll(out, home, "~")
	}
	if profile := strings.TrimSpace(os.Getenv("USERPROFILE")); profile != "" {
		out = strings.ReplaceAll(out, profile, "~")
	}
	// 4) 兜底：任何形如 X:\... 的完整路径只保留盘符后的末尾目录名。
	out = redactWindowsPaths(out)
	return out
}

// redactWindowsPaths 把文本里所有 `X:\a\b\c` 形态的路径替换成 `<目录>\c`。
// 只处理带盘符的绝对路径；占位符（<截图目录>...）不含盘符，不会被动到。
func redactWindowsPaths(text string) string {
	var b strings.Builder
	for i := 0; i < len(text); {
		if i+2 < len(text) && isASCIILetter(text[i]) && text[i+1] == ':' &&
			(text[i+2] == '\\' || text[i+2] == '/') && (i == 0 || !isASCIILetter(text[i-1])) {
			start := i
			j := i + 2
			for j < len(text) {
				c := text[j]
				if c == '\r' || c == '\n' || c == ' ' || c == '\t' || c == '"' || c == '\'' ||
					c == ')' || c == ']' || c == '<' || c == '>' || c == ',' || c == ';' {
					break
				}
				j++
			}
			raw := text[start:j]
			// 去掉尾部的中文标点（按 rune 处理，不能按字节比较）。
			trimmed := strings.TrimRight(raw, `\/，。；：、）】」`)
			base := trimmed
			if idx := strings.LastIndexAny(trimmed, `\/`); idx >= 0 && idx+1 < len(trimmed) {
				base = trimmed[idx+1:]
			}
			if base != "" {
				b.WriteString("<目录>")
				b.WriteString(string(filepath.Separator))
				b.WriteString(base)
			} else {
				b.WriteString("<目录>")
			}
			// 被裁掉的中文标点原样补回输出。
			i = start + len(trimmed)
			continue
		}
		b.WriteByte(text[i])
		i++
	}
	return b.String()
}

func isASCIILetter(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// buildDiagnose 组装 6 项检查与纯文本报告。
func buildDiagnose(env *AppEnv) DiagnoseReport {
	now := time.Now()
	report := DiagnoseReport{OK: true, At: now.Format(time.RFC3339), Checks: make([]DiagnoseCheck, 0, 6)}

	folder := env.folderOf()
	logs := env.logsOf()
	logErr := env.logConfigErrOf()
	maps := mapstate.Maps()

	activeMap, activeRaid := mapstate.DefaultManager.Active()
	active, detectErr := mapstate.DetectRaid(logs)
	if detectErr == nil && active.ID != "" {
		activeMap, activeRaid = active.ID, active.Raid
	}
	manualMap, _ := mapstate.DefaultManager.ManualMapState()
	manualFloorKey := mapstate.DefaultManager.ResolveManualFloor(activeMap)
	lastID, _ := mapstate.DefaultManager.RememberedMap()

	// 选图依据：日志识别 / 手动选图 / 上一局记忆 / 未识别。
	mapSource := "未识别"
	switch {
	case manualMap != "":
		mapSource = "手动选图"
	case active.ID != "" && detectErr == nil:
		mapSource = "日志识别"
	case lastID != "":
		mapSource = "上一局记忆"
	}
	effectiveMapID := activeMap
	if effectiveMapID == "" {
		effectiveMapID = lastID
		if effectiveMapID != "" {
			mapSource = "上一局记忆"
		}
	}
	phase := active.Phase
	if phase == "" {
		phase = "未知"
	}
	curMap := maps[effectiveMapID]

	// 1) 截图路径。
	checks := make([]DiagnoseCheck, 0, 6)
	shotFiles, shotListErr := mapstate.DefaultShotIndex.ListShotFiles(folder)
	shotCheck := DiagnoseCheck{ID: "screenshot_path", Name: "截图路径", Status: "ok"}
	shotDiagnostic := mapstate.InspectShotStatus(folder, curMap, active.Since)
	switch {
	case strings.TrimSpace(folder) == "":
		shotCheck.Status = "error"
		shotCheck.Summary = "未配置截图目录"
		shotCheck.Detail = "截图路径为空"
		shotCheck.Hint = "在程序目录的 screenshots-folder.txt 里写入截图目录路径后重启。"
	case shotListErr != nil:
		shotCheck.Status = "error"
		shotCheck.Summary = "截图目录不可读" + shortErr(shotListErr)
		shotCheck.Detail = "目录：" + redactPathTail("<截图目录>", folder)
		shotCheck.Hint = "检查 screenshots-folder.txt 指向的目录是否存在、是否有读取权限。"
	default:
		shotCheck.Summary = fmt.Sprintf("目录可读，共 %d 张 PNG", len(shotFiles))
		shotCheck.Detail = "目录：" + redactPathTail("<截图目录>", folder)
		if len(shotFiles) == 0 {
			shotCheck.Status = "warn"
			shotCheck.Hint = "进战局后按一下游戏截图键（默认 PrintScreen）生成一张。"
		} else if shotDiagnostic.OK() {
			shotCheck.Hint = ""
		} else {
			shotCheck.Status = "warn"
			shotCheck.Hint = shotDiagnostic.Hint
		}
	}
	if shotCheck.Status == "error" {
		report.OK = false
	}
	checks = append(checks, shotCheck)

	// 2) 日志来源。
	logCheck := DiagnoseCheck{ID: "log_source", Name: "日志来源", Status: "ok"}
	switch {
	case logErr != nil:
		logCheck.Status = "error"
		logCheck.Summary = "游戏日志目录不可用"
		logCheck.Detail = "错误：" + errShort(logErr)
		logCheck.Hint = "确认游戏已安装并至少启动过一次，或在程序目录 logs-folder.txt 写入 Logs 目录。"
		report.OK = false
	case strings.TrimSpace(logs) == "":
		logCheck.Status = "error"
		logCheck.Summary = "未配置游戏日志目录"
		logCheck.Detail = "日志路径为空"
		logCheck.Hint = "在程序目录 logs-folder.txt 写入 EFT 的 Logs 目录后重启。"
		report.OK = false
	default:
		logPath, err := mapstate.NewestApplicationLog(logs)
		if err != nil {
			logCheck.Status = "warn"
			logCheck.Summary = "日志目录已配置，但没有找到 application.log"
			logCheck.Detail = "目录：" + redactPathTail("<日志目录>", logs) + "（" + shortErr(err) + "）"
			logCheck.Hint = "进一次游戏生成日志，或核对 logs-folder.txt 是否指向 EFT 的 Logs 目录。"
		} else {
			info, statErr := os.Stat(logPath)
			if statErr != nil {
				logCheck.Status = "warn"
				logCheck.Summary = "最近日志不可读" + shortErr(statErr)
				logCheck.Detail = "文件：" + redactPathTail("<日志目录>", filepath.Dir(logPath)) + string(filepath.Separator) + filepath.Base(logPath)
				logCheck.Hint = "检查日志文件权限（是否被其他程序独占），或重启游戏重新生成日志。"
			} else {
				logCheck.Summary = fmt.Sprintf("最近日志可读（%s）", info.ModTime().Format("2006-01-02 15:04:05"))
				logCheck.Detail = "目录：" + redactPathTail("<日志目录>", logs)
			}
		}
	}
	checks = append(checks, logCheck)

	// 3) 选图依据。
	mapCheck := DiagnoseCheck{ID: "map_source", Name: "选图依据"}
	if effectiveMapID == "" {
		mapCheck.Status = "warn"
		mapCheck.Summary = "未识别到地图"
		mapCheck.Detail = "地图 ID：（空） · 战局：（空） · 阶段：" + phase + " · 来源：未识别"
		mapCheck.Hint = "进战局或点「我在哪？」或在左侧手动选图。"
	} else {
		mapCheck.Status = "ok"
		title := curMap.Title
		if title == "" {
			title = effectiveMapID
		}
		mapCheck.Summary = "当前地图：" + title + "（" + mapSource + "）"
		mapCheck.Detail = "地图 ID：" + effectiveMapID + " · 战局 ID：" + raidShort(activeRaid) +
			" · 阶段：" + phase + " · 来源：" + mapSource
		if manualMap == "" && active.ID == "" {
			mapCheck.Status = "warn"
			mapCheck.Hint = "上一局的记忆地图：进入战局后会自动切换到本局地图。"
		}
	}
	checks = append(checks, mapCheck)

	// 4) 坐标解析。
	coordCheck := DiagnoseCheck{ID: "coords", Name: "坐标解析"}
	if shotDiagnostic.OK() {
		coordCheck.Status = "ok"
		coordCheck.Summary = "截图坐标解析正常"
		coordCheck.Detail = "最新有效坐标截图可解析且落在当前地图范围内"
	} else {
		coordCheck.Status = "warn"
		if shotDiagnostic.Code == mapstate.ShotIssueDirUnreadable || shotDiagnostic.Code == mapstate.ShotIssueMapMismatch {
			coordCheck.Status = "error"
		}
		coordCheck.Summary = shotDiagnostic.Message
		coordCheck.Detail = "分类：" + shotDiagnostic.Code
		coordCheck.Hint = shotDiagnostic.Hint
	}
	checks = append(checks, coordCheck)

	// 5) 楼层判定。
	floorCheck := DiagnoseCheck{ID: "floor", Name: "楼层判定"}
	floorDesc := "无楼层（单层图）"
	mode := "高度带"
	floorKey := ""
	if len(curMap.Floors) > 0 {
		if len(curMap.FloorSamples) > 0 {
			mode = "三维样本"
		}
		var proj mapstate.Projection
		if manualFloorKey != "" {
			mode = "手动锁层"
			floorKey = manualFloorKey
			if f, ok := curMap.FloorByKey(manualFloorKey); ok {
				proj = f
			}
		} else {
			floorKey = mapstate.FloorKey(curMap.Projection)
			proj = curMap.Projection
		}
		floorDesc = proj.Name
		if floorDesc == "" {
			floorDesc = floorKey
		}
	}
	if strings.TrimSpace(floorKey) == "" && effectiveMapID != "" {
		floorKey = "(无)"
	}
	floorCheck.Summary = fmt.Sprintf("楼层：%s · 模式：%s", fallbackText(floorDesc, "未知"), mode)
	floorCheck.Detail = fmt.Sprintf("FloorKey：%s · 楼层名：%s · 判定模式：%s · 样本数：%d",
		fallbackText(floorKey, "(无)"), fallbackText(floorDesc, "(无)"), mode, len(curMap.FloorSamples))
	floorCheck.Status = "ok"
	if effectiveMapID == "" {
		floorCheck.Status = "warn"
		floorCheck.Hint = "还没有识别到地图，无法判定楼层。"
	} else if manualFloorKey != "" {
		floorCheck.Hint = "手动锁层生效中：自动判层不会覆盖。"
	}
	checks = append(checks, floorCheck)

	// 6) 手机连接。
	phoneCheck := DiagnoseCheck{ID: "phone", Name: "手机连接"}
	appDirPath := appDir()
	port, token := phoneLANStatus(appDirPath)
	if port == "" {
		phoneCheck.Status = "warn"
		phoneCheck.Summary = "手机连接未启用或未就绪"
		phoneCheck.Detail = "端口：（未知） · 令牌：（未生成或不可读）"
		phoneCheck.Hint = "启动程序时会自动生成 phone-token.txt 与监听端口；确认程序不是以 --desktop 运行。"
	} else {
		if token == "" {
			phoneCheck.Status = "warn"
			phoneCheck.Summary = "已配置端口，但令牌未就绪"
			phoneCheck.Detail = "端口：" + port + " · 令牌：（未生成或不可读）"
			phoneCheck.Hint = "确认程序目录可写，让程序生成 phone-token.txt。"
		} else {
			phoneCheck.Status = "ok"
			phoneCheck.Summary = "手机连接就绪（端口 " + port + "）"
			phoneCheck.Detail = "局域网端口：" + port + " · 令牌：" + token[:4] + "***"
			phoneCheck.Hint = ""
		}
	}
	checks = append(checks, phoneCheck)

	// 7) 数据来源（清单 23）：各核心数据文件实际采用的是磁盘版还是内置版，
	// 以及缺失/损坏/旧版回退的原因、版本号与校验值。
	dataCheck := DiagnoseCheck{ID: "data_sources", Name: "数据来源"}
	assets := currentAssetStore().InspectCoreAssets(appDirPath)
	var problems []string
	for _, a := range assets {
		line := fmt.Sprintf("%s：来源=%s 原因=%s 版本=%s 校验值=%s 大小=%d",
			a.Name, fallbackText(a.Source, "unknown"), fallbackText(a.Reason, "-"),
			fallbackText(a.Version, "unknown"), fallbackText(a.Checksum, "-"), a.Size)
		if a.Reason == "corrupt" || a.Reason == "stale" || a.Reason == "missing" {
			problems = append(problems, line)
		}
	}
	if len(problems) == 0 {
		dataCheck.Status = "ok"
		dataCheck.Summary = fmt.Sprintf("核心数据 %d 项均来自磁盘且版本正常", len(assets))
		dataCheck.Detail = "全部来源=disk，原因无"
		dataCheck.Hint = ""
	} else {
		dataCheck.Status = "warn"
		dataCheck.Summary = fmt.Sprintf("%d 项数据未从磁盘加载或版本异常，已回退/标注", len(problems))
		dataCheck.Detail = strings.Join(problems, "；")
		dataCheck.Hint = "缺失：检查程序目录文件是否被删；损坏：删除非法 JSON 后重启或点「更新数据」；旧版：重新下载数据更新覆盖旧版。以上均会实际采用对应版本（见上方来源/版本/校验值）。"
	}
	checks = append(checks, dataCheck)

	for _, c := range checks {
		if c.Status == "error" {
			report.OK = false
		}
	}
	report.Checks = checks
	report.ReportText = diagnoseReportText(now, env, checks, effectiveMapID, activeRaid, floorKey, floorDesc, mode, len(curMap.FloorSamples))
	return report
}

// phoneLANStatus 读取手机局域网端口与令牌（只读，不生成新令牌）。
func phoneLANStatus(dir string) (port, token string) {
	port = phone.DefaultPort
	if dir != "" {
		if data, err := os.ReadFile(filepath.Join(dir, phone.PortFile)); err == nil {
			if v := strings.TrimSpace(strings.TrimPrefix(string(data), "\uFEFF")); v != "" {
				port = v
			}
		}
	}
	if dir != "" {
		if data, err := os.ReadFile(filepath.Join(dir, phone.TokenFile)); err == nil {
			v := strings.TrimSpace(strings.TrimPrefix(string(data), "\uFEFF"))
			if len(v) >= 32 && phone.IsHex(v) {
				token = v
			}
		}
	}
	if token == "" {
		// 没有落盘文件时，看看程序是否已经通过面板地址持有令牌（启动早期）。
		if panel := phone.PanelURL(); panel != "" {
			// 形如 http://host:port/<token>/phone/
			rest := strings.TrimPrefix(panel, "http://")
			if idx := strings.Index(rest, "/"); idx >= 0 {
				rest = rest[idx+1:]
				if cut := strings.Index(rest, "/"); cut > 0 {
					tok := rest[:cut]
					if len(tok) >= 32 && phone.IsHex(tok) {
						token = tok
					}
				}
			}
		}
	}
	if port == "" {
		port = phone.DefaultPort
	}
	return port, token
}

func diagnoseReportText(now time.Time, env *AppEnv, checks []DiagnoseCheck,
	mapID, raidID, floorKey, floorDesc, mode string, samples int) string {
	var b strings.Builder
	b.WriteString("塔科夫本地地图 · 运行诊断报告\n")
	b.WriteString("时间：" + now.Format("2006-01-02 15:04:05") + "\n")
	b.WriteString("系统：" + runtime.GOOS + "/" + runtime.GOARCH + "\n")
	b.WriteString("\n")
	for _, c := range checks {
		b.WriteString(fmt.Sprintf("[%s] %s：%s\n", strings.ToUpper(c.Status), c.Name, c.Summary))
		if c.Detail != "" {
			b.WriteString("  说明：" + c.Detail + "\n")
		}
		if c.Hint != "" {
			b.WriteString("  建议：" + c.Hint + "\n")
		}
	}
	b.WriteString("\n--- 原始摘要（已脱敏）---\n")
	b.WriteString("程序目录：" + redactPathTail("<程序目录>", appDir()) + "\n")
	b.WriteString("截图目录：" + redactPathTail("<截图目录>", env.folderOf()) + "\n")
	b.WriteString("日志目录：" + redactPathTail("<日志目录>", env.logsOf()) + "\n")
	b.WriteString("地图 ID：" + fallbackText(mapID, "(空)") + " · 战局 ID：" + raidShort(raidID) + "\n")
	b.WriteString(fmt.Sprintf("楼层：%s（%s） · 模式：%s · 样本数：%d\n",
		fallbackText(floorDesc, "(无)"), fallbackText(floorKey, "(无)"), mode, samples))
	return redactDiagnoseText(b.String())
}

func raidShort(raid string) string {
	raid = strings.TrimSpace(raid)
	if raid == "" {
		return "(空)"
	}
	if len(raid) > 8 {
		return raid[:8] + "…"
	}
	return raid
}

func fallbackText(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}

func shortErr(err error) string {
	if err == nil {
		return ""
	}
	return "（" + errShort(err) + "）"
}

func errShort(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if len(msg) > 120 {
		msg = msg[:120] + "…"
	}
	return msg
}

// RegisterDiagnoseRoute 把 GET /diagnose 挂到 mux 上（仅本机桌面可访问）。
func RegisterDiagnoseRoute(mux *http.ServeMux, env *AppEnv) {
	mux.HandleFunc("GET /diagnose", security.DesktopOnlyHandler(env.isMobile(), func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(buildDiagnose(env))
	}))
}
