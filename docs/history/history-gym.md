# 健身房 QTE 自动点击历史（v1.3.19 起）

藏身处健身房同心六边形 QTE 的辅助功能：从「只读声画提示」改成 **像素读取 + 预测 + 模拟鼠标左键**（参照 TarkBot 的 `app/interact/gym.py` / `app/gym_bot.py`）。

---

## v1.3.27（2026-12-22 21:30）：末段加速时 predictor 自适应缩窗（丢最老样本重拟合）——最后两拍又是「没出手」

- 21:27:59–21:28:17 实机一轮（v1.3.26，lead=15，hold=43，dump=false）：**已点击 13 次，命中 12、落空 1（#11 late=+34.4ms、overshoot=49.4ms，单拍系统调度抖动）、未判读 0；窗口跳过 0**。v1.3.26 两项修复都生效了：overshoot 大部分 0.5~8.5ms（#11 例外），前 13 拍都有 PLAN 且出手。
- 但游戏这一轮还在继续出拍：**第 14、15 拍（最后两拍）引擎没出手**。日志：
  - 第 14 拍：`12.103 predict=no n=1` → `12.320 predict=yes v=318.9 remTouch=246.5ms n=12`（>60 不拍板）→ `12.537 merged=true`。中间没有任何 PLAN。
  - 第 15 拍：`13.603 predict=no n=1` → `13.820 predict=yes v=312.6 remTouch=265.5ms n=12` → `14.036 merged=true`。同样没有 PLAN。
  - 对比命中的第 12/13 拍：v≈260/287 时，在 remTouch≈94ms 处还能拿到一条有效 `predict=yes`，下一帧（30~150ms 后）就 remTouch≤60 触发 PLAN。第 14/15 拍速度冲到 313~319px/s、目标带窄到 wT=4~5px、外环宽 wM=3~5px，从 `remTouch≈246ms` 那条读数之后，再没有有效拟合，直接并合。
- 根因：`predictor.add` 用固定最多 12 个样本的窗口做线性检查；末段环在加速（速度逐拍 158→182→211→239→260→287→319），旧样本与最新样本连线的残差超过 `predictResidual=2px×scale(1.333)=2.67px`，整条轨迹判无效——不降级、不缩窗。加上 `predictStaleAge=120ms` 也救不了（从 12.320 到 remTouch 进场 ~12.50 已过 180ms，旧预测早过期）。
- 改动（`internal/gym/predict.go`）：把原来的「一次线性检查，不过就 return false」改成**循环自适应窗口**：残差超标或 target 漂移超标时，若样本数 > `predictMinSamples(3)` 就丢掉**最老**的一个样本继续用更短、更新的窗口重算；span<25ms、速度越界、只剩 3 个样本仍不直、ttc 越界才真返回 false。这样加速时窗口会自动从 12 缩到 3~4 个样本，速度估的是瞬时值而不是 200ms 平均值。
- 新增测试 `TestPredictorAdaptsToAcceleratingRing`（`gym_test.go`）：gap(t)=80−100t−3000t²（t=0..100ms 每 20ms 一帧），旧代码在末段残差 3.6px/2.4px 直接判无效；新代码缩到 3 样本窗口 `[63.2,52.8,40]` → v≈580px/s、contact≈t0+169ms。原 `TestPredictorRejectsBadMotion` 仍通过（只剩 3 样本仍不直 → 不出预测）。
- **收口（2026-12-22 21:35 用户反馈）**：v1.3.27 实机再测「还不行」；用户决定到此为止（「也可以了，后面再说能不能更细的问题」），末段两拍不再继续修，后续需要更细再说。
- 验证：`gofmt -w`；`go test -count=1 ./internal/gym ./internal/server` 全 ok；`build.ps1 -Bump patch` → **v1.3.27 (2026-12-22T21:30)**，全包 go test ok、全部 contract_check PASS；新的「原生窗口就绪门禁」生效（输出 `原生窗口就绪（app.log 已写 native window hwnd）`、`已启动 pid 251044 窗口 [塔科夫本地地图 v1.3.27]`、`/app-version` 回 v1.3.27）。**v1.3.27 待实机再跑一轮：看第 14/15 拍是否在 v≈313~319 时能拿到缩窗后的新拟合并在并合前触发 PLAN。**

