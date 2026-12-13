# 手机行动面板 · 技术细节

（功能说明见 `docs/releases/v1.2/v1.2.0.md`；这里只记改代码前必须知道的东西）

## 本轮全面优化（v1.3.7，手机行动面板）

> 只记「改之前必须知道的」：每条背后都是踩过的静默坏点，别再改回去。

**前端（`phone.html`）**
- **大图手势缩放**：`zoomView` 只做 `translate(calc(-50% + tx), …) scale(s)`，双指捏合按离屏焦点算缩放中心、双击切档；不重排 DOM，别加第二个 `#zoomImg`。
- **ETag 增量防闪烁**：`/phone/board` 回 `ETag` + `Cache-Control: no-cache`，`If-None-Match` 命中即 304；内容没变就不整屏重建（整页重绘就是用户看到的「闪一下」）。
- **foreground 预检**：`board.foreground === false` 时先提示「切回游戏」，不白跑一次抓图 OCR。
- **超时控制**：轮询 5s、抓图 35s 各带 `AbortController`，超时给明确文案，不许无限转圈。
- **popstate 返回栈**：每进一层 `pushState` 补一条，`popstate` 只调 `window.__back()`（true=已处理 / false=到底）。**零 `history.back/go`**，否则按一次返回永远退不出去。

**后端**
- **写盘先于缓存**：`savePhoneLootAtLocked` 先 `writeFileAtomic`、写成功才更新 `phoneLootStore`；顺序反了会让「加上了」只是内存幻觉（重启即丢，缓存还把假数据当真的）。写点统一走 `updatePhoneLoot` 的 load→fn→写盘。
- **换局单锁**：换局判断 + 清 `phoneSeen` + 写入在 `phoneLootStore` 同一把锁内原子完成，不与另一局的抓图 / 手机 +1 互相覆盖。
- **抓图防重入与目录失败报错**：`phoneSnapBusy` 原子 CAS 抢锁，第二个请求直接回「正在识别上一张」；读不到截图目录**必须报错**，不许拿空基线硬跑（否则会把目录里最近那张旧图当成新图）。
- **手机网关白名单**：`mobileGateway` 先卡 Host + 令牌前缀，再过 `mobileAllowedExact` / `mobileAllowedPrefixes`，`path.Clean` 之后判断（`/phone/../quit` 一类必须 404）。别加「本机 IP 白名单」——手机本来就是走局域网 IP 来的。
- **sourceStamp 缓存与判定精度修复**：物品 / 攻略 / 判定三张索引都按 `sourceStamp` 判重且失败态不写缓存；判定上下文一次请求只建一份，FIR 判定排在 `done` 之后（已交任务不再被标 FIR）。
- **LRU + ETag 304**：board 缓存存**预序列化 body + ETag**，4 个槽（默认 + 3 张图），命中只 `w.Write(body)`，304 连 body 都不写。

## 抓一张的识别：一张装备界面该认出几件（v1.2.36-1.2.38）

### 症状与真实基线

用户说「对比一下图和你识别的，还是不太准」。拿 `D:\TarkovScreenshots` 里那张 3440×1440 的
装备界面（`2026-12-05[17-08]_239.53, …_7.01 (0).png`）回放：**82 行 OCR，命中 37 件**，
而图上实际能数的物品大约 20 件 —— 多出来的全是凭空造的。

### 三条根因（都在 `phone.go` 的匹配器里）

1. **一行能扩到 4 件。** 旧代码 `found >= 4` 才停，OCR 把 `6L23` 读残成 `6L2ø` 后，
   一行吐出 6L20 / 6L23 / 6L23黑红 / 6L29 四支弹匣；`EXFIL` 一行吐四件护具。清单比背包长。
2. **槽位标签被当物品。** 「臂带」「狗牌」「耳机」「枪套」「刀鞘」「口袋」「背包」
   「特殊装备栏」「主武器吊索/背部」「快捷栏」「头部装备」「面部装备」「眼部装备」
   「身体护甲」「战术胸挂」都是装备界面的分区名，字形与物品名一样。
   它们被精确命中成「臂带（为了全人类）」「狗牌包」这类背包里根本没有的东西。
3. **歧义别名瞎猜。** `idx.exact` 原来是「先到先得」，而 `items.json` 是 map 迭代（顺序随机）。
   歧义规模实测：「臂带」指向 10 件、「BEAR」34 件、「EXFIL」8 件、「OTV」2 件、
   「Beta」2 件、「6L23」2 件、「PS」5 件、「绷带」2 件、「干扰器」2 件。
   后果不只是认错，而是**同一张图扫两次给不同结果**。

### 匹配器现在的形状（按顺序，前一步不认才走下一步）

`bestPhoneMatchWithSlot(idx, norm, tags, row)`：

