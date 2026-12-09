package main

// 版本信息的唯一来源。
//
// 改版本时只改这里三行，然后：
//   go build -trimpath -ldflags "-H windowsgui -s -w -X main.appVersion=1.0.1 -X main.buildStamp=2026-11-30"
// 页面右上角的版本号走 /app-version 接口拿，exe 属性里的版本号走 versioninfo.json
// （由 goversioninfo 生成 versioninfo.syso，两条路都从这里对齐，别各写一份）。
const (
	appName = "塔科夫本地地图"
	// appCopyright 显示在 exe 属性的「版权」一栏；不写商标，因为这个程序不对外分发。
	appCopyright = "本地自用"
)

var (
	// appVersion 用 var 而不是 const：要能被 -ldflags -X 覆盖。
	appVersion = "1.2.89"
	// buildStamp 是编译时间戳，由构建命令注入；手工 go build 时就是 dev。
	buildStamp = "dev"
)

// versionLine 是给日志和页面用的一行式版本串，例如 "v1.0.0 (2026-11-29T16:20)"。
func versionLine() string {
	if buildStamp == "" || buildStamp == "dev" {
		return "v" + appVersion
	}
	return "v" + appVersion + " (" + buildStamp + ")"
}
