# 任务与点位历史（v1.0.5 ~ v1.1.83）

任务识别、点位渲染、日志交任务这条线的历史。当前规则见工作区 `AGENTS.md` 的「扫任务链路」与「任务点位」两节。

已被拆到此处的段落：v1.0.5 点位只画已接任务、日志交任务同步指针、v1.1.69 代次账本（转生安全）、
v1.1.71 点位合并+要捡什么、v1.1.77~81 点位三处根因、v1.1.83 悬停汉字变数字。

相关文件：`docs/history/questlog-history.md`（日志增量解析与六处静默失败）、`docs/HANDOFF-任务步骤连线.md`。

---

## 攻略卡片滚不到底 —— 量一次不够，判据也不能猜（v1.2.78 - v1.2.82）

v1.2.77 加了 `revealTaskCard()`，用户还是报「点了没反应」。这一段把五版迭代里
**每一版为什么失败**记下来，因为三个坑各自独立、单独看都像「已经修好了」。

### 一、最终实现（v1.2.82，就是现在 `app.js:2403` 那版）

```js
function revealTaskCard() {
  const side = document.querySelector('#side');
  if (!side) return;
  stopTaskCardWatch();
  const align = () => {
    const s = side.getBoundingClientRect(), c = taskCard.getBoundingClientRect();
    if (c.top >= s.top && c.bottom <= s.bottom) return false;
    // 卡片比视口还高就对齐顶部（先看开头），装得下就对齐底部（整张都露出来）。
    side.scrollTop += (c.height > s.height) ? (c.top - s.top - 8) : (c.bottom - s.bottom + 8);
    return true;
  };
  align();
  const deadline = performance.now() + 1500;
  const tick = () => { taskCardAlignRaf = 0; align();
    if (performance.now() < deadline) taskCardAlignRaf = requestAnimationFrame(tick); };
  taskCardAlignRaf = requestAnimationFrame(tick);
  if (window.ResizeObserver) {
    taskCardWatch = new ResizeObserver(() => { if (taskCardWatch) align(); });
    taskCardWatch.observe(taskCard);
  }
  setTimeout(() => {
    if (!taskCardWatch) return;
    for (const ev of ['wheel', 'touchstart', 'keydown']) side.addEventListener(ev, abort, {passive: true, once: true});
  }, 0);
  clearTimeout(taskCardWatchTimer);
  taskCardWatchTimer = setTimeout(stopTaskCardWatch, 3000);
}
```

### 二、三个坑（按踩到的顺序）

**坑 1：只对齐顶部 → 底部被切。** v1.2.77 无条件 `c.top - s.top`。实测卡片高 **954px**、
`#side` 视口高 **1299px**，装得下，本该整张露出来；对齐顶部之后下面还是被切掉一截。
改成「装得下对齐底部、装不下对齐顶部」。

**坑 2：只量一次 → 量到的是半成品高度。** 卡片打开当时高 **896px**，150ms 后变成 **954px** ——
`renderTaskNeeds()` 要等 `/task-needs` 回来才插物品 chip，攻略图 `<img loading="lazy">` 也要等。
只量一次会用 896 去判「比视口高」（当时判反了），等它长到 954 就再也追不上。
用 `requestAnimationFrame` 连追 1.5 秒 + `ResizeObserver` 兜底，实测 150ms 后稳定：
```
sync-after-open  scrollTop 1322  card 460~1356   (视口 65~1364)
t150 起          scrollTop 1380  card 402~1356   稳定到 t600
```

**坑 3（最贵）：拿 `scrollTop` 的变化当「用户接管」→ 第一帧就自我取消。**
v1.2.79/1.2.80 写成「每帧记下我设的值，下一帧发现 `scrollTop` 和我记的不一样就停手」。
看起来天经地义，实际必挂：**按钮 click 之后浏览器自己会把获得焦点的按钮滚进视野**，
那一跳改掉 `scrollTop`，于是在第一帧就判定「用户接管了」并退出 —— 用户看到的就是完全没滚。
放手只认真正的用户输入事件：`wheel` / `touchstart` / `keydown`。

**坑 3 的补丁：不许挂 `pointerdown`。** 想当然会加 `pointerdown`（用户一按就停手），
但点「攻略」按钮那一次的 `pointerdown` 会冒泡到 `#side`，监听一挂上就把自己刚做的对齐取消掉。
而且这几个监听必须 `setTimeout(…, 0)` 延后一拍再挂，避开同一次点击事件链。

### 三、验证（真页面 `page.evaluate`，v1.2.82）

| 场景 | 结果 |
| --- | --- |
| 点第一行「攻略」（`健全替代`） | `scrollTop 1380`，卡片 402~1356，视口 65~1364 → 整张露出来 |
| 再点一次（已可见） | `scrollTop` 1380 → 1380，**一点不动** |
| 程序重渲染 `openTaskCard(task)` 不传 reveal | 先手动摆到 200，仍是 200（负控） |
| 用户滚轮后 `scrollTop` | 手动设 100 后 `wheel` → 停在 100（不抢滚动） |
| 观察者自然过期（3.5 秒后） | `taskCardWatch=false`，`taskCardAlignRaf=0` |

截图：`docs/shots/v1.2.82-攻略卡片自动滚入视野.png`（`#side` 300×1299，卡片整张可见，
上面是「生存者之路 - 鹏鹞 进行中」和三个折叠段，下面是完整攻略）。

### 四、教训（已写进 `AGENTS.md`）

1. **对齐方向要由「装不装得下」决定**，不是一律顶推。同理任何「滚到可见」都要先问
   「目标比视口高吗」。
2. **打开后才异步填充的元素，不能只量一次。** 判据：`/task-needs`、懒加载图、任何 `fetch`
   回来才插 DOM 的块。追帧 + `ResizeObserver` 是标准配方，别靠 `setTimeout` 猜一个延时。
3. **「用户接管」只认输入事件，不认状态差异。** 浏览器会在 click 后自己滚（聚焦元素进视野）、
   会在 `scrollIntoView` 后再补一次，任何「值变了就是我错了」的判据都会被它骗。
4. **挂在自己容器上的指针类监听，要考虑触发它的那次点击是否冒泡上来。** 必要时延后一拍挂。

---

## 任务栏折叠 + 攻略卡片滚进视野（v1.2.76 - v1.2.77）

用户：「任务栏位加个未接取的类似已完成的下拉隐藏，不然看攻略要拉到最下面太多了」。

### 一、未接取也折起来（v1.2.76）

`renderTaskList()` 原来只分 `open / locked / finished` 三组，`open` 里 `active` 与 `ready` 混排
（只按 `taskStatus(b) === 'active'` 排一次序）。海关一次 40+ 条可接、全图 90 条，
`#tasklist` 实测高 **28476px**，把「本图要带什么」和攻略卡片推到几百行之外 ——
用户说的「要拉到最下面」就是这个。

改成四组，只有 `active` 直接铺：

```js
const active = [], ready = [], locked = [], finished = [];
// …
if (ready.length)    taskList.append(taskSection('未接取 · 可接但还没勾进行中 (' + ready.length + ')', ready, 'ready', force));
if (locked.length)   taskList.append(taskSection('未解锁 · 先完成前置才会出现在上面 (' + locked.length + ')', locked, 'locked', force));
if (finished.length) taskList.append(taskSection('已完成 (' + finished.length + ')', finished, 'done', force));
```

`taskSection(title, tasks, key, forceOpen)` 的第 4 参只影响这一次渲染：

```js
box.open = forceOpen || !!taskSecOpen[key];
// forceOpen（搜索时）只影响这一次渲染，不写回 taskSecOpen ——
// 否则搜一次就把「默认收起」永久改成展开了。
if (!forceOpen) box.addEventListener('toggle', () => { taskSecOpen[key] = box.open; });
```

`taskSecOpen` 也从 `{locked, done}` 扩成 `{ready, locked, done}`，三个默认全 `false`。

**实测（v1.2.76，海关 bigmap）**：三段各 25px（`未接取 (90) / 未解锁 (106) / 已完成 (40)`），
直接铺的 `.trow` 16 条、`#tasklist` 高 1975px（省 26501px）。
搜索「检查」→ 两段自动 `open:true`、只剩 1+1 行；清空后回到 3×25px，
`taskSecOpen` 仍是 `{ready:false,locked:false,done:false}`（`forceOpen` 没写回）。

### 二、点「攻略」后卡片不滚到可见（v1.2.77）

