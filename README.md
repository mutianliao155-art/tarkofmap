# TarkovLocalMap（塔科夫本地地图）

面向《逃离塔科夫》的离线 Windows 桌面副屏地图工具。项目使用 Go 编译为单文件桌面程序，界面基于内嵌 HTML/SVG 与 WebView2 运行；地图、任务、物品与语音数据均存储于本地，不依赖外部浏览器或网络连接。

本项目为个人本地使用工具（`version.go` 中 `appCopyright = "本地自用"`），不对外分发。

## 主要功能

| 功能 | 说明 |
| --- | --- |
| 自动切图 | 解析游戏日志 `application_*.log` 中的地图 ID 与战局 ID，自动切换对应底图 |
| 坐标定位 | 解析游戏截图文件名中的坐标与四元数信息（`..._x, y, z_四元数.png`）并反算地图位置，不读取游戏内存 |
| 自动截图 | 读取游戏 `Control.ini` 中的截图键位，按设定间隔触发连续定位 |
| 任务系统 | 支持任务列表 OCR 识别、日志增量检测接取与交付状态、点位与步骤连线、物品需求、藏身处需求及战局中找到（FIR）标记；任务库 `tasks.json` 共 502 条 |
| 小地图 | 独立子进程运行的置顶透明悬浮窗，仅渲染当前地图、撤离点与玩家位置标记 |
| 手机面板 | 通过局域网页面提供出战准备、拾取判断与 OCR 截图查询功能 |
| 物品与取价 | 物品库 `items.json` 收录 4,993 件物品及兑换/制造配方；支持 `/peek` 光标处物品取价 |
| 语音导航与亮度调节 | 内置 `voice/` 目录 296 段 Opus 语音片段；通过 `internal/winos/gamma.go` 调节显示器伽马/亮度 |

## 环境要求

- **操作系统**：Windows（依赖 WebView2）。程序优先加载同级目录下的 `webview2-runtime/`（Microsoft Fixed Version 运行时），目录不存在时回退至系统 Evergreen 运行时。该目录已在 `.gitignore` 中排除。
- **Go**：需 Go 1.22 及以上（`go.mod` 声明 `go 1.22`，当前开发验证环境为 `go1.23.4 windows/amd64`）。默认使用工具链 `D:\AI\04-开发环境\Go\bin\go.exe`（`build.ps1` 使用 `-ToolchainRoot 'D:\AI\04-开发环境'` 与离线 `$env:GOPROXY='off'`）。
- **PowerShell**：构建与辅助脚本均使用 `powershell`（Windows PowerShell 5.1）。
- **Python**：仅在重新生成数据（`tools/*.py`）或执行前端契约校验脚本时使用。

## 构建与运行

正式构建与部署请使用 `build.ps1`，脚本会依次执行版本号同步、生成 `rsrc_windows_amd64.syso`（图标与版本信息）、`go vet`、`go test`、编译、PE 自检（确认 `Subsystem = 2` 且 `FileVersion` 一致）、旧程序备份、停止旧进程与启动新进程：

```powershell
# 递增 patch 版本号并完成构建与部署
& powershell -NoProfile -ExecutionPolicy Bypass -File .\build.ps1 -Bump patch
```

常用参数：

```powershell
.\build.ps1 -SkipDeploy        # 仅编译与校验，产物输出至 .build\TarkovLocalMap.check.exe
.\build.ps1 -SkipTests         # 跳过 go vet / go test（仅限调试场景）
.\build.ps1 -Version 1.0.1     # 临时指定版本号，不修改 version.go
```

日常开发快速编译与校验：

```powershell
$env:GOPROXY='off'
D:\AI\04-开发环境\Go\bin\go.exe build -o tarkovmap.exe . ; D:\AI\04-开发环境\Go\bin\go.exe vet ./... ; D:\AI\04-开发环境\Go\bin\go.exe test ./...
```

启动方式：双击 `启动地图.vbs`（无控制台窗口启动，等价于直接运行 `TarkovLocalMap.exe`）。部署后请勿继续运行临时调试产物 `tarkovmap.exe`，否则其占用的 `127.0.0.1:8787` 端口会导致后续出包健康检查失败。

