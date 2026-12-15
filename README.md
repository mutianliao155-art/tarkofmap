# 塔科夫本地地图（TarkovLocalMap）

给《逃离塔科夫》当**副屏地图**用的单文件 Windows 桌面程序：一个 Go 编的 exe，界面是内嵌的 HTML/SVG，
跑在 WebView2 窗口里。不需要开浏览器，也不需要联网 —— 地图、任务、物品、语音数据全在本机。

单用户自用项目（`version.go` 里 `appCopyright = "本地自用"`），不对外分发。

## 主要功能

| 功能 | 说明 |
| --- | --- |
| 自动切图 | 读游戏日志 `application_*.log` 里的地图 id / RaidId，自动切到对应底图 |
| 红箭头定位 | 读游戏截图**文件名**（`..._x, y, z_四元数.png`）反算坐标，不碰游戏内存 |
| 自动截图 | 自动按截图键（键位从游戏 `Control.ini` 读），实现连续定位，间隔可设 |
| 任务系统 | OCR 扫任务列表、日志检测交任务/接任务、点位与步骤连线、物品需求、藏身处需求、FIR 标记；任务库 `tasks.json` 502 条 |
| 小地图 | 独立进程的置顶透明小窗，叠在游戏画面之上，只显示当前图/撤离点/红箭头 |
| 手机面板 | 手机浏览器打开局域网页面：「这趟带什么 / 拿到的东西留不留 / 抓一张 OCR」 |
| 物品与取价 | 物品库 `items.json` 4993 件，含兑换与制造配方；`/peek` 取光标处的物品价格 |
| 语音导航 / 亮度 | `voice/` 下 296 段 Opus 语音提示；`gamma.go` 调显示器亮度 |

## 环境要求

- **Windows**（依赖 WebView2）。程序目录下的 `webview2-runtime/`（微软 Fixed Version 运行时）优先加载，
  该目录不存在时回落系统 Evergreen；这个目录不进仓库（被 `.gitignore` 忽略）。
- **Go 1.22 以上**（`go.mod` 声明 `go 1.22`，本机实测 go1.23.4 windows/amd64）。
  本机统一用项目内自带工具链 `.\.build\go\bin\go.exe`（`build.ps1` 用的也是它）；**PATH 里默认没有 go**。
- **PowerShell**：脚本一律用 `powershell`（本机没有 `pwsh`）。
- **Python**：只有重生成数据（`tools/*.py`）时需要，本机为 `D:\Python\Python314\python.exe`。

## 构建与运行

正式出包走 `build.ps1`（**唯一正解**：定版本号 → 生成 `rsrc_windows_amd64.syso`（图标+版本信息）
→ `go vet` → `go test` → 编译 → PE 自检（Subsystem 必须 = 2、FileVersion 必须对得上）→ 备份旧 exe → 停旧进程 → 起新进程）：

```powershell
# 升级 patch 版本号并部署（必须在 powershell 下用 -File 调用，& .\build.ps1 会被执行策略拒）
& powershell -NoProfile -ExecutionPolicy Bypass -File .\build.ps1 -Bump patch
```

```powershell
.\build.ps1 -SkipDeploy        # 只编不部署，产物在 .build\TarkovLocalMap.check.exe
.\build.ps1 -SkipTests         # 跳过 go vet / go test（只给明确的调试场景用）
.\build.ps1 -Version 1.0.1     # 临时指定版本号，不改 version.go
```

平时手工编译验证（改完前端想快速看一眼）：

```powershell
$env:GOPROXY="https://goproxy.cn,direct"
.\.build\go\bin\go.exe build -o tarkovmap.exe . ; .\.build\go\bin\go.exe vet ./... ; .\.build\go\bin\go.exe test ./...
```

启动：双击 `启动地图.vbs`（无窗口启动，等价 `TarkovLocalMap.exe`）。部署后请用 `TarkovLocalMap.exe`，
不要再用调试产物 `tarkovmap.exe` —— 后者占着 `127.0.0.1:8787` 会让下次出包报「进程没起来」。

两个注意点：`web/` 目录下的前端静态资源（`web/app.js` / `web/app.css` / `web/*.html` 等）全部由 `embed.go` 的 `//go:embed web/*` 嵌进二进制，服务端只读二进制里的副本，
**改完必须重新出包**，浏览器强刷无效；`build.ps1` 报「进程没起来，看 app.log」时先 `Stop-Process` 掉手工起的旧进程。

## 核心目录结构

