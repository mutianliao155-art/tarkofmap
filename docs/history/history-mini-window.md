# 小地图历史（v1.0.6 ~ v1.1.68）

小地图窗口的所有改动记录。改小地图之前必读，尤其是 v1.0.8（回调槽位耗尽）与 v1.1.62/63（背景错位根因），
这两条一旦回退就会复发同样的故障。

已被拆到此处的段落：v1.0.6 底色不画、v1.0.7 拖动+悬停卡片、v1.0.8 自己消失根因、透明化改革指针、
v1.1.62/63 背景对齐、v1.1.64/65 攻略图看不全、v1.1.66 缩放被重置+语音、v1.1.67 第三条隐藏路径、v1.1.68 定版出包。

相关文件：`docs/history/v1.1.54-61-mini-history.md`（更早六个版本）、`docs/history/v1.1.61-mini-transparent-drag.md`。

---

## v1.2.71：放大后跟随不居中 —— 居中的系数用错了尺寸

**用户报的**：「小地图放大后就不跟踪了」「小地图放大后跟踪就不居中了」。

**根因**：`u/v` 是**相对底图内容**的比例，但 `centerOnArrow` 拿视口尺寸当系数
（`view.x = rect.width/2 - u*rect.width*view.z`，`rect = screenEl.getBoundingClientRect()`）。
小地图里 `#screen` 撑满 iframe、`#map` 只是按 contain 塞进去的那块：

- 横向：`#map` 宽 100% → `mw == w`，系数碰巧相等，**横向从来不偏**（这也解释了为什么
  症状看起来是「只有纵向跳」）。
- 纵向：`mh` 由底图宽高比决定。海关 1062.5×535.2 → `mh` 只有视口高的 47%；灯塔 1059×1723
  → `mh` 是视口高的 1.63 倍。误差 `= v*(h-mh)*z`，**随 view.z 线性放大**。

autoFit 状态走 `miniFit()`（用的是 `mapEl.offsetWidth/offsetHeight`，是对的），
所以整图状态下看着正常；一按放大 `miniAutoFit` 关掉、改走 `centerOnArrow`，立刻开始偏，
放大越多越偏 —— 与用户描述完全一致。

**改法**：抽出 `centerViewOn(u, v, zMin)`，用 `screenEl.clientWidth/Height` 定中心、
用 `mapEl.offsetWidth/offsetHeight` 定系数，末尾 `clampView() + applyView()`。
`centerOnArrow`、`gotoZone`、`applyPointFocus` 三处原本各写一份同样的公式，全部改成调它 ——
**以后不许再出现第二份「居中到某个点」的实现**。

**实测（v1.2.71，mini iframe 视口 3378×1361、海关 mw=3378 mh=1702）**：

| 状态 | z | 旧公式箭头偏离视口中心 | 新公式 |
| --- | --- | --- | --- |
| autoFit | 0.7996 | dy +204.5 | dy 0 |
| 放大 1 次 | 1.16 | dy +296.7 | dy 0 |
| 放大 3 次 | 2.44 | dy +624.0 | dy 0 |
| 放大 5 次 | 5.13 | dy +1312.0 | dy 0 |
| 放大 7 次 | 7.43 | dy +1900.2 | dy 0 |

新公式在 u/v = (0.30,0.75) / (0.55,0.42) / (0.90,0.10) / (0.05,0.95) / (0.50,0.50)
五个位置、z 从 0.8 到 7.43 全部 dx=0、|dy| < 3.6px（残差来自 marker 32.9px 外接框的取整）。

离线复算脚本 `_probe/center_math.py`（按 mini 视口 420×451 算，海关 v=0.5 时旧公式偏 -173.6px）。

---

 | --- | --- | --- |
| autoFit | 0.7996 | dy +204.5 | dy 0 |
| 放大 1 次 | 1.16 | dy +296.7 | dy 0 |
| 放大 3 次 | 2.44 | dy +624.0 | dy 0 |
| 放大 5 次 | 5.13 | dy +1312.0 | dy 0 |
| 放大 7 次 | 7.43 | dy +1900.2 | dy 0 |

