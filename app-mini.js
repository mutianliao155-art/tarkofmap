// ===== 小地图宿主与抓帧 =====
// 小地图壳页的遥控通道 + 背景抓帧兜底；显示器伽马那套在 app-panels.js（fetch 'gamma/apply'）。

/* ===== 小地图壳页的遥控通道（只有 mini 模式用）=====
   mini.html 是壳：22px 标题条 + iframe(就是本页面 ?mini=1) + 27px 按钮栏。
   壳上的按钮不重新实现渲染，只把动作发进来，由这份页面按主地图同一套代码执行。 */
function bindMiniHost() {
  if (!MINI_MODE) return;
  window.addEventListener('message', ev => {
    const d = ev.data;
    if (!d || d.type !== 'tarkov-mini-cmd') return;
    const w = screenEl.clientWidth || 1;
    const h = screenEl.clientHeight || 1;
    switch (d.cmd) {
      case 'zoomIn': miniAutoFit = false; zoomAt(w / 2, h / 2, 1.45); if (miniFollow) centerOnArrow(0); break;
      case 'zoomOut': miniAutoFit = false; zoomAt(w / 2, h / 2, 1 / 1.45); if (miniFollow) centerOnArrow(0); break;
      case 'reset': miniAutoFit = true; miniFit(); break;
      case 'center': miniAutoFit = false; centerOnArrow(Math.max(4, view.z)); break;
      case 'follow':
        miniFollow = !!d.on;
        // 不再有 `view.z > 1.02` 那道门槛：整图塞进小窗时也要立刻把人拉到正中，
        // 否则用户在边缘打开跟随，看起来像「点了没反应」。
        if (miniFollow) centerOnArrow(0);
        break;
      case 'layer': {
        // 壳上只有「任务 / 物资」两个粗粒度开关，落到主页面具体的图层上。
        const on = !!d.on;
        if (d.name === 'loot') { layerState.loot = on; renderAllLayers(); }
        else {
          layerState.tasksteps = on;
          layerState.quests = on;
          layerState.tasksteps = on;
          layerState.showdonepoi = on ? layerState.showdonepoi : false;
          refreshPoiLayers();
          renderQuestMarks();
          renderTasks();
          updateCounts();
        }
        syncLayerBoxes();
        break;
      }
      case 'route':
        // 两条腿都要走：
        //   1) /route-want 让主窗口也开路线（那边负责 publishRoute，小地图不写）；
        //   2) 本页自己 setRoute + planRoute —— 小地图画的是自己的 routeCalc，
        //      不自己算的话点了「连线」只有主界面有反应，小窗上什么都不出现。
        askRouteWant(!!d.on);
        setRoute(!!d.on);
        break;
      case 'refresh': centerOnArrow(0); break;
      case 'alpha': {
        // 小地图的浓淡：外壳（mini.html）算好两个系数发进来，落到**本页**的 documentElement 上。
        // CSS 变量不跨 iframe 文档，所以不能指望外面的 :root 生效 —— 这也是老版本
        // "滑块拉到头地图还是块不透明板"的原因（外面设的 --map-alpha 根本没进到这个文档）。
        //   --panel-alpha：只压面板底色（#stage/#screen/#map/body），让游戏透出来
        //   --fill-alpha ：只压底图填充（app.css 里 #mapsvg svg * 的 fill-opacity），
        //                  墙线是 stroke、房间号是 text，都不吃这个值，保持清晰
        const clamp01 = (v, dflt) => {
          const n = Number(v);
          if (!isFinite(n)) return dflt;
          return n < 0 ? 0 : (n > 1 ? 1 : n);
        };
        const panel = clamp01(d.panel, 1);
        const fill = clamp01(d.fill, 1);
        const cur = document.documentElement.style;
        cur.setProperty('--panel-alpha', String(panel));
        cur.setProperty('--fill-alpha', String(fill));
        backdropPanelAlpha = panel;
        // 视口在窗口内的偏移：外壳的 iframe 不在 (0,0)，顶部压着 22px 标题条。
        // 背景帧是**整个窗口**，贴图时要把这段偏移减掉，否则整体上移 22px。
        const ox = Number(d.ox);
        const oy = Number(d.oy);
        if (isFinite(ox)) miniViewInsetX = ox;
        if (isFinite(oy)) miniViewInsetY = oy;
        // solid：外壳要了"实心点"（串流/远控环境，抓不到背后的游戏）→ 纯深色底，不再靠 canvas。
        document.documentElement.classList.toggle('mini-solid', !!d.solid);
        break;
      }
      case 'shift': {
        if (window.__miniShift) window.__miniShift(Number(d.dx) || 0, Number(d.dy) || 0);
        break;
      }
      case 'settle': {
        if (window.__miniSettle) window.__miniSettle();
        break;
      }
    }
    miniPublish();
  });
  startBackdrop();
  // 调试钩子：小地图里读视口/内容尺寸和当前 view（排查 fit 用）。
  window.__miniDbg = () => ({
    w: screenEl.clientWidth, h: screenEl.clientHeight,
    mw: mapEl.offsetWidth, mh: mapEl.offsetHeight,
    z: view.z, x: view.x, y: view.y, autoFit: miniAutoFit,
  });
  // 壳页面可能比这一帧晚加载好，先主动推一次状态。
  miniPublish();
  setInterval(miniPublish, 700);
}
// 小地图透明层：WebView2（runtime 154+）的合成面恒定不透明，页面透明处会被刷成主题底色，
// 所以"窗口自己透"这条路走不通。改成：窗口对屏幕捕获隐身（主进程 excludeFromCapture），
// /mini/backdrop.jpg 抓到的就是**窗口背后的游戏**；这里把这张图铺满最底层，
// 再把面板色调按 --panel-alpha 压在上面，地图各层用真实 alpha 叠上去 —— 视觉上就是真透明。
let backdropPanelAlpha = 1;
// iframe 视口在**窗口**内的偏移（CSS px）：外壳 mini.html 的 #wrap 是 top:22px / bottom:27px，
// 所以视口 = 420x451，而抓到的帧是整个窗口 420x500。
// 贴图必须按帧的原始尺寸 1:1 画、再把这个偏移减掉；否则纵向被压 9.8%、底部错位 49px
// —— 用户看到的就是"小地图里的背景和真实背景错位"。
let miniViewInsetX = 0;
let miniViewInsetY = 0;
// 小地图透明层：WebView2（runtime 154+）的合成面恒定不透明，页面透明处会被刷成主题底色，
// 所以"窗口自己透"这条路走不通。改成：窗口对屏幕捕获隐身（主进程 excludeFromCapture），
// /mini/backdrop.jpg 抓到的就是**窗口背后的游戏**；这里把这张图铺满最底层，
// 再把面板色调按 --panel-alpha 压在上面，地图各层用真实 alpha 叠在上面 —— 视觉上就是真透明。
//
// 拖动延迟：抓帧链路（BitBlt + HTTP + 解码）单帧 30ms 上下，直接等新帧会明显拖影。
// 但窗口平移时"新位置背后的内容"= "旧帧按位移反向平移"（屏幕内容是静止的），
// 所以拖动时先把缓存帧按位移即时平移画出来，零延迟；等真正的新帧到了再校正。
// 位移模型：
//   cum   = 从拖动开始累计的窗口位移（设备像素）
//   anchor= 缓存帧对应的 cum（即该帧抓取时窗口的位置）
//   paint 时平移 -(cum - anchor)，窗口静止时两者相等 → 自然为 0，无需特判。
async function startBackdrop() {
  if (!MINI_MODE || document.getElementById('miniBackdrop')) return;
  // 只有窗口成功对屏幕捕获隐身，抓到的才是"背后的游戏"；否则抓到的是窗口自己（会自我叠加）。
  try {
    const cap = await (await fetch('/mini/backdrop', { cache: 'no-store' })).json();
    if (!cap || !cap.excluded) {
      // 窗口没能对捕获隐身（或本身处于"对外可见"模式）：抓不到背后的游戏，
      // 这时透明底会露出 WebView2 的白，直接换实心深色面板 —— 地图照样看得清。
      document.documentElement.classList.add('mini-solid');
      return;
    }
  } catch (e) {
    return;
  }
  const cv = document.createElement('canvas');
  cv.id = 'miniBackdrop';
  cv.style.cssText = 'position:fixed;left:0;top:0;width:100%;height:100%;z-index:-1;pointer-events:none';
  document.body.appendChild(cv);
  const ctx = cv.getContext('2d');
  const cache = document.createElement('canvas');
  const cctx = cache.getContext('2d');
  let busy = false;
  // 画布只覆盖 iframe 视口（420x451），而抓到的帧是**整个窗口**（420x500，含 22px 标题条 + 27px 底栏）。
  // 早先把整帧拉伸铺进视口 → 纵向压掉 9.8%，底部错位 49px，用户看到"背景和真实背景错位"。
  // 现在按原始比例贴图，再用外壳送来的 ox/oy 把帧的窗口原点挪到画布外（左上各减掉一条）。
  // 视口偏移用模块级的 miniViewInsetX/Y（'alpha' 消息到达时更新），这里只读。
  // 全部用**屏幕绝对坐标**算，不用"累计位移"：位移会累积误差，而且窗口可能被外部挪动。
  //   winX/winY = 窗口此刻的屏幕坐标（外壳 shift 增量更新，服务端帧头校正）
  //   frameX/frameY = 缓存帧对应的屏幕坐标（服务端帧头给出）
  // 需要平移的量 = (winX - frameX, winY - frameY) × dpr。
  let winX = null, winY = null;      // 窗口当前屏幕坐标（CSS px）
  let frameX = null, frameY = null;  // 缓存帧的屏幕坐标（CSS px）
  let lastShiftAt = 0;               // 上一次拖动增量的时间（用来判断"静止"以重新校准）
  const dpr = () => Math.min(2, window.devicePixelRatio || 1);
  const fit = () => {
    const k = dpr();
    const w = Math.max(1, Math.round(cv.clientWidth * k));
    const h = Math.max(1, Math.round(cv.clientHeight * k));
    if (cv.width !== w || cv.height !== h) { cv.width = w; cv.height = h; }
  };
  const paint = () => {
    if (!cv.width) fit();
    const W = cv.width, H = cv.height;
    ctx.clearRect(0, 0, W, H);
    if (!cache.width) {
      ctx.fillStyle = 'rgba(11,20,24,1)';
      ctx.fillRect(0, 0, W, H);
      return;
    }
    const k = dpr();
    let sx = 0, sy = 0;
    if (winX !== null && frameX !== null) {
      sx = -Math.round((winX - frameX) * k);
      sy = -Math.round((winY - frameY) * k);
    }
    // 帧是**整个窗口**（含 22px 标题条 / 27px 底栏），画布只是中间那块视口：
    // 把帧的窗口原点挪到 (0-insetX, 0-insetY)，1:1 贴，不缩放。
    // 缩放到视口高度会把纵向压掉 9.8%（500→451），那就是用户看到的"背景和真实背景错位"。
    const dx = sx - Math.round(miniViewInsetX * k);
    const dy = sy - Math.round(miniViewInsetY * k);
    // 补边必须按"缓存帧实际落在画布哪儿"来算，不能拿 dx/dy 的正负当判据：
    // 固定有 -22px 的视口偏移时，底边其实是**被帧盖住的**，旧写法会在那里贴一行拉伸的假内容。
    const gapL = Math.max(0, dx);
    const gapT = Math.max(0, dy);
    const gapR = Math.max(0, W - (dx + cache.width));
    const gapB = Math.max(0, H - (dy + cache.height));
    if (gapL) ctx.drawImage(cache, 0, 0, 1, cache.height, 0, 0, gapL, H);
    if (gapR) ctx.drawImage(cache, cache.width - 1, 0, 1, cache.height, dx + cache.width, 0, gapR, H);
    if (gapT) ctx.drawImage(cache, 0, 0, cache.width, 1, 0, 0, W, gapT);
    if (gapB) ctx.drawImage(cache, 0, cache.height - 1, cache.width, 1, 0, dy + cache.height, W, gapB);
    ctx.drawImage(cache, dx, dy);
    // 面板压色：这里压的是**真实游戏画面**，压多少就等于"看起来有多不透"。
    // 早先 tint = --panel-alpha（滑块值）→ 45% 时游戏被盖掉 45%，用户说"这不是真透明，是块灰玻璃"。
    // 改成三次方曲线：滑块在低段几乎不压（5% → 0.01%，游戏原样透出来 = 真透明），
    // 只有拉到接近 100% 才堆成实心深板（那时用户本来就要看整张图）。
    const t = backdropPanelAlpha <= 0 ? 0 : backdropPanelAlpha * backdropPanelAlpha * backdropPanelAlpha;
    if (t > 0.002) {
      ctx.fillStyle = 'rgba(11,20,24,' + t.toFixed(3) + ')';
      ctx.fillRect(0, 0, W, H);
    }
  };
  // ===== P0-2：抓帧静止降频 + hidden/solid 退避停表 =====
  // 旧版是死循环 16ms 一跳（≈60 次/秒）**无条件** fetch /mini/backdrop.jpg：窗口静止时也在满速
  // 抓帧 + 解码 + 重绘（白烧 CPU/GPU），而一旦进入 mini-solid 或后端开始回 503，这条链就变成
  // 每秒 60 次刷失败。现在按「最近动过没有」分档，并且 solid / 503 时直接停表：
  //   动过（距 lastMoveAt ≤400ms）  16ms   —— 拖动/缩放必须跟手
  //   静止                         250ms  —— 只是校正背景，人眼看不出差别
  //   页面不可见                   1000ms —— 不抓帧，只轮询 document.hidden
  //   退避（mini-solid / 503）     1000ms —— canvas 藏起来，只做轻量探测
  // 拖拽零卡顿靠另一半保证：__miniShift 会打断长 timer 并立刻补一帧（见下面的 shift 钩子）。
  const MOVE_HOLD_MS = 400, HOT_MS = 16, IDLE_MS = 250, SLOW_MS = 1000;
  let lastMoveAt = Date.now();   // 最近一次「窗口动了」的时刻（本页 shift 增量 / 服务端坐标变化）
  let tickTimer = 0;             // 当前挂着的 setTimeout id
  let longWait = false;          // 挂的是不是长 timer（静止/退避档）；拖动时要能立刻打断
  let backoff = false;           // 正在退避：mini-solid 或后端 503
  let lastFrameX = null, lastFrameY = null;   // 上一帧服务端给的窗口坐标（识别"被外部挪动"）
  let okFrames = 0, missFrames = 0, failStreak = 0;
  const canvasVisible = () => cv.style.display !== 'none';
  // 只切 display，不碰画布内容：透明模式下退回显示时还是原来那张帧，不会白一下。
  const setCanvasVisible = on => {
    const want = on ? '' : 'none';
    if (cv.style.display !== want) cv.style.display = want;
  };
  // 撤掉长等待。返回 true = 确实撤掉了一个长 timer（调用方可以马上补一帧）。
  const cancelWait = () => {
    if (!longWait) return false;
    clearTimeout(tickTimer);
    tickTimer = 0;
    longWait = false;
    return true;
  };
  const schedule = ms => {
    clearTimeout(tickTimer);
    longWait = ms > HOT_MS;
    tickTimer = setTimeout(tick, ms);
  };
  // 抓一帧。true = 拿到新帧（缓存已更新），false = 失败（失败时自己决定要不要退避）。
  async function grab() {
    // 记下"发请求那一刻"的窗口位置：抓到的帧就对应这个位置。
    try {
      const res = await fetch('/mini/backdrop.jpg?t=' + Date.now(), { cache: 'no-store' });
      if (!res.ok) {
        missFrames++;
        failStreak++;
        // 503 = 后端在说"现在抓不了"（窗口没隐身 / 抓帧失败）。这不是"偶尔丢一帧"，
        // 满速重试只会每秒刷 60 次失败 —— 直接退避，canvas 先藏起来。
        if (res.status === 503) { backoff = true; setCanvasVisible(false); }
        return false;
      }
      const bmp = await createImageBitmap(await res.blob());
      // 缓存**保持帧的原始尺寸**（整窗 420x500），绝不缩放到画布大小 ——
      // 缩放到 420x451 会把纵向压掉 9.8%，那就是"背景和真实背景错位"。
      if (cache.width !== bmp.width || cache.height !== bmp.height) {
        cache.width = bmp.width; cache.height = bmp.height;
      }
      cctx.drawImage(bmp, 0, 0);
      if (bmp.close) bmp.close();
      // 响应头给出"抓这一帧时窗口在哪"，那就是这帧的锚点，精确到抓帧时刻；
      // 靠请求时刻推算会差几十毫秒的位移，快速拖动时就是拖影。
      const hx = Number(res.headers.get('X-Win-X'));
      const hy = Number(res.headers.get('X-Win-Y'));
      if (isFinite(hx) && isFinite(hy)) {
        frameX = hx; frameY = hy;
        // 静止时直接用服务端读数校准窗口坐标：拖动增量是累加的，久了会漂
        // （DPR 取整、丢帧），漂了就整块画面错位。拖动中不能校准——那正是补偿在起作用。
        if (winX === null || performance.now() - lastShiftAt > 220) { winX = hx; winY = hy; }
        // 服务端读数变了 = 窗口被**外部**挪动（不是本页 shift 推的），也算"动过"：
        // 这一段保持 16ms 跟手，别让外部挪窗看起来一顿一顿。
        if (hx !== lastFrameX || hy !== lastFrameY) {
          lastFrameX = hx; lastFrameY = hy;
          lastMoveAt = Date.now();
        }
      }
      okFrames++;
      missFrames = 0;
      failStreak = 0;
      // 退避中 canvas 是 display:none 的：这时**不能** fit()/paint() ——
      // clientWidth 是 0，fit() 会把画布缩成 1x1，恢复显示后就是一片废像素。
      // 只更新缓存，等恢复时补一帧。
      if (canvasVisible()) { fit(); paint(); }
      return true;
    } catch (e) {
      missFrames++;
      failStreak++;
      if (failStreak === 3) flashLog('小地图背景抓不到（' + e.message + '）');
      return false;
    }
  }
  async function tick() {
    tickTimer = 0;
    longWait = false;
    // 页面不可见（小窗被切走/最小化）：抓了也没人看，别发请求，只 1000ms 轮询一次。
    if (document.hidden) { schedule(SLOW_MS); return; }
    // 外壳要了实心点（mini-solid）：抓到的帧根本不会显示，直接停抓帧，
    // 只每 1000ms 看一眼这个类还在不在（类一去掉，下面就会恢复抓帧）。
    if (document.documentElement.classList.contains('mini-solid')) {
      backoff = true;
      setCanvasVisible(false);
      schedule(SLOW_MS);
      return;
    }
    if (!busy) {
      busy = true;
      const ok = await grab();
      busy = false;
      if (ok && backoff) {
        // 退避解除：把 canvas 放回来，并且**立刻**重画一帧（这段时间它没跟上窗口位置）。
        backoff = false;
        setCanvasVisible(true);
        fit();
        paint();
      }
      if (!ok && failStreak >= 5 && !backoff && !cache.width) {
        // 连续抓不到就别再黑着：给一块深色，至少地图看得清。
        fit();
        ctx.fillStyle = 'rgba(11,20,24,1)';
        ctx.fillRect(0, 0, cv.width, cv.height);
      }
    }
    const idle = Date.now() - lastMoveAt;
    schedule(backoff ? SLOW_MS : (idle <= MOVE_HOLD_MS ? HOT_MS : IDLE_MS));
  }
  // 外壳拖动时先平移缓存帧，立刻有画面（这是消除拖影的关键），随后到达的新帧再校正。
  window.__miniShift = (dx, dy) => {
    // 第一帧还没到时 winX 是空的：从缓存帧的坐标起算，否则会算出一个巨大的假位移。
    if (winX === null) {
      winX = frameX === null ? 0 : frameX;
      winY = frameY === null ? 0 : frameY;
    }
    winX += dx; winY += dy;
    lastShiftAt = performance.now();
    lastMoveAt = Date.now();   // 刚动过 → 下一跳回到 16ms 跟手档
    paint();
    // 静止等待（250ms）或退避（1000ms）期间被叫醒：立刻撤掉长 timer 并补抓一帧。
    // 这是"降频不降跟手"的另一半 —— 只在**静止**时降频，一动马上回满速。
    // 退避中不补帧（canvas 是 hidden 的，抓了也不显示），但也绝不能只撤表不补：
    // 那样 timer 就断了。所以 cancelWait 只在非退避时调用。
    if (!backoff && cancelWait() && !busy) tick();
  };
  // 拖动结束时把缓存帧重新对齐到当前位置，避免残留位移。
  // 拖动结束：只重画一遍。绝不能把 frameX 直接改成 winX —— 那等于谎称
  // "缓存帧就是当前位置的画面"，画面会先跳一下再被真帧拉回来。
  // 帧的真实坐标由响应头给出，下一帧（≤33ms）自然归零。
  window.__miniSettle = () => { paint(); };
  // 退避期间 canvas 是 display:none：clientWidth=0，fit() 会把画布缩成 1x1，所以先问一句。
  window.addEventListener('resize', () => { if (canvasVisible()) fit(); });
  // 恢复可见立刻补一帧：等 1000ms 轮询的话，用户看到的是"切回来背景还是几十秒前那张"。
  document.addEventListener('visibilitychange', () => {
    if (document.hidden) return;
    lastMoveAt = Date.now();
    cancelWait();
    if (!busy) tick();
  });
  window.__miniBackdrop = () => ({
    ok: okFrames, miss: missFrames, w: cv.width, h: cv.height, alpha: backdropPanelAlpha,
    win: winX === null ? null : [winX, winY], frame: frameX === null ? null : [frameX, frameY],
    idle: Date.now() - lastMoveAt, backoff: backoff, visible: canvasVisible(),
    dx: winX === null || frameX === null ? null : Math.round((winX - frameX) * dpr()),
    dy: winY === null || frameY === null ? null : Math.round((winY - frameY) * dpr()),
  });
  tick();
}

