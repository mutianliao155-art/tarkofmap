const statusLine = document.querySelector('#status');
const detail = document.querySelector('#detail');
const extracts = document.querySelector('#extracts');
const verEl = document.querySelector('#ver');

// ===== 版本号：从 /app-version 取，不写死在页面里 =====
// 页面是 embed 进 exe 的，但同一个 exe 可能被换成不同版本；写死就会出现「exe 是 1.0.1、
// 页脚还写 1.0.0」。exe 里 -X 注入的版本才是唯一真相，这里只负责显示。
async function loadVersion() {
  if (!verEl) return;
  try {
    const r = await fetch('app-version', {cache: 'no-store'});
    if (!r.ok) throw new Error('HTTP ' + r.status);
    const v = await r.json();
    verEl.textContent = v.line || ('v' + v.version);
    verEl.title = (v.name || '塔科夫本地地图') + ' ' + (v.line || '') + '\n点一下复制版本号';
  } catch (_) {
    // 取不到就保留 HTML 里的占位，不弹错——版本号显示失败不该挡住地图。
  }
}
// 点一下复制版本号。不用 await 等 clipboard：WebView2 里剪贴板写有可能一直不 resolve
// （焦点/权限），await 就把后面的提示卡死了。先给提示，复制在后台完成。
verEl?.addEventListener('click', () => {
  const text = verEl.textContent.trim();
  verEl.title = '已复制：' + text;
  try {
    navigator.clipboard.writeText(text).catch(() => {});
  } catch (_) {
    // 老内核没有 clipboard API：用隐藏 textarea + execCommand 兜底。
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.style.cssText = 'position:fixed;left:-9999px';
    document.body.appendChild(ta);
    ta.select();
    try { document.execCommand('copy'); } catch (_) {}
    ta.remove();
  }
});
loadVersion();

