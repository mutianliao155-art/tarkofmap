# 交接说明 · 塔科夫本地地图（给接手的 agent）

> 这份是**入口文件**：读完你就能跑起来、知道东西在哪、知道哪些地方一碰就坏。
> 深一点的规则在 `AGENTS.md`（每轮自动加载），历史根因在 `docs/history-*.md`。
> 事实基线：**2026-12-11 15:36** 出包实测（`go vet` 无输出、`go test` = `ok tarkovmap 5.601s` / 43 个 `*_test.go`、exe FileVersion 1.3.11、产物 24,250,368 字节、pid 30556、`/app-version` = 1.3.11）。**当前已出包版本 v1.3.11** —— 本文件写的版本号以已部署的 exe 为准。

---

## 一、这是什么

单文件 Windows 桌面程序，给《逃离塔科夫》当**副屏地图**用。Go 编一个 exe，界面是内嵌的 HTML/SVG，
跑 WebView2 窗口；不用浏览器、不用联网（数据全在本机）。

核心能力六条：

| 能力 | 一句话 |
| --- | --- |
| 自动切图 | 读游戏日志 `application_*.log` 里的地图 id / RaidId，自动切到对应底图 |
| 红箭头定位 | 读游戏截图的**文件名**（`..._x, y, z_四元数.png`）反算坐标，不碰游戏内存 |
| 自动截图 | 自动帮你按截图键（键位从游戏 `Control.ini` 读），实现连续定位；可设间隔 |
| 任务系统 | OCR 扫任务列表、日志检测交任务/接任务、点位+步骤连线、物品需求、藏身处需求、FIR 标记 |
| 小地图 | 独立进程的**置顶透明小窗**，游戏画面之上，只显示当前图/撤离点/箭头 |
| 手机面板 | 手机浏览器打开局域网页面，「这趟带什么 / 拿到的东西留不留 / 抓一张 OCR」 |

单用户自用项目（`appCopyright = "本地自用"`），不对外分发，所以很多取舍是「够我用就行」而不是通用产品。

---

## 二、跑起来（第一条命令）

```powershell
# 看图：双击 启动地图.vbs（无窗口启动，等价 TarkovLocalMap.exe）
# 编译 + 部署 + 重启（唯一正解，别手敲 go build）
& powershell -NoProfile -ExecutionPolicy Bypass -File .\build.ps1 -Bump patch
```

`build.ps1` 一条命令干完：定版本号 → 生成 `rsrc_windows_amd64.syso`（图标+版本信息，**必须同一个文件**）
→ `go vet` → `go test` → 编译 → 自检（Subsystem 必须=2，FileVersion 必须对得上）→ 备份旧 exe → 停旧进程 → 起新进程。

只编译不部署：`.\build.ps1 -SkipDeploy`（产物在 `.build\TarkovLocalMap.check.exe`）。
跳过测试：`.\build.ps1 -SkipTests`。

**必须知道的三条**：

1. `& .\build.ps1` 直接调用会被执行策略拒（SecurityError），**必须** `powershell -NoProfile -ExecutionPolicy Bypass -File`。
2. 报「警告：进程没起来，看 app.log」通常是**手工起的 `tarkovmap.exe` 占着 127.0.0.1:8787** —— 先 `Stop-Process` 掉它。部署后用 `TarkovLocalMap.exe`，不要再用 `tarkovmap.exe`。
3. 本机**没有** `pwsh` 这个可执行名，脚本一律用 `powershell`；**没有** `node`，所以 `web/app.js` 不能 `node --check`。

`build.ps1` **自带工具链绝对路径**（`.build\go\bin\go.exe`、`.build\gopath\bin\goversioninfo.exe`），所以它不需要你先设 `PATH`。**手工敲命令也一样走项目内自带的 `.\.build\go\bin\go.exe`**（go1.23.4 windows/amd64），全仓只有这一套 Go；本机 `PATH` 里默认没有 `go`，裸敲 `go build` / `go test` 会直接失败。

手工编译（改前端后快速验证）用这条，注意 `-H windowsgui` 不能省（省了会挂黑框）：

```powershell
$env:GOPROXY="https://goproxy.cn,direct"
.\.build\go\bin\go.exe build -o tarkovmap.exe . ; .\.build\go\bin\go.exe vet ./... ; .\.build\go\bin\go.exe test ./...
```

### 本机环境事实（踩过就记住）

| 东西 | 实际情况 |
| --- | --- |
| Go | `.build\go\bin\go.exe`（项目内自带，build.ps1 与手工命令都用这个），go1.23.4 windows/amd64。**PATH 里没有 go** |
| git | `.tools\git\cmd\git.exe`（`.tools/` 已被 ignore）。**PATH 里没有 git**，直接敲 `git` 会失败 |
| Python | `D:\Python\Python314\python.exe`（`tools/` 下生成器要用） |
| 没有的 | `pwsh`、`node`、`npm`、`adb`（`/phone/open` 需要用户自己装 platform-tools） |
| 网盘/代理 | `GOPROXY=https://goproxy.cn,direct`；模块缓存在 `.build\mod`，离线可用 |

---

## 三、代码地图

根目录 `*.go` 85 个（48 个非测试 + 37 个测试），**没有子包**，全在 `package main`。
按职责分五组，改东西先定位到组：

### 1) 进程与窗口（Windows 原生）