1. `bestPhoneMatch`（纯文本）
   - 歧义闸 `isAmbiguous` → `sameCatRep` 同类别代表作；**纯 ASCII 且 ≤4 字的别名不做这个妥协**
     （「PS」「OTV」的变体是不同口径/型号，猜错等于报错货）
   - 无歧义全等 `idx.exact`
   - 行内包含的最长库名（`runeLen >= 3`）
   - 双向前缀 / 反包含，剩余 ≤3 字（`runeLen >= 3`）
2. `phoneSlotHint(tags, row)` 算「这行在哪个槽位标签正下方」：竖向 `dy 8..160`、
   横向 `dx <= 600`（防「枪套」抢走 723px 外的「摄像头」），取 `dy` 最小再比 `dx`。
3. `matchInSlotCats` 只在**槽位允许的类别**里比对（`phoneSlotCats`），
   包含 / 前缀 / 反包含，两条都要求 `runeLen >= 3`；最后补一道
   `editDistance <= 2 且 runeLen >= 4` 的小距离兜底（治 `m72g2`→`M7290`、`pr一mk2`→`CR-MK2`）。
4. `phonePickBySlot` 用别名候选 + 槽位筛；跨类别时交给 `phonePickCrossCat`
   按「包装形态」收敛（`弹药` 0 分、`弹药包` 1 分）—— 口袋/胸挂装散弹，整盒只在背包里。

`phoneMatchRows` 三条硬规则：**一行最多出一件**、**槽位标签直接丢**、**歧义不猜**。
`byCat` 建完要**按名字排序**（`matchInSlotCats` 用严格大于择优，长度打平时会留先到的那个，
不排序同一张图两次扫会换涂装）。

### 双尺度 OCR

`ocrRowsMulti(path, timeout)` 同时跑 1.0 和 2.0 两档再 `mergeOCRRowScales`：位置 ±24px 内
视为同一行、取字数多的；位置不同全留。1.0 是主力（2.0 会把长行切碎），但 1.0 会整个吞掉
一些小字（「绳索」只有 2.0 读得到）。以前只在「1.0 完全读不到任何字」才试 2.0，所以那类物品
永远进不了清单。**`phone_scan_test.go` 必须走 `ocrRowsMulti`**，走单跑 1.0 的话测试和手机上
看到的不是同一套结果。

### OCR 原文回传

`phoneScanItem.Text` / `phoneLootSaved.Text` / `phoneLootRow.Text` 一路带下去，
`phone.html` 的 `lootCard` 在物品名下显示小字「认的是「…」」。
认错时能一眼分清**是 OCR 读歪了**（原文就歪）还是**匹配错了**（原文正确、结果不对）。

### 结果（同一张图，六次连跑完全一致）

| 阶段 | 命中件数 |
|---|---|
| 改动前 | 37 |
| 一行一件 + 去槽位标签 + 歧义闸 | 11 |
| 加槽位位置判据 | 15 |
| 加同类别代表作 + 槽位内类别限定 | 19 |
| 双尺度合并 | 20 |
| 加跨类别收敛（PS） | 21 |
| 加小距离兜底（M7290 / CR-MK2） | **23** |

槽位判据实测：「exfil@(894,227)→头部装备→EXFIL 头盔」、「beta@(656,448)→臂带→臂带（Beta）」、
「bear@(653,555)→狗牌→BEAR 狗牌」、「m48军刀@(1121,897)→刀鞘→M48 军刀」、
「otv@(909,448)→身体护甲→Interceptor OTV」、「aks74u@(873,672)→枪套→AKS-74U」。

### 还剩什么

- 三处 `6l2` 因 `hits` 按 id 去重只留一件，实际是三支不同弹匣（残字无法区分）。
- 噪声行 `m729亿`（快捷栏）、`1亿2`、`至24`、`孬物资`、`亿2亿` 仍不认 —— 这些不是物品，不认是对的。
- 回归基线：`TestScanRealShots` 仍是「命中 66 次 / 4 个任务 / 未认出行 1394 条」（本改动不碰扫描）。

## 返回栈：返回键到底该回哪一层（v1.2.35 / APK 1.9）

### 症状与根因

用户在 APK 里进到任务详情 / 放大图之后**没有任何办法回去**，只能切底部 tab 或者干脆退掉 App。

根因在壳，不在页面：`D:\dsh-tmp\android\app\java\com\tarkov\phoneboard\MainActivity.java` 原来
**只有一个 `shouldOverrideUrlLoading`**，没有 `onBackPressed`、没有 `onKeyDown`、没有 `canGoBack`。
Activity 又是 `launchMode="singleTask"` 的单页，所以系统返回键 = 直接 `finish()` 退出 App。
（`v1.2.34` 只在页面里补了一个「‹ 返回任务列表」按钮，解决不了系统手势/返回键。）

### 改法：页面定义层级，壳只负责转发

**页面侧（`phone.html`）** 新增三个东西，都在 `switchTab` 上方：