let extractData = {};
let mapID = '';
let lastPosition = null;
let floorImage = '';
let floorKey = '';
let renderedKey;
// ===== 本局阵营（PMC / Scav）：路线只挑本阵营能用的撤离点 =====
const SIDE_KEY = 'tarkovmap.side';
let raidSide = 'pmc';
try { if (localStorage.getItem(SIDE_KEY) === 'scav') raidSide = 'scav'; } catch (e) {}
// 服务端从日志读到的阵营（/position 的 Side 字段）：本局用户手动点过，就不再自动覆盖。
let sideAuto = '';
let sideManual = false;
let sideRaid = '';
function sideName(side) { return side === 'scav' ? 'Scav' : 'PMC'; }
function factionOf(pin) { const f = pin && pin.faction; return f === 'scav' || f === 'shared' ? f : 'pmc'; }
function exitUsable(pin) { if (pin && pin.skip) return false; const f = factionOf(pin); return f === 'shared' || f === raidSide; }
// ===== 条件判断：need 里有东西的（合作撤离、要卢布、要纸条、要开关）默认不当终点 =====
function exitNeedOf(pin) {
  const need = pin && pin.need;
  const list = typeof need === 'string' ? (need ? [need] : [])
    : (Array.isArray(need) ? need.filter(n => typeof n === 'string' && n) : []);
  // 数据里有些出口没写 need，但名字就写着「信号弹」：这种也要准备信号枪，按条件出口对待。
  const nm = (pin && pin.name) || '';
  if (/信号弹|信号枪/.test(nm) && !list.length) list.push('需要打信号弹（信号枪）才能撤离');
  return list;
}
function exitUncond(pin) { return exitNeedOf(pin).length === 0; }
// ===== 条件出口：勾一下表示「这局它的条件已经满足」，只在本局有效，换局清零 =====
const condOk = new Set();
let condRaid = '';
function condSatisfied(pin) { return exitUncond(pin) || condOk.has(pin.name); }
function toggleCond(pin) {
  if (exitUncond(pin)) return;
  if (condOk.has(pin.name)) condOk.delete(pin.name);
  else condOk.add(pin.name);
  renderedKey = undefined;
  renderExtracts();
  renderNearby();
  planRouteSoon(120);
}
// ===== 手动指定的撤离点：在地图上点一下出口就把它定为路线终点 =====
const PREF_KEY = 'tarkovmap.preferExit';
let preferExit = null;
try { const raw = JSON.parse(localStorage.getItem(PREF_KEY) || 'null'); if (raw && raw.name) preferExit = raw; } catch (e) { preferExit = null; }
function isPreferred(pin) { return !!(preferExit && preferExit.map === mapID && preferExit.name === pin.name); }
function preferExitOnFloor() {
  if (!preferExit || preferExit.map !== mapID) return null;
  const pins = (extractData[mapID] || []).filter(pin => pin.image === floorImage);
  const hit = pins.find(pin => pin.name === preferExit.name);
  return hit && exitUsable(hit) ? hit : null;
}
function setPreferExit(pin) {
  if (isPreferred(pin)) preferExit = null;
  else preferExit = { map: mapID, floor: floorImage, name: pin.name };
  try { localStorage.setItem(PREF_KEY, JSON.stringify(preferExit)); } catch (e) {}
  renderedKey = undefined;
  renderExtracts();
  renderNearby();
  planRouteSoon(120);
}
function renderExtracts() {
  if (!layerOn('extracts')) {
    extracts.replaceChildren();
    document.querySelector('#legend').hidden = true;
    renderedKey = undefined;
    return;
  }
  const key = mapID + '|' + floorImage;
  if (key === renderedKey) return;
  renderedKey = key;
  const pins = (extractData[mapID] || []).filter(pin => pin.image === floorImage);
  const legend = document.querySelector('#legend');
  legend.hidden = pins.length === 0;
  extracts.replaceChildren(...pins.map(pin => {
    const facet = pin.faction === 'scav' || pin.faction === 'shared' ? pin.faction : 'pmc';
    const label = document.createElement('span');
    label.className = 'exit ' + facet;
    const dot = document.createElement('i');
    dot.className = 'dot';
    label.append(dot, document.createTextNode(pin.name));
    const need = Array.isArray(pin.need) ? pin.need : [];
    label.title = (facet === 'shared' ? 'PMC 与 Scav 共用' : facet === 'scav' ? '仅 Scav 可用' : '仅 PMC 可用')
      + (need.length ? '\n' + need.join('\n') : '')
      + (need.length ? (condOk.has(pin.name) ? '\n✓ 本局已勾选：条件已满足' : '\n（条件没勾，路线不会把它当终点；在「最近的撤离点」里点「条件?」）') : '');
    if (!exitUncond(pin)) label.classList.add('cond');
    label.dataset.name = pin.name;
    label.dataset.faction = facet;
    if (need.length) label.dataset.need = JSON.stringify(need);
    if (pin.sw) label.dataset.sw = JSON.stringify(pin.sw);
    label.dataset.u = pin.u;
    label.dataset.v = pin.v;
    if (pin.skip) {
      label.classList.add('other');
      label.title += '\n（数据里标了「不走」，路线不会选它）';
    } else if (!exitUsable(pin)) {
      label.classList.add('other');
      label.title += '（本局' + sideName(raidSide) + '用不上）';
    }
    if (isPreferred(pin)) {
      label.classList.add('pref');
      label.title += '\n★ 已指定为路线终点（再点一次取消）';
    }
    label.onclick = () => setPreferExit(pin);
    label.style.left = (pin.u * 100) + '%';
    label.style.top = (pin.v * 100) + '%';
    label.style.transform = pin.u > .82 ? 'translate(-100%, -50%)' : pin.u < .18 ? 'translate(0, -50%)' : '';
    return label;
  }));
}
fetch('extracts.json').then(r => r.json()).then(data => {
  extractData = data;
  renderedKey = undefined;
  renderExtracts();
}).catch(() => {});
const layerState = {extracts: true, transits: true, doors: true, quests: true, track: true, loot: false, caches: true, switches: false, weapons: false, spawns: false, yxpoi: false, yxtask: true, tasksteps: true, yx_mark: true, yx_key: true, yx_doc: true, yx_boss: true, yx_side: true, yx_misc: true};
const doorsBox = document.querySelector('#doors');
const poiFiles = {loot: 'loot.json', caches: 'caches.json', spawns: 'spawns.json', switches: 'switches.json', weapons: 'weapons.json', transits: 'transits.json', yxpoi: 'yx-markers.json', yxtask: 'yx-taskpoints.json', tasksteps: 'task-steps.json'};
const poiSvg = {};
for (const name of Object.keys(poiFiles)) poiSvg[name] = document.querySelector('#' + name);
let doorData = {}, poiData = {}, mapInfo = {};
let stepNames = {};
let poiW = 100, poiH = 100;   // 点位 svg 现在跟底图同一个 viewBox（0 0 W H），不再用 0 0 100 100 硬拉
let poiBox = '0 0 100 100';
let poiDirty = false;
let stepMarkers = [];        // 任务步骤的每个标记：{u,v,steps,node}，悬停时按距离就近命中
let stepHoverSig = '';       // 当前卡片对应哪几个标记，没变就不重画（否则鼠标一动卡片就闪）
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
const POI_BOX_IDS = ['loot', 'caches', 'spawns', 'switches', 'weapons', 'transits', 'yxpoi', 'yxtask', 'tasksteps', 'quests', 'overlay', 'routesvg'];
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
function poiPer() {
  // 用地图元素自己的宽度，不是 #screen 的：竖图/长宽比不一时 #map 比 #screen 窄，
  // 用 #screen 算出来的点会随比例变大变小（储备站曾放大到 26px）。
  // 用布局宽度（clientWidth），不能用 getBoundingClientRect：后者已经把 view.z 的 transform 算进去了，
  // 再除一次 view.z 会让点随缩放倍数忽大忽小。
  const mw = mapEl.clientWidth || screenEl.clientWidth || 1;
  return poiW / mw;        // 1 屏幕像素 = 多少 viewBox 单位（view.z=1 时）
}
// 图层默认是开的（layerState 里没记录就当开）。少数几个例外记在这里：
// showdonepoi 是「回看用」的开关，默认必须是关的，否则已完成任务照样占地图。
const LAYER_DEFAULT_OFF = new Set(['showdonepoi']);
function layerOn(name) {
  if (LAYER_DEFAULT_OFF.has(name)) return layerState[name] === true;
  return layerState[name] !== false;
}
function ensureLoaded(name) {
  if (layerLoads[name]) return layerLoads[name];
  const file = name === 'doors' ? 'doors.json' : poiFiles[name];
  if (!file) return Promise.resolve();
  layerLoads[name] = fetch(file).then(r => r.ok ? r.json() : null).then(d => {
    if (!d) return;
    if (name === 'doors') doorData = d;
    else if (name === 'tasksteps') { stepNames = d.tasks || {}; poiData.tasksteps = d.maps || {}; }
    else poiData[name] = d;
    renderedDoorKey = undefined;
    renderedDots[name] = undefined;
    renderDoors();
    renderDots(name);
    updateCounts();
  }).catch(() => {});
  return layerLoads[name];
}
function floorMatch(p) {
  return !p.f || p.f === floorKey;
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
const POI_R = {loot: 3.2, caches: 5.0, spawns: 4.0, switches: 3.6, weapons: 3.6, transits: 4.4, yxpoi: 3.4, yxtask: 4.4, tasksteps: 6.4};   // 单位：屏幕像素（applyView 里按 poiPer() 换算成 viewBox 单位）
const YX_GROUPS = ['mark', 'key', 'doc', 'boss', 'side', 'misc'];
function yxGroupOn(g) { return layerState['yx_' + g] !== false; }
function applyYxGroups() {
  const svg = poiSvg.yxpoi;
  if (!svg) return;
  for (const g of YX_GROUPS) svg.classList.toggle('hide-' + g, !yxGroupOn(g));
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
  const dot = document.createElementNS(ns, 'circle');
  dot.setAttribute('cx', (p.u * poiW).toFixed(1));
  dot.setAttribute('cy', (p.v * poiH).toFixed(1));
  dot.setAttribute('class', 'g-' + g);
  const baseR = POI_R.yxpoi;
  dot.dataset.base = String(baseR);
  dot.setAttribute('r', (baseR * per / view.z).toFixed(3));
  dot.setAttribute('stroke-width', (1.2 * per / view.z).toFixed(3));
  const tip = document.createElementNS(ns, 'title');
  tip.textContent = (p.n || '未命名') + (p.c ? '（' + p.c + '）' : '') + (p.d ? '\n' + p.d : '');
  dot.append(tip);
  return dot;
}
const POI_LABEL = {spawns: t => ({pmc: 'PMC 出生点', scav: 'Scav 出生点', boss: 'BOSS / 守卫', bot: 'Bot'})[t] || '出生点',
  switches: t => '开关', weapons: t => '固定武器', transits: t => '转移点', loot: t => '', caches: t => ''};
// 滢汐任务模块的任务目标点：每个点挂着她那边的 taskId，鼠标停上去直接看任务名和目标说明。
function taskNode(p, ns) {
  const cat = p.k || '';
  const g = cat.indexOf('剧情') >= 0 ? 'story' : cat.indexOf('钥匙') >= 0 ? 'key' : 'quest';
  const per = poiPer();
  const tipText = (p.n || '任务目标') + (p.d ? '\n' + p.d : '') + (cat ? '\n' + cat : '');
  if (p.p && p.p.length > 2) {
    const poly = document.createElementNS(ns, 'polygon');
    poly.setAttribute('points', p.p.map(pt => (pt[0] * poiW).toFixed(1) + ',' + (pt[1] * poiH).toFixed(1)).join(' '));
    poly.setAttribute('class', 't-' + g);
    poly.setAttribute('stroke-width', (1.4 * per / view.z).toFixed(3));
    const tip = document.createElementNS(ns, 'title');
    tip.textContent = tipText;
    poly.append(tip);
    return poly;
  }
  const dot = document.createElementNS(ns, 'circle');
  dot.setAttribute('cx', (p.u * poiW).toFixed(1));
  dot.setAttribute('cy', (p.v * poiH).toFixed(1));
  dot.setAttribute('class', 't-' + g);
  const baseR = POI_R.yxtask;
  dot.dataset.base = String(baseR);
  dot.setAttribute('r', (baseR * per / view.z).toFixed(3));
  dot.setAttribute('stroke-width', (1.2 * per / view.z).toFixed(3));
  const tip = document.createElementNS(ns, 'title');
  tip.textContent = tipText;
  dot.append(tip);
  return dot;
}
// 任务步骤点位（我们自己的 tasks.json：每条 objective 的 zone 是一块区域，c 是它的中心点）。
// 鼠标停上去：任务名 / 第几步：这一步要做什么 / 可选标记 + 动作类型。
const STEP_TY = {visit: '前往', shoot: '射击', findItem: '找物品', giveItem: '交付', plantItem: '放置', findQuestItem: '找任务物品', giveQuestItem: '交付任务物品', extract: '撤离', mark: '标记', buildWeapon: '改装', sellItem: '出售', skill: '技能', useItem: '使用', traderLevel: '商人等级', dogtags: '狗牌', killBot: '击杀'};
function stepTip(p) {
  const lines = [];
  const name = stepNames[p.t];
  if (name) lines.push(name);
  lines.push('第 ' + p.i + ' 步' + (p.d ? '：' + p.d : ''));
  const extra = [];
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

function renderDots(name) {
  const svg = poiSvg[name];
  if (!svg) return;
  syncPoiBox();
  if (!layerOn(name)) { svg.replaceChildren(); renderedDots[name] = undefined; return; }
  ensureLoaded(name);
  // key 里带上「显示已完成任务」的状态：切换那个开关时点位要整层重画，
  // 否则 key 没变会直接 return，界面上看不到任何变化。
  const key = mapID + '|' + floorKey + (layerOn('showdonepoi') ? '|d' : '');
  if (key === renderedDots[name]) return;
  renderedDots[name] = key;
  let rows = ((poiData[name] || {})[mapID] || []).filter(floorMatch);
  // 已完成的任务不再画点：这两层（任务步骤 / 滢汐任务点）是按「全部任务」生成的，
  // 不筛的话做完的任务会一直留在图上，看着像没做。需要回看时勾「显示已完成任务的点位」。
  // doneTasks 声明在下面（1042 行附近），但 renderDots 的所有调用点都在 fetch 回调和
  // 事件处理里 —— 那时整段脚本已经执行完，取到的是初始化好的 Set，不会踩 TDZ。
  if (!layerOn('showdonepoi')) {
    if (name === 'tasksteps') rows = rows.filter(p => !doneTasks.has(p.t));
    else if (name === 'yxtask') rows = rows.filter(p => !doneTasks.has(p.task));
  }
  const ns = 'http://www.w3.org/2000/svg';
  const frag = document.createDocumentFragment();
  for (const p of rows) {
    if (name === 'yxpoi') { frag.append(yxNode(p, ns)); continue; }
    if (name === 'yxtask') { frag.append(taskNode(p, ns)); continue; }
    if (name === 'tasksteps') { continue; }   // 单独走下面合并逻辑
    const dot = document.createElementNS(ns, 'circle');
    dot.setAttribute('cx', (p.u * poiW).toFixed(1));
    dot.setAttribute('cy', (p.v * poiH).toFixed(1));
    if (name === 'spawns') dot.setAttribute('class', p.t || 'bot');
    const baseR = POI_R[name] || 3.4;
    dot.dataset.base = String(baseR);
    dot.setAttribute('r', (baseR * poiPer() / view.z).toFixed(3));
    dot.setAttribute('stroke-width', (1.2 * poiPer() / view.z).toFixed(3));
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
      arr.sort((a, b) => (a.k || 0) - (b.k || 0) || a.i - b.i);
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
    if (stepTipEl) stepTipEl.hidden = true;
  }
  svg.replaceChildren(frag);
  if (name === 'yxpoi') applyYxGroups();
  applyView();   // 刚铺完的点是按「当前地图宽度」算的，重算一次保证屏幕像素一致
}
function countLayer(name) {
  if (name === 'extracts') return (extractData[mapID] || []).filter(pin => pin.image === floorImage).length;
  if (name === 'quests') return document.querySelectorAll('#questPins .qpin').length;
  if (name === 'doors') return (doorData[mapID] || []).filter(floorMatch).length;
  if (name === 'track') return track.filter(p => p.f === floorKey).length;
  let rows = (poiData[name] && poiData[name][mapID] || []).filter(floorMatch);
  // 数字必须跟图上画出来的一致：这两层默认剔掉已完成任务，计数就得剔。
  // 否则左边写 16 个、图上只有 7 个，看着像漏画了。
  if (!layerOn('showdonepoi')) {
    if (name === 'tasksteps') rows = rows.filter(p => !doneTasks.has(p.t));
    else if (name === 'yxtask') rows = rows.filter(p => !doneTasks.has(p.task));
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
  box.innerHTML = parts.join('&nbsp;&nbsp;');
}
function renderAllLayers() {
  renderedKey = undefined;
  document.querySelector('#legends').hidden = !layerOn('spawns');
  renderExtracts();
  renderDoors();
  for (const name of Object.keys(poiFiles)) renderDots(name);
  renderQuestMarks();
  updateCounts();
  drawOverlay();
}
function persistLayers() {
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
    layerState[box.dataset.layer] = box.checked;
    persistLayers();
    if (box.dataset.layer.startsWith('yx_')) applyYxGroups();
    else if (box.dataset.layer === 'showdonepoi') refreshPoiLayers();
    else renderAllLayers();
  };
}
const layersAll = document.querySelector('#layersall');
layersAll.onclick = () => {
  // 「全开/全关」只管图层开关，不管 showdonepoi（它是「要不要回看已做完的」，
  // 和其它图层的默认状态无关；把它算进来会让按钮永远停在「全关」）。
  const allBoxes = layerBoxes.filter(b => b.dataset.layer !== 'showdonepoi');
  const allOn = allBoxes.every(b => b.checked);
  for (const box of allBoxes) { box.checked = !allOn; layerState[box.dataset.layer] = !allOn; }
  layersAll.textContent = allOn ? '全开' : '全关';
  persistLayers();
  renderAllLayers();
};
fetch('layers').then(r => r.ok ? r.json() : null).then(d => {
  if (!d) return;
  Object.assign(layerState, d);
  syncLayerBoxes();
  renderAllLayers();
  for (const name of Object.keys(poiFiles)) ensureLoaded(name);
}).catch(() => {});
fetch('mapinfo.json').then(r => r.ok ? r.json() : null).then(d => {
  if (!d) return;
  mapInfo = d;
  renderSummary();
}).catch(() => {});
const image = document.querySelector('img');
const mapsvg = document.querySelector('#mapsvg');
const svgCache = new Map();
function floorKeyOf(f) { return (f.Image || '') + (f.Group ? '#' + f.Group : ''); }
// 任务区块自带的楼层号（数据更新时按点位高度算好）；老数据没有 floor 就退回按底图文件判断。
function zoneFloorKey(z) { return z.floor || z.image; }
function zoneOnFloor(z) { return zoneFloorKey(z) === floorKey; }
function floorName(key) {
  const f = ((currentMapObj && currentMapObj.Floors) || []).find(x => floorKeyOf(x) === key);
  return f ? (f.Name || '别的楼层') : '别的楼层';
}
// 底图文件：优先用当前楼层自己的 Svg（实验室、破冰船这种一层一个文件的），否则地图级 Svg，最后才是 Image。
function floorOf(map) {
  return ((map && map.Floors) || []).find(f => floorKeyOf(f) === floorKey) || null;
}
function baseSrcOf(map) {
  if (!map) return '';
  const f = floorOf(map);
  return (f && f.Svg) || map.Svg || map.Image || '';
}
// 同一张矢量图里按楼层分组画的图（工厂的 地下/地面/二楼/三楼）只显示当前那层，
// 其余分组隐藏；不是楼层分组的（连接件、楼梯口之类）始终显示。
function setSvgGroups(map) {
  const node = mapsvg.firstElementChild;
  if (!node || node.nodeName.toLowerCase() !== 'svg') return;
  const cur = floorOf(map);
  // 每层一个文件的图（实验室/迷宫）不需要按分组切层；破冰船是一张图里按甲板分组，仍要切。
  if (cur && cur.Svg && !cur.SvgGroup) return;
  const groups = ((map && map.Floors) || []).filter(f => f.SvgGroup || f.Group);
  if (!groups.length) return;
  for (const g of node.querySelectorAll('g[id]')) {
    const f = groups.find(x => (x.SvgGroup || x.Group) === g.id);
    if (!f) continue;
    g.style.display = floorKeyOf(f) === floorKey ? '' : 'none';
  }
}
async function showBase(map) {
  const src = baseSrcOf(map);
  if (/\.svg$/i.test(src)) {
    image.hidden = true;
    let node = svgCache.get(src);
    if (!node) {
      try {
        const response = await fetch(src);
        if (!response.ok) throw new Error('HTTP ' + response.status);
        const doc = new DOMParser().parseFromString(await response.text(), 'image/svg+xml');
        node = doc.documentElement;
        if (!node || node.nodeName.toLowerCase() !== 'svg') throw new Error('bad svg');
        node.removeAttribute('width');
        node.removeAttribute('height');
        svgCache.set(src, node);
      } catch {
        image.hidden = false;
        if (image.getAttribute('src') !== src) image.src = src;
        return;
      }
    }
    if (baseSrcOf(map) !== src) return;
    if (mapsvg.firstElementChild !== node) {
      mapsvg.textContent = '';
      mapsvg.append(node);
    }
    mapsvg.hidden = false;
    setSvgGroups(map);
  } else {
    mapsvg.hidden = true;
    image.hidden = !src;
    if (src && image.getAttribute('src') !== src) image.src = src;
  }
}
const title = document.querySelector('h1');
const marker = document.querySelector('#marker');
const screenEl = document.querySelector('#screen');
const mapEl = document.querySelector('#map');
const view = {x: 0, y: 0, z: 1};
let lastViewMap = null;
const ZMIN = 1, ZMAX = 12;
function applyView() {
  syncPoiBox();
  if (poiDirty) {
    poiDirty = false;
    renderedDoorKey = undefined;
    for (const k of Object.keys(renderedDots)) renderedDots[k] = undefined;
    for (const name of Object.keys(poiFiles)) renderDots(name);
    return;   // renderDots 末尾会再调一次 applyView
  }
  mapEl.style.transform = `translate(${view.x}px, ${view.y}px) scale(${view.z})`;
  mapEl.style.setProperty('--inv', String(1 / view.z));
  const per = poiPer();
  for (const c of document.querySelectorAll('#loot circle, #caches circle, #spawns circle, #switches circle, #weapons circle, #transits circle, #yxpoi circle, #yxtask circle, #tasksteps circle')) {
    const base = Number(c.dataset.base);
    if (!base) continue;
    c.setAttribute('r', (base * per / view.z).toFixed(3));
    c.setAttribute('stroke-width', (1.2 * per / view.z).toFixed(3));
  }
  for (const t of document.querySelectorAll('#tasksteps .s-num')) {
    const base = Number(t.dataset.base) || 9.2;
    t.setAttribute('font-size', (base * per).toFixed(3));
    const tx = t.getAttribute('x'), ty = t.getAttribute('y');
    t.setAttribute('transform', 'translate(' + tx + ' ' + ty + ') scale(' + (1 / view.z).toFixed(4) + ') translate(' + (-tx) + ' ' + (-ty) + ')');
  }
  for (const a of document.querySelectorAll('#yxpoi polygon, #yxtask polygon, #tasksteps polygon')) {
    a.setAttribute('stroke-width', (1.4 * per / view.z).toFixed(3));
  }
  for (const ln of document.querySelectorAll('#tasksteps line.s-route')) {
    ln.setAttribute('stroke-width', (2.2 * per / view.z).toFixed(3));
  }
  for (const cs of document.querySelectorAll('#tasksteps line.s-route-case')) {
    cs.setAttribute('stroke-width', (4.8 * per / view.z).toFixed(3));
  }
  for (const aw of document.querySelectorAll('#tasksteps polygon.s-arrow')) placeArrow(aw, per);
}
function clampView() {
  const w = screenEl.clientWidth || 1, h = screenEl.clientHeight || 1;
  view.x = Math.min(0, Math.max(w * (1 - view.z), view.x));
  view.y = Math.min(0, Math.max(h * (1 - view.z), view.y));
}
function zoomAt(cx, cy, factor) {
  const nz = Math.min(ZMAX, Math.max(ZMIN, view.z * factor));
  if (Math.abs(nz - view.z) < 1e-4) return;
  view.x = cx - (cx - view.x) * (nz / view.z);
  view.y = cy - (cy - view.y) * (nz / view.z);
  view.z = nz;
  clampView();
  applyView();
}
function resetView() {
  view.x = 0; view.y = 0; view.z = 1;
  applyView();
}
if (typeof ResizeObserver === 'function') {
  let lastW = 0, lastH = 0;
  new ResizeObserver(() => {
    const w = mapEl.clientWidth, h = mapEl.clientHeight;
    if (w === lastW && h === lastH) return;
    lastW = w; lastH = h;
    applyView();
  }).observe(mapEl);
}
screenEl.addEventListener('wheel', e => {
  if (e.target.closest('#floorbar')) return;
  hideExitTip();
  e.preventDefault();
  const r = screenEl.getBoundingClientRect();
  zoomAt(e.clientX - r.left, e.clientY - r.top, Math.exp(-e.deltaY * 0.0016));
}, {passive: false});
screenEl.addEventListener('dblclick', e => {
  if (e.target.closest('#zoombar, #floorbar')) return;
  const r = screenEl.getBoundingClientRect();
  zoomAt(e.clientX - r.left, e.clientY - r.top, view.z > 1.6 ? 1 / view.z : 2);
});
const pointers = new Map();
let pinch = null;
screenEl.addEventListener('pointerdown', e => {
  if (e.target.closest('#zoombar, #floorbar')) return;
  hideExitTip();
  if (e.pointerType === 'mouse' && e.button !== 0) return;
  try { screenEl.setPointerCapture(e.pointerId); } catch {}
  pointers.set(e.pointerId, {x: e.clientX, y: e.clientY});
  dragMoved = false;
  screenEl.classList.add('dragging');
  if (pointers.size === 2) {
    const [a, b] = [...pointers.values()];
    pinch = {d0: Math.hypot(a.x - b.x, a.y - b.y) || 1, mx: (a.x + b.x) / 2, my: (a.y + b.y) / 2, x0: view.x, y0: view.y, z0: view.z};
  }
});
screenEl.addEventListener('pointermove', e => {
  const pt = pointers.get(e.pointerId);
  if (!pt) return;
  const dx = e.clientX - pt.x, dy = e.clientY - pt.y;
  if (Math.abs(dx) + Math.abs(dy) > 3) dragMoved = true;
  pt.x = e.clientX; pt.y = e.clientY;
  const r = screenEl.getBoundingClientRect();
  if (pointers.size === 2 && pinch) {
    const [a, b] = [...pointers.values()];
    const d = Math.hypot(a.x - b.x, a.y - b.y);
    const nz = Math.min(ZMAX, Math.max(ZMIN, pinch.z0 * d / pinch.d0));
    const mx = (a.x + b.x) / 2 - r.left, my = (a.y + b.y) / 2 - r.top;
    view.z = nz;
    view.x = mx - (pinch.mx - r.left - pinch.x0) * (nz / pinch.z0);
    view.y = my - (pinch.my - r.top - pinch.y0) * (nz / pinch.z0);
  } else if (pointers.size === 1) {
    view.x += dx; view.y += dy;
  } else return;
  clampView();
  applyView();
});
function endPointer(e) {
  pointers.delete(e.pointerId);
  if (pointers.size < 2) pinch = null;
  if (!pointers.size) screenEl.classList.remove('dragging');
}
screenEl.addEventListener('pointerup', endPointer);
screenEl.addEventListener('pointercancel', endPointer);
screenEl.addEventListener('lostpointercapture', endPointer);
document.querySelector('#zoombar').addEventListener('click', e => {
  const b = e.target.closest('button');
  if (!b) return;
  const cx = screenEl.clientWidth / 2, cy = screenEl.clientHeight / 2;
  if (b.dataset.zoom === 'in') zoomAt(cx, cy, 1.4);
  else if (b.dataset.zoom === 'out') zoomAt(cx, cy, 1 / 1.4);
  else resetView();
});
const keysBox = document.querySelector('#keys');
const keyList = document.querySelector('#keylist');
let allKeys = null;
function renderKeys() {
  if (!allKeys) return;
  const entry = allKeys[mapID] || [];
  keyList.textContent = '';
  for (const item of entry) {
    const li = document.createElement('li');
    li.textContent = item;
    keyList.append(li);
  }
  keysBox.hidden = entry.length === 0;
}
fetch('keys.json').then(r => r.ok ? r.json() : null).then(d => { allKeys = d; renderKeys(); renderGear(); }).catch(() => {});
const updateBox = document.querySelector('#dataupdate');
const updateBtn = document.querySelector('#updatedata');
const updateLine = document.querySelector('#updatestatus');

// 自动截图：开关与间隔存 autoshot.json，由后台循环按需发 PrintScreen。
const asEnabled = document.querySelector('#asEnabled');
const asFollow = document.querySelector('#asFollow');
const asSeconds = document.querySelector('#asSeconds');
const asLine = document.querySelector('#asstatus');
let asNote = {text: '', until: 0};
function asNoteSet(text, ms) {
  asNote = {text, until: Date.now() + (ms || 6000)};
  asLine.textContent = text;
}
function asPaint(s) {
  if (Date.now() < asNote.until) {
    asLine.textContent = asNote.text;
    return;
  }
  asEnabled.checked = !!s.enabled;
  asFollow.checked = s.follow !== false;
  asSeconds.value = String(s.seconds);
  const bits = [s.enabled ? '已启用' : '已关闭'];
  if (s.enabled && s.follow) {
    bits.push(s.armed ? '已接管' : '等你在局内手动截一张');
    if (s.armed) bits.push('连续无坐标 ' + (s.misses || 0) + '/3');
  }
  if (s.shots) bits.push('已发 ' + s.shots + ' 次');
  if (s.last) bits.push('最近 ' + s.last);
  if (s.key) bits.push('按键 ' + s.key);
  bits.push(s.inRaid ? '局内' : '不在局内');
  bits.push(s.game ? '游戏在前台' : '游戏不在前台');
  if (s.lastFile) bits.push('最新截图 ' + s.lastFile.slice(0, 19));
  if (s.enabled && s.follow && !s.armed) {
    bits.push(s.inRaid ? '切到游戏里按一次截图键就开始' : '进局后按一次截图键就开始');
  } else if (s.enabled && s.follow && s.armed && !s.game) {
    bits.push('切回游戏后按间隔继续');
  } else if (s.enabled && !s.follow && !s.inRaid) {
    bits.push('不在局内，暂不发');
  } else if (s.enabled && !s.follow && s.inRaid && !s.game) {
    bits.push('切回游戏后开始发');
  }
  if (s.note) bits.push(s.note);
  asLine.textContent = bits.join(' · ');
}
async function asLoad() {
  try {
    const r = await fetch('autoshot');
    if (r.ok) asPaint(await r.json());
  } catch (e) { /* 轮询失败下次再试 */ }
}
async function asSave() {
  try {
    const r = await fetch('autoshot', {method: 'POST', headers: {'Content-Type': 'application/json'}, body: JSON.stringify({enabled: asEnabled.checked, seconds: Number(asSeconds.value), follow: asFollow.checked})});
    if (!r.ok) {
      alert('保存失败：' + r.status);
      return;
    }
  } catch (e) {
    alert('保存失败：' + e);
  }
  asLoad();
}
document.querySelector('#asTest').onclick = async () => {
  try {
    const r = await fetch('autoshot/test', {method: 'POST'});
    const data = r.ok ? await r.json() : {ok: false, reason: 'HTTP ' + r.status};
    asNoteSet(data.ok ? '已发送一次截图，切回游戏看是否有新截图生成' : '没有发送：' + (data.reason || '未知原因'));
  } catch (e) {
    asNoteSet('没有发送：' + e);
  }
};
document.querySelector('#openshots').onclick = async () => {
  try {
    const r = await fetch('open-screenshots', {method: 'POST'});
    asNoteSet(r.ok ? '已在资源管理器里打开截图目录' : '打不开：HTTP ' + r.status);
  } catch (e) {
    asNoteSet('打不开：' + e);
  }
};
asEnabled.onchange = asSave;
asFollow.onchange = asSave;
asSeconds.onchange = asSave;
asLoad();
setInterval(() => { if (!document.hidden) asLoad(); }, 2000);

// 截图清理：只删本程序按出来的自动截图（shotmarks.json 记的按键时间点），手动截图不动。
const scEnabled = document.querySelector('#scEnabled');
const scKeep = document.querySelector('#scKeep');
const scLine = document.querySelector('#scstatus');
let scNote = {text: '', until: 0};
function scNoteSet(text, ms) {
  scNote = {text, until: Date.now() + (ms || 6000)};
  scLine.textContent = text;
}
function fmtBytes(n) {
  n = n || 0;
  if (n >= 1 << 30) return (n / (1 << 30)).toFixed(1) + ' GB';
  if (n >= 1 << 20) return (n / (1 << 20)).toFixed(1) + ' MB';
  if (n >= 1024) return Math.round(n / 1024) + ' KB';
  return n + ' B';
}
function scPaint(s) {
  if (Date.now() < scNote.until) {
    scLine.textContent = scNote.text;
    return;
  }
  scEnabled.checked = !!s.enabled;
  if (s.keep) {
    const want = String(s.keep);
    if (!Array.from(scKeep.options).some(o => o.value === want)) {
      scKeep.insertAdjacentHTML('beforeend', '<option value="' + want + '">' + want + ' 张</option>');
    }
    scKeep.value = want;
  }
  const bits = [s.enabled ? '自动清理开' : '自动清理关'];
  bits.push('文件夹里 ' + (s.total || 0) + ' 张');
  bits.push('其中自动 ' + (s.auto || 0) + ' 张');
  bits.push('保留最近 ' + s.keep + ' 张');
  if (s.deleted) bits.push('已删 ' + s.deleted + ' 张 / ' + fmtBytes(s.freed));
  if (s.last) bits.push('最近一次 ' + s.last);
  if (s.error) bits.push(s.error);
  scLine.textContent = bits.join(' · ');
}
async function scLoad() {
  try {
    const r = await fetch('shotclean');
    if (r.ok) scPaint(await r.json());
  } catch (e) { /* 轮询失败下次再试 */ }
}
async function scSave() {
  try {
    const r = await fetch('shotclean', {method: 'POST', headers: {'Content-Type': 'application/json'}, body: JSON.stringify({enabled: scEnabled.checked, keep: Number(scKeep.value)})});
    if (!r.ok) {
      alert('保存失败：' + r.status);
      return;
    }
  } catch (e) {
    alert('保存失败：' + e);
  }
  scLoad();
}
document.querySelector('#scRun').onclick = async () => {
  try {
    const r = await fetch('shotclean/run', {method: 'POST'});
    if (!r.ok) {
      scNoteSet('清理失败：HTTP ' + r.status);
      return;
    }
    const d = await r.json();
    scNoteSet(d.deleted ? ('删了 ' + d.deleted + ' 张，释放 ' + fmtBytes(d.freed)) : '没有可删的（自动截图还没超过保留张数）', 8000);
    scPaint(d);
  } catch (e) {
    scNoteSet('清理失败：' + e);
  }
};
scEnabled.onchange = scSave;
scKeep.onchange = scSave;
scLoad();
setInterval(() => { if (!document.hidden) scLoad(); }, 4000);
let updateTimer = null;
function updatePaint(s) {
  if (!s) return;
  if (s.running) {
    updateBtn.disabled = true;
    updateLine.textContent = ['正在更新：' + (s.step || '准备中'), ...(s.msgs || [])].join('\n');
    updateLine.style.whiteSpace = 'pre-line';
  } else if (s.error) {
    updateBtn.disabled = false;
    updateLine.textContent = '更新失败：' + s.error;
  } else if (s.done) {
    updateBtn.disabled = true;
    updateLine.textContent = ['更新完成（' + (s.updated || '') + '），页面即将刷新', ...(s.msgs || [])].join('\n');
    clearTimeout(updateTimer);
    updateTimer = setTimeout(() => location.reload(), 1200);
  }
}
function pollUpdate() {
  fetch('update-status', {cache:'no-store'}).then(r => r.ok ? r.json() : null).then(s => {
    if (!s) { updateBtn.disabled = false; return; }
    updatePaint(s);
    if (s.running) updateTimer = setTimeout(pollUpdate, 800);
    else if (!s.done) updateBtn.disabled = false;
  }).catch(() => { updateTimer = setTimeout(pollUpdate, 1500); });
}
updateBtn.onclick = () => {
  updateBtn.disabled = true;
  updateLine.textContent = '正在更新：连接 tarkov.dev…';
  fetch('update-data', {method:'POST'})
    .then(r => {
      if (r.status === 409) { updateLine.textContent = '已经有一个更新在跑了，等一下。'; updateBtn.disabled = false; return; }
      if (!r.ok) throw new Error('HTTP ' + r.status);
      pollUpdate();
    })
    .catch(e => { updateBtn.disabled = false; updateLine.textContent = '更新失败：' + e.message; });
};
fetch('update-status', {cache:'no-store'}).then(r => r.ok ? r.json() : null).then(s => {
  if (s && s.running) { updatePaint(s); pollUpdate(); }
}).catch(() => {});
const tasksBox = document.querySelector('#tasks');
const taskList = document.querySelector('#tasklist');
const questsSvg = document.querySelector('#quests');
const questPins = document.querySelector('#questPins');
const TASK_COLORS = ['#63e6be','#ffd166','#ff8fab','#74c0fc','#c0eb75','#ffa94d','#e599f7','#66d9e8','#f783ac','#b197fc'];
let allTasks = [], selectedTasks = new Set(), doneTasks = new Set(), expandedTasks = new Set(),
    taskIndex = new Map(), prereqNames = new Map(), taskSecOpen = {locked: false, done: false},
    tasksReady = false, taskSig = '', saveTimer, savingNow = false;
function mapTaskList() {
  return allTasks.filter(task => (task.maps || []).includes(mapID) || task.objectives.some(o => o.zones.some(z => z.map === mapID)));
}
function taskObjectives(task) {
  return task.objectives
    .map(o => ({desc: o.desc, zones: o.zones.filter(z => z.map === mapID), empty: o.zones.length === 0}))
    .filter(o => o.zones.length || o.empty);
}
function taskZones(task) {
  return task.objectives.flatMap(o => o.zones.filter(z => z.map === mapID));
}
function taskColor(task) {
  const list = mapTaskList();
  const index = list.findIndex(t => t.id === task.id);
  return TASK_COLORS[Math.max(0, index) % TASK_COLORS.length];
}
function taskNumber(task) {
  return String(mapTaskList().findIndex(t => t.id === task.id) + 1);
}
function hasPlace(task) {
  // 有地图归属，或者目标里带坐标，才算「游戏里知道去哪儿做」。
  return (task.maps || []).length > 0 || (task.objectives || []).some(o => (o.zones || []).length > 0);
}
// 新版本任务 tarkov.dev 还没补坐标，地图上没点位；但游戏里确实能看到它们，
// 所以清单里也要出现，不能让「清单没有」被误当成「任务不存在」。
function unplacedTasks() { return allTasks.filter(t => !hasPlace(t)); }
function updateTaskMeta() {
  const items = mapID ? mapTaskList().concat(unplacedTasks()) : [];
  const chosen = items.filter(task => selectedTasks.has(task.id)).length;
  const finished = items.filter(task => doneTasks.has(task.id)).length;
  document.querySelector('#taskmeta').textContent = (finished ? '已完成 ' + finished + ' · ' : '') + (chosen ? chosen + ' / ' + items.length + ' 进行中' : items.length + ' 个任务');
  document.querySelector('#taskclear').hidden = chosen === 0;
}
function persistTasks() {
  clearTimeout(saveTimer);
  saveTimer = setTimeout(() => {
    // 必须归零：这个变量留着上一次的定时器 id 就永远为真，
    // 轮询那边会一直以为「还有一次保存没发出去」，界面从此不再自动更新。
    saveTimer = 0;
    savingNow = true;
    const payload = {ids: [...selectedTasks], done: [...doneTasks]};
    // 剧情章节进度只在拿到服务端状态之后才发，免得把别的窗口存的进度清掉。
    if (taskStateReady) { payload.story = [...storyActive]; payload.storyDone = [...storyDone]; }
    fetch('tasks-selected', {method: 'POST', headers: {'Content-Type': 'application/json'},
      body: JSON.stringify(payload)})
      .then(r => r.ok ? r.json() : null)
      .then(applyServerPrereqs)
      .then(() => { savingNow = false; })
      .catch(() => { savingNow = false; });
  }, 150);
}
// 服务端保存时会再按前置链补一次完成（手机端、旧页面走的是同一条保存路径，
// 它们不会自己补），这里把多出来的完成并进界面，不然下次保存会把它们覆盖掉。
function applyServerPrereqs(res) {
  if (!res || !res.added || !res.added.length) return;
  let changed = false;
  for (const id of res.added) {
    if (!doneTasks.has(id)) { doneTasks.add(id); changed = true; }
    if (selectedTasks.delete(id)) changed = true;
  }
  if (!changed) return;
  // 这批已经写进文件了，只同步界面，不再回写一次。
  taskSig = '';
  renderTasks();
  routeTickSoon();
  if (cardTaskId && !taskCard.hidden) {
    const task = taskIndex.get(cardTaskId);
    if (task) openTaskCard(task);
  }
}
function indexTasks() {
  taskIndex = new Map(allTasks.map(t => [t.id, t]));
  prereqNames = new Map();
  for (const t of allTasks) for (const p of t.prereq || []) if (!prereqNames.has(p.id)) prereqNames.set(p.id, p.name);
}
function nameOfTask(id) {
  const t = taskIndex.get(id);
  return t ? t.name : (prereqNames.get(id) || id);
}
function prereqsOf(task) { return task.prereq || []; }
function isLocked(task) { return prereqsOf(task).some(p => !doneTasks.has(p.id)); }
function taskStatus(task) {
  if (doneTasks.has(task.id)) return 'done';
  if (isLocked(task)) return 'locked';
  if (selectedTasks.has(task.id)) return 'active';
  return 'ready';
}
function ancestorChain(task, limit) {
  const out = [], seen = new Set([task.id]);
  const walk = (t, depth) => {
    for (const p of prereqsOf(t)) {
      if (seen.has(p.id) || out.length >= limit) continue;
      seen.add(p.id);
      out.push({id: p.id, name: nameOfTask(p.id), depth, done: doneTasks.has(p.id)});
      const parent = taskIndex.get(p.id);
      if (parent) walk(parent, depth + 1);
    }
  };
  walk(task, 0);
  return out;
}
function finishPrereqs(task) {
  const stack = [task];
  while (stack.length) {
    const t = stack.pop();
    for (const p of prereqsOf(t)) {
      if (doneTasks.has(p.id)) continue;
      doneTasks.add(p.id);
      selectedTasks.delete(p.id);
      const parent = taskIndex.get(p.id);
      if (parent) stack.push(parent);
    }
  }
}
// 任务进度变了以后，点位层要跟着重画：已完成的任务直接从图上撤掉。
// 只重画 poi 层，不整块 renderAllLayers（撤离点/门那些和进度无关，没必要重算）。
function refreshPoiLayers() {
  // 只有这两层会按完成状态筛点，别把 loot / spawns 那些几百个点也重算一遍。
  for (const name of ['tasksteps', 'yxtask']) {
    if (!poiData[name]) continue;
    renderedDots[name] = undefined;
    renderDots(name);
  }
  updateCounts();
}
function commitTasks() {
  taskSig = '';
  persistTasks();
  renderTasks();
  refreshPoiLayers();
  routeTickSoon();
  if (cardTaskId && !taskCard.hidden) {
    const task = taskIndex.get(cardTaskId);
    if (task) openTaskCard(task); else closeTaskCard();
  }
}
function taskButton(cls, text, title, onclick) {
  const b = document.createElement('button');
  b.type = 'button';
  b.className = cls;
  b.textContent = text;
  if (title) b.title = title;
  b.onclick = onclick;
  return b;
}
const TASK_TYPE_TAG = {plantItem: '放置物品', findQuestItem: '寻找任务道具', giveQuestItem: '上交',
  mark: '标记', shoot: '射击', kill: '击杀', visit: '到达', extract: '撤离', buildWeapon: '组装武器',
  findItem: '找到物品', counterCreator: '击杀计数', trader: '和商人交互', skill: '技能', useItem: '使用物品'};
const taskCard = document.querySelector('#taskcard');
let cardTaskId = '';
function closeTaskCard() {
  taskCard.hidden = true;
  taskCard.textContent = '';
  cardTaskId = '';
}
// 切到目标区域所在的地图和楼层，并把视图居中到那一块。
async function gotoZone(wantMap, wantImage, center, wantFloor) {
  try {
    if (mapID !== wantMap) {
      await fetch('manual-map?id=' + encodeURIComponent(wantMap), {method: 'POST'});
      await new Promise(r => setTimeout(r, 1100));
    }
    const m = currentMapObj;
    if (!m || mapID !== wantMap) {
      statusLine.textContent = '切到 ' + wantMap + ' 失败，稍后再试一次。';
      return;
    }
    const floors = m.Floors || [];
    if (floors.length >= 2) {
      const f = (wantFloor && floors.find(x => floorKeyOf(x) === wantFloor)) ||
        floors.find(x => x.Image === wantImage) || floors[0];
      await fetch('manual-floor?id=' + encodeURIComponent(floorKeyOf(f)), {method: 'POST'});
      await new Promise(r => setTimeout(r, 800));
    }
    const rect = screenEl.getBoundingClientRect();
    const pad = 0.022;
    const u = Math.min(1 - pad, Math.max(pad, center[0]));
    const v = Math.min(1 - pad, Math.max(pad, center[1]));
    view.z = Math.max(view.z, 5);
    view.x = rect.width / 2 - u * rect.width * view.z;
    view.y = rect.height / 2 - v * rect.height * view.z;
    clampView();
    applyView();
    flashSpot(u, v);
  } catch (e) {
    statusLine.textContent = '定位失败：' + e;
  }
}
// 任务没有点位时只把地图切过去（比如「供给计划」这种老数据没写坐标）。
async function gotoMapPlain(wantMap) {
  if (mapID !== wantMap) {
    try {
      await fetch('manual-map?id=' + encodeURIComponent(wantMap), { method: 'POST' });
      await new Promise(r => setTimeout(r, 1100));
    } catch (e) {
      statusLine.textContent = '切到 ' + wantMap + ' 失败：' + e;
      return;
    }
    if (mapID !== wantMap) {
      statusLine.textContent = '切到 ' + wantMap + ' 失败，稍后再试一次。';
      return;
    }
  }
  const nm = (currentMapObj && currentMapObj.Name) || wantMap;
  statusLine.textContent = '已切到' + nm + '：这个目标没标具体点位，按任务描述在图上找。';
}
// 在目标位置闪一个黄圈，告诉用户「就是这里」。
function flashSpot(u, v) {
  const dot = document.createElement('div');
  dot.className = 'spot';
  dot.style.left = (u * 100) + '%';
  dot.style.top = (v * 100) + '%';
  dot.style.setProperty('--inv', String(1 / view.z));
  mapEl.append(dot);
  setTimeout(() => dot.remove(), 2400);
}
// eftarkov 中文 Wiki 用的是同一套 BSG 任务 id（/task/<id> 直接就是中文任务页），
// 少数太新的任务那边还没收录，点进去会落到任务列表页，自己按任务名搜一下即可。
function guideURL(task) {
  return 'https://www.eftarkov.com/task/' + task.id;
}
function openTaskCard(task) {
  if (!task) return;
  cardTaskId = task.id;
  taskCard.textContent = '';
  const head = document.createElement('div');
  head.className = 'tc-head';
  const name = document.createElement('b');
  name.textContent = task.name;
  const close = document.createElement('button');
  close.className = 'tc-close';
  close.textContent = '×';
  close.title = '收起攻略卡片（Esc）';
  close.onclick = closeTaskCard;
  head.append(name, close);
  taskCard.append(head);

  const status = taskStatus(task);
  const meta = document.createElement('p');
  meta.className = 'tc-meta';
  const maps = (task.maps || []).join(' / ');
  meta.textContent = [task.trader, task.level ? 'Lv ' + task.level : '', maps,
    {done: '已完成', active: '进行中', ready: '可接', locked: '未解锁'}[status]].filter(Boolean).join(' · ');
  taskCard.append(meta);

  const pre = prereqsOf(task);
  if (pre.length) {
    const title = document.createElement('h3');
    title.textContent = '前置任务（点名字跳到那个任务）';
    taskCard.append(title);
    const box = document.createElement('div');
    box.className = 'tc-pre';
    for (const p of pre) {
      const chip = document.createElement('span');
      const done = doneTasks.has(p.id);
      chip.className = done ? 'ok' : '';
      chip.textContent = (done ? '✓ ' : '○ ') + p.name;
      chip.onclick = () => {
        const next = taskIndex.get(p.id);
        if (next) openTaskCard(next);
      };
      box.append(chip);
    }
    taskCard.append(box);
  }

  const objTitle = document.createElement('h3');
  objTitle.textContent = '目标';
  taskCard.append(objTitle);
  for (const o of task.objectives) {
    const row = document.createElement('div');
    row.className = 'tc-obj';
    const desc = document.createElement('span');
    desc.className = 'tc-desc';
    desc.textContent = o.desc + (o.optional ? '（可选）' : '');
    row.append(desc);
    if (TASK_TYPE_TAG[o.type]) {
      const tag = document.createElement('span');
      tag.className = 'tc-tag';
      tag.textContent = TASK_TYPE_TAG[o.type];
      row.append(tag);
    }
    const zones = o.zones || [];
    if (zones.length) {
      const tag = document.createElement('span');
      tag.className = 'tc-tag';
      tag.textContent = zones.length + ' 个位置';
      row.append(tag);
      const go = document.createElement('button');
      go.textContent = '定位';
      go.title = '切到 ' + zones[0].map + ' 并把视图移到这块区域';
      go.onclick = () => gotoZone(zones[0].map, zones[0].image, zones[0].c, zones[0].floor);
      row.append(go);
    } else if ((task.maps || []).length) {
      // 没有标注点位的老任务：至少把地图切过去，别让人自己找图。
      const go = document.createElement('button');
      go.textContent = '去地图';
      go.title = '这个目标没有具体点位，切到 ' + task.maps[0] + ' 自己找';
      go.onclick = () => gotoMapPlain(task.maps[0]);
      row.append(go);
    }
    taskCard.append(row);
  }

  // 攻略正文：eftarkov 中文 Wiki 上每个目标的具体做法（比如"机械钥匙在宿舍楼205房间的衣服里"）。
  // task-guides.json 不存在时就整段不显示，卡片和以前一样。
  const gd = taskGuides[task.id];
  if (gd) {
    const gTitle = document.createElement('h3');
    gTitle.textContent = '攻略（eftarkov 中文 Wiki）';
    taskCard.append(gTitle);
    const gbox = document.createElement('div');
    gbox.className = 'tc-guide';
    if (gd.unlock) {
      const p = document.createElement('p');
      p.className = 'tc-guide-line';
      p.textContent = '解锁条件：' + gd.unlock;
      gbox.append(p);
    }
    const req = [];
    for (const k of gd.keys || []) req.push('钥匙 · ' + k.name + (k.kind ? '（' + k.kind + '）' : ''));
    for (const it of gd.items || []) req.push('物品 · ' + it.name + (it.kind ? '（' + it.kind + '）' : ''));
    if (req.length) {
      const p = document.createElement('p');
      p.className = 'tc-guide-line';
      p.textContent = '这任务要：' + req.join('　');
      gbox.append(p);
    }
    for (const g of gd.goals || []) {
      const item = document.createElement('div');
      item.className = 'tc-guide-goal';
      const hd = document.createElement('div');
      hd.className = 'tc-guide-name';
      hd.textContent = g.text;
      item.append(hd);
      if (g.tip) {
        const tip = document.createElement('div');
        tip.className = 'tc-guide-tip';
        tip.textContent = g.tip;
        item.append(tip);
      }
      const imgs = g.imgs || [];
      if (imgs.length) {
        // 截图默认折叠。一条任务动不动五六张图，全摊开之后卡片比侧栏还长，
        // 卡片自己滚、侧栏也滚，滚轮就全乱了。要看图点一下这一行。
        const shots = document.createElement('details');
        shots.className = 'tc-guide-shots';
        const sum = document.createElement('summary');
        sum.textContent = '攻略图 ' + imgs.length + ' 张';
        shots.append(sum);
        for (const url of imgs) {
          const img = document.createElement('img');
          img.className = 'tc-guide-img';
          img.src = url;
          img.loading = 'lazy';
          img.alt = g.text;
          img.title = '点开看大图（要联网）';
          img.onclick = () => window.open(url, '_blank', 'noreferrer');
          img.onerror = () => { img.remove(); };
          shots.append(img);
        }
        item.append(shots);
      }
      if (g.map) {
        const jump = document.createElement('a');
        jump.className = 'tc-guide-map';
        jump.href = g.map;
        jump.target = '_blank';
        jump.rel = 'noreferrer';
        jump.textContent = 'wiki 地图上这个点 ↗';
        jump.title = '打开 eftarkov 的互动地图并定位到这个目标';
        item.append(jump);
      }
      gbox.append(item);
    }
    if ((gd.rewards || []).length) {
      const p = document.createElement('p');
      p.className = 'tc-guide-line';
      p.textContent = '奖励：' + gd.rewards.join(' · ');
      gbox.append(p);
    }
    taskCard.append(gbox);
  }

  const links = document.createElement('div');
  links.className = 'tc-links';
  const dev = document.createElement('a');
  dev.href = 'https://tarkov.dev/task/' + task.id;
  dev.target = '_blank';
  dev.rel = 'noreferrer';
  dev.textContent = 'tarkov.dev 任务页';
  links.append(dev);
  const guide = document.createElement('a');
  guide.href = guideURL(task);
  guide.target = '_blank';
  guide.rel = 'noreferrer';
  guide.textContent = '攻略（中文）';
  guide.title = 'eftarkov 中文 Wiki 的任务页；少数太新的任务那边还没收录，会落到任务列表页，按任务名搜一下就行';
  links.append(guide);
  if (task.wiki) {
    const wiki = document.createElement('a');
    wiki.href = task.wiki;
    wiki.target = '_blank';
    wiki.rel = 'noreferrer';
    wiki.textContent = 'Wiki（英文）';
    links.append(wiki);
  }
  taskCard.append(links);
  taskCard.hidden = false;
}
function taskRow(task) {
  const status = taskStatus(task);
  const row = document.createElement('div');
  row.className = 'trow ' + status;
  const box = document.createElement('input');
  box.type = 'checkbox';
  box.checked = selectedTasks.has(task.id);
  box.title = '勾选 = 进行中，地图上用彩色框和编号标出来';
  box.onchange = () => {
    if (box.checked) {
      // 能接这个任务，说明它前面那串必然已经做完了：先补前置再设为进行中。
      finishPrereqs(task);
      selectedTasks.add(task.id);
    } else {
      selectedTasks.delete(task.id);
    }
    commitTasks();
  };
  const info = document.createElement('div');
  info.className = 'tinfo';
  const head = document.createElement('div');
  head.className = 'thead';
  const name = document.createElement('span');
  name.className = 'tname';
  name.textContent = task.name;
  name.title = '点开这个任务的攻略卡片';
  name.onclick = e => { e.preventDefault(); openTaskCard(task); };
  head.append(name);
  const chip = document.createElement('span');
  chip.className = 'chip ' + status;
  chip.textContent = {done: '已完成', active: '进行中', ready: '可接', locked: '未解锁'}[status];
  head.append(chip);
  const metaText = [task.trader, task.level ? 'Lv ' + task.level : ''].filter(Boolean).join(' · ');
  if (metaText) {
    const meta = document.createElement('span');
    meta.className = 'tmeta';
    meta.textContent = metaText;
    head.append(meta);
  }
  if (!hasPlace(task)) {
    const tag = document.createElement('span');
    tag.className = 'tmeta';
    tag.textContent = '地点未标注';
    tag.title = '任务数据里还没有坐标，地图上不会有它的点位';
    head.append(tag);
  }
  info.append(head);
  const pre = prereqsOf(task);
  if (pre.length) {
    const missing = pre.filter(p => !doneTasks.has(p.id)).length;
    const chain = taskButton('tchain', '前置 ' + pre.length + (missing ? '（还差 ' + missing + '）' : '（已完成）') + (expandedTasks.has(task.id) ? ' ▴' : ' ▾'),
      '展开/收起前置任务树', () => {
        if (expandedTasks.has(task.id)) expandedTasks.delete(task.id); else expandedTasks.add(task.id);
        commitTasks();
      });
    info.append(chain);
    if (expandedTasks.has(task.id)) {
      const tree = document.createElement('div');
      tree.className = 'ttree';
      const nodes = ancestorChain(task, 16);
      if (!nodes.length) {
        const line = document.createElement('div');
        line.className = 'tnode';
        line.textContent = '（没有可展开的上游任务）';
        tree.append(line);
      }
      for (const node of nodes) {
        const line = document.createElement('div');
        line.className = 'tnode' + (node.done ? ' ok' : '');
        line.style.paddingLeft = (node.depth * 14) + 'px';
        line.textContent = (node.done ? '✓ ' : '○ ') + node.name;
        tree.append(line);
      }
      info.append(tree);
    }
  }
  for (const o of taskObjectives(task)) {
    const line = document.createElement('div');
    const onFloor = o.zones.length === 0 || o.zones.some(zoneOnFloor);
    const offFloors = [];
    for (const z of o.zones) {
      if (zoneOnFloor(z)) continue;
      const nm = floorName(zoneFloorKey(z));
      if (!offFloors.includes(nm)) offFloors.push(nm);
    }
    line.className = 'tdesc' + (onFloor ? '' : ' off');
    line.textContent = o.desc + (onFloor ? '' : '（' + (offFloors.join('、') || '其他楼层') + '）');
    info.append(line);
  }
  const acts = document.createElement('div');
  acts.className = 'tacts';
  acts.append(taskButton('info', '攻略', '展开这个任务的目标、前置和定位按钮', () => openTaskCard(task)));
  if (status !== 'done') {
    const pending = pre.filter(p => !doneTasks.has(p.id)).length;
    acts.append(taskButton('go', pending ? '进行（补 ' + pending + ' 个前置）' : '进行', '把这局要做的任务设为进行中；会先把没完成的前置任务自动标为完成',
      () => {
        finishPrereqs(task);
        selectedTasks.add(task.id);
        commitTasks();
      }));
    acts.append(taskButton('fin', '完成', '标记已完成，解锁后续任务；没完成的前置也一并算完成', () => {
      finishPrereqs(task);
      doneTasks.add(task.id);
      selectedTasks.delete(task.id);
      commitTasks();
    }));
  } else {
    acts.append(taskButton('undo', '撤销', '把这条从已完成里撤回', () => {
      doneTasks.delete(task.id);
      commitTasks();
    }));
  }
  row.append(box, info, acts);
  return row;
}
function taskSection(title, tasks, key) {
  const box = document.createElement('details');
  box.className = 'tsec';
  box.open = !!taskSecOpen[key];
  box.addEventListener('toggle', () => { taskSecOpen[key] = box.open; });
  const sum = document.createElement('summary');
  sum.textContent = title;
  box.append(sum);
  for (const t of tasks) box.append(taskRow(t));
  return box;
}
function taskMatches(task, q) {
  if (!q) return true;
  const hay = [task.name, task.trader, task.mapName || ''].concat(taskObjectives(task).map(o => o.desc)).join(' ').toLowerCase();
  return hay.includes(q);
}
function taskQuery() {
  const box = document.querySelector('#tasksearch');
  return box ? box.value.trim().toLowerCase() : '';
}
function renderTaskList() {
  const q = taskQuery();
  const sig = mapID + '|' + floorImage + '|' + allTasks.length + '|' + doneTasks.size + '|' + selectedTasks.size + '|' + expandedTasks.size + '|' + q;
  if (sig === taskSig) return;
  taskSig = sig;
  indexTasks();
  const items = mapID ? mapTaskList().filter(t => taskMatches(t, q)) : [];
  const placedIds = new Set(items.map(t => t.id));
  const extra = mapID ? unplacedTasks().filter(t => !placedIds.has(t.id) && taskMatches(t, q)) : [];
  const shown = extra.length ? items.concat(extra) : items;
  tasksBox.hidden = !shown.length;
  const keepScroll = taskList.scrollTop;
  taskList.textContent = '';
  updateTaskMeta();
  const open = [], locked = [], finished = [];
  for (const task of shown) {
    const status = taskStatus(task);
    if (status === 'done') finished.push(task);
    else if (status === 'locked') locked.push(task);
    else open.push(task);
  }
  open.sort((a, b) => (taskStatus(b) === 'active') - (taskStatus(a) === 'active'));
  for (const task of open) taskList.append(taskRow(task));
  if (locked.some(task => expandedTasks.has(task.id))) taskSecOpen.locked = true;
  if (finished.some(task => expandedTasks.has(task.id))) taskSecOpen.done = true;
  if (locked.length) taskList.append(taskSection('未解锁 · 先完成前置才会出现在上面 (' + locked.length + ')', locked, 'locked'));
  if (finished.length) taskList.append(taskSection('已完成 (' + finished.length + ')', finished, 'done'));
  taskList.scrollTop = keepScroll;
}

// ===== 本图待办：按勾选（进行中）的任务推断这一趟要带的钥匙 / 道具 =====
// 数据来源：任务目标说明（tasks.json 的 objectives[].desc）+ 这张图的钥匙表（keys.json）。
// 说明写得含糊时可以用 taskgear.json 手工覆盖：{"<任务id>":{"keys":["…"],"items":["…"],"note":"…"}}
const gearBox = document.querySelector('#gear');
const gearListEl = document.querySelector('#gearlist');
const gearMetaEl = document.querySelector('#gearmeta');
const gearCopyBtn = document.querySelector('#gearCopy');
let gearOverrides = null, gearCache = [];
// 清单默认展开；手动收起后记住，下次打开还是收起。
try { gearBox.open = localStorage.getItem('gearOpen') !== '0'; } catch (_) { gearBox.open = true; }
gearBox.addEventListener('toggle', () => {
  try { localStorage.setItem('gearOpen', gearBox.open ? '1' : '0'); } catch (_) {}
});

const GEAR_KEYWORDS = [
  [/MS2000/i, 'MS2000 指示器', /^(?:mark|useItem|giveItem)$/],
  [/信号棒|信号弹|照明弹/, '信号棒/信号弹', null],
  [/冰镐/, '冰镐', /^(?:useItem|giveItem)$/],
  [/SAS\s*硬盘/, 'SAS 硬盘', /^(?:plantItem|plantQuestItem|giveItem)$/],
  [/U\s?盘|闪存盘/, 'U 盘', /^(?:plantItem|plantQuestItem|giveItem)$/],
];
const KEY_NOISE = /^(?:用|使用|找到|取得|拿到|拿走|捡起|带上?|打开|需要|先|再|从|在|把|将|去找)\s*/;
const GENERIC_NAMES = /^(?:找到的?物品|找到的?东西|物品|东西|战利品|钱|钱包|货物|包裹)$/;
// 图里找/拿到、之后交给商人的东西：不是要带进图，但要知道这趟找什么。
const FIND_TYPES = new Set(['findQuestItem', 'findItem', 'giveQuestItem']);
// 这些目标本身就是在图里捡钥匙，不能算成「要带进来的钥匙」。
const NO_KEY_TYPES = new Set(['findQuestItem', 'findItem']);

function cleanGearName(s) {
  return (s || '').replace(/^[的、，\s]+|[\s的]+$/g, '').replace(/\s+/g, ' ').trim();
}

function gearItemsOf(o) {
  const d = o.desc || '';
  const carry = [], finds = [];
  const add = (arr, v) => {
    v = cleanGearName(v).replace(/^(?:并|和|与)\s*/, '');
    if (v.length < 2 || v.length > 40 || GENERIC_NAMES.test(v) || arr.includes(v)) return;
    arr.push(v);
  };
  const t = o.type;
  if (t === 'plantItem' || t === 'plantQuestItem') {
    const m = d.match(/(?:藏匿|放置|安置|埋设)\s*(?:一个|一支|一把|一枚|一颗|任意一个|任意)?\s*([^，。；]{2,40})/);
    if (m) add(carry, m[1]);
  } else if (t === 'useItem') {
    const m = d.match(/(?:使用|用)\s*(?:一个|一支|一把)?\s*([^，。；]{2,40})/);
    if (m) add(carry, m[1].split(/标记|打开|激活|对|给/)[0]);
  } else if (t === 'giveItem') {
    let m = d.match(/(?:把|将)\s*([^，。；]{2,40}?)\s*(?:交给|交到|交付|带给|送到|放回|放入)/);
    if (!m) m = d.match(/(?:交付|交给)\s*(?:一个|一支|一把|一枚)?\s*([^，。；]{2,40})/);
    if (m) add(carry, m[1]);
  } else if (FIND_TYPES.has(t)) {
    let m = d.match(/(?:找到并获取|找到并拿到|找到|取得|获取|拿到|取回|拾取)\s*([^，。；]{2,40})/);
    if (!m && t === 'giveQuestItem') m = d.match(/(?:交付|上交|交出)\s*(?:一个|一支|一把|一枚)?\s*([^，。；]{2,40})/);
    if (m) add(finds, m[1]);
  }
  for (const [re, name, types] of GEAR_KEYWORDS) {
    if (types && !types.test(t)) continue;
    if (re.test(d) && !carry.includes(name)) carry.push(name);
  }
  return {carry, finds};
}

function gearKeysOf(desc, mapKeys) {
  const d = desc || '';
  const out = [];
  // 1) 直接命中钥匙表里的全名（最准）
  for (const k of mapKeys) {
    const base = k.replace(/[（(][^）)]*[)）]/g, '').trim();
    if (base.length >= 4 && d.includes(base) && !out.includes(k)) out.push(k);
  }
  // 2) 目标里写了房间号，去钥匙表里找同名房间的钥匙（例如「进入宿舍114房间」→「宿舍114房间钥匙」）
  for (const m of d.matchAll(/(\d{2,3})\s*(?:号)?\s*(?:房间|房|室)/g)) {
    const num = m[1];
    if (!/^\d{2,3}$/.test(num)) continue;
    for (const k of mapKeys) if (k.includes(num) && !out.includes(k)) out.push(k);
  }
  // 3) 说明里直接写了「XX钥匙 / XX钥匙卡」
  for (const m of d.matchAll(/([\u4e00-\u9fa5A-Za-z0-9][\u4e00-\u9fa5A-Za-z0-9\-–—· ]{0,20}?钥匙(?:卡)?)/g)) {
    const name = cleanGearName(m[1].replace(KEY_NOISE, ''));
    if (name.length >= 3 && !out.includes(name)) out.push(name);
  }
  return out;
}

function gearTasks() {
  if (!mapID || !tasksReady) return [];
  return mapTaskList().filter(t => selectedTasks.has(t.id) && !doneTasks.has(t.id));
}

function renderGear() {
  if (!gearBox) return;
  const tasks = gearTasks();
  gearCache = [];
  if (!tasks.length) {
    gearBox.hidden = true;
    gearListEl.textContent = '';
    gearMetaEl.textContent = '';
    return;
  }
  gearBox.hidden = false;
  const mapKeys = (allKeys && allKeys[mapID]) || [];
  const keys = new Map(), carry = new Map(), finds = new Map(), notes = [];
  const addTo = (m, name, src) => {
    if (!m.has(name)) m.set(name, new Set());
    m.get(name).add(src);
  };
  for (const task of tasks) {
    const ov = gearOverrides && gearOverrides[task.id];
    if (ov) {
      for (const k of ov.keys || []) addTo(keys, k, task.name);
      for (const it of ov.items || []) addTo(carry, it, task.name);
      for (const it of ov.finds || []) addTo(finds, it, task.name);
      if (ov.note) notes.push({task: task.name, note: ov.note});
      continue;
    }
    const here = task.objectives.filter(o => o.zones.some(z => z.map === mapID));
    const objs = here.length ? here : task.objectives;
    const localKeys = new Set(), localCarry = new Set(), localFinds = new Set();
    for (const o of objs) {
      const g = gearItemsOf(o);
      for (const it of g.carry) localCarry.add(it);
      for (const it of g.finds) localFinds.add(it);
      if (!NO_KEY_TYPES.has(o.type)) for (const k of gearKeysOf(o.desc || '', mapKeys)) localKeys.add(k);
    }
    for (const k of localKeys) addTo(keys, k, task.name);
    for (const it of localCarry) addTo(carry, it, task.name);
    for (const it of localFinds) addTo(finds, it, task.name);
    // 兜底提示：目标说要进「上锁的房间」却没写钥匙名，而这张图的钥匙本来就少 —— 直接把候选列给他
    if (!localKeys.size && mapKeys.length && mapKeys.length <= 3 &&
        objs.some(o => /上锁|锁着|锁住|锁上/.test(o.desc || ''))) {
      notes.push({
        task: task.name,
        note: '目标提到上锁的门 / 房间但没写钥匙名。这张图钥匙表只有 ' + mapKeys.length + ' 把：' +
              mapKeys.join('、') + '，按目标所在位置对一下是哪把。'
      });
    }
  }
  const total = keys.size + carry.size + finds.size;
  gearMetaEl.textContent = total
    ? [keys.size ? '🔑 ' + keys.size : '', carry.size ? '🎒 ' + carry.size : '', finds.size ? '📦 ' + finds.size : '']
        .filter(Boolean).join(' · ')
    : (notes.length ? '有需要确认的钥匙' : '不用额外带东西');
  gearListEl.textContent = '';
  const section = (title, m, icon, prefix) => {
    if (!m.size) return;
    const box = document.createElement('div');
    box.className = 'gsec';
    const head = document.createElement('div');
    head.className = 'gh';
    head.textContent = icon + ' ' + title + '（' + m.size + '）';
    box.append(head);
    for (const [name, srcs] of m) {
      const row = document.createElement('div');
      row.className = 'gi';
      row.textContent = name;
      const src = document.createElement('span');
      src.className = 'gsrc';
      src.textContent = '← ' + [...srcs].join('、');
      row.append(src);
      box.append(row);
      gearCache.push(prefix + name);
    }
    gearListEl.append(box);
  };
  section('要带的钥匙', keys, '🔑', '钥匙：');
  section('要带进图的道具', carry, '🎒', '道具：');
  section('图里要拿到的东西', finds, '📦', '去找：');
  for (const n of notes) {
    const row = document.createElement('div');
    row.className = 'gnote';
    row.textContent = n.task + '：' + n.note;
    gearListEl.append(row);
  }
  if (!total && !notes.length) {
    const none = document.createElement('div');
    none.className = 'gnone';
    none.textContent = '这些任务的目标说明里没提到要带的钥匙或道具。若任务要开门而说明没写钥匙名，看下面「这张图需要的钥匙」全表。';
    gearListEl.append(none);
  }
}

if (gearCopyBtn) {
  gearCopyBtn.addEventListener('click', ev => {
    ev.preventDefault();
    ev.stopPropagation();
    const mapName = (document.querySelector('#mapname') ? document.querySelector('#mapname').textContent : '') || '';
    const text = gearCache.length
      ? (mapName ? mapName + ' 要带：' : '要带：') + gearCache.join('、')
      : '这些任务不需要额外带钥匙/道具';
    const done = () => {
      gearCopyBtn.textContent = '已复制';
      setTimeout(() => { gearCopyBtn.textContent = '复制'; }, 1200);
    };
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(text).then(done).catch(() => {});
    } else {
      const ta = document.createElement('textarea');
      ta.value = text;
      document.body.append(ta);
      ta.select();
      try { document.execCommand('copy'); done(); } catch (_) {}
      ta.remove();
    }
  });
}
fetch('taskgear.json').then(r => r.ok ? r.json() : null).then(d => {
  if (d && typeof d === 'object') { gearOverrides = d; renderGear(); }
}).catch(() => {});

