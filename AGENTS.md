# 塔科夫本地地图 · 项目笔记

工作区：`D:\AI\02-开发项目\tarkov-map`（Go + WebView2 + 静态页面）
当前版本：**v1.3.22**（`version.go` appVersion / `versioninfo.json` / `rsrc_windows_amd64.syso` 由 `build.ps1` 统一维护，不要手改单个文件）

## 目录（找东西从这里进）

本文件只放**当前有效**的规则、架构结论与红线。历史版本记录全部拆到 `docs/`，按主题分文件，逐层可回溯。

| 我想找… | 去哪个文件 |
| --- | --- |
| **第一次接手 / 给别的 agent 看全局** | `docs/HANDOFF-项目总览.md`（跑起来、代码地图、六个静默坏区、当前状态与欠账） |
| 小地图窗口/透明/拖动/攻略图卡片的历次改动 | `docs/history/history-mini-window.md` |
| 更早的小地图透明化（v1.1.54~v1.1.61） | `docs/history/v1.1.54-61-mini-history.md` |
| 任务识别、点位合并、悬停显示、日志交任务 | `docs/history/history-tasks.md` |
| 日志增量解析、水线语义、六处静默失败 | `docs/history/questlog-history.md` |
| 物品需求、藏身处、FIR 标记 | `docs/history/history-items.md` |
| 语音导航 | `docs/history/voice-nav-history.md` |
| 手机行动面板（本局 / 任务 / 拿到、抓图 OCR、adb 推面板） | `docs/history/history-phone-panel.md` |
| 健身房 QTE 自动点击（条带读取、预测、模拟左键） | `docs/history/history-gym.md` |
| 工作区瘦身、目录清理、黑框干扰 | `docs/history/history-workspace.md` |
| 闪窗（cmd 黑框）定位与消除 | `docs/history/v1.0.9-console-black-frame.md` |
| 任务步骤连线交接单（**已全部实现，仅作历史**） | `docs/HANDOFF-任务步骤连线.md` |
| 底图留白为什么不动它（试过按轴拉满，实测证伪） | `docs/history/v1.2.62-svg-normalize-abandoned.md` |
| 官方底图按楼层拆组，为什么要切层、后缀怎么写、覆盖率判据 | `docs/history/history-maps-official.md` |
| 用户可见的版本说明 | `CHANGELOG.md` |
| **git 历史为什么是断的、能不能补** | `docs/git-历史断层.md`（v1.1.0→v1.2.84 无提交、无源码快照；一版一提交的规矩） |

**新版本迭代时**：功能细节写进 `docs/history/` 下对应的主题文件（在文件顶部追加一节），
`AGENTS.md` 只在「当前规则真的变了」时才改，且只改规则、不记过程。

## 分层架构与依赖铁律

根包只剩 `main.go` / `embed.go` / `version.go` 三个极薄的装配文件，其余全部按 L0~L4 进了 `internal/`。
**依赖方向单向：只许高层 import 低层，永不反向。**

| 层 | 子包 | 允许 import 的 internal 子包 |
| --- | --- | --- |
| L0 基础设施 | `assets`、`fsutil`、`security` | 无（只许 Go 标准库） |
| L0 基础设施 | `ocr` | `fsutil`（同层基础包） |
| L1 数据层 | `catalog` | `assets`、`fsutil`、`ocr` |
| L1 数据层 | `mapstate` | `fsutil` |
| L2 领域层 | `automation`、`updater` | `fsutil`、`mapstate` |
| L2 领域层 | `gym` | 仅标准库 |
| L2 领域层 | `peek` | `fsutil`、`ocr`、`catalog` |
| L2 领域层 | `quest` | `assets`、`fsutil`、`ocr`、`mapstate`、`automation`（唯一一条合法同层边） |
| L3 平台层 | `phone`、`winos` | L0–L2 全部：`assets`、`fsutil`、`ocr`、`security`、`catalog`、`mapstate`、`automation`、`updater`、`gym`、`peek`、`quest` |
| L4 装配层 | `server` | L0–L3 全部（上面十一个 + `phone`、`winos`） |

`catalog` 的白名单要 `ocr`：它的匹配引擎（`match.go` 的 `LabelSegments` / `MatchSplitLabel`）直接拿
`ocr.Row` / `ocr.Word` 当入参类型，而 `ocr` 是 L0，所以这条边仍是「只许 L0」。

三条红线（`arch_import_test.go` 机械校验，不靠 review 记忆）：

1. **零反向依赖根包**：`internal/` 下任何 `.go`（**含 `*_test.go`**）都不许 import `"tarkovmap"`。
2. **白名单**：每个子包只许 import 标准库、第三方包、以及上表列出的子包；上表之外的新子包必须补登记，
   否则直接报错（不静默放行）。
3. **无环**：`internal/*` 依赖图必须是有向无环图，DFS 检出任何环即失败。

门禁 `TestArchImportHierarchy`（正控：真实仓库 14 个子包全部合规、无环）+ `TestArchImportRulesCatchViolations`
（负控：`server -> tarkovmap`、`assets -> mapstate`、`automation -> quest`、`mapstate -> server`、环 `a -> b -> a`
五组违规必须被拦下并点出包名）。**扫描直接走文件系统，不看当前构建标签** ——
`//go:build windows` / `!windows` 与 `*_test.go` 都在视野里，`go list` 会漏掉这一半。
新增 endpoint 或新包后跑 `go test -count=1 -run TestArchImport .`（`D:\AI\04-开发环境\Go\bin\go.exe`）。

## 构建与部署（唯一正解）

