# 更新日志

**本文件只放索引。** 每层往下找，越往下越细：

| 层 | 文件 | 给谁看 |
| --- | --- | --- |
| ① 索引 | `CHANGELOG.md`（本文件） | 「哪一版改了什么」，一行一个版本 |
| ② 版本摘要 | `docs/releases/v*.md` | 这一版具体改了什么 |
| ③ 技术细节 | `docs/history-*.md`、`docs/questlog-history.md`、`docs/v1.1.54-61-mini-history.md`、`docs/voice-nav-history.md` | 根因、代码位置、踩坑（改代码前读） |

当前规则与架构见 `AGENTS.md`（顶部有目录），拆分前的完整原件在 `docs/archive/`。

版本号规则：`主.次.修`。改版本号用 `build.ps1 -Bump patch|minor|major`，
它会同时改 `version.go`、`versioninfo.json` 并重新生成资源，别手改单个文件。

---

## 版本索引

| 版本 | 日期 | 改了什么 | 摘要 |
| --- | --- | --- | --- |
| v1.2.89 | 2026-12-09 | Batch 3：把「重复劳动」换成缓存 / 反向索引 / 预计算 + 前端防抖与合帧。① `serveJSONWithETag` 给 21 条数据路由（19 条图层白名单 + `/tasks.json` + `/keys.json`）发**强 ETag + 304**（ETag 来自 `sourceStamp(raw)`，磁盘一改立刻变；`Cache-Control: no-cache` 不是 `no-store`，否则 ETag 白配；动态状态接口继续 `no-store` 不发 ETag）；② `/position` 的截图目录扫描加 `latestShotCacheTTL=200ms` 快照（key 带 `folder+image+since`）+ 倒序 12 张快路径，混着非截图 PNG 时回退全量扫描；③ 手机面板 `phoneJudgeCtx` + `taskneeds` 新 `byItem` 反向索引（物品 → 任务 id，升序稳定），`ingestPhoneRows`/`phoneFindItems` 一次请求建一次、`buildPhoneBoard` 懒建，`phoneCarryItem` 顺手带出命中项（不再对同一条 desc 二次全库扫描），`descAll` 分隔符改 `"\x00"`（空串拼接会拼出「U盘交易员」这种库里不存在的假物品名）；④ 归一化名建库预计算（`Norm/NormLen/NormShort/NormShortLen`），`taskscan` 新增 `scanNameTable` + `editDistanceRunes` 长度差剪枝 + `digitsAgreeRuns`，修掉 `range mergeDigitFragments(lines)` 的重复调用；⑤ 自动截图循环空闲 2 s / 开启 500 ms 两档 + `foregroundTarkov()` 300 ms 缓存 + `pokeAutoShot()`（打开后立刻生效）；⑥ `app.js`：`scheduleApplyView()` rAF 合帧、`poiPerReset()` 宽度缓存、`PLACE_SIDE_GEOM` 批量读写一次布局、`fetchT()` 轮询超时、`showBaseGen` 切图代次（旧写法拿 `src` 和自己比恒等）、`renderLayer` 单层重画；⑦ `items-ui.js`：搜索 150 ms 防抖 + `compositionstart/end` 避让（组词结束立刻查）、排序前预计算 `{price, ps, sell, weight, need, keep, name}`、单一 `Intl.Collator('zh-CN')`、行级监听器全删改 `#io-list` 三条事件委托（`data-id` + `closest`）；⑧ `task-tree.js`：搜索 120 ms 防抖 + 输入法避让、`build()` 缓存 `cardEls`（不再每次按键扫 848 个节点）、视口 rect 只在开面板与 `resize` 刷新 + 滚轮 rAF 合帧（原来每格滚轮一次强制同步布局）；⑨ `phone.html`：`boardSeq` 请求代次丢弃晚到旧回包（手选图 vs 3 s 轮询乱序）、连续失败 ≥2 次显示「与电脑连接中断，正在重连…」提示条、成功即隐藏。新增 13 个单测（122→135）；真 V8 校验 `node.exe --check` 4 个 JS 全过 + `vm.Script` 校验 `mini.html` / `phone.html` 内联脚本；实机 `/app-version` = 1.2.89（pid 17064，备份 `TarkovLocalMap.exe.20261209-204319`），部署后 `/items.json` `/tasks.json` `/task-guides.json` `/yx-markers.json` `/keys.json` 带 `If-None-Match` 均回 **304**（`/app.js` 是静态 embed、走 `noCache`，设计上没有 ETag） | [版本摘要](docs/releases/v1.2.89.md) |
| v1.2.88 | 2026-12-09 | Batch 2：五类「数据换了进程还拿着旧的 / 数据坏了照样落盘 / 失败被当成成功」收口。① 8 处索引从 `sync.Once` 换成 `sync.Mutex` + `sourceStamp`（长度 + sha256 前 16 字节）判重，构建失败不写 stamp、也不丢上次成功结果（P1-11：启动瞬间读到被重写的半截 `items.json`，0 条会被钉死一整局），`invalidateDataCaches()` / `resetPhoneGuideImages()` 作唯一失效入口；② 任务需求 / FIR 重建期间的读路径收口到 `firForItem` / `firMeta` / `taskNeedByTask` 并补锁；③ 日志：`scanProfileLoginsCached`（指纹 + `profileLoginCacheTTL` 60s + `profileLoginFileReads` 给单测数读盘次数）、>2 MB 走 `scanProfileLoginsLarge`（512 KB 头探针 + 行扫）、`questTailAdvance` 的锁只包 stat/seek/read、`scanQuestLogFile` 按 `questScanChunk=512KB` 分块（`questScanOverlap=4096` / `questRewardLookahead=1200`），单行上限 8 MB→`questScanLineMax=32MB`（旧上限把整段 JSON 奖励行判 `token too long`，事件静默丢），`questBackfillDirs` 30→5；④ `/update-data`：`tryStartDataUpdate` 锁内一次完成「查 Running + 置位 + 清进度」（双击起两个更新的 TOCTOU）、`validateUpdatePayloads` 门槛 5/100/1000 放在任何落盘之前、`commitDataFiles` 先全写 `.new.<pid>`（Write→Sync→Close）再逐个 rename，写阶段失败一个目标文件都不动；⑤ OCR `runOcr` 自建 `os.Pipe` 并先关父进程写端，超时先 `forceKillTree` 再显式关读端（原来 `cmd.Stdout=&bytes.Buffer` 让 `Wait` 等孙进程 EOF，每张超时图漏 2 goroutine + 2 句柄），`ocrRowsMulti` 两档共享总预算（`ocrMultiMinBudget=3s`，旧写法最坏 2×25 s）；⑥ 手机面板 `phoneBoardCachedBuild` 在 `phoneBoardBuildMu` 里二次检查缓存（挡击穿），`/manual-map`、`/hideout-levels`、`applyShot`、`/update-data` 四处补 `invalidatePhoneBoardCache()`；⑦ `os.Executable()` 失败改 `fatal`（原来 `exeFolder` 退化成 `.`，「磁盘优先 / embed 兜底」全落空且无一行报错）；⑧ **P0-9 `build.ps1` 事务化**：`go vet`/`go test` 挪到改版本三件套之前、写盘 + 生成 syso + `go build` + PE 自检进同一个 `try`、`catch` 里字节级还原三件套再 rethrow、`-Bump major` 补 `ProductVersion.Major`、只传 `-Version` 时编完自检后还原；部署段 `Wait-Process -Timeout 8` 替固定 900 ms、备份按 `LastWriteTime` 倒序留 3 份（`-Filter` 的字符类实测匹配 0 个，改「粗筛 + 正则」）、`Copy-Item` 失败从 `$bak` 回滚、健康检查轮询 10 秒验 `url.txt`（新鲜度 `-ge $startAt.AddSeconds(-1)`）/ 8787 的 `/app-version` 含目标版本，不通过直接 `throw`。新增 17 个单测（Test 函数 122 个）；实机 `/app-version` = 1.2.88（pid 24756，备份 `TarkovLocalMap.exe.20261209-194433`） | [版本摘要](docs/releases/v1.2.88.md) |
| v1.2.87 | 2026-12-09 | Batch 1：三类「平时看不出来、出事整份数据没了」一次收口。① `tasks-selected.json` 的 **5 个写者**（网页 POST / `close-prereqs` / 日志同步 / 代次清理 / 后台截图同步）各自 `load→改→save` 互相盖，新增 `taskStateMu` + `mutateTaskState` 串行化；`writeFileAtomic` 临时名改 **pid + 序号**（固定 `.tmp` 会让 A 的 rename 顶掉 B 写了一半的内容），rename 重试 3×20ms，另加 `writeFileAtomicNoSync` 给拖动热路径；② 账本三张表（`sources`/`gens`/`at`）老文件读出来是 nil map，`applyShot` 裸赋值 panic 直接带走进程 —— `loadTaskState` 初始化空 map，失败事件也走 `markSourceForce`；③ `taskLevelByName`/`taskLevelByID` 裸 map 并发读写会 `fatal error: concurrent map read and map write`（recover 接不住）→ `taskLevelMu` RWMutex；④ `phone-loot` 补 `clonePhoneLoot` 深拷贝 + `updatePhoneLoot` 单写入口（「删掉的又回来」）；⑤ 前端 `taskStateReady` 闸门 + 首屏 `!d` 直接 return（进度没读到不许拿空集合覆盖磁盘）；⑥ 新增 `safeHttpUrl`（`g.map`/`task.wiki`×2/`t.vid` 只认 http(s)），`renderLogState` 改 `DocumentFragment`+`textContent`（地图名、日志备注进过 `innerHTML`）；⑦ **P0-1** `gclpHbrBackground` 由 `-16`（其实是 `GCLP_HMODULE`）改回 `-10`；⑧ 小地图背景抓帧 16ms 死循环 → `MOVE_HOLD_MS/HOT_MS/IDLE_MS/SLOW_MS` 三档 + hidden/solid/503 退避，`mini.html` 重载 refresh 首帧停表（上限 40→12 次，修「载入后 10 秒拖不动」）；⑨ WebView2：合成控制器 `AddRef`、`Run()` `LockOSThread` + `GetMessageW<=0` 退出、`DestroyIcon` 收 HICON 泄漏、`ensureActivationEvent` 幂等、`watchMainServer` 改发 `WM_CLOSE`；⑩ OCR 全局单闸门 + 全扫时 `/scan-tasks` 回 409。新增 11 个单测（95→106，`phone_loot_test.go`、`questlog_apply_test.go` 两个新文件）；实机 `/app-version` = 1.2.87、`/app.js` 命中 `safeHttpUrl`+`MOVE_HOLD_MS`。**两条环境事实**：8787 被外部「DSH 派单看板」占用（bind 10013）→ 应用按设计回退随机端口；本会话沙箱内 WebView2 控制器回调等不到，`brushes=` 那行改由 `_probe/gclp_probe.py` 在 Win32 层量（`-10` 清刷子、`-16` 不动） | [版本摘要](docs/releases/v1.2.87.md) |
| v1.2.86 | 2026-12-09 | 四项小优化（**只改这 4 项，未动 `app.js` 轮询**）：① `/phone/board` 默认模式 3 秒缓存一直失效 —— 旧条件 `key != "" && ...` 在手机默认轮询（无 `map` 参数、`mapID == ""`）时永远穿透，抽出 `phoneBoardCacheHit()` 让空 key 也能命中，并新增 `invalidatePhoneBoardCache()` 挂到 5 处写路径（`/tasks-selected`、`/close-prereqs`、`/phone/loot`、`/phone/snap`、`questlog` 两处），实测冷启 556ms → 命中 15~27ms；② 5 处 `loadItemNeeds(".")` 改 `exeFolder`（`hideoutlevels.go` ×2、`phone.go` ×2、`taskneeds.go`），并在 `/item-needs` 前补一次 `loadItemNeeds(exeFolder)` 消启动期竞态；③ `parsePhoneTasks()` 按 `sourceStamp(raw)` 加锁缓存，`tasks.json` 热替换自动失效；④ 新增 `writeFileAtomic()`（`.tmp` + `os.Rename`），替换 `tasks-selected.json` / `layers.json` / `hideout-levels.json` 三处裸 `os.WriteFile`。新增 `routes_phone_cache_test.go`、`atomicfile_test.go`；负控已验证（注回旧条件两测试双红） | [版本摘要](docs/releases/v1.2.86.md) |
| v1.2.85 | 2026-12-09 | 交接单 `docs/HANDOFF-项目总览.md` 落地；`AGENTS.md` 补目录指针与 `/voice/` 路由并修掉 4 处文档与事实不符；修掉 5 个源文件隐患：`cleaner_test.go` 用 `defer` 还原 `exeFolder` 防污染后续单测，`phone.go` / `taskfir.go` / `taskneeds.go` / `taskpoints.go` 将运行期 `loadLayerFile` / `loadTasks` / `loadKeys` 的 `"."` 改为 `exeFolder` 消除工作目录依赖；清理 `.build\gocache`（7.9 GB → 277 MB）、两个乱码目录与残留调试 exe；9 个运行态文件 `rm --cached` 解除追踪并完善 `.gitignore`，`maps-official/` 随源数据入库（`v1.1.0→v1.2.84` 仍只有快照提交无逐版 diff）。**本版含 v1.2.85 文档同步修正**（行数按 `ReadAllLines` 重测：`phone.go` 2511 不是 2274） | [版本摘要](docs/releases/v1.2.85.md)、[历史断层](docs/git-历史断层.md) |
| v1.2.83-1.2.84 | 2026-12-08 | 底图换成 tarkov.dev 官方图（与用户给的那个地图工具同源）。官方图**按楼层拆成多个 `<g>`**（海关五层、街区七层），而旧简化图只有 `main` 一层 —— 换图后 `setSvgGroups` 因为 `maps.json` 没有楼层表直接 return，五层全部叠着画，道路和地形糊成一团。现在补两支：有楼层表的图（工厂）继续精确匹配，**并按后缀把 `Floor-2`/`Wall-2`/`Big_red-2f` 这类兄弟组归到对应楼层**；没有楼层表的图默认只留地面层。判据用 AGENTS.md 指定的那条（`_probe/official-svg/zonefit-layers.html`，任务区块压在地形上的覆盖率）：9 张图 7 张持平或提升（海关 98.17→98.59、海岸线 98.55→99.85、立交桥 98.22→99.11、街区 99.17→99.66）；工厂 96.50→93.83 由 `factory-layers.html` 证明是地下层的合法贡献（加回 Basement 回到 96.53），工厂本来走楼层表这支所以不受影响 | [底图](docs/history-maps-official.md) |
| v1.2.78-1.2.82 | 2026-12-07 | 点「攻略」后卡片还是「点了没反应」：v1.2.77 只把卡片滚到**顶部**，而卡片高度 954px、侧栏视口 1299px 却因为开场只量到 896px 判成「比视口高」，底部一直被切。现在 **装得下就对齐底部**、比视口高才对齐顶部；并且用 `requestAnimationFrame` 追 1.5 秒 + `ResizeObserver` 兜底，因为卡片高度会变两次（`/task-needs` 回来才插物品 chip、攻略图懒加载）。放手只认真正的用户输入（`wheel` / `touchstart` / `keydown`），**不许拿「scrollTop 和我要的值不一样」当判据** —— 按钮 click 后浏览器自己会把获得焦点的按钮滚进视野，那一跳会让第一帧就自我取消（v1.2.79 就是这么失败的）；也**不许挂 `pointerdown`**，点「攻略」那次的 pointerdown 会冒泡到 `#side` | [任务](docs/history-tasks.md) |
| v1.2.77 | 2026-12-07 | 点「攻略」后卡片出现在几千像素之外（`#taskcard` 挂在 `#tasks` 最下面，任务列表 + 本图要带什么都在它上面），看着像「点了没反应」。新增 `revealTaskCard()`：打开后把卡片顶推到侧栏顶部，**已经在视野里就一点不动**（重渲染时不许强制拉走用户）。`openTaskCard(task, reveal)` 第二参只有用户主动点的两处传 true：点任务名、点「攻略」按钮 | [任务](docs/history-tasks.md) |
| v1.2.76 | 2026-12-07 | 任务栏把「未接取」也折起来：原来 `active` 与 `ready` 混在同一组按状态排序铺开，海关一次 40+ 条、全图 90 条，把「本图要带什么」和攻略卡片挤到几百行之外（实测 `#tasklist` 高 28476px）。改成 `active` 直接铺、`ready/locked/finished` 三组都走 `taskSection`（各 25px），省 26501px；搜索时 `forceOpen` 自动展开但**不写回** `taskSecOpen`，清空关键词后回到默认收起 | [任务](docs/history-tasks.md) |
| v1.2.74-1.2.75 | 2026-12-06 | 自动截图删不掉：火绒 6.0 把本程序的整条进程树关进「只许写自己 exe 目录」的笼子 （`os.Remove`/`cmd /c del`/`Remove-Item`/`robocopy`/`SHFileOperation`/`ShellExecuteW`/`schtasks` 全被拒，实测九种通道），改成算好清单写 `清理截图.bat` 到程序目录、由用户双击（父进程是 explorer.exe，脱离被管树）。`/shotclean` 回包新增 `blocked`/`pendingBat`/`pendingCount`/`pendingBytes`，**不许再把 `deleted:0` 一律显示成「没有可删的」**；`len(auto) <= Keep` 早退必须调 `clearPendingPurge()`，否则清完还挂着假警报 | [目录约定](AGENTS.md) |
| v1.2.72-1.2.73 | 2026-12-06 | 「本图要带什么／任务列表 显示不全」的真凶是**滚动条看不见**：本机 WebView2 视口 3378×1361 CSS px（300% DPI，物理窗口约 1126×454），侧栏高 1333 CSS 正好占满窗口，而默认滚条只有 4px CSS（≈1.3 物理像素）、颜色和 `#0d171c` 同族。把滚条加宽到 10px 换对比色（`#3d6f80`），并删掉 `#tasklist` 的 `max-height:260px; overflow:auto`（一个面板只许有一个滚动条）。另修：搜索无结果时 `tasksBox.hidden` 把整块连搜索框一起隐藏 → 改成「只在没搜索时才隐藏」，并给一句 `tnomatch` 提示 | [物品](docs/history-items.md)、[任务](docs/history-tasks.md) |
| v1.2.71 | 2026-12-06 | 小地图放大后跟随不居中：u/v 是相对**底图内容**的比例，centerOnArrow 却拿视口尺寸当系数 —— 横向 #map 宽 100% 碰巧相等所以看不出来，纵向按 v*(h-mh)*z 线性放大（海关 mh 只有视口高的 47%，放大 7 倍箭头偏出 1900px）。抽出 centerViewOn(u,v,zMin)，中心用视口、系数用 mapEl 尺寸，centerOnArrow/gotoZone/applyPointFocus 三份重复公式全部收口 | [小地图](docs/history-mini-window.md) |
| v1.2.70 | 2026-12-06 | 「本图要带什么」清单被自己的滚动条藏住：`#gearlist` 原来 `max-height:260px; overflow:auto`，一行 30px、6 条就 222px 直接超，而 WebView2 滚动条只有 4px 宽、颜色和面板底一样 —— 第 7 条以后就是「显示不全」。删掉这两条，整块跟着侧栏一起滚（与 `#taskcard` 同一条规矩：一个面板只许有一个滚动条） | [物品](docs/history-items.md) |
| v1.2.68-1.2.69 | 2026-12-06 | 撤离点短名改成 **132 条人工表**：v1.2.67 的「取前两字 + 撞名加长」算法跑出「军事基 / 通往军 / 走私者的 / 老加 / 塔科」这类残词，连改四轮规则都只是把残词换个位置 —— 中文出口名是「引导词 + 主体 + 类型词」，机器分不清哪几个字是主体。改成 `EXIT_SHORT_NAMES` 全表逐条定稿（编号只留数字、英文名不缩写、括号里的条件/派系标注不进短名），表外名字才走 `exitShortFallback()`。离线验证链：`_probe/exit_short.json` → `fix_short3.py` 写回 → `exit_verify.py` 从 app.js 反抠表查撞名，132/132 覆盖、仅灯塔那 1 组合法同名 | [任务](docs/history-tasks.md) |
| v1.2.64-1.2.67 | 2026-12-06 | 修「游戏里接了任务不自动读取」：日志的 `description` 事件其实是**接取任务**（`type:10`），原来被当详情刷新跳过，实测一局接了 8 个全丢；改成 accept 后只进「进行中」、不碰已完成，重启也补。同时：撤离点从全名改成 17px 点位小标签（编号/英文/汉字两字，同一出口的多条记录不再误判重名）；小地图跟随拆掉三道门（`clampView` 留半屏松弛、`centerOnArrow` 不再夹 `u/v`、`miniFollowTick` 不再要求 `z>1.02`），贴边时箭头真居中 | [任务](docs/history-tasks.md)、[小地图](docs/history-mini-window.md) |
| v1.2.62-1.2.63 | 2026-12-06 | 底图留白试改与回滚：查到 10 张底图内容确实没铺满自己的 viewBox（森林 94.3%×98.6%、储备站 98.3%×90.9%），按轴放大到铺满后**任务区块压在地形上的比例反而下降**（海关 98.2%→96.6%、森林 99.9%→98.5%），实测证伪、全量回滚，底图与 v1.0.0 逐字节一致；结论与判据写入 `docs/v1.2.62-svg-normalize-abandoned.md` | [打开](docs/v1.2.62-svg-normalize-abandoned.md) |
| v1.2.61 | 2026-12-06 | 一个目标不再画两个圈两个框：跨源配对加「一方点落在另一方区域多边形内 + 描述几乎一字不差」判据（不看距离），修掉徒步旅行 / 长路漫漫这类「覆盖整张图的区域目标」两边各画一遍；点位 684 → 682，其余 246 个任务点数未变 | [打开](docs/releases/v1.2.0.md) |
| v1.2.59-1.2.60 | 2026-12-06 | 体检精简：语音包 296 段 wav 24 MB → Opus 2.3 MB，安装包 46.8 MB → 24.7 MB（-47%）；两份只给生成器用的数据（task-steps / yx-taskpoints）不再嵌二进制、白名单 21→19；extracts.json 不再嵌两遍；删掉重复的 `POST /gamma/hotkey`、没人调的 `GET /phone/scan`、死函数 `fetchData`；修「第 undefined 步」（684 个点里 193 个没步骤号）和快捷键总开关「点了没反应」（回包缺 enabled）；voice 磁盘优先改用 exe 同级目录 | [打开](docs/releases/v1.2.0.md) |
| v1.2.54-1.2.58 | 2026-12-05 | 对齐滢汐 1.1.2：到站自动收起路线 + 目标在别层时给一条到楼梯的纵向路线 + 目标在二层/先找楼梯拼句；OCR 全角数字归一（``湿活 - ２`` 不再丢行）；扫不出来的行列出来而是不静默丢；更新时显示 0-100 百分比；全局快捷键面板（Ctrl+Alt+N/T/S/0-6，可改键）；底图缩略网格；配方悬停预览；要先拉闸的出口标闪电并高亮那句话；任务图点开全屏；商人好感门槛写进任务详情 | [打开](docs/releases/v1.2.0.md) |
| v1.2.44-1.2.53 | 2026-12-05 | 地图上直接写地名：新加油站 / 宿舍区 / 4S店 / 警察局 / 松木酒店 等 317 个地点名从悬停提示改成画在图上（字号恒定不随缩放变）；跟任务圈挤在一起时自动换到圆点另一侧，不会被藏掉；同名又几乎重合的重复录入才折成一条；修掉工厂/夜间工厂两张图地名一个都不画的静默 bug（数据键是 `factory`、程序 id 是 `factory4_day`） | [打开](docs/releases/v1.2.0.md) |
| v1.2.41-1.2.43 | 2026-12-05 | 图上只留一种点位：取消任务编号角标，只剩汉字圆圈；修掉工厂/夜间工厂/中心区21+ 三张图圆圈从未画出的静默 bug（点位脚本生成期把图名折成 factory/sandbox、输出没展开）；任务区域框只画屏幕上够大的（>16px），工厂每层只留最大一个；左下计数与图上圈数严格相等 | [打开](docs/releases/v1.2.0.md) |
| v1.2.39-1.2.40 | 2026-12-05 | 点位坐标系修正 + 重复标记清理：`yx-taskpoints.json` 改走 world 中转（以前直接拿她底图像素归一化，12 张图里 11 张偏 3%~10%，只有森林恰好对）；同一个位置不再同时画编号角标和汉字圆圈；同任务同步骤挤在一处的两个点并成一个圈；编号角标放大后不再变成巨圆 | [打开](docs/releases/v1.2.0.md) |
| v1.2.28-1.2.33 | 2026-12-05 | 任务详情接上 633 张本地目标图（点图全屏放大）；攻略 goals=0 的 252 个任务退回 objectives 原文；点位图与目标图去重 | [打开](docs/releases/v1.2.0.md) |
| v1.2.36-1.2.38 | 2026-12-05 | 「抓一张」识别重写：一行最多一件、槽位标签不再当物品、歧义别名不瞎猜、双尺度 OCR 合并、槽位类别收敛、小距离兜底 —— 同一张图 37 件虚报降到 23 件且可复现；每件物品显示 OCR 原文小字 | [打开](docs/releases/v1.2.0.md) |
| v1.2.34-1.2.35 | 2026-12-05 | 返回栈：系统返回键/侧滑不再直接退 App，逐层回（放大图 → 详情 → 本局）；顶部加 ‹ 返回键；APK 1.9 的 onBackPressed 转发 window.__back()，老页面有 nojs 兜底 | [打开](docs/releases/v1.2.0.md) |
| v1.2.27 | 2026-12-04 | 全部按 PVE 口径：物品价格默认 PVE 跳蚤价；任务源改用 `json.tarkov.dev/pve/`（自动剔除 23 个 PVP 赛季任务 + 4 段「新起点」）；近战武器门槛 2 万、删掉白名单 | [打开](docs/releases/v1.2.0.md) |
| v1.2.0-1.2.26 | 2026-12-04 | 手机行动面板；目标语义分流；界面紧凑化；新增「该捡」四组（任务/藏身处/钥匙/值钱） | [打开](docs/releases/v1.2.0.md) |
| v1.1.83 | 2026-12-03 | 用户报：「鼠标悬停在某个任务，有的其他任务的汉字图标会变成数字」。 | [打开](docs/releases/v1.1.83.md) |
| v1.1.82 | 2026-12-03 | 用户「执行」两件事：① 物品要标「必须战局中找到」；② 藏身处需求按自己盖到几级来算。 | [打开](docs/releases/v1.1.82.md) |
| v1.1.77-81 | 2026-12-03 | 背景：v1.1.71 把点位换成 `task-points.json` 合并库之后， | [打开](docs/releases/v1.1.77-81.md) |
| v1.1.73-76 | 2026-12-03 | 用户一句「可以」：把「任务要 + 藏身处也要」的那 81 个物品单独列成物价页的一个筛选标签… | [打开](docs/releases/v1.1.73-76.md) |
| v1.1.72 | 2026-12-03 | 用户一句「藏身处需求」：任务卡片里那枚物品 chip，除了「任务要 ×10」， | [打开](docs/releases/v1.1.72.md) |
| v1.1.71 | 2026-12-03 | 用户两条：① 任务要捡的物品做出来；② 界面里不许出现「滢汐」，点位两份数据合并优化。 | [打开](docs/releases/v1.1.71.md) |
| v1.1.69 | 2026-12-03 | 做什么：给任务进度加三张账本 —— `sources`（这条是谁写进来的）/ `gens`… | [打开](docs/releases/v1.1.69.md) |
| v1.1.68 | 2026-12-03 | 只是把上两个版本定版出包，代码无新改动。 | [打开](docs/releases/v1.1.68.md) |
| v1.1.67 | 2026-12-03 | v1.1.66 修好滚轮/双击/拖动/双指之后，还有一条：`render() | [打开](docs/releases/v1.1.67.md) |
| v1.1.66 | 2026-12-03 | 用户两条：「1.语音太频繁 2. 小地图不能缩放了，一缩放就重置大小」。 | [打开](docs/releases/v1.1.66.md) |
| v1.1.64-65 | 2026-12-02 | 用户报：「鼠标悬停小地图任务点的时候，任务图过大看不全」。真因两条， | [打开](docs/releases/v1.1.64-65.md) |
| v1.1.62-63 | 2026-12-02 | 用户报：「小地图里的背景和真实背景错位了」+ 一张实拍（小地图窗口右上，背景是静止深色块）。 | [打开](docs/releases/v1.1.62-63.md) |
| v1.1.61 | 2026-12-02 | 完整版见 `docs/v1.1.61-mini-transparent-drag.md`（A… | [打开](docs/releases/v1.1.61.md) |
| v1.1.60 | 2026-12-02 | 用户看过后说「实心按钮去掉得了」—— 他只在物理机上看，那个按钮是给串流场景留的， | [打开](docs/releases/v1.1.60.md) |
| v1.1.59 | 2026-12-02 | 用户明确「你可以让他继续对屏幕捕获隐身， | [打开](docs/releases/v1.1.59.md) |
| v1.1.58 | 2026-12-02 | 症状：v1.1.55 之后用户连问两次「小地图去哪了/我还是找不到」。 | [打开](docs/releases/v1.1.58.md) |
| v1.1.55 | 2026-12-02 | 用户诉求演变：「淡化填充色、墙线保持清晰」→「你这是单纯的变白，不是透明」。 | [打开](docs/releases/v1.1.55.md) |
| v1.1.54 | 2026-12-02 | 用户诉求：「透明度效果还是不好，需要做到淡化的是填充色，墙，边缘等线保持清晰度」。 | [打开](docs/releases/v1.1.54.md) |
| v1.1.52 | 2026-12-02 | 症状：v1.1.29 之后用户仍说「实际使用语音很怪」， | [打开](docs/releases/v1.1.52.md) |
| v1.1.29 | 2026-12-01 | 症状：`p-front-50`（「正前方，还有50米。」）开头一声沙沙的底噪； | [打开](docs/releases/v1.1.29.md) |
| v1.1.26 | 2026-12-01 | v1.1.2 上线后实测「进了新局、交了任务，页面半天没反应」，逐层定位后修掉这些。 | [打开](docs/releases/v1.1.26.md) |
| v1.1.2 | 2026-12-01 | 做什么：游戏里交了任务 / 任务失败，日志里有记录， | [打开](docs/releases/v1.1.2.md) |
| v1.1.1 | 2026-12-01 | 背景：`application_*.log` 本来就被 `raid.go` 读过（自动切图… | [打开](docs/releases/v1.1.1.md) |
| v1.1.0 | 2026-12-01 | 做了什么：路线面板多一个「语音」开关， | [打开](docs/releases/v1.1.0.md) |
| v1.0.9 | 2026-12-01 | 只清理，不改功能。 4.0 GB → 781 MB（-80%）， | [打开](docs/releases/v1.0.9.md) |
| v1.0.8 | 2026-12-01 | 根因：Go 的 syscall.NewCallback 槽位耗尽。 | [打开](docs/releases/v1.0.8.md) |
| v1.0.7 | 2026-11-30 | 拖动：窗口是无边框 `WS_POPUP`，客户区整个被 WebView2 子窗盖住， | [打开](docs/releases/v1.0.7.md) |
| v1.0.6 | 2026-11-30 | 小地图：`#inner` 与 `#inner svg` 的 `background:#121… | [打开](docs/releases/v1.0.6.md) |
| v1.0.5 | 2026-11-30 | 以前「任务步骤」和「滢汐任务点」这两层是拿全库任务生成的，只剔掉已完成的， | [打开](docs/releases/v1.0.5.md) |
| v1.0.4 | 2026-11-30 | 拿 00-27～00-28 那批真实截图逐页复跑，找到两条把任务吃掉的路（都不是翻页问题）： | [打开](docs/releases/v1.0.4.md) |
| v1.0.3 | 2026-11-30 | 以前滑块拖到最左是 25%， | [打开](docs/releases/v1.0.3.md) |
| v1.0.2 | 2026-11-29 | 根因：小地图窗口同时被两套东西往同一块分层面推帧 —— WebView2 自己的 | [打开](docs/releases/v1.0.2.md) |
| v1.0.0 | 2026-11-29 | 全文保留（首版功能清单）。 | [打开](docs/releases/v1.0.0.md) |

---

## 新增一个版本时怎么做

1. `docs/releases/` 下新建 `vX.Y.Z.md`：标题 → 一句话概述 → 分条改动 → 回指 `docs/history-*.md`。
2. 本文件「版本索引」表**最上面**加一行。
3. 涉及根因或踩坑的，写进对应 `docs/history-*.md`；`AGENTS.md` 只在**当前规则变了**时才动。
