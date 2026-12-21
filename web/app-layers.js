// ===== 图层、点位与地名去重叠渲染域独立脚本：图层开关与持久化 / 点位加载与渲染 / 地名分组与去重叠摆位 =====
const layerState = {extracts: true, transits: true, doors: true, quests: true, track: true, loot: false, dolls: false, caches: true, switches: false, weapons: false, spawns: false, yxpoi: true, tasksteps: true, yx_label: true, yx_mark: true, yx_key: true, yx_doc: true, yx_boss: true, yx_side: true, yx_misc: true};
const doorsBox = document.querySelector('#doors');
const poiFiles = {loot: 'loot.json', dolls: 'dolls.json', caches: 'caches.json', spawns: 'spawns.json', switches: 'switches.json', weapons: 'weapons.json', transits: 'transits.json', yxpoi: 'yx-markers.json', tasksteps: 'task-points.json'};
// 图层文件里的图名和程序的图 id 不一定一致（v1.2.45 踩到）：
// `yx-markers.json` 只有 `factory` / `sandbox` 两个键，而地图页的 id 是
// factory4_day / factory4_night / sandbox_high —— 工厂两张图上的地名、钥匙、BOSS
// 一个都不画。`loot.json` 反过来两种键都有，所以**只在精确键取不到时**才回落，
// 否则会把 loot 的两份数据叠在一起画两遍。
const POI_MAP_FALLBACK = {factory4_day: 'factory', factory4_night: 'factory', sandbox_high: 'sandbox'};
function poiRowsOf(name, mid) {
  const byMap = (poiData[name] || {});
  const rows = byMap[mid];
  if (name === 'yxpoi' && mid === 'labyrinth' && rows)
    return rows.filter(p => !(p.c || '').includes('玩偶'));
  if (rows && rows.length) return rows;
  const alt = POI_MAP_FALLBACK[mid];
  return (alt && byMap[alt]) || rows || [];
}
const poiSvg = {};
for (const name of Object.keys(poiFiles)) poiSvg[name] = document.querySelector('#' + name);
let doorData = {}, poiData = {}, mapInfo = {};
let stepNames = {};
let poiW = 100, poiH = 100;   // 点位 svg 现在跟底图同一个 viewBox（0 0 W H），不再用 0 0 100 100 硬拉
let poiBox = '0 0 100 100';
let poiDirty = false;
let stepMarkers = [];        // 任务步骤的每个标记：{u,v,steps,node}，悬停时按距离就近命中
let stepHoverSig = '';       // 当前卡片对应哪几个标记，没变就不重画（否则鼠标一动卡片就闪）
let dollHover = null;
let stepTipEl = null;        // 悬停卡片容器（#stepTip），在 bindStepTip 里取
let litTasks = '';
// 悬停时把同一任务的整条路线亮起来：路线默认半透，指到哪个任务就只留那个任务的线和点是亮的。
function applyStepLight(tids) {
  const sig = tids.slice().sort().join(',');
  if (sig === litTasks) return;
  litTasks = sig;
  const set = new Set(tids);
  const svg = poiSvg.tasksteps;
  if (!svg) return;
  const on = set.size > 0 && set.size <= 4;
  svg.classList.toggle('lit', on);
  // v1.2.41 起 #questPins 不再有任何角标（数字标记已取消），这段只为兼容老页面结构保留：
  // 以前角标和圆圈取同一个 zone 中心、角标 19px 比圆圈还大一圈，进入 lit 态后非当前任务的
  // 圆圈变灰，底下的彩色编号就从数字缝里露出来（「汉字图标变成数字」）。现在没有角标可露。
  const pins = document.querySelector('#questPins');
  if (pins) pins.classList.toggle('dim', on);
  for (const ln of svg.querySelectorAll('line.s-route, line.s-route-case')) ln.classList.toggle('hi', on && set.has(ln.dataset.t));
  for (const aw of svg.querySelectorAll('polygon.s-arrow')) aw.classList.toggle('hi', on && set.has(aw.dataset.t));
  for (const m of stepMarkers) {
    const hit = on && (m.steps || []).some(x => set.has(x.t));
    if (m.node) m.node.classList.toggle('hi', hit);
  }
}
let stepPinned = new Set();    // 点击锁定的任务：锁住后不需要一直悬停，路线一直亮着
let stepColors = new Map();    // 当前图上每个任务分到的颜色
function stepColorOf(tid) {
  return stepColors.get(tid) || stepTaskColor(0);
}

// 圈里放任务的首字（不是步号）：一眼就能认出是哪个任务。
// 同一张图上两个任务首字相同时各取前两个字（stepLabels 在 renderDots 里算好）。
let stepLabels = new Map();
function stepLabelOf(tid) {
  const lb = stepLabels.get(tid);
  if (lb) return lb;
  const nm = (stepNames[tid] || '?').trim();
  return nm.slice(0, 1) || '?';
}
let stepRoutes = [];         // 同一任务的点连成的路线段：{t,a:[u,v],b:[u,v]}
let stepRouteInfo = new Map(); // 任务 id -> 这张图上按顺序排好的步骤