| 文件 | 行数 | 干什么 |
| --- | --- | --- |
| `main.go` | 826 | `handler()` 组装全部路由、`main()` 解析 `--browser/--desktop/--mini/--mobile`、`//go:embed` 清单、`readCachedJSON` 缓存 |
| `ui_windows.go` | 978 | 主窗口 WebView2 创建、单实例激活、托盘、图标、`openExternalURL`、数据目录候选 |
| `mini_window.go` | 835 | 小地图窗口：分层/透明/穿透/拖动/位置记忆/`WS_EX_LAYERED`、40ms 光标轮询 |
| `mini_backdrop.go` | 145 | 小地图背景底图裁切与 `backdrop.jpg` |
| `mini_remote.go` | 96 | 检测远程串流进程（GameViewer 等），命中时放弃"真透明"退回实心底；匹配规则是纯函数 `matchRemoteViewer()` |
| `heartbeat_windows.go` | 24 | 进程存活心跳（单实例/存活判据的 Windows 实现） |
| `p2security.go` | 125 | 桌面管理类写操作只许回环（`desktopOnly` / `desktopOnlyHandler`）、`/open-external` 只放行 http/https（`safeExternalURL`） |
| `winui.go` / `applog.go` / `appenv.go` / `urlfile.go` | 小 | 消息框、`app.log`、`appEnv` 包装、`url.txt` 端口记录 |
| `gamma.go` | 383 | 显示器希玛提亮（`SetDeviceGammaRamp`），退出/启动时恢复 |
| `hotkeys.go` | 387 | 全局快捷键（40ms `GetAsyncKeyState` 轮询，不注册系统热键） |
| `follow.go` | 117 | 跟随模式判定：截图文件名里有坐标 = 在局内 |

### 2) 路由层（薄，只做参数校验与序列化）

| 文件 | 行数 | 域 |
| --- | --- | --- |
| `routes_task.go` | 468 行 | 任务/数据：`/tasks-selected` `/scan-tasks` `/task-points` `/task-needs` `/item-needs` `/quest-events` `/task-fir` `/hideout-levels` `/close-prereqs` |
| `routes_phone.go` | 307 行 | 手机面板：`/phone/*`（`snap` 是唯一抓图入口） |
| `routes_map.go` | 214 行 | 地图/定位：`/position` `/route` `/route-want` `/mini` |
| `routes_system.go` | 268 行 | 系统：`/layers` `/autoshot` `/shotclean` `/update-status` `/open-external` `/topmost` `/app-version` |
| `routes_gamma.go` | 148 行 | `/gamma` `/hotkeys` |
| `routes_items.go` | 37 行 | 只挂两个**外部图片目录**：`/item-icons/`（4992 张 webp）、`/guide-images/`（2084 张攻略图），不是嵌在 exe 里的 |

**端点总数 50 个**（40 个无方法限定 + 10 个 `"POST /xxx"` 方法限定；另 `routes_items.go` 的 `serveImageDir` 用变量前缀注册了 `/item-icons/`、`/guide-images/` 两个静态目录，算上它们 52）。核对命令（PowerShell 也能跑）：

```powershell
Select-String -Path *.go -Pattern 'Handle(?:Func)?\(\s*"([^"]*)"' -AllMatches |
  ForEach-Object { $_.Matches } | ForEach-Object { $_.Groups[1].Value } | Sort-Object -Unique
```

新增端点必须补进 `AGENTS.md` 的分组表，别只写代码里。

### 3) 业务逻辑（重的地方全在这）

| 文件 | 行数 | 一句话 | 改前必读 |
| --- | --- | --- | --- |
| `phone.go` + `phone_board.go` / `phone_judge.go` / `phone_snap.go` / `phone_loot.go` / `phone_items.go` / `phone_picks.go` / `phone_adb.go` | 15 + 1005/202/634/152/220/235/77 | 手机面板判定引擎（`phoneJudge` 是唯一判定源，前端只画）。v1.2.93 纯搬移拆成 7 个职责文件，**逻辑没改**，按关键词找文件再读 | `docs/history-phone-panel.md` |
| `questlog.go` | 1161 | 日志增量解析，交任务/接任务事件 → 直接写进度 | `docs/questlog-history.md` |
| `update.go` | 1023 | 从 `json.tarkov.dev` 拉数据重生成 10 个图层 JSON；`pickFloorImage/pickFloorKey` 的区间命中与最近中点兜底都跳过 `Low==0 && High==0` 占位层 | — |
| `taskscan.go` | 1008 | 截图 OCR + 任务名模糊匹配（编辑距离容差） | 本文 §六 |
| `taskscan_all.go` | 298 | 「全扫」翻页状态机（每页滚 5 格、连续两页名字集合不变就报错停） | — |
| `raid.go` | 502 | 读游戏日志判当前地图/战局/阵营，驱动自动切图 | `docs/questlog-history.md` |
| `autoshot.go` | 479 | 自动按截图键，键位从 `Control.ini` 读 | — |
| `cleaner.go` + `cleaner_purge.go` | 446+67 | 截图清理；被 HIPS 拦时写 `清理截图.bat` | `AGENTS.md` §截图清理 |
| `gamma.go` / `hotkeys.go` | 见上 | — | — |
| `questgen.go` | 431 | 代次账本（`sources`/`gens`/`cutoff`）防转生串进度 | `AGENTS.md` §代次账本 |
| `tasksync.go` | 390 | 从勾选状态推「进行中」，`pickTaskIDs` 只返回 1 个 id | `AGENTS.md` §扫任务链路 |
| `taskneeds.go` / `itemneeds.go` / `taskfir.go` / `hideoutlevels.go` | 389/400/174/176 | 任务要带什么、物品需求（三形状不同！）、FIR、藏身处 | `AGENTS.md` §任务物品 |
| `taskpoints.go` | 172 | `task-points.json` 合并库的运行时读取 | `AGENTS.md` §点位渲染契约 |
| `unlock.go` / `prereq.go` | 181/118 | 交完解锁什么、前置推理 | — |
| `mobile.go` | 116 | 局域网多网卡监听 + token 鉴权 | — |

