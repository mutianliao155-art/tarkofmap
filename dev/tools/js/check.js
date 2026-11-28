
const statusLine = document.querySelector('#status');
const detail = document.querySelector('#detail');
const extracts = document.querySelector('#extracts');
let extractData = {};
let mapID = '';
let floorImage = '';
let renderedKey;
function renderExtracts() {
  const legend = document.querySelector('#legend');
  if (!layerOn('extracts')) { extracts.replaceChildren(); legend.hidden = true; renderedKey = undefined; return; }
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
    label.title = facet === 'shared' ? 'PMC 与 Scav 共用' : facet === 'scav' ? '仅 Scav 可用' : '仅 PMC 可用';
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
const layerState = {extracts: true, doors: true, quests: true, loot: false, loose: false};
const doorsBox = document.querySelector('#doors');
const lootSvg = document.querySelector('#loot');
const looseSvg = document.querySelector('#loose');
let doorData = {}, lootData = {}, looseData = {};
let renderedDoorKey, renderedDots = {loot: undefined, loose: undefined};
let layerSave, layerLoads = {};
function layerOn(name) {
  return layerState[name] !== false;
}
function ensureLoaded(name) {
  if (layerLoads[name]) return layerLoads[name];
  const files = {doors: 'doors.json', loot: 'loot.json', loose: 'loose.json'};
  if (!files[name]) return Promise.resolve();
  layerLoads[name] = fetch(files[name]).then(r => r.ok ? r.json() : null).then(d => {
    if (!d) return;
    if (name === 'doors') doorData = d;
    if (name === 'loot') lootData = d;
    if (name === 'loose') looseData = d;
    renderedDoorKey = undefined;
    renderedDots[name] = undefined;
    renderDoors();
    renderDots(name);
  }).catch(() => {});
  return layerLoads[name];
}
function renderDoors() {
  if (!layerOn('doors')) { doorsBox.replaceChildren(); renderedDoorKey = undefined; return; }
  ensureLoaded('doors');
  const key = mapID + '|' + floorImage;
  if (key === renderedDoorKey) return;
  renderedDoorKey = key;
  const pins = (doorData[mapID] || []).filter(p => !p.f || p.f === floorImage);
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
function renderDots(name) {
  const svg = name === 'loot' ? lootSvg : looseSvg;
  if (!layerOn(name)) { svg.replaceChildren(); renderedDots[name] = undefined; return; }
  ensureLoaded(name);
  const key = mapID + '|' + floorImage;
  if (key === renderedDots[name]) return;
  renderedDots[name] = key;
  const rows = ((name === 'loot' ? lootData : looseData)[mapID] || []).filter(p => !p.f || p.f === floorImage);
  const ns = 'http://www.w3.org/2000/svg';
  const frag = document.createDocumentFragment();
  for (const p of rows) {
    const dot = document.createElementNS(ns, 'circle');
    dot.setAttribute('cx', (p.u * 100).toFixed(2));
    dot.setAttribute('cy', (p.v * 100).toFixed(2));
    dot.setAttribute('r', name === 'loot' ? '0.42' : '0.34');
    frag.append(dot);
  }
  svg.replaceChildren(frag);
}
function renderAllLayers() {
  renderedKey = undefined;
  renderExtracts();
  renderDoors();
  renderDots('loot');
  renderDots('loose');
  renderQuestMarks();
}
function persistLayers() {
  clearTimeout(layerSave);
  layerSave = setTimeout(() => {
    fetch('layers', {method: 'POST', headers: {'Content-Type': 'application/json'},
      body: JSON.stringify(layerState)}).catch(() => {});
  }, 150);
}
const layerBoxes = [...document.querySelectorAll('#layerbox input')];
for (const box of layerBoxes) {
  box.checked = layerOn(box.dataset.layer);
  box.onchange = () => {
    layerState[box.dataset.layer] = box.checked;
    persistLayers();
    renderAllLayers();
  };
}
fetch('layers').then(r => r.ok ? r.json() : null).then(d => {
  if (!d) return;
  Object.assign(layerState, d);
  for (const box of layerBoxes) box.checked = layerOn(box.dataset.layer);
  renderAllLayers();
}).catch(() => {});
const image = document.querySelector('img');
const title = document.querySelector('h1');
const marker = document.querySelector('#marker');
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
const tasksBox = document.querySelector('#tasks');
const taskList = document.querySelector('#tasklist');
const questsSvg = document.querySelector('#quests');
const questPins = document.querySelector('#questPins');
const TASK_COLORS = ['#63e6be','#ffd166','#ff8fab','#74c0fc','#c0eb75','#ffa94d','#e599f7','#66d9e8','#f783ac','#b197fc'];
let allTasks = [], selectedTasks = new Set(), tasksReady = false, taskSig = '', saveTimer;
function mapTaskList() {
  return allTasks.filter(task => task.objectives.some(o => o.zones.some(z => z.map === mapID)));
}
function taskObjectives(task) {
  return task.objectives
    .map(o => ({desc: o.desc, zones: o.zones.filter(z => z.map === mapID)}))
    .filter(o => o.zones.length);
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
  document.querySelector('#taskmeta').textContent = chosen ? chosen + ' / ' + items.length + ' 已勾选' : items.length + ' 个任务';
  document.querySelector('#taskclear').hidden = chosen === 0;
}
function persistTasks() {
  clearTimeout(saveTimer);
  saveTimer = setTimeout(() => {
    fetch('tasks-selected', {method: 'POST', headers: {'Content-Type': 'application/json'},
      body: JSON.stringify({ids: [...selectedTasks]})}).catch(() => {});
  }, 150);
}
function renderTaskList() {
  const sig = mapID + '|' + floorImage + '|' + allTasks.length;
  if (sig === taskSig) return;
  taskSig = sig;
  const items = mapID ? mapTaskList() : [];
  tasksBox.hidden = !items.length;
  taskList.textContent = '';
  updateTaskMeta();
  for (const task of items) {
    const on = selectedTasks.has(task.id);
    const row = document.createElement('label');
    row.className = on ? 'on' : '';
    const box = document.createElement('input');
    box.type = 'checkbox';
    box.checked = on;
    box.onchange = () => {
      if (box.checked) selectedTasks.add(task.id); else selectedTasks.delete(task.id);
      row.className = box.checked ? 'on' : '';
      updateTaskMeta();
      persistTasks();
      renderQuestMarks();
    };
    const info = document.createElement('div');
    const head = document.createElement('div');
    const name = document.createElement('span');
    name.className = 'tname';
    name.textContent = task.name;
    head.append(name);
    const metaText = [task.trader, task.level ? 'Lv ' + task.level : ''].filter(Boolean).join(' · ');
    if (metaText) {
      const meta = document.createElement('span');
      meta.className = 'tmeta';
      meta.textContent = metaText;
      head.append(meta);
    }
    info.append(head);
    for (const o of taskObjectives(task)) {
      const line = document.createElement('div');
      line.className = 'tdesc' + (o.zones.some(z => z.image === floorImage) ? '' : ' off');
      line.textContent = o.desc + (o.zones.some(z => z.image === floorImage) ? '' : '（其他楼层）');
      info.append(line);
    }
    const dot = document.createElement('i');
    dot.className = 'tdot';
    dot.style.background = taskColor(task);
    row.append(box, dot, info);
    taskList.append(row);
  }
}
function renderQuestMarks() {
  questsSvg.replaceChildren();
  questPins.replaceChildren();
  if (!mapID || !layerOn('quests')) return;
  const chosen = mapTaskList().filter(task => selectedTasks.has(task.id));
  chosen.forEach(task => {
    const color = taskColor(task);
    let marked = false;
    for (const zone of taskZones(task)) {
      if (zone.image !== floorImage) continue;
      marked = true;
      const badgeNow = !questPins.querySelector('.qpin[data-task="' + task.id + '"]');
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
        badge.textContent = taskNumber(task);
        badge.style.left = (zone.c[0] * 100) + '%';
        badge.style.top = (zone.c[1] * 100) + '%';
        badge.style.background = color;
        badge.title = task.name + '：' + (taskObjectives(task).map(o => o.desc).join(' / ') || '');
        questPins.append(badge);
      }
    }
  });
}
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
  taskSig = '';
  renderTasks();
}).catch(() => {});
const toggle = document.querySelector('#toggle');
const manual = document.querySelector('#manual');
{
  const choices = {sandbox:'中心区',sandbox_high:'中心区 21+',interchange:'立交桥',bigmap:'海关',woods:'森林',shoreline:'海岸线',rezervbase:'储备站',lighthouse:'灯塔',tarkovstreets:'塔科夫街区',factory4_day:'工厂',factory4_night:'夜间工厂',laboratory:'实验室',labyrinth:'迷宫',icebreaker:'破冰船',terminal:'终点站'};
  for (const [id, name] of Object.entries(choices)) manual.add(new Option(name,id));
  document.querySelector('#map-choice').hidden = false;
  manual.onchange = async () => {
    manual.disabled = true;
    try {
      const response = await fetch('manual-map?id=' + encodeURIComponent(manual.value), {method:'POST'});
      if (!response.ok) throw new Error();
      sampleMode = false;
      toggle.textContent = '显示样本';
      refresh();
    } catch {
      window.alert('地图设置失败，请检查电脑程序是否仍在运行。');
    } finally {
      manual.disabled = false;
    }
  };
}
let sampleMode = false;
let generation = 0;
let pending;
function render(position, message, folder = '', map = {}, id = '') {
  mapID = id;
  renderKeys();
  floorImage = map.Image || '';
  renderExtracts();
  renderDoors();
  renderDots('loot');
  renderDots('loose');
  renderTasks();
  title.textContent = map.Title ? '塔科夫 · ' + map.Title + (map.Name ? ' · ' + map.Name : '') : '塔科夫 · 自动切图';
  image.hidden = !map.Image;
  if (map.Image && image.getAttribute('src') !== map.Image) image.src = map.Image;
  if (map.Image) document.querySelector('#map').style.width =
    `min(100%, calc((100vh - 185px) * ${map.Width / map.Height}))`;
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
    marker.style.transform = `translate(-50%, -50%) rotate(${position.Angle}deg)`;
  }
}
async function refresh() {
  clearTimeout(pending);
  const request = ++generation;
  try {
    const response = await fetch(sampleMode ? 'sample' : 'position', {cache:'no-store'});
    if (!response.ok) throw new Error('HTTP ' + response.status);
    const data = await response.json();
    if (request !== generation) return;
    if (!sampleMode && !manual.disabled) {
      manual.value = data.Manual || '';
      manual.options[0].textContent = !data.Manual && data.Map && data.Map.Title
        ? '自动切图 · ' + data.Map.Title : '自动切图';
    }
    if (sampleMode) render(data.Position, '样本 · 2026-11-14 14:25', '', data.Map, 'interchange');
    else if (data.LogError) render(null, '无法读取游戏日志。请设置 logs-folder.txt 后重启。', data.Logs || data.LogError);
    else if (!data.ID) render(null, '等待进入战局…', data.Logs);
    else if (!data.Map.Image) render(null, '已识别地图，但这一版还没有它的定位底图。', data.ID);
    else render(data.Position, data.Error ? '无法读取截图文件夹，请检查路径。' :
      data.Position ? (data.Manual ? '手动选图 · 最新截图位置（请确认截图属于此地图）' : '当前战局 · 最新截图位置') : '已切图，等待本局截图…', data.Folder, data.Map, data.ID);
  } catch {
    if (request === generation) render(null, '连接中断，请检查程序窗口是否仍在运行。');
  }
  if (request === generation && !sampleMode) pending = setTimeout(refresh, 750);
}
toggle.onclick = () => {
  sampleMode = !sampleMode;
  toggle.textContent = sampleMode ? '返回截图监测' : '显示样本';
  refresh();
};
refresh();
if (location.hostname === '127.0.0.1') {
  const quit = document.querySelector('#quit');
  quit.hidden = false;
  quit.onclick = async () => {
    if (!window.confirm('关闭塔科夫地图程序？（手机端会同时断开）')) return;
    quit.disabled = true;
    sampleMode = true;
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
