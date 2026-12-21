# 语音导航与语音包（v1.1.0 → v1.1.52）

从 AGENTS.md 搬出来的一节：路线语音播报怎么接的、语音包怎么生成、三轮去噪怎么做的。
改语音相关代码之前读这份。AGENTS.md 里只留速查。

## v1.1.0（2026-12-01）：路线语音导航（大肥鱼音色，离线语音包）

**做了什么**：路线面板多一个「语音」开关，开启后边走边播「左前方 35 米」「25 米后右转」「目标在身后，掉头」「到了」「目标在二层，先找楼梯」。
声音是 **大肥鱼（dafeiyu 的 IndexTTS2）离线预合成**的片段，运行时不联网、不调 TTS。

**为什么预合成而不是实时 TTS**：`D:\dafeiyu\indextts-voice\voice_service.py` 的 `ensure()` 在
`game_mode_on()`（标记 `D:\dafeiyu\logs\game-mode.json` 的 `on:true`）、采集人声、或 `voice_paused.flag` 存在时
**会主动停掉服务让显存**；而且一次合成 2~6 秒，播报等不起。所以进游戏前先把整包生成好。

**生成**（改了台词或换音色都要重来）：
```powershell
D:\Python\Python314\python.exe tools\gen_voice_pack.py            # 全量 143 段，约 5~6 分钟
D:\Python\Python314\python.exe tools\gen_voice_pack.py --only a-on,n35   # 只补几段
```
- 音色取 `D:\dafeiyu\indextts-voice\active_voice.txt` 指向的 wav（当前 auto_live_20261123.wav），端口 8138。
- 产物 `voice/<id>.wav`（1 声道 22050Hz 16bit）+ `voice/pack.json`（id/text/dur/bytes）。
- 片段表 = 8 个方向 + n1..n99 + 整百档（n100/120/…/900）+ 「米/米后/左转/右转/掉头/到了/目标不在这层，先找楼梯/…」，见脚本 `build_clips()`。
- **v1.1.28 起整句包**：采用「方向×距离」组合播报句式，`build_clips()` 末尾追加
  `p-<dir>-<m>`（`d_txt + "，还有" + meter_cn(m) + "米。"`），`DIRS` 8 个方向 × `SEG_METERS`
  `[1,5,10,15,20,25,30,35,40,45,50,60,70,80,90,100,150,200,300]` = **152 句**，整包 143 → **295 段 / 23.9 MB**。
  `app.js` 里 `VOICE_PHRASE_M` **必须与 `SEG_METERS` 逐字一致**，`voicePhrase()` 按最近档取（容差 `max(3, m*0.12)`），
  未命中才退回旧的三段拼（方向 + 米数 + 后缀）。同一句旧版 5.01s / 3 处断口 → 整句 3.09s。
- **坑**：并发 3 路时不要用磁盘临时文件装 wav，线程会互相覆盖；`trim_wav()` 走 `io.BytesIO` + `wave.open`。

**服务端**（`main.go`）：`//go:embed voice/*.wav voice/pack.json` + `mux.Handle("/voice/", noCache(...))`。
`voiceFSFolder()` 是**磁盘优先**：程序目录下有 `voice/pack.json` 就用 `os.DirFS`（改完重生成不用重编译），
否则用 embed 兜底。`go build` 时 `voice/pack.json` 必须存在，否则 embed 直接报
`pattern voice/pack.json: no matching files found`。

**前端**（`app.js`「导航语音播报」块）：
- 用 **WebAudio**（`AudioContext` + `decodeAudioData` + `BufferSource`）而不是 `<audio>`：解码后按
  `ctx.currentTime` 把片段排开（间隙 `VOICE_GAP_MS = 55`），比逐个等 `onended` 连贯，也能中途打断换新句。
- **自动播放的坑**：`AudioContext.resume()` 只认真实用户手势。用 `bcdp_js` 里的 `element.click()`
  不算手势（它走 `Runtime.evaluate`，`userGesture=false`），`ctx.state` 会一直 `suspended`；
  验证必须用 `bcdp_click`（真发 CDP 鼠标事件）。页面上另挂了 `pointerdown`/`keydown` 捕获监听顺手 `resume()`。
- 播报规则：`VOICE_REPEAT_MS = 3500`（同一句至少隔这么久）、`VOICE_MIN_GAP_MS = 2200`（任意两句之间）、
  `VOICE_ARRIVE_M = 10`（10 米内播「到了」）、`VOICE_TURN_M = 35`（35 米内报拐弯）、
  `VOICE_WAYPOINT_M = 7`（沿折线前进 7 米后的那个顶点当「下一个拐点」）、`VOICE_NUM_BUCKETS` 把米数落到已有片段。
- 朝向：优先用 `track` 里最近一次同楼层的真实位移方向，没有再退回截图的 `Angle`
  （`{du: sin(Angle), dv: -cos(Angle)}`，因为地图上箭头原指向上、页面用 `rotate(Angle deg)`）。