### 4) 前端（全在 `web/` 目录，`//go:embed web/*`，改完必须重新出包）

| 文件 | 行数 | 说明 |
| --- | --- | --- |
| `web/app.js` | **4748** | 主页面逻辑（v1.2.94 起是 4 个**按序加载**的零构建链脚本的第 1 段）。改前先 `grep -n` 定位，**别整文件读** |
| `web/app-route.js` | 1348 | 第 2 段：路线/标记/登记表等 |
| `web/app-mini.js` | 293 | 第 3 段：小地图壳页遥控通道 + 背景抓帧兜底（文件头注释已改为「小地图宿主与抓帧」） |
| `web/app-panels.js` | 518 | 第 4 段：侧栏面板、亮度滑块（`fetch('gamma/apply')`）等 |
| `web/app.css` | 796 | 主页面样式 |
| `web/index.html` | 240 | 主页面骨架（侧栏 + 地图 + 任务面板三块），按上面顺序引入 4 个脚本 |
| `web/items-ui.js` | 719 | 物品库 **4993 件**（`items.json.items` 键数）的跳壳页/价格/兑换（1137 条 barters）/制造（191 条 crafts） |
| `web/task-tree.js` | 756 | 任务树（848 张任务卡的绝对坐标 + 117 条依赖连线 + 商人分区框，数字写死在文件头注释里） |
| `web/ui-shell.js` | 46 | 侧栏页签切换（localStorage 记选择） |
| `web/qr.js` | 1（单行压缩） | 手机连接二维码 |
| `web/mini.html` | 272 | 小地图页面 |
| `web/phone.html` | 670 | 手机面板页面（含返回栈 `backLayer()`） |
| `web/manifest.webmanifest` | 小 | 手机面板 PWA 清单（`/phone/manifest.webmanifest` 由 `routes_phone.go` 提供） |

**前端契约静态检查**：`python tools/contract_check.py`（全 PASS 退出 0）。它按上面 4 段的加载顺序拼成一份再断言，
覆盖 `mergeNearSteps` 三处调用、`layoutPlaceLabel`/`centerViewOn` 唯一、攻略卡片不挂 `pointerdown`、
`/tasks-selected` 同发 ids+done、`EXIT_SHORT_NAMES`、三处 `scale(var(--inv,1))`、面板不自己滚、`web/phone.html` 只走 `__back()`。
**改前端后先跑它再出包**，不用起 exe。

**判断新脚本有没有真的加载**：看页面里某个新函数存不存在，别只看"刷新后好像变了"。服务端只读 embed、不读磁盘，浏览器强刷也没用。

### 5) 数据与生成器

- 运行期**可热替换**的图层 JSON（磁盘优先、embed 兜底，`main.go` 的 `loadLayerFile`）：
  `doors/loot/caches/spawns/switches/transits/weapons/mapinfo/extracts/task-guides/quest-locale/yx-markers/yx-tree/yx-tasks/items/keys/tasks/task-points/task-fir/task-unlock/extract-switchneed.json`
- **只给生成器用、已不嵌二进制**：`task-steps.json`、`yx-taskpoints.json`。运行期没有任何代码读它们；**磁盘上必须留着**，删了生成器就跑不了；改它们不影响 exe 行为。
- 运行态（程序自己读写）：`layers.json`、`tasks-selected.json`、`last-map.json`、`mini-window.json`、`gamma-state.json`、`hotkeys.json`（**当前不存在 = 全用默认键位**，改过才有这个文件）、`url.txt`、`screenshots-folder.txt`、`shotclean.json`、`autoshot.json`、`phone-token.txt`、`phone-loot.json`、`shotmarks.json`、`quest-gen.json`、`quest-sync.json`
- 生成器在 `tools/`（Python，本机 `D:\Python\Python314\python.exe`）：

| 脚本 | 生成 |
| --- | --- |
| `gen_point_merge.py` | `task-points.json`（29KB 脚本 → 176KB 数据；两源合并 + 覆盖判据，**最复杂的一个，改前读 `AGENTS.md` §点位渲染契约**） |
| `convert-yx-taskpoints.py` / `convert-yx-markers.py` / `convert-yx-items.py` / `convert-yx-tasks.py` | 滢汐系数据 → 本程序坐标 |
| `gen-task-steps.py` | `task-steps.json`（图内步骤顺序 `k`） |
| `gen-task-unlock.py` | `task-unlock.json`（商人好感门槛） |
| `gen-extract-switchneed.py` | `extract-switchneed.json`（先说拉闸的出口） |
| `gen_voice_pack.py` + `wav2ogg.py` | `voice/*.ogg` + `pack.json`（**`wav2ogg.py` 必须 `-ar 24000`**，22.05kHz 会静默输出 0 字节） |
| `fetch-eftarkov-guides.py` | `guide-images/` 2084 张攻略图 |

