# 物品与藏身处历史（v1.1.72 ~ v1.1.82）

任务物品清单、藏身处需求、FIR 标记这条线的历史。当前接口形状见工作区 `AGENTS.md` 的「任务物品」一节。

已被拆到此处的段落：v1.1.72 藏身处需求挂进任务物品清单、v1.1.73~76「交完任务也别扔」清单、
v1.1.82 FIR 标记+藏身处按已建等级过滤。

最容易复发的一条：`/item-needs` 的 `hideout` 是**字符串数组**，`/task-needs` 的是**对象**，混用会静默返回 0。


## v1.2.70（2026-12-06）：本图要带什么 · 清单被自己的滚动条藏住

用户截图报「显示不全」：立交桥那张图有 3 个道具 + 3 个要找的东西，第 6 条
`IDEA货物清单` 只剩顶上一条边，下面被切掉，看不出还有内容。

### 根因
`app.css` 给 `#gearlist` 写了 `max-height:260px; overflow:auto`。这个高度是按
「侧栏再窄也不超过 4 行」估的，实际一行 30px、两个小标题再加 gap，6 条就要 222px —— 超了。
而滚动条是 4px 宽、颜色和面板底色几乎一样，**用户看不出这里能滚**，
于是「第 7 条以后」= 显示不全。

### 改法
```css
/* 清单不再自己滚（原来 max-height:260px + overflow:auto） */
#gearlist{padding:2px 9px 8px;display:flex;flex-direction:column;gap:6px}
```
删掉 `max-height` 与 `overflow`，整块跟着 `#side` 一起滚。

这与 `#taskcard` 那条老规矩是同一个（`app.css:199` 注释）：
「卡片里滚一段、侧栏再滚一段，滚轮完全抓不住。现在卡片跟着侧栏一起走，只有一个滚动条」。
`#gearlist` 是当时漏掉的那一个 —— **一个面板只许有一个滚动条**。

### 验证
v1.2.70（pid 30172）实测立交桥：`#gearlist` 高 222px，`scrollHeight == clientHeight`
（不再截断），`overflow-y: visible`、`max-height: none`；最后一条 `IDEA货物清单` 的
`bottom` 1084 < `#gearlist` 的 1092、也在 `#side` 的 1104 之内 → 完整可见。
截图 `docs/shots/v1.2.70-要带什么-修复后.png`。

### 教训
**给 `overflow:auto` 之前先想清楚「用户怎么知道这里能滚」。** 本机是 WebView2、
滚动条细到 4px，任何「内容超出就滚动」的做法在这套界面里等于静默丢内容。
要么不设上限跟着父容器滚，要么必须配一条明显的渐隐/「还有 N 条」提示。

---

## v1.1.72（2026-12-03）：藏身处需求挂进任务物品清单

**用户一句「藏身处需求」**：任务卡片里那枚物品 chip，除了「任务要 ×10」，还要告诉你「盖房还要 124 件」。

### 数据结构（摸清楚才动手）
`items.json` 顶层 `hideout` 是 **物品 id → {tot, src:[{st,lv,c}]}**：
- 116 个物品、26 个设施、等级 1~6；`tot` 恒等于 `sum(src[].c)`（实测 0 例不等）；
- **同一物品在同一设施会占多个等级**（18 个物品如此，比如电线要「武器架 2 级 ×10」+「武器架 3 级 ×15」）
  —— 那是**逐级累加**，不是重复记账，**每一级都要单独列，别去重**；
- 同一 (物品, 设施, 等级) 不会重复出现（实测 0 例）；
- 全部 116 个 id 在 `items` 表里都查得到，不会出现孤儿；
- 和任务需求 `items.<id>.q` 有 **81 个物品重叠** —— 这批就是「交完任务别扔，还要盖房」的目标人群。

### 代码
- `itemneeds.go`：`itemNeeds` 加 `HouseRaw map[string][]hideoutNeed`（结构化），`Hideout map[string][]string`
  保留（物价页的排序评分还在用字符串版）；`build()` 里解析完照旧拼句子，同时往 `HouseRaw` 塞一条
  `hideoutNeed{ST, Lv, Qty}`；新方法 `(*itemNeeds) hideoutOf(itemID)`。
- `taskneeds.go`：`taskNeedItem` 加 `Hideout map[string][]hideoutNeed`（按设施分组）、`HideoutQty int`（各级总和）；
  `hideoutNeed` 加 `ST` 字段；`taskNeedsOf` 里对每条物品调 `attachHideout`（设施内按等级升序排好）。
- `app.js`：`hideoutLines(it)` 把分组对象拍平成「武器架 2 级 ×10」；chip 里多一个 `em.tc-need-h`
  写「藏身处 124 件」，完整清单进 `title`；CSS `#taskcard .tc-need-h` 用金色 `#e0c07a`。