```js
function zoomOpen()  { return $('zoom').classList.contains('on'); }
function closeZoom() { $('zoom').classList.remove('on'); $('zoomImg').src = ''; }

function backLayer() {
  if (zoomOpen()) return 'zoom';                       // 1 放大图
  if (state.tab === 'task' && state.taskID) return 'task'; // 2 任务详情
  if (state.tab !== 'board') return 'tab';             // 3 非本局 tab
  return '';                                            // 4 已经在最外层
}

window.__back = function () {   // true = 这一层我处理了；false = 到底了
  const layer = backLayer();
  if (layer === 'zoom') { closeZoom(); return true; }
  if (layer === 'task') { state.taskID = ''; renderTaskList(); window.scrollTo(0, 0); return true; }
  if (layer === 'tab')  { switchTab('board'); window.scrollTo(0, 0); return true; }
  return false;
};
```

`window.__back` 是**页面与壳之间唯一的契约**。`syncBackBtn()` 按 `backLayer()` 决定顶部那个 `‹`
显示还是隐藏，`switchTab()` 末尾调它——所以返回键头部和系统返回键永远是同一个判定，不会两套逻辑漂移。

**壳侧（`MainActivity.java`）** 重写 `onBackPressed()`，优先级：

1. 原生错误页盖着 → 当作「重试」（重新 `loadUrl`），不退 App。这条很关键：断网时用户第一反应是返回，
   退掉 App 就再也连不回来了。
2. `evaluateJavascript("(window.__back ? window.__back() : 'nojs')")`
   - 回 `true` → 页面吃掉了，什么都不做。
   - 回 `'nojs'` → 页面还是旧版（没 `__back`）或没加载完 → 走 WebView 历史 → 再不行 `finish()`。
   - 回 `false` → 已经在最外层 → 走 WebView 历史 → 再不行 `finish()`。

`'nojs'` 这个哨兵值是为了**老页面兜底**：APK 与 exe 是两套独立升级的东西，用户完全可能装上新壳
却连着一台还跑旧 exe 的电脑（`phone.html` 是 `//go:embed` 在 exe 里的，不重编不出新版）。
这种情况下不能把返回键变成死键。

### 真机验证（vivo，192.168.0.104:5555，`input keyevent 4` 逐层按）

| 按之前 | 按之后 | 判据 |
|---|---|---|
| 任务详情（恶意环伺） | 任务列表 | 截图 hash `39E056…` → `A1F10C…`，Activity 仍是 phoneboard |
| 任务 tab（列表） | 本局 | hash `A1F10C…` → `011E99…` |
| 拿到 tab | 本局 | hash `A1F10C…` 之后回 `011E99…` |
| 放大图（目标图全屏） | 任务详情，图关掉 | hash `8135C3…` → `39E056…`，没连带退掉详情 |
| 本局（最外层） | 退出 App | `topResumedActivity` 变成 `com.bbk.launcher2/.Launcher` |

放大图那一层单独验过：`#zoom` 开着时按返回只关图，**不会**连带把详情也退掉——这正是
「一次返回一层」的定义，也是 `backLayer()` 顺序把 zoom 排在最前面的原因。

### 顺带修的

- `renderTask()` 里那个「‹ 返回任务列表」按钮（v1.2.34 加的）现在也走 `syncBackBtn()`，
  和顶部 `‹`、系统返回键三者共用 `window.__back()`。
- 顶部 `‹` 按钮在 `<header>` 里、`#mapname` 左边，`display:none` 起步，`loadBoard()` 之后和
  每次 `switchTab()` 都同步一次。
- 状态文案（`raidline`）和「待命」胶囊没动，避免返回键挤掉它们。

### 以后加新层要做什么

只要在 `backLayer()` 里按「用户的心理顺序」插一条，并在 `window.__back()` 加对应分支即可，
壳不用动。**不要**在页面里自己监听 `popstate` 或 `history.pushState` 做返回——WebView 里
那套和壳的 `shouldOverrideUrlLoading` 会互相打架，而且 `bustUrl()` 每次带 `_t=` 参数，
历史记录会变成一坨。单一路径就是 `window.__back()`。

## 任务详情：目标图 + 点图放大（v1.2.28-1.2.33）

手机面板原先只能看到任务「在哪做」的点位图，`task-guides.json` 里那 633 张**目标截图**一张都没用上 ——
而新手最需要看的正是「这一步该站哪、看什么」。

### 做了什么

1. **`phoneGuideGoal` / `phoneGoal` 加 `Imgs`。** `task-guides.json` 的 goal 本来就带
   `imgs: ["https://www.eftarkov.com/uploads/infoImg/xxx.webp"]`，全库 693 条 goal 里 633 条有图，
   去重 1041 个文件，本地 `guide-images/` 已存 1040 个（只缺 `202609132217396221.webp`）。

