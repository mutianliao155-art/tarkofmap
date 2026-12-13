# 日志交任务同步 · 完整历史（v1.1.1 / v1.1.2 / v1.1.26）

从项目 AGENTS.md 搬出来（那里有 65536 字节预算）。**改 `questlog.go` / `raid.go` / `questgen.go` 之前先读这里。**

速查：
- **日志里只有四种可用信息**：进图 / 进战局 / 回菜单（`scene preset path` → `[Transit] RaidId:` → `GameRunned` → `PrepareSelectedProfileLocally`）、
  会话模式（`Session mode: Pve`）、地图 id（preset 行剥 `_preset`/`_base`）、交任务事件（`successMessageText` / `failMessageText`）。
  **撤离还是阵亡分不出来**（都是回菜单）；**拾取了什么物品读不到**（`inventory_*.log` 只有服务器拒绝移动的 Error 行）。
- `PrepareSelectedProfileLocally` **只在 `Phase == phaseRaid` 时**才算本局结束 —— 登录也会打这行。
- 事件判据：`([0-9a-f]{24}) (successMessageText|failMessageText|description)` 全局扫，**不能锚 `"templateId"`**（l10n 字段顺序不固定）。
- 水线（`quest-sync.json`）：**这轮真的改了进度才抬**，抬到「这轮处理过的事件所属的最新那天」，不能抬到当前会话目录那天。
- 启动预热 `questStartupScan` **只读不写**；轮询只盯最新 1 个会话目录。
- 造测试假会话：目录名与真游戏一致 `log_2099.01.01_00-00-00_1.3.5.1.48982`，**先建空文件再追加**，不能整份重写。
- `POST /tasks-selected` 缺 `done` 字段会把进度清成 0。

## v1.1.1（2026-12-01）：日志增量同步（战局阶段 / 会话模式 / 时长）

**背景**：`application_*.log` 本来就被 `raid.go` 读过（自动切图、`/position` 的 `ID/Raid/Side`），
但每次都是 `os.ReadFile` 整份重扫 + mtime/size 缓存。改成**字节偏移增量**，并顺手把「战局阶段」这层信息挖出来。

**先说清楚日志里有什么、没什么**（摸过 450 个会话目录的结论）：

| 想要 | 结果 |
|---|---|
| 进图 / 进战局 / 回菜单 | ✅ `scene preset path:maps/customs_preset.bundle rcid:bigmap.scenespreset.asset` → `[Transit] … RaidId:…` → `GameRunned`/`GameStarted` → 再一条 `PrepareSelectedProfileLocally` |
| 会话模式 PVE/PVP | ✅ `Session mode: Pve` |
| 地图 id | ✅ 同上 preset 行，`presetMapID()` 剥 `_preset`/`_base` 后落到 `bigmap` |
| 撤离还是阵亡 | ❌ 分不出来（都是回菜单） |
| 接受/完成哪个任务 | ❌ `push-notifications` 只有 `ChatMessageReceived`；`backend`/`output` 只有 `Request/Response HTTPS … URL:` 读接口（`client/quest/list`），没有 `/quest/accept` 之类写接口 |
| 拾取了什么物品 | ❌ `inventory_*.log` 只有服务器拒绝移动的 Error 行 |

所以任务/物品这条仍然归截图 OCR（`taskscan.go`），日志只负责「阶段 + 时长 + 地图 + 模式」。

**代码改动**：
- `raid.go`：`raid` 结构体加 `Phase`（menu/loading/raid）、`Session`、`Started`、`Ended`；
  逐行解析收敛到唯一实现 `applyLogLine(cur, line)`（整份重扫与增量共用）；`parseChunk()` 只消费到最后一个
  `\n`（半行留 `rest`）；`raidTail{path,offset,rest,state}` + `tailRaid(path)` 做增量
  （路径变或文件变短 → `os.ReadFile` 冷启动）；删掉旧 `raidCache`；新增 `unixMilli()`（零值给 0）。