`#taskcard` 挂在 `<section id="tasks">` 的最下面，上面依次是任务列表和「本图要带什么」。
点第一行任务的「攻略」，卡片出现在 **2462px** 处，而 `#side` 视口是 14~1313 ——
`openTaskCard()` 末尾只做了 `taskCard.hidden = false`，页面纹丝不动，用户看到的是「点了没反应」。

新增：

```js
function revealTaskCard() {
  const side = document.querySelector('#side');
  if (!side) return;
  const s = side.getBoundingClientRect(), c = taskCard.getBoundingClientRect();
  if (c.top >= s.top && c.bottom <= s.bottom) return;   // 已经在视野里就不动
  side.scrollTop += c.top - s.top - 8;
}
```

`openTaskCard(task, reveal)` 加了第二参，只有用户主动点的两处传 `true`：
点任务名（`name.onclick`）与「攻略」按钮（`taskButton('info', …)`）。
`commitTasks()` / 进度轮询 / `task-guides.json` 加载完的自动重渲染都不传 ——
用户正看着别处，不该被强制拉走。

**实测（v1.2.77）**：
- 正控 1：滚到顶 → 点第一行「攻略」→ `scrollTop 1327`、卡片 `450~1346` 落在视口 `65~1364` 内，可见。
- 正控 2：展开「未接取」段（87 行）→ 点段里第一行任务名 → `scrollTop 14360`、卡片 `921` 起，可见。
- 负控：`openTaskCard(task)`（不传 reveal）→ `scrollTop` 不变（0）；已在视野内再点一次 → 不再跳动。

### 教训

- **「点了没反应」先量几何，别猜事件没绑上**：`cardTop 2462` vs `sideBottom 1313` 一眼定案。
- **滚动本身要区分「用户主动」与「程序刷新」**：同一个 `openTaskCard` 被六处调用，
  只有两处是人的意图；给自动重渲染也加 `scrollIntoView` 会把正在看别处的用户拽走。
- 同一轮还确认了 `#gearlist` / `#tasklist` / `#side`「一个面板只许有一个滚动条」这条规矩继续有效，
  任务列表这次是第三处收口（`#tasklist` 原来也有 `max-height:260px; overflow:auto`，v1.2.72 删的）。

## 接任务不进日志同步（v1.2.64 - v1.2.65）

用户：「另外，我游戏中接的任务没有自动读取」。

### 根因：把「接到任务」当成「详情刷新」丢掉了
游戏日志的聊天通知里有三种 l10n 字段，对应三种语义：

| templateId 后面的字段 | 语义 | JSON `type` |
|---|---|---|
| `successMessageText` | 交任务成功 | 12 |
| `failMessageText` | 失败 / 超时 | 11 |
| `description` | **接到任务** | 10 |

`parseQuestLines` 原来写的是 `if field == "description" { continue }`，理由是「那只是任务详情刷新」。
于是**接了任务永远不进「进行中」**，玩家看到的就是「接的任务没反应」。

实测 2026-12-06 13:50 那一局（`log_2026.12.06_13-05-25_1.3.5.1.48982/…output_000.log`）：
1 条 `successMessageText` + **8 条 `description`**，进度里这 8 个一个都没有。
全库 1136 条事件的分布：`description` 580、`successMessageText` 488、`failMessageText` 68，
`kind × type` 一一对应，零例外。

### 判据只有 l10n 字段名
`"text"` 字段**区分不了**三类 —— `successMessageText` 那边也是 `"quest started"`
（500 条 description + 428 条 success 全是这句）。只看 `text` 会把交任务当成接任务。

### 改法（三处，缺一处就白改）
1. `parseQuestLines`：`description` → `questAccept`，不再 `continue`。
2. `parseQuestApply`：新增 `case questAccept` —— 只往 `active` 里加，**不碰 done**；
   `done[id]` 或 `active[id]` 已存在就跳过（天然幂等）。`questSyncResult` 加 `Accepted` 字段。
   台账走 `markSourceForce(&state, id, srcLog, ev.Time)` —— 它保证 manual / shot 不被降级成 log。
3. `questStartupScan`：**accept 不标 seen**。历史里 accept 是「现在还挂着的任务」这一现状，
   标了 seen 就再也补不进来；不标的话靠 `active` 判重，不会重放成堆。
   done / fail 照旧标 seen（那两类是历史结论，重放会改乱进度）。

### 验证
- 重启后 `POST/GET /quest-events?apply=1` 第一次返回 `accept=8`，`tasks-selected.json` 的
  `ids` 从 51 → 59，`sources` 里 8 条全是 `log`；再连轮询两轮 `changed:false`（幂等成立）。
- `go test`：`TestParseQuestLines` 的期望从 2 条改成 3 条（完成 + 接取 + 失败），
  `TestQuestStartupScanDoesNotApply` 改成「预热后只该剩那 1 条接任务未应用」。
  旧断言「description 不算」本身就是这个 bug。

---

## 撤离点从全名改成点位小标签（v1.2.65 - v1.2.67）

用户：「撤离点做成类似任务点这种点位，显示全名字太长了」。

### 改法
- `renderExtracts()`：`label.className = 'exit pin ' + facet`，文本走 `shortExitNames(pins)[i]`，
  不再插 `<i class="dot">`；`label.title` 第一行仍是**全名**，后面才是派系与条件。
- `placeExitLabel()` 开头早退：`.pin` 不参与贴边夹取，直接
  `translate(-50%,-50%) scale(var(--inv,1))`（与任务圆圈同一套屏幕像素恒定）。
- `deconflictExitLabels()` 开头 `filter(el => !el.classList.contains('pin'))` ——
  点位形态叠在一起是真实地形重叠，强行错位反而失去定位意义。
- `app.css` 加 `.exit.pin` 一族：17px 高、`min-width:17px`、圆角 9px、字号 10.5px 粗体，
  三派系配色（PMC `#8ff0b5` / Scav `#f5c065` / 共用 `#7fd8ee`），
  `.cond` 虚线框、`.pref` 黄环、`.swneed::after` ⚡。

### 短名规则（`shortExitName`，四种分支）
实测 `extracts.json` 里 132 个名字后定的：
1. 编号出口（`ZB-1011` / `D-2`）→ 只留编号；
2. 短英文词 + 中文（`Scav` / `RUAF` / `UN`）→ 留英文词，地图上比「营地 / 大门」好认；
3. **长**英文词 + 中文（`Cardinal公寓停车场`）→ 改取汉字头两字（`公寓`），
   留 `Cardi` 这种残词既不认得出也不省地方；
4. 纯中文 → 去掉「通往 / 前往 / 去往」引导词后取头两字。
   不去前缀的话海关三个「通往X的铁路」全变「通往」，图上三个一模一样的点。

### 同图重名：按唯一全名去重，不是按点
`exitShortNames(pins)` 整批算：以另一个出口全名为前缀的取剩余部分
（`拖车停车场工人棚屋` → `工人`），仍重就逐字加长，上限 6 字，再不行退回全名。

**第一版按点去重，被同一出口的多个楼层记录骗了**：老加油站 / RUAF路障 / ZB-1011 / 拖车停车场
在 `extracts.json` 里各有两条（span 0.9‰~45.8‰，其实是同一个出口录了两次），
按点去重把它们当成互相冲突，一路加长到退回全名，整张图又变回长名字。
全库同名重复组 10 个：bigmap 4（ZB-1011 / 老加油站 / RUAF路障 / 拖车停车场）、
interchange 1（铁路撤离点）、shoreline 1（通往海关的路）、woods 2（郊区 / UN路障）、
factory4_day 1 + factory4_night 1（3号门）。

### 验证
真机海关 30 个撤离点：全部 30 个是 `.pin`，无一个超过 4 字，重名只剩
同名的两条（`1011` / `老加` / `RUAF` / `拖车` 各 2 条，都是同一出口的两条记录）。
样例：`ZB-1011→1011`、`走私者的船→走私者的`、`Scav检查站→Scav`、
`通往港口的铁路→港口`、`军事基地检查站→军事基`、`拖车停车场工人棚屋→工人`。

### 这套规则被用户当场退回（v1.2.68 → v1.2.69）

上面那四种分支跑出来的短名里，`军事基`、`通往军`、`走私者的`、`老加`、`塔科`、`死胡`、`攀岩`
全是残词。中间试过四轮补规则：加类型词表、派系词优先、不硬截两字、主体太长就先说类型词 ——
每轮都只把残词挪个位置，始终有 20~30 条读不出。

