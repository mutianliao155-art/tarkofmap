package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	appassets "tarkovmap/internal/assets"
	"tarkovmap/internal/automation"
	"tarkovmap/internal/catalog"
	"tarkovmap/internal/fsutil"
	"tarkovmap/internal/gym"
	"tarkovmap/internal/mapstate"
	"tarkovmap/internal/ocr"
	"tarkovmap/internal/peek"
	"tarkovmap/internal/phone"
	"tarkovmap/internal/quest"
	"tarkovmap/internal/server"
	"tarkovmap/internal/updater"
	"tarkovmap/internal/winos"
)

// exeFolder 是程序所在目录；keys.json 每次请求都从那里重读，改完不用重启。
var exeFolder string

// defaultAssetStore 是磁盘 JSON 的字节/指纹缓存。两份 fs 就是 embed.go 里的
// assets（JSON 与底图）与 layerAssets（图层数据）。
var defaultAssetStore = appassets.NewStore(assets, layerAssets)

// loadPhoneItems 读 exeFolder 下的 items.json（磁盘优先、embed 兜底）并缓存。
// peek 的 ItemLoader 与手机域都用这一份，别再造第二份索引。
func loadPhoneItems() *catalog.ItemIndex {
	return catalog.LoadItems(defaultAssetStore, exeFolder)
}

// 截图目录不再写死（清单 05）：解析顺序是「命令行位置参数 > 程序目录下的
// screenshots-folder.txt > 自动探测系统实际文档目录（含重定向）下的
// `Escape from Tarkov\Screenshots`」，实现与单测都在 internal/mapstate/shotfolder*.go。

// init 集中完成全部 14 个 internal/* 子包的启动装配（T12 方案 A 收官：原来散在
// 12 个 *_bridge.go 里的注入与钩子绑定全部收编到这里）。
//
// 为什么放在 init 而不是 main()：根目录的横切测试（main_test.go / p2_ux_test.go …）
// 不经过 main()，直接调子包导出函数。注入必须在任何 handler / 领域函数被调用之前完成，
// init 早于 main，也早于所有测试函数。
//
// 全部 provider 传的是**函数**而不是字符串快照：单测靠直接改 exeFolder 把运行态文件
// 指到 t.TempDir()，快照会在那一刹那失准。
func init() {
	// 1) 磁盘 JSON 缓存（根目录 defaultAssetStore 已在上面的 var 里建好）。
	//    数据来源告警（缺失/损坏/旧版回退）通过回调接到 app.log，保持 assets 包只依赖标准库。
	appassets.SetWarnFunc(fsutil.LogEvent)
	// 2) 基础设施：程序目录 + 心跳指纹采集器。
	fsutil.SetAppDirProvider(func() string { return exeFolder })
	fsutil.SetHeartbeatStatusProvider(winos.ProbeHeartbeatStatus)
	// 3) OCR 脚本正文（embed 只能嵌根目录，所以由这里注入给子包）。
	ocr.SetScript(ocrScript)
	// 4) 地图库：maps.json 在仓库根目录，go:embed 只能嵌自己目录及子目录，
	//    所以由根包读出来交给 mapstate。
	raw, err := assets.ReadFile("maps.json")
	if err != nil {
		panic(err)
	}
	loaded, err := mapstate.LoadMapsJSON(raw)
	if err != nil {
		panic(err)
	}
	mapstate.SetMaps(loaded)
	mapstate.SetAppDirProvider(func() string { return exeFolder })
	// 5) 光标取价：临时 PNG 落点（火绒只让写程序目录）与物品索引加载器。
	peek.SetTempDirProvider(func() string { return exeFolder })
	peek.SetItemLoader(func() *catalog.ItemIndex { return loadPhoneItems() })
	// 6) 数据更新收尾 → 全仓「数据变了」钩子。
	updater.SetOnDataUpdated(server.NotifyDataUpdated)
	// 7) 自动截图 / 截图清理：程序目录与「全扫是否在跑」。
	automation.SetAppDirProvider(func() string { return exeFolder })
	automation.SetScanRunningChecker(quest.AllScan.IsRunning)
	// 8) 任务域：数据加载器、程序目录、状态失效通知（接到 server 的包级钩子上）、
	//    官方商人 id 对照表。
	quest.SetAssetStore(defaultAssetStore)
	quest.SetAppDirProvider(func() string { return exeFolder })
	quest.SetOnStateMutated(server.NotifyStateMutated)
	quest.SetTraderNamesProvider(func() map[string]string { return updater.TraderNames })
	// 9) 手机域：数据加载器、程序目录、令牌落盘失败要弹一下、手机网关的 ReadHeaderTimeout，
	//    以及「数据更新完了 → 攻略图清单作废」这条钩子。
	phone.SetAssetStore(defaultAssetStore)
	phone.SetAppDirProvider(func() string { return exeFolder })
	phone.SetAlertFunc(winos.MessageBox)
	phone.SetHeaderTimeout(server.HeaderTimeout)
	server.RegisterDataUpdatedHook(phone.ResetGuideImages)
	// 10) Windows 原生层：程序目录、内嵌图标、版本文案。
	winos.SetAppDirProvider(func() string { return exeFolder })
	winos.SetIconProvider(func() []byte {
		data, err := assets.ReadFile("TarkovLocalMap.ico")
		if err != nil {
			return nil
		}
		return data
	})
	winos.SetVersionLabelProvider(versionLine)
	// 11) 路由装配层：缓存、程序目录、页面资源、数据资源、语音包、版本信息、开外链。
	server.SetAssetStore(defaultAssetStore)
	server.SetAppDirProvider(func() string { return exeFolder })
	server.SetWebAssets(webAssets)
	server.SetAssetsFS(assets)
	server.SetVoiceFSProvider(voiceFSFolder)
	server.SetVersionInfoProvider(func() (string, string, string, string) {
		return appName, appVersion, buildStamp, versionLine()
	})
}