// ===== 外部链接：窗口模式下改用系统默认浏览器打开，别把地图界面本身导航走 =====
document.addEventListener('click', (ev) => {
  if (ev.defaultPrevented || ev.button !== 0 || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return;
  const a = ev.target instanceof Element ? ev.target.closest('a[href]') : null;
  if (!a) return;
  const href = a.getAttribute('href') || '';
  if (!/^https?:\/\//i.test(href)) return;
  ev.preventDefault();
  fetch('/open-external?u=' + encodeURIComponent(a.href)).catch(() => {
    try { window.open(a.href, '_blank'); } catch (_) {}
  });
});

// ===== 任务总览：右侧任务面板顶部「任务总览」按钮 / O 键，几乎铺满窗口 =====
const overEl = document.querySelector('#taskover');
const toStat = document.querySelector('#to-stat');
const toSearch = document.querySelector('#to-search');
const toTrader = document.querySelector('#to-trader');
const toMapSel = document.querySelector('#to-map');
const toHideDone = document.querySelector('#to-hidedone');
const toStoryList = document.querySelector('#to-storylist');
const toTaskList = document.querySelector('#to-tasklist');
let storyChapters = [], storyActive = new Set(), storyDone = new Set(),
    storyNotesOpen = new Set(), overExpanded = new Set(),
    overVisible = false, overSig = '', taskStateReady = false;
const STORY_GUIDE = 'https://eftalltask.tack-lab.com/story/chapter/';

function storyCount() {
  return {total: storyChapters.length, done: storyChapters.filter(c => storyDone.has(c.id)).length,
    active: storyChapters.filter(c => !storyDone.has(c.id) && storyActive.has(c.id)).length};
}
function commitStory() {
  taskSig = '';
  persistTasks();
  renderTasks();
}
function chapterStatus(ch) {
  if (storyDone.has(ch.id)) return 'done';
  if (storyActive.has(ch.id)) return 'active';
  return 'ready';
}
function renderStoryCards() {
  toStoryList.textContent = '';
  if (!storyChapters.length) {
    const none = document.createElement('div');
    none.className = 'to-empty';
    none.textContent = '剧情章节数据没读到（story.json 加载失败）。';
    toStoryList.append(none);
    return;
  }
  for (const ch of storyChapters) {
    const status = chapterStatus(ch);
    const card = document.createElement('div');
    card.className = 'stcard ' + status;
    const head = document.createElement('div');
    head.className = 'sh';
    const num = document.createElement('span');
    num.className = 'num';
    num.textContent = '第 ' + ch.order + ' 章';
    const name = document.createElement('span');
    name.className = 'sname';
    name.textContent = ch.name;
    const en = document.createElement('span');
    en.className = 'sen';
    en.textContent = ch.en;
    const chip = document.createElement('span');
    chip.className = 'chip ' + (status === 'done' ? 'done' : status === 'active' ? 'active' : 'ready');
    chip.textContent = {done: '已完成', active: '进行中', ready: '未开始'}[status];
    chip.style.marginLeft = 'auto';
    head.append(num, name, en, chip);
    card.append(head);
    const start = document.createElement('div');
    start.className = 'sstart';
    start.textContent = '开始：' + ch.start;
    card.append(start);
    if (ch.summary) {
      const sum = document.createElement('div');
      sum.className = 'ssum';
      sum.textContent = ch.summary;
      card.append(sum);
    }
    const acts = document.createElement('div');
    acts.className = 'sacts';
    if (status === 'ready') {
      acts.append(taskButton('go', '开始这章', '标成进行中（只记进度，不改游戏里任何东西）', () => {
        storyActive.add(ch.id);
        storyDone.delete(ch.id);
        commitStory();
      }));
    }
    if (status !== 'done') {
      acts.append(taskButton('fin', '标记完成', '全部步骤走完就打勾，会存到 tasks-selected.json', () => {
        storyDone.add(ch.id);
        storyActive.delete(ch.id);
        commitStory();
      }));
    } else {
      acts.append(taskButton('undo', '撤销完成', '打错了就撤回来', () => {
        storyDone.delete(ch.id);
        storyActive.add(ch.id);
        commitStory();
      }));
    }
    if (status === 'active') {
      acts.append(taskButton('undo', '取消进行中', '', () => {
        storyActive.delete(ch.id);
        commitStory();
      }));
    }
    const guide = document.createElement('a');
    guide.className = 'sguide';
    guide.href = STORY_GUIDE + ch.id;
    guide.target = '_blank';
    guide.rel = 'noreferrer';
    guide.textContent = '攻略 ↗';
    acts.append(guide);
    card.append(acts);
    if (ch.notes && ch.notes.length) {
      const more = document.createElement('button');
      more.type = 'button';
      more.className = 'smore';
      const open = storyNotesOpen.has(ch.id);
      more.textContent = open ? '收起要点' : '结算 / 结局要点 (' + ch.notes.length + ')';
      const list = document.createElement('ul');
      list.className = 'snotes';
      list.hidden = !open;
      for (const line of ch.notes) {
        const item = document.createElement('li');
        item.textContent = line;
        list.append(item);
      }
      more.onclick = () => {
        if (storyNotesOpen.has(ch.id)) storyNotesOpen.delete(ch.id); else storyNotesOpen.add(ch.id);
        renderOverview(true);
      };
      card.append(more);
      card.append(list);
    }
    toStoryList.append(card);
  }
}
function buildOverFilters() {
  const traders = new Map();
  for (const t of allTasks) if (t.trader) traders.set(t.trader, (traders.get(t.trader) || 0) + 1);
  const keepTrader = toTrader.value;
  toTrader.textContent = '';
  const all = document.createElement('option');
  all.value = '';
  all.textContent = '所有商人 (' + allTasks.length + ')';
  toTrader.append(all);
  for (const [name, count] of [...traders].sort((a, b) => b[1] - a[1])) {
    const opt = document.createElement('option');
    opt.value = name;
    opt.textContent = name + ' (' + count + ')';
    toTrader.append(opt);
  }
  if ([...toTrader.options].some(o => o.value === keepTrader)) toTrader.value = keepTrader;
  const keepMap = toMapSel.value;
  toMapSel.textContent = '';
  const anyMap = document.createElement('option');
  anyMap.value = '';
  anyMap.textContent = '所有地图';
  toMapSel.append(anyMap);
  for (const id of Object.keys(MAP_NAMES)) {
    const count = allTasks.filter(t => (t.maps || []).includes(id)).length;
    if (!count) continue;
    const opt = document.createElement('option');
    opt.value = id;
    opt.textContent = mapLabel(id) + ' (' + count + ')';
    toMapSel.append(opt);
  }
  if ([...toMapSel.options].some(o => o.value === keepMap)) toMapSel.value = keepMap;
}
function overMatches(task, q) {
  if (!q) return true;
  const parts = [task.name, task.trader, (task.maps || []).map(mapLabel).join(' ')];
  for (const o of task.objectives || []) {
    parts.push(o.desc || '');
    for (const z of o.zones || []) parts.push(mapLabel(z.map));
  }
  return parts.join(' ').toLowerCase().includes(q);
}
function overRow(task) {
  const status = taskStatus(task);
  const row = document.createElement('div');
  row.className = 'to-row ' + status;
  const box = document.createElement('input');
  box.type = 'checkbox';
  box.checked = selectedTasks.has(task.id);
  box.title = '勾选 = 进行中，地图上用彩色框和编号标出来';
  box.onchange = () => {
    if (box.checked) {
      // 同上：勾进行中的同时把没完成的前置补成完成。
      finishPrereqs(task);
      selectedTasks.add(task.id);
    } else {
      selectedTasks.delete(task.id);
    }
    commitTasks();
  };
  const main = document.createElement('div');
  main.className = 'to-main';
  const head = document.createElement('div');
  const name = document.createElement('span');
  name.className = 'to-name';
  name.textContent = task.name;
  name.title = '点开看目标 / 前置 / 攻略链接';
  name.onclick = () => {
    if (overExpanded.has(task.id)) overExpanded.delete(task.id); else overExpanded.add(task.id);
    renderOverview(true);
  };
  const chip = document.createElement('span');
  chip.className = 'chip ' + status;
  chip.textContent = {done: '已完成', active: '进行中', ready: '可接', locked: '未解锁'}[status];
  head.append(name, chip);
  const metaText = [task.trader, task.level ? 'Lv ' + task.level : ''].filter(Boolean).join(' · ');
  if (metaText) {
    const meta = document.createElement('span');
    meta.className = 'to-meta';
    meta.textContent = metaText;
    head.append(meta);
  }
  for (const id of (task.maps || []).slice(0, 4)) {
    const badge = document.createElement('span');
    badge.className = 'mapbadge';
    badge.textContent = mapLabel(id);
    head.append(badge);
  }
  main.append(head);
  if (overExpanded.has(task.id)) {
    const detail = document.createElement('div');
    detail.className = 'to-detail';
    const list = document.createElement('ul');
    for (const o of task.objectives || []) {
      const item = document.createElement('li');
      item.textContent = o.desc || o.type || '目标';
      const maps = [...new Set((o.zones || []).map(z => z.map))];
      if (maps.length) {
        const badge = document.createElement('span');
        badge.className = 'opt';
        badge.textContent = maps.map(mapLabel).join(' / ');
        item.append(badge);
      }
      if (o.optional) {
        const opt = document.createElement('span');
        opt.className = 'opt';
        opt.textContent = '可选';
        item.append(opt);
      }
      list.append(item);
    }
    if (list.children.length) detail.append(list);
    const pre = prereqsOf(task);
    if (pre.length) {
      const line = document.createElement('div');
      line.className = 'pre';
      const names = pre.map(p => nameOfTask(p.id) + (doneTasks.has(p.id) ? ' ✓' : ''));
      line.textContent = '前置 ' + pre.length + '：' + names.slice(0, 8).join('、') + (names.length > 8 ? ' 等' : '');
      detail.append(line);
    }
    if (task.wiki) {
      const link = document.createElement('a');
      link.href = guideURL(task);
      link.target = '_blank';
      link.rel = 'noreferrer';
      link.textContent = '攻略 ↗';
      link.title = 'eftarkov 中文 Wiki 的任务页';
      detail.append(link);
      const en = document.createElement('a');
      en.className = 'wiki-en';
      en.href = task.wiki;
      en.target = '_blank';
      en.rel = 'noreferrer';
      en.textContent = '英文 Wiki ↗';
      en.style.marginLeft = '10px';
      detail.append(en);
    }
    main.append(detail);
  }
  row.append(box, main);
  const acts = document.createElement('div');
  acts.className = 'to-acts';
  if (status !== 'done') {
    if (status !== 'active') {
      acts.append(taskButton('go', '进行', '标成进行中；会自动把没完成的前置也标完成', () => {
        finishPrereqs(task);
        selectedTasks.add(task.id);
        doneTasks.delete(task.id);
        commitTasks();
      }));
    }
    acts.append(taskButton('fin', '完成', '标成完成，解锁后续任务', () => {
      finishPrereqs(task);
      doneTasks.add(task.id);
      selectedTasks.delete(task.id);
      commitTasks();
    }));
  } else {
    acts.append(taskButton('undo', '撤销', '撤销完成，回到进行中', () => {
      doneTasks.delete(task.id);
      selectedTasks.add(task.id);
      commitTasks();
    }));
  }
  row.append(acts);
  return row;
}
function renderOverTasks() {
  const q = (toSearch.value || '').trim().toLowerCase();
  const trader = toTrader.value;
  const mapWant = toMapSel.value;
  const hideDone = toHideDone.checked;
  const items = allTasks.filter(task => {
    if (trader && task.trader !== trader) return false;
    if (mapWant) {
      const onMap = (task.maps || []).includes(mapWant) ||
        (task.objectives || []).some(o => (o.zones || []).some(z => z.map === mapWant));
      if (!onMap) return false;
    }
    if (hideDone && doneTasks.has(task.id)) return false;
    return overMatches(task, q);
  });
  toTaskList.textContent = '';
  if (!items.length) {
    const none = document.createElement('div');
    none.className = 'to-empty';
    none.textContent = allTasks.length ? '没有符合筛选条件的任务。' : '任务数据还没读到，稍等一下再打开。';
    toTaskList.append(none);
    return;
  }
  const groups = new Map();
  for (const task of items) {
    const key = task.trader || '其他';
    if (!groups.has(key)) groups.set(key, []);
    groups.get(key).push(task);
  }
  const rank = {active: 0, ready: 1, locked: 2, done: 3};
  for (const [traderName, list] of [...groups].sort((a, b) => b[1].length - a[1].length)) {
    const done = list.filter(t => doneTasks.has(t.id)).length;
    list.sort((a, b) => (rank[taskStatus(a)] - rank[taskStatus(b)]) ||
      ((a.level || 0) - (b.level || 0)) || a.name.localeCompare(b.name, 'zh'));
    const sec = document.createElement('details');
    sec.className = 'to-group';
    sec.open = !!trader;
    const summary = document.createElement('summary');
    const strong = document.createElement('b');
    strong.textContent = traderName;
    const gcnt = document.createElement('span');
    gcnt.className = 'gcnt';
    gcnt.textContent = list.length + ' 个' + (done ? ' · 已完成 ' + done : '');
    summary.append(strong, gcnt);
    sec.append(summary);
    for (const task of list) sec.append(overRow(task));
    toTaskList.append(sec);
  }
}
function renderOverview(force) {
  if (!overVisible) return;
  const sig = allTasks.length + '|' + doneTasks.size + '|' + selectedTasks.size + '|' + overExpanded.size +
    '|' + storyActive.size + '|' + storyDone.size + '|' + storyNotesOpen.size + '|' +
    toSearch.value + '|' + toTrader.value + '|' + toMapSel.value + '|' + toHideDone.checked;
  if (!force && sig === overSig) return;
  overSig = sig;
  const story = storyCount();
  const finished = allTasks.filter(t => doneTasks.has(t.id)).length;
  toStat.textContent = '任务 ' + allTasks.length + ' · 进行中 ' + selectedTasks.size + ' · 已完成 ' + finished +
    ' · 主线 ' + story.total + ' 章（已完成 ' + story.done + '）';
  buildOverFilters();
  renderStoryCards();
  renderOverTasks();
}
function openOverview() {
  overVisible = true;
  overEl.hidden = false;
  overSig = '';
  renderOverview(true);
  toSearch.focus();
}
function closeOverview() {
  if (!overVisible) return;
  overVisible = false;
  overEl.hidden = true;
  document.querySelector('#taskoverview').focus();
}
document.querySelector('#taskoverview').onclick = openOverview;
document.querySelector('#to-close').onclick = closeOverview;
overEl.addEventListener('mousedown', e => { if (e.target === overEl) closeOverview(); });
toSearch.addEventListener('input', () => renderOverview());
toTrader.addEventListener('change', () => renderOverview());
toMapSel.addEventListener('change', () => renderOverview());
toHideDone.addEventListener('change', () => { renderOverview(); });
toSearch.addEventListener('keydown', e => { if (e.key === 'Enter') { e.preventDefault(); renderOverview(true); } });
fetch('story.json').then(r => r.ok ? r.json() : null).then(d => {
  storyChapters = ((d && d.chapters) || []).slice().sort((a, b) => a.order - b.order);
  overSig = '';
  renderOverview(true);
}).catch(() => {});

function renderQuestMarks() {
  questsSvg.replaceChildren();
  questPins.replaceChildren();
  if (!mapID || !layerOn('quests')) { updateCounts(); return; }
  const chosen = mapTaskList().filter(task => selectedTasks.has(task.id));
  chosen.forEach(task => {
    const color = taskColor(task);
    const number = taskNumber(task);
    const taskTitle = task.name + '：' + (taskObjectives(task).map(o => o.desc).join(' / ') || '');
    const zones = taskZones(task);
    const here = zones.filter(zoneOnFloor);
    const there = zones.filter(z => !zoneOnFloor(z));
    // 先画别的楼层：虚线空框、不填色，只留一个淡灰的编号，不跟当前楼层抢注意力。
    const seenFloors = new Set();
    for (const zone of there) {
      const polygon = document.createElementNS('http://www.w3.org/2000/svg', 'polygon');
      polygon.setAttribute('points', zone.poly.map(([u, v]) => (u * poiW).toFixed(1) + ',' + (v * poiH).toFixed(1)).join(' '));
      polygon.setAttribute('fill', 'none');
      polygon.setAttribute('stroke', color);
      polygon.setAttribute('stroke-opacity', '0.16');
      polygon.setAttribute('stroke-width', '1.1');
      polygon.setAttribute('stroke-dasharray', '3 3');
      polygon.setAttribute('vector-effect', 'non-scaling-stroke');
      questsSvg.append(polygon);
      const fk = zoneFloorKey(zone);
      if (seenFloors.has(fk)) continue;
      seenFloors.add(fk);
      const ghost = document.createElement('span');
      ghost.className = 'qpin off';
      ghost.dataset.task = task.id;
      ghost.textContent = number;
      ghost.style.left = (zone.c[0] * 100) + '%';
      ghost.style.top = (zone.c[1] * 100) + '%';
      ghost.title = task.name + '：目标在' + floorName(fk) + '，不在当前楼层（只是提示，别按它走）';
      questPins.append(ghost);
    }
    for (const zone of here) {
      const badgeNow = !questPins.querySelector('.qpin:not(.off)[data-task="' + task.id + '"]');
      const polygon = document.createElementNS('http://www.w3.org/2000/svg', 'polygon');
      polygon.setAttribute('points', zone.poly.map(([u, v]) => (u * poiW).toFixed(1) + ',' + (v * poiH).toFixed(1)).join(' '));
      polygon.setAttribute('fill', color + '22');
      polygon.setAttribute('stroke', color);
      polygon.setAttribute('stroke-width', '1.8');
      questsSvg.append(polygon);
      if (badgeNow) {
        const badge = document.createElement('span');
        badge.className = 'qpin';
        badge.dataset.task = task.id;
        badge.textContent = number;
        badge.style.left = (zone.c[0] * 100) + '%';
        badge.style.top = (zone.c[1] * 100) + '%';
        badge.style.background = color;
        badge.title = taskTitle;
        questPins.append(badge);
      }
    }
  });
  updateCounts();
}
document.querySelector('#tasksearch').oninput = () => { taskSig = ''; renderTasks(); };
document.querySelector('#taskclear').onclick = () => {
  selectedTasks.clear();
  taskSig = '';
  persistTasks();
  renderTasks();
};
// 刷新进度：不重新识别，只把程序后台已经写进文件的进度读回来重画。
// 截图同步、别的窗口（手机端）改的进度，点一下就能看到，不依赖任何自动刷新。
document.querySelector('#taskreload').onclick = async () => {
  const btn = document.querySelector('#taskreload');
  btn.disabled = true;
  try {
    const r = await fetch('tasks-selected', {cache: 'no-store'});
    if (!r.ok) throw new Error('bad status');
    const d = await r.json();
    lastStateSig = stateSigOf(d);
    applyTaskState(d);
    scanMsg.textContent = '已刷新 · 进行中 ' + selectedTasks.size + ' · 已完成 ' + doneTasks.size;
    scanMsg.title = '';
  } catch (e) {
    scanMsg.textContent = '刷新失败，程序还在吗？';
  } finally {
    btn.disabled = false;
  }
};
// 扫任务：截图 → 本机 OCR（Windows.Media.Ocr）→ 与 tasks.json 的任务名模糊匹配 → 勾成「进行中」。
// 为什么不做成自动：OCR 会认错字，勾完要让人一眼看出漏了哪些，所以把认出的/没认出的都写在按钮旁。
const scanBtn = document.querySelector('#taskscan');
const scanMsg = document.querySelector('#scanmsg');
// 把扫到的任务落成勾选：游戏里显示「已完成」的直接标完成，其余按「进行中」勾上。
// 这样下次接新任务、扫一遍，已经做完的会自动归位，不用一条条点。
function applyScannedTasks(list) {
  const added = [];
  const finished = [];
  for (const m of list || []) {
    const task = allTasks.find(t => t.name === m.name);
    if (!task) continue;
    if (m.status === 'done') {
      if (!doneTasks.has(task.id)) finished.push(m.name);
      doneTasks.add(task.id);
      selectedTasks.delete(task.id);
      continue;
    }
    if (doneTasks.has(task.id)) continue; // 已经标过完成的，别又被扫回「进行中」
    if (!selectedTasks.has(task.id)) added.push(m.name);
    selectedTasks.add(task.id);
  }
  return {added: added, finished: finished};
}
scanBtn.onclick = async () => {
  scanBtn.disabled = true;
  scanMsg.textContent = '识别中…';
  scanMsg.title = '';
  try {
    const res = await fetch('scan-tasks', {method: 'POST'});
    const data = await res.json();
    if (!data || data.error) {
      scanMsg.textContent = (data && data.error) || '扫描失败';
      return;
    }
    const applied = applyScannedTasks(data.matches);
    const added = applied.added;
    const finished = applied.finished;
    const unknown = data.unknown || [];
    const shotAt = (/\[(\d{2})-(\d{2})\]/.exec(data.file || '') || []).slice(1, 3).join(':');
    scanMsg.textContent = (shotAt ? shotAt + ' 的截图 · ' : '') + '认出 ' + (data.matches || []).length + ' · 新勾 ' + added.length
      + (finished.length ? ' · 已完成 ' + finished.length : '')
      + (unknown.length ? ' · ' + unknown.length + ' 行没对上' : '');
    const detail = [];
    if (data.file) detail.push('读的截图：' + data.file);
    if (added.length) detail.push('新勾：' + added.join('、'));
    if (finished.length) detail.push('自动标完成：' + finished.join('、'));
    const fuzzy = (data.matches || []).filter(m => m.dist > 0).map(m => m.name + '（认错 ' + m.dist + ' 字）');
    if (fuzzy.length) detail.push('靠容错认出的：' + fuzzy.join('、'));
    if (unknown.length) detail.push('没对上的行：' + unknown.join(' / '));
    scanMsg.title = detail.join('\n');
    if (added.length || finished.length) commitTasks();
  } catch (e) {
    scanMsg.textContent = '扫描请求失败';
  } finally {
    scanBtn.disabled = false;
  }
};

// 全扫任务：程序自己在游戏里截图 + 滚轮翻页，把整张任务列表扫完（后端 /scan-tasks-all）。
const allScanBtn = document.querySelector('#taskscanall');
let allPoll = 0;
allScanBtn.onclick = async () => {
  allScanBtn.disabled = true;
  scanBtn.disabled = true;
  scanMsg.textContent = '4 秒后开始 · 把鼠标放到任务列表上、切回游戏';
  scanMsg.title = '';
  try {
    const res = await fetch('scan-tasks-all', {method: 'POST'});
    const data = await res.json();
    if (!data || data.error) {
      scanMsg.textContent = (data && data.error) || '全扫没能启动';
      allScanBtn.disabled = false;
      scanBtn.disabled = false;
      return;
    }
  } catch (e) {
    scanMsg.textContent = '全扫启动请求失败';
    allScanBtn.disabled = false;
    scanBtn.disabled = false;
    return;
  }
  if (allPoll) clearInterval(allPoll);
  allPoll = setInterval(pollAllScan, 900);
};

async function pollAllScan() {
  let data;
  try {
    const res = await fetch('scan-tasks-all');
    data = await res.json();
  } catch (e) {
    return;
  }
  if (!data) return;
  if (data.running) {
    const n = (data.matches || []).length;
    scanMsg.textContent = (data.phase || '扫描中') + ' · 已认出 ' + n;
    return;
  }
  if (allPoll) { clearInterval(allPoll); allPoll = 0; }
  allScanBtn.disabled = false;
  scanBtn.disabled = false;
  if (data.error) {
    scanMsg.textContent = '全扫中断：' + data.error;
    return;
  }
  const applied = applyScannedTasks(data.matches);
  const added = applied.added;
  const finished = applied.finished;
  scanMsg.textContent = '全扫完成 · ' + (data.page || 0) + ' 页 · 认出 ' + (data.matches || []).length + ' · 新勾 ' + added.length
    + (finished.length ? ' · 已完成 ' + finished.length : '');
  const detail = [];
  if (added.length) detail.push('新勾：' + added.join('、'));
  if (finished.length) detail.push('自动标完成：' + finished.join('、'));
  const fuzzy = (data.matches || []).filter(m => m.dist > 0).map(m => m.name + '（认错 ' + m.dist + ' 字）');
  if (fuzzy.length) detail.push('靠容错认出的：' + fuzzy.join('、'));
  if (data.unknown) detail.push('没对上的行：' + data.unknown + ' 行（任务界面上的筛选标签、主菜单文字等噪声）');
  if (data.files && data.files.length) detail.push('用到的截图：' + data.files.length + ' 张');
  scanMsg.title = detail.join(String.fromCharCode(10));
  if (added.length || finished.length) commitTasks();
}

// ===== 下张图推荐：按勾选的「进行中」任务算，哪张图上的活最多 =====
const MAP_NAMES = {sandbox:'中心区', sandbox_high:'中心区 21+', interchange:'立交桥', bigmap:'海关', woods:'森林', shoreline:'海岸线', rezervbase:'储备站', lighthouse:'灯塔', tarkovstreets:'塔科夫街区', factory4_day:'工厂', factory4_night:'夜间工厂', laboratory:'实验室', labyrinth:'迷宫', icebreaker:'破冰船', terminal:'终点站'};
function mapLabel(id) { return MAP_NAMES[id] || id; }
// 一个任务可能横跨几张图（maps 里列了多张，或者目标点分散在几张图上）：每张上都算它一份，
// 因为「去这张图」确实能推进它的一部分；统计口径写在面板下面的注释里，免得看的人以为重复计了。
function mapRecommendation() {
  const per = new Map();
  let locked = 0, ignored = 0;
  for (const task of allTasks) {
    if (!selectedTasks.has(task.id) || doneTasks.has(task.id)) continue;
    if (isLocked(task)) { locked += 1; continue; }
    const maps = new Map();
    for (const m of task.maps || []) if (m) maps.set(m, 0);
    for (const o of task.objectives || []) for (const z of (o.zones || [])) {
      if (!z.map) continue;
      maps.set(z.map, (maps.get(z.map) || 0) + 1);
    }
    if (!maps.size) { ignored += 1; continue; }
    for (const [id, zones] of maps) {
      const item = per.get(id) || {id: id, tasks: 0, zones: 0, names: []};
      item.tasks += 1;
      item.zones += zones;
      item.names.push(task.name);
      per.set(id, item);
    }
  }
  const rows = [...per.values()].sort((a, b) => b.tasks - a.tasks || b.zones - a.zones || mapLabel(a.id).localeCompare(mapLabel(b.id)));
  return {rows: rows, locked: locked, ignored: ignored};
}
async function gotoMap(id) {
  try {
    const r = await fetch('manual-map?id=' + encodeURIComponent(id), {method: 'POST'});
    if (!r.ok) throw new Error();
    refresh();
  } catch (e) {
    window.alert('切图失败：先确认电脑上的程序还在跑，再看这张图有没有离线数据。');
  }
}
function renderMapRec() {
  const box = document.querySelector('#maprec');
  if (!box || !tasksReady) return;
  const list = document.querySelector('#mapreclist');
  const meta = document.querySelector('#maprecmeta');
  const note = document.querySelector('#maprecnote');
  const rec = mapRecommendation();
  if (!rec.rows.length) { box.hidden = true; return; }
  box.hidden = false;
  const top = rec.rows.slice(0, 5);
  meta.textContent = rec.rows.length > top.length ? '共 ' + rec.rows.length + ' 张 · 前 ' + top.length : '共 ' + rec.rows.length + ' 张';
  list.textContent = "";
  top.forEach((row, i) => {
    const li = document.createElement('li');
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'recrow' + (i === 0 ? ' top' : '');
    btn.title = row.names.join('、') + (row.id === mapID ? '（你正在看这张）' : '') + ' · 点一下切到这张图';
    const rk = document.createElement('span'); rk.className = 'rk'; rk.textContent = String(i + 1);
    const nm = document.createElement('span'); nm.className = 'nm'; nm.textContent = mapLabel(row.id);
    const ct = document.createElement('span'); ct.className = 'ct';
    ct.textContent = row.tasks + ' 个任务' + (row.zones ? ' · ' + row.zones + ' 处目标' : '');
    btn.append(rk, nm);
    if (row.id === mapID) { const here = document.createElement('span'); here.className = 'here'; here.textContent = '在这'; btn.append(here); }
    btn.append(ct);
    btn.onclick = () => gotoMap(row.id);
    li.append(btn);
    list.append(li);
  });
  const parts = [];
  if (rec.locked) parts.push('另有 ' + rec.locked + ' 个勾选任务还差前置，先去做前置那张图');
  if (rec.ignored) parts.push(rec.ignored + ' 个任务没写地点，没法算');
  parts.push('按勾选任务统计：任务数多的在前；一个任务横跨几张图会各算一次。');
  note.textContent = parts.join('；');
}

function renderTasks() {
  if (!tasksReady) return;
  renderTaskList();
  renderGear();
  renderQuestMarks();
  renderMapRec();
  renderOverview();
}
fetch('tasks.json').then(r => r.ok ? r.json() : null).then(d => {
  allTasks = (d && d.tasks) || [];
  tasksReady = true;
  taskSig = '';
  renderTasks();
}).catch(() => {});
// 攻略正文（每个目标怎么做、要哪把钥匙、奖励）：从 eftarkov 中文 Wiki 抓下来存在
// task-guides.json，由 tools/fetch-eftarkov-guides.py 生成。文件不在时接口返回 {}，卡片里就不显示这一段。
let taskGuides = {};
fetch('task-guides.json', {cache: 'no-store'}).then(r => r.ok ? r.json() : null).then(d => {
  taskGuides = d || {};
  if (cardTaskId && taskIndex.get(cardTaskId)) openTaskCard(taskIndex.get(cardTaskId));
}).catch(() => {});
// 进度只加载一次不够：截图自动同步是程序在后台改文件，网页察觉不到文件变了，
// 就会出现「截图了界面不动、非要自己点一次扫描才更新」。所以每 3 秒对一次服务端状态，
// 真的不一样才重画；自己正在保存的时候跳过，免得把刚勾的覆盖回去。
let lastStateSig = '', statePollBusy = false;
function stateSigOf(d) {
  return ((d && d.ids) || []).slice().sort().join(',') + '|' + ((d && d.done) || []).slice().sort().join(',');
}
function applyTaskState(d) {
  selectedTasks = new Set((d && d.ids) || []);
  doneTasks = new Set((d && d.done) || []);
  storyActive = new Set((d && d.story) || []);
  storyDone = new Set((d && d.storyDone) || []);
  taskStateReady = true;
  taskSig = '';
  renderTasks();
  // 截图自动同步、手机端改的进度都从这里进来：点位层也要跟着撤掉已完成的任务。
  // 万一点位层还没就绪（数据没加载、DOM 还没铺完），这里失败也不能影响任务列表刷新。
  try { refreshPoiLayers(); } catch (_) {}
}
function pollTaskState() {
  if (statePollBusy || savingNow || saveTimer) return;
  statePollBusy = true;
  fetch('tasks-selected', {cache: 'no-store'})
    .then(r => r.ok ? r.json() : null)
    .then(d => {
      statePollBusy = false;
      if (!d) return;
      const sig = stateSigOf(d);
      if (sig === lastStateSig) return;
      lastStateSig = sig;
      applyTaskState(d);
    })
    .catch(() => { statePollBusy = false; });
}
fetch('tasks-selected', {cache: 'no-store'}).then(r => r.ok ? r.json() : null).then(d => {
  lastStateSig = stateSigOf(d);
  applyTaskState(d);
}).catch(() => {});
setInterval(pollTaskState, 3000);
// 窗口被游戏挡在后面时浏览器会把定时器节流（最慢一分钟才跑一次），
// 所以一露脸就立刻对一次，免得刚从游戏切回来还看着旧数字。
document.addEventListener('visibilitychange', () => { if (!document.hidden) pollTaskState(); });
window.addEventListener('focus', pollTaskState);
const manual = document.querySelector('#manual');
const floorBar = document.querySelector('#floorbar');
let floorSig = '', manualFloor = '', floorBusy = false;
function floorButtons() { return [...floorBar.querySelectorAll('button')]; }
function updateFloorButtons(map) {
  const floors = (map && map.Floors) || [];
  if (floors.length < 2) {
    floorBar.hidden = true;
    return;
  }
  const sig = floors.map(f => floorKeyOf(f) + '|' + (f.Name || '')).join(',');
  if (sig !== floorSig) {
    floorSig = sig;
    for (const b of floorButtons()) b.remove();
    const add = (label, key) => {
      const b = document.createElement('button');
      b.type = 'button';
      b.textContent = label;
      b.title = label;
      b.dataset.key = key;
      b.onclick = () => chooseFloor(key);
      floorBar.append(b);
    };
    add('自动', '');
    for (const f of floors) add(f.Name || f.Image, floorKeyOf(f));
  }
  floorBar.hidden = false;
  for (const b of floorButtons()) b.classList.toggle('on', (b.dataset.key || '') === (manualFloor || ''));
}
async function chooseFloor(key) {
  if (floorBusy || (key || '') === (manualFloor || '')) return;
  floorBusy = true;
  floorBar.classList.add('busy');
  try {
    const response = await fetch('manual-floor?id=' + encodeURIComponent(key), {method:'POST'});
    if (!response.ok) throw new Error('HTTP ' + response.status);
    refresh();
  } catch {
    window.alert('楼层切换失败，请检查电脑程序是否还在运行。');
  } finally {
    setTimeout(() => { floorBusy = false; floorBar.classList.remove('busy'); }, 400);
  }
}
{
  const choices = MAP_NAMES;
  for (const [id, name] of Object.entries(choices)) manual.add(new Option(name,id));
  document.querySelector('#map-choice').hidden = false;
  manual.onchange = async () => {
    manual.disabled = true;
    try {
      const response = await fetch('manual-map?id=' + encodeURIComponent(manual.value), {method:'POST'});
      if (!response.ok) throw new Error();
      refresh();
    } catch {
      window.alert('地图设置失败，请检查电脑程序是否仍在运行。');
    } finally {
      manual.disabled = false;
    }
  };
}
let stopped = false;
let generation = 0;
let pending;
function render(position, message, folder = '', map = {}, id = '') {
  mapID = id;
  if (id !== lastViewMap) { lastViewMap = id; resetView(); }
  lastPosition = position;
  currentMapObj = map;
  renderSummary();
  renderKeys();
  updateFloorButtons(map);
  floorImage = map.Image || '';
  floorKey = floorKeyOf(map);
  if (floorKey !== lastFloorKey) {
    lastFloorKey = floorKey;
    measurePts = [];
    if (guideTo && guideTo.f && guideTo.f !== floorKey) guideTo = null;
  }
  renderExtracts();
  renderDoors();
  for (const name of Object.keys(poiFiles)) renderDots(name);
  renderTasks();
  updateCounts();
  title.textContent = map.Title ? '塔科夫 · ' + map.Title + (map.Name ? ' · ' + map.Name : '') : '塔科夫 · 自动切图';
  showBase(map);
  if (map.Image) screenEl.style.width =
    `min(100%, calc((100vh - 150px) * ${map.Width / map.Height}))`;
  const off = position && (position.U < 0 || position.U > 1 || position.V < 0 || position.V > 1);
  if (position) marker.removeAttribute('hidden');
  else marker.setAttribute('hidden', '');
  let note = message;
  if (off) {
    const su = Math.max(Math.abs(map.A || 0), Math.abs(map.B || 0)) || 1;
    const sv = Math.max(Math.abs(map.D || 0), Math.abs(map.E || 0)) || 1;
    const overU = position.U < 0 ? -position.U : Math.max(0, position.U - 1);
    const overV = position.V < 0 ? -position.V : Math.max(0, position.V - 1);
    note = `坐标在底图外约 ${Math.round(Math.max(overU / su, overV / sv))} 米，箭头贴在边框上。`;
  }
  statusLine.textContent = note;
  detail.textContent = position ? `X ${position.X} · Y ${position.Y} · Z ${position.Z} · 图上 ${(position.U * 100).toFixed(1)}%, ${(position.V * 100).toFixed(1)}% | ${position.Name}` : folder;
  if (position) {
    marker.style.opacity = off ? 0.6 : 1;
    const pad = 0.022;
    marker.style.left = `${Math.min(1 - pad, Math.max(pad, position.U)) * 100}%`;
    marker.style.top = `${Math.min(1 - pad, Math.max(pad, position.V)) * 100}%`;
    marker.style.transform = `translate(-50%, -50%) rotate(${position.Angle}deg) scale(var(--inv,1))`;
  }
  updateTrack(position);
  renderNearby();
  drawOverlay();
  routeTick();
}
/* ===== 测距 · 指引线 · 本局轨迹 · 最近撤离点 · 点位详情 ===== */
let currentMapObj = {};
let raidKey = '';
let track = [];
let measureOn = false;
let measurePts = [];
let guideTo = null;
let lastFloorKey = '';
let dragMoved = false;
const overlaySvg = document.querySelector('#overlay');
const labelsBox = document.querySelector('#mlabels');
const popover = document.querySelector('#popover');
const exitTip = document.querySelector('#extip');
let hoverSwitch = null;
const nearBox = document.querySelector('#nearby');
const nearList = document.querySelector('#nearlist');
const measureBtn = document.querySelector('#measure');
const NS = 'http://www.w3.org/2000/svg';
function numOf(map, key) { const v = Number(map && map[key]); return Number.isFinite(v) ? v : 0; }
// 图上的 u/v 比例反推游戏世界 x/z（maps.json 里 A..F 的仿射逆变换）。
function toWorld(map, u, v) {
  const A = numOf(map, 'A'), B = numOf(map, 'B'), C = numOf(map, 'C');
  const D = numOf(map, 'D'), E = numOf(map, 'E'), F = numOf(map, 'F');
  const det = A * E - B * D;
  const du = u - C, dv = v - F;
  if (Math.abs(det) < 1e-9) return {x: du, z: dv};
  return {x: (E * du - B * dv) / det, z: (A * dv - D * du) / det};
}
function metersBetween(map, a, b) {
  const p = toWorld(map, a.u, a.v), q = toWorld(map, b.u, b.v);
  return Math.hypot(p.x - q.x, p.z - q.z);
}
function fmtM(m) { return m >= 100 ? Math.round(m) + ' m' : m >= 10 ? m.toFixed(0) + ' m' : m.toFixed(1) + ' m'; }
function svgEl(tag, attrs) {
  const node = document.createElementNS(NS, tag);
  for (const k in attrs) node.setAttribute(k, attrs[k]);
  return node;
}
function addLabel(u, v, text) {
  const d = document.createElement('div');
  d.className = 'mlabel';
  d.textContent = text;
  d.style.left = (u * 100) + '%';
  d.style.top = (v * 100) + '%';
  labelsBox.append(d);
}
function drawOverlay() {
  if (!overlaySvg) return;
  overlaySvg.replaceChildren();
  labelsBox.replaceChildren();
  // 本局走过的路线
  if (layerOn('track') && track.length > 1) {
    const pts = track.filter(p => p.f === floorKey);
    if (pts.length > 1) {
      overlaySvg.append(svgEl('polyline', {
        points: pts.map(p => (p.u * poiW).toFixed(1) + ',' + (p.v * poiH).toFixed(1)).join(' '),
        fill: 'none', stroke: '#ff9a6b', 'stroke-width': '2', 'stroke-opacity': '0.7',
        'stroke-linejoin': 'round', 'stroke-linecap': 'round', 'vector-effect': 'non-scaling-stroke'}));
    }
  }
  // 到撤离点的指引线
  if (guideTo && lastPosition) {
    const a = {u: lastPosition.U, v: lastPosition.V}, b = guideTo;
    overlaySvg.append(svgEl('line', {
      x1: (a.u * poiW).toFixed(1), y1: (a.v * poiH).toFixed(1),
      x2: (b.u * poiW).toFixed(1), y2: (b.v * poiH).toFixed(1),
      stroke: '#ffd166', 'stroke-width': '2', 'stroke-dasharray': '5 4',
      'vector-effect': 'non-scaling-stroke', opacity: '0.95'}));
    addLabel((a.u + b.u) / 2, (a.v + b.v) / 2, fmtM(metersBetween(currentMapObj, a, b)));
  }
  // 悬停撤离点：画到开关的虚线 + 开关标签
  if (hoverSwitch) {
    const a = hoverSwitch.from, s = hoverSwitch.sw;
    overlaySvg.append(svgEl('line', {
      x1: (a.u * poiW).toFixed(1), y1: (a.v * poiH).toFixed(1),
      x2: (s.u * poiW).toFixed(1), y2: (s.v * poiH).toFixed(1),
      stroke: '#ffd166', 'stroke-width': '1.6', 'stroke-dasharray': '4 4',
      'vector-effect': 'non-scaling-stroke', opacity: '0.85'}));
    overlaySvg.append(svgEl('circle', {
      cx: (s.u * poiW).toFixed(1), cy: (s.v * poiH).toFixed(1), r: (5.6 * poiPer() / view.z).toFixed(2),
      fill: '#ffd166', 'fill-opacity': '0.9', stroke: '#3a2a06', 'stroke-width': '0.2'}));
    addLabel(s.u, s.v + 0.022, s.n + ' · ' + fmtM(metersBetween(currentMapObj, a, s)));
  }
  // 测距
  if (measurePts.length) {
    overlaySvg.append(svgEl('polyline', {
      points: measurePts.map(p => (p.u * poiW).toFixed(1) + ',' + (p.v * poiH).toFixed(1)).join(' '),
      fill: 'none', stroke: '#5cc9f5', 'stroke-width': '2', 'vector-effect': 'non-scaling-stroke'}));
    for (const p of measurePts) overlaySvg.append(svgEl('circle', {
      cx: (p.u * poiW).toFixed(1), cy: (p.v * poiH).toFixed(1), r: (4.0 * poiPer() / view.z).toFixed(2), fill: '#5cc9f5'}));
    if (measurePts.length === 2) {
      addLabel((measurePts[0].u + measurePts[1].u) / 2, (measurePts[0].v + measurePts[1].v) / 2,
        fmtM(metersBetween(currentMapObj, measurePts[0], measurePts[1])));
    } else {
      addLabel(measurePts[0].u, measurePts[0].v, '再点一下');
    }
  }
}
function updateTrack(position) {
  if (!position || !mapID) return;
  if (raidKey !== lastTrackKey) { lastTrackKey = raidKey; track = []; }
  const last = track[track.length - 1];
  if (last && Math.hypot(position.X - last.x, position.Z - last.z) < 0.4) return;
  track.push({u: position.U, v: position.V, x: position.X, z: position.Z, f: floorKey});
  if (track.length > 4000) track.splice(0, track.length - 4000);
}
let lastTrackKey = '';
function renderNearby() {
  if (!lastPosition || !mapID) { nearBox.hidden = true; nearList.replaceChildren(); return; }
  const all = (extractData[mapID] || []).filter(pin => pin.image === floorImage);
  const pins = all.filter(exitUsable);
  const nearHead = nearBox.querySelector('h2');
  if (nearHead) nearHead.textContent = '最近的撤离点 · ' + sideName(raidSide);
  if (!all.length) { nearBox.hidden = true; nearList.replaceChildren(); return; }
  if (!pins.length) {
    nearBox.hidden = false;
    const none = document.createElement('li');
    none.className = 'note';
    none.textContent = '这一层 ' + all.length + ' 个撤离点里没有 ' + sideName(raidSide) + ' 能用的';
    nearList.replaceChildren(none);
    return;
  }
  const here = {u: lastPosition.U, v: lastPosition.V};
  const rows = pins.map(pin => ({pin, d: metersBetween(currentMapObj, here, pin)}))
    .sort((a, b) => a.d - b.d).slice(0, 4);
  nearBox.hidden = false;
  nearList.replaceChildren(...rows.map(({pin, d}) => {
    const li = document.createElement('li');
    const facet = pin.faction === 'scav' || pin.faction === 'shared' ? pin.faction : 'pmc';
    const pref = isPreferred(pin);
    li.className = facet + (pref ? ' pref' : '');
    const dot = document.createElement('i');
    dot.className = 'dot';
    const nm = document.createElement('span');
    nm.className = 'nm';
    nm.textContent = (pref ? '★ ' : '') + pin.name;
    nm.title = pref ? '再点一次取消指定这个撤离点' : '点一下把这个撤离点指定为路线终点';
    nm.style.cursor = 'pointer';
    nm.onclick = () => setPreferExit(pin);
    const mt = document.createElement('span');
    mt.className = 'mt';
    mt.textContent = fmtM(d);
    let condBtn = null;
    if (!exitUncond(pin)) {
      condBtn = document.createElement('button');
      const ok = condOk.has(pin.name);
      condBtn.textContent = ok ? '条件✓' : '条件?';
      condBtn.title = ok ? '这一局已算它条件满足（再点取消）' : '点一下表示这一局它的条件（钱/纸条/开关/信号弹/合作）已经满足，路线才把它当终点';
      if (ok) condBtn.classList.add('on');
      condBtn.onclick = () => toggleCond(pin);
    }
    const btn = document.createElement('button');
    const on = guideTo && guideTo.name === pin.name;
    btn.textContent = on ? '收起线' : '连线';
    if (on) btn.classList.add('on');
    btn.onclick = () => setGuide(pin);
    li.append(dot, nm, mt);
    if (condBtn) li.append(condBtn);
    li.append(btn);
    const needTxt = Array.isArray(pin.need) ? pin.need : [];
    if (needTxt.length || pin.sw) {
      li.title = needTxt.join('\n') + (pin.sw ? (needTxt.length ? '\n' : '') + '开关：' + pin.sw.n : '');
    }
    return li;
  }));
}
function setGuide(pin) {
  if (guideTo && guideTo.name === pin.name) guideTo = null;
  else guideTo = {name: pin.name, u: pin.u, v: pin.v, f: floorKey};
  drawOverlay();
  renderNearby();
}
function setMeasure(on) {
  measureOn = on;
  measureBtn.classList.toggle('on', on);
  measureBtn.textContent = on ? '量距 · 点两下' : '量距';
  if (!on) measurePts = [];
  screenEl.style.cursor = on ? 'crosshair' : '';
  drawOverlay();
}
measureBtn.onclick = () => setMeasure(!measureOn);
screenEl.addEventListener('click', e => {
  if (!measureOn || dragMoved) return;
  if (e.target.closest('#zoombar, #floorbar, #popover')) return;
  const r = screenEl.getBoundingClientRect();
  const u = (e.clientX - r.left - view.x) / view.z / r.width;
  const v = (e.clientY - r.top - view.y) / view.z / r.height;
  if (u < 0 || u > 1 || v < 0 || v > 1) return;
  if (measurePts.length >= 2) measurePts = [];
  measurePts.push({u, v});
  drawOverlay();
});
function hidePopover() { popover.hidden = true; }
function factionText(facet) {
  return facet === 'scav' ? '仅 Scav 可用' : facet === 'shared' ? 'PMC / Scav 共用' : '仅 PMC 可用';
}
function exitNeed(el) {
  try { return JSON.parse(el.dataset.need || '[]'); } catch { return []; }
}
function exitSwitch(el) {
  try { return JSON.parse(el.dataset.sw || 'null'); } catch { return null; }
}
// 悬停撤离点：浮层显示阵营、需求流程（开关 / 需要携带的道具 / 合作），
// 有开关的还会在图上画一条虚线指到开关，并标出距离。
function showExitTip(el, ev) {
  const facet = el.dataset.faction;
  const exitPt = {u: Number(el.dataset.u), v: Number(el.dataset.v)};
  const need = exitNeed(el);
  const sw = exitSwitch(el);
  exitTip.replaceChildren();
  const head = document.createElement('b');
  head.textContent = el.dataset.name || (el.textContent || '').trim();
  const fl = document.createElement('div');
  fl.className = 'f';
  fl.textContent = factionText(facet) + (lastPosition
    ? ' · 直线 ' + fmtM(metersBetween(currentMapObj, {u: lastPosition.U, v: lastPosition.V}, exitPt)) : '');
  exitTip.append(head, fl);
  if (need.length) {
    const ul = document.createElement('ul');
    for (const t of need) {
      const li = document.createElement('li');
      li.textContent = t;
      ul.append(li);
    }
    exitTip.append(ul);
  } else {
    const none = document.createElement('div');
    none.className = 'none';
    none.textContent = '直接走过去即可，没有额外流程。';
    exitTip.append(none);
  }
  if (sw) {
    const swr = document.createElement('div');
    swr.className = 'swr';
    swr.textContent = sw.n + ' 距此 ' + fmtM(metersBetween(currentMapObj, exitPt, sw));
    exitTip.append(swr);
  }
  exitTip.hidden = false;
  exitTip.style.left = '0px';
  exitTip.style.top = '0px';
  const r = screenEl.getBoundingClientRect();
  const tr = exitTip.getBoundingClientRect();
  let x = ev.clientX - r.left - tr.width / 2;
  let y = ev.clientY - r.top - tr.height - 14;
  if (y < 4) y = ev.clientY - r.top + 18;
  x = Math.min(Math.max(4, x), Math.max(4, r.width - tr.width - 4));
  y = Math.min(Math.max(4, y), Math.max(4, r.height - tr.height - 4));
  exitTip.style.left = x + 'px';
  exitTip.style.top = y + 'px';
  hoverSwitch = sw ? {from: exitPt, sw} : null;
  drawOverlay();
}
function hideExitTip() {
  if (exitTip.hidden && !hoverSwitch) return;
  exitTip.hidden = true;
  if (hoverSwitch) {
    hoverSwitch = null;
    drawOverlay();
  }
}
mapEl.addEventListener('pointerover', e => {
  const el = e.target.closest('.exit');
  if (el) showExitTip(el, e);
});
mapEl.addEventListener('pointerout', e => {
  const el = e.target.closest('.exit');
  if (!el || el.contains(e.relatedTarget)) return;
  hideExitTip();
});
function showPopover(el, ev) {
  const r = screenEl.getBoundingClientRect();
  popover.replaceChildren();
  const head = document.createElement('b');
  head.textContent = el.dataset.name || el.title || (el.textContent || '').trim();
  const row = document.createElement('div');
  row.className = 'prow';
  popover.append(head, row);
  if (el.classList.contains('exit')) {
    const facet = el.dataset.faction;
    const exitPt = {u: Number(el.dataset.u), v: Number(el.dataset.v)};
    const dist = lastPosition ? ' · 直线 ' + fmtM(metersBetween(currentMapObj, {u: lastPosition.U, v: lastPosition.V}, exitPt)) : '';
    row.textContent = factionText(facet) + dist;
    const need = exitNeed(el);
    if (need.length) {
      const ul = document.createElement('ul');
      for (const t of need) {
        const li = document.createElement('li');
        li.textContent = t;
        ul.append(li);
      }
      popover.append(ul);
    }
    const sw = exitSwitch(el);
    if (sw) {
      const swr = document.createElement('div');
      swr.className = 'prow';
      swr.textContent = '开关：' + sw.n + ' · 距此 ' + fmtM(metersBetween(currentMapObj, exitPt, sw));
      popover.append(swr);
    }
    const btn = document.createElement('button');
    btn.textContent = '画出指引线';
    btn.onclick = () => {
      setGuide({name: el.dataset.name, u: exitPt.u, v: exitPt.v, f: floorKey});
      hidePopover();
    };
    popover.append(btn);
  } else if (el.classList.contains('kdoor')) {
    row.textContent = '需要钥匙才能打开';
  } else {
    row.textContent = '任务目标区域（右栏可勾选 / 取消）';
  }
  popover.hidden = false;
  popover.style.left = '0px';
  popover.style.top = '0px';
  const pr = popover.getBoundingClientRect();
  let x = ev.clientX - r.left + 10, y = ev.clientY - r.top + 12;
  x = Math.min(Math.max(4, x), Math.max(4, r.width - pr.width - 4));
  y = Math.min(Math.max(4, y), Math.max(4, r.height - pr.height - 4));
  popover.style.left = x + 'px';
  popover.style.top = y + 'px';
}
mapEl.addEventListener('click', e => {
  if (dragMoved || measureOn) return;
  const el = e.target.closest('.exit, .kdoor, .qpin');
  if (!el) { hidePopover(); return; }
  showPopover(el, e);
});
popover.addEventListener('click', e => e.stopPropagation());
document.addEventListener('keydown', e => {
  const t = e.target;
  const typing = t && (t.tagName === 'INPUT' || t.tagName === 'TEXTAREA' || t.tagName === 'SELECT' || t.isContentEditable);
  if (e.key === 'Escape') {
    if (overVisible) { closeOverview(); return; }
    if (typing) { t.blur(); return; }
    hidePopover();
    closeTaskCard();
    if (measureOn) setMeasure(false);
    if (guideTo) { guideTo = null; drawOverlay(); renderNearby(); }
    return;
  }
  if (typing || e.metaKey || e.ctrlKey || e.altKey) return;
  const key = e.key.toLowerCase();
  if (key === 'f') fsBtn.click();
  else if (key === 'l') document.querySelector('#locate').click();
  else if (key === 'm') setMeasure(!measureOn);
  else if (key === 'n') document.querySelector('#minimap').click();
  else if (key === 'o') { if (overVisible) closeOverview(); else openOverview(); }
  else if (key === 'r') document.querySelector('#routebtn').click();
  else if (key === 't') {
    const box = layerBoxes.find(b => b.dataset.layer === 'track');
    if (box) { box.checked = !box.checked; box.onchange(); }
  } else if (e.key === '/') {
    e.preventDefault();
    document.querySelector('#tasksearch').focus();
  }
});
async function refresh() {
  clearTimeout(pending);
  const request = ++generation;
  try {
    const response = await fetch('position', {cache:'no-store'});
    if (!response.ok) throw new Error('HTTP ' + response.status);
    const data = await response.json();
    raidKey = data.ID + '|' + (data.Raid || '');
    if (raidKey !== condRaid) { condRaid = raidKey; condOk.clear(); }
    applyDetectedSide(data.Side);
    manualFloor = data.ManualFloor || '';
    if (request !== generation) return;
    if (!manual.disabled) {
      manual.value = data.Manual || '';
      manual.options[0].textContent = !data.Manual && data.Map && data.Map.Title
        ? '自动切图 · ' + data.Map.Title : '自动切图';
    }
    if (data.LogError) render(null, '无法读取游戏日志。请设置 logs-folder.txt 后重启。', data.Logs || data.LogError);
    else if (!data.ID) render(null, '等待进入战局…', data.Logs);
    else if (data.Previous) render(null, '上一局的地图（' + (data.Map.Title || '') + '）· 开一局后自动切图。', data.Folder, data.Map, data.ID);
    else if (!data.Map.Image) render(null, '已识别地图，但这一版还没有它的定位底图。', data.ID);
    else render(data.Position, data.Error ? '无法读取截图文件夹，请检查路径。' :
      data.Position ? (data.Manual ? '手动选图 · 最新截图位置（请确认截图属于此地图）' : '当前战局 · 最新截图位置') : '已切图，等待本局截图…', data.Folder, data.Map, data.ID);
  } catch {
    if (request === generation) render(null, '连接中断，请检查程序窗口是否仍在运行。');
  }
  if (request === generation && !stopped) pending = setTimeout(refresh, 750);
}
document.querySelector('#locate').onclick = () => {
  if (!lastPosition) {
    statusLine.textContent = '还没有本局截图位置，进战局后按截图键截一张再点（也可以在左边的「自动截图定位」里打开自动截图）。';
    return;
  }
  const rect = screenEl.getBoundingClientRect();
  const pad = 0.022;
  const u = Math.min(1 - pad, Math.max(pad, lastPosition.U));
  const v = Math.min(1 - pad, Math.max(pad, lastPosition.V));
  view.z = Math.max(view.z, 4);
  view.x = rect.width / 2 - u * rect.width * view.z;
  view.y = rect.height / 2 - v * rect.height * view.z;
  clampView();
  applyView();
  marker.classList.remove('flash');
  void marker.offsetWidth;
  marker.classList.add('flash');
};
let miniWin = null;
// 原生窗口模式（WebView2）里没有 Document PiP，改用程序自己的置顶小窗：
// Go 端 /mini-window/toggle 起一个独立进程，开 always-on-top 的小地图窗口，再点一次关闭。
const appWindow = new URLSearchParams(location.search).get('app') === 'window';
const miniBtn = document.querySelector('#minimap');
miniBtn.onclick = async () => {
  if (appWindow) {
    try {
      const res = await fetch('/mini-window/toggle', { method: 'POST' });
      const data = await res.json();
      if (data.error) { alert('小地图打不开：' + data.error); return; }
      statusLine.textContent = data.open
        ? '小地图已置顶：滚轮缩放、拖动平移、双击复位；再点一次「小地图」关闭。'
        : '小地图已关闭。';
    } catch (err) {
      alert('小地图打不开：' + (err && err.message ? err.message : err));
    }
    return;
  }
  const dpp = window.documentPictureInPicture;
  if (!dpp || typeof dpp.requestWindow !== 'function') {
    const pop = window.open('mini', 'tarkov-mini', 'width=380,height=440');
    if (!pop) alert('浏览器拦截了弹出窗口。真正的置顶小窗需要 Chrome / Edge 的画中画支持；其它浏览器只能开普通小窗（不会置顶）。');
    else statusLine.textContent = '已打开小地图窗口（这个浏览器不支持画中画置顶，窗口不会浮在最上层）。';
    return;
  }
  if (miniWin && !miniWin.closed) { miniWin.close(); miniWin = null; return; }
  try {
    const win = await dpp.requestWindow({ width: 400, height: 440 });
    miniWin = win;
    const doc = win.document;
    doc.title = '塔科夫小地图';
    const style = doc.createElement('style');
    style.textContent = 'html,body{margin:0;height:100%;background:#0b1418;overflow:hidden}iframe{border:0;width:100%;height:100%;display:block}';
    doc.head.append(style);
    const frame = doc.createElement('iframe');
    frame.src = 'mini';
    frame.title = '塔科夫小地图';
    doc.body.append(frame);
    win.addEventListener('pagehide', () => { miniWin = null; });
    statusLine.textContent = '小地图已置顶：滚轮缩放、拖动平移、双击复位；再点一次「小地图」关闭。';
  } catch (err) {
    alert('小地图打不开：' + (err && err.message ? err.message : err));
  }
};
const fsBtn = document.querySelector('#fullscreen');
const stageEl = document.querySelector('#stage');
fsBtn.onclick = async () => {
  try {
    if (document.fullscreenElement) await document.exitFullscreen();
    else await stageEl.requestFullscreen();
  } catch {
    statusLine.textContent = '这个浏览器不支持全屏（手机 Safari 常见），可以直接把页面放大看。';
  }
};
document.addEventListener('fullscreenchange', () => {
  fsBtn.textContent = document.fullscreenElement ? '退出全屏' : '全屏';
});
/* ===== 路线规划：进行中的任务 + 当前位置 + 最近的撤离点 ===== */
const routeSvg = document.querySelector('#routesvg');
const routePins = document.querySelector('#routePins');
const routeBtn = document.querySelector('#routebtn');
const routePanel = document.querySelector('#routepanel');
const routeListEl = document.querySelector('#routelist');
const routeMetaEl = document.querySelector('#routemeta');
const routeNoteEl = document.querySelector('#routenote');
const ROUTE_MPS = 4.6;
const NAV = { masks: new Map(), pending: new Map(), limit: 8 };
let routeOn = false, routeBusy = false, routeTimer = null, routeCalc = null;
// 小地图那边要的线（routeOnByWant）和用户自己关掉的时间（routeClosedByUserAt）：
// 以前只做「want 就打开」，用户/小地图关掉之后没人往后端说，轮询又把它开回来。
let routeOnByWant = false, routeClosedByUserAt = 0;

function navKey() { return mapID + '|' + floorKey; }

function navBuild() {
  const holder = document.querySelector('#mapsvg');
  const svgNode = holder && !holder.hidden ? holder.querySelector('svg') : null;
  const imgNode = document.querySelector('#map > img');
  let src = '', nw = 0, nh = 0, vector = false;
  if (svgNode) {
    const vb = svgNode.viewBox && svgNode.viewBox.baseVal;
    nw = (vb && vb.width) || 1000;
    nh = (vb && vb.height) || 1000;
    vector = true;
    src = URL.createObjectURL(new Blob([new XMLSerializer().serializeToString(svgNode.cloneNode(true))], { type: 'image/svg+xml' }));
  } else if (imgNode && imgNode.complete && imgNode.naturalWidth) {
    nw = imgNode.naturalWidth;
    nh = imgNode.naturalHeight;
    src = imgNode.currentSrc || imgNode.src;
  }
  if (!src || !nw || !nh) return Promise.resolve(null);
  const t0 = performance.now();
  const W = 1600, H = Math.max(1, Math.round(W * nh / nw));
  return new Promise(resolve => {
    const img = new Image();
    img.onload = () => {
      try {
        const cv = document.createElement('canvas');
        cv.width = W; cv.height = H;
        const ctx = cv.getContext('2d', { willReadFrequently: true });
        ctx.fillStyle = '#000';
        ctx.fillRect(0, 0, W, H);
        ctx.drawImage(img, 0, 0, W, H);
        const data = ctx.getImageData(0, 0, W, H).data;
        const w2 = W >> 1, h2 = H >> 1;
        const mask = new Uint8Array(w2 * h2);
        for (let y = 0; y < h2; y++) {
          for (let x = 0; x < w2; x++) {
            let ok = 1;
            for (let dy = 0; dy < 2 && ok; dy++) {
              for (let dx = 0; dx < 2 && ok; dx++) {
                const i = ((y * 2 + dy) * W + (x * 2 + dx)) * 4;
                const r = data[i], g = data[i + 1], b = data[i + 2];
                const lum = 0.299 * r + 0.587 * g + 0.114 * b;
                const water = b > 120 && b > g + 20 && g > r + 15;
                if (lum < 26 || water) ok = 0;
              }
            }
            mask[y * w2 + x] = ok;
          }
        }
        if (vector && src.startsWith('blob:')) URL.revokeObjectURL(src);
        resolve({ W: w2, H: h2, mask, vector, ms: Math.round(performance.now() - t0) });
      } catch (err) {
        resolve(null);
      }
    };
    img.onerror = () => resolve(null);
    img.src = src;
  });
}

function navMaskLoad() {
  const key = navKey();
  const ready = NAV.masks.get(key);
  if (ready) return Promise.resolve(ready);
  if (NAV.pending.has(key)) return NAV.pending.get(key);
  const job = navBuild().then(nav => {
    NAV.pending.delete(key);
    if (nav) {
      nav.key = key;
      NAV.masks.set(key, nav);
      while (NAV.masks.size > NAV.limit) {
        const oldest = NAV.masks.keys().next();
        if (oldest.done || oldest.value === key) break;
        NAV.masks.delete(oldest.value);
      }
    }
    return nav;
  }).catch(() => { NAV.pending.delete(key); return null; });
  NAV.pending.set(key, job);
  return job;
}

function navNearFree(nav, cx, cy, maxR) {
  const W = nav.W, H = nav.H, mask = nav.mask;
  cx = Math.min(W - 1, Math.max(0, cx));
  cy = Math.min(H - 1, Math.max(0, cy));
  if (mask[cy * W + cx]) return [cx, cy];
  for (let r = 1; r <= maxR; r++) {
    for (let dy = -r; dy <= r; dy++) {
      for (let dx = -r; dx <= r; dx++) {
        if (Math.abs(dx) !== r && Math.abs(dy) !== r) continue;
        const x = cx + dx, y = cy + dy;
        if (x < 0 || y < 0 || x >= W || y >= H) continue;
        if (mask[y * W + x]) return [x, y];
      }
    }
  }
  return null;
}

function navAstar(nav, start, goal, opts) {
  const W = nav.W, H = nav.H, mask = nav.mask;
  const sx = start[0], sy = start[1], tx = goal[0], ty = goal[1];
  const wallCost = opts && opts.wallCost ? opts.wallCost : 0;
  const maxWalls = opts && opts.maxWalls ? opts.maxWalls : 0;
  const size = W * H;
  const gScore = new Float32Array(size).fill(Infinity);
  const from = new Int32Array(size).fill(-1);
  const closed = new Uint8Array(size);
  const walls = new Uint8Array(size);
  const heapF = [], heapI = [];
  function push(f, i) {
    heapF.push(f); heapI.push(i);
    let c = heapF.length - 1;
    while (c > 0) {
      const p = (c - 1) >> 1;
      if (heapF[p] <= heapF[c]) break;
      let tf = heapF[p]; heapF[p] = heapF[c]; heapF[c] = tf;
      let ti = heapI[p]; heapI[p] = heapI[c]; heapI[c] = ti;
      c = p;
    }
  }
  function pop() {
    const top = [heapF[0], heapI[0]];
    const lf = heapF.pop(), li = heapI.pop();
    if (heapF.length) {
      heapF[0] = lf; heapI[0] = li;
      let c = 0;
      for (;;) {
        const l = c * 2 + 1, r = l + 1;
        let b = c;
        if (l < heapF.length && heapF[l] < heapF[b]) b = l;
        if (r < heapF.length && heapF[r] < heapF[b]) b = r;
        if (b === c) break;
        let tf = heapF[b]; heapF[b] = heapF[c]; heapF[c] = tf;
        let ti = heapI[b]; heapI[b] = heapI[c]; heapI[c] = ti;
        c = b;
      }
    }
    return top;
  }
  function heur(x, y) {
    const dx = Math.abs(x - tx), dy = Math.abs(y - ty);
    return dx + dy + (Math.SQRT2 - 2) * Math.min(dx, dy);
  }
  const s = sy * W + sx;
  gScore[s] = 0;
  push(heur(sx, sy), s);
  const dirs = [[1, 0, 1], [-1, 0, 1], [0, 1, 1], [0, -1, 1], [1, 1, Math.SQRT2], [1, -1, Math.SQRT2], [-1, 1, Math.SQRT2], [-1, -1, Math.SQRT2]];
  let guard = 0;
  const goalIdx = ty * W + tx;
  while (heapF.length) {
    const cur = pop()[1];
    if (closed[cur]) continue;
    closed[cur] = 1;
    if (cur === goalIdx) {
      const out = [];
      for (let p = cur; p !== -1; p = from[p]) out.push([p % W, (p / W) | 0]);
      return out.reverse();
    }
    if (++guard > 300000) break;
    const cx = cur % W, cy = (cur / W) | 0;
    for (let k = 0; k < dirs.length; k++) {
      const dx = dirs[k][0], dy = dirs[k][1];
      const nx = cx + dx, ny = cy + dy;
      if (nx < 0 || ny < 0 || nx >= W || ny >= H) continue;
      const ni = ny * W + nx;
      if (closed[ni]) continue;
      const solid = !mask[ni];
      const extra = solid ? 1 : 0;
      if (solid && (!wallCost || walls[cur] + 1 > maxWalls)) continue;
      if (dx && dy && (!mask[cy * W + nx] || !mask[ny * W + cx])) {
        if (!wallCost) continue;
        if (walls[cur] + extra + 1 > maxWalls) continue;
      }
      const ng = gScore[cur] + dirs[k][2] * (solid ? wallCost : 1);
      if (ng < gScore[ni]) {
        gScore[ni] = ng;
        from[ni] = cur;
        walls[ni] = walls[cur] + extra;
        push(ng + heur(nx, ny), ni);
      }
    }
  }
  return null;
}

function navSimplify(pts, eps) {
  if (pts.length < 3) return pts;
  const keep = new Uint8Array(pts.length);
  keep[0] = 1;
  keep[pts.length - 1] = 1;
  const stack = [[0, pts.length - 1]];
  while (stack.length) {
    const seg = stack.pop();
    const a = seg[0], b = seg[1];
    const ax = pts[a][0], ay = pts[a][1], bx = pts[b][0], by = pts[b][1];
    const vx = bx - ax, vy = by - ay;
    const len = Math.hypot(vx, vy) || 1;
    let best = -1, bestD = 0;
    for (let i = a + 1; i < b; i++) {
      const d = Math.abs((pts[i][0] - ax) * vy - (pts[i][1] - ay) * vx) / len;
      if (d > bestD) { bestD = d; best = i; }
    }
    if (best > 0 && bestD > eps) {
      keep[best] = 1;
      stack.push([a, best], [best, b]);
    }
  }
  return pts.filter((p, i) => keep[i]);
}

function routeTargets() {
  const raw = [];
  const other = new Set();
  for (const task of mapTaskList()) {
    if (!selectedTasks.has(task.id)) continue;
    for (const obj of task.objectives) {
      for (const z of obj.zones) {
        if (z.map !== mapID) continue;
        if (!zoneOnFloor(z) || !z.c) { other.add(task.id); continue; }
        raw.push({ u: z.c[0], v: z.c[1], kind: 'quest', name: task.name, desc: obj.desc, color: taskColor(task), id: task.id });
      }
    }
  }
  const stops = [];
  for (const s of raw) {
    if (stops.some(o => o.id === s.id && metersBetween(currentMapObj, o, s) < 8)) continue;
    stops.push(s);
  }
  return { stops, otherTasks: other.size };
}

function routeOrder(start, stops) {
  const left = stops.slice(), out = [];
  let cur = start;
  while (left.length) {
    let best = 0, bestD = Infinity;
    for (let i = 0; i < left.length; i++) {
      const d = metersBetween(currentMapObj, cur, left[i]);
      if (d < bestD) { bestD = d; best = i; }
    }
    cur = left.splice(best, 1)[0];
    out.push(cur);
  }
  return out;
}

function routeNote(text) {
  if (routeNoteEl) routeNoteEl.textContent = text;
}

async function planRoute() {
  if (!routeOn) return;
  if (!mapID || !lastPosition) {
    routeCalc = null;
    drawRoute();
    paintRoutePanel('还没有本局截图位置。进战局后按截图键截一张，或在左侧打开「自动截图定位」。');
    publishRoute();
    return;
  }
  if (routeBusy) { planRouteSoon(250); return; }
  const key = navKey();
  routeBusy = true;
  if (routeMetaEl) routeMetaEl.textContent = '规划中…';
  try {
    const nav = await navMaskLoad();
    if (!routeOn || key !== navKey() || !lastPosition) return;
    if (!nav) {
      routeCalc = null;
      drawRoute();
      paintRoutePanel('这个底图读不出可行走区域，暂时算不了路线。');
      publishRoute();
      return;
    }
    const W = nav.W, H = nav.H;
    const toCell = p => [
      Math.min(W - 1, Math.max(0, Math.round(p.u * (W - 1)))),
      Math.min(H - 1, Math.max(0, Math.round(p.v * (H - 1))))
    ];
    const start = { u: lastPosition.U, v: lastPosition.V };
    const targets = routeTargets();
    const ordered = routeOrder(start, targets.stops).slice(0, 8);
    const exits = (extractData[mapID] || []).filter(pin => pin.image === floorImage && pin.u >= 0 && pin.v >= 0);
    const usable = exits.filter(exitUsable);
    // 默认只挑「无条件」出口，外加玩家在本局勾了「条件已满足」的；要钱、要纸条、要开关、需要合作的一律先跳过；
    // 玩家在地图上点过的出口优先，实在没有无条件出口才退回全部可用出口。
    const usableFree = usable.filter(condSatisfied);
    const prefPin = preferExitOnFloor();
    const pool = prefPin ? [prefPin].concat(usableFree.filter(p => p !== prefPin))
      : (usableFree.length ? usableFree : usable);
    let broken = 0;
    function legFor(a, b) {
      const sa = navNearFree(nav, toCell(a)[0], toCell(a)[1], 10);
      const gb = navNearFree(nav, toCell(b)[0], toCell(b)[1], 10);
      if (!sa || !gb) return { ok: false, a, b };
      let grid = navAstar(nav, sa, gb);
      let thru = 0;
      if (!grid) {
        grid = navAstar(nav, sa, gb, { wallCost: 16, maxWalls: 2 });
        if (grid) {
          for (const c of grid) if (!nav.mask[c[1] * W + c[0]]) thru++;
        }
      }
      if (!grid) return { ok: false, a, b };
      const pts = navSimplify(grid, 0.6);
      let m = 0;
      for (let i = 1; i < pts.length; i++) {
        const p = toWorld(currentMapObj, (pts[i - 1][0] + 0.5) / W, (pts[i - 1][1] + 0.5) / H);
        const q = toWorld(currentMapObj, (pts[i][0] + 0.5) / W, (pts[i][1] + 0.5) / H);
        m += Math.hypot(q.x - p.x, q.z - p.z);
      }
      return { ok: true, m: Math.round(m), a, b, pts, thru };
    }
    const legs = [];
    let total = 0, cur = start;
    for (const stop of ordered) {
      const leg = legFor(cur, stop);
      legs.push(leg);
      if (leg.ok) total += leg.m; else broken++;
      cur = stop;
    }
    const nearExits = pool.slice().sort((p, q) =>
      metersBetween(currentMapObj, cur, p) - metersBetween(currentMapObj, cur, q)).slice(0, prefPin ? 1 : 4);
    let picked = null;
    for (const ex of nearExits) {
      const leg = legFor(cur, ex);
      if (leg.ok && (!picked || leg.m < picked.leg.m)) picked = { ex, leg };
    }
    if (picked) {
      legs.push(picked.leg);
      total += picked.leg.m;
    } else if (nearExits.length) {
      broken++;
    }
    const stopList = [{ ...start, kind: 'start', name: '当前位置' }].concat(ordered);
    if (picked) stopList.push({ ...picked.ex, kind: 'exit', name: picked.ex.name, faction: picked.ex.faction });
    const thruLegs = legs.filter(lg => lg.ok && lg.thru).length;
    routeCalc = {
      key, sig: routeSig(), W, H, legs, stops: stopList, total, broken, thruLegs,
      vector: nav.vector, otherTasks: targets.otherTasks,
      u: lastPosition.U, v: lastPosition.V, side: raidSide, nExits: pool.length, nExitsAll: exits.length,
      nFree: usableFree.length, prefName: prefPin ? prefPin.name : '',
      prefUsed: !!(picked && prefPin && picked.ex === prefPin),
      checkedName: picked && !exitUncond(picked.ex) && condOk.has(picked.ex.name) ? picked.ex.name : '',
      at: Date.now()
    };
    drawRoute();
    paintRoutePanel();
    publishRoute();
  } finally {
    routeBusy = false;
  }
}

// 小地图（含手机）没法自己算路线：把算好的折线 POST 到 /route，那边轮询同一份数据画。
function publishRoute() {
  const live = routeOn && routeCalc && routeCalc.key === navKey();
  if (!live) {
    fetch('route', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: 'null' }).catch(() => {});
    return;
  }
  const W = routeCalc.W, H = routeCalc.H;
  const segs = [];
  for (const leg of routeCalc.legs) {
    if (!leg.ok) {
      segs.push({ ok: false, pts: [[leg.a.u, leg.a.v], [leg.b.u, leg.b.v]] });
      continue;
    }
    segs.push({ ok: true, pts: leg.pts.map(p => [(p[0] + 0.5) / W, (p[1] + 0.5) / H]) });
  }
  const stops = routeCalc.stops.map(s => ({ u: s.u, v: s.v, kind: s.kind, name: s.name || '' }));
  const end = routeCalc.stops.filter(s => s.kind === 'exit').pop();
  const body = JSON.stringify({ map: mapID, floor: floorImage, floorKey, at: Date.now(),
    total: routeCalc.total, exit: end ? end.name : '', segs, stops });
  fetch('route', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body }).catch(() => {});
}
// 小地图那边 25 秒收不到新数据就不画了，而路线不变时 publishRoute 不会被调用，
// 于是开着小地图看着线，过一会儿线就自己消失了。开着路线时每 10 秒重发一次保鲜。
setInterval(() => { if (routeOn) publishRoute(); }, 10000);