// 壳上点了「连线」：走和小地图窗口同一条路（POST /route-want），由主页面去算。
function askRouteWant(on) {
  fetch('route-want' + (on ? '' : '?on=0'), { method: 'POST' }).catch(() => {});
}
// 小地图的「跟随」：位置没变就不动视口，免得和用户自己拖动打架；
// 位置一变（新截图）才把箭头拉回中央。
let miniFollowKey = '';
function miniFollowTick() {
  // 以前这里还有一条 `view.z <= 1.02` 就 return —— 意思是「整图塞进小窗时不用跟随」。
  // 那条正是用户报的「贴地图边缘时箭头不居中」：小地图默认就是整图塞进去（z<1），
  // 于是走到哪都不跟随，arrow 贴到边上就被夹在边缘。现在跟随在任何缩放级别都生效：
  // clampView 给了半屏松弛，整图状态下也能把箭头挪到正中（代价是另一侧露出一块空白）。
  if (!MINI_MODE || !miniFollow || !lastPosition || posStale()) return;
  const key = lastPosition.U.toFixed(4) + ',' + lastPosition.V.toFixed(4) + ',' + view.z.toFixed(2);
  if (key === miniFollowKey) return;
  miniFollowKey = key;
  centerOnArrow(0);
}

// 装上遥控通道：文件尾这一句必须有，否则壳上的按钮（缩放/复位/跟随/图层/连线）全都没人接。
bindMiniHost();

