package main

// phone_bridge.go：根目录到 internal/phone 的薄桥接层（T10，模块化重构阶段 3 收官）。
//
// 迁进 internal/phone 的是手机域的最后一整块：行动面板聚合（board）、物品留弃判定
// （judge）、战利品清单持久化（loot）、截图抓图编排（snap）、可捡清单（picks）、
// ADB 推送（adb）与局域网令牌网关（mobile）。
//
// 根目录只留三层东西：
//  1. init() 里的四个注入 + 一个钩子注册：
//     - phone.SetAssetStore(defaultAssetStore) / phone.SetAppDirProvider(func() string { return exeFolder })：
//       数据加载器与运行态目录。传函数而不是字符串快照 —— 根目录单测靠直接改 exeFolder
//       把 phone-loot.json / items.json 指到临时目录，传快照会在那一刹那失准
//       （与 quest.SetAppDirProvider / automation.SetAppDirProvider 同一个理由）。
//     - phone.SetAlertFunc(messageBox)：令牌落盘失败要弹一下（只留 app.log 没人看得见）。
//     - phone.SetHeaderTimeout(headerTimeout)：手机网关的 ReadHeaderTimeout。
//     - registerDataUpdatedHook(phone.ResetGuideImages)：迁移前这条注册长在
//       phone_board.go 的 init() 里；子包不许依赖根目录，所以改成由这里接上。
//  2. 类型别名与常量：phoneBring / phoneNeed / phonePick / phonePoint / phoneGoal /
//     phoneTask / phoneBoard / phoneLootRow / phoneLootSaved / phoneLootFile /
//     phoneScanItem / phoneSnapReply / phoneJudgeCtx，phoneHand / phoneKeep / phoneDrop /
//     phoneNone / phonePortFile / phoneTokenFile —— 根目录尚未迁出的调用点
//     （routes_phone.go / main.go）与 15 份既有单测里的 struct 字面量、字段访问一行都不用改。
//  3. 同签名的薄转发函数。所有既有调用点（main.go / routes_phone.go / 测试）保持原样，
//     单个 commit 的 diff 才审得动。
//
// 依赖方向只有一个：root → internal/phone。子包对根目录零依赖（也不碰 peek / security）。

import (
	"context"
	"net"
	"net/http"

	"tarkovmap/internal/ocr"
	"tarkovmap/internal/phone"
	"tarkovmap/internal/quest"
	"tarkovmap/internal/updater"
)

func init() {
	phone.SetAssetStore(defaultAssetStore)
	phone.SetAppDirProvider(func() string { return exeFolder })
	phone.SetAlertFunc(messageBox)
	phone.SetHeaderTimeout(headerTimeout)
	// 攻略图清单作废挂到 /update-data 的数据更新钩子上。
	// 走钩子而不是让 updater 直接调 phone.ResetGuideImages：updater 不该依赖 phone 域。
	registerDataUpdatedHook(phone.ResetGuideImages)
}

// 类型别名：以下这些在根目录继续沿用旧名字。
type (
	phoneBring     = phone.Bring
	phoneNeed      = phone.Need
	phonePick      = phone.Pick
	phonePoint     = phone.Point
	phoneGoal      = phone.Goal
	phoneTask      = phone.Task
	phoneBoard     = phone.Board
	phoneLootRow   = phone.LootRow
	phoneLootSaved = phone.LootSaved
	phoneLootFile  = phone.LootFile
	phoneScanItem  = phone.ScanItem
	phoneSnapReply = phone.SnapReply
	phoneJudgeCtx  = phone.JudgeCtx

	// phoneLootBadRequest 是「这次请求本身不合法」的标记：handler 靠它把参数错翻成 400，
	// 而不是 500「保存失败」。
	phoneLootBadRequest = phone.BadRequest
)

// 判定结论 / 文件名的常量：名字保持迁移前的小写写法。
const (
	phoneHand = phone.VerdictHand
	phoneKeep = phone.VerdictKeep
	phoneDrop = phone.VerdictDrop
	phoneNone = phone.VerdictNone

	phonePortFile  = phone.PortFile
	phoneTokenFile = phone.TokenFile
)

// ===== 面板数据（board）=====

