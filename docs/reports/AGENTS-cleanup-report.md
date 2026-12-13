# AGENTS.md 整理报告（2026-12-04）

## 一句话

`AGENTS.md` 从 **732 行 / 55 KB** 降到 **161 行 / 12 KB**（-78%），历史记录按主题拆成 4 个文件、版本日志拆成 33 个文件，
**没有丢任何一行内容**，并且每条「当前规则」都在代码里逐条核实过。

## 结构（三层，越往下越细）

```
AGENTS.md                      当前规则、架构结论、红线（改代码前读这个）
CHANGELOG.md                   版本索引表，33 行，一行一版
├── docs/releases/v1.x/v*.md    一版一个文件：改了什么
└── docs/history/               根因、代码位置、踩坑（改这块代码前读）

docs/archive/                  拆分前/重写前的完整原件（只读）
docs/shots/                    13 张历史验证截图（原来散在根目录）
```

## 一、AGENTS.md：删了什么

| 原来的东西 | 处理 | 理由 |
|---|---|---|
| `#tipcard` 悬停卡片整段（v1.0.7） | **删** | 已被 `#stepTip` 取代，`tipcard` 在 mini.html / app.js 里 **0 命中** |
| 13 个 `## v1.0.x / v1.1.x` 版本节（约 470 行） | 拆到 `docs/history/` | 过程记录，不是当前规则 |
| 「验证手段（**本会话**无 vision）」 | 标题去掉「本会话」 | 「本会话」是会过期的说法 |
| 「扫任务链路（**v1.0.4** 已修三处）」 | 标题去掉版本号 | 版本号塞进标题，等于把历史混进规则 |
| 端点备忘（只列 7 个） | 补全成 **42 个**，按文件分组 | 实际有 42 个 `HandleFunc`，原来漏了 35 个 |
| 「根目录仅留证据类两张 png」 | 改成 `docs/shots/`，13 张全部归位 | 实际有 13 张，规则早就和现实不符 |

## 二、补回了什么（拆分后差点丢掉的当前规则）

拆历史时，有三块**当前仍然生效的规则**被一起搬走了，已重新写回 AGENTS.md：

1. **任务物品与藏身处（新增一节）**
   - `/item-needs` 的 `hideout` 是**字符串数组**，`/task-needs` 的是**对象** —— 混用会静默返回 0（曾是真实 bug）。
   - `appendNeed` 有 8 条上限，藏身处最多 12 条，必须用 `appendNeedAll()`，否则件数被截短且**不报错**。
   - 同一物品在同一设施占多个等级是**逐级累加，别去重**；`tot == sum(src[].c)` 用来对账。
   - 等级过滤：空对象 = 不过滤；没列出的设施按 0 级（还没盖）。

2. **日志交任务 · 代次账本（新增一节）**
   - 写入必须用 `markSourceForce`，`markSource` 会保守跳过，导致每条都留不下账。
   - `planQuestGen` 的 `sweep` **必须** `plan.Cutoff = st.Cutoff`，否则表现为「启动后什么都没发生」。
   - 日志读不到转生次数，只有两个信号：档案 id 变了 = 换档；cutoff 抬了 = 旧结论作废。
   - `POST /tasks-selected` 要 `ids` 和 `done` 一起发，只发 ids 会把 done 清成 0。

3. **目录约定**补上 `docs/releases/`、`docs/archive/` 两行。

## 三、逐条核对过的（文档里提到的东西，代码里都还在）

符号：`miniNativeComposite`、`miniHitTest`、`wmMiniDrag`、`nudgeMiniWindow`、`enumChildOnce`、`enumWindowsOncePtr`、
`dropStaleGen`、`markSourceForce`（questgen.go:303）、`markSource`（:290）、`planQuestGen`（:194/:207 确实有 `plan.Cutoff = st.Cutoff`）、
`pickTaskIDs`、`dropFakeDashes`、`bestNameIn`、`appendNeedAll`（itemneeds.go:373）、`appendNeed`（:381，8 条上限在 :383）、
`hideoutStations`（hideoutlevels.go:131）、`applyHideoutLevels`、`floorMatch`、`stepTipFit`、`miniAutoFit`、
`VOICE_BUCKET_M`、`applyStepLight`、`HouseRaw`（itemneeds.go:30）。

数据文件：`yx-taskpoints.json`(143KB)、`yx-markers.json`(175KB)、`yx-tree.json`(132KB)、`yx-tasks.json`(1.34MB)、
`task-steps.json`(167KB)、`task-points.json`(166KB)、`task-fir.json`(29KB)、`hideout-levels.json`、`quest-gen.json` —— 全在。

被引用的 3 份文档：`docs/history/questlog-history.md`、`docs/history/v1.0.9-console-black-frame.md`、`docs/history/v1.1.54-61-mini-history.md` —— 都存在。

## 四、发现但**没有**改的（等你决定）

1. **行号漂移**：`app.js` 现在 5781 行。文档写 `renderDots`（约 462 行）、`countLayer`（约 600 行），实际在 **650** 和 **796**；
   `applyStepLight` 文档写 `:346`，实际也在 **:346**（这条是对的）。行号这类东西一改代码就过期。
2. **置顶**：小地图创建时 `ui_windows.go:932/934` 硬置顶，`mini_window.go:2000-2005` 每 1.5 秒重加；
   点「攻略」外链会 `go focusBrowserWindow()` 抢前台（`ui_windows.go:133`）。你说「这个不管」，所以一处没动。
   （主窗口的「置顶」按钮不是问题：`desktop.topmost` 默认 false 且不落盘。）
3. **`.gitignore` 里没有 `docs/shots/`**：13 张 png 现在会被 git 跟踪。要不要 ignore，你一句话。

## 五、验证

- 逐行对账：原文件 **593 个非空行**，除 4 个被有意改写的标题外，**全部能在新文件里逐字找到**。
- 链接自检：`AGENTS.md` 与 `CHANGELOG.md` 里所有相对链接、所有 `docs/...` 引用 —— **0 断链**。
- 重复搬运：跨文件重复长行只有 1 条（同一文件内的两处 `curl` 回显，属正常）。
- 备份：`docs/archive/AGENTS-20261203-v1.1.83.md`（md5 与原件一致）、`docs/archive/CHANGELOG-20261204-orig.md`。