**结论：中文出口名是词组，不是无结构字符串，规则化必然产生残词，只能人工逐条定。**
出口名的结构是「引导词 + 主体 + 类型词」（`通往 / 军事基地 / 检查站`），该砍的是引导词和
类型词，**主体一个字都不该被砍**；机器分不清哪几个字是主体，人一眼就知道。

## 撤离点短名改成 132 条人工表（v1.2.69）

### 实现
- 删掉整套算法：`exitNameParts` / `exitNameLadder` / `cleanExitCandidates` /
  `exitShortNames` / `EXIT_SHORT_MAX` / `EXIT_SHORT_KEEP` / `EXIT_FACTION_WORDS` /
  `EXIT_GENERIC_TYPES`（grep 确认零残留）。
- `app.js:294` `const EXIT_SHORT_NAMES = { 'ZB-1011': '1011', … }` —— **132 条**，
  覆盖 `extracts.json` 全部唯一名。表头注释写清「人工定稿、别改回算法」与新图新出口怎么补。
- `app.js:436` `exitShortFallback(name)`：去尾部括号 → 去「通往 / 前往 / 去往」→ 去「的 / 之」
  → ≤4 字原样 → 否则按 `EXIT_TYPE_WORDS`（29 个）取类型词 → 否则 `body.slice(0,3)`。
  只给表里没有的新名字兜底用。
- `app.js:447` `exitShortName(name)` = 表命中优先、否则 fallback。`renderExtracts()` 直接调它，
  不再整批算 `shortExitNames(pins)`。

### 定稿要点
- **≤4 字原样（46 个）**：老加油站 / 下水道 / 灯塔 / 隧道 / 郊区 / 院子 / 十字路口 /
  峭壁斜坡 / 码头的船 / 山边地堡 / 铁路桥 / 装甲列车。
- **砍引导词 + 类型词、留主体**：通往港口的铁路→`港口`、通往塔科夫的铁路→`塔科夫`、
  通往军事基地的铁路→`铁路`（三条铁路都叫「铁路」会和别的撞，故按类型词收）、
  军事基地检查站→`检查站`、通往海关的路→`海关路`、通往灯塔的路→`灯塔路`。
- **编号只留数字**：`ZB-1011/1013/014/016 → 1011/1013/014/016`、`走私者地堡 (ZB-1012) → 1012`；
  `D-2` 是完整编号，整串保留（拆成 `2` 会和 2 号门混）。
- **英文名不缩写**：`Pinewood` / `Klimov` / `Svetliy` / `EMERCOM` / `Mira` / `Scav` / `RUAF` /
  `UN路障`。缩写（`Pine` / `Klim`）比全拼更难认，多占两三个字符不值。
- **括号里的条件 / 派系不进短名**：`(信号弹)`、`(合作撤离点)`、`(PMC)`、`(载具撤离点)`。
  这类标注要么人人都要（信号弹）、要么已经由配色区分（PMC / Scav），写进去等于没写。
- **同图撞名手工分开**：bigmap 的 `检查站`（军事基地检查站）/ `Scav`（Scav检查站）/
  `铁路`（通往军事基地的铁路）/ `铁路通道`（铁路通道）、`拖车`（拖车停车场）/
  `工人棚屋`（拖车停车场工人棚屋）；interchange 的 `铁路`（铁路撤离点）/ `河畔之路`。

### 唯一保留的同图同名
灯塔 `通往海岸线的路（PMC）` 与 `通往海岸线的路` 都叫 **`海岸线`** —— 同一出口的 PMC / Scav
双记录，`u/v` 差 0.00002 / 0.00004（0.02‰）完全重合。这是正确的，不是漏改。

### 离线验证（不重启 exe）
用户明确说过在电脑上用、不要总弹窗，所以验证改成全程离线：
1. `_probe/exit_short.json` —— 132 条 `全名→短名`，**人工维护的唯一真源**。
2. `_probe/fix_short.py` / `fix_short2.py` / `fix_short3.py` —— 把 json 写回 `app.js` 的
   `EXIT_SHORT_NAMES` 整段（`fix_short3.py` 是最终版，正则替换 `const EXIT_SHORT_NAMES = {…};`）。
3. `_probe/exit_verify.py` —— **从 `app.js` 反向抠表**（不信 json），复刻 fallback，按
   `extracts.json` 的每个 `(map, image)` 组合查同图撞名，结果写 `_probe/exit_verify.txt`。
   实测：**表内 132 条、覆盖 132/132、未覆盖 0、撞名只剩灯塔那 1 组合法同名**。
4. 最后才真机跑一次（v1.2.69 pid 17728）：13 张图的短名与表逐条一致；DOM 抽查
   `class="exit pin pmc"`、`text="1011"`、`title="ZB-1011"`；
   胶囊宽度 4 字 51px、3 字 30~38px、1~2 字 30px（海关 30 个点）。

### 踩坑
- `pwsh` 里 `python - <<'PY'` heredoc **不支持**，报「重定向运算符后面缺少文件规范」。
- PowerShell `>` 重定向 Python 输出会写成 **UTF-16LE**，读文件工具判成 binary。
  正确做法是 Python 里 `open(p,'w',encoding='utf-8').write(...)`。
- `_probe/patch_short.py` 第一行误写成 `// -*- coding:` → `SyntaxError: invalid syntax`。
- `page.evaluate` 里可以直接写 `exitShortName(...)`（与 `app.js` 同一 IIFE 作用域），
  实测 `typeof exitShortName === 'function'`；但 `bcdp_js` 单独调会拿到 `{}`。


---



用户：「地图区域能不能加一下，例如新加油站，宿舍楼 4S店 警察局」。

### 数据本来就有，只是从来没画出来
`yx-markers.json` 里 `c === '地图标注'` 的那批点位就是地名，共 **600+ 条**，一直躺在文件里。
此前 `yxNode()` 只给它画一个 3.4px 的绿点，名字塞在 `<title>` 里等鼠标悬停 —— 等于图上没有地名。
底图 SVG **不含**任何中文地名（`maps/Customs.svg` 里 96 个 `<text>` 全是「101 / 103 / wc」这类房间号），
所以地名只能来自这份数据，没有第二条路。

各地图地名条数：`bigmap` 24、`factory` 19、`interchange` 11、`laboratory` 81、`lighthouse` 23、
`rezervbase` 32、`sandbox` 3、`shoreline` 20、`tarkovstreets` 35、`woods` 20、`icebreaker` 49、`labyrinth` 0。
用户点名的四个都在：**新加油站**（海关 0.2698, 0.5872）、**宿舍区**（海关 0.4624, 0.8467）、
**4S店**（街区）、**警察局**（街区与海岸线各一个）。

### 字号恒定：三层坐标换算
地图整层是 `scale(view.z)` 出来的，文字若按 viewBox 单位写死就会跟着放大糊成一屏。
换算链 `local --(1/z)--> viewBox --(z/per)--> 屏幕`，所以 **1 local 单位 = 1/per 屏幕像素**，
「屏幕多少像素」写成 viewBox 量时都要乘 `per`：

```js
const PLACE_LABEL_PX = 11;      // 屏幕字号
const PLACE_LABEL_GAP = 3.4;    // 圆点边缘到文字的间距（屏幕像素）
t.setAttribute('font-size', (PLACE_LABEL_PX * per).toFixed(3));
t.setAttribute('transform', 'translate(cx cy) scale(' + (1/view.z).toFixed(4) + ')');
```
实测 z=1/2/4 时屏幕字高 15/14/16 px（`font-size` 属性恒为 6.158，`transform` 的 scale 依次 1.0/0.5/0.25）。

### 换侧而非隐藏（这条规则改过三次，别退回去）
撞上任务圈或别的地名时，把文字换到圆点的另一侧，**八个方向**依次试，取重叠面积最小的那个：

```js
const PLACE_SIDES = ['r', 'l', 'b', 't', 'rb', 'lb', 'rt', 'lt'];
function layoutPlaceLabel(t, side)   // 两处共用：跟随缩放 + 挑方向，别各写一份 x/y
```
中间那版是「八个方向都撞就 `display:none`」，结果街区西侧「博物馆 / 调解室 / 金融办公室」
永远不显示 —— 那一片楼宇密集、任务圈十几个，任何方向都躲不开。
**地名消失比轻微压字更糟**：压住了还能认出个大概，消失了就完全不知道这地方叫什么。