```powershell
# 只编译（调试用，产物 tarkovmap.exe）
$env:GOPROXY="off"
D:\AI\04-开发环境\Go\bin\go.exe build -o tarkovmap.exe . ; D:\AI\04-开发环境\Go\bin\go.exe vet ./... ; D:\AI\04-开发环境\Go\bin\go.exe test ./...

# 正式出包（自动 bump 版本、生成 syso、停旧进程、起新进程）
& powershell -NoProfile -ExecutionPolicy Bypass -File .\build.ps1 -Bump patch
```

坑：
- `& .\build.ps1` 直接调用会被执行策略拒（SecurityError），必须 `powershell -NoProfile -ExecutionPolicy Bypass -File`。
- build.ps1 报「警告：进程没起来，看 app.log」，通常是有手工起的 `tarkovmap.exe` 占着 `127.0.0.1:8787` —— 先 `Stop-Process` 掉它。**部署后用 `TarkovLocalMap.exe`，不要再用 `tarkovmap.exe`。**
- 重启用 `POST http://127.0.0.1:8787/mini-window/toggle` 重开小地图；`/mini/state`（不是 `/mini-window/state`，那是 404）。
- 本机没有 `pwsh` 这个可执行名，脚本一律用 `powershell`。

## 扫任务链路

`internal/quest/taskscan.go`：`scanShot` → `matchRowTasks`（按行带分组，scale 1.0 / 2.0 取行多者）→ `matchTasks` → `bestNameIn`。
匹配规则：包含关系 + 编辑距离，容差 `tolerance(name)` = <4字 0 / <6字 1 / <10字 2 / 其余 3。

v1.0.4 修掉的三条**静默丢行**：
1. OCR 把连字符 `-` 认成汉字「一」（`湿活 - 1` → `湿活一1`，多一字 → 容差 0 → 整行丢）。`dropFakeDashes` 去掉「紧跟数字的一/—/–/－」再比。
2. 编号整个被吃掉（`惩罚者 - 1` → `惩罚者`），库里没有无编号名字 → 落进 unknown。`bestNameIn` 第二遍兜底：按 `stripDigits` 同名找候选，取 `taskLevelByName` 等级最低那段。
3. `bestNameIn` 同距时先到先得，无编号短名字抢走带编号的行 → 改成同距挑**更长**的名字。

`internal/quest/tasksync.go`：`pickTaskIDs` 只返回 **1 个** id（active 优先 → 未完成里等级最低 → 否则最低），杜绝「新起点」25/30/35/40 四段同时挂进行中。
`web/app-tasks.js`：`pickTaskByName` 同规则；`pruneMissingTasks` 在本轮 `page>=3 && matches>=8` 时才把没再出现的取消勾选（防掉页误删）。
`internal/quest/taskscan_all.go`：每页滚 5 格；连续两页名字集合不变 → `finish("翻页没反应：把鼠标停到游戏里任务列表那一列上再点「全扫」")`。

## 验证手段

- 截图回放：`internal/quest/taskscan_live_test.go` 的 `TestScanRealShots`，环境变量 `TARKOV_SHOT_DIR`（**必须显式设置**，
  没设或目录里没匹配图就 `t.Skip`）、`TARKOV_SHOT_GLOB`。
  `filepath.Glob` 里 `[` 必须配对，写 `[00-2*.png` 会 `syntax error in pattern`；用 `2026-11-30*00-2[78]*.png` 这种。
  `D:\AI\04-开发环境\Go\bin\go.exe test -run TestScanRealShots -v ./...`，末尾打「合计：命中 N 次 / 去重后 M 个任务」；
  合计命中 0 条直接失败（OCR 跑通却一条没认出来 = 匹配链路坏了，不许绿灯）。
- 单页 OCR 复核：`ocr.ps1`（Windows.Media.Ocr），`$env:OCR_IMAGE=<png 绝对路径>; $env:OCR_SCALE="1.0"; & powershell -NoProfile -ExecutionPolicy Bypass -File .\ocr.ps1`，输出 `---TEXT---` / `---ROWS---`（`x\ty\tw\th\ttext`，坐标已按 Scale 除回原图）。
- 窗口像素验证：PowerShell `System.Drawing` `CopyFromScreen` + `GetPixel`，连拍多帧比 `distinct`。
- 「抓一张」识别回归：`$env:TARKOV_PHONE_SHOT='<装备界面 png>'; D:\AI\04-开发环境\Go\bin\go.exe test -run TestPhoneScanRealShot -v ./internal/phone`。
  **必须走 `ocrRowsMulti`**（1.0 + 2.0 两档合并），单跑 1.0 与手机上看到的不是同一套结果。
  基线：`2026-12-05[17-08]…_7.01 (0).png` → 98 行 / 命中 23 件 / 六次连跑一致。改匹配器先跑这条，
  数字变小说明丢件、变大要逐条核（`phoneLootRow.Text` 会带出认的那行原文）。
  未设 `TARKOV_PHONE_SHOT` 就 `t.Skip`（不再自动回落截图目录）；跑起来时先断「连续两遍行数/件数/名字序列一致」，
  再断命中件数 > 0，基线图另断 98/23。
- **前端契约静态检查**：`python tools/contract_check.py`（全 PASS 退出 0，不用起 exe）。
  它按 `web/app-state.js → web/app.js → web/app-layers.js → web/app-extracts.js → web/app-tasks.js → web/app-overlay.js → web/app-route.js → web/app-mini.js → web/app-panels.js → web/app-tools.js` 的加载顺序拼成一份再断言：
  `mergeNearSteps` 三处调用、`layoutPlaceLabel`/`centerViewOn` 各自唯一、`revealTaskCard` 不挂
  `pointerdown`、`/tasks-selected` 同时发 ids+done、`EXIT_SHORT_NAMES`、`.qpin/.exit/.kdoor` 的
  `scale(var(--inv,1))`、面板不自己滚、`web/phone.html` 只走 `__back()`，以及脚本加载顺序与
  `window.TarkovState` 分域声明。**改前端后先跑它再出包。**