### 验证
`/task-needs?id=5c1128e386f7746565181106`（肥料）→ 电线 `count:10`、`hideoutQty:124`、
`hideout` 九个设施（武器架/照明/靶场各两级都正确列出）、电容 `count:6`、`hideoutQty:17`；
浏览器卡片实拍「电线 ×10 / 藏身处 124 件」+「电容 ×6 / 藏身处 17 件」，`title` 里 12 条明细完整。
`go vet` / `go test ./...` 全绿，出包 **v1.1.72 (2026-12-03T02:07)**，pid 18248，备份 `TarkovLocalMap.exe.20261203-020713`。

### 坑
- `hideoutNeed` 这个类型定义在 `taskneeds.go`、被 `itemneeds.go` 用 —— 加 `ST` 字段时只改了 `taskneeds.go`
  就会报 `unknown field ST in struct literal`，编译期就炸，别以为是数据问题。
- `attachHideout` 第一版算出 `hideoutQty` 却忘了往 `row.Hideout` 里塞元素，接口返回 `"hideout":{}` 但数量非零
  —— 空 map 是非 nil 的，`omitempty` 不生效，JSON 里会露出一对空括号，一眼看不出来。
- 用 Python 改 Go 源码时，`assert old in s` 失败后**脚本会停在半路**，前面已经写盘的补丁不会回滚；
  重跑补丁前先 `Select-String` 确认哪几处已经生效。

## v1.1.73~76（2026-12-03）：「交完任务也别扔」清单

**用户一句「可以」**：把「任务要 + 藏身处也要」的那 81 个物品单独列成物价页的一个筛选标签。

### 数据
`items.json` 里**同时**有 `items.<id>.q`（任务要）和 `hideout[<id>]`（盖房要）的物品共 **81 个真交集**
（代码里算出来 88 条 ≤ 因为 TaskRefs 还含 task-guides 补的名字）。典型：电线 任务 10 件 / 藏身处 124 件、
CPU风扇 8 / 60、波纹软管 1 / 42、电源线 10 / 37、KEKTAPE管道胶带 5 / 26。

### 代码
- `itemneeds.go`：`itemNeeds` 加 `HouseTask map[string][]string`（物品 id → 「任务名 ×N」）；
  `build()` 在 rows 组装前算交集（`len(TaskRefs[id])>0 && len(HouseRaw[id])>0`，名字去重）；
  `itemNeedRow` 加 `HouseTask []string \`json:"houseTask,omitempty"\``。
- `items-ui.js`：`houseQty(id)` 从 `/item-needs` 的 `hideout` **字符串数组**里刮 `×N` 求和；
  `keepScore(id)` 没交集返回 -1，否则返回件数；排序表加 `keep`；行内 `small.io-keep` 写
  「别扔 · 藏身处还要 N」；详情最前面插一节「交完任务也别扔 / 藏身处还要 N 件」。
- `index.html`：`#io-sort` 加 `<option value="keep">交完任务别扔（任务 + 藏身处都要）</option>`。
- `app.css`：`.io-num .io-keep` 金色 `#3d3320/#e0c07a`，比任务那枚更扎眼。

### 两个必须记住的数据形状差异
| 接口 | `hideout` 字段 | 谁在用 |
|---|---|---|
| `/item-needs` | **字符串数组** `["武器架 2 级 ×10", …]` | 物价页排序/详情 |
| `/task-needs` | **对象** `{"武器架":[{"st","lv","qty"}]}` | 任务卡片 |

`keepScore` 第一版照对象遍历字符串数组，`for (const st of Object.keys([...]))` 拿到的是下标，
`n.hideout['0']` 是 undefined → 全返回 0 → 排序退化成按名字、标记一个不出现，**且不报错**。

### 两个静默丢数的坑
1. **`appendNeed` 有 8 条上限**（`if v == "" || len(list) >= 8`）。物价页卡片够用，但藏身处需求最多 12 条
   —— 电线被截成 8 条、件数 **124 静默变成 82**。新增 `appendNeedAll()`（只去重不截断）给 `n.Hideout` 用。
   对账方法：拿 `hideout.tot` 跟字符串里 `×N` 的合计比，不相等就是被截了。
2. `/item-needs` 的外层是 `{items:[…], count}`，不是裸数组。`Invoke-RestMethod` 之后要 `$j.items` 再过滤，
   直接 `$j | Where-Object` 会得到 0 条，看起来像功能没生效。