let renderedDoorKey, renderedDots = {};
let layerSave, layerLoads = {};
const POI_BOX_IDS = ['loot', 'dolls', 'caches', 'spawns', 'switches', 'weapons', 'transits', 'yxpoi', 'tasksteps', 'quests', 'overlay', 'routesvg'];
function syncPoiBox() {
  const base = mapsvg.firstElementChild;
  const vb = base && base.getAttribute ? base.getAttribute('viewBox') : null;
  if (vb) {
    const n = vb.trim().split(/[\s,]+/).map(Number);
    if (n.length === 4 && n[2] > 0 && n[3] > 0) { poiW = n[2]; poiH = n[3]; }
  }
  const box = '0 0 ' + poiW + ' ' + poiH;
  if (box !== poiBox) { poiBox = box; poiDirty = true; }
  for (const id of POI_BOX_IDS) {
    const s = document.getElementById(id);
    if (!s) continue;
    if (s.getAttribute('viewBox') !== box) s.setAttribute('viewBox', box);
    s.removeAttribute('preserveAspectRatio');   // 默认 xMidYMid meet：和底图完全同一套映射，圆才是圆
  }
}
// 缓存 #map 的布局宽度（P1-D1）。clientWidth 是强制同步布局：点位层 9 个、一层几百个点，
// 每帧又在 applyView 里逐点重算半径 —— 一帧能读上千次，全花在「重新算一遍布局」上。
// 失效点只有三处：ResizeObserver（#map 尺寸变了）、window.resize、切图（showBase 换了底图）。
// 缓存为 0（元素还没布局/被隐藏）时不写缓存，下次照旧直读 —— 别把 0 当成有效宽度。
let poiPerW = 0;
function poiPerReset() { poiPerW = 0; }
function poiPer() {
  // 用地图元素自己的宽度，不是 #screen 的：竖图/长宽比不一时 #map 比 #screen 窄，
  // 用 #screen 算出来的点会随比例变大变小（储备站曾放大到 26px）。
  // 用布局宽度（clientWidth），不能用 getBoundingClientRect：后者已经把 view.z 的 transform 算进去了，
  // 再除一次 view.z 会让点随缩放倍数忽大忽小。
  if (!poiPerW) poiPerW = mapEl.clientWidth || 0;
  const mw = poiPerW || screenEl.clientWidth || 1;
  return poiW / mw;        // 1 屏幕像素 = 多少 viewBox 单位（view.z=1 时）
}
// 图层默认是开的（layerState 里没记录就当开）。少数几个例外记在这里：
// showdonepoi 是「回看用」的开关，默认必须是关的，否则已完成任务照样占地图。
const LAYER_DEFAULT_OFF = new Set(['dolls', 'showdonepoi']);
function layerOn(name) {
  if (LAYER_DEFAULT_OFF.has(name)) return layerState[name] === true;
  return layerState[name] !== false;
}
function ensureLoaded(name) {
  if (layerLoads[name]) return layerLoads[name];
  const file = name === 'doors' ? 'doors.json' : poiFiles[name];
  if (!file) return Promise.resolve();
  layerLoads[name] = fetch(file)
    .then(r => (r.ok ? r.json() : null))
    .catch(err => {
      console.error('[layers] fetch ' + file + ' failed:', err);
      return null;
    })
    .then(d => {
      if (!d) return;
      if (name === 'doors') doorData = d;
      else if (name === 'tasksteps') { stepNames = d.tasks || {}; poiData.tasksteps = d.maps || {}; }
      else poiData[name] = d;
      renderedDoorKey = undefined;
      renderedDots[name] = undefined;
      renderDoors();
      renderDots(name);
      updateCounts();
    });
  return layerLoads[name];
}
function renderDoors() {
  if (!layerOn('doors')) { doorsBox.replaceChildren(); renderedDoorKey = undefined; return; }
  ensureLoaded('doors');
  const key = mapID + '|' + floorKey;
  if (key === renderedDoorKey) return;
  renderedDoorKey = key;
  const pins = (doorData[mapID] || []).filter(floorMatch);
  doorsBox.replaceChildren(...pins.map(pin => {
    const badge = document.createElement('span');
    badge.className = 'kdoor';
    badge.textContent = '钥';
    badge.title = pin.n;
    badge.style.left = (pin.u * 100) + '%';
    badge.style.top = (pin.v * 100) + '%';
    return badge;
  }));
}
const POI_R = {loot: 3.2, dolls: 5.6, caches: 5.0, spawns: 4.0, switches: 3.6, weapons: 3.6, transits: 4.4, yxpoi: 3.4, tasksteps: 6.4};   // 单位：屏幕像素（applyView 里按 poiPer() 换算成 viewBox 单位）
const YX_GROUPS = ['mark', 'key', 'doc', 'boss', 'side', 'misc'];
function yxGroupOn(g) { return layerState['yx_' + g] !== false; }
function applyYxGroups() {
  const svg = poiSvg.yxpoi;
  if (!svg) return;
  for (const g of YX_GROUPS) svg.classList.toggle('hide-' + g, !yxGroupOn(g));
  svg.classList.toggle('hide-label', !layerOn('yx_label'));
  // 地名文字挂在 .g-mark 的 <g> 里，跟着「地图标注」开关走；
  // 单独的「地名」开关（yx_label）只收文字、留圆点。
  declutterPlaceLabels(true);
}
// 地名标签（v1.2.44）：`c === '地图标注'` 的那批点位（新加油站 / 宿舍区 / 4S店 / 警察局…）
// 直接把名字画在图上。以前只有一个绿点，名字藏在 <title> 悬停里 —— 用户看不到，
// 等于图上没有地名。
//
// 为什么文字要套 scale(1/view.z) 那一套：地图是整层 scale(view.z) 出来的，
// 文字若按 viewBox 单位写死就会跟着缩放，放大后糊成一屏。这里让文字自己反向缩回去，
// 屏幕上永远是 11px。坐标与字号的换算见 updatePlaceLabels() 的注释。
const PLACE_LABEL_PX = 11;      // 屏幕上的字号
const PLACE_LABEL_GAP = 3.4;    // 圆点右缘到文字的间距（屏幕像素）
function isPlaceMark(p) { return p && p.c === '地图标注' && p.n; }
// 文字摆在圆点的哪一侧。默认右侧；被任务圈或别的地名占住时依次换。
// 「换一侧」是必要的：海关「宿舍区」正好压在几个任务圈中间，只让位不换位就永远不显示。
// 先四个正方向，再四个对角 —— 街区西侧（博物馆/咖啡店/调解室/金融办公室）那一片
// 任务圈和地名都很密，只给四个正方向会有字永远显示不出来。
const PLACE_SIDES = ['r', 'l', 'b', 't', 'rb', 'lb', 'rt', 'lt'];
// 把一条地名摆到圆点的指定一侧。updatePlaceLabels()（跟随缩放）和
// declutterPlaceLabels()（试八个方向挑一个）都调它，避免两处各写一份 x/y 算错。
// per 可选：批量摆位时由调用方在循环外算一次传进来（poiPer 读 clientWidth，能省就省）。
function layoutPlaceLabel(t, side, per) {
  if (per === undefined) per = poiPer();
  const r = POI_R.yxpoi;
  const gx = r + PLACE_LABEL_GAP, gy = r * 0.36;
  const down = r + PLACE_LABEL_GAP + PLACE_LABEL_PX * 0.98;
  t.dataset.side = side;
  let anchor = 'start', x = gx, y = gy;
  if (side === 'l') { anchor = 'end'; x = -gx; }
  else if (side === 'b') { anchor = 'middle'; x = 0; y = down; }
  else if (side === 't') { anchor = 'middle'; x = 0; y = -gx; }
  else if (side === 'rb') { x = gx; y = down; }
  else if (side === 'lb') { anchor = 'end'; x = -gx; y = down; }
  else if (side === 'rt') { x = gx; y = -gx; }
  else if (side === 'lt') { anchor = 'end'; x = -gx; y = -gx; }
  t.setAttribute('text-anchor', anchor);
  t.setAttribute('x', (x * per).toFixed(3));
  t.setAttribute('y', (y * per).toFixed(3));
}
function updatePlaceLabels() {
  // 换算链：local --(1/z)--> viewBox --(z/per)--> 屏幕，所以 1 local 单位 = 1/per 屏幕像素。
  // 于是「屏幕多少像素」写成 viewBox 量时都要乘 per。
  const per = poiPer();
  const inv = (1 / view.z).toFixed(4);
  const fs = PLACE_LABEL_PX * per;
  for (const t of document.querySelectorAll('#yxpoi text.plabel')) {
    const cx = Number(t.dataset.cx), cy = Number(t.dataset.cy);
    t.setAttribute('font-size', fs.toFixed(3));
    t.setAttribute('stroke-width', (2.6 * per).toFixed(3));
    layoutPlaceLabel(t, t.dataset.side || 'r', per);
    t.setAttribute('transform', 'translate(' + cx.toFixed(2) + ' ' + cy.toFixed(2) + ') scale(' + inv + ')');
  }
}
// 标签互相压就收起一份：从「名字短的」开始让位 —— 长的地名（新烂尾楼 / USEC检查站）
// 让掉就完全认不出了，短的（大桥 / 村庄）收起来损失最小。
// 只在缩放档位变化时重算：平移不改变彼此的相对位置，拖动时不必每帧量 174 个矩形。
let placeLabelSig = '';
// 八个方向各自的偏移量（屏幕像素）+ 对齐方式。必须和 layoutPlaceLabel() 里那套算法逐值一致，
// 否则「离线算出来的框」和「真摆出来的框」对不上，会挑错方向。
const PLACE_SIDE_GEOM = (() => {
  const r = POI_R.yxpoi;
  const gx = r + PLACE_LABEL_GAP, gy = r * 0.36;
  const down = r + PLACE_LABEL_GAP + PLACE_LABEL_PX * 0.98;
  return {
    r: {anchor: 'start', x: gx, y: gy},
    l: {anchor: 'end', x: -gx, y: gy},
    b: {anchor: 'middle', x: 0, y: down},
    t: {anchor: 'middle', x: 0, y: -gx},
    rb: {anchor: 'start', x: gx, y: down},
    lb: {anchor: 'end', x: -gx, y: down},
    rt: {anchor: 'start', x: gx, y: -gx},
    lt: {anchor: 'end', x: -gx, y: -gx},
  };
})();
function declutterPlaceLabels(force) {
  // sig 里要带上「勾了几个任务」：任务圈是地名要让位的对象之一，任务一变占用就变了。
  // 缩放指纹只到 0.1 档（P1-D1）：0.01 档时滚一格就要重排 170 多个地名，
  // 而 0.1 档内字宽/偏移只差零点几个像素，重叠判定的胜负不变。
  const sig = mapID + '|' + floorKey + '|' + view.z.toFixed(1) + '|' + layerOn('yx_label')
    + '|' + selectedTasks.size + ',' + doneTasks.size + (layerOn('showdonepoi') ? 'd' : '');
  if (!force && sig === placeLabelSig) return;
  placeLabelSig = sig;
  const nodes = [...document.querySelectorAll('#yxpoi text.plabel')];
  const per = poiPer();   // 循环外算一次，别再每条标签读一次 clientWidth
  // 全部先放出来再判：上一轮被收起来的节点 getBoundingClientRect 是 0，直接量会一路跳过。
  for (const t of nodes) {
    if (t.dataset.side !== 'r') layoutPlaceLabel(t, 'r', per);
    t.classList.remove('overlap');
    t.classList.remove('dup');
  }
  if (!layerOn('yx_label') || !nodes.length) return;
  // 一次批量读：每条标签的固有尺寸 + 圆点的屏幕中心。
  // 写完 170 个节点再统一读，只在这一次触发布局 —— 8 个方向各写一遍再各量一遍的老写法
  // 是 8×N 次读写交替，每次都强制同步回流（海关缩放时肉眼可见地卡一下）。
  const rects = new Map();
  for (const t of nodes) {
    const bb = t.getBoundingClientRect();
    const dot = t.previousSibling;
    const db = dot && dot.getBoundingClientRect ? dot.getBoundingClientRect() : null;
    if (!bb.width || !bb.height || !db || !db.width) { rects.set(t, null); continue; }
    const cx = db.left + db.width / 2, cy = db.top + db.height / 2;
    // 'r' 的锚点是 (cx+gx, cy+gy)：量出来的框相对基线的上下沿对 8 个方向通用（同字号、同基线），
    // 横向换 anchor 只是平移，宽度 w 不变。
    const baseline = cy + PLACE_SIDE_GEOM.r.y;
    rects.set(t, {cx, cy, w: bb.width, top: bb.top - baseline, bottom: bb.bottom - baseline});
  }
  // 同名点几乎重叠时只留一个：源数据里「轮机舱」在破冰船同一层有 4 条、「绿旋」「蓝旋」
  // 在实验室同一层各 3 条，坐标完全一样，不折就在同一处叠几层同样的字。
  // **同名但分开的不动** —— 街区「药店」3 家、「超市」4 家是真的不同店铺，
  // 只有贴到 26 屏幕像素以内（肉眼就是一坨）才当成同一条地名的重复录入。
  // 距离用圆点的屏幕矩形量，别拿 dataset 里的 local 坐标算：那套单位要过 view.z 与 per 两道换算。
  const DUP_PX = 26;
  const namePos = new Map();
  for (const t of nodes) {
    const nm = t.textContent || '';
    const m = rects.get(t);
    const cx = m ? m.cx : null;
    const cy = m ? m.cy : null;
    const prev = namePos.get(nm);
    if (prev && cx != null && Math.hypot(prev.cx - cx, prev.cy - cy) < DUP_PX) {
      t.classList.add('dup');
      continue;
    }
    if (!prev && cx != null) namePos.set(nm, {cx, cy});
  }
  // 任务汉字圈先占位：地名是背景信息，任务圈是这一局真正要去的点，让地名绕开它。
  const placed = [];
  for (const c of document.querySelectorAll('#tasksteps circle.s-dot')) {
    const bb = c.getBoundingClientRect();
    if (!bb.width) continue;
    placed.push({l: bb.left - 1, r: bb.right + 1, t: bb.top - 1, b: bb.bottom + 1});
  }
  // 重叠面积：挑方向时用「撞了多少」排序，而不是「撞了就不显示」。
  const overlapArea = (box) => placed.reduce((s, p) => {
    const w = Math.min(box.r, p.r) - Math.max(box.l, p.l);
    const h = Math.min(box.b, p.b) - Math.max(box.t, p.t);
    return s + (w > 0 && h > 0 ? w * h : 0);
  }, 0);
  // 某个方向摆出来会占的矩形：纯数字，不碰 DOM。
  const boxOf = (m, g) => {
    const ax = m.cx + g.x, ay = m.cy + g.y;
    const l = g.anchor === 'end' ? ax - m.w : g.anchor === 'middle' ? ax - m.w / 2 : ax;
    return {l: l - 1, r: l + m.w + 1, t: ay + m.top - 1, b: ay + m.bottom + 1};
  };
  nodes.sort((a, b) => (a.textContent || '').length - (b.textContent || '').length);
  for (const t of nodes) {
    if (t.classList.contains('dup')) continue;
    const m = rects.get(t);
    if (!m) continue;
    // 八个方向各算一次面积，取最小的那个 —— **不收起任何地名**。
    // 曾经的做法是「八个方向都撞就 display:none」，结果街区西侧「博物馆/调解室/金融办公室」
    // 永远不显示：那一片楼宇密集、任务圈十几个，任何方向都躲不开。
    // 地名消失比轻微压字更糟：压住了还能认出个大概，消失了就完全不知道这里叫什么。
    let bestSide = 'r', bestArea = Infinity;
    for (const side of PLACE_SIDES) {
      const area = overlapArea(boxOf(m, PLACE_SIDE_GEOM[side]));
      if (area < bestArea) { bestArea = area; bestSide = side; if (area === 0) break; }
    }
    const box = boxOf(m, PLACE_SIDE_GEOM[bestSide]);
    placed.push(box);
    // 只有最终胜出的方向才写一次 DOM。
    layoutPlaceLabel(t, bestSide, per);
  }
}
function yxNode(p, ns) {
  const g = (p.g && YX_GROUPS.includes(p.g)) ? p.g : 'misc';
  const per = poiPer();
  if (p.t === 'a' && p.p && p.p.length > 2) {
    const poly = document.createElementNS(ns, 'polygon');
    poly.setAttribute('points', p.p.map(pt => (pt[0] * poiW).toFixed(1) + ',' + (pt[1] * poiH).toFixed(1)).join(' '));
    poly.setAttribute('class', 'g-' + g);
    poly.setAttribute('stroke-width', (1.4 * per / view.z).toFixed(3));
    const tip = document.createElementNS(ns, 'title');
    tip.textContent = (p.n || '区域') + (p.c ? '（' + p.c + '）' : '');
    poly.append(tip);
    return poly;
  }
  const cx = p.u * poiW, cy = p.v * poiH;
  const dot = document.createElementNS(ns, 'circle');
  dot.setAttribute('cx', cx.toFixed(1));
  dot.setAttribute('cy', cy.toFixed(1));
  dot.setAttribute('class', 'g-' + g);
  const baseR = POI_R.yxpoi;
  dot.dataset.base = String(baseR);
  dot.setAttribute('r', (baseR * per / view.z).toFixed(3));
  dot.setAttribute('stroke-width', (1.2 * per / view.z).toFixed(3));
  const tip = document.createElementNS(ns, 'title');
  tip.textContent = (p.n || '未命名') + (p.c ? '（' + p.c + '）' : '') + (p.d ? '\n' + p.d : '');
  dot.append(tip);
  if (!isPlaceMark(p)) return dot;
  // 地名：点 + 右侧文字。文字不参与命中（pointer-events:none），悬停仍由圆圈接住。
  const wrap = document.createElementNS(ns, 'g');
  wrap.setAttribute('class', 'g-' + g);
  wrap.append(dot);
  const txt = document.createElementNS(ns, 'text');
  txt.setAttribute('class', 'plabel');
  txt.dataset.cx = cx.toFixed(2);
  txt.dataset.cy = cy.toFixed(2);
  // 名字只写一次：<title> 不能放进 <text> 里 —— textContent 会把两者拼起来
  // （读出来变成「Scav地堡Scav地堡」），去重叠排序按 textContent 长度也会算错。
  // 悬停提示已经挂在圆圈上了，这里不需要第二份。
  txt.textContent = p.n;
  wrap.append(txt);
  return wrap;
}
const POI_LABEL = {spawns: t => ({pmc: 'PMC 出生点', scav: 'Scav 出生点', boss: 'BOSS / 守卫', bot: 'Bot'})[t] || '出生点',
  switches: t => '开关', weapons: t => '固定武器', transits: t => '转移点', loot: t => '', dolls: t => t, caches: t => ''};