## 前端脚本加载与状态约定

- `web/index.html` 的 `<script src>` 按三层顺序加载，且一律不写 `async` / `defer`：
  1. 基础壳层：`qr.js` → `ui-shell.js` → `app-state.js`
  2. 核心主流程：`app.js` → `app-layers.js` → `app-extracts.js` → `app-tasks.js` → `app-overlay.js` → `app-route.js` → `app-mini.js` → `app-panels.js` → `app-tools.js`
  3. 独立弹窗：`items-ui.js` → `task-tree.js`
- `web/app-tasks.js` 承载任务面板/集合/同步、任务总览与剧情章节、任务扫描与日志同步；
  `web/app-overlay.js` 承载测距、指引线、本局轨迹与最近撤离点域。二者都只保留全局函数名与变量绑定，
  供 `app.js` / `app-route.js` / `app-panels.js` / `task-tree.js` 调用。
- `web/app-state.js` 定义受控分域状态容器 `window.TarkovState`，固定六个分域：
  `map`（地图/视口）、`position`（位置与截图时间）、`layers`（图层与点位数据）、
  `tasks`（任务/剧情进度与同步状态）、`route`（路线）、`mini`（小地图模式与跟随）。
  只通过 `TarkovState.patch(domain, partial)` 合并更新、`TarkovState.snapshot()` 取浅拷贝快照；
  `web/app.js` 的 `syncTarkovState()` 把全局变量引用同步进去。
- 新增前端脚本必须同时登记 `web/index.html` 对应层与 `tools/contract_check.py` 的
  `expected_scripts` / `JS_PARTS`（加载顺序列表，`app-state.js` 始终排在 `JS_PARTS` 最前），
  否则契约检查会失败。

## 任务点位渲染契约（v1.2.43 起）

- **图上只有一种点位**：`#tasksteps` 的汉字圆圈。`#questPins` 恒空 —— 数字角标已取消
  （`taskNumber()` 删掉了；任务面板里的序号是「这张图上第几个任务」，换图就变，不能当定位标识）。
  `renderQuestMarks()` 只往 `#quests` 画区域框，且满足两条才画：当前楼层的要
  `!coveredByStep()` 且 `zoneAreaBig()`（宽或高 > `QUEST_AREA_MIN_PX = 16` 屏幕像素）；
  别的楼层按 `zoneFloorKey` 分组、每层只留 `zoneArea` 最大的一个，虚线。
  597 个 zone 里一半长边只有 2~9 px，画出小框就是把「第二种标记」造回来。
- **点位数据的图名不能折叠**：`tools/gen_point_merge.py` 的 `MAP_ALIAS` 在生成期把
  `factory4_day`/`factory4_night`/`sandbox_high` 折成 `factory`/`sandbox`，**输出必须用
  `OUT_ALIAS` 展开回真实 map id**。否则前端 `poiData.tasksteps[mapID]` 取到空数组，
  那三张图一个圆圈都不画（v1.2.41 前就是这样，静默了整整一版）。统计段要用合并后的
  `maps` 计数，不是 `out_maps`，否则点数会被数两遍。
- **数据坐标系**：`yx-taskpoints.json` 必须走 world 中转生成（`tools/convert-yx-taskpoints.py`，
  用 `locator` 反解 → `maps.json` 标定），**不许**直接 `u = x / floor.width`。后者只有森林碰巧对
  （两张底图都是 2800×2800），其余 11 张图偏 3%~10%。同理 `yx-markers.json` 走的是同一条正确管线。
- **一个位置一个圈**：`mergeNearSteps()`（同任务 + 同步骤号 + ≤8‰）在三个地方必须同时用 ——
  `renderDots('tasksteps')`、`countLayer('tasksteps')`、`taskShotsOnMap()`。漏一处就会出现
  「左边写 16 个、图上只有 7 个」。**不许跨任务合并**，不同任务挨着是真实地形重叠。
  `countLayer` 里还要按 `u.toFixed(3)+','+v.toFixed(3)` 再折一次 —— `renderDots` 会把不同任务
  落在同一格的合画成一个圈，不折就 81 对 78。
- **跨源配对有一条覆盖判据（v1.2.61 起）**：`tools/gen_point_merge.py` 的 `pair_sources()`
  除了「80‰ 内 + 描述相似」，还允许「一方的点落在另一方的区域多边形里 + 描述 sim≥0.999」，
  不看距离。**这条是给「覆盖整张图的大目标」用的**：徒步旅行 / 长路漫漫 / 这是什么梗？
  这类目标两边多边形几乎一样大、只是中心偏了 100~200‰，纯半径判据会判「不是同一处」，
  于是同一句话在图上留下**两个圈、两个框**（「徒步旅行」双框双点位现象）。
  别改成「同任务只留一份」：幽闭恐惧症我们 4 个点她 1 个、这是什么梗？我们 14 个她 7 个，
  整任务取一份是丢信息。全库实测这类「一方点落进另一方框」的只有 3 处，改完 684 → 682 点。