### 同名重复只折「几乎重合」的
源数据有真正重复录入：破冰船同一层「轮机舱」4 条、实验室「绿旋」「蓝旋」各 3 条、坐标完全一样。
但**同名但分开的是真实店铺** —— 街区「药店」3 家、「超市」4 家，海岸线「蓝铁皮工地」2 处。
阈值 **26 屏幕像素**（`DUP_PX = 26`）：肉眼这就是一坨，折掉没有信息损失。
一开始写的是 70px，把「药店」「超市」也折了，明显错。

```js
const DUP_PX = 26;
const namePos = new Map();
for (const t of nodes) {           // 距离用圆点的屏幕矩形量，别拿 dataset 的 local 坐标算
  const bb = t.previousSibling.getBoundingClientRect();
  ...
}
```

### 三个踩过的坑
1. **`<title>` 不能放进 `<text>`**：`textContent` 会把两者拼起来，读出来变成「Scav地堡Scav地堡」，
   去重叠排序按 `textContent.length` 也全错。悬停提示挂在圆圈上就够。
2. **`display:none` 内联写法会压掉 `.hide-label` 的 CSS**：关掉地名再打开，被收起的那些字仍然不显示。
   改成 `.overlap` / `.dup` 两个独立 class 判据（`app.css` 里各自一条 `display:none`）。
3. **`yx-markers.json` 的键是 `factory` / `sandbox`，程序 id 是 `factory4_day` / `factory4_night` / `sandbox_high`**
   → 工厂两张图 19 个地名一个都不画。与 v1.2.41 那个 `task-points.json` 静默 bug 同源。
   修法 `POI_MAP_FALLBACK` + `poiRowsOf(name, mid)`，**只在精确键取不到时才回落** ——
   `loot.json` 两种键都有，无条件回落会把两份数据叠着画两遍。

### 验证（v1.2.53，pid 21884）
14 张图逐张扫 `visible === total - dup` 全部成立：
`bigmap` 24/24、`factory4_day` 19/19、`factory4_night` 19/19、`sandbox_high` 3/3、`sandbox` 3/3、
`interchange` 11/11、`laboratory` 81→74（7 条同名重合）、`lighthouse` 23/23、`rezervbase` 32/32、
`shoreline` 20/20、`tarkovstreets` 35/35、`woods` 20/20、`icebreaker` 49→46（3 条轮机舱）、`labyrinth` 0。
开关联动：`layerState.yx_label=false` → 可见 0；改回 true → 全部回来。

---

## 只留一种点位标记 + 工厂/中心区点位缺失（v1.2.41 - v1.2.43）

用户上一轮报完「重复点位」之后接着问：「这个数字标点一定还要存在吗，不能确定好点位之后只留一种点位吗」。
照做，把 `#quests` 的编号角标层整个取消。动手时又挖出一个更严重的静默 bug：
**工厂、夜间工厂、中心区21+ 三张图的任务圆圈一个都没画**。

### 一、三张图的圆圈从来没画出来（`MAP_ALIAS` 生成期折叠）

`tools/gen_point_merge.py` 里有一张 `MAP_ALIAS`：

```python
MAP_ALIAS = {"factory4_day": "factory", "factory4_night": "factory", "sandbox_high": "sandbox"}
```

它在**生成期**就把三张图折成 `factory` / `sandbox`，输出文件里便只剩这两个键。
而前端 `renderDots` 读的是 `poiData.tasksteps[mapID]`，mapID 是 `factory4_day` /
`factory4_night` / `sandbox_high` —— 取到空数组，于是这几张图上只剩数字角标。

实测证据（切到工厂）：

```js
((poiData.tasksteps||{})[mapID]||[]).length   // 0
((poiData.tasksteps||{})['factory']||[]).length // 55
```

这解释了用户为什么觉得「只有数字、没有圆圈」：在那三张图上确实只有数字。

改法：生成期仍合并（否则同一批数据会被处理两遍），**输出期再展开**：

```python
OUT_ALIAS = {
    "factory": ["factory4_day", "factory4_night"],
    "sandbox": ["sandbox", "sandbox_high"],
}
targets = OUT_ALIAS.get(mp) or [mp]
for key in targets:
    out_maps.setdefault(key, []).extend(arr)
```

**统计段要用合并后的 `maps`，不是 `out_maps`**，否则工厂、中心区的点数会被数两遍，
打印出来是 604 却写着「合并 12 张图、输出 14 个键」之外的怪数。

重跑结果：输入 1189 → 输出 604（我们 85 / 她 167 / 两边合成 352），带楼层 522/604（86%），
合并图数 12、输出图键 14、任务 246。文件里的键变成
`{bigmap 92, factory4_day 55, factory4_night 55, icebreaker 10, interchange 38, laboratory 12,
labyrinth 17, lighthouse 58, rezervbase 53, sandbox 25, sandbox_high 25, shoreline 79,
tarkovstreets 105, woods 60}` —— 总行数 684（含展开），去重后真实点仍是 **604**。

覆盖率对账（597 个 zone 到同任务最近圆圈的距离）：

| 版本 | 落在 12‰ 内的 zone | 比例 |
| --- | --- | --- |
| 改前（按 map id 严格匹配） | 507 / 597 | 84.9% |
| 改后 | 594 / 597 | **99.5%** |

剩下 3 个都是「同一目标多个备选位置」，不是漏画：`bigmap 无主货物` 的
「在海关找到第三批 TerraGroup 特殊货物」挂了 7 个备选 zone（圆圈落 6 个，差 12.4‰）；
`tarkovstreets 观察员` 的 Concordia 公寓狙击点差 15.3‰、红色桌子藏匿点差 20.7‰。

### 二、取消数字角标（`app.js`）

- 常量 `QUEST_MARK_MERGE_R` 改名 `QUEST_AREA_SAME = 0.012`，语义只剩「这一处是否已被圆圈占住」；
  新增 `QUEST_AREA_MIN_PX = 16`。
- 新增 `zoneAreaBig(zone)`：`poly` 少于 3 点返回 false；按 `poiPer()` 把包围盒换算成屏幕像素，
  宽或高任一 > `QUEST_AREA_MIN_PX` 即算够大。新增 `zoneArea(zone)` 返回包围盒面积（归一化单位）。
- `renderQuestMarks()`：`questPins.replaceChildren()` 之后**不再往里 append 任何东西**，
  `#questPins` 恒空；`#quests` 只画两种框：
  1. **别的楼层**：按 `zoneFloorKey` 分组，每层只取 `zoneArea` 最大的那个且要够大，
     虚线 `stroke-dasharray 3 3`、`stroke-opacity .16`，`<title>` 写「目标在 X，不在当前楼层」。
  2. **当前楼层**：`coveredByStep(steps, zone)` 为真跳过，`!zoneAreaBig(zone)` 也跳过，
     剩下的画实心框。
- 删掉 `taskNumber(task)`（取消角标后无人调用）。
- `countLayer('quests')` 改成 `document.querySelector('#quests').childElementCount`。
- `index.html` 图层开关文案「任务点」→「任务区域框」。

**为什么小框一律不画**：597 个 zone 的长边中位数只有 9.3‰、52% 落在 0~10‰，
换成屏幕像素只有 2.5~9 px。把它们画出来就是一团脏点 ——
等于把刚要取消的「第二种点位」又造回来。工厂 4 层每层挂十几个小 zone，
逐个画虚线更是一片噪声（`factory4_day` 28 个框 → 13 个）。

### 三、数字与圈数对齐（v1.2.43）

`mergeNearSteps` 之后还要按 `p.u.toFixed(3)+','+p.v.toFixed(3)` 再折一次：
`renderDots` 里**不同任务**落在同一格会合成一个圈，不去重就出现左边写 81、图上 78。
14 张图逐张核对，改后全部 `计数 === 圆圈数`。

### 四、验证

14 张图逐张跑（注入 `window.__r` 异步扫 → 等 15s → 读回）：