// 步骤文字的统一拼法。两处（悬停提示 stepTip / 悬停卡片 stepTipShow）都走这里。
// 为什么要有：`task-points.json` 有两种来源，我们自己的点带步骤号 i，
// 另一份补齐的点只有描述 d、没有 i（684 个点里 193 个是这种，全是 s=2）。
// 直接 '第 ' + p.i + ' 步' 就会印出「第 undefined 步」。
// 这里连字符串 "undefined" / "null"（数据被 JSON.stringify 过一次的那种）一起挡掉。
function stepHeadText(p) {
  const raw = p && p.i;
  const ok = raw != null && raw !== '' && raw !== 'undefined' && raw !== 'null' && !Number.isNaN(Number(raw));
  const head = ok ? '第 ' + raw + ' 步' : '';
  const d = (p && p.d) ? String(p.d) : '';
  if (head && d) return head + '：' + d;
  if (head) return head;
  return d;
}
// 任务步骤点位（我们自己的 tasks.json：每条 objective 的 zone 是一块区域，c 是它的中心点）。
// 鼠标停上去：任务名 / 第几步：这一步要做什么 / 可选标记 + 动作类型。
const STEP_TY = {visit: '前往', shoot: '射击', findItem: '找物品', giveItem: '交付', plantItem: '放置', findQuestItem: '找任务物品', giveQuestItem: '交付任务物品', extract: '撤离', mark: '标记', buildWeapon: '改装', sellItem: '出售', skill: '技能', useItem: '使用', traderLevel: '商人等级', dogtags: '狗牌', killBot: '击杀'};
function stepTip(p) {
  const lines = [];
  const name = stepNames[p.t];
  if (name) lines.push(name);
  // 合并库的点：我们那份带步骤序号 i，另一份只有「这一步做什么」——
  // 没有 i 就不要写「第 undefined 步」。拼法统一在 stepHeadText。
  const head = stepHeadText(p);
  if (head) lines.push(head);
  const extra = [];
  if (p.f) extra.push('第 ' + p.f + ' 层');
  if (p.o) extra.push('可选');
  if (STEP_TY[p.ty]) extra.push(STEP_TY[p.ty]);
  if (extra.length) lines.push(extra.join(' · '));
  return lines.join('\n');
}
// 同一个任务在地图上用同一个颜色：点、连线、外环都是这个色，一眼能认出哪几个点是同一个任务。
// 色相由任务 id 算出来（同一任务永远同一色，不随刷新变），明度再按 hash 微调，降低两个任务撞色的概率。
// 不能用 hash 取色：同一张图上三十多个任务，hash 撞色概率很高（实测 31 个任务只分出 27 色，有两个黄几乎一样）。
// 改成按任务在这张图上的出现顺序取色相：固定步长 137°（与 360 互质，前 31 个一定不重复），
// 亮度再按下标跳一档，即使色相靠近也能分开。
function stepTaskColor(idx) {
  const hue = (idx * 137 + 18) % 360;
  const light = 60 + (idx % 3) * 7;
  return 'hsl(' + hue + ' 78% ' + light + '%)';
}
// 把箭头三角形摆到线段中点，三角尺寸按屏幕像素算（放大缩小都一样大）
function placeArrow(arw, per) {
  const ax = +arw.dataset.ax, ay = +arw.dataset.ay, bx = +arw.dataset.bx, by = +arw.dataset.by;
  const dx = bx - ax, dy = by - ay, len = Math.hypot(dx, dy) || 1;
  const ux = dx / len, uy = dy / len;
  // 屏幕像素 → poi 单位就是 per / view.z，所以下面这两个字面量直接等于「屏幕多少像素」。
  // 9.4 太小时三角糊在线上看不见，抬到长 20 / 半宽 6.4。
  const L = 20 * per / view.z, Wd = 6.4 * per / view.z;
  // 放在 62% 处而不是正中：正中容易和上一个点（半径 8~11px）抢位置
  const mx = ax + dx * 0.62, my = ay + dy * 0.62;
  const p1 = (mx + ux * L / 2).toFixed(2) + ',' + (my + uy * L / 2).toFixed(2);
  const p2 = (mx - ux * L / 2 - uy * Wd).toFixed(2) + ',' + (my - uy * L / 2 + ux * Wd).toFixed(2);
  const p3 = (mx - ux * L / 2 + uy * Wd).toFixed(2) + ',' + (my - uy * L / 2 - ux * Wd).toFixed(2);
  arw.setAttribute('points', p1 + ' ' + p2 + ' ' + p3);
  arw.setAttribute('stroke-width', (1.8 * per / view.z).toFixed(3));
}