- 相对方向 `rel = atan2(cross, dot)`，屏幕坐标 y 向下 → 顺时针为正 → `cross > 0` 是右手边。
  `|rel| > 140` 直接判「目标在身后，掉头」；进入/离开方向夹角 ≥35° 且 35 米内才报左转/右转。
- 片段缺失或 `AudioContext` 还没放行时退到系统 `speechSynthesis`（`lang='zh-CN'`、`rate=1.12`）。
- 调试入口：`window.__voice`（`.on/.ready/.ctx.state/.playing/.sources.length/.text`）。

**开关联动**：开语音会自动 `setRoute(true)`；`localStorage['voice-nav-on']` 记住上次状态。
UI 是 `#routeacts` 里的 `#routevoice`（`index.html`），`.on` 样式在 `app.css` 的 `#routeacts button.on`。
**浏览器验证注意**：`#routepanel` 在路线关着时是 `hidden`，按钮 `getBoundingClientRect()` 全 0，
`bcdp_click` 会点到 body 上（返回 ok 但其实没点到）。先点工具栏的 `#routebtn` 把路线打开，等 1.5 秒再点语音。

## v1.1.52（2026-12-02）：语音包去噪第二轮（数字段整句化 + 掉头随机两版）

**症状**：v1.1.29 之后用户仍说「实际使用语音很怪」，逐句听出「掉头的头后面」「二十六的一开始」
有沙沙的嗡嗡声。审计全包发现不是个别句，是 **84/295 段**都有尾部拖尾。

**根因（逐帧实测，20ms 窗 / 自相关 ac）**：IndexTTS 每说完一个字就吐一小截 **70~160Hz 的低频残余**，
既不是气声也不是静音，是**基频的一半**（正文 240~310Hz → 残余 110~125Hz）—— 典型的 octave-down artifact。
- `a-uturn` 1.24–1.64s：峰值 16~30%、ac 0.39~0.54、f0 110~125Hz
- `n26` 0.00–0.30s：峰值 7~16%、ac 0.10~0.53、f0 60~151Hz 乱飘
- `n350` 0.03–0.20s：ac **0.84~0.86**、f0 276Hz 稳 = 「三」的 u 元音本身，**不能切**（切了变「百五十」），
  它只是低频能量过重（low/hi 92~4051，后面「百」只有 17~39）

**试错记录（都失败，别再走）**：
- 「按低 ac 切段」：把「掉」和「头」之间的 16ms 韵母过渡一起切了 → 话被掐断，不自然。
- 「只留浊音（ac≥0.62）重建」：掉头 1.64→0.72s、十二 1.69→0.48s，句子被压紧。
- 「相对峰值 ≥90% 找起音」/「最长浊音段」/「非零帧占比 ≥85%」：分别吃掉句首 d、只剩 0.30s、起点推到 0.55s。
- 「emo 参数」：`emo="温柔的轻笑", emo_alpha=0.3` 反而在句首又加一片 20~38% 低频；`emo_ref` 同理。
- 「换文本重生成『掉头』」：杂音换位置但仍在（1.74–2.16s，130–160Hz）。

**最终做法（两条，都不切句中）**：
1. **数字段整句化**（`tools/gen_voice_pack.py` `build_clips()`）：
   ```python
   c["n%d" % n] = num_cn(n) + "米。"      # 原来是 num_cn(n)
   ```
   纯数字单独合成时前导/字间会吐 100~250ms 残余（「十二。」前导 260ms）；加「米」变整句后
   「十二米。」1.51s 全干净、「二十六米。」只在开头留 120ms 静音。114 段全部重合成，
   整包 295 → 296 段（多一个掉头变体）。
2. **掉头两种说法随机触发**：
   ```
   a-uturn  = "掉头，往回走。"   （含噪窗 24%）
   a-uturn2 = "转身，往回走。"   （含噪窗 22%）
   ```
   `app.js` 的 `VOICE_UTURN` + `pickUturnClip()` 每次随机挑一个，`say` 文案不变。
   用户否掉了「请掉头。」（虽然含噪 16%，但「请」字改变了作战口令的口气）。

**配套改动**：`app.js` 三处 `clips` 去掉 `a-meter` / `a-meter-after` 后缀——
```js
clips: [voiceNumId(turnDist), side]     // 原 [voiceNumId(turnDist), 'a-meter-after', side]
clips: [dclip, voiceNumId(rest)]        // 原 [dclip, voiceNumId(rest), 'a-meter']
clips: [voiceNumId(rest)]               // 原 [voiceNumId(rest), 'a-meter']
```
因为数字段自带「米。」，再拼 `a-meter` 会念成「十二米米」。

**只切尾部的判据（留给以后单独用）**：20ms 窗扫全段，找**最后一个** ac≥0.62 且峰值≥4% 的窗，
切掉它之后的一切 + 留 60ms + 8ms 淡出。对「掉头」有效（1.64→1.43s），但碰到 `n350`/`a-left`/`d-right`
这类尾部残余与末字相连的句子无效（切出来是 0）。