## v1.3.26（2026-12-22 21:22）：后两拍不是没点中——是根本没出手；落键收尾改纯忙等 + 高速末拍沿用旧预测

- 21:17:33–21:18:01 实机一轮（v1.3.25，lead=15ms，hold=43ms，dump=false，3440x1440）：**已点击 11 次，命中 11、落空 0、未判读 0**；末段画面全黑后收尾（用户切走窗口）。overshoot（按下 − Due）逐拍 ms：`[3.6, 0.1, 8.1, 10.3, 0.3, 10.0, 0.3, 17.4, 12.9, 12.3, 14.1]`，late（按下 − Contact）从 −14.9 到 +2.4ms —— **关掉 dump 后抖动从 2~26ms 缩到 0.1~17.4ms，但没消失**。11 拍目标带都够宽所以全绿。
- **第 12、13 拍没中不是 timing 差，是引擎没发 PLAN、根本没点**：日志在 #11 之后只有「predict=yes n=12 remTouch=92.1ms（> CommitWindow 60ms）」→ 下一行就是「read: 条带内没有亮线」；第 13 拍同样是 remTouch=296ms → predict=no n=2 → 没有亮线。`/gym/status` 的命中/落空只统计已点击的拍，没 PLAN 的拍不计入任何一类（摘要里 11 次点击 = 11 拍）。
- 根因一（**落键仍晚 0.1~17.4ms**）：`host_windows.go` 的 `waitUntil` 最后 3ms 用 `runtime.Gosched()` 自旋——把 CPU 让给游戏/抓帧线程，调度回来时已经晚了；游戏还可能在抢核。改为：**最后 3ms 纯忙等**（`for time.Until(due) > 0 {}`），并在忙等期间把 Go 线程临时提到 `THREAD_PRIORITY_HIGHEST`（`GetCurrentThread/GetThreadPriority/SetThreadPriority`，结束后恢复原优先级；`runtime.LockOSThread` 已在 RunRound 开头）。`timeBeginPeriod(1)` 保留。后续实机看 `overshoot` 应降到 1ms 内。
- 根因二（**高速末拍丢拍**）：`predictor.add` 在 `r.Gap > last.gap + 2px×scale`（回弹/抖动）或 `|Target − last.target| > 2.5px×scale` 时整条轨迹清零；高速末拍剩余时间只够 1~2 帧，等凑够 3 个样本、跨度 ≥25ms 时两条线已经并合（Merged）。`Engine` 新增 `lastFC forecast / hasFC / fcAt`：**沿用最近一次有效拟合**，条件 `!r.Merged`、距拟合 ≤ `predictStaleAge(120ms)`、仍在碰线前、旧预测的 `remTouch ≤ CommitWindow`、且 `Due` 还没迟到超 `LateTolerance`；命中即 `fired` 并回 `ClickPlan`（日志 `predict=stale age=..ms remTouch=..ms n=.. PLAN`）。清空时机：`Reset()`、陈旧帧、DetectLines 读不出线、`r.Merged`。对 21:17 轮的 #12 回放：54.474s 有效拟合（remTouch 92.1ms 不拍板）→ 54.506s 若无有效预测，旧预测 remTouch≈60ms 即拍板、Due = Contact−15ms≈54.572s，正好落在碰线前。
- 新增测试（`internal/gym/gym_test.go`）：`TestEngineFallsBackToLastForecastNearTouch`（0..200ms 线性不拍板；220ms 喂一帧 gap 从 30 回弹到 34 让 predictor 清零 → 旧预测必须出手、Contact=320ms、Due=Contact−ClickLead）；`TestEngineStaleForecastNotUsedAfterMerge`（单条亮线并合后即使旧预测仍新鲜也不出手）。
- 验证：`gofmt -w`；`go vet ./internal/gym ./internal/server` 无输出；`go test -count=1 ./internal/gym ./internal/server` 全 ok（gym 0.86s、server 3.09s）；`build.ps1 -Bump patch` → **v1.3.26 (2026-12-22T21:22)**，全部 `contract_check` PASS、全包 go test ok，部署 pid 248076，`GET /app-version` 回 `v1.3.26 (2026-12-22T21:22)`。**v1.3.26 还未实机跑：等下一轮健身房「开始自动点击」验证末两拍是否出手、以及 overshoot 是否 <1ms。**

