# 与 TarkovAtlas 的对比（2026-12-08）

对比对象：`github.com/zwhuang89725-rgb/tarkov-atlas`（Reddit/小红书那张帖子里的项目，
以及用户截图里那个「弄了个塔科夫地图工具」）。
本文件只做**能力事实对比**，不评价谁更好 —— 两边定位不同，取舍理由见最后一节。

## 一、技术形态

| | 我们（TarkovLocalMap） | TarkovAtlas |
| --- | --- | --- |
| 外壳 | Go + WebView2 原生窗口（单 exe，24 MB） | Electron（Node + Chromium，安装包约 110 MB） |
| 地图渲染 | 自绘 SVG 图层（`#mapsvg` + 我们自己的 `A..F` 标定） | Leaflet 1.9.4 + `L.CRS.Simple` + `L.Transformation` |
| 坐标 | `maps.json` 里每图 A..F 仿射 | 与 tarkov.dev 完全一致：`coordinateRotation` 先旋转再投影，`L.latLng(z,x)` |
| 数据来源 | `json.tarkov.dev` + eftarkov，编译进二进制/磁盘 JSON | `json.tarkov.dev` + `assets.tarkov.dev`，`build.py` 拉进 `data/` |
| 数据更新 | 磁盘 JSON 可热替换（`loadLayerFile` 磁盘优先、embed 兜底），重开即生效 | 重跑 `build.py` |
| 离线 | 全离线 | 全离线（拉过一次后） |
| 底图许可 | Shebuka / tarkov-dev-svg-maps，CC BY-NC-SA 4.0 —— **同样不可商用** | 同源，已写进 NOTICE.md |

## 二、我们领先的地方

| 能力 | 我们 | 对方 |
| --- | --- | --- |
| **小地图常驻窗口** | 有：无边框原生窗口、透明叠加、可拖动、可缩放跟随、`clickThrough` 穿透点击 | 无（只有主窗口） |
| 手机行动面板 | 有：`/phone/board` 本局 / 任务 / 拿到，`/phone/snap` 抓图 OCR，adb 推到手机 | 无 |
| 任务点位数据量 | `task-points.json` 682 点（两源合并去重），`yx-taskpoints` 世界坐标中转 | 用 tarkov.dev 单源 |
| 撤离点短名 | **132 个名字逐条人工映射**到 1~4 字（`EXIT_SHORT_NAMES`） | 未做，显示全名 |
| 点位渲染契约 | 图上只有一种点位（`#tasksteps` 汉字圆圈），区域框需 `zoneAreaBig()`，597 zone 里一半长边 2~9px 不画 | 未做这种裁剪 |
| 日志代次账本 | 有：`quest-gen.json` 的 `upgrade/reset/profile/sweep`，`dropStaleGen` 按代次 + cutoff 双判据 | 只有「重置任务进度」写时间断点 |
| 语音导航 | 有（`voice/` 目录 + `pack.json`） | 无 |
| 截图清理 | 有，且专门处理了火绒 HIPS 拦截（写 `清理截图.bat` 让用户双击） | 无此功能 |
| 包体积 | 24 MB | 约 110 MB（Electron 底座） |
| 启动开销 | 原生窗口，秒开 | Electron 冷启动 |

## 三、对方领先的地方

| 能力 | 对方 | 我们 |
| --- | --- | --- |
| **Kappa 任务单独计数** | 有（进度条里单独一栏） | **没有**（`app.js` / `index.html` 里 `kappa` 零命中） |
| **藏身处建造看板** | 26 设施 / 68 等级完整清单，逐级材料 + FIR，点「升级」进下一级，前置设施红字提示 | 只有「本任务需要什么藏身处材料」的**需求侧**（`items.json` 的 `hideout` 116 条），**没有建造看板**（`hideout-levels.json` 只有 15 条） |
| **物品用途页 / 愿望单** | 有（12-08 刚加） | 没有（关键词零命中） |
| **楼层自动识别** | 从 SVG 的 `data-layer` 属性识别（海关 5 层、街区 7 层、工厂 4 层、储备站 2 层） | 手工写在 `maps.json` 的 `Floors`，**且只有工厂/实验室/破冰船/迷宫有** |
| **切层保留地面作参照并压暗** | 有：`class="shadow"` + `data-keep-with-group`，切到二楼时地面留一层暗影当参照 | **没有**，我们直接 `display:none` |
| 任务详情完整度 | 逐条目标 + 数量、经验、物品奖励（带图标）、商人声望、技能、额外解锁、前置、需要钥匙 | 有基础（`/task-needs`、`/task-fir`、前置 chip），未做奖励图标 |
| 应用内攻略窗口 | 独立 1120×860 窗口，站内链接内跳、站外交浏览器、独立 cookie 分区 | 用系统浏览器打开（`/open-external`，只允许 http/https） |
| 自动更新 | 内置：SHA256 → 解压 → 退出后批处理替换 → 重启，绿点提示 | **没有**（`updater` 零命中） |
| 网页版 | 纯静态，`python -m http.server` 就能跑，手机/副屏可开 | 只能跑 exe（页面靠 Go embed 提供） |
| 地图数量表述 | 18 张（含 1.3 新增破冰船/感染实验室/感染工厂/终端/迷宫/中心区） | **13 个不同地图**（30 个 key 里大量是别名：实验室 7 个 key、迷宫 5 个、工厂 4 个） |

