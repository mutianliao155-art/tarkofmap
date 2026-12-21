# 健身房 QTE 自动点击历史（v1.3.19 起）

藏身处健身房同心六边形 QTE 的辅助功能：从「只读声画提示」改成 **像素读取 + 预测 + 模拟鼠标左键**（参照 TarkBot 的 `app/interact/gym.py` / `app/gym_bot.py`）。

---

## v1.3.21（2026-12-21 22:29）：模拟左键改成「按下 → 保持 43ms → 松开」

- 45ms 这一轮用点击后条带亮像素的平均 RGB 直接判读成败：成功约 20ms 内变绿（60/99/53），#11（wT=9px、v=238px/s）变红（140/54/54）→ 前 10 拍命中、仅最后一拍失败。
- 参照 `J0nathan550/Tarkov-Gym-AHK`：纯固定时序宏，每拍 `LButton down` → `Sleep 43.2ms` → `LButton up` → `Sleep timings[i]`，`timings = [2397, 1627, 1637, 1667, 1727, 1707, 1732, 1657, 1647, 1607, 1522, 1462, 1467, 1422, 1352]`。它的按下→下一次按下间隔与本程序视觉预测的中心重合时刻 P 间隔逐拍相差 ≤57ms、累计差 25ms/10 拍 —— 节奏表与视觉预测指向同一个点，宏真正多出来的是**按住时长**。
- `internal/gym/host_windows.go`：拆出 `mouseDownLeft(pt) (time.Time, error)` / `mouseUpLeft() error`；新增常量 `gymClickHold = 43 * time.Millisecond`；`sendLeftClick(pt) (time.Time, error)` = 按下 → `waitUntil(pressedAt+43ms)` → 松开，返回按下时刻。`late` 的基准从「松开之后」改为「按下返回的时刻」，日志与 dump `@` 标记多带 `hold=43ms`。
- 提前量仍是 45ms（lead 不变）。哪一拍仍失败，优先调 lead 而不是再加按住时长：按键「事件」若在按下沿被判定，45ms 提前 + 43ms 按住会覆盖从 P−45 到 P−2 的区间，把提前量缩小可把整个区间向 P 平移。
- 待办：真机跑一轮后看失败拍数；稳定后撤掉 `web/app-panels.js` 里的 `dump:true` 并清 `gym-frames`。

## v1.3.20（2026-12-21 22:24）：真机标定点击提前量 20 → 45ms

- 22:12 版（抓帧矩形改对之后）真机第一轮 11 击：前 7 拍命中，后 4 拍（#8–#11）落空；上一版 dump 写满 1200 帧就停，只覆盖到 #8，后三拍没有证据。
- 把 dump 上限扩到 4000 帧、并在「等待 Due 期间」和「点击后 420ms」继续逐帧落盘（仅 `TARKOV_GYM_DUMP` 时生效，生产路径不变）后再测一轮 12 击：#1–#8、#12 命中，#9/#10/#11（倒数 4/3/2）失败。
- 逐帧数据（P = 预测中心重合时刻，按抓帧完成时间计；early = P − 落键；allowTime = (wT−wM)/2 / v，即「环整体落在目标带内」的半窗）：

  | # | v px/s | 目标带宽 wT | early | allowTime | 结果 |
  |---|---|---|---|---|---|
  | 1 | 102 | 23 | 14.9ms | 88ms | 中 |
  | 2 | 129 | 22 | 16.4ms | 66ms | 中 |
  | 3 | 134 | 20 | 19.4ms | 60ms | 中 |
  | 4 | 132 | 19 | 20.3ms | 57ms | 中 |
  | 5 | 133 | 18 | 16.9ms | 53ms | 中 |
  | 6 | 159 | 17 | 18.1ms | 41ms | 中 |
  | 7 | 161 | 15 | 13.7ms | 37ms | 中 |
  | 8 | 184 | 14 | 18.6ms | 30ms | 中 |
  | 9 | 182 | 11 | 16.7ms | 22ms | 败 |
  | 10 | 210 | 10 | 15.4ms | 17ms | 败 |
  | 11 | 241 | 9 | 13.2ms | 10ms | 败 |
  | 12 | 340 | 4 | 6.8ms | 1.5ms | 中（最后一拍，见下） |