---

## 四、运行时架构（三句话记住）

1. **一个主进程 + 可选一个小地图子进程**，各用各的 WebView2 数据目录（`webview2-data` / `webview2-mini-data`），否则抢同一个 user data folder 会崩。
2. **主进程是状态文件的唯一写入者**。小地图进程只 GET；页面和热键都 POST 给主进程，子进程轮询再应用。两个进程各写一份会互相覆盖。
3. **两个 HTTP 面**：桌面 `127.0.0.1:8787`（`url.txt` 记录，固定端口便于收藏）；手机 `0.0.0.0:8769/phone/`（只在私有 IPv4 网卡上监听，token 在 `phone-token.txt`，`Referrer-Policy: no-referrer` + `no-store`）。

手机端与桌面端**共用同一个 `handler`**，路由转发走 `appEnv`（`appenv.go`）——每个入口各一份状态必须挂在 `appEnv` 上，**不能做成包级变量**，否则手机上载的路线会覆盖桌面的，小地图看到的就乱了。

---

## 五、验证手段（改完怎么证明没坏）

| 场景 | 命令 |
| --- | --- |
| 编译 + 全部单测 | `& powershell -NoProfile -ExecutionPolicy Bypass -File .\build.ps1 -SkipDeploy` |
| 只跑单测 | `.\.build\go\bin\go.exe test -count=1 ./...`（37 个 `*_test.go` / 186 个 `Test*` 函数，覆盖 cleaner/cleaner_purge/questlog/questgen/taskscan/raid/unlock/prereq/taskfir/hideoutlevels/itemneeds/follow/phone/phone_scan/phone_marker/mini_remote/main/p2security/atomicfile/taskpoints） |
| 前端契约（不用起 exe） | `python tools/contract_check.py` —— 按 `web/app.js → web/app-route.js → web/app-mini.js → web/app-panels.js` 拼接后断言 10 组契约（`mergeNearSteps` 三处、唯一公式、不挂 `pointerdown`、ids+done、`--inv` 反缩放、面板不自己滚、返回栈），全 PASS 退出 0 |
| 截图回放识别 | `$env:TARKOV_SHOT_DIR='D:\TarkovScreenshots'; $env:TARKOV_SHOT_GLOB='2026-11-30*00-2[78]*.png'; .\.build\go\bin\go.exe test -run TestScanRealShots -v ./...`（不设 `TARKOV_SHOT_DIR` 或目录里没匹配图 → `t.Skip`；跑通但合计 0 命中 → 失败） |
| 抓一张识别回归 | `$env:TARKOV_PHONE_SHOT='<装备界面 png>'; .\.build\go\bin\go.exe test -run TestPhoneScanRealShot -v .` —— **必须走 `ocrRowsMulti`**（1.0+2.0 双档合并）；未设变量 → `t.Skip`（不再回落截图目录）；跑起来时断「连续两遍行数/件数/名字序列一致」+ 命中 > 0，基线图 `2026-12-05[17-08]…_7.01 (0).png` 另断 98 行 / 23 件 |
| 单页 OCR 复核 | `$env:OCR_IMAGE='<png 绝对路径>'; $env:OCR_SCALE='1.0'; & powershell -NoProfile -ExecutionPolicy Bypass -File .\ocr.ps1` → 输出 `---TEXT---` / `---ROWS---`（`x\ty\tw\th\ttext`，坐标已除回原图） |
| 窗口像素验证 | PowerShell `System.Drawing` `CopyFromScreen` + `GetPixel`，连拍多帧比 `distinct` |
| 任务区块覆盖率（底图/楼层改动） | `_probe/official-svg/zonefit.html`、`zonefit-layers.html`、`zent.html` —— **不许下降** |

**改前改后都要有数**。这个项目的历史坑几乎全是「看着像好了」：静默丢行、静默不画、静默返回 0、静默 404。所以验收一律用「数出来对得上」而不是「看起来对」。

---

## 六、六个「一碰就静默坏」的区域

按危险度排序。**这些区域的规则不要"优化"，先读 `AGENTS.md` 对应小节再动手。**

### 1) 点位与坐标（最容易被"顺手改好"改坏）

- 图上**只有一种点位**：`#tasksteps` 的汉字圆圈。数字角标已取消（`taskNumber()` 删了）。
- **一个位置一个圈**：`mergeNearSteps()`（同任务+同步骤号+≤8‰）必须同时用在 `renderDots('tasksteps')`、`countLayer('tasksteps')`、`taskShotsOnMap()` **三处**。漏一处就出现「左边写 16 个、图上只有 7 个」。
- **`countLayer` 里还要按 `u.toFixed(3)+','+v.toFixed(3)` 再折一次** —— `renderDots` 会把不同任务落在同一格的合画成一个圈，不折就 81 对 78。
- **不许跨任务合并**：不同任务挨着是真实地形重叠。
- **数据图名不能折叠**：`gen_point_merge.py` 的 `MAP_ALIAS` 在生成期把 `factory4_day/night`、`sandbox_high` 折成 `factory/sandbox`，**输出必须用 `OUT_ALIAS` 展开回真实 map id**。否则那三张图一个圆圈都不画（v1.2.41 前静默了整整一版）。
- **坐标系不许直接 `u = x / floor.width`**：必须走 world 中转（`convert-yx-taskpoints.py` 用 locator 反解 → `maps.json` 标定）。`AGENTS.md` 记录当时 12 张图里 11 张会偏 3%~10%，只有森林碰巧对（两张底图都是 2800×2800）；现在底图已增到 15 张，规则不变。
- **底图留白不许"拉满"**：v1.2.62 试过、v1.2.63 全量回滚。判据是任务区块压在地形上的覆盖率，拉满后反而下降（海关 98.2%→96.6%）。`docs/v1.2.62-svg-normalize-abandoned.md` 有完整实测。