2. **URL → 本地文件名，且必须先判存在。** `phoneGuideImgs()`：
   取 URL 最后一段（去掉 `?#`），再查 `phoneGuideImgExists()`。
   那个判定用 `sync.Once` 把 `guide-images/` 目录读成 map 缓存一次 —— 502 个任务 × 多条 goal，
   每次 `os.Stat` 会拖慢 board；目录一次性读进来只花几毫秒。
   **文件不存在就丢弃，不写进 JSON**：少一张图会让详情页出个 404 破图，比不显示更糟。

3. **相对前缀 `../guide-images/`，不是 `/guide-images/`。** 和点位图同一个坑：
   手机走带令牌的网关 `/<token>/phone/`，绝对路径会绕过令牌前缀，图全 404。

4. **`goals` 为空时退回 objectives 原文。** wiki 有 **252 个任务只给简介、不列目标**
   （`湿活 - 1` 就是：一条 `shoot` 目标，wiki 页面的 goal 区块是空的）。
   现在 `len(pt.Goals) == 0` 时按 `task.Objectives[].Desc` 逐条补上并去重 ——
   没有技巧提示，但「这任务到底要干什么」是准的。
   注意这个回退**只补文字不补图**，所以 `邪教`/`化学橱柜` 那种有 goals 无图的仍走原样。

5. **点位图与目标图去重。** `task-steps.json` 的攻略图原本就取自同一批 wiki 截图，
   同一张图常在「目标」和「攻略图」两个区块各出现一次。前端 renderTask 里先收集
   `goalImgs` 集合，再过滤 `points[].img`。

6. **CSS：`.goal .shots` 单列铺满。** 全局 `.shots` 是 `minmax(150px,1fr)` 的多列网格，
   390px 宽的手机上目标图只有 150px，里面的字根本看不清。现在目标下的图强制 `1fr` 一列。

7. **点图全屏。** 新增 `#zoom` 层（`position:fixed; inset:0; z-index:90`）+ 右上角关闭按钮；
   任何 `[data-zoom]` 的 img 点一下就把 `src` 塞进 `#zoomImg`。bind 在 document 的
   捕获阶段之前（同一个 click 监听器最前面），优先级高于 `[data-add]` 等记账按钮。

### 验证

- `GET /phone/board`：7 个任务 goal 共 15 条，10 条带本地图；
  `恶意环伺` 2/2、`大海捞针` 6/6 全命中；`掠地攻城`/`禁止打劫` 的 goal 在 wiki 上本来就只有
  `map` 深链、没有 `imgs`（不是本地缺文件）。
- 桌面浏览器（Emulation 390×844）：`.goal .shots` 计算宽度 411px 单列、`naturalWidth > 0`；
  点图 `#zoom` 正常显示、关闭正常。
- 实测图：`_probe/phone-goal-imgs2.png`、`_probe/phone-zoom.png`、`_probe/phone-goal-fallback.png`。

## PVE 口径：价格与任务源都走 PVE（v1.2.27）

用户只玩 PVE，两处默认值因此都改成 PVE，改错会让整页判断失真：

**1) 物品价格默认 PVE。** `phoneItemInfo.Price` 的取值顺序（`buildPhoneItems`）：

```
pve.f > pve.av > pve.b > pv.f > pv.av > pv.b
```

即 pve 段有任何一个价就用它，只有 pve 段全 0 才退回 PVP。命中 pve 时置
`PriceMode = "pve"`，判决文案写「PVE 跳蚤 X」。实测 3741 件有价物品**全部命中 pve 段，0 件退回**，
所以正常情况不会看到 PVP 价。两个段价差能到几倍（PVE 跳蚤由玩家挂单，PVP 是另一套市场），
混用会让「值不值钱」「该不该腾格子」整体偏移。

**2) 任务源改用 `https://json.tarkov.dev/pve/`。** 见 `update.go` 的 `dataTaskEndpoint`。

为什么必须分源：`regular/`（PVP）数据集里混着 PVE 根本没有的条目 ——

| 类别 | 条数 | 特征 |
| --- | --- | --- |
| 赛季/竞技场任务 | 23 | 名字带「（PVP）」或「[PVP ZONE]」 |
| 新起点（声望） | 4 | `New_Beginning_(Prestige_1..4)`，名字不带任何 PVP 标记 |

两边共 479 条同名任务，`tasks_zh` 中文名逐条比对**完全一致**（差异 0 条）；
23 个 PVP 变体在 pve 源里有一一对应的 PVE 版（wikiLink 配对 23/23，
objectives 与 zones 逐字段比对差异 0），PVE 版名字带「（PVE）」后缀。
4 段「新起点」在 pve 源里**完全不存在**，所以换源即自动剔除，不需要维护黑名单。

配套两点：

- `stripPveSuffix()` 去掉名字末尾的「（PVE）」。留着会污染扫任务匹配 ——
  容差按字数分档（<4字 0 / <6字 1 / <10字 2），多 5 个字直接换档。