新公式在 u/v = (0.30,0.75) / (0.55,0.42) / (0.90,0.10) / (0.05,0.95) / (0.50,0.50)
五个位置、z 从 0.8 到 7.43 全部 dx=0 dy<3.6px（残差来自 marker 的 32.9px 外接框取整）。

离线复算脚本 _probe/center_math.py（按 mini 视口 420×451 算，海关 v=0.5 时旧公式偏 -173.6px）。

---

## v1.2.65/66（2026-12-06）：走到地图边缘时箭头不居中

用户：「在地图边缘的时候，小地图的跟随不会把我的箭头居中」。

### 两道门都要拆
1. **`clampView()` 的夹取没有松弛量**：`view.x` 被夹在 `[w-cw, 0]`，
   `u=0` 时箭头只能落在屏幕左边、`u=1` 时只能落在右边。要把箭头放正中，
   需要的偏移恰好是**半个视口**（`u=0` 要 `view.x=w/2`，`u=1` 要 `view.x=w/2-cw`），
   所以半屏就是最小松弛量。改成：
   ```js
   const slack = (MINI_MODE && miniFollow) ? 0.5 : 0;
   const sx = w * slack, sy = h * slack;
   view.x = Math.min(Math.max(ax, 0) + sx, Math.max(Math.min(ax, 0) - sx, view.x));
   ```
   （`ax = w - cw`。只在 `MINI_MODE && miniFollow` 时给，主界面和关掉跟随的小地图不受影响。）
2. **`centerOnArrow` 把 `u/v` 夹到 `[0.022, 0.978]`**：贴边时被当成「在 0.022 处」摆，
   于是真实箭头永远偏一边。改成 `isFinite` 挡脏数据，越界不再夹。
3. **`miniFollowTick` 里 `view.z <= 1.02` 就 return**：小地图默认是「整图塞进小窗」（z<1），
   于是走到哪都不跟随 —— 这条正是用户报的现象的主因。删掉。

### 一个必须配套的改动：`centerOnArrow(zoomTo)`
它原来无条件 `view.z = Math.max(view.z, 4)`。跟随一旦在任何缩放级别生效，
每次跟随都会把视图顶到 4 倍，小地图变局部特写。改成 `zoomTo > 0` 才改缩放：
- 点「定位」按钮 → `centerOnArrow(4)`（看清周围）；
- 跟随 / 缩放后重摆 / 刷新 / 打开跟随 → `centerOnArrow(0)`（只平移）。

`bindMiniHost` 里的 `case 'follow'` 也去掉了 `view.z > 1.02` 那道门槛，
否则用户在整图状态打开跟随，看起来像「点了没反应」。

### 验证（真机 `index.html?mini=1`，视口 3378×1361，`z=0.7996`）
`shotAt = Date.now()` 之后（`posAgeMs` 的判据是 `shotAt` 不是 `lastPosition.at`）：
- `u=0.02 v=0.05`（左上角）→ 跟随后箭头屏幕位置与视口中心的偏移 **x=0, y=0**；
- `u=0.95 v=0.92`（右下角）→ 同样 **x=0, y=0**；
- `miniFit()`（autoFit 状态）本身也能居中：左上角 x=0 / y=-13.6，右下角 x=0 / y=-250.9
  （y 的残差是 `contain` 缩放下限 + 图本身的长宽比，跟随 tick 会补上）；
- 跟随不再改缩放：`z` 全程 0.7996。

---



- **地图底色不画**：`mini.html` 的 `#inner` / `#inner svg` 背景改 `transparent` 并去掉 `box-shadow`（透明块带投影会留暗边）；
  `app.css` 的 `#screen` / `#map` 背景由 `#202c33` 改 `transparent`（那圈比页面亮的灰蓝底）。
  标题条 `#title` 与底栏 `#bar` 仍是 `#0B1418` 不透明。