| 图 | 数字角标 | 区域框 | 圆圈 | 计数一致 |
| --- | --- | --- | --- | --- |
| bigmap | 0 | 0 | 78 | ✅ |
| factory4_day | 0 | 13 | 17 | ✅ |
| factory4_night | 0 | 11 | 13 | ✅ |
| interchange | 0 | 0 | 38 | ✅ |
| laboratory | 0 | 5 | 1 | ✅ |
| labyrinth | 0 | 0 | 17 | ✅ |
| lighthouse | 0 | 0 | 52 | ✅ |
| rezervbase | 0 | 0 | 42 | ✅ |
| sandbox | 0 | 0 | 24 | ✅ |
| sandbox_high | 0 | 0 | 23 | ✅ |
| shoreline | 0 | 0 | 75 | ✅ |
| tarkovstreets | 0 | 0 | 93 | ✅ |
| woods | 0 | 0 | 55 | ✅ |
| icebreaker | 0 | 0 | 0 | ✅ |

**全 14 张图 `#questPins .qpin` 恒为 0**。截图：`_probe/phone-num-gone.png`（海关宿舍区）、
`_probe/phone-factory-nonum.png`（工厂地下层）。

### 五、坑

- **本机没有 `node`**，`node --check app.js` 用不了。语法只能靠浏览器加载后探测函数是否存在，
  `typeof taskNumber === 'undefined'` 这类判据比肉眼可靠。
- `bcdp_script` 会报 `"value.code" is not a declared property`，**不可用**。批量跑图要
  注入 `window.__r = {done:false, rows:[]}` + 异步 IIFE，`bcdp_wait op=duration ms=15000`，
  再读 `JSON.stringify(window.__r)`。直接 `await` 长循环会让 `bcdp_js` 返回 `{}`
  或者整个浏览器进程退出。
- 图 id 列表用 `Object.keys(MAP_NAMES)`；`allMapsList` / `mapsData` 都不存在。
- 切图必须 `await fetch('manual-map?id='+m, {method:'POST'})` 再等 900ms。
  只改 `mapID` 变量会画出「圆圈贴在错误底图上」的假象。
- 数据文件是磁盘优先热替换，改 `task-points.json` 不必重新出包；
  `app.js` / `app.css` / `index.html` 是 `//go:embed`，**必须重新出包**。

---

## 点位坐标系错位 + 重复标记（v1.2.39 / v1.2.40）

用户报的是两句：「有几个点位不准，例如铁鸟坠落的第二个」「还是有好几个重复点位，例如金色失物」
「放大后还是有数字点位」。三句对应两处根因，一处数据、一处样式。

### 一、`yx-taskpoints.json` 的坐标系一直是错的

`tools/convert-yx-taskpoints.py` 早先直接 `u = x / floor.width`、`v = y / floor.height`。
她的 `x/y` 是**她自己底图的像素**，而各张图底图尺寸和我们的 `maps/*.svg` 都不一样
（海关 2400×1200、森林 2800×2800、海岸线 1700×1100）。归一化出来的值是「她底图坐标系」，
贴到我们底图上就整体偏移。

**只有森林看起来是对的**，因为她的森林恰好 2800×2800，和 eftarkov 用的一致 ——
于是那个 bug 藏了很久。铁鸟坠落第二个点（伐木场白厂房门口那辆皮卡后备箱里的陀螺仪）
落在白厂房西北 3% 的空地上，用户就是这么发现的。

改法：和 `tools/convert-yx-markers.py` 完全一致，走 world 中转：

```
她的 (x, y) --locator 反解--> world (wx, wz) --maps.json 标定--> 我们的 (u, v)
```

她每张图的 json 都带 `locator`（`originX/originY/xFromX/xFromZ/yFromX/yFromZ`），
允许带旋转，所以解 2×2 线性方程组，不写死常数。

验证：修完后铁鸟两点 `(0.29254, 0.62054)` / `(0.41841, 0.63624)`，
到「USEC检查站」`(0.28779, 0.62621)` 与「白厂房」`(0.40475, 0.64024)` 分别 7.4‰ / 14.2‰，
和攻略图的 tip（「USEC检查站旁的黑车里」「伐木场白厂房门口的破卡车后备箱里」）对上了。
`GET /task-points.json` 与磁盘完全一致，说明图层是磁盘优先、热替换，不用重新出包。

**连带作废的数字。** `tools/gen_point_merge.py` 里那些「同一步骤中位偏差 33.7‰ / p80 74.1‰ /
p90 97.7‰」全部是在错位坐标系下量的，已换成重测值（489 个样本）：

| 分位 | p25 | p50 | p75 | p80 | p90 | p95 |
|---|---|---|---|---|---|---|
| 距离 | 2.2‰ | **4.1‰** | 10.0‰ | 15.7‰ | 35.1‰ | 137.9‰ |

半径覆盖：10‰ 75%、15‰ 79%、30‰ 88%、50‰ 92%、80‰ 93%、120‰ 94%。
分区间看配对质量（`sim` = 描述相似度，`DESC_MIN=0.8` 以上才真配对）：
15~30‰ 40 对 sim≥0.8 占 90%、30~50‰ 20 对 95%、50~80‰ 8 对 88%、**80~150‰ 9 对只有 56%** ——
80‰ 刚好是质量开始掉的位置，所以 `PAIR_R` 维持 80‰，判据仍靠 `DESC_MIN`。

`fold()` 的「只用我们的坐标、不加权平均」这条规则**不变**：加权平均会造出两边都偏离的中间值，
两个点里本来有一个是对的，平均完两个都不对。

### 二、同一个位置被画了两个标记

坐标系修好后两层精确重合（597 个 zone 到同任务最近 step 点：p10–p90 全是 0.0000、
p95 1.4‰、最大 20.7‰），于是「`#quests` 的编号角标 + `#tasksteps` 的汉字圆圈」成对出现。
用户看到「金色失物有重复点位」就是这两个圆叠在一起，**数据里只有 1 个点**
（`5979eee086f774311955e614`，zone `(0.4836, 0.8389)`，只有 1 个 zone、无重名变体）。

`app.js` 里加了两层收尾：

```js
// 一、编号角标让位给圆圈：同任务、同楼层、|du| 与 |dv| 都 <= 12‰ 就不画框和编号
const QUEST_MARK_MERGE_R = 0.012;
function stepPointsByTask()   // Map<taskId, point[]>，只在 layerOn('tasksteps') 时收
function coveredByStep(steps, zone)
```

`renderQuestMarks()` 里 `for (const zone of here)` 首行 `if (coveredByStep(steps, zone)) continue;`。
半径依据：p50/p95 都是 0、p99 是 1.4‰，只有 5 个 zone 超 12‰（最大 20.7‰）。

```js
// 二、同任务同步骤、挤在一处的两个点并成一个圈
const STEP_MERGE_R = 0.008;
function mergeNearSteps(rows)   // 三条同时成立才并：同任务 + 同步骤号 i + 距离 <= 8‰
```

并的时候坐标取组内平均（避免连锁吞点后整体漂到一侧）。用在三处：
`renderDots('tasksteps')`、`countLayer('tasksteps')`、`taskShotsOnMap()` ——
**三处必须同一套规则**，否则左边写 16 个、图上只有 7 个。

为什么需要 8‰：`task-points.json` 里同一个 objective 有时挂了好几个几乎重合的 zone
（`赚点快钱 - 1` 的「安放广告海报」5 个，其中 2 个只差 5.8‰；`风火轮` 19 个里 2 个差 4.9‰；
factory「这是什么梗？」差 3.8‰；街区「城市之匙」差 4.4‰）。生成期按 `DESC_MIN` 去重过，
但这几条描述完全一样、坐标又没进 `DEDUP_R=1.5‰`，于是留到了运行期。
实测 604 点 → 600 个圈（并掉 4），半径从 8‰ 加到 10‰ 结果不变，说明已在平台区。

**别跨任务合并。** 不同任务的点靠得近是真实的地形重叠（同一栋楼里两个任务），
`mergeNearSteps` 第一条判据就是同任务。

### 三、编号角标放大后变成巨圆

`app.css` 里同权重的两条规则打架：

```css
/* 241 行 */
.kdoor,.exit,.qpin{transform:translate(-50%,-50%) scale(var(--inv,1));...}
/* 243 行，写在后面，把 241 的 scale 覆盖掉了 */
.qpin{position:absolute;transform:translate(-50%,-50%);width:19px;...}
```

后面那条没带 `scale(var(--inv,1))`，于是 19px 的角标跟着地图一起放大，
4 倍缩放时变成 76px 实心圆盖住底图。修法：243 行补上 `scale(var(--inv,1))`。
**`.qpin` / `.exit` / `.kdoor` 三者必须同构**，以后加标记别只写 `translate`。

