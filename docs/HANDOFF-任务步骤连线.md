# 交接单：任务步骤在地图上的连续性与同任务识别

> 来源：会话 `session-b372c772-4cc4-4ed5-8a8e-eacf822667a1`（标题「对比助手差异对话」）turn 16。
> 该会话在 step 114 被 `Connection error.` / `TRANSPORT` 打断，之后 turn 17/18 发「继续」同样失败，已报废。
> 本文件是新会话接手用的上下文，不需要回去读那个会话。

## 用户原始需求（turn 16）

> 另外同一个任务的不同步骤需要能在地图体系连续性和能识别是同一个

拆开是三件事：
1. 同一任务的多步在地图上要连成一条**路线**（不是散点）
2. 要能**看出这些点属于同一个任务**
3. 要能看出**先后顺序**

## 已经做完的（代码里已存在，可直接用）

| 位置 | 内容 |
|---|---|
| `app.js:154` | `let stepRoutes = []` 每段 `{t, a:[u,v], b:[u,v]}` |
| `app.js:409-427` | `renderDots` 里按 `p.t` 分组、按 `k` 排序、相邻两点生成一段路线 |
| `app.js:430-437` | 逐段创建 `<line class="s-route">`，`ln.dataset.t = r.t`，`stroke` 取任务色 |
| `app.js:308` | `stepTaskColor(idx)` 顺序调色板（**已弃用 hash 取色**，同图三十多个任务 hash 会撞色） |
| `app.js:151` | `stepColorOf(tid)` 取当前图上该任务的颜色 |
| `app.js:134` | `applyStepLight(tids)` 给指定任务加 `.hi`、其余降透明度 |
| `app.js:149` | `let stepPinned = new Set()` 点击锁定任务，不用一直悬停 |
| `app.js:4030` | 悬停时 `applyStepLight(stepPinned.size ? [...stepPinned] : hoverTasks)` |
| `app.js:4095-4100` | 点击切换 `stepPinned` |
| `app.css:446-451` | `.s-route` 透明度 .42；`.lit` 下 .14，`.hi` 下 .95 |
| `app.js` stepTip | 卡片里显示「· 本图第 k/tt 个点」 |

还有一处已修过的坑：`taskColor` 本来就有（别的功能在用），step 这套改名成 `stepTaskColor` 避免覆盖。

## 已全部实现（2026-12-21 核对当前代码）

| 项目 | 当前实现位置 |
| --- | --- |
| 1. 圈内用「任务首字」代替步号 | `web/app-layers.js` `stepNode()`（L425 起） |
| 2. 连线默认隐藏，悬停/锁定才显示 | `web/app.css` L623–L628：`line.s-route` / `polygon.s-arrow` 默认 `opacity:0`，`#tasksteps.lit … .hi` 才亮 |
| 3. 连线上加方向箭头并随缩放重算 | `web/app-layers.js` `placeArrow()`（L409）+ `web/app.js` L410–L416 的 `applyView()` 循环 |

## 其他说明

- 改前端后须通过 `.\build.ps1` 重新出包（服务端读 `//go:embed web/*`）。
- 历史验证地图：`bigmap`（海关）和 `woods`（森林）任务步最多。
- `app.js` 已按域拆分（含 `app-layers.js`、`app-tasks.js`、`app-route.js` 等），定位符号时请先按文件搜索。

## 已知的地图数据字段

`task-steps.json`：`{tasks: {tid: 任务名}, maps: {mapID: [{t: tid, i: 步骤号, k: 本图第几个点, tt: 本图共几个点, u, v, d: 描述}]}}`