注意事项：

- `web/` 目录下的静态资源（`web/app.js`、`web/app.css`、`web/*.html` 等）均通过 `embed.go` 的 `//go:embed web/*` 嵌入可执行文件，服务端仅读取内嵌副本。修改前端代码后必须重新编译部署，浏览器强制刷新无效。
- 若 `build.ps1` 提示进程未能启动，请检查 `app.log` 并先结束手动启动的旧进程。

## 核心目录结构

| 路径 | 说明 |
| --- | --- |
| 根目录 `*.go` | 仅保留 3 个 `package main` 入口文件：`main.go`（启动流程与 14 个子包装配）、`embed.go`（`//go:embed` 清单与 `voiceFSFolder()`）、`version.go`（版本常量）；另有 7 个根目录测试文件。业务实现均位于 `internal/` 下，仅允许根目录单向依赖子包 |
| `internal/` | L0～L4 共 14 个分层子包，遵循单向无环依赖：L0 基础设施（`fsutil`、`security`、`assets`、`ocr`）；L1 数据层（`catalog`、`mapstate`）；L2 领域层（`peek`、`updater`、`automation`、`quest`、`gym`）；L3 平台层（`phone`、`winos`）；L4 装配层（`server`，含 7 个 `routes_*.go` 与 57 条唯一路由，另加 2 个动态静态目录前缀） |
| `web/` 脚本 | `web/` 共 14 个 `.js` 脚本（零构建链、`//go:embed web/*`），其中 `app-*.js` + `app.js` 10 个，另有 `qr.js`、`ui-shell.js`、`items-ui.js`、`task-tree.js`；`app-state.js` 提供 `window.TarkovState` 六分域状态容器 |
| `web/app.css`、`web/*.html`、`web/items-ui.js`、`web/task-tree.js`、`web/ui-shell.js`、`web/qr.js`、`web/manifest.webmanifest` | 主页面样式与结构、小地图页面、手机面板与 PWA 清单、物品库及任务树模块 |
| `maps/` | 地图底图：15 张 `.svg` 与 20 张楼层 `.png` |
| `voice/` | 语音导航音频片段（296 段 `.ogg`）与 `pack.json` |
| 根目录 `*.json` | 图层与基础数据文件，多数遵循“磁盘优先、内嵌兜底”的可热替换机制，删除磁盘覆盖文件会静默回退至二进制内嵌版本 |
| `third_party/go-webview2/` | 本地补丁版 WebView2 绑定（通过 `go.mod` `replace` 引入），用于支持小地图逐像素透明渲染 |
| `tools/` | Python 数据生成脚本与前端契约校验脚本 `tools/contract_check.py`（修改前端后应先运行校验再出包） |
| `docs/` | 分层技术文档：顶层保留 `HANDOFF-项目总览.md`、`HANDOFF-任务步骤连线.md`、`git-历史断层.md`；`history/` 为按主题整理的根因与维护记录；`reports/` 为调研与验收报告；`releases/v1.x/` 为各版本变更摘要 |
| `.build/` | 本地工具链与编译缓存，不纳入版本控制 |
| `_probe/`、`dev/`、`docs/shots/`、`docs/archive/`、`maps-official/` | 排查脚本、草稿、截图、历史归档与官方参考底图，仅保留在本地磁盘（见 `.gitignore`） |

## 版本管理

`version.go` 中的 `appVersion` 是版本号的唯一来源（当前 **1.3.17**），由 `build.ps1` 同步更新至 `versioninfo.json` 与 `rsrc_windows_amd64.syso`，请勿手动单独修改其中某一文件。详细变更记录见 `CHANGELOG.md` 与 `docs/releases/v1.x/v*.md`。

## 相关文档

- `docs/HANDOFF-项目总览.md`：项目启动方式、模块结构与关键注意事项
- `AGENTS.md`：当前有效工程规范（点位渲染契约、任务物品接口格式、小地图透明机制等）
- `docs/git-历史断层.md`：早期版本快照与提交规范说明