// buildPhoneBoard 组装一屏数据。mapID 为空就用日志/最近一局识别到的图。
//
// 迁移前它只用到 env.logs 这一个字段，子包因此收成 BuildBoard(logsDir, mapID)：
// 本包（根目录）继续按 env 调用，签名对调用点零破坏。
func buildPhoneBoard(env *appEnv, mapID string) phoneBoard {
	logs := ""
	if env != nil {
		logs = env.logs
	}
	return phone.BuildBoard(logs, mapID)
}

// parsePhoneTasks 读 tasks.json 并解析成任务表（子包内按 sourceStamp 判重缓存）。
func parsePhoneTasks() *updater.TasksFile { return phone.ParseTasks() }

// resetPhoneGuideImages 丢掉攻略图清单缓存（/update-data 收尾会经钩子调到）。
func resetPhoneGuideImages() { phone.ResetGuideImages() }

// ===== 判定（judge）=====

func buildPhoneJudgeCtx(tf *updater.TasksFile, state quest.TaskState) *phoneJudgeCtx {
	return phone.BuildJudgeCtx(tf, state)
}

func phoneJudge(tf *updater.TasksFile, state quest.TaskState, id, name string) phoneLootRow {
	return phone.Judge(tf, state, id, name)
}

func phoneJudgeWithCtx(ctx *phoneJudgeCtx, id, name string) phoneLootRow {
	return phone.JudgeWithCtx(ctx, id, name)
}

// ===== 已拿清单（loot）=====

func loadPhoneLoot() phoneLootFile { return phone.LoadLoot() }

func savePhoneLoot(data phoneLootFile) error { return phone.SaveLoot(data) }

func updatePhoneLoot(fn func(*phoneLootFile) error) (phoneLootFile, error) {
	return phone.UpdateLoot(fn)
}

func updatePhoneLootForRaid(folder, raidID string, fn func(*phoneLootFile)) (phoneLootFile, error) {
	return phone.UpdateLootForRaid(folder, raidID, fn)
}

func ensurePhoneRaid(raidID string) phoneLootFile { return phone.EnsureRaid(raidID) }

// resetPhoneLootStore 清掉清单的内存缓存（单测用：它跨用例存活，不清会互相串）。
func resetPhoneLootStore() { phone.ResetLootStore() }

// ===== 抓图（snap）=====

func phoneSnapCtx(ctx context.Context, folder string) (string, []ocr.Row, error) {
	return phone.SnapCtx(ctx, folder)
}

func ingestPhoneRows(raidID string, rows []ocr.Row, tf *updater.TasksFile, state quest.TaskState) phoneSnapReply {
	return phone.IngestRows(raidID, rows, tf, state)
}

// ===== 可捡清单（picks）=====

func phoneFindItems(tf *updater.TasksFile, state quest.TaskState, query string, limit int) []phoneLootRow {
	return phone.FindItems(tf, state, query, limit)
}

// ===== adb 推送（adb）=====

func phoneOpenOnDevice(url string) (string, error) { return phone.OpenOnDevice(url) }

// ===== 局域网令牌网关（mobile）=====

func phoneConfig(dir string) (port, token string) { return phone.Config(dir) }

func mobileListeners(port string) ([]net.Listener, error) { return phone.Listeners(port) }

func mobileGateway(app http.Handler, prefix string, hosts []string) http.Handler {
	return phone.Gateway(app, prefix, hosts)
}

func mobileAccess(app http.Handler, listeners []net.Listener, prefix string, hosts []string) []string {
	return phone.Access(app, listeners, prefix, hosts)
}

// isHex 判断一串文本是不是纯十六进制（令牌形状校验）。
// 迁移前它是 mobile.go 里的包内函数，security_p2_test.go 的令牌往返用例还在调；
// 实现随令牌生成一起进了子包，这里只转发，不再留第二份。
func isHex(value string) bool { return phone.IsHex(value) }

// phoneGuideImgExists 查攻略图清单里有没有这张图（routes_phone_cache_test.go 用它确认
// invalidateDataCaches 之后清单真的被重扫过）。
func phoneGuideImgExists(name string) bool { return phone.GuideImageExists(name) }

// seedPhoneGuideImgCache 预置攻略图清单缓存（用例要模拟「已经扫过一次」）。
// 与 automation 的 ResetShotMarksForTest 同一个用途：包级缓存只能经显式口子预置 / 复位。
func seedPhoneGuideImgCache(set map[string]bool) { phone.SetGuideImageCacheForTest(set) }