function planRouteSoon(delay) {
  if (!routeOn) return;
  clearTimeout(routeTimer);
  routeTimer = setTimeout(() => { planRoute(); }, delay === undefined ? 150 : delay);
}

function routeTick() {
  if (!routeOn) return;
  if (!mapID || !lastPosition) {
    if (routeCalc) { routeCalc = null; drawRoute(); }
    paintRoutePanel('还没有本局截图位置。进战局后按截图键截一张，或在左侧打开「自动截图定位」。');
    publishRoute();
    return;
  }
  const stale = !routeCalc || routeCalc.key !== navKey() || routeCalc.sig !== routeSig() ||
    metersBetween(currentMapObj, { u: routeCalc.u, v: routeCalc.v }, { u: lastPosition.U, v: lastPosition.V }) > 25;
  if (stale) {
    if (routeCalc && routeCalc.sig !== routeSig()) { routeCalc = null; drawRoute(); paintRoutePanel(); }
    planRouteSoon(300);
  }
}

function routeSig() {
  return Array.from(selectedTasks).sort().join(',') + '|' + mapID + '|' + floorImage + '|' + raidSide;
}

function routeTickSoon() {
  if (!routeOn) return;
  routeCalc = null;
  drawRoute();
  planRouteSoon(150);
}

function drawRoute() {
  if (!routeSvg) return;
  routeSvg.replaceChildren();
  routePins.replaceChildren();
  if (!routeOn || !routeCalc) return;
  const W = routeCalc.W, H = routeCalc.H;
  for (const leg of routeCalc.legs) {
    const a = leg.a, b = leg.b;
    if (!leg.ok) {
      routeSvg.append(svgEl('line', {
        x1: (a.u * 100).toFixed(2), y1: (a.v * 100).toFixed(2),
        x2: (b.u * 100).toFixed(2), y2: (b.v * 100).toFixed(2),
        stroke: '#ff9a6b', 'stroke-width': '1.6', 'stroke-dasharray': '4 4',
        'vector-effect': 'non-scaling-stroke', opacity: '0.7'
      }));
      continue;
    }
    const pts = leg.pts.map(p => ((p[0] + 0.5) / W * 100).toFixed(2) + ',' + ((p[1] + 0.5) / H * 100).toFixed(2)).join(' ');
    routeSvg.append(svgEl('polyline', {
      points: pts, fill: 'none', stroke: '#04120e', 'stroke-width': '5.4',
      'stroke-opacity': '0.55', 'stroke-linejoin': 'round', 'stroke-linecap': 'round',
      'vector-effect': 'non-scaling-stroke'
    }));
    routeSvg.append(svgEl('polyline', {
      points: pts, fill: 'none', stroke: '#7cf7c4', 'stroke-width': '2.6',
      'stroke-linejoin': 'round', 'stroke-linecap': 'round',
      'vector-effect': 'non-scaling-stroke'
    }));
  }
  const ns = 'http://www.w3.org/2000/svg';
  let i = 0;
  routeCalc.stops.forEach(() => { i++; });
  let n = 0;
  for (const s of routeCalc.stops) {
    if (s.kind === 'start') continue;
    n++;
    const pin = document.createElement('span');
    const exit = s.kind === 'exit';
    pin.className = 'rpin' + (exit ? ' end' : '');
    pin.textContent = exit ? '出' : String(n);
    pin.style.left = (s.u * 100) + '%';
    pin.style.top = (s.v * 100) + '%';
    pin.title = exit
      ? s.name + (s.faction === 'scav' ? '（仅 Scav）' : s.faction === 'shared' ? '（PMC / Scav 共用）' : '（仅 PMC）')
      : s.name + '：' + (s.desc || '');
    routePins.append(pin);
  }
}