function stepNode(group, ns, colorByTask) {
  const per = poiPer();
  const p = group[0];
  const opt = group.every(x => x.o);
  const g = document.createElementNS(ns, 'g');
  g.setAttribute('class', opt ? 's-step s-opt' : 's-step');
  g.__steps = group;
  const cx = (p.u * poiW).toFixed(1), cy = (p.v * poiH).toFixed(1);
  if (p.p && p.p.length > 2) {
    // 区域框只在屏幕上有一定面积时才画：绝大多数 zone 只有几像素大，画出来就是一团脏点
    const xs = p.p.map(q => q[0] * poiW), ys = p.p.map(q => q[1] * poiH);
    const bw = (Math.max.apply(null, xs) - Math.min.apply(null, xs)) / per;
    const bh = (Math.max.apply(null, ys) - Math.min.apply(null, ys)) / per;
    if (bw > 16 || bh > 16) {
      const poly = document.createElementNS(ns, 'polygon');
      poly.setAttribute('points', p.p.map(pt => (pt[0] * poiW).toFixed(1) + ',' + (pt[1] * poiH).toFixed(1)).join(' '));
      poly.setAttribute('class', 's-area');
      poly.setAttribute('stroke-width', (1.4 * per / view.z).toFixed(3));
      g.append(poly);
    }
  }
  if (group.length > 1) {   // 只有一个步骤时不套外环，画面干净些
    const halo = document.createElementNS(ns, 'circle');
    halo.setAttribute('cx', cx); halo.setAttribute('cy', cy);
    halo.setAttribute('class', 's-halo');
    halo.dataset.base = '10.5';
    halo.setAttribute('r', (10.5 * per / view.z).toFixed(3));
    halo.setAttribute('stroke-width', (1.5 * per / view.z).toFixed(3));
    if (colorByTask && new Set(group.map(x => x.t)).size === 1) {
      const col = colorByTask.get(group[0].t);
      if (col) halo.style.stroke = col;
    }
    g.append(halo);
  }
  const dot = document.createElementNS(ns, 'circle');
  dot.setAttribute('cx', cx); dot.setAttribute('cy', cy);
  dot.setAttribute('class', 's-dot');
  if (colorByTask && new Set(group.map(x => x.t)).size === 1) {
    const col = colorByTask.get(group[0].t);
    if (col) { dot.style.fill = col; dot.style.stroke = '#0b141a'; }
  }
  // 圈里放任务首字：单任务一个字，重叠的多任务用「首字+」。
  // 圆点半径跟着字数走 —— 两个字（猎虎 / 出+）得给到 10.8 屏幕像素才装得下。
  const tids = [];
  for (const x of group) if (tids.indexOf(x.t) < 0) tids.push(x.t);
  const label = tids.length === 1 ? stepLabelOf(tids[0]) : stepLabelOf(tids[0]).slice(0, 1) + '+';
  const two = label.length > 1;
  const dr = two ? 10.8 : (group.length > 1 ? 9.4 : 8.2);
  dot.dataset.base = String(dr);
  dot.setAttribute('r', (dr * per / view.z).toFixed(3));
  dot.setAttribute('stroke-width', (1.4 * per / view.z).toFixed(3));
  g.append(dot);
  const num = document.createElementNS(ns, 'text');
  num.setAttribute('x', cx); num.setAttribute('y', cy);
  num.setAttribute('class', 's-num');
  num.setAttribute('text-anchor', 'middle');
  num.setAttribute('dominant-baseline', 'central');
  const fsBase = two ? 9.6 : 13.0;
  num.dataset.base = String(fsBase);
  // 字号写死成 poi 单位（不除 view.z），屏幕大小靠 scale(1/z) 抵消 ——
  // 之前直接写 fsBase*per/z，放大到 4 倍时字号只剩 3.9 个 poi 单位（≈2px），
  // Chrome 会给这么小的字做 hinting 取整，再被 viewBox 放大回屏幕，圈里的字就溢出来了。
  num.setAttribute('font-size', (fsBase * per).toFixed(3));
  num.setAttribute('transform', 'translate(' + cx + ' ' + cy + ') scale(' + (1 / view.z).toFixed(4) + ') translate(' + (-cx) + ' ' + (-cy) + ')');
  num.textContent = label;
  g.append(num);
  return g;
}