### 2) 日志语义（改一个字段名就丢一类事件）

- 三种事件**只能按 l10n 字段名判**：`successMessageText`=交任务成功(`type:12`)、`failMessageText`=失败/超时(`type:11`)、**`description`=接到任务(`type:10`)**。JSON 里的 `"text"` 三类都是 `"quest started"`，用它分类必然错。
- `questAccept` 只往「进行中」加、不碰 `done`，已存在就跳过；`questStartupScan` **不把 accept 标 seen**，否则重启前接的任务永远补不进。
- 写入必须用 `markSourceForce`，不能用 `markSource`（后者见「来源空的老数据」会保守跳过）。
- `planQuestGen` 的 `sweep` 分支**必须把 `plan.Cutoff = st.Cutoff` 一起赋上**，否则调用方拿到空串直接 return，表现为「启动后什么都没发生」。

### 3) 小地图透明（改一行就白屏或闪双层）

- **只剩一条合成路径**（v1.2.90 起连 `miniNativeComposite` 开关本身都删了）：全走 WebView2 原生合成 + `WS_POPUP` 无框 —— `initLayered` 只挂子类化 + 清一遍子窗底色，`applyMiniWindowState` 只切 `WS_EX_TRANSPARENT`，透明度由页面 `--map-alpha` 负责。**不要再加第二个绘制源**，也不要再手推 `PrintWindow → UpdateLayeredWindow`（历史根因：「背后多一层在闪」）。
- 透明是 `web/mini.html` 的 `#inner` 整块 `opacity:var(--map-alpha,1)`，只调面板底色 rgba 不够（线条文字仍 100%）。
- 起子进程时**不能**设 `SysProcAttr{HideWindow: true}` / `CREATE_NO_WINDOW` —— 子进程会白屏（DOM 正常、尺寸正常、就是不画）。
- 「居中到某个点」**只许走 `centerViewOn(u, v, zMin)`**（v1.2.71 收口）。u/v 是相对**底图内容**的比例，系数用 `mapEl.offsetWidth/offsetHeight`，中心用 `screenEl.clientWidth/Height`。别再写第二份（海关放大 7 倍曾偏出 1900px）。

**WebView2 启动与权限排障**（起不来 / 白屏 / `FATAL: GPU process isn't usable` 先查这三条，实现在 `ui_windows.go`）：

- **进程完整性级别（Mandatory Label）**：进程被标成 `Low` 完整性时 Chromium / WebView2 **直接拒绝启动** —— 不弹窗、不报错，只在 `app.log` 里留一句初始化失败。`whoami /groups | findstr /i mandatory` 查当前级别，正常是 `Medium`。
- **运行时祖先目录 ACL / LPAC GPU 沙箱**：Chromium 的 GPU 沙箱要从运行时的祖先目录**逐级遍历并打开每一层**来算 ACL；桌面父目录 `C:\Users\<user>\Desktop` 上那条阻断性 ACE 会让整条遍历失败，表现为 `FATAL: GPU process isn't usable`。所以固定版运行时优先落 `D:\TarkovWebView2Runtime` / `C:\ProgramData\TarkovLocalMap\webview2-runtime`（`defaultMiniRuntimeExtraDirs`），数据目录跟着运行时走（`<browserPath>-data`）。**固定版（133）与系统 Evergreen（158）的数据目录必须分开**：158 写过的高版本 Profile 会被 133 判成「版本过高」直接建不出环境，`miniDataPaths()` 那两串名字**不许合并**。
- **重申**：起子进程**不许**设 `SysProcAttr{HideWindow: true}` / `CREATE_NO_WINDOW`（同上文）。子进程会白屏 —— DOM 正常、尺寸正常、就是不画。

### 4) 火绒 HIPS 笼子（删文件永远失败，别找新 API）

火绒 6.0 把本程序整条进程树关进「只许写自己 exe 所在目录」的笼子。实测 2026-12-06 全部被拒：
`os.Remove` / `os.Create` / `os.Truncate` / 跨盘 `os.Rename` / `cmd /c del` / `Remove-Item` / `robocopy /MOV` / `SHFileOperation` / `ShellExecuteW(bat)` / `explorer.exe bat` / `schtasks /Create`。

**唯一可行**：算清单 → 写 `清理截图.bat` 到 `exeFolder` → 用户双击（父进程是 explorer.exe，不在被管树里）。
**别再找第四种「试试这个 API 能不能删」的死路。**

连带约束：清单与脚本只能落 `exeFolder`（`helperDir()` 依次 exeFolder → `os.Executable()` 目录 → TEMP）；测试目录**不能**建在 `t.TempDir()`（会 Access is denied 假红）；`/shotclean` 的 `blocked:true` 必须让前端说出来，**不许把 `deleted:0` 显示成「没有可删的」**。

