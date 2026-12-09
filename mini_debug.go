//go:build windows

package main

// 这个文件只放"排查小地图透明度"用的探针，不进功能路径。
// 目的：让真正的 WebView2 用 CDP 自己截一张 PNG 落盘，检查它内部合成面有没有 alpha 通道
// （headed Chrome 的截图只有 RGB，但 WebView2 未必一样）。

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	webview "github.com/jchv/go-webview2"
)

// miniCDPScreenshot 让小地图的 WebView2 截一张整窗 PNG，写到程序目录下的 _probe\mini-cdp.png。
// 返回 PNG 路径、字节数、以及图片 IHDR 里的颜色类型（6=RGBA，2=RGB）。
func miniCDPScreenshot() (string, int, int, error) {
	c := webview.Chromium(miniCompositionWin)
	if c == nil {
		return "", 0, 0, fmt.Errorf("小地图 webview 未就绪")
	}
	raw, err := c.CallDevToolsProtocolMethod("Page.captureScreenshot", `{"format":"png","fromSurface":true}`)
	if err != nil {
		return "", 0, 0, err
	}
	var payload struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return "", 0, 0, fmt.Errorf("解析 CDP 响应失败：%v", err)
	}
	png, err := base64.StdEncoding.DecodeString(payload.Data)
	if err != nil {
		return "", 0, 0, fmt.Errorf("base64 解码失败：%v", err)
	}
	colorType := -1
	if len(png) > 26 && string(png[12:16]) == "IHDR" {
		colorType = int(png[25])
	}
	dir := "_probe"
	if exe, err := os.Executable(); err == nil {
		dir = filepath.Join(filepath.Dir(exe), "_probe")
	}
	_ = os.MkdirAll(dir, 0o755)
	out := filepath.Join(dir, "mini-cdp.png")
	if err := os.WriteFile(out, png, 0o644); err != nil {
		return "", 0, 0, err
	}
	logEvent("mini cdp screenshot: %s bytes=%d colorType=%d", out, len(png), colorType)
	return out, len(png), colorType, nil
}