- 地图 / 物品 / 商人仍走 `regular/`：id 与 normalizedName 两边一致，换源只会让 9MB 地图数据白下一遍。
- `tasks.json` 由「数据更新」生成，**换源后必须跑一次更新**才会生效（约 502 条）。

## 「该捡」四组：任务 / 藏身处 / 钥匙 / 值钱（v1.2.20-1.2.23）

手机上光有「要找」不够用 —— 它只回答「任务要什么」，回答不了「路过看见这玩意儿要不要弯腰」。
v1.2.20 起本局页多一块「该捡」，后端是 `phone.go` 的 `buildPhonePicks(mapID, needSeen)`，
四组按优先级去重后拼成 `board.pick`，前端一个筛选条切换（全部 / 任务 / 藏身处 / 钥匙 / 值钱）。

| 组 | 来源 | 取舍规则 |
| --- | --- | --- |
| `task` | 就是 `board.needs` 那一份 | 排在第一位；`why` 写要它的任务名 |
| `house` | `items.json` 顶层 `hideout` + `hideout-levels.json` | **同一设施只取最低那一级**，按缺口从大到小取前 20 |
| `key` | `keys.json` 的本图钥匙表 | 只留跳蚤 ≥10 万的，按价取前 10 |
| `value` | `items.json` 的 `pv`/`pve` 价格与 `sl` 占格 | 每格 ≥5 万，排除钥匙与 `ct` 为空的近战武器；普通物品取前 12，近战武器单独排队接在末尾 |

三条踩过的坑，改这块必须先看：

1. **藏身处不能把同一设施的各级加起来。** `items.json` 里同一个物品在同一设施会占多个等级
   （电线的「休息区 2 级 ×5 + 3 级 ×10 + …」全加起来是 124 件，看着像天文数字）。
   实际只需凑最近要升的那一级，所以 `buildPhonePicks` 里先 `lowest[ST]` 取 `Lv` 最小的一条再求和。
2. **`keys.json` 一张图能列 45 条**（塔科夫街区），全列出来等于没筛。加 10 万价格门槛 + 前 10 条才可用。
3. **「值钱」必须排除钥匙。** 不排除的话前 12 名全是符号钥匙、钥匙卡，跟上一组重复且看不出该捡什么。
   判断用 `Cat == "钥匙"` 加名字含「钥匙」双条件（部分钥匙卡 `Cat` 是「任务剧情道具」）。
4. **近战武器不能按分类一刀切。** 曾经因为「匕首捡了不进背包」把整个 `近战武器` 排掉，
   用户立刻指出冰镐、求生砍刀都是要捡的值钱货。正确判据是 `items.json` 的 **`ct` 字段**
   （`ct` = 会刷出的容器列表，非空 = 局内能捡）：
   - `ct` 非空 → 能捡：Red Rebel 冰镐、UVSR 针叶林砍刀（**= 狗腿刀**）、SP-8、野营斧、古董斧头、ER 支点刺刀
   - `ct` 为空 → 基本是任务奖励或 Boss 专属，捡不到：鲨鱼匕首、杀人鲸推刃匕首、M-2 战术剑、冲击斧、SOG 战术斧、邪教徒之刃、M48 军刀
   判断入口统一在 `phonePickable(it *phoneItemInfo)`，别在别处再写一份分类判断。
   **曾经有一份 `phonePickAlways` 白名单**（点名放行 M48 军刀、杀人鲸推刃匕首），已删除：
   用户澄清「狗腿刀就是那个求生砍刀」，而求生砍刀 `ct` 非空、本来就能过判据；
   M48 与杀人鲸 `ct` 都为空，白名单留着只会把捡不到的东西重新列回来。判据只留 `ct` 一条。
5. **近战武器要单独留队 + 单独门槛。** 值钱组取前 12，冰镐每格 24.7 万正好卡在第 13 名，
   被截断就永远看不到。现在把 `近战武器` 拆成独立一队排序后接在末尾，不参与前 12 的竞争；
   门槛也从每格 5 万降到 `phonePickMeleeSlot = 20000`（冰镐 24.7 万、求生砍刀 11.9 万、古董斧 2.1 万过线；
   野营斧 5814、ER 刺刀 8333 被挡）。`per == 0` 是库里没价格数据而不是不值钱，近战武器遇到时保留。
6. **`改装武器` 才是真正该排的。** 那是枪械预设，不是实体物品，在 `phonePickUnpickable` 里。
   瞄具、枪管、护木这些改装件本身能捡能卖，不要一起排掉。

去重是跨组共享一个 `taken` 集合：任务要的东西不会再出现在藏身处/值钱里，钥匙列过的也不会再进值钱。
前端 `pick` 的每一块都能点（`data-add`），点了就是「已拿 +1」，和「拿到」页同一个账本。

## UI 紧凑化：短条目不再独占整行（v1.2.16-1.2.19）

手机上原来每一件物品都占满整行（图标 + 名称 + 副标题 + 按钮），一屏只能看三四条，扫一眼就到底。
现在按「条目有多长」分成两种排法，改动全在 `phone.html`：

