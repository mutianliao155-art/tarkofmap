package main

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

	routeStore routeStoreState // 主页面 POST 上来、小地图 GET 走的路线折线
	routeWant  routeWantState  // 小地图点了「连线」，主页面轮询到就把路线打开
}