验证：4 倍缩放下 `getBoundingClientRect().width` 仍是 19，
`getComputedStyle().transform` 为 `matrix(0.25,0,0,0.25,-9.5,-9.5)`，`--inv` 为 `0.25`。

### 验证与坑

- bigmap 默认状态下 `#questPins .qpin` 从 3 个变成 **0** 个，`#tasksteps` 5 个圈。
  关掉 tasksteps 层后角标重新出现 `["19","29","39"]`，重开又归 0；12 张图逐图跑都是 0 个角标。
- **`app.js` / `app.css` 都是 `//go:embed`（`main.go:22`），静态资源走
  `mux.Handle("/", noCache(http.FileServer(http.FS(assets))))`，只读 embed、不读磁盘。
  改完必须重新出包，浏览器强刷没用。** 第一次验证时页面里 `QUEST_MARK_MERGE_R` 报 MISSING
  就是这个原因 —— 判断新脚本有没有真的加载，看函数存不存在，别只看刷新后「好像变了」。
- 编号角标上的数字（19 / 29 / 39）不是任务自身编号，是 `taskNumber()`
  = `mapTaskList().findIndex(...) + 1`，即「这张图上第几个任务」。bigmap 有 43 个任务，
  所以 #29 是金色失物、#39 是猎人必修课。
- 本机没有 `node` 命令，`node --check app.js` 用不了；`"路径\java.exe" -version` 在 pwsh 里
  会被当表达式报 ParserError，要写成 `& "路径" ...`。
- 截图：`_probe/phone-dup-fixed.png`（全图）、`phone-dup-fixed2.png`（放大到宿舍区，
  只剩「金」「猎」两个汉字圈）、`phone-dup-merge.png`（赚点快钱 - 1 那处并成一个圈）。

### 还剩什么

同一任务里相距 8~25‰、描述开头相同的点还有 18 对（`audit_final.py` 列全了），
它们多半是**合法的两处**：同一步骤但步骤号不同（`侵入性疗法` 5/6 的医疗区 vs 客厅物资区、
`货运延误 - 2` 办公室 vs 仓库）、或描述本身写明是不同物件
（`花花公子` 太阳镜 vs 无檐小便帽、`同好俱乐部` 两份 AK-50 枪管）。
真正同一处却没合上的只有 `风火轮` 那 3 个 17~21‰ 的（同一句「尽快达成主要任务」、同步骤号）——
那是任务本身在海关标了 19 个备选位置，合并半径再放大就会把备选位置当成重复，
所以**保持 8‰ 不动**，宁可留着让人自己判断。

---

## v1.0.5 补充（2026-11-30）

- **点位层只画已接任务**：`app.js` `renderDots`（约 462 行）和 `countLayer`（约 600 行）里，`tasksteps` / `yxtask` 两层的筛选改成
  `selectedTasks.has(p[field]) || (showdonepoi && doneTasks.has(p[field]))`（`tasksteps` 用 `p.t`、`yxtask` 用 `p.task`）。
  以前只剔 `doneTasks`，所以没接的任务也铺满地图；`yx-taskpoints.json` 里还混着库里不存在的 PVE / PVP 赛季 id，永远剔不掉。
  实测海关：118 点 → 14 点 / 6 个任务（货运追踪、金色失物、猎人必修课、掠地攻城、私人俱乐部、药剂师），全部在已勾选里。
- **静态资源必须重编译才生效**：`main.go:21` 用 `//go:embed` 把 `app.js` / `app.css` / `index.html` 等打进二进制，**改 app.js 不重新构建，服务端还是旧的**。
- **浏览器缓存坑**：embed 出来的 URL 永远不变，浏览器启发式缓存会留着旧脚本 —— 重编译+重启+刷新仍跑上一版。
  已加 `noCache` 中间件（`main.go` 里 `mux.Handle("/", noCache(http.FileServer(http.FS(assets))))`，`Cache-Control: no-cache`）。
  验证新版是否真的加载：在页面里看 `renderDots.toString().includes(...)` 之类的代码标记，别只看刷新后「好像变了」。
- 任务面板里 `div.trow.ready`（可接）和 `div.trow.locked`（未解锁）显示任务是正常的，那是全库列表；地图上的 `#quests` 层（`renderQuestMarks`）本来就只画已勾选，不用再筛。

## 日志交任务同步（v1.1.1 / v1.1.2 / v1.1.26）→ `docs/history/questlog-history.md`

日志增量解析、交任务事件抽取、水线语义、六处静默失败、假会话造法与全部踩坑都在那个文件。
速查四条：`PrepareSelectedProfileLocally` 只在 `phaseRaid` 时算本局结束；事件用
`([0-9a-f]{24}) (successMessageText|failMessageText|description)` 全局扫（不锚 templateId）；
水线只在真改进度时抬到「处理过的事件那天」；启动预热只读不写。

## v1.1.69（2026-12-03）：日志代次 / 来源账本（转生安全）

**做什么**：给任务进度加三张账本 —— `sources`（这条是谁写进来的）/ `gens`（第几代）/ `at`（写入时刻），
让「转生 / 换档之后自动清掉旧代由日志推出来的结论」成为可能，而**玩家手动勾的和截图识别的永不删**。
`tasks-selected.json` 多出：
```json
{"sources":{"<taskId>":"manual|shot|log|prereq"},"gens":{"<taskId>":0},"at":{"<taskId>":"2026-12-02 23:51:07"}}
```
三张表 `omitempty`，老文件没有就是 nil，读到自动建。

### 日志里从哪儿认「这是哪个档、哪一代」
`application_*.log` / `output_*.log` 一行：
```
2026-12-02 23:50:41.123|1.3.5.1.48982|Info|output|application|PrepareSelectedProfileLocally ProfileId:670f22650dc91bbd690e2b0a AccountId:7492594
```
- 正则 `profileLoginRe`：`(\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2})\.\d+\|[^|]*\|[^|]*\|[^|]*\|application\|PrepareSelectedProfileLocally ProfileId:([0-9a-f]{24})`
- **日志里读不到转生次数**（只有 `client/prestige/list` 的请求行），所以有意义的信号只有两个：
  档案 id 变了 = 换档；cutoff 抬了 = 这一代之前的一切作废。
- 实测 452 个会话目录：2026.05.02 起才有 ProfileId 行，共 69 个目录带，**全部同一个档**；
  更老的（0.16.x / 1.0.0.x~1.0.2.x）没有这行，属同一档的老日志。

### `quest-gen.json`
```json
{"profile":"670f22650dc91bbd690e2b0a","gen":0,"cutoff":"2026-12-02 23:50:41"}
```
- `cutoff` = 「这一代从什么时候开始」；`planQuestGen` 的四个动作：
  - `upgrade`（首次启用）：`cutoff = 最近一次登录`（读不到且连档案都没记过时退回 `now`）；
  - `reset`（档案变了）：`cutoff = 最近一次登录`，`gen` 不变；
  - `profile`（只补记档案）：不动 cutoff，否则日志结论整批作废；
  - `sweep`（其余情况）：**每轮都跑，但不动 cutoff**，只做幂等复核。
- **坑**：`sweep` 必须把 `plan.Cutoff = st.Cutoff` 一起赋上。早期版本只给 `Action` 赋值、`Cutoff` 留空，
  调用方拿到空串直接 return，表现成「启动后什么都没发生」（查了很久）。

### 谁写进度、记成什么
| 写入路径 | 函数 | 来源 |
|---|---|---|
| 日志交任务 | `parseQuestApply` | `markSourceForce(..., srcLog, ev.Time)` |
| 前置推理（`closePrereqs`） | `parseQuestApply` / `/tasks-selected` / `/close-prereqs` | `srcPrereq` |
| 截图 OCR | `tasksync.go` `applyShot` | `srcShot`（原来空或 prereq 才改） |
| 用户点勾 / 保存 | `/tasks-selected` POST | `srcManual` |

- **`markSourceForce` 和 `markSource` 不是一回事**：`markSource` 见「来源空的老数据」会保守地跳过，
  结果每交一个老任务都留不下账；日志同步必须用 `markSourceForce`（只让 manual/shot 不被覆盖）。
- `/tasks-selected` POST 会**把 `State.IDs` 和 `State.Done` 里所有还没账本的条目 backfill 成 `manual`**
  —— 老数据第一次保存时补账本，之后它们永远不会被代次清理动到。