### 5) 侧栏滚动（「显示不全」几乎都是滚动条看不见）

- **一个面板只许有一个滚动条**。`#tasklist` / `#gearlist` 的 `max-height:260px; overflow:auto` 都已删除。凡是想写 `overflow:auto`，先回答「用户凭什么知道这里能滚」，答不上就别设上限。
- 本机 WebView2 视口 3378×1361 CSS px（300% DPI），默认滚条只有 4px CSS（≈1.3 物理像素）、颜色和 `#0d171c` 同族 —— 已加宽到 10px 换对比色 `#3d6f80`。
- 打开攻略卡片要 `revealTaskCard()`：**装得下对齐底部、比视口高才对齐顶部**；用 `requestAnimationFrame` 追 1.5 秒 + `ResizeObserver` 兜底（高度会变两次：物品 chip 插入 + 攻略图懒加载）；放手只认 `wheel`/`touchstart`/`keydown`，**不许挂 `pointerdown`**、**不许拿「scrollTop 和我要的值不一样」当用户接管判据**（按钮 click 后浏览器自己会滚，第一帧就自我取消，v1.2.79/1.2.80 都栽在这）。

### 6) 缓存与落盘（v1.2.86 新增：缓存命中条件写错 = 缓存白写）

这一类的共同点：**功能看起来在、也不报错，但从来没起作用**。改动时先问「这条判据在什么输入下会短路」。

- **缓存命中条件里的「非空判断」经常是 bug 本身**。`/phone/board` 原写法 `if key != "" && …`，而手机默认每 3 秒请求**不带参数**（`mapID == ""`），于是默认模式永远穿透 —— 缓存写了白写，每 3 秒重解析 `tasks/items/guides` 三份大 JSON。v1.2.86 抽出 `phoneBoardCacheHit(key, now)` 修掉。**新加缓存时，先写一条「空 key 也要命中」的用例**，否则下一版又会有人"顺手"把它加回去。
- **状态一变必须立刻失效**，不能只靠 TTL。交了任务 / 勾了已带上 / 抓了一张图之后等 3 秒，用户会以为没生效再点一次。`invalidatePhoneBoardCache()` 挂在 5 处写路径（`/tasks-selected`、`/close-prereqs`、`/phone/loot`、`/phone/snap`、`questlog` 两处）。**新加写路径时记得挂上**，漏了就是"改了看不到"。
- **解析大 JSON 要按 `sourceStamp(raw)` 判重缓存**（`taskpoints.go` / `questlog.go` / `phone.go` 三处同一套）。指纹一样就返回同一指针，磁盘热替换自动失效。**契约：返回的 `*tasksFile` 只读**，要加写操作必须先深拷贝。
- **配置落盘一律 `writeFileAtomic()`，不许裸 `os.WriteFile`**。`os.WriteFile` 是「打开（截断）→ 写」，中途崩了/断电/被杀进程就剩半截 JSON；而这些文件**全是启动时直接读的**，解析失败一律**静默退回默认值** —— 用户看到的是「我的进度没了」「图层开关全复原了」，没有任何报错。`rename` 同卷原子，读的人只会看到旧版或新版。
- **`"."` 不是程序目录**。`loadLayerFile` / `loadTasks` / `loadKeys` / `loadItemNeeds` 都是「磁盘优先、embed 兜底」，传 `"."` 拿到的是**进程当前工作目录** —— 从快捷方式 / 计划任务 / 别的目录启动时读不到磁盘覆盖层，只能吃 embed 里的旧数据。一律传 `exeFolder`（v1.2.85 修了 4 处、v1.2.86 又修了 5 处，说明这类容易反复出现）。
- **后台初始化要在读接口里补一次同步调用**。`main.go` 是 `go loadItemNeeds(exeFolder)`，启动后头几百毫秒里前端来拉 `/item-needs` 会拿到 nil → 回空列表 → 页面「所有物品都没有需求」，不报错也不自愈。handler 里在取 rows 之前补 `loadItemNeeds(exeFolder)`（内部 `sync.Once`，重复调零开销）。

---

## 七、当前状态（2026-12-11 实测）

### 事实

| 项 | 值 |
| --- | --- |
| 版本 | **v1.3.11**（`version.go` 的 `appVersion`，`versioninfo.json`，exe 属性三处一致） |
| exe | `TarkovLocalMap.exe` 23.13 MB（24,250,368 字节），mtime 2026-12-11 15:36:41 |
| 单测 | `go vet .` exit 0；`go test -count=1 ./...` → `ok tarkovmap 5.601s`（43 个测试文件 / 248 个 `Test*`） |
| 端点 | 50 个唯一路径（40 全方法 + 10 个 `POST /x` 限定）+ 2 个外部图片目录（`/item-icons/`、`/guide-images/`） |
| 数据规模 | `maps.json` 30 条（15 张图 × 昼夜/活动别名）、`maps/` 35 个文件（15 svg + 20 张楼层 png）、攻略图 2084、物品图标 4992、语音 296 段 ogg（+`pack.json`）、点位 682（`task-points.json` 14 张图 / 246 个任务） |
| 任务库 | `tasks.json` **502 条任务**；`yx-tasks.json` 1.3 MB（任务树 848 卡）；`items.json` **4993 件物品** / 4.29 MB |
| 工作区体积 | **1.56 GB**（1560.49 MB），其中 `.build` 1212.15 MB（`.build\gocache` **839.65 MB**） |
| 进程 | v1.3.11 已出包部署（exe mtime 15:36）。**本单不出包**，进程是否在跑请在出包单确认（`127.0.0.1:8787` + `/app-version`） |