| 路径 | 说明 |
| --- | --- |
| 根目录 `*.go` | **只剩 3 个极薄的 `package main` 入口文件**：`main.go`（启动流程 + 13 个子包的装配，`init()` 里的 `Set*` 注入）、`embed.go`（`//go:embed` 清单 + `voiceFSFolder()`）、`version.go`（`appVersion` / `buildStamp` / `versionLine`）；另有 6 个横切集成测试（`main_test.go`、`hotreload_caches_test.go`、`p2_ux_test.go`、`phone_item_index_test.go`、`taskneeds_byitem_test.go`、`update_applog_pure_test.go`）。业务代码全部在 `internal/` 下，**根目录 → 子包是唯一允许的跨包方向** |
| `internal/` | **L0～L4 共 13 个分层子包**（依赖方向单向，L0 只许标准库，L4 可依赖全部子包、但绝不 import 根目录）：L0 基础设施 `fsutil`（app.log 打码与截断、原子落盘、url.txt）、`security`（桌面写操作只许回环）、`assets`（JSON 指纹缓存 + ETag/304）、`ocr`（`ocr.ps1` 引擎与双档合并）；L1 数据层 `catalog`（物品索引与名称匹配）、`mapstate`（地图投影、三维判层、战局日志、截图坐标、跟随状态机）；L2 领域层 `peek`（光标取价）、`updater`（数据重生成）、`automation`（自动截图与清理）、`quest`（任务域全部：状态账本、日志增量解析、任务界面 OCR、全扫状态机、前置/解锁/FIR/物品需求/藏身处/点位库）；L3 平台层 `phone`（手机面板判定引擎、adb 推送）、`winos`（WebView2 主窗与小地图、托盘、伽马、全局热键）；L4 装配层 `server`（`config.go` 注入点 + `appenv.go` + 6 个 `routes_*.go` + `Handler()`，51 条唯一端点） |
| `web/app-state.js` / `web/app.js` / `web/app-layers.js` / `web/app-extracts.js` / `web/app-tasks.js` / `web/app-overlay.js` / `web/app-route.js` / `web/app-mini.js` / `web/app-panels.js` / `web/app-tools.js` | 主页面逻辑，按三层约定顺序加载的零构建链脚本（连同基础壳层与独立弹窗共 14 个脚本，`//go:embed web/*`）；`app-state.js` 提供 `window.TarkovState` 六分域受控状态容器 |
| `web/app.css`、`web/index.html`、`web/mini.html`、`web/phone.html`、`web/items-ui.js`、`web/task-tree.js`、`web/ui-shell.js`、`web/qr.js`、`web/manifest.webmanifest` | 主页面样式与骨架、小地图页、手机面板页与 PWA 清单、物品库与任务树前端 |
| `maps/` | 底图：15 张 `.svg` + 20 张楼层 `.png` |
| `voice/` | 语音导航片段（296 段 `.ogg`）+ `pack.json` |
| 根目录 `*.json` | 图层与数据：`loot/doors/caches/spawns/switches/transits/weapons/mapinfo/extracts/task-guides/quest-locale/yx-*.json`、`items/keys/tasks/task-points/task-fir/task-unlock/extract-switchneed.json`。多为**磁盘优先、embed 兜底**的可热替换覆盖层，删了会静默退回二进制里的旧数据 |
| `third_party/go-webview2/` | 本地补丁版 WebView2 绑定（`go.mod` 的 `replace` 指过来，缺了编译不过）；小地图逐像素透明需要它 |
| `tools/` | Python 数据生成器（点位合并、坐标转换、语音包、攻略图抓取等）与前端契约门禁脚本 `tools/contract_check.py`（`python tools/contract_check.py`，全 PASS 退出 0；改前端后先跑它再出包） |
| `docs/` | 分层交接文档：顶层只留 `HANDOFF-项目总览.md`、`HANDOFF-任务步骤连线.md`、`git-历史断层.md`；`history/` 放按主题的根因与单版踩坑笔记；`reports/` 放一次性清理/调研/验收报告；`releases/v1.x/` 放每版摘要（旧纯文本手册已移到本地归档 `.gitignore` 忽略的 `docs/archive/`，不进仓库） |
| `.build/` | 本地工具链与缓存（go、git、gocache 等），不进仓库；`.build\gocache` 会长到 GB 级 |
| `_probe/`、`dev/`、`docs/shots/`、`docs/archive/`、`maps-official/` | 现场排查探针、历史开发草稿、验证截图、历史原件、官方参考底图。**保留在本地磁盘，不入 Git**（见 `.gitignore` 末段） |

## 版本

`version.go` 的 `appVersion` 是版本的唯一来源（当前 **1.3.16**），由 `build.ps1` 统一同步到
`versioninfo.json` 与 `rsrc_windows_amd64.syso` 三个落点，**不要手改单个文件**。
每版改动说明见 `CHANGELOG.md` 索引与 `docs/releases/v1.x/v*.md`。

## 深入阅读

- `docs/HANDOFF-项目总览.md` —— 接手入口：怎么跑起来、代码地图、六个「一碰就静默坏」的区域
- `AGENTS.md` —— 当前有效规则（点位渲染契约、任务物品接口形状、小地图透明、HIPS 拦截等）
- `docs/git-历史断层.md` —— v1.1.0 → v1.2.84 无逐版提交的原因，以及「一版一提交」的规矩