- **`PrepareSelectedProfileLocally` 只在 `Phase == phaseRaid` 时才算「本局结束」** —— 登录也会打这行。
- `presetMapID()`：`canonicalMapID` 失败后剥 `_preset` / `_base` 再试。老实现只认 factory_day / sandbox_start /
  shopping_mall 三个 preset，customs / shoreline / woods / rezerv_base / laboratory / city 全空，靠 `[Transit]` 兜。
  `mapAliases` 补 `city → tarkovstreets`、`rezerv_base → rezervbase`。
- `routes_map.go`：`/position` 多返回 `Phase`、`Session`、`RaidStarted`、`RaidEnded`；手动选图原来
  `active = raid{ID: manual, …}` 整体重建会丢阶段，改成只 `active.ID = manual`。
- `autoshot.go` `inRaidNow()`：先看阶段（`raid` → true、`menu` → false），读不到阶段才回退 70 分钟兜底。
- 前端：`index.html` 加 `<p id="logstate" role="status" hidden></p>`（在 `#detail` 后），`app.css` 配
  `.raid/.loading/.note` 三态；`app.js` 在 `refresh()` 前插入「日志同步」块（`renderLogState()` 每秒刷一次、
  `applyRaidState(data)` 在 `refresh()` 里调），文案：`⏱ 战局中 12:34 · PVE · PMC · 海关` / `上一局 22:50` / `⏳ 进图中…`。
  **阶段从 raid 掉出去时自动收路线 + 关语音**（`setRoute(false,true)`、`VOICE.on && setVoice(false)`），
  并浮一句「本局结束 · 时长 …」；进战局浮「已进入战局 · 自动切图」。
- `raid_test.go`：`TestTailRaidPhasesIncremental`（分三次追加 → loading → raid → menu，且断言增量结果与整份
  `scanRaid` 完全一致）、`TestTailRaidMenuLineBeforeRaid`（登录那行不能算结束）、`TestTailRaidPartialLine`（半行不能被吞）。

**实测**（2026-11-30 那局，日志 `log_2026.11.30_23-13-06_1.3.5.1.48982`）：
`/position` → `Phase=menu`、`Session=Pve`、`Raid=6b0d9391d739d8cfc6050adc`、`RaidStarted=23:18:20`、`RaidEnded=23:41:10`；
页面 `#logstate` 显示「上一局 22:50」。用 `bcdp_js` 直接喂假数据验证过渡：raid → 「⏱ 战局中 1:05 · PVE · PMC · 海关 · 已进入战局 · 自动切图」，
menu → 「上一局 1:00 · 本局结束 · 时长 1:00」且 `routeOn=false`。

**坑**：
- `Select-String 'Quest'` 打 `output_*.log` 命中 8509 条是假象——几乎全是 `Request HTTPS` 的 URL 行。
- `Get-Content -ReadCount 0 | Measure-Object` 对 26 MB 的 output 报 `lines: 1`，数行数别用这招。
- 浏览器看新版必须 `bcdp_navigate(reload:true, ignoreCache:true)`，否则还是上一个 embed 版本（`#ver` 能看出来）。

## v1.1.26（2026-12-01）：日志交任务同步的六处真 bug（v1.1.2 的收尾）

v1.1.2 上线后实测「进了新局、交了任务，页面半天没反应」，逐层定位后修掉这些。**都是静默失败**，
不打日志、不报错，只有拿真实日志回放 + 假会话目录对打才看得出来。

1. **尾巴挑战场**：`questSyncApply` 先预热 `questLogFilesSince(root, since)` 的最后一份，
   而 `questEventsSince` 里又按 `questLogFiles(root)` 取最后一份 —— 两者若不指向同一个文件，
   尾巴指针来回跳，读到的内容互相覆盖。现在**只用一个口径**：`questEventsSince` 开头
   `questLogFiles(root)` 的最后一份，`questSyncApply` 不再自己预热。
2. **读到的事件没进缓存**：`questEventsSince` 先写指纹、再读尾巴，尾巴读到的事件 append 到缓存里；
   但指纹检查在**下一次**调用时命中缓存直接返回，若中途缓存被覆盖，这一轮读到的事件就丢了。
   现在尾巴读到的事件立刻 `dedupeQuestEvents(append(...))` 回填缓存。