### 仓库状态：**已提交（2026-12-09），历史断层仍在，但已按「一版一提交」走**

- 分支 `master`，**16 个提交**。代码快照在 `5826d3b`，之后每个版本一个提交，最新是
  `e60414f v1.2.94: Batch 4.4b —— 将 app.js 保序拆分为 4 个零构建链脚本`。
  tag 只有 `v1.0.0` —— **v1.2.85 之后才开始一版一提交，之前没有 tag 也不要补造**。
- `5826d3b` 提交 `557 files changed, 33004 insertions(+), 1152 deletions(-)`，暂存 14.56 MB。
- **9 个运行态文件已 `rm --cached` 解除追踪**（磁盘文件全部保留）：`phone-token.txt` `url.txt` `screenshots-folder.txt` `last-map.json` `layers.json` `tasks-selected.json` `autoshot.json` `shotclean.json` `shotmarks.json`（`.gitignore` 已同步补齐运行态、`/*ata/` 与 HIPS 兜底脚本）。
- `third_party/` 已入库（`go.mod` 的 `replace` 指过去，缺了编译不过）；`voice/`（296 个 ogg）、`maps-official/`（10 文件 1.38 MB）、`docs/`、`tools/` 一并入库。
- **⚠️ 历史断层**：v1.1.0 → v1.2.84 的全部工作**只在 `5826d3b` 这一个提交里**，逐版本 diff 不存在、也补不出来
  （`backup/` 只有剥了符号的 exe，磁盘无源码归档，`git fsck` 无悬空 commit）。
  详见 `docs/git-历史断层.md`。**从 v1.2.85 起按「一版一提交」走**，别再攒。
- 接手第一件事：`git log --oneline` 确认当前基线；改完按 `AGENTS.md` 的三层文档规矩写 `docs/releases/vX.Y.Z.md` + `CHANGELOG.md` 索引，**和代码同一个提交**。

### 已知欠账（不是 bug，是没做完的事）

| 项 | 说明 | 建议动作 |
| --- | --- | --- |
| `.build\gocache` 定期清理 | 当前 839.65 MB（2026-12-09 23:18 实测），持续构建还会涨 | 长到 GB 级时按 `AGENTS.md` §目录约定的命令清（`GOCACHE`/`GOROOT` **必须是 Windows 路径**，MSYS 的 `/c/...` 会报 `cannot find GOROOT`） |
| `app.log` 232 KB 持续增长 | 每分钟 `alive` + `task sync` 心跳 | 已有轮转逻辑，不用管 |

### 文档地图（接手别重复劳动）

| 想看什么 | 去哪 |
| --- | --- |
| 当前有效规则（每轮自动加载） | `AGENTS.md`（约 32 KB，顶部有目录表） |
| 一版改了什么 | `CHANGELOG.md`（索引，覆盖 v1.0.0→v1.3.11）→ `docs/releases/v*.md`（58 个） |
| 前端契约怎么快速核对 | `tools/contract_check.py`（`python tools/contract_check.py`，全 PASS 退出 0） |
| **git 历史为什么是断的** | `docs/git-历史断层.md`（v1.1.0→v1.2.84 无提交、无源码快照、补不出来；一版一提交的规矩） |
| 为什么这样改（根因/踩坑） | `docs/history-tasks.md`(58K)、`questlog-history.md`(14K)、`history-mini-window.md`(22K)、`history-phone-panel.md`(32K)、`history-items.md`、`history-maps-official.md`、`voice-nav-history.md`、`v1.1.54-61-mini-history.md` |
| 证伪过的方案（别再试） | `docs/v1.2.62-svg-normalize-abandoned.md`（底图留白拉满） |
| 用户可见说明 | `docs/README.txt`（103 KB，1246 行，是**用户手册**不是开发文档） |
| 拆分前的完整原件 | `docs/archive/AGENTS-20261203-v1.1.83.md` |

> **`docs/HANDOFF-任务步骤连线.md` 已过期**：它列的「没做完的三件」（圆圈内改任务首字、连线默认隐藏、连线加箭头）**现在都已实现** ——
> `web/app.js` 的 `stepNode()` 有 `heads`/`stepLabels` 首字逻辑（撞名升两字再退单字）；`web/app.css` 里 `.s-route`/`.s-arrow` 默认 `opacity:0`，`.lit … .hi` 才亮；
> `renderDots()` 生成 `polygon.s-arrow`、`placeArrow()` 按 `poiPer()/view.z` 缩放。`docs/releases/v1.0.0.md:30-31` 也把这三条写成了已完成能力。

---

## 八、协作约定（给 agent 的硬要求）

