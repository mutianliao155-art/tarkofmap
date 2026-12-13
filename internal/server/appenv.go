package server

// appenv.go：路由装配层的「一次注册要用的全部外部依赖」与包级回调注册表
// （T12 方案 A 收官：从根目录 appenv.go 原样迁入，语义一字未改）。

import "sync"

// AppEnv 是一次路由注册要用的全部外部依赖。
//
// Handler(...) 在 main 里被调用两次（桌面端一次、手机端一次），所以路线转发
// 这类「每个入口各自一份」的状态必须挂在这里，不能做成包级变量 ——
// 否则手机上传的路线会覆盖桌面的，小地图窗口看到的就乱了。
type AppEnv struct {
	Folder       string // 截图目录
	Logs         string // 游戏日志目录
	LogConfigErr error  // 启动时算日志目录的错误；非 nil 说明这台机器上找不到日志
	Mobile       bool   // 手机端视图：不暴露本机路径，也不给退出/开浏览器这类按钮

	// Assets 是磁盘 JSON 的字节/指纹缓存，由根目录 init 注入的 assetStore 填进来。
	Assets *assetsStore

	routeStore routeStoreState // 主页面 POST 上来、小地图 GET 走的路线折线
	routeWant  routeWantState  // 小地图点了「连线」，主页面轮询到就把路线打开

	// OnStateMutated 是「任务进度 / 藏身处等级 / 手动选图 / 战利品清单变了」的失效通知。
	// 领域代码（map / task / quest / tasksync）只喊这一声，不再硬编码 phone 域的
	// InvalidatePhoneBoardCache / ResetGuideImages —— 后续拆包才不会有反向依赖。
	OnStateMutated func()
}

// NotifyStateMutated 是 AppEnv 上的安全版本：env 为 nil 或钩子没装时回落到包级钩子。
// 单测里大量 `&AppEnv{}` 直接调 Handler，不能因为少装配一个字段就少清一次缓存。
func (e *AppEnv) NotifyStateMutated() {
	if e != nil && e.OnStateMutated != nil {
		e.OnStateMutated()
		return
	}
	NotifyStateMutated()
}

// isMobile 是 Mobile 的 nil 安全读法。
//
// 为什么要它：迁移前门禁是 `desktopOnly(env, r)` → `security.DesktopOnly(env != nil && env.mobile, r)`，
// 对 nil env 是放行而不是 panic。路由装配层被单测直接用 `&AppEnv{}` 构造，也可能有人传 nil
// 试探「没装配会怎样」—— 保持与迁移前一致，别把 nil 变成 panic。
func (e *AppEnv) isMobile() bool {
	return e != nil && e.Mobile
}

// folderOf / logsOf 同理：env 为 nil 时给空串，而不是解引用 panic。
func (e *AppEnv) folderOf() string {
	if e == nil {
		return ""
	}
	return e.Folder
}

func (e *AppEnv) logsOf() string {
	if e == nil {
		return ""
	}
	return e.Logs
}

func (e *AppEnv) logConfigErrOf() error {
	if e == nil {
		return nil
	}
	return e.LogConfigErr
}

// ---------------------------------------------------------------------------
// 包级钩子：谁关心谁注册，领域代码只负责喊。
//
// 为什么要有包级那一层：单测不经过 main()，直接调领域函数或 Handler，
// 只要注册发生在 init() 里（routes_phone.go），缓存失效就照样完整触发。
// ---------------------------------------------------------------------------

var (
	hooksMu    sync.RWMutex
	stateHooks []func()
	dataHooks  []func()
)

// RegisterStateMutatedHook 注册一个「状态变了」回调（任务进度、藏身处等级、
// 手动选图、战利品清单变化后调用）。
func RegisterStateMutatedHook(fn func()) {
	if fn == nil {
		return
	}
	hooksMu.Lock()
	stateHooks = append(stateHooks, fn)
	hooksMu.Unlock()
}

// NotifyStateMutated 通知全部「状态变了」回调。
func NotifyStateMutated() {
	hooksMu.RLock()
	fns := append([]func(){}, stateHooks...)
	hooksMu.RUnlock()
	for _, fn := range fns {
		fn()
	}
}

// RegisterDataUpdatedHook 注册一个「数据更新完了」回调（/update-data 收尾时调用）。
func RegisterDataUpdatedHook(fn func()) {
	if fn == nil {
		return
	}
	hooksMu.Lock()
	dataHooks = append(dataHooks, fn)
	hooksMu.Unlock()
}

// NotifyDataUpdated 通知全部「数据更新完了」回调。
func NotifyDataUpdated() {
	hooksMu.RLock()
	fns := append([]func(){}, dataHooks...)
	hooksMu.RUnlock()
	for _, fn := range fns {
		fn()
	}
}