- **底图四周的留白不许「拉满」**（v1.2.62 试过、v1.2.63 回滚，详见 `docs/history/v1.2.62-svg-normalize-abandoned.md`）：
  底图内容确实没铺满自己的 viewBox（森林 94.29%×98.64%、海关 95.58%×93.06%、储备站 98.25%×90.93%），
  看着像「地形被缩小、点位因此偏移」，但把内容按轴 scale 到铺满之后，**任务区块压在地形上的比例反而下降**
  （海关 98.17%→96.63%、森林 99.94%→98.51%、储备站 100%→98.71%）。区块来自游戏 zone 数据、与底图是两个
  独立产物，这个比例是唯一有判别力的判据。留白的真实含义是「这幅美术稿画得比 bounds 小」，强行放大会把地形
  从它该在的位置推出去。**别再用留白量或与官方 SVG 的 IoU 当判据**：我们的底图是简化重绘（森林 25 个
  `<path>`、官方 481 个；海关 146 对 506），坐标系相同但画法不同，IoU 会给出反向结论。
  实验室三层（`Lab-First/Second/Underground`）的 A..F 完全相同、共用一个 uv 坐标系，任何按图拉伸都会破层间对齐。
  要重做先跑 `_probe/official-svg/zonefit.html`（区块覆盖率）与 `zent.html`（区块质心到地形距离），不许下降。
- **带 `--inv` 的标记要同构**：`web/app.css` 里 `.qpin` / `.exit` / `.kdoor` 三者都必须写
  `translate(-50%,-50%) scale(var(--inv,1))`。少写 `scale` 就会随地图放大变成巨圆。
- **静态资源改完必须重新出包**：`web/app.js` / `web/app.css` / `web/index.html` 都是 `//go:embed web/*`
  （`embed.go` 顶部那组 `//go:embed` 清单），服务端只读 embed、不读磁盘，浏览器强刷也没用。判断新脚本有没有真的加载，
  看页面里某个新函数存不存在，别只看「刷新后好像变了」（本机没有 `node`，不能 `node --check`）。

## 地名文字层（v1.2.53 起）

图上直接写出的地名（新加油站 / 宿舍区 / 4S店 / 警察局…）来自 `yx-markers.json` 里
`c === '地图标注'` 的那批点位，**不是**底图 SVG —— 底图的 `<text>` 全是「101 / wc」这种房间号。

- **字号恒定靠三层换算**：`local --(1/z)--> viewBox --(z/per)--> 屏幕`，所以 1 local 单位 =
  `1/per` 屏幕像素。写「屏幕多少像素」进 viewBox 时都要乘 `per`，再用 `scale(1/view.z)` 抵消缩放。
  照 `PLACE_LABEL_PX = 11` 那套抄，别自己写 `font-size = 11 / view.z`。
- **摆位只有 `layoutPlaceLabel(t, side)` 一处**：`updatePlaceLabels()`（跟随缩放）和
  `declutterPlaceLabels()`（挑方向）都调它。两处各写一份 x/y 必然对不上（踩过：只改
  `dataset.side` 不重算坐标，换侧看似生效实则字还在右侧）。
- **撞了换侧，不许隐藏**：`PLACE_SIDES = ['r','l','b','t','rb','lb','rt','lt']` 八个方向取
  重叠面积最小的那个。曾经写成「八个方向都撞就 `display:none`」，结果街区西侧「博物馆 /
  调解室 / 金融办公室」永远不显示 —— 那片楼宇密集、任务圈十几个，任何方向都躲不开。
  **地名消失比轻微压字更糟。**
- **同名只折「几乎重合」的**：阈值 `DUP_PX = 26` 屏幕像素。数据里破冰船同层「轮机舱」4 条、
  实验室「绿旋/蓝旋」各 3 条坐标完全一样，要折；但街区 3 家「药店」、4 家「超市」、
  海岸线 2 处「蓝铁皮工地」是真实不同位置，**70px 会把它们一起折掉**（第一版就是这么错的）。
- **`.hide-label` / `.overlap` / `.dup` 三条 CSS 各自独立**，别用内联 `style.display`：
  内联会压掉 `#yxpoi.hide-label text.plabel{display:none}`，表现为关掉再打开后一部分字回不来。
- **`<title>` 不能放进 `<text>` 里**：`textContent` 会把两者拼起来（读出「Scav地堡Scav地堡」），
  去重叠排序按 `textContent.length` 也全错。悬停提示挂在圆圈上。
- **`yx-markers.json` 的键与程序 id 不一致**：文件里是 `factory` / `sandbox`，程序是
  `factory4_day` / `factory4_night` / `sandbox_high`。查表必须走 `poiRowsOf(name, mid)`
  （带 `POI_MAP_FALLBACK`），**只在精确键取不到时才回落** —— `loot.json` 两种键都有，
  无条件回落会把两份数据叠着画两遍。这与「点位数据的图名不能折叠」是同一类 bug 的第二次出现。

## 小地图窗口（当前架构）