function fmtEta(meters) {
  const sec = Math.max(1, Math.round(meters / ROUTE_MPS));
  if (sec < 60) return sec + ' 秒';
  const min = Math.floor(sec / 60), rest = sec % 60;
  return min + ' 分' + (rest < 10 ? ' 0' + rest : ' ' + rest) + ' 秒';
}

function paintRoutePanel(errorText) {
  if (!routePanel) return;
  routePanel.hidden = !routeOn;
  if (!routeOn) return;
  if (errorText) {
    routeMetaEl.textContent = '';
    routeListEl.replaceChildren();
    routeNote(errorText);
    return;
  }
  if (!routeCalc) {
    routeMetaEl.textContent = routeBusy ? '规划中…' : '';
    return;
  }
  routeMetaEl.textContent = sideName(routeCalc.side || raidSide) + ' · 合计 ' + fmtM(routeCalc.total) + ' · 约 ' + fmtEta(routeCalc.total);
  const rows = [];
  let acc = 0;
  routeCalc.stops.forEach((s, idx) => {
    const li = document.createElement('li');
    const isStart = s.kind === 'start';
    const isExit = s.kind === 'exit';
    li.className = isStart ? 'start' : isExit ? 'fin' : 'stop';
    const num = document.createElement('b');
    num.textContent = isStart ? '起' : isExit ? '出' : String(idx);
    const nm = document.createElement('span');
    nm.className = 'nm';
    nm.textContent = isStart ? '当前位置（你）' : s.name;
    if (isExit) {
      const tag = document.createElement('span');
      tag.className = 'tag';
      const facet = factionOf(s);
      tag.textContent = facet === 'shared' ? '共用' : facet === 'scav' ? '仅 Scav' : '仅 PMC';
      li.append(num, nm, tag);
      if (routeCalc.prefUsed && s.name === routeCalc.prefName) {
        const star = document.createElement('span');
        star.className = 'tag';
        star.textContent = '★ 指定';
        star.style.color = '#ffd43b';
        star.style.borderColor = '#7a6420';
        li.append(star);
      }
    } else {
      li.append(num, nm);
    }
    if (!isStart) {
      const leg = routeCalc.legs[idx - 1];
      const mt = document.createElement('span');
      mt.className = 'mt';
      mt.textContent = leg && leg.ok ? fmtM(leg.m) + (leg.thru ? ' · 穿门' : '') : '走不通';
      li.append(mt);
      const need = isExit ? exitNeedOf(s) : [];
      if (need.length) li.title = s.name + ' 的要求：' + need.join('；');
      else if (s.desc) li.title = s.desc;
    } else {
      li.title = '截图里的位置';
    }
    rows.push(li);
  });
  routeListEl.replaceChildren(...rows);
  const notes = [];
  if (!routeCalc.stops.some(s => s.kind === 'quest')) notes.push('没有勾选本楼层的任务目标，直接带你到最近的' + sideName(routeCalc.side || raidSide) + '撤离点。');
  if (!routeCalc.nExits && routeCalc.nExitsAll) notes.push('这一层 ' + routeCalc.nExitsAll + ' 个撤离点里没有 ' + sideName(routeCalc.side || raidSide) + ' 能用的，只能带到任务点为止。');
  if (routeCalc.prefUsed) notes.push('终点是你指定的撤离点：' + routeCalc.prefName + '。');
  else if (routeCalc.prefName) notes.push('你指定的撤离点 ' + routeCalc.prefName + ' 这次没走到（不在本楼层、本局阵营用不上，或底图上走不通），已按默认规则重新挑。');
  if (routeCalc.checkedName) notes.push('终点 ' + routeCalc.checkedName + ' 是你这一局勾过「条件已满足」的出口，进门条件请再确认一遍。');
  if (routeCalc.nFree) notes.push('默认只挑不花钱、不要纸条、不用按开关、也不用对方阵营配合的撤离点，共 ' + routeCalc.nFree + ' 个。想换就点地图上的出口图标指定。');
  else if (routeCalc.nExits) notes.push('这一层没有无条件的撤离点，只能带你去条件出口，进门前先看清要求；哪条的条件这局真满足了，在「最近的撤离点」里点「条件?」勾上，它就会优先按你勾的算。');
  if (routeCalc.otherTasks) notes.push('另有 ' + routeCalc.otherTasks + ' 个任务的目标在别的楼层，没有算进这条路线。');
  if (routeCalc.thruLegs) notes.push('有 ' + routeCalc.thruLegs + ' 段要从底图上画成实线的门穿过去（标了「穿门」），按门对待，进楼前后看一眼。');
  if (routeCalc.broken) notes.push('有 ' + routeCalc.broken + ' 段在底图上走不通（橙色虚线），可能被墙线挡住或点位在墙里。');
  if (!routeCalc.vector) notes.push('这张底图是位图，路线只是粗估。');
  notes.push('路线按底图墙线自动避让，属于参考级：可能穿过装饰线或虚线的缝隙，进楼、过门前后自己看一眼。');
  routeNote(notes.join(' '));
}