### 清理规则（`dropStaleGen`）
只看 `sources` 是 `log` / `prereq` 的：
- 有明确代次（`gens[id] != -1`）：`gens[id] < 当前代` **或** `at == "" || at < cutoff` → 摘；
- 没代次（账本上线前写的）：`at < cutoff` → 摘；
- `manual` / `shot` / 无来源：**一律保留**（`gen` 缺失也保留）。

摘掉时同一条的 `sources`/`gens`/`at` 一起删，`Done`/`IDs` 都过一遍。
**代次号只有玩家手动升代才变，不能只靠它判断** —— 换档/转生抬的是 cutoff，所以 `at < cutoff` 这条必须有。

### 前端
`app.js` 的 `pollQuestEvents` 里，`/quest-events?apply=1` 返回 `skippedOld > 0 && !changed` 时：
`flashLog('📋 日志里有 N 条交任务记录属于上一代（转生/换档之前），已跳过', 12000)`，
用 `window.__questOldStamp` 去重（同一数量同一天只说一次）。

### 测试
`questgen_test.go`：`TestPlanQuestGenUpgrade` / `UpgradeNoProfile` / `Steady`（断言 `Action=="sweep"` 且 `plan.Cutoff==st.Cutoff`）/
`ProfileSwitch` / `TestDropStaleGenKeepsManualAndShot`（手动、截图在旧代也留）/ `KeepsNewer` / `NoCutoff` /
`TestQuestFilterByCutoff` / `TestMarkSourceDoesNotDowngrade`。

实测（真机，`D:\Battlestate Games\Logs`）：
- 首次启用：写出 `{"profile":"670f2265...","gen":0,"cutoff":"2026-12-02 23:50:41"}`，`done=65 / ids=55` 一条没动；
- 补账本：POST 一次后 `sources` 120 条全 `manual`；
- cutoff 抬到 2099：`apply=1` 只回 `skippedOld=7`，进度不动；
- cutoff 回 2020：`渔具 5a27b75b86f7742e97191958` 被写回 done 并标 `source=log, gen=0`；
- cutoff 再抬 2099 重启：`sweep` 把它摘掉，`done 65→64`，`sources` 只剩 `manual:119`。

### 踩坑
1. **`POST /tasks-selected` 只发 `{ids:[...]}` 会把 done 清成 0**：`if body.IDs != nil || body.Done != nil`
   两个字段一起覆盖，缺的那个被 `filterTaskIDs(nil)` 变成空数组。测试/写库必须把 `ids` 和 `done` 一起发。
2. 直接改 `tasks-selected.json` 之前先 `Stop-Process`：常驻进程内存里拿着旧状态，下一拍会把文件覆盖回去。
3. `app.log` 是 UTF-8，但 GBK 控制台下 `Select-String` 会乱码 —— 用
   `[Text.Encoding]::UTF8.GetString([IO.File]::ReadAllBytes(path))` 再按行过滤。
4. `dropStaleGen` 用 `state.Done[:0]` 复用底层数组，诊断测试里连调两次会互相污染 —— 测试要独立构造 `taskState`。

出包 **v1.1.69 (2026-12-03T01:06)**，pid 32132，备份 `TarkovLocalMap.exe.20261203-010627`；
`go build` / `go vet` / `go test` 全绿。`/app-version` → 1.1.69。

## v1.1.71（2026-12-03）：任务点位合并 + 任务「要捡什么」

**用户两条**：① 任务要捡的物品做出来；② 界面里不许出现「滢汐」，点位两份数据合并优化。

### 点位合并（tools/gen_point_merge.py → task-points.json）
- **不要按坐标跨源合并**：同一任务在两份数据里的位置中位偏差 33.7‰、p75 56.9‰，
  只有 5% 落在 5‰ 内。硬合会造出两边都不认的中间点。所以只做「同源去重 + 楼层借用」：
  - `DEDUP_R = 0.0015`（1.5‰）：同源同任务内坐标几乎相同的点并一个（我们那份一个目标常挂 4~5 个 zone，中心点全一样）。
  - `FLOOR_INHERIT_R = 0.025`（25‰）：我们的点没有楼层，用同图同任务 25‰ 内最近那份点的 `fl` 补上 → 带楼层 0% → **70%**。
  - 图 id 别名 `factory4_day/factory4_night → factory`、`sandbox_high → sandbox`。
- 产物 `task-points.json`（215 KB）：`{updated, maps:{图:[点]}, tasks:{id:名字}}`，**1115 点 / 12 图 / 246 任务**；
  来源 `s:1` 我们 463、`s:2` 另一份 652；212 点带物品 id `it`。字段 `t/u/v/f/d/s/i/p/ty/o/it`。
- 后端 `taskpoints.go`：`loadTaskPoints` / `buildIndex` / `pointsOn(map)` / `pointsOf(task,map)` / `info()`；
  路由 `/task-points`（元信息）与 `/task-points?task=<id>[&map=]`（该任务的点）。
  全量点位走静态文件 `/task-points.json`（白名单已加），别让 2 万点过 Go 编码器。
- 前端：`poiFiles.tasksteps` 从 `task-steps.json` 换成 `task-points.json`，`yxtask` 整层删掉；
  `stepNames = d.tasks`；`zoneHint` 改读 `z.f`/`z.d`（`tasks.json` 的 zone 没有 floor，`z.top` 是坐标）；
  排序改 `localeCompare(楼层) || (i||0)-(i||0)`（另一份来源的点没有 `i`，直接相减 NaN）；
  `stepTip` 改成「有 i 才写第 N 步，否则直接写描述」，并补「第 N 层」。

### 任务要捡什么（taskneeds.go → /task-needs）
- 三路合并：`items.json` 的 `items.<id>.q=[{t:任务id,c:数量,o:可选}]`（精确，1211 个物品有）→
  任务目标描述里的物品名反查（只补 q 没覆盖的 `exact[taskID+"|"+itemID]`）→ `task-guides.json` 的 goals 文本。
- `taskNeedItem{ID,Name,Count,Opt,Where}`，`Where` 是「在哪一步弄到」。
- 接口 `/task-needs?id=` 回 `{taskId,name,items,known}`；不带 id 回 `{ids:[…]}`（做角标用）。**437 个任务有清单**。
- 前端 `renderTaskNeeds(task)`：卡片里紧跟 `.tc-meta` 插 `.tc-needs`，点某个物品 → `openItemCard(id)` →
  `window.__itemsUI.openAt(id)`（`items-ui.js:375` 定义、`:439` 导出）。

### 界面去「滢汐」
`index.html` 的图层组名「滢汐点位」→「静态点位」、「任务点位（滢汐）」整行删除、
「任务步骤（每一步）」→「任务点位（每一步）」并重写 title、页脚那句改成「任务点位由地图目标区域与整理数据合并生成」；
`items-ui.js:2` / `task-tree.js:2` 的注释也改了。**现在 `.js/.html/.css` 里 `滢汐` 零命中。**

### 验证
- `go vet` / `go test ./...` → `ok tarkovmap`；`/task-points` → `count:1115`（海关 172 / 街区 206 / 海岸线 144 …）；
  `/ task-points?task=5936da9e…`（背景调查）→ 2 点，第 2 点带 `it`；`/task-needs?id=5936da9e…` → 带链青铜怀表 ×1 + 折叠车钥匙（「取得油罐车钥匙」）。
- 浏览器：卡片「要捡 / 要带 · 2 样」两枚 chip 正常；海关 3 个 / 海岸线 3 个点（只画已接任务）；
  逐个 dispatch `pointermove`，卡片分别读到「金色失物 第 3 步：在海关宿舍 303 房间藏匿…」「掠地攻城 第 1 步…」「禁止打劫 第 1 步…」。

### 坑
- 合并脚本第一版把「楼层」当归并键 → 空楼层点永远合不上；第二版允许空楼层合并仍 0 合成，**真因是跨源偏差本身 33.7‰**。
- 测试点位 hover 必须**一次调用只派一个 pointermove**：`onMove` 是 `requestAnimationFrame` 节流（`queued` 标志），
  同一个同步块里连发多个事件，只有最后一个生效，读到的卡片是上一拍的 —— 会误判成「全是同一个任务」。
  验证时按坐标一个一个 `bcdp_js` 派发，再单独读 `#stepTip`。
- 切图用 `document.getElementById('manual').value = 'bigmap'` + `dispatchEvent(new Event('change'))`；
  `bcdp_select` 传 `{value:...}` 会报 `selectOption could not find option`。