- 现状（v1.3.2 起）：**标准 windowed WebView2 + DirectComposition 视觉托管逐像素真透明** —— `Composition: true` + `PutDefaultBackgroundColor(A=0)` + 环境变量 `WEBVIEW2_DEFAULT_BACKGROUND_COLOR=0x00000000`，透明度在合成层逐像素生效：底板/建筑填充随 `--panel-alpha` / `--fill-alpha` 透明到 0%（直接看见游戏画面），而墙/路 `stroke`、房间号/地名 `<text>`、任务圈、红箭头与标题栏/底栏 **恒 100% 不透明**；v1.3.1 的整窗 `LWA_ALPHA` 淡化方案已彻底撤回（整窗乘 alpha 会把墙线一起冲淡）。
- **Fixed Version 绕过 #5752 白底回归**：`third_party/go-webview2` 新增 `BrowserPath` 透传给 `CreateCoreWebView2EnvironmentWithOptions`，小地图优先加载程序目录下的微软官方 `webview2-runtime/`（133.0.3065.92 Fixed Version），目录不存在才回落系统 Evergreen（158 上 `PutDefaultBackgroundColor(A=0)` 不生效、页面是白底）；`webview2-runtime/` 已被 `.gitignore` 忽略、不进仓库。没有抓帧链路（`mini_backdrop.go`、`WDA_EXCLUDEFROMCAPTURE` 早已整文件移除）= **0% 抓帧 CPU**，录屏/串流里小地图**可见**；历史上两绘制源互相覆盖的闪帧（`PrintWindow → UpdateLayeredWindow` 每 160ms 推一帧 vs WebView2 自己的 DirectComposition）随那条链路一起消失，**别再把它加回来**。
- `third_party\go-webview2\webview.go`：小地图不再要求 `Frameless` / `WS_POPUP` 无框，窗口按标准 windowed 创建；层级与点击穿透只由 `internal/winos/mini_window.go` 的样式位控制（`initLayered` 挂子类化 + 常驻 LAYERED，`applyMiniWindowState` 只切 `WS_EX_TRANSPARENT`）。
- 透明与热区：`miniOpacityMin = 0.0`（滑块 `min="0"`，底板/填充可拖到全透明），页面**取消双重乘透明**；`effectiveMiniAlpha` 只负责热区提亮 —— 穿透模式把顶部标题条/底栏热区提到 **95%**（不干扰游戏准星），非穿透模式悬停提亮，拖动滑块后 **1.5s 内保持实时透明预览**；全程 **零截屏**，录屏可见。
- **「居中到某个点」只许走 `centerViewOn(u, v, zMin)`（v1.2.71）**：`u/v` 是相对**底图内容**的比例，
  系数必须是 `mapEl.offsetWidth/offsetHeight`，中心才是 `screenEl.clientWidth/Height`。
  以前 `centerOnArrow` 拿视口尺寸当系数，横向碰巧相等（`#map` 宽 100%）所以看不出来，
  纵向按 `v*(h-mh)*z` 线性放大 —— 小地图放大后跟踪不居中的根因即在于此，
  放大 7 倍时箭头偏出 1900px。`gotoZone` / `applyPointFocus` 原本各写一份同样的公式，现已全部收口，
  **别再写第二份**。整图状态（`miniAutoFit`）走 `miniFit()`，它一直是对的，所以症状只在放大后出现。

## 端点表

**全部 57 个唯一路由**（实测：41 条无方法限定 + 13 条 `POST /xxx` + 3 条 `GET /xxx`），按文件分组，新增端点请补进对应分组，
别只写在代码里。另 `internal/server/routes_items.go` 的 `serveImageDir` 用变量前缀挂了 `/item-icons/`、`/guide-images/`
两个外部图片目录，算上它们共 **59**。

**任务 / 数据（`internal/server/routes_task.go`）**
`/`（静态资源，`noCache` 包裹）、`/tasks.json`、`/keys.json`、`/tasks-selected`（GET/POST，**POST 只覆盖带过来的字段**）、
`/close-prereqs`、`/scan-tasks`（POST，只扫最新一张）、`/scan-tasks-all`（GET 状态 / POST 开始）、
`/task-points`、`/task-needs`、`/task-fir`、`/hideout-levels`、`/item-needs`、
`/quest-events`（列日志里的任务事件；`?apply=1` 落盘，回包含 `added` / `failed` / **`accepted`**）

**地图 / 定位（`internal/server/routes_map.go`）**
`/position`、`/route`、`/route-want`、`/manual-map`、`/manual-floor`、`/mini`

**健身房小游戏（`internal/server/routes_gym.go`）**
`GET /gym/status`、`POST /gym/start`、`POST /gym/stop`

**系统（`internal/server/routes_system.go` / `internal/server/diagnose.go`）**
`/app-version`、`/quit`、`/topmost`、`/layers`、`/autoshot`、`/autoshot/test`、`/shotclean`、`/shotclean/run`、
`/update-data`、`/update-status`、`/open-external`（只允许 http/https，窗口模式下打开外链）、`/open-screenshots`、
`/peek`（POST，光标处取价；这个是**不弹浮层**的 HTTP 版，热键版走 `peekInteractive`）、
`/diagnose`（**GET**，桌面/回环独有，`security.DesktopOnlyHandler` 保护：输出 7 项运行诊断
+ 脱敏纯文本报告，用户名/主目录/盘符路径/长十六进制令牌全部打码）、
`/data-sources`（**GET**，桌面/回环独有，返回 21 项核心数据文件当前生效来源 disk/embed、版本与校验值，
只有文件名与元数据、不含本机绝对路径；清单在 `internal/assets/store.go` 的 `coreAssetNames`）

**画面（`internal/server/routes_gamma.go`）**
`/gamma`、`/gamma/apply`、`/gamma/reset`、`/hotkeys`（GET 列表 / POST 改键与总开关，实现在 `internal/winos/hotkeys.go`）。
旧的 `POST /gamma/hotkey` 已删（与 `/hotkeys` 的 `enable` 写同一个值）。`/hotkeys` 的 POST 回包**必须带 `enabled`**，
否则前端 `Object.assign` 后勾选框按旧值弹回，表现为「点了没反应」。

**小地图 / 手机 / 语音（`internal/server/config.go` 与 `main.go`）**
- `internal/server/config.go` 只注册：`/`（静态资源兜底）、`/mini/state`（**不是** `/mini-window/state`，那是 404）、`/voice/`（磁盘优先、embed 兜底的 `.ogg` 语音包）。
- `main.go` 注册桌面独有路由：`/mini-window/toggle`、`/mini-window/reset-position`、`/mini-window/nudge`、`/mini/backdrop`、`/mini/backdrop.jpg`、`/mobile-links`（以及挂接 `desktop.Handle("/", app)`）。
查 `Handle` 调用时必须同时扫根目录 `*.go` 与 `internal\server\*.go`。