function setRoute(on, byWant) {
  routeOn = on;
  if (on) {
    routeOnByWant = !!byWant;
  } else {
    // 用户自己关的（不是小地图收回的）要记时间，轮询那边 60 秒内别自动再开。
    if (!byWant) routeClosedByUserAt = Date.now();
    routeOnByWant = false;
  }
  if (routeBtn) {
    routeBtn.classList.toggle('on', on);
    routeBtn.textContent = on ? '路线 · 开' : '路线';
  }
  clearTimeout(routeTimer);
  if (!on) {
    routeCalc = null;
    drawRoute();
    paintRoutePanel();
    publishRoute();
    return;
  }
  if (!lastPosition) {
    paintRoutePanel('还没有本局截图位置。进战局后按截图键截一张，或在左侧打开「自动截图定位」。');
    publishRoute();
    return;
  }
  planRouteSoon(0);
}

if (routeBtn) {
  routeBtn.onclick = () => setRoute(!routeOn);
  document.querySelector('#routeagain').onclick = () => planRouteSoon(0);
  document.querySelector('#routeoff').onclick = () => setRoute(false);
}

// 小地图窗口和手机自己算不了路线：它们点「连线」会 POST /route-want，
// 这里轮询到 want 就替它们把路线打开并算一次（算好的折线由 publishRoute 推回去）。
let wantPollBusy = false;
setInterval(async () => {
  if (wantPollBusy) return;
  wantPollBusy = true;
  try {
    const response = await fetch('route-want', { cache: 'no-store' });
    if (response.ok) {
      const data = await response.json();
      const want = !!(data && data.want);
      if (want) {
        // 用户刚自己关过就别抢：60 秒内不自动开，免得「关掉又自己打开」。
        if (Date.now() - routeClosedByUserAt < 60000) return;
        if (!routeOn) setRoute(true, true);
        else if (!routeCalc) planRouteSoon(120);
      } else if (routeOn && routeOnByWant) {
        // 小地图那边已经点了「关闭」：跟着收线。
        setRoute(false, true);
      }
    }
  } catch {
  } finally {
    wantPollBusy = false;
  }
}, 2500);