| 区块 | 排法 | 依据 |
| --- | --- | --- |
| 必带 / 要找 / 回城交 | `.chips` 流式容器 + `.chip` 小块（图标 26px、名称 14px、数量单独一列），一行放两三个，自动换行 | 这三块每条只有「名字 + 数量」，没有长描述 |
| 要做 / 任务 tab | `.trow` 单行：名字在左，商人+点位数+目标数右对齐灰色 | 任务名短，元信息可压成一行 |
| 拿到 | 保持卡片式 | 判决理由有 2-4 条，压扁会看不清 |

配套细节：
- 数量不再拼进名字里（`信号干扰器 ×2` 拆成名字 + `.cnt`），名字过长时 `text-overflow: ellipsis` + `max-width: 54vw` 截断，不会把块撑破。
- 空区块用 `setCard(id, has)` 给卡片加 `.isempty`：去掉边框与底色，提示语改成左对齐小字 —— 空状态从 90px 高的空盒子变成一行灰字。
- 「＋1」按钮在 chip 里缩成 28px 高的 `＋`，避免小块被按钮撑高。
- 任务行原来那层 `.row > .grow > .task-head` 嵌套整个去掉，直接 `.trow` 三个子元素，行高从 96px 降到 60px 左右。

验证：真机（192.168.0.104:5555）逐屏截图核对，本局页一屏能看到「必带 + 要找 + 回城交 + 要做前 5 条」；
任务 tab 一屏列完 7 个任务（原来只能看到 5 个半）。

## 语义来源：eftarkov.com 全量任务原文（v1.2.13-1.2.15）

本地 `tasks.json` 只有 `type` + 一句描述，判断「这东西是要带进去，还是战局里再找」时踩过两次坑
（恶意环伺的信号干扰器被列成「要找」；「摄像头」抽出来对不上库里的「WIFI摄像头」）。
所以 v1.2.13 起把中文 wiki 的**全部 506 个任务目标原文**抓了下来做依据，机器可重跑。

抓取与产物（不在仓库里跑线上依赖，产物已落盘）：

- 脚本 `_probe\wiki_fetch.ps1` —— **必须存成 UTF-8 with BOM**，否则 PowerShell 5.1 按 GBK 读会 ParserError。
- 单任务 `_probe\wiki\<taskId>.json`（506 个，`taskId` 与本地 `tasks.json` 同源），汇总 `_probe\wiki-rows.csv`（1117 行）。
- 站点结构：`/task` 列表 20 条/页共 25 页；`/task/<id>` 详情；目标在 `<ul class="space-y-2">` 里，条目文本是第一个 `div.flex-1 > div`。

从 1117 行原文里得出的、**必须写进代码**的规律：

| 类型 | 数量 | 真语义 | 结论 |
| --- | --- | --- | --- |
| `mark` | 76 | 67 条「使用 MS2000 指示器标记」+ 5 条「放置信号干扰器」+ 4 条「找到货物」 | **标记类一律要带 MS2000 指示器**，与描述里有没有写工具名无关 |
| `plantItem` | 127 | 58 藏匿 + 42 放置/安装 + 27（TNT、火药、丙烷罐、修复设备、Wi-Fi 摄像头） | 全部带进去用 |
| `visit` | 204 | 「找到信号源 / 办公室 / 游乐场」都是**地点** | 不能算「要找」 |
| `findItem` / `findQuestItem` | 144 / 108 | 本地写「找到物品：X」；wiki 合成成「上交在战局中找到的：X N 个」 | 战局里找，之后交 |
| `giveItem` | 297 | 127 条带「战局中找到」= FIR 交付 | 分「回城交」与「战局里找」 |
| `useItem` | 9 | 全是「发射黄色/红色信号弹」 | 带进去用 |

物品名对不上是常态，`phone.go` 里对应三条兜底（缺一条就会漏项或列错名）：

1. `phoneItemByName` 只接受「候选 ≥3 字、库名比候选长 ≤6 字」的补全，命中后换成 `idx.byID[id].Name`
   —— 别名（`s` 字段，如「摄像头」）和正式名（`n` 字段，「WIFI摄像头」）都在 `sorted` 里，不换就会把别名当正式名显示。
2. `phoneFixItemName` 剥掉引导动词（找到并获取/并获取/上交/出售/放置…）与序数（第一个/第二块…），
   再去库名匹配；`phoneVagueNames`（物品/东西/货物/样本/资料…）一律不单独成项。
3. 兜底**不再从整句里截片段**：库里没有的名字直接放弃这一条，宁可少列一条，也不把「找到的物品」当物品名。

验证：`go test -run TestPhoneMarker` 覆盖 marker/plant 的分流；`/phone/board?map=<map>` 七个图逐图核过
（shoreline 带1找0、woods 带3找2交1、bigmap 带2找3、interchange 带4找3交3、factory4_day 带1找4交3、tarkovstreets 带2找3交2）。


