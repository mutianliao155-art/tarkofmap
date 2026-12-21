// ===== 小地图宿主与抓帧 =====
// 小地图壳页的遥控通道 + 背景抓帧兜底；显示器伽马那套在 app-panels.js（fetch 'gamma/apply'）。

/* ===== 小地图壳页的遥控通道（只有 mini 模式用）=====
   mini.html 是壳：22px 标题条 + iframe(就是本页面 ?mini=1) + 27px 按钮栏。
   壳上的按钮不重新实现渲染，只把动作发进来，由这份页面按主地图同一套代码执行。 */
let miniHostBound = false;
function bindMiniHost() {
  if (!MINI_MODE || miniHostBound) return;
  miniHostBound = true;
  window.addEventListener('message', ev => {
    const d = ev.data;
    if (!d || d.type !== 'tarkov-mini-cmd') return;
    const w = screenEl.clientWidth || 1;
    const h = screenEl.clientHeight || 1;
    switch (d.cmd) {
      case 'zoomIn':
        miniAutoFit = false; zoomAt(w / 2, h / 2, 1.45); if (miniFollow) centerOnArrow(0);
        if (window.TarkovState) window.TarkovState.patch('mini', {mode: MINI_MODE, follow: miniFollow, autoFit: miniAutoFit});
        break;
      case 'zoomOut':
        miniAutoFit = false; zoomAt(w / 2, h / 2, 1 / 1.45); if (miniFollow) centerOnArrow(0);
        if (window.TarkovState) window.TarkovState.patch('mini', {mode: MINI_MODE, follow: miniFollow, autoFit: miniAutoFit});
        break;
      case 'reset':
        miniAutoFit = true; miniFit();
        if (window.TarkovState) window.TarkovState.patch('mini', {mode: MINI_MODE, follow: miniFollow, autoFit: miniAutoFit});
        break;
      case 'center':
        miniAutoFit = false; centerOnArrow(Math.max(4, view.z));
        if (window.TarkovState) window.TarkovState.patch('mini', {mode: MINI_MODE, follow: miniFollow, autoFit: miniAutoFit});
        break;
      case 'follow':
        miniFollow = !!d.on;
        // 不再有 `view.z > 1.02` 那道门槛：整图塞进小窗时也要立刻把人拉到正中，
        // 否则用户在边缘打开跟随，看起来像「点了没反应」。
        if (miniFollow) centerOnArrow(0);
        if (window.TarkovState) window.TarkovState.patch('mini', {mode: MINI_MODE, follow: miniFollow, autoFit: miniAutoFit});
        break;
      case 'layer': {
        // 壳上只有「任务 / 物资 / 玩偶」三个粗粒度开关，落到主页面具体的图层上。
        const on = !!d.on;
        if (d.name === 'loot' || d.name === 'dolls') { layerState[d.name] = on; renderAllLayers(); }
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
        if (window.TarkovState) window.TarkovState.patch('layers', {state: layerState});
        break;
      }
      case 'route':
        // 两条腿都要走：
        //   1) /route-want 让主窗口也开路线（那边负责 publishRoute，小地图不写）；
        //   2) 本页自己 setRoute + planRoute —— 小地图画的是自己的 routeCalc，
        //      不自己算的话点了「连线」只有主界面有反应，小窗上什么都不出现。
        askRouteWant(!!d.on);
        setRoute(!!d.on);
        if (window.TarkovState) window.TarkovState.patch('route', {on: !!d.on});
        break;
      case 'refresh': centerOnArrow(0); break;
      case 'alpha': {
        // 外壳（mini.html）把两个系数发进来，落到**本页**的 documentElement 上。
        // 窗口是逐像素透明（视觉托管），所以这两个变量就是浓淡的真源头：
        //   --panel-alpha：底板底色（html.mini 的 rgba(11,20,24,…)）—— 0% 时全透明
        //   --fill-alpha ：底图 SVG 填充（app.css 里 #mapsvg svg * 的 fill-opacity）
        // 墙线/道路（stroke-opacity）、房间号/地名（<text>）、任务圈、撤离点、
        // 红箭头、路线都不跟着变，保持 100% 锐利 —— 0% 时看到的就是一张线框图。
        // 这条通路同时负责 iframe 重载后的补齐：变量没设时脚本会先亮一瞬。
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
        // 不再有 solid 分支：页面本来就是透明画布 + 逐像素 alpha，
        // mini-solid 类留在 app.css 里只作历史兜底（旧缓存页面还会带 d.solid）。
        break;
      }
      case 'shift': {
        // 兼容旧缓存页面：背景帧已不存在，位移补偿没有对象可平移。
        break;
      }
      case 'settle': {
        break;
      }
    }
    miniPublish();
  });
  // 小地图背景抓帧（startBackdrop）已整段删除：那条"变色龙"假透明
  // （窗口对捕获隐身 + BitBlt 抓背后的游戏 + canvas 贴图）被 DWM 硬件透明取代，
  // 这里不再发任何 /mini/backdrop* 请求，也不再创建 <canvas id="miniBackdrop">。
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

// 遥控通道在 bootstrapApp() 中统一挂载。