- 卡片要 `#taskcard` 显示出来才算渲染完：先点工具栏「任务」按钮，再点行里的 `.tname`。

## v1.1.77~81（2026-12-03）：任务点位三处根因 + 跨来源配对

背景：v1.1.71 把点位换成 `task-points.json` 合并库之后，用户连报三件事 —— 森林点数变少、
悬停没有攻略图、同一个任务在图上并排两个点。三件事各有一个根因。

### 1. `floorMatch` 把所有点位都过滤掉了（`app.js`）
合并库的点带 `f`（`"1"`/`"2"`），而 woods / bigmap 这类**单层图** `currentMapObj.Floors` 为空、
`floorKey` 是空串，旧实现 `p.f === floorKey` 永远不成立 → woods 18→8、bigmap 16→3、海岸线 17→3。
现在的实现：

```js
function floorMatch(p) {
  if (!p.f) return true;
  const floors = (currentMapObj && currentMapObj.Floors) || [];
  if (floors.length < 2) return true;      // 单层图忽略楼层号
  const idx = floorIndexFor(p.f);
  if (idx < 0) return false;
  return floorKeyOf(floors[idx]) === floorKey;
}
```

### 2. 攻略图 `g` 在合并时被丢了
`task-steps` 里 49/53 个点带 `g`，`task-points` 里 **0 个** → 悬停卡片只剩文字。
合并脚本 `tools/gen_point_merge.py` 的 `fold()` 必须把 `g`（攻略图）、`k`/`tt`（本图第几个点）、
`i`（第几步）、`ty`、`p`（区域多边形）一起带出来。现状：674 点里 **355 个带 `g`、438 带 `k`/`tt`**。

### 3. 同一个任务并排两个点 = 两份数据各画了一遍
实测：同一任务在两份数据里的位置**中位偏差 35.8‰、p80 74.1‰、p90 97.7‰**（1600px 图上约 57 像素），
85% 的任务两边点数完全相同 —— 就是同一批步骤被各画一次。**按任务只留一份会丢 366 个点**
（实验室「按图索骥」我 2 她 10，工厂「这是什么梗？」我 14 她 7），所以只能配对。

四步合并（顺序不能换）：

| 步骤 | 半径 | 干什么 |
|---|---|---|
| 同源去重（我们） | `DEDUP_R = 1.5‰` | 一个目标常挂 4~5 个 zone，中心点**完全相同** |
| 同源去重（她） | `HERS_DEDUP_R = 12‰`，`HERS_SAME_DESC_R = 22‰` | 她那边同任务同层同描述标了 3 次、跨度到 19.8‰ |
| 跨源配对 | `PAIR_R = 80‰` | 吃掉八成同一步骤 |
| 近距直合 | `CLOSE_R = 15‰` | 这个距离内**不看描述**直接合 |

**四条必须记住的判据**：
- **`PAIR_R=80‰` 必须配 `DESC_MIN=0.8` 描述相似度下限**。「河边村庄的祭祀圈」和「锯木厂旁的祭祀圈」
  只差 35‰ 却是两处不同地点（描述相似度 0.36~0.78，同一步骤普遍 >0.8）。
- **`CLOSE_R=15‰` 内不看描述**：有一批点坐标差 **0.0‰**（完全重合）却被描述挡掉 —— 描述不同只说明
  是同一地点的**不同目标**（我们把两条目标合成一条，她分两条），坐标一样就是同一处。
- **合并后的坐标只取我们的，绝不加权平均**。`W_MINE=0.6` 那种加权会造出「两边都偏离」的中间值：
  原本有一个是准的，平均后两个都不准。改完 317 个合成点与 `task-steps.json` **逐位一致**。
- **`fold()` 拼描述要处理「一条是另一条的前缀」**，否则掠地攻城会显示成重复的两条。

现状（`/task-points`）：**674 点 / 12 图**；来源 `s:1` 154 / `s:2` 236 / `s:3`（合成）284；
带楼层 529（78%）、带攻略图 355。掠地攻城在海关/森林/海岸线各一个点是**正常的**
（任务原文就是「三个基地随便哪个」），不是重复。

**验证坑**：页面 `visibilityState: hidden` 时 `requestAnimationFrame` 被冻结，悬停逻辑根本不执行 →
脚本验证先把 `requestAnimationFrame` 换成 `setTimeout(cb, 0)` 再 dispatch `pointermove`，
且一次只派一个（见 v1.1.71 那条）。

## v1.1.83（2026-12-03）：悬停时「别的任务汉字变数字」

**用户报**：「鼠标悬停在某个任务，有的其他任务的汉字图标会变成数字」。

### 根因：两层标记同坐标，下层编号从半透明圆圈里透出来
`#questPins` 的任务编号角标（`.qpin`，**19px**）和 `#tasksteps` 的汉字圆圈（`.s-dot`，直径 **16px**）
取的是同一个 zone 中心 —— 前者用 `taskZones(task)` 的 `zone.c`，后者用点位的 `p.u/p.v`。
实测海岸线 6 对**屏幕坐标逐像素相同**：

| 编号 | 圆圈 | 坐标 |
|---|---|---|
| 17 | 邪 | 1186, 543 |
| 24 | 化 | 1901, 502 |
| 25 | 大 | 2256, 1158 |
| 26 | 恶 | 1793, 483 |
| 31 | 掠 | 1824, 476 |
| 35 | 禁 | 2216, 455 |

层叠：`#questPins` `z-index:1`（`app.css:242`）、`#tasksteps` `z-index:3`（`app.css:496`），
平时汉字在上、两者同色，看不出底下还有一枚。**真凶是旧的 `#tasksteps.lit g.s-step{opacity:.32}`**：
悬停时非当前任务的圆圈整团降到 32% 透明，底下那枚**完全不透明**的彩色编号就从圆点和数字缝里透出来
（角标还比圆圈大一圈），看着就是「汉字变成了数字」。

### 修法（`app.css` + `app.js`）
- 淡化**不能靠整体 `opacity`**，改成「实心变灰」——仍然完全遮住编号：
```css
#tasksteps.lit g.s-step{opacity:1}
#tasksteps.lit g.s-step:not(.hi) .s-dot{fill:#3c4c55!important;stroke:#101c22!important}
#tasksteps.lit g.s-step:not(.hi) .s-num{fill:#b9c6cc}
#tasksteps.lit g.s-step:not(.hi) .s-halo{stroke-opacity:.12!important}
#tasksteps.lit g.s-step:not(.hi) .s-area{stroke-opacity:.1}
#questPins.dim .qpin{visibility:hidden}
```
  `!important` 必须有：`.s-dot` 的颜色是 `colorByTask` 写的**行内 `style.fill`**。
  `:not(.hi)` 必须有：否则当前任务自己也被涂灰。
- `app.js` 的 `applyStepLight(tids)`（`:346`）在 `svg.classList.toggle('lit', on)` 后加
  `const pins = document.querySelector('#questPins'); if (pins) pins.classList.toggle('dim', on);`
- **不要按任务给 `.qpin` 加 `.hi`**：`renderQuestMarks` 重建角标时不会重跑 `applyStepLight`，
  分类会丢（第一版就这么写的，已回退）。整层收起来最简单：当前任务的圆圈自己亮着，编号本来就和它同色。

### 实测（`?v=1183`，v1.1.83 真机）
- 悬停 `掠`：`lit=true`、`pinsDim=true`、6 个 `.qpin` 全 `visibility:hidden`、
  非当前 `opacity=1 / fill=rgb(60,76,85)`、当前 `掠` 保持 `rgb(209,233,73)`。
- 移开鼠标（往 `#tasksteps` 派发 `pointermove` 到空地，**必须派到 svg 上**，派背景 `div` 不触发）：
  `lit=false`、`pinsDim=false`、编号 `visible`、圆点恢复 `rgb(233,121,73)`。
- `/app.css` 的 embed 字节核对：`#tasksteps.lit g.s-step{opacity:1}` 有、`g.s-step{opacity:.32}` **无**、
  `#questPins.dim .qpin{visibility:hidden}` 有；`/app.js` 的 `pins.classList.toggle('dim', on)` 有。

### 坑
- 读页面时 `#itemover`（物价面板）可能开着挡住地图，脚本验证前先 `o.hidden=true; o.style.display='none'`。
- `bcdp_js` 里 `new Promise(...)` 形式常返回 `{}`，要再发一次普通表达式读结果。
