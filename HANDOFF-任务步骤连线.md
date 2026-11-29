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

## 没做完的（就这三件，崩在这里）

### 1. 圈内改用「任务首字」代替步号

现在 `stepNode()` 里：
```js
num.textContent = group.length > 1 ? String(p.i) + '+' : String(p.i);
```

要改成任务名首字（中文取第一个汉字，英文取首字母大写）。同名冲突时退到第 2、3 个字，仍冲突再追加序号。

**已知的尺寸算术（它最后算出来的结论，别再重算）：**
- 屏幕像素 / poi 单位 ≈ **1.79**（实测，不是 `poiPer()` 返回值）
- 当前圆点半径 `2.572` poi → 屏幕直径 **10.7px**，字号 `3.07` poi → 屏幕 **5.5px**，放汉字看不清
- 目标：屏幕直径 16–18px（poi 半径 5.0–5.6），字屏幕 9–10px（poi 字号 ≈ 5.0）
- 多步任务的点再大一点：poi 半径 6.0（屏幕直径 ≈ 21.5px）

### 2. 连线默认隐藏，悬停才显示

现在 `.s-route` 默认 `stroke-opacity:.42`，一直可见。要改成默认 0，只有 `.lit` 状态下的 `.hi` 才 0.95。

改动点：`app.css:446` 那条规则。

### 3. 连线上加箭头表示顺序

计划是用**手绘三角形 polygon** 而不是 SVG `<marker>`（避免 marker id 冲突、也方便逐条控色）。每条线上取中点（或 60% 处）放一个小三角，朝向沿线段方向，size 跟着 `poiPer()/view.z` 缩放。

新增 class `s-arrow`，在 `applyView()` 里和 `line.s-route` 一起重算尺寸（`app.js:637` 那段附近已有 `line.s-route` 的缩放循环，加进去即可）。

## 其他注意事项

- `app.js` 约 17 万字符、4000+ 行，改前先 `grep -n` 定位，别整文件读
- 改 `app.js` 用 python 原地改（`io.open(...,encoding="utf-8")` + `assert old in s` 再 replace），改完必须起程序在浏览器里实测
- 程序：`go build -trimpath -ldflags "-s -w"`（**不要**用 `-H windowsgui`，README 记过会产出控制台黑框），起在 `http://127.0.0.1:8787/`
- 验证地图切 `#manual` select，`bigmap`（海关）和 `woods`（森林）任务步最多，用来测连线和箭头
- 当前 `s-arrow` 出现 0 次、首字相关标识 0 次 —— 确认上述三件都没动过

## 已知的地图数据字段

`task-steps.json`：`{tasks: {tid: 任务名}, maps: {mapID: [{t: tid, i: 步骤号, k: 本图第几个点, tt: 本图共几个点, u, v, d: 描述}]}}`