## 四、完全重合的部分

两边都做了、且思路一致：

- **截图自动定位**：都靠塔科夫把坐标写进截图文件名
  （`2026-08-04[19-19]_103.09, 23.61, -86.76_0.01132,-0.65048,0.00969,0.75938_10.26 (0).png`），
  都是「监视目录 → 解析文件名 → 换算坐标 → 平移视野、不改缩放」。
  我们这条在 `follow.go:11`（`判定只看文件名：有坐标的截图名里是 "x, y, z_四元数"`）。
  **区别**：他做成 Electron 的 `chokidar` 轮询，我们做成原生 `ReadDirectoryChangesW`。
- **任务进度读游戏推送日志**：都读
  `<安装目录>\Logs\log_<时间>_<版本>\..._push-notifications_000.log` 里的 `ChatMessageReceived`，
  都靠 `message.type` 10=接取 / 11=失败 / 12=完成，`templateId` 前 24 位 = 任务 ID。
  我们的判据更进一步：**不看 `"text"` 字段**（三类都是 `"quest started"`），只看 l10n 字段名
  `description` / `failMessageText` / `successMessageText` —— 这一点是我们的实现更硬
  （见 AGENTS.md「日志交任务 · 代次账本」，v1.2.65 实测 8 条 accept 曾经全丢）。
- **Gamma / 亮度 / 对比 + 全局热键**：都用 `SetDeviceGammaRamp`，有场景预设、F2~F6 全局热键、
  不动游戏文件。我们对 `gdi32` 直接调（`gamma.go`），他用 PowerShell 调。
- **只读游戏文件，不读内存、不注入**

## 五、两边都没做的

- **PvP / PvE 分流**：他明确写「日志不区分 PvP/PvE 档位」，需要按 `backend` 日志里的
  `gw-pvp` / `gw-pve` 域名自己分流。我们同样没有（`quest-gen.json` 只有 `profile/gen/cutoff`）。

## 六、取舍（为什么我们不照抄）

1. **不上 Electron**。我们的小地图是常驻叠加窗口、要透明、要 `clickThrough` 穿透，
   还要 160ms 级别推帧 —— Electron 做这个要么用 `BrowserWindow` 的 `setIgnoreMouseEvents`
   加 `transparent`（Windows 上透明 + 点击穿透经常打架），要么另起原生层。
   Go + WebView2 直接拿 `WS_EX_LAYERED` / `WS_POPUP` 就够（`mini_window.go` 的
   `miniNativeComposite`），而且 exe 24 MB vs 110 MB。
2. **不上 Leaflet**。`L.CRS.Simple` 那套坐标数学确实和 tarkov.dev 完全一致，但我们的页面
   是自绘 SVG，点位、区域框、地名、撤离点胶囊都在同一套 `viewBox` 里按 `--inv` 反向缩放；
   换成 Leaflet 要把「字号恒定」「`layoutPlaceLabel` 八方向避让」「`mergeNearSteps` 一格一折」
   全部重写，而这些正是踩了十几次才对的（见 AGENTS.md 地名文字层那一整节）。**收益是坐标，
   代价是整套渲染契约。**
3. **该抄的要抄**：楼层自动识别（`data-layer` 已经在我们的 SVG 里，见
   `docs/history/history-maps-official.md` 的坑）、Kappa 计数、藏身处建造看板 —— 这三样是纯增量，
   不碰现有渲染契约。

## 七、当前可执行的增量清单

| 优先级 | 事项 | 落点 |
| --- | --- | --- |
| 高 | 楼层表从 `data-layer` 自动生成，不再手工写 `maps.json` | `tools/gen-floors.py` → `maps.json`，替掉 `setSvgGroundOnly` 的兜底 |
| 高 | 切层保留地面作参照并压暗（`class="shadow"` 已经是现成的样式，`.shadow { filter:drop-shadow(...) }`） | `setSvgGroups` / `setSvgGroundOnly` |
| 中 | Kappa 单独计数 | `tasks.json` 里查 kappa 标记 → 侧栏进度 |
| 中 | 藏身处建造看板 | 需要补 `hideout-levels.json`（现在 15 条，官方 68 级） |
| 低 | 网页版形态（纯静态可跑） | 目前页面全走 `//go:embed`，要拆出无后端版本成本不小 |