// 同一步骤挤在一处的两个点，并成一个圈。
//
// 为什么会挤：`task-points.json` 的 zone 中心来自游戏数据，同一个 objective 有时挂了好几个
// 几乎重合的 zone（`赚点快钱 - 1` 的「安放广告海报」挂了 5 个，其中 2 个只差 5.8‰；
// `风火轮` 的 19 个里 2 个差 4.9‰；factory「这是什么梗？」差 3.8‰）。生成期按
// DESC_MIN 去重过，但这几条的描述完全一样、坐标又没进 DEDUP_R=1.5‰，于是留到了运行期。
//
// 判据必须三条同时成立，少一条就会并错：
//   1) 同一个任务（不同任务的点靠得近是真实的地形重叠，比如同一栋楼里两个任务）；
//   2) 同一个步骤号 i（不同步骤是「先做这个再做那个」，并了就丢掉一步）；
//   3) 距离 <= STEP_MERGE_R。
// STEP_MERGE_R 取 8‰：实测这四个并组最大跨度 5.8‰，而 12 个图里最近的两个「不同步骤」
// 点相距都远大于此；再放大到 10‰ 结果不变（仍是 604 → 600），说明 8‰ 已在平台区。
// 合并后坐标为组内平均，避免连锁吞点后整体漂到一侧。
const STEP_MERGE_R = 0.008;
function mergeNearSteps(rows) {
  const groups = [];
  for (const p of rows) {
    const i = String(p.i == null ? '' : p.i);
    let hit = null;
    for (const g of groups) {
      if (g.t !== p.t || g.i !== i) continue;
      if (Math.hypot(g.u - p.u, g.v - p.v) <= STEP_MERGE_R) { hit = g; break; }
    }
    if (!hit) { groups.push({ t: p.t, i: i, u: p.u, v: p.v, n: 1, pts: [p] }); continue; }
    hit.u = (hit.u * hit.n + p.u) / (hit.n + 1);
    hit.v = (hit.v * hit.n + p.v) / (hit.n + 1);
    hit.n += 1;
    hit.pts.push(p);
  }
  // 只有一个成员的组原样返回（保持对象引用，别处可能按引用比较）；
  // 合并过的组给一条虚拟点位，u/v 用平均后的坐标，其余字段沿用第一个。
  return groups.map(g => (g.n === 1 ? g.pts[0] : Object.assign({}, g.pts[0], { u: g.u, v: g.v })));
}

