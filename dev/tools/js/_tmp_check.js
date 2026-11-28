
const statusLine = document.querySelector('#status');
const detail = document.querySelector('#detail');
const extracts = document.querySelector('#extracts');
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
function sideName(side) { return side === 'scav' ? 'Scav' : 'PMC'; }
function factionOf(pin) { const f = pin && pin.faction; return f === 'scav' || f === 'shared' ? f : 'pmc'; }
function exitUsable(pin) { const f = factionOf(pin); return f === 'shared' || f === raidSide; }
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
      + (need.length ? '\n' + need.join('\n') : '');
    label.dataset.name = pin.name;
    label.dataset.faction = facet;
    if (need.length) label.dataset.need = JSON.stringify(need);
    if (pin.sw) label.dataset.sw = JSON.stringify(pin.sw);
    label.dataset.u = pin.u;
    label.dataset.v = pin.v;
    if (!exitUsable(pin)) {
      label.classList.add('other');
      label.title += '（本局' + sideName(raidSide) + '用不上）';
    }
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
const layerState = {extracts: true, transits: true, doors: true, quests: true, track: true, loot: false, caches: true, switches: false, weapons: false, spawns: false};
const doorsBox = document.querySelector('#doors');
const poiFiles = {loot: 'loot.json', caches: 'caches.json', spawns: 'spawns.json', switches: 'switches.json', weapons: 'weapons.json', transits: 'transits.json'};
const poiSvg = {};
for (const name of Object.keys(poiFiles)) poiSvg[name] = document.querySelector('#' + name);
let doorData = {}, poiData = {}, mapInfo = {};
let renderedDoorKey, renderedDots = {};
let layerSave, layerLoads = {};
function layerOn(name) {
  return layerState[name] !== false;
}
function ensureLoaded(name) {
  if (layerLoads[name]) return layerLoads[name];
  const file = name === 'doors' ? 'doors.json' : poiFiles[name];
  if (!file) return Promise.resolve();
  layerLoads[name] = fetch(file).then(r => r.ok ? r.json() : null).then(d => {
    if (!d) return;
    if (name === 'doors') doorData = d; else poiData[name] = d;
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
const POI_R = {loot: 0.38, caches: 0.68, spawns: 0.5, switches: 0.46, weapons: 0.46, transits: 0.58};
const POI_LABEL = {spawns: t => ({pmc: 'PMC 出生点', scav: 'Scav 出生点', boss: 'BOSS / 守卫', bot: 'Bot'})[t] || '出生点',
  switches: t => '开关', weapons: t => '固定武器', transits: t => '转移点', loot: t => '', caches: t => ''};
function renderDots(name) {
  const svg = poiSvg[name];
  if (!svg) return;
  if (!layerOn(name)) { svg.replaceChildren(); renderedDots[name] = undefined; return; }
  ensureLoaded(name);
  const key = mapID + '|' + floorKey;
  if (key === renderedDots[name]) return;
  renderedDots[name] = key;
  const rows = ((poiData[name] || {})[mapID] || []).filter(floorMatch);
  const ns = 'http://www.w3.org/2000/svg';
  const frag = document.createDocumentFragment();
  for (const p of rows) {
    const dot = document.createElementNS(ns, 'circle');
    dot.setAttribute('cx', (p.u * 100).toFixed(2));
    dot.setAttribute('cy', (p.v * 100).toFixed(2));
    if (name === 'spawns') dot.setAttribute('class', p.t || 'bot');
    const baseR = POI_R[name] || 0.4;
    dot.dataset.base = String(baseR);
    dot.setAttribute('r', (baseR / view.z).toFixed(3));
    dot.setAttribute('stroke-width', (0.1 / view.z).toFixed(3));
    const tip = document.createElementNS(ns, 'title');
    tip.textContent = (POI_LABEL[name] || (() => ''))(p.t);
    dot.append(tip);
    frag.append(dot);
  }
  svg.replaceChildren(frag);
}
function countLayer(name) {
  if (name === 'extracts') return (extractData[mapID] || []).filter(pin => pin.image === floorImage).length;
  if (name === 'quests') return document.querySelectorAll('#questPins .qpin').length;
  if (name === 'doors') return (doorData[mapID] || []).filter(floorMatch).length;
  if (name === 'track') return track.filter(p => p.f === floorKey).length;
  return (poiData[name] && poiData[name][mapID] || []).filter(floorMatch).length;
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
    renderAllLayers();
  };
}
const layersAll = document.querySelector('#layersall');
layersAll.onclick = () => {
  const allOn = layerBoxes.every(b => b.checked);
  for (const box of layerBoxes) { box.checked = !allOn; layerState[box.dataset.layer] = !allOn; }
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
  mapEl.style.transform = `translate(${view.x}px, ${view.y}px) scale(${view.z})`;
  mapEl.style.setProperty('--inv', String(1 / view.z));
  for (const c of document.querySelectorAll('#loot circle, #caches circle')) {
    const base = Number(c.dataset.base);
    if (!base) continue;
    c.setAttribute('r', (base / view.z).toFixed(3));
    c.setAttribute('stroke-width', (0.1 / view.z).toFixed(3));
  }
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
fetch('keys.json').then(r => r.ok ? r.json() : null).then(d => { allKeys = d; renderKeys(); }).catch(() => {});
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
    tasksReady = false, taskSig = '', saveTimer;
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
function updateTaskMeta() {
  const items = mapID ? mapTaskList() : [];
  const chosen = items.filter(task => selectedTasks.has(task.id)).length;
  const finished = items.filter(task => doneTasks.has(task.id)).length;
  document.querySelector('#taskmeta').textContent = (finished ? '已完成 ' + finished + ' · ' : '') + (chosen ? chosen + ' / ' + items.length + ' 进行中' : items.length + ' 个任务');
  document.querySelector('#taskclear').hidden = chosen === 0;
}
function persistTasks() {
  clearTimeout(saveTimer);
  saveTimer = setTimeout(() => {
    fetch('tasks-selected', {method: 'POST', headers: {'Content-Type': 'application/json'},
      body: JSON.stringify({ids: [...selectedTasks], done: [...doneTasks]})}).catch(() => {});
  }, 150);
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
function commitTasks() {
  taskSig = '';
  persistTasks();
  renderTasks();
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
    }
    taskCard.append(row);
  }

  const links = document.createElement('div');
  links.className = 'tc-links';
  const dev = document.createElement('a');
  dev.href = 'https://tarkov.dev/task/' + task.id;
  dev.target = '_blank';
  dev.rel = 'noreferrer';
  dev.textContent = 'tarkov.dev 任务页';
  links.append(dev);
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
    if (box.checked) selectedTasks.add(task.id); else selectedTasks.delete(task.id);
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
    acts.append(taskButton('fin', '完成', '标记已完成，解锁后续任务', () => {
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
  tasksBox.hidden = !items.length;
  const keepScroll = taskList.scrollTop;
  taskList.textContent = '';
  updateTaskMeta();
  const open = [], locked = [], finished = [];
  for (const task of items) {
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
      polygon.setAttribute('points', zone.poly.map(([u, v]) => (u * 100).toFixed(2) + ',' + (v * 100).toFixed(2)).join(' '));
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
      polygon.setAttribute('points', zone.poly.map(([u, v]) => (u * 100).toFixed(2) + ',' + (v * 100).toFixed(2)).join(' '));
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
function renderTasks() {
  if (!tasksReady) return;
  renderTaskList();
  renderQuestMarks();
}
fetch('tasks.json').then(r => r.ok ? r.json() : null).then(d => {
  allTasks = (d && d.tasks) || [];
  tasksReady = true;
  taskSig = '';
  renderTasks();
}).catch(() => {});
fetch('tasks-selected').then(r => r.ok ? r.json() : null).then(d => {
  selectedTasks = new Set((d && d.ids) || []);
  doneTasks = new Set((d && d.done) || []);
  taskSig = '';
  renderTasks();
}).catch(() => {});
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
  const choices = {sandbox:'中心区',sandbox_high:'中心区 21+',interchange:'立交桥',bigmap:'海关',woods:'森林',shoreline:'海岸线',rezervbase:'储备站',lighthouse:'灯塔',tarkovstreets:'塔科夫街区',factory4_day:'工厂',factory4_night:'夜间工厂',laboratory:'实验室',labyrinth:'迷宫',icebreaker:'破冰船',terminal:'终点站'};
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
    `min(100%, calc((100vh - 195px) * ${map.Width / map.Height}))`;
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
        points: pts.map(p => (p.u * 100).toFixed(2) + ',' + (p.v * 100).toFixed(2)).join(' '),
        fill: 'none', stroke: '#ff9a6b', 'stroke-width': '2', 'stroke-opacity': '0.7',
        'stroke-linejoin': 'round', 'stroke-linecap': 'round', 'vector-effect': 'non-scaling-stroke'}));
    }
  }
  // 到撤离点的指引线
  if (guideTo && lastPosition) {
    const a = {u: lastPosition.U, v: lastPosition.V}, b = guideTo;
    overlaySvg.append(svgEl('line', {
      x1: (a.u * 100).toFixed(2), y1: (a.v * 100).toFixed(2),
      x2: (b.u * 100).toFixed(2), y2: (b.v * 100).toFixed(2),
      stroke: '#ffd166', 'stroke-width': '2', 'stroke-dasharray': '5 4',
      'vector-effect': 'non-scaling-stroke', opacity: '0.95'}));
    addLabel((a.u + b.u) / 2, (a.v + b.v) / 2, fmtM(metersBetween(currentMapObj, a, b)));
  }
  // 悬停撤离点：画到开关的虚线 + 开关标签
  if (hoverSwitch) {
    const a = hoverSwitch.from, s = hoverSwitch.sw;
    overlaySvg.append(svgEl('line', {
      x1: (a.u * 100).toFixed(2), y1: (a.v * 100).toFixed(2),
      x2: (s.u * 100).toFixed(2), y2: (s.v * 100).toFixed(2),
      stroke: '#ffd166', 'stroke-width': '1.6', 'stroke-dasharray': '4 4',
      'vector-effect': 'non-scaling-stroke', opacity: '0.85'}));
    overlaySvg.append(svgEl('circle', {
      cx: (s.u * 100).toFixed(2), cy: (s.v * 100).toFixed(2), r: '1.1',
      fill: '#ffd166', 'fill-opacity': '0.9', stroke: '#3a2a06', 'stroke-width': '0.2'}));
    addLabel(s.u, s.v + 0.022, s.n + ' · ' + fmtM(metersBetween(currentMapObj, a, s)));
  }
  // 测距
  if (measurePts.length) {
    overlaySvg.append(svgEl('polyline', {
      points: measurePts.map(p => (p.u * 100).toFixed(2) + ',' + (p.v * 100).toFixed(2)).join(' '),
      fill: 'none', stroke: '#5cc9f5', 'stroke-width': '2', 'vector-effect': 'non-scaling-stroke'}));
    for (const p of measurePts) overlaySvg.append(svgEl('circle', {
      cx: (p.u * 100).toFixed(2), cy: (p.v * 100).toFixed(2), r: '0.8', fill: '#5cc9f5'}));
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
    .sort((a, b) => a.d - b.d).slice(0, 3);
  nearBox.hidden = false;
  nearList.replaceChildren(...rows.map(({pin, d}) => {
    const li = document.createElement('li');
    const facet = pin.faction === 'scav' || pin.faction === 'shared' ? pin.faction : 'pmc';
    li.className = facet;
    const dot = document.createElement('i');
    dot.className = 'dot';
    const nm = document.createElement('span');
    nm.className = 'nm';
    nm.textContent = pin.name;
    const mt = document.createElement('span');
    mt.className = 'mt';
    mt.textContent = fmtM(d);
    const btn = document.createElement('button');
    const on = guideTo && guideTo.name === pin.name;
    btn.textContent = on ? '收起线' : '连线';
    if (on) btn.classList.add('on');
    btn.onclick = () => setGuide(pin);
    li.append(dot, nm, mt, btn);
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
const miniBtn = document.querySelector('#minimap');
miniBtn.onclick = async () => {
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
    const nearExits = usable.slice().sort((p, q) =>
      metersBetween(currentMapObj, cur, p) - metersBetween(currentMapObj, cur, q)).slice(0, 3);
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
      u: lastPosition.U, v: lastPosition.V, side: raidSide, nExits: nearExits.length, nExitsAll: exits.length,
      at: Date.now()
    };
    drawRoute();
    paintRoutePanel();
  } finally {
    routeBusy = false;
  }
}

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
    } else {
      li.append(num, nm);
    }
    if (!isStart) {
      const leg = routeCalc.legs[idx - 1];
      const mt = document.createElement('span');
      mt.className = 'mt';
      mt.textContent = leg && leg.ok ? fmtM(leg.m) + (leg.thru ? ' · 穿门' : '') : '走不通';
      li.append(mt);
      if (s.desc) li.title = s.desc;
    } else {
      li.title = '截图里的位置';
    }
    rows.push(li);
  });
  routeListEl.replaceChildren(...rows);
  const notes = [];
  if (!routeCalc.stops.some(s => s.kind === 'quest')) notes.push('没有勾选本楼层的任务目标，直接带你到最近的' + sideName(routeCalc.side || raidSide) + '撤离点。');
  if (!routeCalc.nExits && routeCalc.nExitsAll) notes.push('这一层 ' + routeCalc.nExitsAll + ' 个撤离点里没有 ' + sideName(routeCalc.side || raidSide) + ' 能用的，只能带到任务点为止。');
  if (routeCalc.otherTasks) notes.push('另有 ' + routeCalc.otherTasks + ' 个任务的目标在别的楼层，没有算进这条路线。');
  if (routeCalc.thruLegs) notes.push('有 ' + routeCalc.thruLegs + ' 段要从底图上画成实线的门穿过去（标了「穿门」），按门对待，进楼前后看一眼。');
  if (routeCalc.broken) notes.push('有 ' + routeCalc.broken + ' 段在底图上走不通（橙色虚线），可能被墙线挡住或点位在墙里。');
  if (!routeCalc.vector) notes.push('这张底图是位图，路线只是粗估。');
  notes.push('路线按底图墙线自动避让，属于参考级：可能穿过装饰线或虚线的缝隙，进楼、过门前后自己看一眼。');
  routeNote(notes.join(' '));
}

