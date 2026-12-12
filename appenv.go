package main

import "sync"

// appEnv 是一次路由注册要用的全部外部依赖。
//
// handler(...) 在 main 里被调用两次（桌面端一次、手机端一次），所以路线转发
// 这类「每个入口各自一份」的状态必须挂在这里，不能做成包级变量 ——
// 否则手机上传的路线会覆盖桌面的，小地图窗口看到的就乱了。

type appEnv struct {
	folder       string // 截图目录
	logs         string // 游戏日志目录
	logConfigErr error  // 启动时算日志目录的错误；非 nil 说明这台机器上找不到日志
	mobile       bool   // 手机端视图：不暴露本机路径，也不给退出/开浏览器这类按钮

	// assets 是磁盘 JSON 的字节/指纹缓存。现在挂的是 defaultAssetStore，
	// 阶段 1 拆 internal/assets 时每个入口各拿一份，不用再摸包级变量。
	assets *assetStore

	routeStore routeStoreState // 主页面 POST 上来、小地图 GET 走的路线折线
	routeWant  routeWantState  // 小地图点了「连线」，主页面轮询到就把路线打开

	// onStateMutated 是「任务进度 / 藏身处等级 / 手动选图 / 战利品清单变了」的失效通知。
	// 领域代码（map / task / quest / tasksync）只喊这一声，不再硬编码 phone 域的
	// invalidatePhoneBoardCache / resetPhoneGuideImages —— 后续拆包才不会有反向依赖。
	onStateMutated func()
}

// notifyStateMutated 是 appEnv 上的安全版本：env 为 nil 或钩子没装时回落到包级钩子。
// 单测里大量 `&appEnv{}` 直接调 handler，不能因为少装配一个字段就少清一次缓存。
func (e *appEnv) notifyStateMutated() {
	if e != nil && e.onStateMutated != nil {
		e.onStateMutated()
		return
	}
	notifyStateMutated()
}

// ---------------------------------------------------------------------------
// 包级钩子：谁关心谁注册，领域代码只负责喊。
//
// 为什么要有包级那一层：单测不经过 main()，直接调领域函数或 handler，
// 只要注册发生在 init() 里（routes_phone.go / phone_board.go），缓存失效就照样完整触发。
// ---------------------------------------------------------------------------

var (
	hooksMu    sync.RWMutex
	stateHooks []func()
	dataHooks  []func()
)

// registerStateMutatedHook 注册一个「状态变了」回调（任务进度、藏身处等级、
// 手动选图、战利品清单变化后调用）。
func registerStateMutatedHook(fn func()) {
	if fn == nil {
		return
	}
	hooksMu.Lock()
	stateHooks = append(stateHooks, fn)
	hooksMu.Unlock()
}

// notifyStateMutated 通知全部「状态变了」回调。
func notifyStateMutated() {
	hooksMu.RLock()
	fns := append([]func(){}, stateHooks...)
	hooksMu.RUnlock()
	for _, fn := range fns {
		fn()
	}
}

// registerDataUpdatedHook 注册一个「数据更新完了」回调（/update-data 收尾时调用）。
func registerDataUpdatedHook(fn func()) {
	if fn == nil {
		return
	}
	hooksMu.Lock()
	dataHooks = append(dataHooks, fn)
	hooksMu.Unlock()
}

// notifyDataUpdated 通知全部「数据更新完了」回调。
func notifyDataUpdated() {
	hooksMu.RLock()
	fns := append([]func(){}, dataHooks...)
	hooksMu.RUnlock()
	for _, fn := range fns {
		fn()
	}
}