**手机行动面板（`internal/server/routes_phone.go`）**
`/phone/`（页面，含 `/phone/manifest.webmanifest`）、`/phone`（302 到带斜杠那个）、
`/phone/board`（3 秒缓存，`?map=` 可指定）、`/phone/snap`（POST，抓图 OCR，**这是唯一抓图入口**；
旧的 `GET /phone/scan` 已删，它只回上次抓图缓存、没人调）、
`/phone/loot`（GET/POST，`add|del|clear|pack|unpack`）、`/phone/find?q=`、`/phone/open`（POST，adb 推到手机）、
`/phone/map`（**GET/HEAD**，手机局域网白名单内的纯只读实时地图数据：`no-store`、无本机路径、
无 `Folder`/`Logs` 字段，`POST` 回 405、跨站 `GET` 回 403）

**返回栈契约**：页面只暴露 `window.__back()`（true=已处理 / false=到底了），层级顺序写在 `web/phone.html` 的 `backLayer()`（放大图 → 任务详情 → 非本局 tab）。APK 的 `onBackPressed` 只负责转发，`'nojs'` 表示页面没这个函数（旧 exe）→ 退 WebView 历史。加新层只改 `backLayer()`。

核对命令（**旧的 `grep -o 'HandleFunc("/[^"]*"'` 只数得到 2 条 —— 大量路由是 `mux.Handle("/x", …)` 或 `mux.HandleFunc("POST /x", …)`，正则漏了 `Handle(` 与方法前缀**；也**别只扫根目录 `*.go`**，`/mini/state`、`/voice/`、`/diagnose`、`/data-sources`、`/gym/*` 的注册点都在 `internal\server\`）：

```powershell
Select-String -Path *.go, internal\server\*.go -Pattern 'Handle(?:Func)?\(\s*"([^"]*)"' -AllMatches |
  ForEach-Object { $_.Matches } | ForEach-Object { $_.Groups[1].Value } | Sort-Object -Unique
# 实测 57 条；另 internal/server/routes_items.go 的 serveImageDir 用变量前缀挂了 /item-icons/、/guide-images/（共 59）
```

## 截图清理与 HIPS 拦截（v1.2.75 起，改之前必读）

`internal/automation/cleaner.go` 先走 `os.Remove`；删不掉的**不静默吞掉**，改成算清单、写 `清理截图.bat` 到程序目录，
让用户双击一次（`internal/automation/cleaner_purge.go`）。

- **为什么必须这样**：火绒 6.0 把本程序的整条进程树关进「只许写自己 exe 所在目录」的笼子。
  实测（2026-12-06）从 `TarkovLocalMap.exe` 起的进程，下面**全部 Access is denied**：
  `os.Remove` / `os.Create` / `os.Truncate` / 跨盘 `os.Rename`、`cmd /c del`、
  `powershell -Command Remove-Item`、`robocopy /MOV`、`SHFileOperation`（回收站 r=120）、
  `ShellExecuteW("cmd.exe","/c",bat)`（r=2，被 hook 成「找不到文件」）、
  `explorer.exe bat`（进程起来但 bat 不执行）、`schtasks /Create`（写 `System32\Tasks` 被拦）。
  允许的只有写自己的 exe 目录及子目录。**别再找第四种「试试这个 API 能不能删」的死路**。
- **用户双击可行**：父进程是 `explorer.exe`，不在被管的树里，`del /f /q` 正常（实测 30 张一次清干净）。
  程序自己拉 explorer 也拦，只能由人点。
- **清单与脚本只能落 `exeFolder`**：写 `%LOCALAPPDATA%` / `%TEMP%` / `%ProgramData%` / `D:\` 全被拒。
  `helperDir()` 因此返回 `exeFolder`，其次 `os.Executable()` 的目录（测试二进制走这条），最后才是 TEMP。
  测试目录建在 `t.TempDir()` 会直接 Access is denied 假红。
- **`/shotclean` 回包多了 `blocked` / `pendingBat` / `pendingCount` / `pendingBytes`**。
  `blocked:true` 时前端必须把「双击 pendingBat」说出来 —— v1.2.74 之前这里把 `deleted:0`
  一律显示成「没有可删的」，等于把拦截伪装成「本来就没东西删」，白排查半天。
- **待清理状态要能自己消失**：`len(auto) <= cfg.Keep` 那条早退**必须调 `clearPendingPurge()`**，
  否则用户双击清完、自动截图降到 keep 以下，下一轮直接 return，页面永远挂假警报。
  正常删成功（`deleted > 0` 且无 blocked）也一样清。
- **`PendingBytes` 是待清理量，不进 `freed`**；`freed` 只记 `os.Remove` 真删掉的字节。

## 任务物品与藏身处（当前接口形状）

三个接口的形状**不一样**，混用会静默返回 0：

| 接口 | `hideout` 字段 | 用途 |
|---|---|---|
| `/item-needs` | **字符串数组** `["武器架 2 级 ×10", …]` | 物价页排序、详情 |
| `/task-needs?id=` | **对象** `{"武器架":[{"st","lv","qty"}]}` | 任务卡片 chip |
| `/task-fir?item=` | 不带 `item` 回元信息，带 `item` 回 `{fir,tasks}` | FIR 标记 |

规则：
- `items.json` 顶层 `hideout` 是 **物品 id → `{tot, src:[{st,lv,c}]}`**。同一物品在同一设施会占多个等级，那是**逐级累加，每一级都要列，别去重**；`tot` 恒等于 `sum(src[].c)`（对账用这个）。
- 藏身处等级过滤（`hideout-levels.json`）：**不存在或空对象 = 不过滤（全量）**；有内容时只留 `级 <= 已建`，**没列出的设施按 0 级算**。设施名从 `items.json` 反推（`hideoutStations()`，26 个），别写死。
- `appendNeed` 有 **8 条上限**，藏身处需求最多 12 条 —— 电价那种要用 `appendNeedAll()`，否则件数会被截短且**不报错**。
- **`#gearlist` 不许自己滚（v1.2.70）**：原来写 `max-height:260px; overflow:auto`，6 条就超、第 7 条被藏住，
  而 WebView2 的滚动条只有 4px 宽、颜色和面板底几乎一样 —— 用户看到的就是「显示不全」。
  现在整块跟着 `#side` 滚，与 `#taskcard` 同一条规矩：**一个面板只许有一个滚动条**。
  凡是 `overflow:auto` 都要先回答「用户凭什么知道这里能滚」，答不上就别设上限。