const sideSwitch = document.querySelector('#sideswitch');
function sideHint() {
  if (sideManual) return '手动指定 · 这一局有效';
  if (sideAuto) return '自动判定 · 日志里是 ' + sideName(sideAuto);
  return '路线与「最近的撤离点」按这个筛（日志里没读到阵营）';
}
function syncSide() {
  if (!sideSwitch) return;
  for (const b of sideSwitch.querySelectorAll('button[data-side]')) {
    const on = b.dataset.side === raidSide;
    b.classList.toggle('on', on);
    b.setAttribute('aria-pressed', on ? 'true' : 'false');
  }
  const hint = sideSwitch.querySelector('.hint');
  if (hint) hint.textContent = sideHint();
}
// 日志判定到的阵营：同一局里读到了就自动切过来，用户手动点过就不再改。
function applyDetectedSide(raw) {
  const s = raw === 'scav' ? 'scav' : raw === 'pmc' ? 'pmc' : '';
  sideAuto = s;
  if (raidKey !== sideRaid) { sideRaid = raidKey; sideManual = false; }
  if (s && !sideManual && raidSide !== s) {
    raidSide = s;
    try { localStorage.setItem(SIDE_KEY, s); } catch (e) {}
    renderedKey = undefined;
    renderExtracts();
    renderNearby();
    if (routeOn) planRouteSoon(120);
  }
  syncSide();
}
function setSide(side) {
  const next = side === 'scav' ? 'scav' : 'pmc';
  sideManual = true;
  if (next === raidSide) { syncSide(); return; }
  raidSide = next;
  syncSide();
  try { localStorage.setItem(SIDE_KEY, next); } catch (e) {}
  renderedKey = undefined;
  renderExtracts();
  renderNearby();
  if (routeOn) { routeTickSoon(); planRouteSoon(120); }
}
if (sideSwitch) {
  for (const b of sideSwitch.querySelectorAll('button[data-side]')) b.onclick = () => setSide(b.dataset.side);
  syncSide();
}