- 结论：不是识别问题（等待期逐帧看到 gap 15.3→12.5→9.2→并合，读数与预测一致，P 误差约 ±3ms）。是**时序系统性偏晚**：抓帧时间戳晚于画面真实时刻（DWM/GDI 合成滞后）加上输入与判定延迟，游戏判定到的那一帧比落键晚 L≈40–48ms。命中条件 = 判定时环仍落在目标带内：|L − early| × v < (wT−wM)/2。用上表解不等式：#8 中 → L < 48.5ms；#9 败 → L > 38.6ms；#10 → L > 32ms；#11 → L > 23.6ms；#1–#7 的宽窗全部自洽。
- 随着成功次数累积，目标六边形逐拍缩小（wT 23→14→11→9px），容错窗从 88ms 缩到 10ms；同样是「提前 13~20ms 落键」，对慢拍是正中偏早、对快拍就变成判定时已越过中心 20~30ms。
- #12 距离 #11 隔了 6.1s、目标带骤缩到 4px、速度 340px/s，却在 allowTime 只有 1.5ms 的情况下命中 → 它不是普通一拍，是组末的确认/收尾，不参与提前量模型。
- 改动：`internal/gym/config.go` 的 `DefaultClickLead` 20ms → 45ms（并写下上述依据）；`internal/server/routes_gym.go` 两处缺省 20 → 45；`web/index.html` 的 `#gymLead value` 20 → 45；`web/app-panels.js` 两处缺省 20 → 45；`internal/gym/gym_test.go` 的 `wantDue` 改为 `wantContact.Add(-cfg.ClickLead)`。`build.ps1 -Bump patch` → **v1.3.20（2026-12-21T22:24）**。
- 待办：`web/app-panels.js` 的 `gym/start` 目前仍带 `dump: true` 用于本轮标定，验证稳定后要撤掉并清掉 `gym-frames/`。

---

## v1.3.19（2026-12-21）：只读节拍提示 → TarkBot 式自动点击

### 背景

- v1.3.18 的 `internal/gym` 是「只读单轮提示」：抓六边形中心三行像素、找左右对称峰值算 `Target/Moving`，预测到达时刻后 `Beep` + 闪白条，**仍需玩家自己按左键**；主面板文案写着「全程手动按左键，严禁输入注入」。
- 反重力在此之上留了一批未提交改动（`git diff` 备份在 `D:\AI\10-临时工作区\gym-readonly-uncommitted-20261221.patch`）：改了标定（`CenterY .742`、`MinRadius .08`）、放宽 `maxWidth`、子进程 stderr 上屏、3 分钟连续会话——**仍然是只读提示**，没有解决「没帮玩家点」这件事。
- 用户要求参照 TarkBot（像素/模板匹配自动做藏身处任务和健身房 QTE）、Bowhza/EFT-Bot 这类模拟点击项目看。结论：Bowhza/EFT-Bot 只做耐力/力量/隐蔽技能训练，没有健身房 QTE；TarkBot 有完整做法。

### TarkBot 的做法（读源码得到，2026-12-21）

`app/interact/gym.py`：

