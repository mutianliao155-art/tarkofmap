# internal/gym · 健身房 QTE 自动点击（模拟鼠标）

藏身处健身房训练会弹出同心六边形 QTE：外环向内收拢，在它碰到内边框的一瞬间按左键，边框变绿算一次。
本包在塔科夫窗口位于前台时读取屏幕像素、预测碰线时刻，并用系统鼠标输入（`SetCursorPos` + `SendInput`）按下左键、保持 43ms 再松开。

做法参照 **TarkBot**（`app/interact/gym.py` 的 `read_lines`、`app/gym_bot.py` 的滑窗预测与 `CLICK_LEAD`）。
旧的「只读声画提示」（v1.3.18，读六边形中心三行发 Beep；反重力在其上改的右上角峰值扫描仍保持只读）已整体替换。

## 一、流程

```
TarkovLocalMap.exe --gym [15ms]          （由 POST /gym/start 以子进程拉起）
  │
  ├─ 等 45s：GetForegroundWindow 标题是塔科夫、客户区 ≥300x300
  ├─ CaptureAdapter：抓条带像素（peek.CaptureRect + peek.GrabRegion）+ 前后各查一次前台窗口/客户区
  ├─ DetectLines   ：每列最亮值 → >100 的连续亮段 → 亮度加权中心
  │                   最左段 = 固定内边框右边(target)，最右段 = 收拢外环右边(moving)
  │                   Gap = moving - target；Touch = (两段宽度之和)/2
  │                   只有一段 = Merged（并合/单边）→ 不点
  ├─ predictor.add ：滑窗（最多 12 条）线性回归外环速度 v；残差/target 漂移超标时自动丢最老样本缩窗重算（最少 3 条），碰线时刻 contact = 最新读数时刻 + Gap/v
  ├─ Engine.Step   ：remTouch ≤ CommitWindow(60ms) 才拍板，发一次 ClickPlan{Due: contact - ClickLead}
  │                   高速末拍 predictor 被回弹/漂移清零时，若旧预测仍新鲜（≤ predictStaleAge 120ms）
  │                   且当前帧未 Merged，沿用旧预测拍板（日志 predict=stale ... PLAN）
  └─ host          ：等到 Due（最后 3ms 纯忙等 + 临时 THREAD_PRIORITY_HIGHEST）→ 再查前台窗口没变 → SendInput 左键按下 → 保持 43ms → 抬起
                     → Reset → 冷却 500ms
```

## 二、参数（`DefaultConfig`，`config.go`）

| 字段 | 默认 | 含义 |
| --- | --- | --- |
| `StripLeft/StripRight` | 40/1080 .. 241/1080 | 条带 x 相对客户区**水平中心**、按高度计的比例 |
| `StripTop/StripBottom` | 783/1080 .. 830/1080 | 条带 y 从客户区顶部起算、占高度比例 |
| `Threshold` | 100 | 每列最亮亮度 > 它才算亮线（0..255） |
| `MinWidth` | 2 | 亮线最少列数（1080p 基准，随高度缩放） |
| `MaxWidth` | 0.06 | 亮线最大宽度（占高度比例），大片亮背景视为干扰 |
| `ClickLead` | 15ms（`--gym` 参数可改，0..500ms） | 比预测碰线早多久按左键。2026-12-21「立刻松开」时标定为 45ms；2026-12-22 hold 43ms 后判定点缩到约 15ms（两轮反推重叠区 14.5~15.4ms）；v1.3.25 去掉 dump 写盘抖动后按下 ≈ Due，默认取 15ms 对准判定点，详见 `docs/history/history-gym.md` |
| `gymClickHold`（常量） | 43ms | 按下后保持多久再松开（对齐 Tarkov-Gym-AHK 的 `Sleep 43.2ms`），按下状态跨过约 6 帧，薄目标带也有帧落进判定窗口 |
| `Cooldown` | 500ms | 一次点击后忽略多久（一次重叠只点一下） |
| `CommitWindow` | 60ms | 距预测碰线还剩 ≤ 它才拍板，等滑窗把速度估准 |
| `MaxFrameAge` | 80ms | 抓帧完成到送入引擎的最大延迟 |
| `MaxGap` | 100ms | 相邻两次读数最大间隔，超过清空轨迹 |
| `MaxHorizon` | 1500ms | 最远允许预测多久后碰线 |
| `LateTolerance` | 30ms | 到达应点时刻后仍允许按下的迟到容差（超过算错过，跳过） |
| `Samples` | 12 | 轨迹窗口长度 |

预测判据（`predict.go`，容差按 `客户区高度/1080` 缩放）：
至少 3 条读数、跨度 ≥25ms；固定内边框中心漂移 ≤2.5px；Gap 不能回弹变大；外环速度 15..5000 px/s；
各读数相对拟合直线的残差 ≤2px；碰线时刻必须落在 (0, MaxHorizon]。
任何一条不满足 → 不出手。

## 三、几何标定（真机实测）

实拍帧：`2026-12-21[21-24]_… (0).png`（3440x1440 全屏，外环已收拢但未碰线）：
- 固定内边框右边 abs x **1859..1881**（峰值亮度 ~199，加权中心 1869.71，宽 23）
- 外环右边 abs x **1914..1918**（峰值 ~189，加权中心 1915.70，宽 5）
- Gap = 46.0，Touch = (23+5)/2 = 14.0
- 六边形中心 ≈ (1719.5, 1079.5) = (0.5W, 0.750H) → UI 按**高度**缩放、以窗口水平中心为轴