- 验证法：`getComputedStyle` 看 `#inner` / `#inner svg` / `#screen` / `#map` 的 `backgroundColor` 应是 `rgba(0, 0, 0, 0)`；
  像素法：小地图开/关两帧同点比对，空处差值 ≤3/255 即视为底色已去掉（有线路的地方差值大是正常的）。

## v1.0.7 补充（2026-11-30）：小地图拖动 + 悬停卡片

- **拖动为什么以前没生效**：窗口是 `WS_POPUP` 无边框，客户区整个被 WebView2 子窗盖住，
  `WM_NCHITTEST` 到不了父窗口，`mini_window.go` 的 `miniHitTest` 返回 HTCAPTION 从来没被用过。
  现在：`mini.html` 标题条 pointerdown/pointermove 用 `e.screenX/screenY` 算位移（×`devicePixelRatio`）
  → `POST /mini-window/nudge {dx,dy}`（`main.go`，校验 ±4000）
  → `nudgeMiniWindow()`（`mini_window.go`，用 `findMiniWindow()` 找窗）→ `PostMessage(wmMiniDrag = 0x8000+0x4C)`
  → `miniWindowWndProc` 的 `case wmMiniDrag` 做 `SetWindowPos(hwnd, hwndTopmost, L+dx, T+dy, 0,0, swpNoSize|swpNoActivate)`。
  窗口自己的监视循环会把新 rect 写回状态文件（日志 `mini window moved X,Y`）。
  实测：模拟按住标题条 +80/+60 → rect 2996,24 → 3076,84，`/mini/state` 同步更新。
- **悬停卡片**：`mini.html` 里 `#tipcard`（`#0B1418F2` 底、`z-index:45`、`pointer-events:none`），
  `bindTaskTip(node, task)` 把 pointerenter/pointermove/pointerleave 挂到任务多边形和任务点上，
  内容 = 任务名（`b`）+ 商人·等级（`.tr`）+ 前 4 条目标（`.ob`，多的显示「…还有 N 条」）。
  `renderLayers()` 开头调 `hideTaskTip()`。SVG 原生 `<title>` 仍保留，但 WebView2 里弹不出来，别指望它。
- 验证：agent 浏览器开 `mini.html`，对 `#tasks` 里第一个节点 dispatch `pointerenter` →
  `#tipcard` display=block，文本「药剂师 / 医生 / 在海关找到装有设备的箱子 …」。窗口里没有战局时
  页面只显示「· 上一局」，没有任务点，悬停无从验证——要在进图后才看得到。

## v1.0.8（2026-12-01）：小地图「开一会儿自己没了」根因修复

**根因：Go 的 syscall.NewCallback 槽位耗尽。**
`syscall.NewCallback` 在 runtime 里占全局槽位，上限 `cb_max = 2000`
（`.build/go/src/runtime/zcallback_windows.go`），超了直接
`fatal error: too many callback functions` —— 这是 `throw` 不是 `panic`，
`recover()` 抓不到，进程当场消失、日志一行不留。

旧代码两条高频路径现建现丢闭包（闭包捕获变量 → 每个 funcval 不同 → 每次吃新槽位）：
- `mini_window.go` `wakeMiniWebview()` —— 每 tick%4（≈160ms）一次
- `mini_window.go` `flagNoHitRediscover()` —— 递归里每个子窗一次

结论：小地图开着 **7 分钟左右就把 2000 槽位吃完**。与 app.log 里
23:06/23:17/23:31/23:37 四个 pid 每 10–15 分钟换一个、且**从来没有**
`mini window failed` / `main server gone, closing` 完全吻合。

**修法**（v1.0.8）：回调指针包级缓存，捕获值走包级变量。
- `mini_window.go:268-309` 新增 `enumChildOnce()` / `walkOnce()`，用 `sync.Once` 只建一次；
  `flagNoHitRediscover` 的递归改成**迭代式逐层枚举**（栈）。
- `ui_windows.go` `destroyOrphanWindows()` 同样改成 `enumWindowsOncePtr()` +
  `enumWindowsPid` / `enumWindowsOrphans` 包级变量。
