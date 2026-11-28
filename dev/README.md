# dev/ —— 开发资料（运行程序用不到）

运行地图只需根目录的 `TarkovLocalMap.exe`（或双击 `启动地图.cmd`）。

## 目录

| 目录 | 内容 |
| --- | --- |
| `tools/py/` | 用 Python 生成/校对数据的脚本（build_*.py、check_*.py、probe 等） |
| `tools/ps1/` | 部署与端口排查 PowerShell 脚本 |
| `tools/js/` | 调试用 JS（check.js、route_module.js、index_inline.js、eft_locator.js 等） |
| `shots/` | 开发时的调试截图（bm_*.png、route_*.png、layout_*.png 等） |
| `sources/` | 原始数据与素材：td_*.json、nep_maps_dump.json、pf*.json、eft_mapjson/、eft_svg/、备用 SVG、旧页面 |
| `archive/` | 旧版本与备份：console-backup.exe、早期 zip、*.backup.json、*.workspace-1115.json |

## 重新编译 exe

根目录执行（工具链在 `.build/`）：

```bash
W=$(cygpath -w "$PWD")
GOCACHE="$W\.build\gocache" GOPATH="$W\.build\gopath" GO111MODULE=on GOPROXY=off GOTOOLCHAIN=local \
  CGO_ENABLED=0 TMP="$W\.build\tmp" TEMP="$W\.build\tmp" \
  .build/go/bin/go.exe build -ldflags "-H windowsgui" -o TarkovLocalMap.exe .
```

- `-ldflags "-H windowsgui"` 不能省：否则编译出的是控制台程序，双击会先弹一个黑色 cmd 窗口再打印地址。省略后可用 `ops_inspect_local_file` 查看 PE 头 subsystem（2=GUI，3=控制台）。
- `GOCACHE`/`GOPATH`/`TMP`/`TEMP` 必须指到工作区内，否则默认缓存目录会报 Access is denied（go build 的临时工作目录也会）。
- `GOPROXY=off` + `GOTOOLCHAIN=local`：依赖已经在 `.build/gopath` 里，别让 go 去联网或下载新工具链。
- 界面窗口用 WebView2：依赖 `github.com/jchv/go-webview2`（纯 Go，不用 cgo，也不需要随包带 WebView2Loader.dll——loader 从内嵌资源内存加载），运行库要机器上装了 WebView2 Runtime（Win10/11 一般自带）。窗口、托盘、单实例激活的代码在 `ui_windows.go`；`--browser` 参数关掉原生窗口、回到用默认浏览器打开的老做法。
- `ui_windows.go` 里没有用到的 syscall 常量不要留：windows/386 下编译会报重复声明。
- 图标：窗口/任务栏/托盘用 `iconFromAssets` 从内嵌 ico 里直接取帧（`CreateIconFromResourceEx`，不落地临时文件）；exe 文件本身的图标来自 `rsrc_windows_amd64.syso`，改了 ico 要重新生成：
  ```bash
  .build/gopath/bin/rsrc.exe -ico TarkovLocalMap.ico -o rsrc_windows_amd64.syso -arch amd64
  # 工具没装的话：go install github.com/akavel/rsrc@latest（装到 .build/gopath/bin）
  ```
- 图标以前是「ico → 写临时目录 → LoadImage」的写法，在临时目录不可写时静默退回默认图标；现在全程走内存，失败会写 `app.log`（`icon: ...`）。
- 新增/改名 embed 文件时要同步改 `main.go` 顶部的 `//go:embed` 行，否则编译报错。
- 任务总览（右侧任务面板顶部按钮 / O 键）在 `index.html` 里，样式与逻辑都在 `renderTaskList` 之后、以 `// ===== 任务总览` 开头的那一段；主线剧情数据是根目录的 `story.json`（已 embed，改完要重编译），字段 `{id,name,en,order,start,summary,notes}`，id 用 tack-lab 的章节 slug（攻略链接是 `https://eftalltask.tack-lab.com/story/chapter/<id>`）。剧情任务官方数据源（json.tarkov.dev）没有，别指望「数据更新」能把它拉下来。
- 剧情进度存在 `tasks-selected.json` 的 `story` / `storyDone`，服务端 `taskState` 里用正则 `^[a-z0-9-]{2,40}$` 过滤；POST /tasks-selected 只在字段非 nil 时覆盖，旧页面只发 ids/done 不会清掉剧情进度。
- 小地图置顶窗是一个**独立进程**：页面带 `?app=window` 时「小地图」按钮走 `POST /mini-window/toggle`，主进程 `exec.Command(exe, "--mini", base)` 起第二个自己，第二个进程 `runMiniWindow`（`ui_windows.go`）用 `SetWindowPos(HWND_TOPMOST)` 置顶、加载 `/mini`，并每 3 秒 GET `/route` 探测主进程，连续 3 次失败就自己退出（不留孤儿）。用独立进程是因为 WebView2 的 documentPictureInPicture 只在浏览器里有，原生窗口无法把一个 webview 做成「永远置顶的浮动窗」；两个进程各用各的 WebView2 数据目录（`webview2-mini-data`），否则会抢同一个 user data folder。
- **坑（排查了半天）**：起小地图子进程时**不能**设 `SysProcAttr{HideWindow: true}` / `CreationFlags: CREATE_NO_WINDOW`。`HideWindow` 会让子进程带 `STARTF_USESHOWWINDOW`+`SW_HIDE` 启动，Windows 于是把子进程**第一次** `ShowWindow` 的参数忽略掉、强制隐藏；WebView2 控件在隐藏窗口上初始化，之后再用 `SetWindowPos(SWP_SHOWWINDOW)` 强行显示也永远是白屏（DOM 正常、`location.href` / 视口尺寸都对，但画面不画）。程序本身是 `-H windowsgui`，不设也不会弹控制台。
- 调试原生窗口的常用手段：`dev/tools/ps1/printwindow.ps1`（`HWND=<句柄> OUT=<png>`，可加 `TOPMOST=1`）抓任意窗口的位图；其它靠 PowerShell `Add-Type` 里调 `GetWindowLong(hwnd,-20)` 看 `WS_EX_TOPMOST`、`PrintWindow(hwnd, hdc, 2)` 抓窗口位图（不依赖窗口是否在最前）、`EnumWindows` 看 Z 序；截图存 `dev/shots/*.png` 再看。独占全屏的游戏在前面时，普通桌面截图拿到的只有游戏画面，先把游戏 `ShowWindow(hwnd, 6)` 最小化再截。
- 窗口模式下 `<a href="https://...">` 不能直接点：WebView2 会把整个界面导航走。`index.html` 里有一个全局 click 拦截器把外链发给 `/open-external?u=`，服务端校验只有 http(s)、再用 shell32 的 `ShellExecuteW` 交给系统默认浏览器（`ui_windows.go` 的 `openExternalURL`）。新增外链不用额外处理。
- Python 脚本里的路径是写死的绝对路径（`W`、`D`），搬动脚本不影响运行。