`LayoutFor` 用默认 Config 在 3440x1440 上算出的条带是 **x 1773..2041、y 1044..1107**（269x64），两条线都在里面；
1920x1080 上是 x 1000..1201、y 783..830。`TestLayoutMatchesCalibratedFrames` 与 `TestRealGymFrame` 钉住这组数。

## 四、防误触（没有图标模板时的替代）

TarkBot 在 `read_lines` 之前先模板匹配「六边形+鼠标」图标（`gym_rep_hexagon`），因为早期版本在静止高亮场景把
一条横跨整条带的亮线当成并合，空点十几次。本包没有拿到实拍图标模板，改用轨迹证据兜底：
- 单条亮线（Merged）**没有预测就不点**；只有「之前由两条收敛的线算出了 contact」才允许点。
- 至少 3 条读数、固定内边框中心稳定、Gap 单调收敛、线性残差 ≤2px、速度在合理范围。
- 亮线触到条带边缘、宽于 6% 高度、整条带都暗 → 读不出线，清空轨迹。
- 只在前台是塔科夫窗口（标题 `EscapeFromTarkov` / `Escape from Tarkov`）且客户区不变时才点；
  按下去前再查一次前台窗口。
- 点击后冷却 500ms，一次收拢只可能点一下。

## 五、文件

| 文件 | 内容 |
| --- | --- |
| `config.go` | `Config`、`DefaultConfig()`（1080p 标定默认值）、`Validate`、`ParseArgs`（`--gym [15ms]`） |
| `lines.go` | `LayoutFor`（条带/点击点几何）、`Reading`、`DetectLines`（亮段 → 中心 → Gap/Touch） |
| `predict.go` | 滑窗 `predictor`（`add` → contact 时刻） |
| `gym.go` | `Engine.Step`：帧校验、条带读取、预测、只在 `CommitWindow` 内发一次 `ClickPlan` |
| `capture.go` | `Frame`、`CaptureAdapter`（抓帧前后各查一次前台/几何） |
| `host_windows.go` | `RunRound`：等前台窗口 → 抓帧循环 → 高精度等待 → 校验 → `SetCursorPos`+`SendInput` 按下左键 → 保持 43ms → 松开；`late` 以按下时刻计 |
| `dump.go`、`debuglog.go` | 仅排障用：环境变量 `TARKOV_GYM_DUMP=1` 时逐帧落盘到 `gym-frames/`（上限 4000 帧），`TARKOV_GYM_DEBUG=1` 时写 `gym-debug.log` |
| `host_other.go` | 非 Windows 桩（`RunRound` 报不支持） |
| `gym_test.go`、`real_frame_test.go`、`host_windows_test.go` | 单测与实拍帧复核 |

## 六、验证

```powershell
$env:GOPROXY="off"
$go = 'D:\AI\04-开发环境\Go\bin\go.exe'
& $go test -count=1 -v ./internal/gym/
# 实拍帧复核（全屏 3440x1440 PNG，需显式设置）：
$env:TARKOV_GYM_SHOT = '<3440x1440 健身房 QTE 截图绝对路径>'
& $go test -count=1 -run TestRealGymFrame -v ./internal/gym/
& $go test -count=1 -run TestArchImport .        # internal/gym 只 import 标准库
```

## 七、已知边界 / 待真机验证

- 真机已跑七轮：2026-12-21 22:12 / 22:19 / 22:24（立刻松开；20ms 时后段薄带失败，45ms 下前 10 拍命中、仅最后一拍失败）；2026-12-22 20:58（v1.3.23，hold 43ms，lead=45ms）12 拍 10 中 2 败（#9、#11）→ 默认 lead 改 18ms；2026-12-22 21:11（v1.3.24，lead=18ms，dump=true）13 拍前 11 中、末两拍红 → 定位到 dump 的 PNG 编码把按压推迟 2~26ms；2026-12-22 21:17（v1.3.25，lead=15ms，dump=false）11 拍点击全中（`overshoot` 0.1~17.4ms），但第 12/13 拍引擎没发 PLAN → v1.3.26 纯忙等 + 沿用旧预测；2026-12-22 21:28（v1.3.26，lead=15）**已点击 13 次命中 12、落空 1（#11 偶发迟到 +34.4ms）**、overshoot 多数 0.5~8.5ms，但游戏出到第 14/15 拍（v≈313~319、wT=4~5px）时固定 12 样本窗口残差超标判整条轨迹无效、又没出手 → v1.3.27：`predictor.add` 自适应缩窗（残差/漂移超标丢最老样本重算，最少 3 条），新增 `TestPredictorAdaptsToAcceleratingRing`，待下一轮验证。
- 命中判定可看点击后条带亮像素的平均色：成功约 20ms 内变绿（约 60/99/53），失败变红（约 140/54/54）。
- `web/app-panels.js` 正式启动请求已改 `dump:false`（v1.3.25 起）；排障要逐帧落盘时单独用 `TARKOV_GYM_DUMP=1` 跑，不要在日常使用里开。
- 没有图标模板门禁；若以后实拍 1920x1080 / 2560x1440 的 `gym_rep_hexagon` 图标，可把 TarkBot 的
  `ICON_ROI_FRACTIONS = (890/1920, 735/1080, 1035/1920, 890/1080)` 模板匹配加回 `Engine.Step` 之前。
- 客户端必须是无边框全屏/窗口化（UI 按客户区高度缩放）；独占全屏 BitBlt 抓不到，会报「抓屏中断」。
- 窗口失焦、尺寸/位置变化会立即停止；30 分钟上限自动结束；`/gym/stop` 或退出主程序会 KILL 子进程。