function renderDots(name, deferApply) {
  const svg = poiSvg[name];
  if (!svg) return;
  syncPoiBox();
  if (name === 'dolls' && !layerOn(name)) hideDollTip();
  if (!layerOn(name)) { svg.replaceChildren(); renderedDots[name] = undefined; return; }
  ensureLoaded(name);
  // key 里带上「显示已完成任务」的状态：切换那个开关时点位要整层重画，
  // 否则 key 没变会直接 return，界面上看不到任何变化。
  const key = mapID + '|' + floorKey + (layerOn('showdonepoi') ? '|d' : '');
  if (key === renderedDots[name]) return;
  if (name === 'dolls') hideDollTip();
  renderedDots[name] = key;
  let rows = poiRowsOf(name, mapID).filter(floorMatch);
  // 只画「自己接了的」任务点位。任务步骤层是按「全部任务」生成的，
  // 以前只剔已完成的，于是没接的任务也铺满地图 —— 用户没接「收视灵药」「赚点快钱」，
  // 图上却全是它们的点，还带着 PVP / PVE / PVP 赛季几个同名变体。
  // 现在以「已勾选」为准；勾了「显示已完成任务的点位」时再把做完的放回来回看。
  // selectedTasks / doneTasks 声明在下面（1042 行附近），但 renderDots 的所有调用点都在
  // fetch 回调和事件处理里 —— 那时整段脚本已经执行完，取到的是初始化好的 Set，不会踩 TDZ。
  if (name === 'tasksteps') {
    const showDone = layerOn('showdonepoi');
    rows = mergeNearSteps(rows.filter(p => selectedTasks.has(p.t) || (showDone && doneTasks.has(p.t))));
  }
  const ns = 'http://www.w3.org/2000/svg';
  const frag = document.createDocumentFragment();
  for (const p of rows) {
    if (name === 'yxpoi') { frag.append(yxNode(p, ns)); continue; }
    if (name === 'tasksteps') { continue; }   // 单独走下面合并逻辑
    const dot = document.createElementNS(ns, 'circle');
    dot.setAttribute('cx', (p.u * poiW).toFixed(1));
    dot.setAttribute('cy', (p.v * poiH).toFixed(1));
    if (name === 'spawns') dot.setAttribute('class', p.t || 'bot');
    const baseR = POI_R[name] || 3.4;
    dot.dataset.base = String(baseR);
    dot.setAttribute('r', (baseR * poiPer() / view.z).toFixed(3));
    dot.setAttribute('stroke-width', (1.2 * poiPer() / view.z).toFixed(3));
    if (name === 'dolls') {
      dot.__doll = p;
      dot.setAttribute('aria-label', p.t);
      frag.append(dot);
      continue;
    }
    const tip = document.createElementNS(ns, 'title');
    tip.textContent = (POI_LABEL[name] || (() => ''))(p.t);
    dot.append(tip);
    frag.append(dot);
  }
  if (name === 'tasksteps') {
    // 同一步在同一块区域的多个 zone、以及不同步骤落在同一格，都合成一个点，避免叠成一坨
    const buckets = new Map();
    for (const p of rows) {
      const k = p.u.toFixed(3) + ',' + p.v.toFixed(3);
      if (!buckets.has(k)) buckets.set(k, []);
      buckets.get(k).push(p);
    }
    // 同一任务在这张图上的点按 k 排序，相邻两点连一段线（k 是 gen-task-steps.py 排好的图内顺序）
    const byTask = new Map();
    for (const p of rows) {
      if (!byTask.has(p.t)) byTask.set(p.t, []);
      byTask.get(p.t).push(p);
    }
    // 圈里放任务首字。首字撞了才升到两个字；两个字还撞（如「化学品 - 4 / 化学品 - 5」）
    // 就退回单字，靠颜色和悬停卡片区分 —— 三四个字塞不进 19px 的圆。
    const heads = new Map();
    for (const tid of byTask.keys()) {
      const lb = ((stepNames[tid] || '?').trim().slice(0, 1)) || '?';
      if (!heads.has(lb)) heads.set(lb, []);
      heads.get(lb).push(tid);
    }
    stepLabels = new Map();
    for (const arr0 of heads.values()) {
      if (arr0.length === 1) { stepLabels.set(arr0[0], ((stepNames[arr0[0]] || '?').trim().slice(0, 1)) || '?'); continue; }
      const two = new Map();
      for (const tid of arr0) {
        const k2 = (stepNames[tid] || '?').trim().slice(0, 2);
        if (!two.has(k2)) two.set(k2, []);
        two.get(k2).push(tid);
      }
      for (const [k2, ids] of two) {
        for (const tid of ids) {
          stepLabels.set(tid, ids.length === 1 ? k2 : k2.slice(0, 1));
        }
      }
    }
    const colors = new Map();
    stepColors = new Map();
    stepRoutes = [];
    stepRouteInfo = new Map();
    let ci = 0;
    for (const [tid, arr] of byTask) {
      // 排序：楼层 → 步骤号。另一份来源的点没有 i（undefined），
      // 直接 a.i - b.i 会算出 NaN，整串顺序变成插入顺序 —— 用 || 0 兜住。
      arr.sort((a, b) => String(a.f || '').localeCompare(String(b.f || '')) || (a.i || 0) - (b.i || 0));
      colors.set(tid, stepTaskColor(ci++));
      stepColors.set(tid, colors.get(tid));
      stepRouteInfo.set(tid, arr);
      if (arr.length < 2) continue;
      for (let n = 1; n < arr.length; n++) {
        const a = arr[n - 1], b = arr[n];
        stepRoutes.push({t: tid, a: [a.u, a.v], b: [b.u, b.v]});
      }
    }
    // 先画线，再画点：点压在线上面，序号才看得清
    for (const r of stepRoutes) {
      const ln = document.createElementNS(ns, 'line');
      ln.setAttribute('x1', (r.a[0] * poiW).toFixed(1));
      ln.setAttribute('y1', (r.a[1] * poiH).toFixed(1));
      ln.setAttribute('x2', (r.b[0] * poiW).toFixed(1));
      ln.setAttribute('y2', (r.b[1] * poiH).toFixed(1));
      // 底图上本来就有成片的橙色细线（巡逻路线 / 区域边界），单靠颜色分不出哪条是悬停出来的。
      // 每条路线先铺一条深色衬线，再把任务色压在上面 —— 悬停时就是「深色描边的亮线」。
      const cs = document.createElementNS(ns, 'line');
      cs.setAttribute('x1', (r.a[0] * poiW).toFixed(1));
      cs.setAttribute('y1', (r.a[1] * poiH).toFixed(1));
      cs.setAttribute('x2', (r.b[0] * poiW).toFixed(1));
      cs.setAttribute('y2', (r.b[1] * poiH).toFixed(1));
      cs.setAttribute('class', 's-route-case');
      cs.dataset.t = r.t;
      cs.setAttribute('stroke-width', (2.2 * poiPer() / view.z).toFixed(3));
      frag.append(cs);
      ln.setAttribute('class', 's-route');
      ln.dataset.t = r.t;
      ln.style.stroke = colors.get(r.t);
      ln.setAttribute('stroke-width', (2.2 * poiPer() / view.z).toFixed(3));
      frag.append(ln);
      // 箭头放在每段的中点，指向下一步 —— 顺序靠它读
      const arw = document.createElementNS(ns, 'polygon');
      arw.setAttribute('class', 's-arrow');
      arw.dataset.t = r.t;
      arw.dataset.ax = (r.a[0] * poiW).toFixed(2);
      arw.dataset.ay = (r.a[1] * poiH).toFixed(2);
      arw.dataset.bx = (r.b[0] * poiW).toFixed(2);
      arw.dataset.by = (r.b[1] * poiH).toFixed(2);
      arw.style.fill = colors.get(r.t);
      placeArrow(arw, poiPer());
      frag.append(arw);
    }
    stepMarkers = [];
    for (const group of buckets.values()) {
      const node = stepNode(group, ns, colors);
      stepMarkers.push({ u: group[0].u, v: group[0].v, steps: group, node });
      frag.append(node);
    }
    stepHoverSig = '';
    stepPinned = new Set();
    litTasks = ' ';
    applyStepLight([]);
    if (stepTipEl && !dollHover) stepTipEl.hidden = true;
  }
  svg.replaceChildren(frag);
  if (name === 'yxpoi') { applyYxGroups(); updatePlaceLabels(); declutterPlaceLabels(true); }
  // 刚铺完的点是按「当前地图宽度」算的，重算一次保证屏幕像素一致。
  // deferApply=true 时交给调用方在整轮图层渲染结束后统一补一帧 —— 以前 9 个图层
  // 各调一次 applyView，每次都要遍历全图圆圈重算半径，等于把同一件事做 9~10 遍。
  if (!deferApply) applyView();
}
function countLayer(name) {
  if (name === 'extracts') return (extractData[mapID] || []).filter(pin => pin.image === floorImage).length;
  if (name === 'quests') return document.querySelector('#quests').childElementCount;
  if (name === 'doors') return (doorData[mapID] || []).filter(floorMatch).length;
  if (name === 'track') return track.filter(p => p.f === floorKey).length;
  let rows = poiRowsOf(name, mapID).filter(floorMatch);
  // 数字必须跟图上画出来的一致：这两层只画已接任务（勾了「显示已完成」时加上做完的），
  // 计数也照同一套规则筛，否则左边写 16 个、图上只有 7 个，看着像漏画了。
  if (name === 'tasksteps') {
    const showDone = layerOn('showdonepoi');
    rows = mergeNearSteps(rows.filter(p => selectedTasks.has(p.t) || (showDone && doneTasks.has(p.t))));
    // 还要再按「同一个位置」折一次：renderDots 里不同任务落在同一格会合成一个圈，
    // 这里不折就会 81 对 78 —— 数字比图上的圈多，看着还是漏画。
    const seen = new Set();
    for (const p of rows) seen.add(p.u.toFixed(3) + ',' + p.v.toFixed(3));
    return seen.size;
  }
  return rows.length;
}
function updateCounts() {
  for (const el of document.querySelectorAll('#layerbox .cnt')) {
    const name = el.dataset.count;
    const loaded = name === 'extracts' || name === 'quests' || name === 'doors' || name === 'track' ? true : !!poiData[name];
    const n = countLayer(name);
    el.textContent = loaded ? String(n) : '…';
  }
}
function renderSummary() {
  const box = document.querySelector('#raidsum');
  const info = mapInfo[mapID];
  if (!info) { box.hidden = true; box.replaceChildren(); return; }
  box.hidden = false;
  box.innerHTML = '';
  const parts = [];
  if (info.duration) parts.push('⏱ <b>' + info.duration + ' 分钟</b>');
  if (info.players) parts.push('👥 <b>' + info.players + ' 人</b>');
  if (info.enemies) parts.push('💀 <b>' + info.enemies + ' 类敌人</b>');
  // 位置新鲜度：截图是手动按的，超过 15 秒没新图就明确标出来，
  // 免得对着早就走过的坐标继续看路线。
  if (lastPosition) {
    const age = posAgeMs();
    const sec = Math.round(age / 1000);
    parts.push(posStale()
      ? '📍 <b class="stale">位置 ' + (sec >= 60 ? Math.floor(sec / 60) + ' 分 ' + (sec % 60) + ' 秒' : sec + ' 秒') + ' 未更新</b>'
      : '📍 <b>' + (sec < 2 ? '刚刚' : sec + ' 秒前') + '定位</b>');
  }
  box.innerHTML = parts.join('&nbsp;&nbsp;');
}
function renderAllLayers() {
  renderedKey = undefined;
  document.querySelector('#legends').hidden = !layerOn('spawns');
  renderExtracts();
  renderDoors();
  // deferApply：9 个点位层各自铺完 DOM 后不各调一次 applyView，循环结束统一补一帧。
  for (const name of Object.keys(poiFiles)) renderDots(name, true);
  applyView();
  renderQuestMarks();
  updateCounts();
  drawOverlay();
}
// 单个图层开关只重画被点的那一层。以前一律 renderAllLayers()：9 个点位层全部重建
// （每层几百个 SVG 节点 + 末尾一次 applyView），只是关掉「固定武器」也要重铺整张图。
// 图例 / 计数这些副作用依赖在这里单独补，别为了省事回到全量重画。
function renderLayer(name) {
  if (poiFiles[name]) {
    renderedDots[name] = undefined;
    renderDots(name);
  } else if (name === 'doors') {
    renderedDoorKey = undefined;
    renderDoors();
  } else if (name === 'extracts') {
    renderedKey = undefined;
    exitSig = '';
    renderExtracts();
  } else if (name === 'quests') {
    renderQuestMarks();
  } else if (name === 'track') {
    drawOverlay();
  }
  document.querySelector('#legends').hidden = !layerOn('spawns');
  updateCounts();
}
function persistLayers() {
  // 小地图（mini 模式）是同一份页面的第二个实例：写侧只留主页面一个作者，否则两边互相覆盖。
  if (MINI_MODE) return;
  clearTimeout(layerSave);
  layerSave = setTimeout(() => {
    fetch('layers', {method: 'POST', headers: {'Content-Type': 'application/json'},
      body: JSON.stringify(layerState)}).catch(() => {});
  }, 150);
}
const layerBoxes = [...document.querySelectorAll('#layerbox input')];
function syncLayerBoxes() {
  for (const box of layerBoxes) box.checked = layerOn(box.dataset.layer);
}
for (const box of layerBoxes) {
  box.checked = layerOn(box.dataset.layer);
  box.onchange = () => {
    const name = box.dataset.layer;
    layerState[name] = box.checked;
    persistLayers();
    if (name.startsWith('yx_')) applyYxGroups();
    else if (name === 'showdonepoi') refreshPoiLayers();
    else renderLayer(name);
    syncTarkovState();
  };
}
const layersAll = document.querySelector('#layersall');
if (layersAll) layersAll.onclick = () => {
  // 「全开/全关」只管图层开关，不管 showdonepoi（它是「要不要回看已做完的」，
  // 和其它图层的默认状态无关；把它算进来会让按钮永远停在「全关」）。
  const allBoxes = layerBoxes.filter(b => b.dataset.layer !== 'showdonepoi');
  const allOn = allBoxes.every(b => b.checked);
  for (const box of allBoxes) { box.checked = !allOn; layerState[box.dataset.layer] = !allOn; }
  layersAll.textContent = allOn ? '全开' : '全关';
  persistLayers();
  renderAllLayers();
  syncTarkovState();
};
function preloadAllPoiLayers() {
  for (const name of Object.keys(poiFiles)) ensureLoaded(name);
}
let layersInited = false;
async function initLayers() {
  if (layersInited) return;
  layersInited = true;
  let d = null;
  try {
    const r = await fetch('layers');
    if (r.ok) d = await r.json();
  } catch (err) {
    console.error('[layers] fetch layers failed:', err);
  }
  if (d) Object.assign(layerState, d);
  syncLayerBoxes();
  // 先预加载全部点位数据（含默认关闭的 spawns.json 等），再统一绘制并刷新计数。
  preloadAllPoiLayers();
  renderAllLayers();
  syncTarkovState();
}
let mapInfoInited = false;
async function initMapInfo() {
  if (mapInfoInited) return;
  mapInfoInited = true;
  let d = null;
  try {
    const r = await fetch('mapinfo.json');
    if (r.ok) d = await r.json();
  } catch (err) {
    console.error('[layers] fetch mapinfo.json failed:', err);
  }
  if (!d) return;
  mapInfo = d;
  renderSummary();
}
