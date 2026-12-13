package main

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"
)

// extracts.json 只在这里嵌一次：它走 /extracts.json 的白名单路由（loadLayerFile），
// 根路径的 FileServer 永远轮不到它。以前两处都写，二进制里白躺 23 KB。
//
// 页面（HTML / CSS / JS / manifest）单独一份 embed，根是 web/；URL 仍然是 /app.js 这种，
// 靠 handler() 里的 fs.Sub(webAssets, "web") + multiFS 把它们摊回根路径。
//
//go:embed web/*
var webAssets embed.FS

// 数据与底图：maps/ 下的 svg/png 加根目录几个 JSON 和图标，根路径 FileServer 也要服务它们。
//
//go:embed maps/*.svg maps/*.png maps.json keys.json tasks.json taskgear.json story.json TarkovLocalMap.ico
var assets embed.FS

// multiFS 把多个只读 fs 按顺序串成一份：Open 依次尝试，第一个成功的就是结果。
//
// 为什么需要它：根路径要同时命中 web/ 里的页面和 maps/、*.json 里的数据，而
// http.FileServer 只吃一个 fs.FS。没有它就得把 13 个页面文件继续摊在根目录的 embed 清单里。
type multiFS []fs.FS

func (m multiFS) Open(name string) (fs.File, error) {
	var lastErr error
	for _, sub := range m {
		if sub == nil {
			continue
		}
		file, err := sub.Open(name)
		if err == nil {
			return file, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		return nil, fs.ErrNotExist
	}
	return nil, lastErr
}

// readWebAsset 读 web/ 下的单个页面文件：给不走根路径 FileServer 的那几条路由用
// （/phone/ 的 manifest、/phone/ 的页面、/mini 的小地图页）。
func readWebAsset(name string) ([]byte, error) {
	return webAssets.ReadFile("web/" + name)
}

// task-steps.json / yx-taskpoints.json 不再嵌二进制：运行期没有任何代码读它们，
// 只有 tools/gen_point_merge.py 在生成 task-points.json 时读磁盘原件。
//
//go:embed doors.json loot.json caches.json spawns.json switches.json transits.json weapons.json mapinfo.json extracts.json yx-markers.json items.json yx-tree.json yx-tasks.json task-points.json task-fir.json task-unlock.json extract-switchneed.json
var layerAssets embed.FS

// 语音片段是 Opus（.ogg）：原始 wav 24 MB，同内容转 Opus 32k/24kHz 单声道只有 2.3 MB。
// 重生成流程：tools/gen_voice_pack.py 出 wav → tools/wav2ogg.py --replace 转 ogg 并删 wav。
//
//go:embed voice/*.ogg voice/pack.json
var voiceAssets embed.FS

// ocrScript 是 ocr.ps1 的内容，编译时嵌进 exe（改脚本不用再动 Go 字符串）。
// 脚本读两个环境变量：OCR_IMAGE 要识别的图片路径、OCR_SCALE 放大倍数。
//
// 为什么这条指令在根包而不是 internal/ocr：ocr.ps1 **必须留在仓库根目录**
// （文档和手工复核命令都写 `.\ocr.ps1`），Go 的 embed 只能嵌自己目录及子目录，
// 子包 embed 不到父目录。所以正文留在这里，由 ocr_bridge.go 的 init() 注入 internal/ocr。
//
//go:embed ocr.ps1
var ocrScript string

// voiceFSFolder：导航语音片段（tools/gen_voice_pack.py 用本机大肥鱼音色离线合成）。
// 和图层 JSON 一个思路——程序目录下的 voice/ 优先，改完重生成不用重编译；没有就用内置的。
//
// 注意这里读的是 exeFolder，不是 folder：folder 是**截图目录**（D:\TarkovScreenshots），
// 以前传它，磁盘优先那条分支永远落空（截图目录里当然没有 voice/），等于永远读 embed，
// 重新生成语音后不重新编译就听不到新版。实测：往 exe 同级的 voice/ 放一个 ogg 照样 404。
func voiceFSFolder() fs.FS {
	vdir := filepath.Join(exeFolder, "voice")
	if st, err := os.Stat(vdir); err == nil && st.IsDir() {
		if _, err := os.Stat(filepath.Join(vdir, "pack.json")); err == nil {
			return os.DirFS(vdir)
		}
	}
	sub, err := fs.Sub(voiceAssets, "voice")
	if err != nil {
		return voiceAssets
	}
	return sub
}