- **任务栏默认只铺「进行中」（v1.2.76）**：`active` 直接列出来，`ready`（未接取）/ `locked`（未解锁）/
  `finished`（已完成）三组走 `taskSection()` 折成小标题，各 25px。海关一次 40+ 可接、全图 90 条，
  全铺出来 `#tasklist` 高 **28476px**、把「本图要带什么」和攻略卡片推到几百行之外。
  搜索时传 `forceOpen` 自动展开，但**不许写回 `taskSecOpen`** —— 搜一次就把「默认收起」永久改成展开。
- **打开攻略卡片要把它滚进视野（v1.2.77 起，v1.2.82 才真正对齐）**：`#taskcard` 挂在 `#tasks` 最下面，
  点第一行任务的「攻略」时卡片在 2462px 处、侧栏视口 14~1313，用户看到的是「点了没反应」。
  `openTaskCard(task, reveal)` 只在**用户主动点**的三处传 true（点任务名、「攻略」按钮、前置任务 chip）；
  进度刷新 / `task-guides.json` 加载完的自动重渲染**不传**，不许把正在看别处的用户拉走。
  `revealTaskCard()` 的对齐规则：**装得下就对齐底部**（`c.bottom - s.bottom + 8`，整张露出来），
  **比视口还高才对齐顶部**（先看开头）。已经在视野里就一点不动。
  **三处必须记住的坑**：
  1. **不能只量一次** —— 卡片打开后高度会变两次（`/task-needs` 回来才插物品 chip、攻略图懒加载），
     实测第一帧 896px、稳定后 954px。用 `requestAnimationFrame` 追 1.5 秒 + `ResizeObserver` 兜底。
  2. **不能用「`scrollTop` 和我要的值不一样」当用户接管的判据** —— 按钮 click 后浏览器会把
     获得焦点的按钮滚进视野，那一跳会改掉对齐值，于是第一帧就自我取消（v1.2.79/1.2.80 都栽在这）。
     放手只认真正的用户输入事件：`wheel` / `touchstart` / `keydown`。
  3. **不许挂 `pointerdown`** —— 点「攻略」那次的 pointerdown 会冒泡到 `#side`，一挂上就把自己刚做的对齐取消掉；
     而且这几个监听必须延后一拍（`setTimeout(…, 0)`）再挂，避开同一次点击事件链。
- `itemNeeds.HouseRaw` 是结构化版、`Hideout` 是字符串版（物价页评分还在用），两个都要维护。
- 前端 `keepScore(id)` 读的是 `/item-needs` 的**字符串数组**，别照 `/task-needs` 的对象去遍历。

## 日志交任务 · 代次账本（当前规则）

`tasks-selected.json` 有三张可选的账本表（`omitempty`，老文件读到自动建）：
`{"sources":{"<taskId>":"manual|shot|log|prereq"},"gens":{...},"at":{"<taskId>":"YYYY-MM-DD HH:MM:SS"}}`

- **写入必须用 `markSourceForce`**，不能用 `markSource` —— 后者见「来源空的老数据」会保守跳过，每交一个老任务都留不下账。只让 `manual` / `shot` 不被覆盖。
- `quest-gen.json` 存 `{profile, gen, cutoff}`。`planQuestGen` 四个动作：`upgrade` / `reset`（抬 cutoff）/ `profile`（只补记档案、**不动 cutoff**）/ `sweep`（每轮跑，只做幂等复核、**不动 cutoff**）。**`sweep` 必须把 `plan.Cutoff = st.Cutoff` 一起赋上**，否则调用方拿到空串直接 return，表现为「启动后什么都没发生」。
- 日志里**读不到转生次数**，只有两个有效信号：档案 id 变了 = 换档；cutoff 抬了 = 这一代之前的结论作废。
- `dropStaleGen` 只摘 `log` / `prereq` 来源的：有代次看 `gens[id] < 当前代` 或 `at < cutoff`；没代次看 `at < cutoff`；`manual` / `shot` / 无来源一律保留。**`at < cutoff` 这条必须有**，因为换档/转生抬的是 cutoff，代次号只有手动升代才变。
- **日志事件的三种语义（v1.2.65 起，别再把 `description` 当详情跳过）**：模板字段
  `successMessageText` = 交任务成功（`type:12`）、`failMessageText` = 失败/超时（`type:11`）、
  **`description` = 接到任务（`type:10`）**。判据只有这个 l10n 字段名 —— JSON 里的 `"text"`
  三类都是 `"quest started"`，用它分类必然错。`questAccept` 只往「进行中」加、不碰 `done`，
  已存在就跳过（幂等）；`questStartupScan` **不把 accept 标 seen**，否则重启前接的任务永远补不进。
  实测基准：2026-12-06 13:50 那一局 1 条 success + **8 条 description**，改前 8 个全丢。
- **撤离点是点位、不是长文字（v1.2.67 起）**：`#extracts` 的每个标签是 `.exit.pin`
  （17px 高、圆角胶囊），全名只在 `title` 里。
  `.pin` 不参与 `placeExitLabel` 的贴边夹取、也不进 `deconflictExitLabels`（叠在一起是真实地形重叠）。