## 目标语义：带 / 找 / 交 的分流（v1.2.12）

面板的「必带 / 要找 / 回城交」不是按物品表切的，而是按**每条 objective 的类型 + 措辞**切的，
入口是 `phone.go` 的 `phoneRoleOf(typ, desc)`：

| 判定 | 条件 | 落到哪 |
| --- | --- | --- |
| `phoneRoleCarry` | `plantItem` / `plantQuestItem` / `useItem`；`mark` 且描述里有「放置/安置/埋设/放下/藏匿」 | 必带（要带进图里用掉） |
| `phoneRoleFind` | `findItem` / `findQuestItem`；`giveItem` 描述里含「在战局中找到/取得/获得」 | 要找（进图后捡） |
| `phoneRoleTurnIn` | `giveItem` / `giveQuestItem`（不带「战局中找到」） | 回城交 |
| `phoneRoleSkip` | `visit` / `shoot` / `extract` / `mark` 的标记位置 | 不进这三栏，只出现在「要做」 |

全库 506 任务 / 1424 条目标的分布：giveItem 297、visit 204、shoot 196、findItem 144、plantItem 127、
findQuestItem 108、giveQuestItem 95、extract 86、mark 76（其中 67 条是标记位置、5 条是放置干扰器、4 条其他）、
buildWeapon 30、plantQuestItem 15、useItem 9（全是发射信号弹）。

**「恶意环伺」是这条规则的试金石**：它的 `mark` 是「放置信号干扰器」，必须进必带 ×2，
不能因为 `taskNeedsOf` 把「信号干扰器」记成「任务需要」就丢进「要找」。因此
`buildPhoneBoard` 维护一个 `carried` 集合，`taskNeedsOf` 补充进来的项若已被算作必带（按规范化名或 `id:` 前缀）就跳过。

两个必须记住的坑（都是真踩到的）：

1. **`taskNeedsOf` 会把能力要求展开成一堆具体物品**：「在塔科夫街区使用突击步枪或突击卡宾枪消灭任意敌对目标」
   一条 shoot，能展开出 75 把枪。所以补充项必须再过一道 `descAll` 闸门——物品名得真的出现在该任务的目标描述里。
   这条闸门同时滤掉了「海岸线纸地图 / 塔科夫街区海报 / Scav 玩偶」这类挂在 visit 任务上的道具。
2. **`items.json` 里有和地名/商人名同名的道具**：`塔科夫街区`（`6a426fbe99757acd420f64b0`）、`Prapor`（`67c04a9bd98287be7b0923d8`）。
   描述里一出现「在塔科夫街区……」就会被 `phoneItemInDesc` 当成物品命中，于是「取得记录」变成「找塔科夫街区」。
   `phoneNoiseName()` 用 `maps` 的 Title/Name 加商人名做黑名单；另外纯 ASCII 且 ≤4 字符的名字（`PRA`、`ADAR`）一律不参与匹配。
3. 名字抽不到时 `phoneCarryName` 会退回 `phoneDescShort`（找最早出现的引导动词，切掉地点前缀和动词），
   再过 `phonePlausibleNoun`（2–20 字、不含「任何/有关/信息/下落」这类词），不通过就返回空——
   **宁可这一条不列，也不编一个假物品名**。

`phoneCountIn` 从描述里读「×2」「2 个」「两个」，默认 1；`phoneBring.Count` 取同一物品在各任务里的最大值。

## 手机看旧页面：WebView 缓存（APK 1.8）

面板是「改完重启 exe 就生效」的东西，但 APK 里的 WebView 会缓存 `phone.html`，出现「服务器已经是新版、手机还是旧版」。
修法在壳里：`MainActivity.currentUrl()` 之后统一走 `bustUrl(u)`，给每次加载追加 `_t=<毫秒时间戳>`。

## 文件分工

| 文件 | 干什么 |
| --- | --- |
| `phone.go` | 物品索引、留丢判定、已拿清单、抓图 OCR、面板数据组装（`buildPhoneBoard`） |
| `routes_phone.go` | `/phone/*` 路由；页面从 embed 读 `phone.html` |
| `phone.html` | 整个前端（单文件，无外部依赖，深色三 tab） |
| `manifest.webmanifest` | 「添加到主屏幕」后按 standalone 打开，没有地址栏 |
| `phone_scan_test.go` | 真实截图回放：`TARKOV_PHONE_SHOT=<png>` `go test -run TestPhoneScanRealShot -v .` |
| `phone-loot.json` | 运行态：`{raid, items[], packed{taskId:[名字]}, baseline, at}` |

## 判定的实现位置

`phoneJudge(tf, state, id, name)` 是唯一的判决入口，优先级写死成五档：
进行中任务 > 未完成任务 > 藏身处（`filterHideoutNeeds` 按已建等级过滤）> 能换/能造 > 只值钱。
面板里的「已拿清单」不是存判决结果，是**每次组装时重新判**——任务交掉以后同一件东西的理由会跟着变。

