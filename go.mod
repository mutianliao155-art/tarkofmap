module tarkovmap

go 1.22

require github.com/jchv/go-webview2 v0.0.0-20260205173254-56598839c808

require (
	github.com/jchv/go-winloader v0.0.0-20250406163304-c1995be93bd1 // indirect
	golang.org/x/sys v0.0.0-20210218145245-beda7e5e158e // indirect
)

// 小地图窗口需要 WebView2 透明背景（ICoreWebView2Controller2），上游模块没有暴露，
// 这里用本地补丁版 third_party/go-webview2。
replace github.com/jchv/go-webview2 => ./third_party/go-webview2