- 坑：第一版在 `enumChildOnce()` 里拿 `enumChildMu`，而调用方已持同一把锁 → 死锁。
  回调创建用 `sync.Once`，锁只管工作区。
- 备份：改动前的原件已归档到 `D:\dsh-tmp\tarkov-cleanup\`（不在项目里了，git 历史仍可追溯）。

**验证**：`/d/dsh-tmp/cbtest` 死循环 NewCallback 新闭包 ≈1600 轮崩（复现）；
`/d/dsh-tmp/cbtest2` 同模式跑 30000 轮 `survived`（修复有效）。
实机：v1.0.8 起来后小地图 pid 372 从 00:01:26 活到 00:25:00（**23.5 分钟**），
最后是日志里明确记了 `mini window process killed pid=372` —— 正常关闭，不是崩溃。
改动前 10 分钟内必换 pid 且**从来没有**任何结束日志。

## 小地图透明化改造史 → `docs/history/v1.1.54-61-mini-history.md`

v1.1.54 ~ v1.1.61 的六个版本（只淡填充 / 真透明 / 隐身导致看不见 / 面板下限 / 去按钮 / 拖动零延迟）
连同全部试错记录已搬到那个文件，改小地图之前先读它。速查：

- **真透明**只能是「窗口对捕获隐身 + 截背后画面贴 canvas」，WebView2 自己永远画白（runtime 158 已知回归）。
- **只淡填充**靠 `fill-opacity` 继承属性；`stroke-opacity` 独立，墙线不受影响。
- **压色三次方** `t = panel**3`，线性压色会让 45% 看起来像灰玻璃。
- **拖动零延迟**靠平移缓存帧 + 静止 220ms 后用响应头 `X-Win-X/Y` 校准；抓帧 16ms、JPEG q86 已到顶。
- **串流里看不见**是因为 `WDA_EXCLUDEFROMCAPTURE` 对串流也生效；要看得见就把 `mini-window.json` 的 `capture` 设 true。

## v1.1.62/63（2026-12-02）：小地图背景与真实背景**对齐**（拉伸 9.8% 的错位）

**用户报**：「小地图里的背景和真实背景错位了」+ 一张实拍（小地图窗口右上，背景是静止深色块）。

### 根因：合成阶段把整窗帧压进了视口
`mini.html` 的 `#wrap` 是 `top:22px; bottom:27px`，iframe 视口只有 **420x451**；
而 `/mini/backdrop.jpg` 抓到的是**整个窗口 420x500**（含 22px 标题条 + 27px 底栏）。
`app.js` 的 `startBackdrop()` 却 `drawImage(bmp, 0, 0, cv.width, cv.height)` 把它**缩放**进画布
→ 纵向压掉 **9.8%**（500→451），底部错位 **49px**、整体上移 **22px**。抓帧链路本身完全准确
（背后垫四色窗，`/mini/backdrop.jpg` 采样 `(60,60)=255,0,254`、`(300,400)=1,255,255` 精确）。

### 修法（两条）
1. **帧 1:1 贴，不缩放**：`cache` 保持帧原始尺寸（`cache.width = bmp.width`），
   `paint()` 里 `ctx.drawImage(cache, dx, dy)`，`dx = sx - round(miniViewInsetX*k)`、`dy` 同理。
2. **视口偏移由外壳实测送来**：`mini.html` 的 `viewInset()` 用 `frame.getBoundingClientRect()`
   返回 `{x, y}`，随 `send('alpha', {…, ox, oy})` 发进 iframe。**不要写死 22/27**，标题条高度以后会改。

**补边的坑**：不能拿 `dx/dy` 的正负当判据 —— 固定 -22px 偏移时底边其实被帧盖住，
旧写法会贴一行拉伸的假内容。必须按"帧实际落在画布哪儿"算：
```js
const gapL = Math.max(0, dx), gapT = Math.max(0, dy);
const gapR = Math.max(0, W - (dx + cache.width)), gapB = Math.max(0, H - (dy + cache.height));
```