3. **`loadQuestGraph` 名字冲突**：`prereq.go:23` 已有同名函数（解析 `{tasks:[…]}`）。
   我的任务库函数改名 `loadQuestLibrary`；**`tasks.json` 的 `trader` 是字符串**（"BTR 司机"/"治疗师"），
   按对象解会整份 `json: cannot unmarshal string`，任务名一条都出不来。
4. **解析结果被缓存钉死**：`saveTaskState` 会重写 tasks.json，之后 `/quest-events` 的 `name` 全空。
   改成每次 `loadQuestLibrary` 走 `loadTasks`（按 mtime/size 判缓存），用
   `sourceStamp(raw)` = `len + sha256[:16]` 判重。
5. **`vet: return copies lock value`**：结构体里放 `sync.RWMutex` 再按值返回会被 vet 拒 →
   改包级 `questLibraryMu`。
6. **失败事件被永久跳过**：`parseQuestApply` 曾把 `seen[key]=true` 写在 `reported` 判断之前，
   导致「从未报过」的事件被吞。现在先读 `reported := questApplied.seen[key]`，只有 `!reported` 才写。
   **完成事件的判据是进度本身**（done 里没有就补，有就跳过），不写 `seen`。

**水线（`quest-sync.json`）语义（反复踩过）**：
- 文件和原始日志一样是 UTF-8 **带 BOM**，`json.Unmarshal` 认识 BOM，用 `[IO.File]::ReadAllText` 读没问题。
- 抬升时机：这轮**真的改了进度**时，抬到「这轮处理过的事件所属的最新那天」（`eventLogDay(ev)` 取 `ev.Time[:10]`）。
  **不能**抬到「当前会话目录那天」—— 新会话刚开就抬，随后追加的事件整段落在水线之下被跳过（实测踩过）。
- `questLogFilesSince` 保留「水线之前**最早那一个**会话目录」（`questLogFilesBefore`）：
  水线只能证明「之前处理过」，不能证明「那一局已结束」；不留旧会话，下一局一落盘就把上一局挤出候选，
  尾巴跟着跳走，上一局中途交的任务再也读不到（实测：新建 2099 新目录后，旧局那条 fail 丢了）。
- 启动预热 `questStartupScan` **只读不写**：扫 `questStartupDirs=2` 个会话目录，全部记进 `seen`，
  不碰 `tasks-selected.json`（v1.1.2 曾把 40 个目录的历史 done 全写进去：29 → 71，ids 被砍到 50）。
- 轮询 `questPollDirs=1`：只盯最新一个会话目录（里面按时间顺序追着写），看两个会把上一局反复翻出来。

