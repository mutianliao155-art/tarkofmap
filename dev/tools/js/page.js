
const statusLine = document.querySelector('#status');
const detail = document.querySelector('#detail');
const extracts = document.querySelector('#extracts');
let extractData = {};
let mapID = '';
let floorImage = '';
let renderedKey;
function renderExtracts() {
  const key = mapID + '|' + floorImage;
  if (key === renderedKey) return;
  renderedKey = key;
  const pins = (extractData[mapID] || []).filter(pin => pin.image === floorImage);
  extracts.replaceChildren(...pins.map(pin => {
    const label = document.createElement('span');
    label.className = 'exit';
    label.textContent = pin.name;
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
const image = document.querySelector('img');
const title = document.querySelector('h1');
const marker = document.querySelector('#marker');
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
  floorImage = map.Image || '';
  renderExtracts();
  title.textContent = map.Title ? '塔科夫 · ' + map.Title + (map.Name ? ' · ' + map.Name : '') : '塔科夫 · 自动切图';
  image.hidden = !map.Image;
  if (map.Image && image.getAttribute('src') !== map.Image) image.src = map.Image;
  if (map.Image) document.querySelector('#map').style.width =
    `min(100%, calc((100vh - 185px) * ${map.Width / map.Height}))`;
  const off = position && (position.U < 0 || position.U > 1 || position.V < 0 || position.V > 1);
  marker.hidden = !position;
  let note = message;
  if (off) {
    const su = Math.max(Math.abs(map.A || 0), Math.abs(map.B || 0)) || 1;
    const sv = Math.max(Math.abs(map.D || 0), Math.abs(map.E || 0)) || 1;
    const overU = position.U < 0 ? -position.U : Math.max(0, position.U - 1);
    const overV = position.V < 0 ? -position.V : Math.max(0, position.V - 1);
    note = `坐标在底图外约 ${Math.round(Math.max(overU / su, overV / sv))} 米，箭头贴在边框上。`;
  }
  statusLine.textContent = note;
  detail.textContent = position ? `X ${position.X} · Y ${position.Y} · Z ${position.Z} | ${position.Name}` : folder;
  if (position) {
    marker.style.opacity = off ? 0.6 : 1;
    marker.style.left = `${Math.min(1, Math.max(0, position.U)) * 100}%`;
    marker.style.top = `${Math.min(1, Math.max(0, position.V)) * 100}%`;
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
    if (!sampleMode && !manual.disabled) manual.value = data.Manual || '';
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