### 验证法（可复用）
背后垫一个四色窗（`D:\dsh-tmp\quadbg*.ps1`，WinForms 无边框 + `Add_Paint` 四色 +
`SetWindowPos(quadHandle, miniHwnd, SWP_NOMOVE|SWP_NOSIZE|SWP_NOACTIVATE)` 压到 mini 之下），
然后 `capture=false` 隐身抓帧 6 秒让 canvas 装满四色，再 `capture=true` **冻结**
（此时 `/mini/backdrop.jpg` 返回 503，canvas 停在最后一帧，窗口又能被 `CopyFromScreen` 抓到），
最后扫描交界：实测 **x=212 品红→蓝、y=252 品红→黄**，理论值 210/250（差 2px 是抗锯齿），**错位消除**。

### 坑
- 找 mini 窗口**不能用 `FindWindowW` 按中文标题**（返回 0）：用 `EnumWindows` + `GetWindowTextW`，
  回调里给 `$script:` 变量赋值。mini 顶层窗 class=`webview`，标题=`塔科夫小地图`。
- 浏览器同源验证要开 `http://127.0.0.1:8787/?mini=1`；开 `/mini.html` 拿到的是外壳（里面才是 iframe），
  `document.getElementById('miniBackdrop')` 为 null。
- `bcdp_js` 的 async 表达式返回 `{}`：用 `fetch().then(...).then(()=>{window.__cmp=...})`，另起一次读 `window.__cmp`。
  表达式以 `; 'text'` 结尾会报 `SyntaxError: Unexpected token ';'`。
- `GetWindowRect` = `GetClientRect` = 420x500，`GetDpiForWindow` = 96（无边框 WS_POPUP，客户区即窗口）。

## v1.1.64/65（2026-12-02）：小地图悬停卡片里的攻略图「看不全」

**用户报**：「鼠标悬停小地图任务点的时候，任务图过大看不全」。真因两条，都在 `#stepTip` 的图上：

1. `object-fit:cover` + 固定 `max-height`（主界面 172px / 小地图 96px）—— 攻略图是 **640x360** 的横图
   （实测 2084 张 webp，2082 张 16:9，ratio p05=1.77 p95=1.78），塞进固定高度就把左右**裁掉**一截。
2. 卡片本身**没有 max-height / overflow**：小地图窗口只有 451 高，文字一多卡片比窗口还高，底部直接被窗口边缘切掉。

**修法**（`app.css` + `app.js`）：
- CSS：`#stepTip` 加 `max-height:calc(100vh - 20px);overflow:hidden`；图片改成
  `height:var(--st-img-h,172px);object-fit:contain`（盒子高度由 JS 给，内容原样装，绝不裁）。
  mini 段删掉写死的 `max-height:96px`。
- JS 新增 `stepTipFit()`（`app.js` 的 `stepTipPlace` 之前）：先把所有 img `display:none` 量一次纯文字高度，
  再按 `maxH = max(140, innerHeight-20)` 反算每张图能给多高（16:9 反推），写进 `--st-img-h`。
  - 两张挤不下就**先减到一张**（`while (keep>1 && h<STEP_IMG_MIN)`），而不是把两张都压成细条；
  - `h < 60` 时干脆不贴图，留一句「窗口太小，攻略图请在任务树里看」；
  - `stepTipShow()` 末尾调用，并在图 `load` 事件里再调一次（webp 固有尺寸没到时盒子会被算小）；
  - `window.resize` 时重排（小地图拖拽改尺寸会触发）。
- `stepTipPlace(ev)` 加 `lastTipEv` 兜底：图加载完的重排拿不到原始事件时按上次位置摆。