- **撤离点短名是人工表，不是算法（v1.2.69 起）**：`web/app-extracts.js` 的 `EXIT_SHORT_NAMES` 把
  `extracts.json` 全部 **132 个唯一出口名**逐条映射到 1~4 字（少数英文名 6~8 字）短名，
  表里没有的新名字才走 `exitShortFallback()`（去括号 → 去「通往/前往」→ ≤4 字原样 →
  否则取类型词 → 否则前 3 字）。
  **别再回到「取前两字 + 撞名加长」那套算法**：跑出来的「军事基 / 通往军 / 走私者的 / 老加 / 塔科」
  全是残词，玩家认不出等于没标签（v1.2.67 就是这个，被用户当场退回来）。
  中文出口名的结构是「引导词 + 主体 + 类型词」，该砍的是引导词与类型词，**主体不该被砍一半**。
  括号里的「（信号弹）/（合作撤离点）/（PMC）/（载具撤离点）」是条件或派系标注，一律不进短名
  （「信号弹」对撤离点几乎人人都要，写进去等于没写）。ZB-1011/1013/014/016 只写数字，`D-2` 整串保留。
  唯一一组合法同图同名是灯塔的「通往海岸线的路（PMC）」与「通往海岸线的路」—— 同一出口的
  PMC/Scav 双记录，坐标差 0.02‰，两条都叫「海岸线」是对的。
  **改短名不要靠重启 exe 试**（会反复弹窗打断用户）：改 `_probe/exit_short.json` 后跑
  `python _probe/exit_verify.py`（直接从 `web/app-extracts.js` 抠表、按图查撞名），
  `_probe/fix_short*.py` 再把表写回 `web/app-extracts.js`，最后一次性出包。
- `POST /tasks-selected` 要 **`ids` 和 `done` 一起发**：只发 `{ids:[...]}` 会把 done 清成 0（缺的字段被 `filterTaskIDs(nil)` 变成空数组）。
- 改 `tasks-selected.json` 前先 `Stop-Process`，常驻进程内存里拿着旧状态，下一拍会覆盖回去。

## 目录约定（v1.0.9 起）

根目录只放「会被编译进二进制」的资产和源码。其它东西各有归处：

| 东西 | 放哪 | 说明 |
|---|---|---|
| 交接入口 | `docs/` 顶层 | 只放 `HANDOFF-项目总览.md`、`HANDOFF-任务步骤连线.md`、`git-历史断层.md` 三份 |
| 主题历史 / 单版踩坑笔记 | `docs/history/` | `history-*.md`、`questlog-history.md`、`voice-nav-history.md`、`v*.md` |
| 一次性清理/调研/验收报告 | `docs/reports/` | 只读不改 |
| 版本摘要 | `docs/releases/v1.x/v*.md` | 一版一个文件；索引在根目录 `CHANGELOG.md` |
| 现场排查探针 | `_probe/` | 进程快照、闪窗日志、稳定性轮询；已 ignore |
| 一次性实验脚本 | 别留项目里 | `pt*.py` / `tmp_patch*.py` 这类用完就删 |
| 验证截图 | `docs/shots/` | 小地图透明/对齐的历史实拍，按需引用 |

`.build/gocache` 会长到 GB 级。清理时注意 GOCACHE / GOROOT **必须是 Windows 路径**，
MSYS 的 `/c/...` 形式 go.exe 不认（会报 `cannot find GOROOT directory`）：

```bash
export GOCACHE='D:\AI\02-开发项目\tarkov-map\.build\gocache'
export GOROOT='D:\AI\04-开发环境\Go'
go clean -cache
```

**别删根目录的磁盘 JSON**：`loadLayerFile` / `loadKeys` / `loadTasks` 都是
**磁盘优先、embed 兜底**（`internal/assets/store.go` 的 `loadLayerFile`），所以下面这些是**可热替换的覆盖层**，
删了会悄悄退回二进制里的旧数据：

- 图层：`doors.json`、`loot.json`、`caches.json`、`dolls.json`、`spawns.json`、`switches.json`、`transits.json`、
  `weapons.json`、`mapinfo.json`、`extracts.json`、`task-guides.json`、`quest-locale.json`、
  `yx-markers.json`、`yx-tree.json`、`yx-tasks.json`、
  `items.json`、`keys.json`、`tasks.json`（`registerTaskRoutes` 里 `serveJSONWithETag` 的白名单循环）
- **只给生成器用、已不嵌二进制**：`task-steps.json`、`yx-taskpoints.json`。运行期没有任何代码读它们
  （`git grep` 只有 `tools/gen_point_merge.py` 在读），v1.2.60 起从 `//go:embed` 和图层白名单里摘掉，
  省 302 KB。**磁盘上必须留着**，删了生成器就跑不了；但改它们不会影响 exe 行为。
- 运行态（程序自己读写）：`layers.json`、`tasks-selected.json`、`last-map.json`、
  `mini-window.json`、`gamma-state.json`、`hotkeys.json`、`url.txt`、`screenshots-folder.txt`、
  `shotclean.json`、`autoshot.json`、`phone-token.txt`、`phone-loot.json`、`shotmarks.json`

生成器（数据靠外部源，重生成而非手改）：`tools/gen-task-unlock.py`（商人好感门槛 →
`task-unlock.json`）、`tools/gen-extract-switchneed.py`（先说拉闸的出口 → `extract-switchneed.json`）、
`tools/check-task-unlock-ids.py`（核对 id 与任务库交集）、
`tools/wav2ogg.py`（`voice/*.wav` → Opus ogg 并回写 `pack.json` 的 `bytes`；`--replace` 删原 wav。
**必须 `-ar 24000`**，22.05 kHz 不被 libopus 接受、会静默输出 0 字节）。