**测试假会话的正确做法**（真游戏没法复现时）：
- 目录名必须和真游戏一致：`D:\Battlestate Games\Logs\log_2099.02.01_00-00-00_1.3.5.1.48982\`
  里面文件名 `2099.02.01_00-00-00_1.3.5.1.48982 output_000.log`；追加用 `Add-Content -Encoding UTF8`。
- **不能整份 `WriteAllText` 重写 + 行数变多**：同进程内 offset 会把它当「已读过」吞掉。只能「先建空/短文件，再追加」。
- 目录排序是 `logDirTime` → mtime 优先，名字兜底；造「下一局」时如果新目录的 mtime 比旧目录早，
  `questLogFiles(root)` 的最后一份还是旧目录（**这个坑让我一度以为新会话没被读**）。
- `Copy-Item` 会把源文件的时间戳带过去，别用「mtime 是不是今天」判断日志有没有更新。
- 实测全链路（v1.1.26 + 真日志 `log_2026.11.30_23-13-06`）：追加 `successMessageText` → 下一个 3 秒轮询
  `changed=true`，该任务进 `done`；追加 `failMessageText` → `failed` 只报一次；
  进度计数与 `_probe\tasks-selected.json.20261201-144404.bak`（37/54）对得上，状态文件不再被无端改写。

## v1.1.2（2026-12-01）：日志交任务自动同步

**做什么**：游戏里交了任务 / 任务失败，日志里有记录，这边不再等截图 OCR —— 直接勾进度。
`questlog.go` 增量 tail 最新会话目录的 `output_*.log`（老的 2025 日志看 `notifications_*.log`），抽事件，写 `tasks-selected.json`。

**日志格式（实测 1.0.0.0.41771 → 1.3.5.1.48982 都一致）**：

```
[2026-11-30 23:41:08.220][INFO] {"type":12,"text":"quest started","params":{"templateId":"<任务id> successMessageText <商人id> 0", ...}}
```

- 事件种类只有三种：`successMessageText`（交成功）/ `failMessageText`（失败超时）/ `description`（详情刷新，**不算事件**）。
- `"text"` 永远是 `"quest started"`，**不能靠它区分**。
- **l10n 字段顺序不固定**：id 也可能出现在事件名之后（`… successMessageText 商人 0 <id>`），所以正则锚 `"templateId"` 会漏；
  用 `([0-9a-f]{24}) (successMessageText|failMessageText|description)` 全局扫。同一段里 l10n 后面还跟一次 `<id> <自身id> <自身id> <版本>`，不带事件名，不误伤。
- 奖励物品在同一个 JSON 的 `items[]._tpl` 里，用 `items.json` 的 `items.<id>.n` 翻中文名（**物品表在 `obj["items"]` 下，不在顶层**）。

**实现要点**：
- `questLogFilesLimit(root, maxDirs)`：会话目录按名排序取最近 N 个（默认 2，启动预热 40）；文件名必须**先切 `_000`、再切首个空格**取主干，
  `output*` 或 `notifications*` 才算。真实名是 `2026.11.30_23-13-06_1.3.5.1.48982 output_000.log`，写成裸 `output_000.log` 会一个文件都找不到。
- `questLogStampRe` 要 `(?m)` 行首锚 + `\x{FEFF}?` 去 BOM；取事件前 4096 字节里**最后一个**时间戳（一条通知两行都有时间）。
- `questSyncApply` **必须先 tail 再取列表**，否则两轮之间追加的行会被跳过（13:47 那条 fail 就这么漏过）。
- **交成功的事件每次重放**（done 里已有就跳过），这样「游戏里交了但程序当时没开」下次启动也会补上进度；失败事件只报一次。
- 程序库里没有的 id（Fence / 新赛季，约 10%）只报 `known:false`，不猜。
- 接口 `/quest-events`：GET 列表；`POST` 或 `?apply=1` 应用，返回 `{added,failed,changed,file,count}`。前端 `pollQuestEvents` 每 3 秒拉一次，
  有新变化 `flashLog('📋 日志同步：完成 X…')` 再 `pollTaskState()`。

**验证**：`TestParseQuestLines` / `TestTailQuestLogIncremental` / `TestQuestLogFilesFindsOutput` / `TestDedupeQuestEvents` /
`TestScanRealQuestLogs` / `TestQuestTailMatchesFullScan` 全过；真实日志 40 个会话目录回放 **58 条**事件，任务名与奖励物品全部翻译成功；
伪造日志（`log_2099.01.01_…`）追加 done / fail 两类事件，接口正确写盘并只报一次，`#routebtn` 真点击后 `logNote` 出现「📋 日志同步：完成 金色失物」。

**坑**：
- `bcdp_js` 里的 async/`await` 表达式返回 `{}`；`fetch().then` 要另起一次 `bcdp_js` 读 `window.__xxx`。表达式以 `; 'text'` 结尾会被包成
  `(() => {…; 'text'})()` 报 `SyntaxError`。
- PowerShell `Get-Content -Raw | ConvertFrom-Json` 读中文 JSON 会因 GBK 抛 `ArgumentException` 并把整份内容喷到 stderr，改用 Python + `TextIOWrapper`。
- **注意**：启动预热会把 40 个会话目录的历史交任务记录全部当「已完成」写进进度（实测补了 43 条，含 Fence/新赛季那些库里没有的 id）。
  想只同步当前存档，把 `questStartupScan` 里的 `scanQuestLogsLimit(root, 40)` 改成 2。