- `REP_ROI_FRACTIONS = (1000/1920, 783/1080, 1201/1920, 830/1080)`：只截六边形**右半边一条水平走廊**（x 相对整个窗口，y 相对整个窗口高度），不截整个六边形、也不截中心——中心有鼠标图标。
- `ICON_ROI_FRACTIONS = (890/1920, 735/1080, 1035/1920, 890/1080)` + `gym_rep_hexagon` 模板：**先**确认图标在（说明还有一个 rep 没做），再读条带。
- `read_lines`：`profile = np.asarray(img.convert('L')).max(axis=0)`（**每列最大值**，不是均值）；`> 100` 的连续亮段，宽 ≥2；每段 `weights = profile[first:last+1]-threshold`，`centre = Σ(col*weight)/Σweight`；≥2 段时最左段中心 = 固定内边框右边(target)，最右段 = 收拢外环右边(moving)，`gap = moving-target`，`touch = (w_target+w_moving)/2`（边沿相碰时的中心距）；只有 1 段 = 并合（gap 0）；3 段时只用最外两段。外环大小每帧都变，**不能模板匹配外环**。
- `open_hideout / open_gym / is_fatigued / finish_workout` 全是 `NotImplementedError` 桩：TarkBot 只做「已经在训练界面后反复点 QTE」。

`app/gym_bot.py`：

- 时钟全用 `time.perf_counter()`；`IDLE_POLL=0.1`、`CLICK_GAP=0.0`、`AIM_COLUMNS=0.0`、`CLICK_LEAD=0.020`、`SPEED_SAMPLES=12`、`REP_COOLDOWN=0.5`。
- 每次 look 抓一次 `look_roi`（约 50ms），**以「抓完的时刻」为像素时间锚点**（锚在开始会系统性早约 12ms = 4 列，打偏）。
- 读数进 `deque(maxlen=12)`，用最老与最新两条算外环速度 `speed=(far-near)/(recent-first)`；`due = captured + (gap - AIM)/speed - CLICK_LEAD`。
- 只有 `(gap - touch)/speed ≤ look 周期` 或 `due - now ≤ look 周期` 才「拍板」：睡到 due、清轨迹、`pyautogui.mouseDown/mouseUp(strip 中点)`（不用 `pyautogui.click`，它内部先存截图约 100ms）。用 Python `time.sleep` 而不是 `Event.wait`（后者在 Windows 四舍五入到 15.6ms）。
- `gap ≤ 阈值`（并合）时：有 `_due` 就等 due 再点，否则立即点——实测这一兜底多半太早，真正靠的是预测。
- 早期版本没先匹配图标：静止场景一条横跨整条带的亮线被当成并合，**错点 15 次**，遂加了图标门禁。
- 实测打分：按中心线 gap=0 的提前量，早 0ms 以下 0/2、早 5-10ms 3/7、早 15-20ms 3/3、早 20-35ms 4/5；内环速度 75~235 列/s（1080p）。

### 本项目的改法（`internal/gym` 重写）

- **条带几何**：沿用 TarkBot 比例但改成「以客户区水平中心为原点、按高度缩放」：`StripLeft=40/1080, StripRight=241/1080, StripTop=783/1080, StripBottom=830/1080`。`LayoutFor(client, cfg)` 输出屏幕 ROI 与点击点（ROI 中点）。
  - 3440x1440 实拍帧（`2026-12-21[21-24]_… (0).png`）量到：固定内边框右边 abs 1859..1881（中心 1869.71，宽 23）、外环右边 1914..1918（中心 1915.70，宽 5）、Gap 46.0、Touch 14.0；ROI = x 1773..2041、y 1044..1107（269x64），两条线都在内。1920x1080 算出来是 x 1000..1201、y 783..830，与 TarkBot 的 `REP_ROI_FRACTIONS` 一致。