**验证**：`/app-version` → `{"version":"1.1.52"}`；浏览器实听 8 段
（n12 0.95s / n10 1.06 / n25 1.17 / n150 1.19 / n350 1.01 / a-uturn 1.96 / a-uturn2 2.19 / p-front-50 2.65），
`pickUturnClip()` 20 次抽样 11:9 分布正常；ASR 复核「十二米 / 二十六米 / 三百五米 / 掉头往回走 / 转身往回走」全部正确。

**合并注意**：改 wav 就要重算 `voice/pack.json` 的 `dur`、`bytes`（`gen_voice_pack.py` 会自动写，
`pack.json` 是 **list** 不是 dict）；`go build` 时 `voice/pack.json` 必须存在否则 embed 直接报错。

## v1.1.29（2026-12-01）：语音包去句首气声（trim_wav 最终版）

**症状**：`p-front-50`（「正前方，还有50米。」）开头一声沙沙的底噪；后来 `n350`（「三百五十」）
更是拖着一秒多的「嘶——」。用户两次否掉了中途的方案（「嘶的更严重了」）。

**结论：句首判据只看周期性（自相关），完全不看音量。** 四类信号的 ac 分得很开：

| 类型 | 30ms 窗归一化自相关 |
|---|---|
| 元音 / 浊辅音（m/n/l/r/v/z） | 0.78~0.95 |
| 气声（IndexTTS 句首那口气） | 0.10~0.24 |
| s / sh / x 擦音 | 0.10~0.30 |
| 静音 | ≈0 |

**为什么音量彻底不能用**：`n56`（「五十六」）的「五」是 u 元音，从静音渐强到 60% 峰值要 0.3 秒，
中间 0.1 秒只有 **27~30%**；只要加一条「峰值 ≥45% 才算说话」，整个「五」就被切掉，
ASR 把「五十六」听成「**16**」，整句变成「十六十六十四」。音量只能用来排除静音（≥6%）。

**现在的 `trim_wav`**（`tools/gen_voice_pack.py`）：
1. 起点 = 前 1.5 秒内**连续两个** 30ms 窗「峰值 ≥6% 且 ac ≥0.45」的位置，再给 **8ms** 余量。
   连续两个是为了跳过元音与辅音交界那一两帧过零抖动（`n56` 的 0.18s 处 zcr 0.27、ac 0.39 就是这种）。
2. 尾巴 = 从尾往前找最后一个「峰值 ≥15% 且 zcr <0.25」的 5ms 窗（句尾补的矮气声峰值 4~10%、zcr 0.22~0.5）。
3. 只剩 `FADE_MS = 8` 淡入淡出，**句中一律不动**（句中气口是呼吸，切了会断句）。

**结果**：全量 295 段 / **23.2 MB** / 813 秒；关键 10 段离线 ASR 复核全部正确
（「正前方还有50米」「右后方还有35米」「三百五十」「五十六」「十六」「左后方还有150米」「正前方」…）。

**试错记录（别再走，全包 295 段实测）**：
- 绝对门限 `TRIM_DB=0.012` / 两级门限 `0.12/0.04`：气声峰值 43%，一越门限就留。
- 「找连续 ≥14ms 静音后重起」：把整句切成 0.12 秒 —— 句中气口同样满足。
- 「取全句最长浊音段」：只剩 0.30 秒；「第一个噪声之后的最长浊音段」：只剩 0.10 秒。
- 「5ms 非零帧占比 ≥85% 判浊音」：`d-front` 起点推到 0.55s。
- 「相对峰值 ≥90% 找起音」：`d-front` 把句首的 d 吃掉。
- 「开头最长连续噪声段结束点」+ lookahead：`n350` 被毛刺窗打断，1 秒擦音全留（用户：嘶的更严重了）。
- 「anchor（≥90% 峰值）+ 往回退到够响且浊的窗」：51~176 段残留。
- 「最近安静窗往前找噪声起点」：`p-right-1` / `p-front-20` / `n180` 这类句中有长停顿的整句被腰斩（3.00→1.16s）。
- 「30ms 窗连续两个 + 峰值 ≥45%」：气声切干净了，但把「五」也切了（见上）。
- 「起点再往内对齐到第一个 40ms 浊音窗」：一样会跳掉「五」的开头。

**踩坑**：
- 30ms 自相关窗有 **10ms 滞后**（窗必须整段落进元音才成立），所以起点要往前退、不能往里对齐。
- 留 100ms 余量会把渐强元音头削平，ASR 立刻听错；余量降到 8ms 才正常。
- 尾巴判据「最后一个峰值 ≥15% 且 zcr <0.25 的窗」**一直是对的，别动**。
- PowerShell heredoc `python - <<'EOF'` 不可用（`字符串缺少终止符`），一律写临时 `.py` 再执行。