**实测**（浏览器 `?mini=1` 同源，用 `Object.defineProperty(window,'innerHeight',...)` 模拟小窗高度）：
| innerHeight | 卡片高 | --st-img-h | 图 | 是否装得下 |
|---|---|---|---|---|
| 451（小窗真实） | 220（1 步）/ 330（3 步） | 124px | 220x124 | ✅ |
| 260 | 220 | 124px | 220x124 | ✅ |
| 170 | 221 | — | 已移除 | 换成一句提示 ✅ |
| 150 | 136 | 40px | 40 高 | ✅（阈值改 60 后走提示分支） |

**坑**：
- `System.Drawing.Image.FromFile` 读 **webp 报「内存不足」**（GDI+ 不支持），要量 webp 尺寸只能自己解析头
  （VP8 / VP8L / VP8X 三种，脚本 `D:\\dsh-tmp\\webpdim.py`）。
- `stepTipFit` / `stepTipPlace` / `stepTipShow` 在页面里 `typeof` 是 `undefined`（不在 window 上），
  验证只能靠**行为**（dispatch `pointermove` 到标记点 → 读 `#stepTip` 的 `getBoundingClientRect`），
  别指望直接调函数。
- 卡片会被 1 秒刷新周期里的 `stepTipEl.hidden = true` 收掉（`app.js:766`），
  脚本验证时先 `stepHoverSig=''` 重置再 dispatch，否则「内容没变就不重画」会挡住。
- 本机没有 `node`，`node --check` 用不了；JS 语法只能靠 `go build`（embed 不校验）+ 浏览器加载看有没有报错。

## v1.1.66（2026-12-03）：小地图缩不回来 / 语音太频繁

用户两条：「1.语音太频繁 2. 小地图不能缩放了，一缩放就重置大小」。

### 缩放被重置：`miniFit()` 每 750ms 把视口算回去
`render()` 末尾有 `if (MINI_MODE && miniAutoFit) miniFit();`，而 `refresh()` 每 **750ms** 调一次 `render()`。
`miniFit()` 是「整图等比塞进小窗」——只要 `miniAutoFit` 还是 true，用户怎么缩放都会被下一拍抹平。
壳上的 ＋/－ 按钮**自己关了** `miniAutoFit`（`case 'zoomIn'/'zoomOut'`），所以按钮能用；
但**滚轮、双击、双指缩放、手动拖动四条路都没关**，于是「一缩放就重置」。

修法（三条，都在关 autoFit）：
- `zoomAt()` 开头加 `if (MINI_MODE) miniAutoFit = false;` —— 滚轮（`app.js:1056`）和双击（`:1063`）都走它，一处覆盖两条路。
- `pointermove` 里单指拖动分支（`view.x += dx`）前加同样一句 —— 不然拖了等于没拖。
- `pointermove` 里双指分支（直接改 `view.z`，绕过 `zoomAt`）也加 —— 否则手机/触摸屏捏合无效。
「复位」按钮仍走 `case 'reset': miniAutoFit = true; miniFit();`，行为不变。

**实测**（浏览器 `?mini=1`，dispatch `WheelEvent`）：
`autoFit` 从 `true` 变 `false`，连续 5 次滚轮后 `z` 稳定在 **2.5707** 不再回落，
持续 10 秒采样 11 帧全部 `2.5707`（改前第二拍就回落到 0.5899）。

### 语音太频繁：三个数一起放宽
`app.js` 常量（4374-4389 一带）：
| 常量 | 旧 | 新 | 作用 |
|---|---|---|---|
| `VOICE_MIN_GAP_MS` | 2200 | **8000** | 任意两句话的最小间隔 |
| `VOICE_BUCKET_M` | 5（写死 `Math.round(x/5)`） | **20** | 同一个方向词，剩余距离变 20 米才换一句 |
| `VOICE_REPEAT_MS` | 3500 | **12000** | 兜底（同 key 现在直接不重播） |

`voiceSpeak()` 逻辑改写：
```js
const urgent = /^(arrive|uturn|otherfloor)/.test(key);
if (!force) {
  if (key === VOICE.lastText) return;              // 同一句只说一次，不再按时间重播
  if (!urgent && now - VOICE.lastAt < VOICE_MIN_GAP_MS) return;  // 紧急类不受整体间隔约束
}
```
「到了 / 掉头 / 不在这层」晚 10 秒说就没意义，所以给它们开后门；其余（方向 + 距离 / 拐弯）严格限流。