1. **改前端必须重新出包**。`web/app.js`/`web/app.css`/`web/index.html`/`web/mini.html`/`web/phone.html` 全是 `//go:embed web/*`，服务端只读 embed。改完不 `.build.ps1` 就等于没改。
2. **长文件定点 `edit`，禁止 `read → write` 全量回写**。`web/app.js` 4748 行、`web/app-route.js` 1348 行、`mini_window.go` 835 行、`questlog.go` 1161 行、`phone_board.go` 1005 行（`phone.go` 已拆成 7 个文件）——全量回写会截断（历史上把 850 行 md 写成 367 行且无备份）。
3. **改 `tasks-selected.json` 前先 `Stop-Process TarkovLocalMap`**。常驻进程内存里拿着旧状态，下一拍会覆盖回去。
4. **别整目录 `gofmt`**。根目录 `.go` 不是全量格式化后的状态，这是既有状态，整目录格式化会造出巨大 diff（`docs/releases/v1.0.0.md` 明写）。
5. **新增 embed 文件要同步改 `main.go` 顶部 `//go:embed` 行**，否则编译报错。
6. **数据文件两种键名**：`yx-markers.json` 里是 `factory`/`sandbox`，程序 id 是 `factory4_day`/`factory4_night`/`sandbox_high`。查表必须走 `poiRowsOf(name, mid)`（带 fallback）——**只在精确键取不到时才回落**，`loot.json` 两种键都有，无条件回落会叠着画两遍。
7. **写交付物**：功能细节进对应 `docs/history-*.md`（顶部追加一节），`AGENTS.md` 只在「当前规则真的变了」时改，`CHANGELOG.md` 加索引行 + `docs/releases/` 加摘要。

---

## 九、上手 30 分钟路径

```
1. 读 本文 §二（跑起来）→ 跑一次 .\build.ps1 -SkipDeploy，确认 go vet / go test 绿
2. 读 本文 §三（代码地图）→ 打开 `web/app.js` 只看 6 个关键函数：
   centerViewOn / mergeNearSteps / stepNode / revealTaskCard / poiRowsOf / placeArrow
3. 读 AGENTS.md 的「任务点位渲染契约」+「任务物品与藏身处」两节（这两节最容易踩）
4. 起程序（启动地图.vbs），打开 http://127.0.0.1:8787/
   → 手选一张图（bigmap 海关 / woods 森林，任务点最多），确认圆圈和连线/箭头都在
5. 想看真机效果：`POST http://127.0.0.1:8787/mini-window/toggle` 开小地图
   （状态查询用 `/mini/state`，**不是** `/mini-window/state`，那是 404）
6. 想改数据不重启：直接改根目录图层 JSON，浏览器刷新即生效（磁盘优先、embed 兜底）
```

---

## 十、六种常见改动的标准流程

每一种都是「改 → 验 → 出包」三步，别跳。

### A. 改前端行为（`web/app.js` / `web/app.css` / `web/*.html`）

```
1. grep -n '<函数名或元素 id>' web/app.js        # 定位，别整文件读（4748 行；其它三段 web/app-route.js、web/app-mini.js、web/app-panels.js）
2. 定点 edit
3. powershell -NoProfile -ExecutionPolicy Bypass -File .\build.ps1 -Bump patch
4. 起程序 → 打开 127.0.0.1:8787 → 在 Console 里确认新函数/新元素真的存在
   （只改磁盘上的 web/app.js 不生效：服务端读的是 embed 副本）
```

### B. 改图层数据（`*.json`）

```
1. 停进程（Stop-Process TarkovLocalMap）——运行态文件会被内存状态覆盖回去
2. 改 JSON
3. 直接刷新浏览器（图层 JSON 磁盘优先，不用重新出包）
4. 数出来对得上再收工（点位 682、圆圈数、任务数…）
```

### C. 改 Go 逻辑

```
1. .\.build\go\bin\go.exe vet . ; .\.build\go\bin\go.exe test ./...
2. 补/改对应 *_test.go（37 个测试文件、186 个 Test 函数）
3. .\build.ps1 -Bump patch 出包（自检会验 Subsystem=2 与 FileVersion）
4. 看 app.log 最后几行确认起来了
```

### D. 重新生成点位/坐标数据

```
1. 确认 task-steps.json / yx-taskpoints.json 在磁盘上（生成器输入，已不嵌二进制）
2. python tools/convert-yx-taskpoints.py   （world 中转 → maps.json 标定）
3. python tools/gen_point_merge.py          （两源合并，输出必须用 OUT_ALIAS 展开）
4. 核对点数与 per-map 分布（改前 682，跨源配对只应动那 3 处覆盖型目标）
```

### E. 加一个新端点

```
1. 写进对应的 routes_*.go（薄层：校验参数 + 序列化）
2. 在 handler() 里注册（main.go）
3. 补进 AGENTS.md 的端点分组表
4. 用 curl / Invoke-RestMethod 打一发，确认回包形状
```

### F. 改小地图

```
1. 先读 AGENTS.md §小地图窗口 + 本文 §六.3
2. 透明/分层相关：只剩一条合成路径，miniNativeComposite 开关 v1.2.90 起已整个删掉，别再加回来
3. 居中相关：只走 centerViewOn(u,v,zMin)，别再写第二份公式
4. 验证要真机：POST /mini-window/toggle 开窗，用像素采样确认不闪、不白屏
```

---

## 十一、这份文档怎么维护

- 事实基线（§七）会过期：**每次接手先重跑一遍验证命令**，把实测值改掉，别把旧数字当结论传下去。
- 规则变化（不是过程）写进 `AGENTS.md`；过程与根因写进 `docs/history-*.md`；一版一句写进 `CHANGELOG.md` + `docs/releases/v*.md`。
- 本文只写「接手需要知道什么」，不写「这次改了哪几行」——那是 release 摘要的活。
