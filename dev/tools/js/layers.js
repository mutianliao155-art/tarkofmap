const layerState = {extracts: true, transits: true, doors: true, quests: true, loot: false, caches: true, switches: false, weapons: false, spawns: false};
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
  const rows = (poiData[name][mapID] || []).filter(floorMatch);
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
  return (poiData[name] && poiData[name][mapID] || []).filter(floorMatch).length;
}
function updateCounts() {
  for (const el of document.querySelectorAll('#layerbox .cnt')) {
    const name = el.dataset.count;
    const loaded = name === 'extracts' || name === 'quests' || name === 'doors' ? true : !!poiData[name];
    const n = countLayer(name);
    el.textContent = loaded ? (n || '—') : '…';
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
  renderExtracts();
  renderDoors();
  for (const name of Object.keys(poiFiles)) renderDots(name);
  renderQuestMarks();
  updateCounts();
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
}).catch(() => {});
fetch('mapinfo.json').then(r => r.ok ? r.json() : null).then(d => {
  if (!d) return;
  mapInfo = d;
  renderSummary();
}).catch(() => {});