配套：`voiceTick()` 里位置过期提示 `25 秒` → **60 秒**（`lastStaleHintAt`），
原来每 25 秒就插一句「先截一张图定位」，站着不动也一直念。

**坑**：`Math.round(rest / 5)` 写了 5 处（`turn` / `seg` / `dir` / `segF` / `rest`），
必须一次性全换成 `/ VOICE_BUCKET_M`，漏一处那一路就还是 5 米一跳。

### 出包
`build.ps1 -Bump patch` → **v1.1.66 (2026-12-03T00:14)**，pid 35836，备份 `TarkovLocalMap.exe.20261203-001418`；
`go vet` / `go test` 均过。`/app-version` → 1.1.66；`/mini/backdrop` → `{"excluded":true}`；
`/mini/state` → `{"opacity":0.6,"clickThrough":true,"x":2967,"y":258}`。

## v1.1.67（2026-12-03）：缩放的第三条隐藏路径（地图 id 抖动 → resetView）

v1.1.66 修好滚轮/双击/拖动/双指之后，还有一条：`render()` 里 `if (id !== lastViewMap) resetView();`。
`/position` 每次都带 `ID`，小地图在「等战局 / 上一局」之间切换、或者用户手动选图时，
`id` 抖动一次就 `resetView()` → 里面 `miniAutoFit = true; miniFit();` → 用户缩好的视口又回整图。

改成：
```js
if (id !== lastViewMap) {
  lastViewMap = id;
  if (!(MINI_MODE && !miniAutoFit)) resetView();   // 小地图里用户自己缩放过就不复位
}
```
「复位」按钮仍走 `case 'reset': miniAutoFit = true; miniFit();`，随时能回整图。

**实测**（浏览器 `?mini=1`，4 次滚轮 → `z=1.2715` / `autoFit=false`，随后 15 帧 × 500ms ≈ 11 秒采样）：
全部 `1.2715 / false`，一次没回落。

出包 **v1.1.67 (2026-12-03T00:18)**，pid 36160，备份 `TarkovLocalMap.exe.20261203-001806`；
`go vet` / `go test` 过。`/app-version` → 1.1.67；`/mini/backdrop` → `{"excluded":true}`；
`/mini/state` → `{"opacity":0.6,"clickThrough":true,"x":2967,"y":258}`。

## v1.1.68（2026-12-03）：v1.1.66/67 的定版出包

只是把上两个版本定版出包，代码无新改动。出包顺手清掉根目录残留的 `tarkovmap.exe`（51 MB dev 产物）——
它和 `TarkovLocalMap.exe` 并存时容易误启动、抢 `127.0.0.1:8787`，build.ps1 会因此报「进程没起来」。

出包 **v1.1.68 (2026-12-03T00:22)**，pid 36844，备份 `TarkovLocalMap.exe.20261203-002238`；`go vet` / `go test` 均过。

**上线后核对**（`/app.js` 是 embed 后的真实字节）：
| 标记 | 结果 |
|---|---|
| `if (MINI_MODE) miniAutoFit = false;` | 3 处（zoomAt / 单指拖动 / 双指捏合） |
| `if (!(MINI_MODE && !miniAutoFit)) resetView();` | ✓ |
| `VOICE_MIN_GAP_MS = 8000` / `VOICE_BUCKET_M = 20` / `const urgent =` | ✓ |
| `lastStaleHintAt > 60000` | ✓ |
| `--st-img-h`（v1.1.64 的攻略图自适应） | ✓ |

缩放实测：4 次滚轮后 `z=1.2715`、`autoFit=false`，7 秒后仍 `1.2715 / false`（未回落）。
`/mini/backdrop` → `{"excluded":true}`；`/mini/state` → `{"opacity":0.6,"clickThrough":true,"x":2967,"y":258}`。