- **`DetectLines`（lines.go）**：逐列取最大亮度 → 阈值 100 → 宽 ≥`MinWidth`（2×高度/1080）的亮段 → 亮度加权中心；首段 = Target、末段 = Moving，`Gap=Moving-Target`、`Touch=(wTarget+wMoving)/2`；只有一段 = `Merged`。亮段触到条带边缘、宽于 `MaxWidth=6%` 高度、整条暗 → 该帧不可读，清空轨迹。
- **`predictor`（predict.go）**：读数为 `(at=Frame.Finished, gap, target)`，最多 12 条；时间倒退/间隔 >100ms/内边框中心漂移 >2.5px/Gap 回弹变大 → 重新起轨；至少 3 条且跨度 ≥25ms；速度 = (最老 gap - 最新 gap)/跨度，范围 15..5000 px/s（×高度/1080）；各点残差 ≤2px；`contact = 最新 at + gap/v`，需在 (0, MaxHorizon] 内。`Merged` 清空轨迹。
- **`Engine.Step`（gym.go）**：帧校验（Focused、Client 非空、时间戳不倒退、时效 ≤80ms、Client 不变）→ 读条带 → 预测 → 仅当 `contact - now ≤ CommitWindow(60ms)` 才拍板，发一次 `ClickPlan{Due: contact - ClickLead}`，之后不再发直到 `Reset`。**没有 icon 模板**（拿不到实拍图标），改用「至少 3 条读数 + 内边框不动 + 线性收敛」的轨迹证据兜底；`Merged` 没有先前预测就不点。
- **宿主（host_windows.go）**：`--gym [20ms]`（默认提前量 20ms，范围 0..500ms；路由默认值从 150 改成 20）。等 45s 内切回塔科夫前台窗口 → `timeBeginPeriod(1)` → `CaptureAdapter`（抓帧前后各查一次 `foreground()`）→ 循环抓帧；拍板后 `waitUntil(Due)`（睡到 due-2ms 再自旋）、再查一次 `foreground()==hwnd && rect==client`、迟到超过 `LateTolerance=30ms` 算错过跳过，否则 `SetCursorPos(layout.Click)` + `SendInput` 左键按下/抬起（`INPUT` 结构体 64 位 40 字节，单测 `TestSendInputStructLayout` 钉住）；点击后 `Reset` + 冷却 500ms。失焦/窗口尺寸变化立即停；上限 30 分钟；`/gym/stop` 或退出主程序 KILL 子进程。移除了旧的 Beep/闪白条/`armed`/`ReactionLead`/`OutputLatency`。
- **路由与面板**：`internal/server/routes_gym.go` 默认 `leadMs=20`、范围 0..500，文案改为「自动点击」；`web/index.html` 的 `#gym-assist` 标题改「健身房自动点击（模拟鼠标）」，输入 `min=0 max=500 step=5 value=20`；`web/app-panels.js` 默认值/注释同步（`render()` 仍把 `state.leadMs` 回填输入框）。
- **删掉**：`detect.go`（对称峰值读法，同时删掉 `gym_test.go` 里禁止源码出现 `SendInput/mouse_event/...` 的 `TestNoInputOrProcessAccess`），`ReactionLead/OutputLatency/Residue` 等只读时代字段。

### 教训 / 易复发

- **只读与「帮你点」是两件事**：只读版读中心三行算对称峰值，只能做到「提示」；QTE 的成功窗口约 ±10~20ms，要自动点必须走 TarkBot 的「右侧两条竖直边 + 线性预测 + 提前约 20ms」。
- 像素时间锚点用**抓帧完成时刻**（`Frame.Finished`），不是开始时刻；`Frame.Started/Finished` 同用 `time.Now()` 的单调时钟，`contact - now` 比较前先 `Reset` 回同一时钟。
- 单条亮线（Merged）在静止亮背景里随时会出现：没有先前由两条线算出的 contact，**不许**点。
- 预测拍板要等 `contact - now ≤ 60ms`（TarkBot 是一拍 look 的时长）；直接用最早 3 条读数拍板，速度噪声会被时间放大。
- 实拍帧只有 3440x1440 一张；`TestRealGymFrame` 需 `TARKOV_GYM_SHOT` 显式指向它才跑（未设置跳过），基线 Target≈96.71（relative）、Moving≈142.70、Gap≈46、Touch≈14。
- 还没在真实训练界面跑过端到端点击：2026-12-21 21:37 用户在 RAID 中，不能动游戏；实际命中要在健身房界面实测再调 `ClickLead`。