## 抓图为什么是辅助

`phoneSnap` 用 `pressShotKey` 触发游戏内截图、轮询 6 秒找新文件、再 `ocrRows(25s, 1)`（空则 2 倍重试）。
但 EFT 的背包格子**只画图标不写名字**，OCR 命中集中在改装/装配界面。
所以主路径是手动「已拿 +1」（`/phone/loot` add），抓图只补「看得见名字」的场合。
基线机制（`Baseline`）保证第一次抓图不把满背包当新增。

## 前端口径

- 页面用带斜杠的 `/phone/`，`fetch` 全写相对路径（`board` / `snap` / `find` / `loot`），
  桌面 `/phone/board` 与手机 `/<token>/phone/board` 一份 HTML 通吃。
- 轮询 3 秒；`document.hidden` 时跳过，切回来立刻刷。
- `switchTab('task')` 一律调 `renderTask()`，里面没有 taskID 就转 `renderTaskList()`；
  **别再让 openTask 和 switchTab 互调**（栈溢出）。
- 顶部抓图按钮留在 `header`（任何 tab 都能一键抓），但基线提示条放在 `#tab-board` 里，
  否则切到别的 tab 还挂着。

## 安卓 APK 外壳（v1.2.9 起；当前 APK 1.9）

源码在 `D:\dsh-tmp\android`（不进仓库）：`app\AndroidManifest.xml`、`app\java\com\tarkov\phoneboard\MainActivity.java`、
`app\res\mipmap-xxhdpi\ic_launcher.png`、`build_apk.ps1`、`install_apk.ps1`。
工具链全部落在 `D:\dsh-tmp\android\`：`jdk\jdk-17.0.13+11`、`bt\android-14`（aapt2/d8/zipalign/apksigner）、
`platform\android-35\android.jar`、`debug.keystore`（androiddebugkey / android）。**没有 Gradle，也没有 AndroidX**，
所以一切系统能力都只能用手写 View + 反射，不能 `WindowCompat`。

出包：`powershell -NoProfile -ExecutionPolicy Bypass -File D:\dsh-tmp\android\build_apk.ps1`（约 15 秒，产物 `build\phoneboard.apk`）。
流程是 aapt2 compile → aapt2 link → javac --release 17 → d8 → 往 aapt2 的包里塞 classes.dex → zipalign -p 4 → apksigner。

踩过的坑（都值一条）：
1. **`setDecorFitsSystemWindows(false)` / `FLAG_FULLSCREEN` / `FLAG_LAYOUT_NO_LIMITS` 在 vivo 上全都不改窗口尺寸**。
   `dumpsys window windows` 里始终 `Requested w=1080 h=2304`（屏 2400），顶部一条状态栏高的黑边。
   真正管用的是 **`WindowManager.LayoutParams.fitInsetsTypes = 0`**，而它在 android.jar 里是 `@hide`，
   直接赋值编译不过 → **反射**设（`getField("fitInsetsTypes").set(attrs, 0)`）。改完 `Requested h=2400`，黑边消失。
   配合 `layoutInDisplayCutoutMode = SHORT_EDGES` 处理刘海。
2. **`immersive()` 不能在 `setContentView` 之前调**：vivo 上 `getWindow().getDecorView()` 还是 null，
   崩在 `DecorView.getWindowInsetsController()`（`NullPointerException` → `Unable to start activity`）。放 `setContentView` 之后并 try/catch。
3. **`adb install` 会弹 `com.android.packageinstaller/.PackageInterceptActivity`**，还夹一层「开启超级守护」广告页
   （取消按钮在 `(540,2187)`）。风险页勾选框是 `checkable` 的 CheckBox，文本 bounds `[288,2073][792,2127]` →
   点 `(540,2100)`；「继续安装」`[444,2218][636,2275]` → 点 `(540,2246)`。点之前先 `uiautomator dump` 确认状态，
   盲点容易点空（点空时 `dumpsys package … versionName` 不会变，可以据此判断装没装）。
4. **页面里所有静态资源必须写相对路径**（`../item-icons/…`、`../guide-images/…`）。写死 `/item-icons/…` 桌面端正常，
   手机端走 `/{token}/phone/` 时会绕过令牌前缀，图全 404——拿到页的图标一开始就是这样挂的。

壳的组成：全屏扑面（见 1）、`FLAG_KEEP_SCREEN_ON`、右上角 160×160 透明热点双击改地址、断线 3 秒重试并显示
「连不上电脑」提示、`shouldOverrideUrlLoading` 返回 false（攻略图留在壳里）、`onBackPressed` 转发到页面的 `window.__back()`（APK 1.9 起，见本文开头「返回栈」一节）。
默认地址写死在 `DEFAULT_URL`，与 `phone-token.txt` 里的令牌一致；改了令牌要重打包。