refresh();
if (location.hostname === '127.0.0.1') {
  // 置顶开关。状态存在程序里（不是 localStorage），这样重启后也还知道现在的层级。
  const pin = document.querySelector('#pin');
  const paintPin = (on) => {
    pin.classList.toggle('on', !!on);
    pin.textContent = on ? '置顶 · 开' : '置顶';
  };
  fetch('topmost', {cache:'no-store'}).then(r => r.json()).then(d => paintPin(d && d.on)).catch(() => {});
  pin.onclick = async () => {
    const next = !pin.classList.contains('on');
    try {
      const r = await fetch('topmost?on=' + (next ? '1' : '0'), {method:'POST'});
      const d = await r.json();
      if (d && d.error) { pin.title = d.error; return; }
      paintPin(d && d.on);
    } catch {}
  };
  const quit = document.querySelector('#quit');
  quit.hidden = false;
  quit.onclick = async () => {
    if (!window.confirm('关闭塔科夫地图程序？（手机端会同时断开）')) return;
    quit.disabled = true;
    stopped = true;
    clearTimeout(pending);
    try { await fetch('quit', {method:'POST'}); } catch {}
    quit.textContent = '已关闭';
    document.querySelector('#detail').textContent = '';
    document.querySelector('#status').textContent = '程序已关闭，可以关掉这个页面了。';
  };
  fetch('mobile-links').then(r => r.json()).then(({Enabled, URLs, HostURLs}) => {
    const phone = document.querySelector('#phone');
    const links = document.querySelector('#links');
    phone.hidden = false;
    if (!Enabled || !URLs?.length) {
      links.textContent = Enabled ? '未找到可用局域网地址。请连接 Wi-Fi 后重启。' : '手机连接已关闭（本次以 --desktop 启动）。';
      return;
    }
    const hint = document.createElement('p');
    hint.textContent = '手机和电脑连接同一个局域网。地址固定不变，收藏一次以后直接打开，不用再扫码。';
    links.append(hint);
    for (const url of URLs) {
      const item = document.createElement('section');
      const qr = document.createElement('div');
      const link = document.createElement('a');
      link.href = url;
      link.textContent = url;
      item.append(qr, link);
      links.append(item);
      if (window.QRCode) new QRCode(qr, {text:url, width:144, height:144});
    }
    if (HostURLs?.length) {
      const alt = document.createElement('p');
      alt.textContent = '电脑 IP 换了也能打开（同一个 Wi-Fi）：' + HostURLs.join(' ');
      links.append(alt);
    }
  }).catch(() => {});
}

// ===== 显示器伽马 =====
// 后端只改显示器查找表（gdi32 SetDeviceGammaRamp），这里只负责发参数和显示状态。
(function () {
  const box = document.querySelector('#gpresets');
  const status = document.querySelector('#gstatus');
  const hotkey = document.querySelector('#gHotkey');
  if (!box || !status) return;
  const sliders = {
    gamma: document.querySelector('#gGamma'),
    brightness: document.querySelector('#gBrightness'),
    contrast: document.querySelector('#gContrast'),
    temperature: document.querySelector('#gTemperature'),
  };
  const labels = {
    gamma: document.querySelector('#gGammaVal'),
    brightness: document.querySelector('#gBrightnessVal'),
    contrast: document.querySelector('#gContrastVal'),
    temperature: document.querySelector('#gTemperatureVal'),
  };
  let state = null;

  function showLabels() {
    for (const key of Object.keys(labels)) {
      if (labels[key] && sliders[key]) labels[key].textContent = (Number(sliders[key].value) / 100).toFixed(2);
    }
  }

  function showSliders() {
    const p = (state && state.params) || {};
    const values = {
      gamma: Math.round((p.gamma === undefined ? 1 : p.gamma) * 100),
      brightness: Math.round((p.brightness === undefined ? 0 : p.brightness) * 100),
      contrast: Math.round((p.contrast === undefined ? 1 : p.contrast) * 100),
      temperature: Math.round((p.temperature === undefined ? 0 : p.temperature) * 100),
    };
    for (const key of Object.keys(sliders)) {
      if (sliders[key]) sliders[key].value = String(values[key]);
    }
    showLabels();
  }

  function render() {
    if (!state) return;
    box.innerHTML = '';
    for (const preset of state.presets || []) {
      const b = document.createElement('button');
      b.type = 'button';
      b.textContent = preset.name;
      b.title = preset.note || '';
      if (state.preset === preset.id) b.classList.add('on');
      b.onclick = () => apply({preset: preset.id});
      box.append(b);
    }
    if (hotkey) hotkey.checked = !!state.hotkeys;
    status.classList.remove('bad');
    if (state.error) {
      status.textContent = '失败：' + state.error;
      status.classList.add('bad');
    } else if (state.applied) {
      status.textContent = '已应用 · ' + state.monitors + ' 台显示器' + (state.preset === 'custom' ? '（手动调）' : '');
    } else {
      status.textContent = '未修改（显示器还是原始设置）';
    }
  }

  function take(payload) {
    if (!payload) return;
    state = payload.state ? payload.state : payload;
    if (sliders.gamma) showSliders();
    render();
    if (payload.state && payload.message) {
      status.textContent = payload.message;
      status.classList.add('bad');
    }
  }

  async function load() {
    try {
      const res = await fetch('gamma', {cache: 'no-store'});
      if (res.ok) take(await res.json());
    } catch (e) {}
  }

  async function apply(body) {
    try {
      const res = await fetch('gamma/apply', {
        method: 'POST',
        headers: {'Content-Type': 'application/json'},
        body: JSON.stringify(body),
      });
      take(await res.json());
    } catch (e) {}
    load();
  }

  async function reset() {
    try {
      const res = await fetch('gamma/reset', {method: 'POST'});
      if (res.ok) take(await res.json());
    } catch (e) {}
    load();
  }

  const applyBtn = document.querySelector('#gApply');
  if (applyBtn) applyBtn.onclick = () => apply({
    params: {
      gamma: Number(sliders.gamma.value) / 100,
      brightness: Number(sliders.brightness.value) / 100,
      contrast: Number(sliders.contrast.value) / 100,
      temperature: Number(sliders.temperature.value) / 100,
    },
  });
  const resetBtn = document.querySelector('#gReset');
  if (resetBtn) resetBtn.onclick = reset;
  for (const key of Object.keys(sliders)) {
    if (sliders[key]) sliders[key].oninput = showLabels;
  }
  if (hotkey) hotkey.onchange = async () => {
    try {
      const res = await fetch('gamma/hotkey', {
        method: 'POST',
        headers: {'Content-Type': 'application/json'},
        body: JSON.stringify({enabled: hotkey.checked}),
      });
      if (res.ok) take(await res.json());
    } catch (e) {}
  };
  load();
  // 任务步骤的悬停卡片：这一步的文字 + 实拍攻略图（guide-images/，gen-task-steps.py 按文字匹配出的 g 字段）
stepTipEl = document.getElementById('stepTip');
function stepTipPlace(ev) {
  if (!stepTipEl) return;
  const w = stepTipEl.offsetWidth, h = stepTipEl.offsetHeight;
  let x = ev.clientX + 18, y = ev.clientY + 16;
  if (x + w > innerWidth - 10) x = ev.clientX - w - 16;
  if (y + h > innerHeight - 10) y = Math.max(10, innerHeight - h - 10);
  stepTipEl.style.left = x + 'px';
  stepTipEl.style.top = y + 'px';
}
function stepTipShow(g, ev) {
  const group = g.__steps || (g.__p ? [g.__p] : []);
  if (!group.length || !stepTipEl) return;
  stepTipEl.replaceChildren();

  // 按任务分组：重叠时这里会同时出现好几个任务的步骤，混在一起看不清是谁的
  const byTask = new Map();
  for (const p of group) {
    if (!byTask.has(p.t)) byTask.set(p.t, []);
    byTask.get(p.t).push(p);
  }
  const head = document.createElement('div');
  head.className = 'st-head';
  const names = [...byTask.keys()].map(id => stepNames[id] || '任务');
  if (names.length === 1) {
    const sw = document.createElement('i');
    sw.className = 'st-swatch';
    sw.style.background = stepColorOf([...byTask.keys()][0]);
    head.append(sw);
    head.append(document.createTextNode(names[0]));
  } else {
    head.textContent = names.length + ' 个任务重叠';
  }
  stepTipEl.append(head);
  if (names.length > 1) {
    const sub = document.createElement('div');
    sub.className = 'st-meta';
    sub.textContent = names.join(' · ');
    stepTipEl.append(sub);
  }

  const LIMIT = 6;
  let shown = 0;
  const pics = [];
  for (const [tid, steps] of byTask) {
    if (shown >= LIMIT) break;
    if (byTask.size > 1) {
      const h = document.createElement('div');
      h.className = 'st-task';
      const sw = document.createElement('i');
      sw.className = 'st-swatch';
      sw.style.background = stepColorOf(tid);
      h.append(sw);
      h.append(document.createTextNode(stepNames[tid] || '任务'));
      stepTipEl.append(h);
    }
    for (const p of steps) {
      if (shown >= LIMIT) break;
      shown++;
      const body = document.createElement('div');
      body.className = 'st-step';
      const seq = p.k && p.tt ? ' · 本图第 ' + p.k + '/' + p.tt + ' 个点' : '';
      body.textContent = '第 ' + p.i + ' 步' + (p.d ? '：' + p.d : '') + seq;
      stepTipEl.append(body);
      const meta = [];
      if (p.o) meta.push('可选');
      if (STEP_TY[p.ty]) meta.push(STEP_TY[p.ty]);
      if (meta.length) {
        const m = document.createElement('div');
        m.className = 'st-meta';
        m.textContent = meta.join(' · ');
        stepTipEl.append(m);
      }
      if (p.g && pics.indexOf(p.g) < 0) pics.push(p.g);
    }
  }
  if (group.length > shown) {
    const more = document.createElement('div');
    more.className = 'st-meta';
    more.textContent = '这里还有 ' + (group.length - shown) + ' 步（放大地图再指一次能看全）';
    stepTipEl.append(more);
  }
  // 图最多两张，且同一张不重复贴；多出来的收成一行字
  for (const src of pics.slice(0, 2)) {
    const img = document.createElement('img');
    img.src = 'guide-images/' + src;
    img.alt = '';
    img.decoding = 'async';
    stepTipEl.append(img);
  }
  if (pics.length > 2) {
    const rest = document.createElement('div');
    rest.className = 'st-meta';
    rest.textContent = '另有 ' + (pics.length - 2) + ' 张攻略图（任务树里能看全）';
    stepTipEl.append(rest);
  }
  stepTipEl.hidden = false;
  stepTipPlace(ev);
}

// 任务步骤的悬停：不再靠 DOM 命中（几个点挨在一起时，鼠标一动就在两个 <g> 之间跳，
// 卡片会闪、内容会来回换），改成按屏幕距离找「鼠标附近的所有标记」，把它们合起来显示。
(function bindStepTip() {
  const svg = poiSvg.tasksteps;
  if (!svg || !stepTipEl) return;
  const HOVER_PX = 13;      // 鼠标离点这么近就算指到它
  let hideTimer = 0;

  function markersNear(ev) {
    const ctm = svg.getScreenCTM();
    if (!ctm || !stepMarkers.length) return [];
    const pt = svg.createSVGPoint();
    pt.x = ev.clientX; pt.y = ev.clientY;
    const loc = pt.matrixTransform(ctm.inverse());
    const u = loc.x / poiW, v = loc.y / poiH;
    const per = poiPer();
    // 屏幕 15px 折算成归一化坐标里的半径（横竖分开，图不是正方形）
    const ru = HOVER_PX * per / Math.max(view.z, 0.0001) / poiW;
    const rv = HOVER_PX * per / Math.max(view.z, 0.0001) / poiH;
    if (u < -0.05 || u > 1.05 || v < -0.05 || v > 1.05) return [];
    const hits = [];
    for (const m of stepMarkers) {
      const du = (m.u - u) / (ru || 1e-9);
      const dv = (m.v - v) / (rv || 1e-9);
      if (du * du + dv * dv <= 1) hits.push(m);
    }
    return hits;
  }

  // 锁定优先：锁了就只亮锁定的任务，否则跟着鼠标走
  let hoverTasks = [];
  function refreshLight() {
    applyStepLight(stepPinned.size ? [...stepPinned] : hoverTasks);
  }

  function onMove(ev) {
    if (ev.pointerType === 'touch') return;
    const hits = markersNear(ev);
    if (!hits.length) {
      if (stepHoverSig) {
        stepHoverSig = '';
        hoverTasks = [];
        refreshLight();
        clearTimeout(hideTimer);
        hideTimer = setTimeout(() => { stepTipEl.hidden = true; }, 90);
      }
      return;
    }
    clearTimeout(hideTimer);
    // 把附近所有标记的步骤摊平、去重（同一个 (任务,步号,坐标) 只留一条）
    const seen = new Set();
    const group = [];
    for (const m of hits) {
      for (const s of m.steps) {
        const k = s.t + '|' + s.i + '|' + s.u + '|' + s.v;
        if (seen.has(k)) continue;
        seen.add(k);
        group.push(s);
      }
    }
    hoverTasks = [...new Set(group.map(s => s.t))];
    refreshLight();
    const sig = group.map(s => s.t + ':' + s.i).join(',');
    if (sig !== stepHoverSig) {
      stepHoverSig = sig;
      stepTipShow({ __steps: group }, ev);
    } else {
      stepTipPlace(ev);
    }
  }

  // 挂 document 而不是 svg：地图 svg 是 pointer-events:none（鼠标要能漏给底图拖动），
  // 只在 g 上 auto 的话，指针一离开那个 <g> 就立刻 pointerleave，卡片刚出现就被收掉。
  // 改成全局监听 + 自己算距离，命中与否跟 DOM 命中测试无关。
  let queued = false;
  let lastEv = null;
  document.addEventListener('pointermove', ev => {
    lastEv = ev;
    if (queued) return;
    queued = true;
    requestAnimationFrame(() => { queued = false; if (lastEv) onMove(lastEv); });
  }, { passive: true });
  // 指针离开窗口就收掉
  document.addEventListener('pointerleave', () => { stepHoverSig = ''; hoverTasks = []; refreshLight(); stepTipEl.hidden = true; });
  window.addEventListener('blur', () => { stepHoverSig = ''; hoverTasks = []; refreshLight(); stepTipEl.hidden = true; });

  // 点一下点：锁定这个任务的整条路线（不需要一直指着）；点空白处解锁。
  // 拖地图不算点击：按下到抬起位移超过 5px 就当拖拽。
  let downPt = null;
  document.addEventListener('pointerdown', ev => { downPt = {x: ev.clientX, y: ev.clientY}; }, {passive: true});
  document.addEventListener('pointerup', ev => {
    if (!downPt) return;
    const moved = Math.hypot(ev.clientX - downPt.x, ev.clientY - downPt.y);
    downPt = null;
    if (moved > 5) return;
    const hits = markersNear(ev);
    if (!hits.length) {
      if (stepPinned.size) { stepPinned = new Set(); refreshLight(); }
      return;
    }
    const tids = [...new Set(hits.flatMap(m => (m.steps || []).map(x => x.t)))];
    const same = tids.length === stepPinned.size && tids.every(t => stepPinned.has(t));
    stepPinned = same ? new Set() : new Set(tids);
    refreshLight();
  }, {passive: true});
})();
setInterval(load, 8000);
})();