// savedURL 读 url.txt 里上次的地址；probeURL 探一下它还活着没有。
// 这两条只在「已经有一份在跑、但窗口叫不出来」的回退分支里用。
func savedURL() string { return fsutil.SavedURL(exeFolder) }

func probeURL(rawURL string) bool { return fsutil.ProbeURL(rawURL) }

// openBookmark 在已经有一份在跑、但窗口叫不出来时，用浏览器打开上次的地址。
// 留在根包是因为它要拉起外部进程（winos.HideWindow），不属于任何领域。
func openBookmark() {
	rawURL := savedURL()
	if rawURL == "" {
		return
	}
	_ = winos.HideWindow(exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", rawURL)).Start()
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--gym" {
		if err := gym.RunRound(os.Args[2:], peek.CaptureRect, peek.GrabRegion); err != nil {
			fmt.Fprintln(os.Stderr, err.Error())
			os.Exit(1)
		}
		return
	}
	// --mini：小地图独立置顶窗口（由主进程的 /mini-window/toggle 拉起，不参与单实例检查）。
	if len(os.Args) > 2 && os.Args[1] == "--mini" {
		winos.RunMiniWindow(os.Args[2])
		return
	}

	if !winos.SingleInstance() {
		// 已经有一份在跑：把它的窗口叫到前面来，不再弹「已经在运行」。
		if !winos.ActivateRunningInstance() {
			// 窗口叫不出来（WebView2 崩过就不再恢复）：用浏览器打开上次的地址。
			if savedURL() != "" && probeURL(savedURL()) {
				openBookmark()
			} else {
				winos.MessageBox("塔科夫本地地图已经在运行，请使用已经打开的页面。", "塔科夫本地地图")
			}
		}
		return
	}

	// 单实例一拿到就建激活事件，别等窗口起来：从 CreateMutex 成功到
	// RunWindowUI 里 startActivationListener 之间有一整段（读配置、起 HTTP、
	// WebView2 初始化，几百毫秒到几秒）。这期间用户再双击一次，第二个实例
	// OpenEventW 拿不到句柄 → 走"已经在运行"的弹窗分支，第一次双击就白费了。
	// EnsureActivationEvent 幂等，startActivationListener 里再调不会重复建。
	winos.EnsureActivationEvent()

	fsutil.LogEvent("start args=%q", os.Args)
	fsutil.LogEvent("version %s", versionLine())
	fsutil.StartHeartbeat()
	defer fsutil.LogEvent("main returned")

	// 手机同步默认开启；桌面独享时传 --desktop。
	mobile := true
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "--mobile":
			os.Args = append(os.Args[:1], os.Args[2:]...)
		case "--desktop", "--no-mobile":
			mobile = false
			os.Args = append(os.Args[:1], os.Args[2:]...)
		}
	}

	// --browser 这类开关不算截图目录：只把不以 - 开头的参数当路径。
	positional := make([]string, 0, len(os.Args))
	for _, arg := range os.Args[1:] {
		if strings.HasPrefix(arg, "-") {
			continue
		}
		positional = append(positional, arg)
	}
	// os.Executable() 只调一次：以前这里调一次、下面 exeFolder 又调一次，而且两次都
	// `err == nil` / `err = _` 地把错误吞掉。拿不到自身路径时 exeFolder 会退化成 "."
	// （进程当前工作目录），于是所有「磁盘优先、embed 兜底」的覆盖层 JSON 全都落空、
	// 更新写进别的地方 —— 而且全程没有一行报错。这属于「静默退化」，直接拒绝启动。
	exePath, err := os.Executable()
	if err != nil {
		winos.Fatal(err)
	}
	// 截图目录解析（清单 05）：命令行 > screenshots-folder.txt > 自动探测系统文档目录。
	// 读配置文件的错误语义与改造前完全一致：读不了（不是「文件不存在」）就拒绝启动，
	// 空配置仍然按「截图目录为空」拒绝启动，绝不悄悄换一个目录。
	resolved, err := mapstate.ResolveScreenshotsFolder(filepath.Dir(exePath), positional)
	if err != nil {
		winos.Fatal(err)
	}
	folder := resolved.Path
	if folder == "" {
		winos.Fatal("Screenshot folder is empty.")
	}
	listener, err := fsutil.ListenLocal(exeFolder)
	if err != nil {
		winos.Fatal(err)
	}
	url := "http://" + listener.Addr().String() + "/"
	// windowsgui 子系统没有控制台，写 stdout 等于丢进黑洞；启动信息一律进 app.log。
	// 截图目录连**来源**一起记：出问题时一眼看出这个路径是参数给的、配置给的还是探测的。
	fsutil.LogEvent("ready url=%s", url)
	fsutil.LogEvent("screenshots %s (来源：%s)", folder, resolved.Source)
	exeFolder = filepath.Dir(exePath)
	// 清单 06：启动自动恢复上次中断的数据更新（重放中断日志 / 清孤立临时文件 / 核验整套清单）。
	// 必须在任何数据加载（后台协程与 HTTP 服务）之前完成，磁盘上先是一套完整一致的数据。
	updater.RecoverOnStart(exeFolder)
	fsutil.WriteURLFile(exeFolder, url)
	fsutil.LogEvent("listening %s", url)
	logs, logErr := mapstate.LogsFolder(filepath.Dir(exePath))
	if len(positional) > 1 {
		logs, logErr = positional[1], nil
	}
	fsutil.LogEvent("logs %s", logs)
	automation.StartAutoShot(folder, logs)
	// 共享截图目录索引的后台清理：访问过的目录记录 10 分钟没被查询就丢掉，
	// 免得换目录（改配置 / 换机器）之后旧目录的元数据一直挂在内存里。
	mapstate.DefaultShotIndex.StartShotIndexReaper(10 * time.Minute)
	// 任务日志同步：把上一局/本局已经交完的任务先读一遍缓存起来，
	// 网页第一次轮询只处理「之后新发生的」，不会把旧事件重新报一遍。
	go quest.QuestStartupScan(logs)
	// 物品需求索引启动时就建好（5000 物品 × 3 个名字，约 200~400ms），省得第一次开物价面板干等。
	go quest.LoadItemNeeds(exeFolder)
	automation.StartShotCleaner(folder)
	// 截图目录里的任务界面会自动 OCR 并写回进度，不需要切窗口。
	quest.StartTaskSync(folder, exeFolder)
	// 显示器伽马：先把上次异常退出没还原的还原掉，再挂热键（Ctrl+Alt+0~7）。
	// defer 放在这里，窗口关掉、回退浏览器这两条正常退出路径都会执行还原。
	winos.RecoverGammaOnStart()
	defer winos.GammaShutdown()
	// 退出前把内存里的自动截图标记落盘：MarkAutoShot 只在距上次落盘 10 秒以上才写，
	// 最后几次按键 otherwise 会随进程一起消失，那些截图以后被当成手动图、永远清不掉。
	defer automation.FlushShotMarks()
	// 全局快捷键（含伽马那几条）统一由 internal/winos 轮询；小地图开关这条动作要连主进程，
	// 所以要把监听地址交给它。
	winos.SetHotkeyBase(url)
	winos.StartGammaHotkeys()
	app := server.Handler(folder, logs, logErr, false)
	desktop := http.NewServeMux()
	desktop.Handle("/", app)
	// 小地图置顶窗口：窗口模式下页面点「小地图」时调这里，起/停独立的置顶小窗进程。
	desktop.HandleFunc("/mini-window/toggle", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", 405)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		open, err := winos.ToggleMiniWindow(url)
		if err != nil {
			json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}
		json.NewEncoder(w).Encode(map[string]bool{"open": open})
	})
	// 小地图「还原位置」：拖丢了、移到副屏找不回来时，一键摆回主屏右上角。
	desktop.HandleFunc("/mini-window/reset-position", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", 405)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		x, y, ok := winos.ResetMiniPosition()
		json.NewEncoder(w).Encode(map[string]interface{}{"ok": ok, "x": x, "y": y})
	})
	// 小地图标题条拖动：页面算出这次移动了多少（窗口像素），这里转给窗口执行。
	desktop.HandleFunc("/mini-window/nudge", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", 405)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		var body struct {
			DX int `json:"dx"`
			DY int `json:"dy"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&body); err != nil {
			http.Error(w, "Invalid body", 400)
			return
		}
		if body.DX < -4000 || body.DX > 4000 || body.DY < -4000 || body.DY > 4000 {
			http.Error(w, "Out of range", 400)
			return
		}
		x, y, ok := winos.NudgeMiniWindow(body.DX, body.DY)
		json.NewEncoder(w).Encode(map[string]interface{}{"ok": ok, "x": x, "y": y})
	})
	// 小地图的透明度 / 鼠标穿透：页面和 Ctrl+Alt+M 热键都写到这儿，
	// 小地图进程每 300ms 读一次再应用到窗口上（主进程是唯一写者）。
	server.RegisterMiniStateRoute(desktop)
	// 小地图的透明由 WebView2 DirectComposition 视觉托管逐像素完成（Composition:true +
	// PutDefaultBackgroundColor(A=0) + WEBVIEW2_DEFAULT_BACKGROUND_COLOR=0x00000000，见 mini_window.go）：
	// 底板/建筑填充随 --panel-alpha / --fill-alpha 真透明，墙/路 stroke、房间号/地名 text、
	// 任务圈、红箭头与标题栏/底栏 100% 不透明；进程内不再截屏抓背景，窗口也不再对屏幕捕获隐身，
	// 所以这两个端点只剩兼容旧页面的作用 —— 不再截屏、不再 BitBlt。
	//
	// /mini/backdrop 保留是因为旧页面开窗时会先问一句"能不能抓背景"；
	// 现在一律回 excluded:false + mode:dwm-alpha，旧页面看到 false 会退回实心底盘（正是我们要的）。
	desktop.HandleFunc("/mini/backdrop", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(map[string]interface{}{"excluded": false, "mode": "dwm-alpha"})
	})
	// /mini/backdrop.jpg 彻底停用：不再 BitBlt 抓"窗口背后的游戏"（那条"变色龙"假透明）。
	// 回 204 而不是 404 —— 旧缓存页面还在轮询它，204 是"没有内容"的合法答复，不会报错。
	desktop.HandleFunc("/mini/backdrop.jpg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
	})
	var phoneURLs, phoneHosts []string
	if mobile {
		port, token := phone.Config(filepath.Dir(exePath))
		name, _ := os.Hostname()
		listeners, listenErr := phone.Listeners(port)
		if listenErr != nil {
			log.Print(listenErr)
			winos.MessageBox(fmt.Sprintf("手机端口 %s 打不开：%v\n可以修改程序目录下的 %s 换一个端口后重开。", port, listenErr, phone.PortFile), "塔科夫本地地图")
		}
		hosts := []string{}
		if name != "" {
			hosts = append(hosts, name+":"+port)
		}
		for _, listener := range listeners {
			hosts = append(hosts, listener.Addr().String())
		}
		phoneURLs = phone.Access(server.Handler(folder, logs, logErr, true), listeners, "/"+token, hosts)
		if name != "" && len(phoneURLs) > 0 {
			phoneHosts = append(phoneHosts, "http://"+name+":"+port+"/"+token+"/")
		}
		for _, url := range phoneURLs {
			// app.log 里不留明文令牌：打码只作用于这一行，phoneURLs 本身照旧是完整地址。
			fsutil.LogEvent("phone %s", fsutil.RedactTokens(url))
		}
		// phone.PanelURL 已经由 Access 在**启动监听之前**写好（见 internal/phone/mobile.go
		// 的注释：先 go server.Serve 再赋值，会和 /phone/open 的读点构成 data race），
		// 这里只读不写。
		if len(phoneURLs) > 0 {
			fsutil.LogEvent("phone panel %s", fsutil.RedactTokens(phone.PanelURL()))
		}
		if len(phoneURLs) == 0 {
			fsutil.LogEvent("phone: no private IPv4 network interface found")
			winos.MessageBox("手机端没找到可用的局域网地址：这台机器现在没有私有 IPv4（WiFi/网线都断了？）。\n地图本身不受影响。", "塔科夫本地地图")
		}
	}
	desktop.HandleFunc("/mobile-links", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(struct {
			Enabled  bool
			URLs     []string
			HostURLs []string
		}{mobile, phoneURLs, phoneHosts})
	})
	httpServer := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != listener.Addr().String() {
			http.Error(w, "Invalid host", http.StatusBadRequest)
			return
		}
		desktop.ServeHTTP(w, r)
	}), ReadHeaderTimeout: server.HeaderTimeout,
		// 只连不发的连接不能一直占着：页面每 3 秒轮询一次、小地图每 700ms 一次，
		// 断网或休眠后这些连接会僵在那儿，没有 IdleTimeout 就永远不回收。
		IdleTimeout: 120 * time.Second,
	}

	// 后台起本地服务；界面用原生窗口显示，窗口关掉进程就结束。
	go func() {
		if err := httpServer.Serve(listener); err != nil && err != http.ErrServerClosed {
			winos.Fatal(err)
		}
	}()
	if winos.WindowMode() && winos.RunWindowUI(url) {
		fsutil.LogEvent("native window closed")
		return
	}
	fsutil.LogEvent("fallback to browser url=%s", url)
	// 回退：没有 WebView2 或传了 --browser 时按老办法用默认浏览器打开。
	if runtime.GOOS == "windows" {
		if err := winos.HideWindow(exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", url)).Start(); err != nil {
			fsutil.LogEvent("open default browser failed: %v", err)
		}
	}
	select {}
}
