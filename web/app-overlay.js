// ===== 覆盖层 / 测距 / 轨迹 / 最近撤离点独立脚本（清单 12）=====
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
// switchNeedOf：这个出口是不是「要先拉闸」。名字是唯一可用的键（extracts 与 switches
// 之间没有 id 关联），所以按 pin.name 精确取，取不到就当没有 —— 不猜。
function switchNeedOf(pin) {
  const byMap = switchNeed[mapID];
  if (!byMap || !pin || !pin.name) return [];
  const rows = byMap[pin.name];
  return Array.isArray(rows) ? rows : [];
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
  // 要先拉闸的出口：把 need 里那句「先拉闸」高亮出来，再补一行短提示。
  // 不再整段重复 —— 原文已经在上面列表里了，重复一遍只是把浮层撑高。
  const sn = (() => { try { return JSON.parse(el.dataset.swneed || '[]'); } catch { return []; } })();
  if (sn.length && need.length) {
    for (const li of exitTip.querySelectorAll('li')) {
      if (sn.includes(li.textContent)) li.classList.add('swline');
    }
    const note = document.createElement('div');
    note.className = 'swnote';
    note.textContent = '⚡ 这个出口要先动开关（上面高亮那一条）';
    exitTip.append(note);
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

// 状态同步统一在 bootstrapApp() 完成。