## v1.3.25（2026-12-22 21:15）：真凶是落键时刻抖动（dump 的 PNG 写盘压在等待路径上）——正常跑关 dump，排障也提前收手，并自带颜色回读

- 21:10:58–21:11:20 实机一轮（v1.3.24，lead=18ms，hold=43ms，dump=true，3440x1440，1541 帧 / 13 拍）：**#1–#11 绿，#12、#13 红**。#12（v=262px/s）半带宽约 2.5px（容错 ±9.7ms）、#13（v=313px/s）半带宽仅 1.0px（容错 ±3.2ms）。
- 把日志 `late`（相对预测 contact，负=按下早于 contact）换成 `early = −late`（= contact − 按下时刻）以及按下相对 `plan.Due` 的 `overshoot = 18 − early`：

  | 拍 | 1 | 2 | 3 | 4 | 5 | 6 | 7 | 8 | 9 | 10 | 11 | 12 | 13 |
  |---|---|---|---|---|---|---|---|---|---|---|---|---|---|
  | early ms | −1.9 | 13.4 | −7.8 | 16.0 | 15.0 | 7.3 | 6.3 | −2.3 | 3.3 | 0.5 | 1.5 | −5.1 | −5.7 |
  | overshoot ms | 19.9 | 4.6 | 25.8 | 2.0 | 3.0 | 10.7 | 11.7 | 20.3 | 14.7 | 17.5 | 16.5 | 23.1 | 23.7 |

  按下时刻相对计划晚了 **2~26ms**，最后两拍已经越过预测碰线 5ms 左右才按下，末拍 1px 的半带宽直接被打穿。**问题不是 lead 选错，而是落键时刻本身在抖。**
- 根因在 `internal/gym/host_windows.go`：dump 模式下 plan 之后用 `grab + dump.Add` 逐帧循环到 `Due−4ms`，而 `dump.Add` 同步编码写 PNG（5~20ms）；最后一帧跨过 Due，循环退出后才 `waitUntil` → 按下被推迟十几到二十几毫秒。之前两轮实机都开着 `dump:true`，所以这个抖动一直混在每一轮数据里。
- 改动：
  1. `web/app-panels.js`：`dump:true` → **`dump:false`**，正式运行走无磁盘 IO 的路径（plan 后直接 `waitUntil(Due)`：睡眠 + 最后 2ms 自旋，`timeBeginPeriod(1)` 已在 RunRound 开头调用）。
  2. `host_windows.go`：dump 路径 `stopAt := plan.Due.Add(-35 * time.Millisecond)`——排障落盘也得在 Due 前 35ms 收手，不再把编码压在 Due 之前。
  3. 正式路径点完 70ms 回读条带颜色（新增 `internal/gym/tone.go` 的 `StripTone`：G>R+10 且 G>55 算绿，R>G+10 且 R>55 算红，与探针判据一致），每拍在 CLICK 日志里写 `结果=命中/落空/未判读` 和 `overshoot=xx ms`（按下 − plan.Due），结束摘要改成「已点击 N 次；命中 H、落空 M、未判读 K；窗口跳过 S」——不再把「迟到跳过」说成「错过/落空」。
  4. 默认 lead **18 → 15ms**：无 dump 抖动后按下时刻 ≈ Due、early ≈ lead；两轮反推的游戏判定点在按下后约 15ms（重叠区 14.5~15.4ms），而末拍半带宽只有 1.0px = ±3.2ms——lead=18 时 3ms × 313px/s ≈ 0.94px 已贴边，15ms 才落在中心。