function setRoute(on) {
  routeOn = on;
  if (routeBtn) {
    routeBtn.classList.toggle('on', on);
    routeBtn.textContent = on ? '路线 · 开' : '路线';
  }
  clearTimeout(routeTimer);
  if (!on) {
    routeCalc = null;
    drawRoute();
    paintRoutePanel();
    return;
  }
  if (!lastPosition) {
    paintRoutePanel('还没有本局截图位置。进战局后按截图键截一张，或在左侧打开「自动截图定位」。');
    return;
  }
  planRouteSoon(0);
}

if (routeBtn) {
  routeBtn.onclick = () => setRoute(!routeOn);
  document.querySelector('#routeagain').onclick = () => planRouteSoon(0);
  document.querySelector('#routeoff').onclick = () => setRoute(false);
}

const sideSwitch = document.querySelector('#sideswitch');
function syncSide() {
  if (!sideSwitch) return;
  for (const b of sideSwitch.querySelectorAll('button[data-side]')) {
    const on = b.dataset.side === raidSide;
    b.classList.toggle('on', on);
    b.setAttribute('aria-pressed', on ? 'true' : 'false');
  }
}
function setSide(side) {
  const next = side === 'scav' ? 'scav' : 'pmc';
  if (next === raidSide) return;
  raidSide = next;
  syncSide();
  try { localStorage.setItem(SIDE_KEY, next); } catch (e) {}
  renderedKey = undefined;
  renderExtracts();
  renderNearby();
  if (routeOn) routeTickSoon();
}
if (sideSwitch) {
  for (const b of sideSwitch.querySelectorAll('button[data-side]')) b.onclick = () => setSide(b.dataset.side);
  syncSide();
}

refresh();
if (location.hostname === '127.0.0.1') {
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