### 验证
`/item-needs` → `count:1859`、带 `houseTask` 的 **88** 条；电线 `hideout` **12 行、`×N` 合计 124**（与 `tot` 一致）。
浏览器：`#io-sort=keep` → 前 8 名 电线 124 / CPU风扇 60 / 波纹软管 42 / 电源线 37 / 管道胶带 26 / 电灯泡 26 /
供电单元 25 / 印制电路板 25；点电线详情，最上面一节「交完任务也别扔 · 藏身处还要 124 件」列出
肥料 ×10 / 镜头就位，开拍！/ 半满半空（可选）×10 与 12 条逐级需求。
`go vet` / `go test` 全绿，出包 **v1.1.76 (2026-12-03T02:20)**，pid 35276。

### 踩坑
- 改完 `items-ui.js` / `index.html` / `app.css` **必须重编译**（`//go:embed`），只重启没用；
  浏览器还要 `Network.clearBrowserCache` + 换一个查询串（`?v=176`），否则拿到的还是上一版脚本。
- 判断「页面是不是新版」看 `#io-sort` 的 option 数量（7 个才对），不要看 `typeof keepScore`
  —— 它定义在 IIFE 闭包里，页面里永远是 `undefined`。
- `bcdp_js` 里 `s.value='keep'; s.dispatchEvent(new Event('change'))` 之后要 `return new Promise(()=>{})`，
  否则结果在 `compute()` 跑完之前就返回，读到的是上一拍的列表。
- 出包前先删根目录的 `tarkovmap.exe`（`go build -o tarkovmap.exe` 的产物），它会抢 8787 让 build.ps1 报「进程没起来」。

## v1.1.82（2026-12-03）：FIR 标记 + 藏身处按已建等级过滤

用户「执行」两件事：① 物品要标「必须战局中找到」；② 藏身处需求按自己盖到几级来算。

### FIR（`task-fir.json` / `taskfir.go` / `/task-fir`）
- 数据 29,837 字节：`{tasks:{任务id:{items:[物品id…]}}, …}`，实测 **86 个任务 / 1007 对 / 706 个物品**。
- `needFIR(taskID, itemID)`；`taskNeedItem` 加 `FIR bool`；前端 chip 插 `<em class="tc-need-fir">战局中找到</em>`
  （红 `#e8918a`），`title` 里补「必须战局中找到（买来的不算）」。
- 读不到 / 数据坏了 → 整表为空 → 不显示标记，不影响其它功能。
- **`/task-fir` 有两种返回**：不带 `?item=` 回元信息，带 `?item=<物品id>` 回 `{fir, tasks}`。

### 藏身处等级过滤（`hideout-levels.go` / `hideout-levels.json` / `/hideout-levels`）
- 存储 `{"武器架":3,"医疗站":2}`。语义：**不存在或空对象 = 不过滤（老行为，全量）**；
  有内容时只留 `级 <= 已建`，**没列出来的设施按 0 级算**（还没盖）。刻意选严格那一边：
  猜错方向会让人白捡垃圾，少算只会多带几件。
- 设施名**从 `items.json` 反推**（26 个，`hideoutStations()`），别写死 —— 游戏更新会加设施。
- `applyHideoutLevels(rows, levels)` 重算物价页的 `Hideout`/`HouseTask`/`Score`：
  需求全落在未建等级时，若还有任务/兑换/制造就留着但清空藏身处字段，否则整行摘掉。
- 前端 `items-ui.js` 的「藏身处等级」块（`#io-house`，26 个 `<select>` 0~6 + 保存/清空 + 一行 note）；
  `#io-house-body` 弹层**必须 `right:0; left:auto`** —— 第一版 `left:0` 在面板右侧溢出。
- 保存后要把 `needs`/`needsLoading` 置空再 `loadNeeds()` 重取，否则读到的还是旧缓存。

### 实测
- 肥料（`5c1128e386f7746565181106`）的电线：全量 `hideoutQty=124`（12 条，最低就是 2 级，
  **1 级没有任何需求**）→ 设 `{武器架:2, 照明:2}` 后 **20**（武器架 2 级 ×10 + 照明 2 级 ×10）→ 清空回 124。
- `/item-needs` 电线 `hideout` 跟着只剩 2 行；`#io-sort=keep` 首行「别扔 · 藏身处还要 20」。
- 任务卡片「肥料」chip：`电线 ×10 / 战局中找到 / 藏身处 20 件（已建等级）`。
- `hideoutlevels_test.go` 7 个测试；`go build` / `go vet` / `go test ./...` 全绿。

**坑**：`itoa` 在 `cleaner.go:325` 已存在（`hideoutlevels.go` 里重写会 `redeclared in this block`）；
测试换数据目录用 `t.TempDir()` 改 `exeFolder`，别动项目文件。