- 验证：`gofmt -l internal/gym` 无输出；`go vet`、`go test -count=1 ./internal/gym ./internal/server` 通过（新增 `tone_test.go` 正控）；`tools/contract_check.py` 全部 PASS；`build.ps1` 定稿重建 v1.3.25（2026-12-22T21:16，覆盖 21:15 的 lead=18 预版），部署 pid 244960；`GET /app-version` 回 `v1.3.25 (2026-12-22T21:16)`；页面实际下发 `JSON.stringify({leadMs, dump: false})`、`#gymLead value="15"`、JS 兜底 15；`/gym/status` 回 `leadMs=15, running=false`。**v1.3.25 还未实机跑过，等下一轮「开始自动点击」验证。**

## v1.3.24（2026-12-22 21:08）：按住 43ms 后判定延迟缩到 15~21ms，默认提前量 45 → 18ms

- 20:57:57 真机一轮（v1.3.23，lead=45ms，hold=43ms，3440x1440，dump 1531 帧）：12 次点击，按点击后帧的红/绿像素判读 **10 中 2 败**——#9（wT=10 / wM=3 / v=208px/s）与 #11（wT=8 / wM=3 / v=265px/s）红，其余 10 拍绿。`/gym/status` 的「错过 0 次」只数**迟到被跳过**的拍，不代表游戏全中。
- 用按下前最近两线帧做局部线性拟合（`_probe/gym_fit_last.py`），early = 预测碰线时刻 − 按下时刻：

  | # | v px/s | early ms | allowTime ms | 结果 | 对判定延迟 L 的约束 |
  |---|---|---|---|---|---|
  | 1–7 | 99–163 | 23.2–47.3 | 36.8–91.1 | 中 | 宽窗，不收紧下界 |
  | 8 | 188 | 31.0 | 18.6 | 中 | L ∈ (12.4, 49.6) |
  | 9 | 209 | 44.1 | 16.7 | **败** | L ∉ (27.3, 60.8) |
  | 10 | 229 | 24.2 | 13.1 | 中 | L ∈ (11.1, 37.4) |
  | 11 | 265 | 30.2 | 9.4 | **败** | L ∉ (20.8, 39.6) |
  | 12 | 293 | 23.1 | 8.5 | 中 | L ∈ (14.5, 31.6) |

- 模型「游戏在按下后 L ms 单帧判定」：命中 ⇔ |early − L| × v ≤ (wT − wM)/2，即 |early − L| ≤ allowTime。三拍命中要求 L ∈ (11.1, 37.4) ∩ (12.4, 49.6) ∩ (14.5, 31.6) = (14.5, 31.6)；失败拍 #9 排除 (27.3, 60.8)、#11 排除 (20.8, 39.6) → **L ∈ (14.5, 20.8] ms**，约一个 60Hz 帧。
- 解释：v1.3.20 的 45ms 是「按下立刻松开」下标定的（当时游戏约 40~48ms 后才认这次按下）；v1.3.21 改成按住 43ms 后，游戏下一帧就读到了按下状态，判定提前，45ms 变成**早到**——宽目标带仍容错，薄带 #9/#11 在判定时已越过目标中心约 5.4px / 3.2px 而出界。
- 改动：`DefaultClickLead` 45 → **18ms**（`internal/gym/config.go`，取 L 区间中点 17.65）；`internal/server/routes_gym.go` 新增 `defaultGymLeadMs = 18`，`gymCtl.leadMs` 与 `/gym/start` 缺省都改用它；`web/index.html` 的 `#gymLead` `value="18"`、`step="1"`；`web/app-panels.js` 两处兜底 45 → 18。`dump:true` 暂留，下一轮实机确认后再撤。
- 边界：L 区间由 12 拍实测反推，预测自身有 ±1~3ms 误差、60Hz 相位未定；若下一轮薄带仍有失败，看失败拍判定时 gap 偏的方向来回调 lead（早到→加大，晚到→减小）。若把 hold 改回「立刻松开」，默认值要重新标定。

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
