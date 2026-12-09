const statusLine = document.querySelector('#status');
const detail = document.querySelector('#detail');
const extracts = document.querySelector('#extracts');
const verEl = document.querySelector('#ver');

// ===== 小地图模式（B 方案：同一份渲染，不再画第二套）=====
// 置顶小窗（--mini）里加载的就是这个 index.html，只是地址带 ?mini=1：
// 图层、点位、撤离点、任务区、楼层、缩放、跟随全部复用主页面这一套，
// 所以「小地图和主界面显示的内容」永远不会再各画各的。
// 代价是小地图里不能再有第二个写者：进度、手动切图、扫描、亮度、语音这些
// 一律只读或干脆不跑，否则两个页面会互抢 tasks-selected.json / 重复 OCR。
// 早期版本 mini.html 自己画一套，只有 tasks/loot 两层，主界面的 19 个图层在
// 小地图上根本不存在 —— 那才是「两边不一样」的根。
const MINI_MODE = new URLSearchParams(location.search).get('mini') === '1';
let miniFollow = true;   // 小地图壳页发来的「跟随」开关（只有 mini 模式用到）
if (MINI_MODE) {
  document.documentElement.classList.add('mini');
  // 小地图壳页（mini.html）通过 postMessage 控制缩放/跟随/图层，见文件末尾 bindMiniHost。
  window.tarkovMini = true;
}
// 把「标题/楼层/图层/路线/跟随」这些壳页面要显示的状态推给 mini.html。
// 主页面里没人在听，postMessage 到 window.parent === window 自己，直接跳过。
function miniPublish() {
  if (!MINI_MODE || window.parent === window) return;
  const m = currentMapObj || {};
  window.parent.postMessage({
    type: 'tarkov-mini-state',
    title: m.Title || '等待战局',
    name: m.Name || '',
    // 只有多层地图才显示楼层徽章。单层地图（海关、海岸线…）floorName 找不到 Floor 条目，
    // 会回落成「别的楼层」，在小窗标题条上就是一句假话。
    floor: (m.Floors && m.Floors.length > 1 && floorKey) ? floorName(floorKey) : '',
    map: mapID || '',
    // 有没有底图：mapID 要等 /position 回来才有，所以同时看底图元素本身的高度。
    hasMap: !!(mapID || (mapEl && mapEl.offsetHeight > 60)),
    hasPos: !!lastPosition,
    stale: posStale(),
    // 底栏只有 420px 宽，塞不下主页面 #status 整句；这里给一个短语。
    status: !lastPosition ? '· 没有位置' : (posStale() ? '· 定位已过期' : ''),
    z: view.z,
    follow: miniFollow,
    layers: { tasks: layerOn('tasksteps') || layerOn('quests'), loot: layerOn('loot') },
    routeOn: routeOn,
  }, '*');
}

// ===== 带超时的 fetch（P1-D4）=====
// 轮询用的是「一个布尔锁 + 下次轮询直接 return」的写法：连接半开（服务端不 RST、浏览器
// 迟迟不 reject）时那个锁永远不释放，界面从此不再更新 —— 看起来像程序死了，其实只是
// 一个请求挂在那儿。所有持锁轮询都必须走它，到点 abort 掉，catch/finally 才能把锁解开。
function fetchT(url, opts, ms) {
  const ac = typeof AbortController === 'function' ? new AbortController() : null;
  const timer = setTimeout(() => { if (ac) { try { ac.abort(); } catch (_) {} } }, ms || 8000);
  const o = Object.assign({}, opts);
  if (ac) o.signal = ac.signal;
  const done = () => clearTimeout(timer);
  return fetch(url, o).then(r => { done(); return r; }, err => { done(); throw err; });
}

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
// 要先拉闸/通电才能用的撤离点：{"<mapId>":{"<出口名>":["原文句子"]}}，由
// tools/gen-extract-switchneed.py 从 extracts.json 的 need 文案里挑出来。
let switchNeed = {};
let mapID = '';
let lastPosition = null;
// 位置上一次更新的时刻（毫秒，本机时钟）。截图是玩家自己按的，不按就一直停在最后一张上，
// 画面看不出区别，但路线、语音、距离全在这个坐标上算 —— 过期的位置比没有位置更坑。
let posAt = 0;
let shotAt = 0;   // 最新那张截图的落盘时刻，后端 /position 的 ShotAt
const POS_STALE_MS = 15000;   // 超过这么久没新截图，位置按「可能已经不准」对待
function posAgeMs() { return shotAt ? Math.max(0, Date.now() - shotAt) : (posAt ? Date.now() - posAt : 0); }
function posStale() { return !!lastPosition && posAgeMs() > POS_STALE_MS; }
let floorImage = '';
let floorKey = '';
let renderedKey;
let exitSig = '';   // 撤离点标签上次重排时的「楼层+缩放」指纹（B4）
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
// 撤离点 / 转移点文字避让（B4）：标签可能是「往右出」（锚点在左沿）也可能是「往左出」（锚点在右沿）；
// 缩放越大标签的实际屏宽越大，所以必须按实时 zoom 重新判断哪一侧更宽裕，并夹在贴图范围内。
function exitBBox() {
  return mapEl.getBoundingClientRect();
}
function placeExitLabel(label) {
  // 点位形态（v1.2.64 起）：小圆标签直接压在坐标上，不需要往左/往右出，也不需要贴边夹取。
  // 原来那套「按 -u/(-u-宽度) 决定左右出 + 贴边 dx 夹取」是给全名字符串标签用的，
  // 对 17px 的圆点只会让点位系统性地偏到锚点一侧 —— 那就不是「点位」了。
  if (label.classList.contains('pin')) {
    label.dataset.side = 'c';
    label.style.setProperty('transform', 'translate(-50%, -50%) scale(var(--inv,1))', 'important');
    return;
  }
  const box = exitBBox();
  const wView = label.offsetWidth || 60, h = label.offsetHeight || 18;
  const zoom = (view && view.z) || 1;
  // offsetWidth 落在缩放空间里，已经乘过 --inv；再乘一次 zoom 就把它放大成了两倍宽，贴边判断永远算过度。
  const u = parseFloat(label.dataset.u || '0');
  const v = parseFloat(label.dataset.v || '0');
  const x = u * box.width;
  // 右侧可用宽度不足标签的一半、而左侧够，就翻到左边；反之亦然。
  const roomRight = box.width - x;
  const side = roomRight >= wView * 0.9 ? 'r' : (x >= wView * 0.9 ? 'l' : label.dataset.side);
  label.dataset.side = side;
  // 贴边夹取：不让标签整体跑到地图外面去。
  let dx = 0;
  if (side === 'l' && x - wView < 0) dx = Math.min(x, wView);
  if (side === 'r' && x + wView > box.width) dx = -(Math.min(box.width - x, wView));
  // 竖直方向同理，但只夹底部两成，省得贴得乱七八糟。
  let dy = 0;
  const y = v * box.height;
  if (y + h > box.height) dy = -(h * 0.6);
  const base = side === 'l'
    ? 'translate(-100%, -50%)'
    : side === 'r' ? 'translate(0, -50%)' : 'translate(-50%, -50%)';
  // 竖直夹取只在真的贴到底边时生效：dy 本来就是 px 偏移，别再加 %（加了就成了「相对自身宽高」的百分比，位置会整体窜开）。
  // dataset.dy 是「错开档位」（0 原位 / -1 往上让一格 / 1 往下让一格），由 deconflictExitLabels 写进来。
  const step = (label.dataset.dy ? Number(label.dataset.dy) : 0) * (h + 2);
  // side === 'c'（去冲突兜底用的居中摆法）时，dataset.dy 存的是「往下挪几格」的像素值本身，
  // 不再是 0/-1/1/2 这种档位 —— 否则两条同锚点的标签会一起被夹到底边同一个 dy 上。
  // 右边距贴边时的夹取（dx 为负）只在「往右出」时才有意义；往左 / 居中出时它是错的 ——
  // 原来居中兜底两条同锚点标签会被这个 dx 一起夹到同一个位置，于是永远分不开（实测拖车停车场）。
  if (side !== 'r' && dx < 0) dx = 0;
  const off = side === 'c' && label.dataset.cy ? Number(label.dataset.cy) : dy + step;
  label.style.setProperty('transform', base + ' translate(' + Math.round(dx) + 'px,' + Math.round(off) + 'px)', 'important');
}
// 撤离点文字互相压（B4 第二步）：同一屏的点位离得太近时，「往左 / 往右 / 居中」三种摆法里挑
// 第一个不压别人的；三种都压就上下错开一档（-50% / -150% / 50%），仍压就缩到 88% 再试。
// 顺序按「名字长的先摆」—— 短标签好塞，先给长标签让位。
// 撤离点去冲突的正式版（B4 第二步，替换第一版两段式）。
// 第一版把「测宽(cx/w)」和「落地(设 side/dy → 量 top/left)」分成两段：
// 节点刚 append 时按内容最小宽度报 69px（真实 81～129px），所以判压全错；等它真放下后 cx/cy 又整体平移 72px，
// 按旧圆心摆回去等于没动 —— 所以量到的宽度必须与圆心同源。
// 办法：先把每个标签临时摆到 (0,0)、量出各自的 offsetWidth/offsetHeight，再用 dataset.u/v × 地图尺寸
// 直接算锚点在视口里的坐标。这套换算不依赖 layout 是否已算完。
function exitLabelSize(el) {
  const keepLeft = el.style.left, keepTop = el.style.top, keepTf = el.style.transform;
  el.style.left = '0px';
  el.style.top = '0px';
  el.style.transform = 'none';
  const w = el.offsetWidth, h = el.offsetHeight;
  el.style.left = keepLeft;
  el.style.top = keepTop;
  el.style.transform = keepTf;
  return {w, h};
}
// occupancy 可选：外部把「任务点 / 钥匙点 / 转移点」这类已在同一层的其它标签也塞进来，
// 撤离点就会被排开，而不是在不动的任务点底下改名。
// 排列顺序的「距离」：两条锚点离得越近越该挨着排（同一簇里才存在互相让位的必要）。
function deconflictExitLabels(labels, occupancy) {
  // 点位形态（.pin）不参与去冲突：它们是「圆圈 + 2~4 字」，叠在一起和任务点一样是真实的地形重叠，
  // 强行错位反而失去定位意义。只有全名字符串标签才需要排开。
  labels = (labels || []).filter(el => !el.classList.contains('pin'));
  if (!labels.length) return;
  // 尺寸必须与锚点同源：节点刚 append 时 getBoundingClientRect 报的是「内容最小宽度」（69px，真实 81–129px），
  // 等它真排好版又整体平移了几十像素 —— 拿那份残影去算，判压全错。所以先临时摆到 (0,0) 量 offsetWidth，
  // 锚点则用 dataset.u/v × 地图尺寸直接算（不依赖 layout 是否算完）。
  const booked = (occupancy || []).map(b => ({l: b.l, r: b.r, t: b.t, b: b.b}));
  const box = exitBBox();
  const items = labels.map(el => {
    el.style.fontSize = '';
    el.dataset.dy = '0';
    const size = exitLabelSize(el);
    const u = parseFloat(el.dataset.u || '0');
    const v = parseFloat(el.dataset.v || '0');
    return {el, w: size.w, h: size.h, ax: box.left + box.width * u, ay: box.top + box.height * v};
  }).filter(it => it.w > 0 && it.h > 0).sort((a, b) => b.w - a.w);
  // 确定性贪心：名字长的先摆（短的好塞）。顺序是「往右 → 往左 → 居中」，每档先试原位、再上下各让一格、
  // 再各让两格……最多 ±6 格，字号 1 / .88 / .8 三档走完还压才进兜底（居中 + cy 像素直落）。
  // 注意别从「dy=0 然后直接 1、2、3…」那样排：密集处会先被 ±2 格占满，看着像跳着排。
  const placed = booked.slice();
  items.forEach(it => {
    const pick = pickExitSpot(it, placed);
    it.el.dataset.side = pick.side;
    it.el.dataset.dy = String(pick.dy);
    it.el.dataset.cy = String(pick.cy || 0);
    it.el.style.fontSize = pick.scale < 1 ? Math.round(12 * pick.scale) + 'px' : '';
    placeExitLabel(it.el);
    placed.push(pick.box);
  });
}
// 给一条撤离点标签挑位置。placed 里是已经被占掉的位置（视口坐标）。
function pickExitSpot(it, placed) {
  const overlaps = (b) => placed.some(p => b.l < p.r - 1 && p.l < b.r - 1 && b.t < p.b - 1 && p.t < b.b - 1);
  const STEPS = [0, 1, -1, 2, -2, 3, -3, 4, -4, 5, -5, 6, -6];
  for (const scale of [1, 0.88, 0.8]) {
    const w = Math.ceil(it.w * scale), h = Math.ceil(it.h * scale);
    for (const side of ['r', 'l', 'c']) {
      for (const dy of [0, 1, -1, 2, -2, 3, -3, 4, -4, 5, -5, 6, -6]) {
        const left = side === 'l' ? it.ax - w : side === 'r' ? it.ax : it.ax - w / 2;
        const top = it.ay - h / 2 + dy * (h + 2);
        const cand = {l: left, r: left + w, t: top, b: top + h};
        if (!overlaps(cand)) return {scale, side, dy, cy: 0, box: cand};
      }
    }
  }
  // 兜底：居中摆，然后一格一格往下 / 往上让，直到不压（地图边缘那几条会挤在一起，这里保证不重叠）。
  const w = Math.ceil(it.w * 0.88), h = Math.ceil(it.h * 0.88);
  const left = it.ax - w / 2;
  for (const dy of [1, -1, 2, -2, 3, -3, 4, -4, 5, -5, 6, -6]) {
    const top = it.ay - h / 2 + dy * (h + 2);
    const cand = {l: left, r: left + w, t: top, b: top + h};
    if (!overlaps(cand)) return {scale: 0.88, side: 'c', dy: 0, cy: dy * (h + 2), box: cand};
  }
  const top = it.ay - h / 2;
  return {scale: 0.8, side: 'c', dy: 0, cy: 0, box: {l: left, r: left + w, t: top, b: top + h}};
}
// 撤离点的图上短名（`.exit.pin` 只放 1~4 个字符，全名留给 title）。
//
// **这里是人工定稿表，不是算法生成**。全部 132 个唯一出口名逐个过了一遍：
//   - 中文名字的结构是「引导词 + 主体 + 类型词」，该砍的是引导词（通往 / 前往）和
//     类型词（检查站 / 大门 / 载具撤离点 / 合作撤离点），**主体不该被砍一半**；
//   - 「取前两字」跑出来是「军事基」「通往军」「走私者的」「老加」「塔科」这种残词，
//     玩家认不出，等于没有标签；
//   - 括号里的「（信号弹）/（合作撤离点）/（PMC）/（载具撤离点）」是**条件或派系标注**，
//     不是名字的一部分，一律不进短名（对撤离点来说「信号弹」几乎人人都要，写进去等于没写）；
//   - ZB-1011 / ZB-1013 / ZB-014 / ZB-016 只写编号数字（玩家就这么叫，图上也不撞）；
//     D-2 整串保留（光一个「2」等于没写）。
// 表里没有的新名字走 exitShortFallback()，不会静默变成空标签。
//
// **唯一一组「同图同名」是有意的**：灯塔的「通往海岸线的路（PMC）」与「通往海岸线的路」
// 是同一个出口的 PMC/Scav 双记录（u/v 差 0.00002 / 0.00004 ≈ 0.02‰，图上完全重合），
// 两条都叫「海岸线」是正确的 —— 它们本来就是同一个地方，派系差异在 title 里。
const EXIT_SHORT_NAMES = {
  'Primorsky大道出租车载具撤离点': '大道',
  'Pinewood地下室（合作撤离点）': 'Pinewood',
  'Kamchatskaya大街拱门': '拱门',
  '走私者地堡 (ZB-1012)': '1012',
  'Klimov 大街（信号弹）': 'Klimov',
  'Scav 营地（合作撤离点）': 'Scav',
  'Scav检查站（合作撤离点）': 'Scav',
  'Tartowers销售办公室': '销售',
  'Cardinal公寓停车场': '公寓',
  'Nakatani地下室楼梯': '楼梯',
  'Scav之地（合作撤离点）': 'Scav',
  '通往北方的路（载具撤离点）': '北方路',
  'Klimov 商场撤离点': '商场',
  'Mira 大道（信号弹）': 'Mira',
  '地下室锅炉房（合作撤离）': '锅炉房',
  '警方封锁线（载具撤离点）': '警方',
  '走私者之路（合作撤离点）': '走私路',
  '通往军事基地的载具撤离点': '军事基地',
  '通往海岸线的路（PMC）': '海岸线',
  'EMERCOM 检查站': 'EMERCOM',
  'Svetliy死胡同': 'Svetliy',
  '友谊之桥（合作撤离）': '友谊之桥',
  '浮动码头下方的藏身处': '浮动码头',
  '前往塔科夫的铁路桥': '塔科夫桥',
  '拖车停车场工人棚屋': '工人棚屋',
  '河畔之路（信号弹）': '河畔之路',
  '洞穴Scav藏身处': '洞穴',
  '输电通道（信号弹）': '输电通道',
  '通往军事基地的铁路': '铁路',
  '铁路通道（信号弹）': '铁路通道',
  '隧道（合作撤离点）': '隧道',
  '发电站载具撤离点': '发电站',
  '走私者地下室入口': '走私入口',
  '通往塔科夫的铁路': '塔科夫',
  'RUAF 大门': '大门',
  'Scav检查站': 'Scav',
  'ZB-1011': '1011',
  'ZB-1013': '1013',
  '健身房东楼入口': '健身房',
  '军事基地检查站': '检查站',
  '南部大路塌方处': '塌方处',
  '大桥载具撤离点': '大桥',
  '宿舍载具撤离点': '宿舍',
  '毁坏的房屋围栏': '房屋围栏',
  '通往海岸线的路': '海岸线',
  '通往港口的铁路': '港口',
  '阿里阿德涅之线': '阿里',
  'RUAF路障': 'RUAF',
  'Scav地堡': '地堡',
  'Scav小屋': '小屋',
  'ZB-014': '014',
  'ZB-016': '016',
  '下水道检修孔': '检修孔',
  '前往森林的路': '森林路',
  '北部UN路障': '北部路障',
  '医疗帐篷大门': '医疗帐篷',
  '医疗楼外大门': '医疗楼',
  '安全屋撤离点': '安全屋',
  '展览馆检查站': '展览馆',
  '山边围墙缺口': '山边缺口',
  '狙击手撤离点': '狙击手',
  '监控地堡大门': '监控地堡',
  '行政楼地下室': '行政楼',
  '通往海关的路': '海关路',
  '通往灯塔的路': '灯塔路',
  '17号仓库': '17号',
  '临时指挥所': '指挥所',
  '倒塌的吊车': '吊车',
  '停车场大门': '停车场',
  '办公室窗户': '办公室',
  '北部检查站': '北部',
  '医疗区电梯': '医疗区',
  '受损的房屋': '受损屋',
  '地下室入口': '地下入口',
  '地堡密闭门': '地堡门',
  '库房密闭门': '库房门',
  '拖车停车场': '拖车',
  '攀岩者之路': '攀岩者',
  '检查站围墙': '检查站',
  '狙击手路障': '狙击手',
  '行政区大门': '行政区',
  '被毁的道路': '被毁路',
  '走私者小道': '走私小道',
  '走私者的船': '走私船',
  '走私者隧道': '走私隧道',
  '铁路撤离点': '铁路',
  '4号仓库': '4号仓库',
  'UN路障': 'UN路障',
  '东部岩石': '东部岩石',
  '亡者之所': '亡者之所',
  '加热管道': '加热管道',
  '十字路口': '十字路口',
  '南部大路': '南部大路',
  '厂区大门': '厂区',
  '向上通路': '向上通路',
  '围栏破洞': '围栏破洞',
  '坠机现场': '坠机现场',
  '墓穴入口': '墓穴',
  '山边地堡': '山边地堡',
  '山间仓库': '山间仓库',
  '山间小路': '山间',
  '岩石通道': '岩石',
  '峭壁斜坡': '峭壁斜坡',
  '工厂大门': '工厂',
  '工厂棚屋': '工厂棚屋',
  '工厂远角': '工厂远角',
  '库房大门': '库房',
  '旧火车站': '旧火车站',
  '污水管道': '污水管道',
  '湖边小径': '湖边小径',
  '石间小道': '石间小道',
  '码头的船': '码头的船',
  '老加油站': '老加油站',
  '老路大门': '老路大门',
  '装甲列车': '装甲列车',
  '货运电梯': '货运',
  '通风管道': '通风管道',
  '0号门': '0号门',
  '2号门': '2号门',
  '3号门': '3号门',
  'D-2': 'D-2',
  '下水道': '下水道',
  '主电梯': '主电梯',
  '升降梯': '升降梯',
  '地下室': '地下室',
  '污水河': '污水河',
  '那艘船': '那艘船',
  '铁路桥': '铁路桥',
  '灯塔': '灯塔',
  '郊区': '郊区',
  '院子': '院子',
  '隧道': '隧道',
};

// 兜底：先去括号、去引导词，再按「≤4 字原样 / 否则取类型词 / 否则取前 3 字」。
const EXIT_TYPE_WORDS = [
  '载具撤离点', '合作撤离点', '合作撤离', '撤离点', '火车站',
  '检查站', '停车场', '地下室', '办公室', '铁路桥', '藏身处',
  '大门', '仓库', '通道', '铁路', '大路', '小路', '小道', '之路',
  '入口', '楼梯', '围墙', '缺口', '棚屋', '路障', '电梯', '管道', '窗户', '站台'
];
function exitShortFallback(name) {
  const orig = String(name || '').trim();
  const bare = orig.replace(/\s*[（(][^（()）]*[)）]\s*$/, '').trim() || orig;
  const body = bare.replace(/^(通往|前往|去往)/, '').replace(/[的之]/g, '').trim() || bare;
  if (body.length <= 4) return body;
  for (const t of EXIT_TYPE_WORDS) {
    if (body.length > t.length && body.endsWith(t)) return t;
  }
  return body.slice(0, 3);
}

function exitShortName(name) {
  const full = String(name || '').trim();
  return EXIT_SHORT_NAMES[full] || exitShortFallback(full);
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
  // 短名查表（EXIT_SHORT_NAMES 是人工定稿的 132 条全名 → 短名映射，撞名在表里已经手工分开了）。
  extracts.replaceChildren(...pins.map(pin => {
    const facet = pin.faction === 'scav' || pin.faction === 'shared' ? pin.faction : 'pmc';
    const label = document.createElement('span');
    // 图上只放一个点位小标签（2~4 个字符），全名走 title ——
    // 原来直接把名字写出来，「前往塔科夫的铁路桥」「输电通道（信号弹）」这种一条就横穿半个图，
    // 十几个挤在一起必须靠 deconflict 反复缩字号、上下错位，看着还是一团。
    label.className = 'exit pin ' + facet;
    label.textContent = exitShortName(pin.name);
    const need = Array.isArray(pin.need) ? pin.need : [];
    // 悬停第一行就是全名，后面才是派系与条件。
    label.title = String(pin.name || '')
      + '\n' + (facet === 'shared' ? 'PMC 与 Scav 共用' : facet === 'scav' ? '仅 Scav 可用' : '仅 PMC 可用')
      + (need.length ? '\n' + need.join('\n') : '')
      + (need.length ? (condOk.has(pin.name) ? '\n✓ 本局已勾选：条件已满足' : '\n（条件没勾，路线不会把它当终点；在「最近的撤离点」里点「条件?」）') : '');
    if (!exitUncond(pin)) label.classList.add('cond');
    label.dataset.name = pin.name;
    label.dataset.faction = facet;
    if (need.length) label.dataset.need = JSON.stringify(need);
    if (pin.sw) label.dataset.sw = JSON.stringify(pin.sw);
    const sn = switchNeedOf(pin);
    if (sn.length) {
      label.dataset.swneed = JSON.stringify(sn);
      label.classList.add('swneed');
    }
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
    // 按 -u/(-u-宽度) 决定往左还是往右出：锚点在缩放空间里，label 实际宽度会被 zoom 放大，
    // 所以判断要按「锚点离地图右沿还剩多少」来算，而不是写死 .82。
    label.dataset.side = pin.u >= 0.55 ? 'l' : 'r';
    placeExitLabel(label);
    return label;
  }));
  // 量尺必须强制一次样式重算：同一批节点在这段同步代码里刚被 append，还没走过真正的 layout，
  // getBoundingClientRect 会按「内容最小宽度」算（实测 69px，真实 81–129px），贪心的判压全是错的。
  deconflictExitLabels([...extracts.querySelectorAll('.exit')]);
}
fetch('extracts.json').then(r => r.json()).then(data => {
  extractData = data;
  renderedKey = undefined;
  renderExtracts();
}).catch(() => {});
// 「这个撤离点要先拉闸」：switches.json 里的开关点没有名字（n 只有 Open/Close），
// 硬绑「最近的开关」会指错方向，所以这里只标出**确定要先动开关**的出口，
// 闸在哪仍然由「开关」图层自己画（悬停出口时那层会把它点亮）。
fetch('extract-switchneed.json').then(r => r.json()).then(d => {
  switchNeed = (d && d.maps) || {};
  renderedKey = undefined;
  renderExtracts();
}).catch(() => {});
const layerState = {extracts: true, transits: true, doors: true, quests: true, track: true, loot: false, caches: true, switches: false, weapons: false, spawns: false, yxpoi: true, tasksteps: true, yx_label: true, yx_mark: true, yx_key: true, yx_doc: true, yx_boss: true, yx_side: true, yx_misc: true};
const doorsBox = document.querySelector('#doors');
const poiFiles = {loot: 'loot.json', caches: 'caches.json', spawns: 'spawns.json', switches: 'switches.json', weapons: 'weapons.json', transits: 'transits.json', yxpoi: 'yx-markers.json', tasksteps: 'task-points.json'};
// 图层文件里的图名和程序的图 id 不一定一致（v1.2.45 踩到）：
// `yx-markers.json` 只有 `factory` / `sandbox` 两个键，而地图页的 id 是
// factory4_day / factory4_night / sandbox_high —— 工厂两张图上的地名、钥匙、BOSS
// 一个都不画。`loot.json` 反过来两种键都有，所以**只在精确键取不到时**才回落，
// 否则会把 loot 的两份数据叠在一起画两遍。
const POI_MAP_FALLBACK = {factory4_day: 'factory', factory4_night: 'factory', sandbox_high: 'sandbox'};
function poiRowsOf(name, mid) {
  const byMap = (poiData[name] || {});
  const rows = byMap[mid];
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
const POI_BOX_IDS = ['loot', 'caches', 'spawns', 'switches', 'weapons', 'transits', 'yxpoi', 'tasksteps', 'quests', 'overlay', 'routesvg'];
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
// floorMatch：这一层该不该画这个点。
//
// 历史坑：合并库（task-points.json）的点带 `f` 楼层号（"1" / "2" / "-1"），而单层地图
// （woods / bigmap / shoreline …）的 floorKey 是空串 ''，于是 `p.f === floorKey` 永远不成立，
// 整层点位被静默滤光 —— 实测 woods 18 个选中任务点只剩 8 个、bigmap 16 剩 3、海岸线 17 剩 3。
// 现在的规则：
//   1) 没有楼层的点（旧数据）照旧总是显示；
//   2) 当前地图只有一层（没有 Floors 或只有 1 层）时，楼层号无从对应，全部显示；
//   3) 多层图按 floorIndexFor 把「1/2/-1」对到当前层；对不上就不画（别把二楼的点画到一楼）。
function floorMatch(p) {
  if (!p.f) return true;
  const floors = (currentMapObj && currentMapObj.Floors) || [];
  if (floors.length < 2) return true;
  const idx = floorIndexFor(p.f);
  if (idx < 0) return false;
  return floorKeyOf(floors[idx]) === floorKey;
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
const POI_R = {loot: 3.2, caches: 5.0, spawns: 4.0, switches: 3.6, weapons: 3.6, transits: 4.4, yxpoi: 3.4, tasksteps: 6.4};
// 合并库的楼层号 → 这张图的楼层分组。两份数据都用「1 / 2 / -1」这种数字，
// 而 maps.json 的层名是中文（一层/二楼/地下）。工厂有 Group 字段（Basement/Ground_Floor/
// Second_Floor/Third_Floor），实验室这几张没有 Group，只能按中文名对。对不上就留在当前层。
const FLOOR_ALIAS = {
  '1': ['一层', '地面', 'ground', 'ground_floor', '1'],
  '0': ['地面', '一层', 'ground', 'ground_floor'],
  '2': ['二层', '二楼', 'second', 'second_floor', '2'],
  '3': ['三层', '三楼', 'third', 'third_floor', '3'],
  '4': ['四层', '四楼', 'fourth', '4'],
  '-1': ['地下', '地下一层', '地下技术层', 'basement', '-1'],
  '-2': ['地下二层', '地下', 'basement', '-2'],
  '-3': ['地下三层', '地下', 'basement', '-3'],
};
function floorIndexFor(floor) {
  const want = String(floor || '').trim();
  if (!want) return -1;
  const floors = (currentMapObj && currentMapObj.Floors) || [];
  if (floors.length < 2) return -1;
  const alias = FLOOR_ALIAS[want] || [want];
  for (const f of floors) {
    const hay = ((f.Name || '') + ' ' + (f.Group || '') + ' ' + (f.SvgGroup || '')).toLowerCase();
    for (const a of alias) {
      if (hay.indexOf(String(a).toLowerCase()) >= 0) return floors.indexOf(f);
    }
  }
  return -1;
}   // 单位：屏幕像素（applyView 里按 poiPer() 换算成 viewBox 单位）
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
  switches: t => '开关', weapons: t => '固定武器', transits: t => '转移点', loot: t => '', caches: t => ''};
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
  if (!layerOn(name)) { svg.replaceChildren(); renderedDots[name] = undefined; return; }
  ensureLoaded(name);
  // key 里带上「显示已完成任务」的状态：切换那个开关时点位要整层重画，
  // 否则 key 没变会直接 return，界面上看不到任何变化。
  const key = mapID + '|' + floorKey + (layerOn('showdonepoi') ? '|d' : '');
  if (key === renderedDots[name]) return;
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
    if (stepTipEl) stepTipEl.hidden = true;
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
// 同一张矢量图里按楼层分组画的图只显示当前那层，其余分组隐藏；
// 不是楼层分组的（连接件、楼梯口之类）始终显示。
//
// 组名有两套写法，必须都认：
//   - 旧简化底图：basement / main / level2 / level3（写在 maps.json 的 SvgGroup）
//   - tarkov.dev 官方底图：Basement / Ground_Floor / Second_Floor / Third_Floor（= maps.json 的 Group）
// 只认 SvgGroup 的话，换成官方底图后工厂四层会全部叠着画。
function setSvgGroups(map) {
  const node = mapsvg.firstElementChild;
  if (!node || node.nodeName.toLowerCase() !== 'svg') return;
  const cur = floorOf(map);
  // 每层一个文件的图（实验室/迷宫）不需要按分组切层；破冰船是一张图里按甲板分组，仍要切。
  if (cur && cur.Svg && !cur.SvgGroup) return;
  const groups = ((map && map.Floors) || []).filter(f => f.SvgGroup || f.Group);
  if (!groups.length) return setSvgGroundOnly(node);
  // 官方工厂把同一层拆成 Floor/Wall/Stairs/Obstacles 等兄弟组，用后缀区分楼层：
  // 无后缀 = 地面、-b = 地下、-2 = 二楼、-3 = 三楼。只认 Basement/Ground_Floor/
  // Second_Floor/Third_Floor 这四个组名的话，站在二楼会同时看到三楼墙体和一楼地板。
  const sufOf = f => {
    const g = (f.Group || '').toLowerCase();
    if (g.startsWith('basement')) return 'b';
    if (g.startsWith('ground')) return '';
    const m = g.match(/^(second|third|fourth|fifth)_floor$/);
    return m ? { second: '2', third: '3', fourth: '4', fifth: '5' }[m[1]] : null;
  };
  const curSuf = cur ? sufOf(cur) : null;
  for (const g of node.querySelectorAll('g[id]')) {
    // 一个楼层可能有两个组名，命中任意一个就归到这一层。
    const f = groups.find(x => x.SvgGroup === g.id || x.Group === g.id);
    if (f) {
      g.style.display = floorKeyOf(f) === floorKey ? '' : 'none';
      continue;
    }
    const s = suffixOfGroup(g.id);
    if (s === null || curSuf === null) continue;
    g.style.display = s === curSuf ? '' : 'none';
  }
}
// 从组名判楼层：'' = 地面，'b' = 地下，'1'..'5' = 对应楼层，null = 不是楼层组（连接件等，始终显示）。
// 实测官方底图的后缀写法（10 张图）：
//   -U / -b                地下（Floor-U、Tarmac-U、Wall-b）
//   -1 / -2 / … / -5       对应楼层（Buildings-2、Garages-2、Floor-3）
//   -1f / -2f / -3f        对应楼层（海关 Big_red-2f、Streamers-1f、3s-2f）
//   -locked                锁定房间，楼层跟着前缀走（3s-1f-locked）
//   X_Level / X_Floor      图层本体（Ground_Level / Second_Floor），由调用方精确匹配
function suffixOfGroup(id) {
  // 楼梯另带 -up / -down 方向后缀（Stairs-2-down、Stairs-3-down），先剥掉再判楼层，
  // 否则这些组会被当成「地面」而一直显示，站二楼就能看见通往三楼的楼梯。
  let s = (id || '').replace(/-locked$/, '').replace(/-(up|down)$/, '');
  const m = s.match(/-(U|b|[1-5])f?$/);
  if (m) return m[1] === 'U' ? 'b' : m[1];
  if (/_(Level|Floor)$/.test(s) || s === 'Basement') return null;
  // 无后缀的普通组（Roads / Buildings / Rocks / Trees…）属于地面。
  return '';
}
// 官方底图只有工厂在 maps.json 里有楼层数据（四层：Basement / Ground_Floor /
// Second_Floor / Third_Floor），走上面那支精确匹配；其余图 svg 也按楼层拆成多个 <g>，
// 但没有楼层表，必须默认只显示地面层，否则地下 + 一楼 + 二楼 + … 会全部叠着画
// （实测海关五层叠起来，地形和道路完全糊掉）。
//
// 判据（唯一有判别力的那条，见 AGENTS.md）：任务区块压在地形上的覆盖率
// `_probe/official-svg/zonefit-layers.html`。切层后 9 张图 7 张持平或提升
// （海关 98.17→98.59、海岸线 98.55→99.85、立交桥 98.22→99.11、街区 99.17→99.66）。
// 工厂从 96.50 掉到 93.83，`factory-layers.html` 证明那是地下层的合法贡献 ——
// 把 Basement 加回来就回到 96.53，而工厂本来就有楼层表、不走这支，所以不受影响。
//
// 组名规律（实测官方 10 张图）：
//   Ground_Level / Ground / main             → 地面本体
//   无后缀的组（Roads / Buildings / Rocks…）  → 也是地面
//   Underground_Level / First_Floor / … Fifth_Floor → 地下 / 楼上（由精确匹配或 OFF_FLOOR_GROUP_RE 处理）
//   -U 结尾（Floor-U / Stairs-U / Tarmac-U）= 地下，-b 结尾 = 地下（工厂）
//   -1/-2/-3/-4/-5 结尾 = 对应楼层（Buildings-2 / Floor-3 / Garages-2）
//   -Nf 结尾（海关 Big_red-2f / Streamers-1f / 3s-2f）= 对应楼层
//   -locked 结尾 = 锁定房间，楼层跟前缀走（3s-1f-locked）
//   -up / -down 结尾 = 楼梯方向，剥掉再判楼层（Stairs-2-down 属于二楼）
// 注意 X_Floor 组本身常常是空壳，实体在 Buildings-2 / Big_red-2f 这类兄弟组里，
// 所以不能只藏 X_Floor —— 后缀一起藏才是对的。
const OFF_FLOOR_GROUP_RE = /^(Underground_Level|First_Floor|Second_Floor|Third_Floor|Fourth_Floor|Fifth_Floor)$/;
function setSvgGroundOnly(node) {
  for (const g of node.querySelectorAll('g[id]')) {
    const id = g.id || '';
    const s = suffixOfGroup(id);
    if (OFF_FLOOR_GROUP_RE.test(id) || ['b', '1', '2', '3', '4', '5'].includes(s)) g.style.display = 'none';
  }
}
// 切图代次：async 分支里 await 完要确认「这次切图还是最新那次」。
// 以前写的是 `if (baseSrcOf(map) !== src) return;` —— 拿 src 和自己比，恒等，等于没判，
// 切图瞬间晚到的旧 SVG 会把新图的底图顶掉（切两次图后停在上一次那张）。
let showBaseGen = 0;
async function showBase(map) {
  const src = baseSrcOf(map);
  const gen = ++showBaseGen;
  poiPerReset();   // 底图换了，#map 的布局宽度要重新量（缓存的 poiPer 立刻作废）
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
    if (gen !== showBaseGen) return;   // 已经切到别的图了，这张晚到的别再往上贴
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
    if (MINI_MODE) {
      if (image.complete) miniFit();
      else image.addEventListener('load', () => miniFit(), { once: true });
    }
  }
  poiPerReset();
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
    for (const name of Object.keys(poiFiles)) renderDots(name, true);
    // 上面 9 层都用了 deferApply，这里统一补一帧就够（不再每层各递归一次 applyView）。
    applyView();
    return;
  }
  mapEl.style.transform = `translate(${view.x}px, ${view.y}px) scale(${view.z})`;
  mapEl.style.setProperty('--inv', String(1 / view.z));
  if (extracts && !extracts.hidden) {
    const sig = floorImage + '|' + view.z.toFixed(2);
    if (sig !== exitSig) {
      exitSig = sig;
      extracts.querySelectorAll('.exit').forEach(placeExitLabel);
    }
  }
  const per = poiPer();
  for (const c of document.querySelectorAll('#loot circle, #caches circle, #spawns circle, #switches circle, #weapons circle, #transits circle, #yxpoi circle, #tasksteps circle')) {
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
  for (const a of document.querySelectorAll('#yxpoi polygon, #tasksteps polygon')) {
    a.setAttribute('stroke-width', (1.4 * per / view.z).toFixed(3));
  }
  // 地名文字的屏上字号 / 偏移 / 反向缩放都在这里跟着 view.z 重算，缩放时才不会糊成一片。
  updatePlaceLabels();
  declutterPlaceLabels(false);
  for (const ln of document.querySelectorAll('#tasksteps line.s-route')) {
    ln.setAttribute('stroke-width', (2.2 * per / view.z).toFixed(3));
  }
  for (const cs of document.querySelectorAll('#tasksteps line.s-route-case')) {
    cs.setAttribute('stroke-width', (4.8 * per / view.z).toFixed(3));
  }
  for (const aw of document.querySelectorAll('#tasksteps polygon.s-arrow')) placeArrow(aw, per);
}
// rAF 合帧（P1-D1）：拖动时 pointermove 一秒能来上百次，每次整趟 applyView
// （全图圆圈重算半径 + 地名排重）会把主线程压满、拖动发黏。现在把「改 view」和「画」分开：
// 事件里只改 view 再叫一次 scheduleApplyView()，同一帧里改多少次也只画一遍。
// 初始化 / reset / 居中这类必须当场生效的路径仍直接调 applyView()。
let viewRaf = 0, viewDirty = false;
function scheduleApplyView() {
  viewDirty = true;
  if (viewRaf) return;
  viewRaf = requestAnimationFrame(() => {
    viewRaf = 0;
    if (!viewDirty) return;
    viewDirty = false;
    applyView();
  });
}
// 把 u/v（相对底图 0..1）摆到视口正中。**所有**「居中到某个点」都必须走这里。
// 关键：u/v 是相对**内容**（#map 里那张 img/svg）的比例，所以系数只能是内容尺寸
// mapEl.offsetWidth/offsetHeight，不能是视口尺寸 screenEl.clientWidth/Height。
// 小地图里 #screen 撑满 iframe、#map 只是按 contain 塞进去的那块，两张尺寸能差 200 多 px
// （海关 1.99 宽 → 上下留一大截）。拿视口高算，v 的系数就凭空变大、误差随 view.z 线性放大：
// 用户报的「小地图放大后跟踪就不居中了」就是这个 —— autoFit 状态走 miniFit（用 mapEl，对），
// 一放大 miniAutoFit 关掉改走 centerOnArrow（原来用 rect，错），立刻开始偏、越大越偏。
function centerViewOn(u, v, zMin) {
  const w = screenEl.clientWidth || 1;
  const h = screenEl.clientHeight || 1;
  const mw = mapEl.offsetWidth || w;
  const mh = mapEl.offsetHeight || h;
  if (zMin > 0) view.z = Math.max(view.z, zMin);
  view.x = w / 2 - u * mw * view.z;
  view.y = h / 2 - v * mh * view.z;
  clampView();
  applyView();
}
function clampView() {
  const w = screenEl.clientWidth || 1, h = screenEl.clientHeight || 1;
  // 可移动范围按「内容缩放后的尺寸」算，不能只看 z：
  // 地图比视口大时（z>1，或整图铺满但更长）左上角只能落在 [空闲宽度, 0]（负值到 0）；
  // 地图比视口小时（小地图里整图塞进去），允许在 [0, 空闲] 之间居中，否则会贴在角上。
  const cw = (mapEl.offsetWidth || w) * view.z;
  const ch = (mapEl.offsetHeight || h) * view.z;
  const ax = w - cw, ay = h - ch;
  // 小地图跟随：把人放正中间所需的偏移量恰好是半个视口 ——
  // 箭头在 u=0 时要 view.x = w/2（超出严格上界 0 有 w/2），u=1 时 view.x = w/2 - cw
  // （超出严格下界 w-cw 也是 w/2）。所以「半屏」就是让图上任意一点都能居中的最小松弛量。
  // 不给这半屏，贴着地图边缘走时箭头会被夹在边上（用户报的「边缘不居中」就是这个）。
  const slack = (MINI_MODE && miniFollow) ? 0.5 : 0;
  const sx = w * slack, sy = h * slack;
  view.x = Math.min(Math.max(ax, 0) + sx, Math.max(Math.min(ax, 0) - sx, view.x));
  view.y = Math.min(Math.max(ay, 0) + sy, Math.max(Math.min(ay, 0) - sy, view.y));
}
function zoomAt(cx, cy, factor) {
  // 小地图：用户一旦自己缩放，就关掉 autoFit。
  // 不关的话 render() 每 750ms 会跑一次 miniFit()，把视口按「整图等比塞进去」重算一遍 ——
  // 表现就是「滚轮放大一下，马上跳回原大小」。壳上的加减按钮自己会关，但滚轮/双击/
  // 双指缩放走的是这里和下面的 pointermove，以前漏了。
  if (MINI_MODE) miniAutoFit = false;
  // 小地图允许缩到「整图塞进小窗」（z<1）；主页面保持 1..12，不然会被缩成一小块。
  const zmin = MINI_MODE ? 0.05 : ZMIN;
  const nz = Math.min(ZMAX, Math.max(zmin, view.z * factor));
  if (Math.abs(nz - view.z) < 1e-4) return;
  view.x = cx - (cx - view.x) * (nz / view.z);
  view.y = cy - (cy - view.y) * (nz / view.z);
  view.z = nz;
  clampView();
  scheduleApplyView();   // 滚轮/双击会连发，合并到下一帧再画
}
function resetView() {
  view.x = 0; view.y = 0; view.z = 1;
  applyView();
  if (MINI_MODE) { miniAutoFit = true; miniFit(); }
}
// 小地图：把整张图等比塞进这块 iframe（原来 mini.html 自己算 fit()，现在由同一套页面做）。
// autoFit 开着时每帧重算 —— 底图是异步换了 src 才有的尺寸，一次性算准不现实。
let miniAutoFit = true;
function miniFit() {
  if (!MINI_MODE || !miniAutoFit) return;
  const w = screenEl.clientWidth || 0, h = screenEl.clientHeight || 0;
  const mw = mapEl.offsetWidth || 0, mh = mapEl.offsetHeight || 0;
  if (!w || !h || !mw || !mh) return;
  // 整图可见（contain）：小地图要和主界面显示「同一份内容」，主界面看到的是整张图，
  // 小窗就不能只给一个放大的局部。上下多出来的那条空白由 #screen/#map 的深色底兜住，
  // 看起来是留边，不是透出桌面。
  const s = Math.min(w / mw, h / mh);
  const z = Math.max(0.05, Math.min(ZMAX, s));
  view.z = z;
  // 有实时位置就以箭头为中心；位置过期（上一局）就用地图中心，别把视口推到图外。
  const lp = lastPosition && !posStale() ? lastPosition : null;
  const cu = lp ? Math.min(1, Math.max(0, lp.U)) : 0.5;
  const cv = lp ? Math.min(1, Math.max(0, lp.V)) : 0.5;
  view.x = w / 2 - cu * mw * z;
  view.y = h / 2 - cv * mh * z;
  clampView();
  applyView();
}
if (typeof ResizeObserver === 'function') {
  let lastW = 0, lastH = 0;
  new ResizeObserver(() => {
    const w = mapEl.clientWidth, h = mapEl.clientHeight;
    if (w === lastW && h === lastH) return;
    lastW = w; lastH = h;
    poiPerReset();   // 宽度变了：poiPer 的缓存（屏幕像素 ↔ viewBox 的换算率）必须重算
    // 小地图：底图是异步插进来的，尺寸一变就得重新等比塞一遍，否则会一直停在上一次的空尺寸上。
    if (MINI_MODE) miniFit();
    applyView();
  }).observe(mapEl);
}
// 兜底：窗口尺寸变了（#screen 的宽度是按视口算的）直接作废 poiPer 缓存，不等下一帧的观察器。
window.addEventListener('resize', poiPerReset);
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
    // 双指缩放直接改 view.z（不走 zoomAt），同样要关 autoFit。
    if (MINI_MODE) miniAutoFit = false;
    const [a, b] = [...pointers.values()];
    const d = Math.hypot(a.x - b.x, a.y - b.y);
    const nz = Math.min(ZMAX, Math.max(ZMIN, pinch.z0 * d / pinch.d0));
    const mx = (a.x + b.x) / 2 - r.left, my = (a.y + b.y) / 2 - r.top;
    view.z = nz;
    view.x = mx - (pinch.mx - r.left - pinch.x0) * (nz / pinch.z0);
    view.y = my - (pinch.my - r.top - pinch.y0) * (nz / pinch.z0);
  } else if (pointers.size === 1) {
    // 小地图里手动拖动同样要关 autoFit，否则下一拍 miniFit() 会把位置算回去（拖了等于没拖）。
    if (MINI_MODE) miniAutoFit = false;
    view.x += dx; view.y += dy;
  } else return;
  clampView();
  scheduleApplyView();   // 拖动/双指缩放：一帧只画一次（以前每个 pointermove 都整趟重画）
});
function endPointer(e) {
  pointers.delete(e.pointerId);
  if (pointers.size < 2) pinch = null;
  if (!pointers.size) screenEl.classList.remove('dragging');
}
screenEl.addEventListener('pointerup', endPointer);
screenEl.addEventListener('pointercancel', endPointer);
screenEl.addEventListener('lostpointercapture', endPointer);
const zoomBarEl = document.querySelector('#zoombar');
if (zoomBarEl) zoomBarEl.addEventListener('click', e => {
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
setInterval(() => { if (!document.hidden && !MINI_MODE) asLoad(); }, 2000);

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
  if (s.blocked) bits.push('还有 ' + s.pendingCount + ' 张删不动（' + fmtBytes(s.pendingBytes) + '），已生成清理脚本');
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
    scNoteSet(scRunNote(d), 12000);
    scPaint(d);
  } catch (e) {
    scNoteSet('清理失败：' + e);
  }
};
// scRunNote 把一次清理的结果说成人话。删不动时必须给出下一步动作——
// 以前这里对 deleted:0 一律回「没有可删的」，把 HIPS 拦截伪装成了「本来就没东西删」。
function scRunNote(d) {
  if (d.blocked && d.pendingCount) {
    return '删不动 ' + d.pendingCount + ' 张（' + fmtBytes(d.pendingBytes) + '）：安全软件拦住了本程序的删除操作。' +
           '已生成 ' + d.pendingBat + '，双击运行一次即可清掉。';
  }
  if (d.deleted) return '删了 ' + d.deleted + ' 张，释放 ' + fmtBytes(d.freed);
  return '没有可删的（自动截图还没超过保留张数）';
}
scEnabled.onchange = scSave;
scKeep.onchange = scSave;
scLoad();
setInterval(() => { if (!document.hidden && !MINI_MODE) scLoad(); }, 4000);
let updateTimer = null;
function updatePaint(s) {
  if (!s) return;
  // 百分比是「这一次更新整体走到哪」：只有一句「正在更新：下载地图数据…」时，
  // 9MB 下到一半和卡死看起来是一样的，用户没法判断该等还是该重开。
  const pct = Math.max(0, Math.min(100, s.percent || 0));
  const bar = s.running ? '[' + pct + '%] ' : (s.done ? '[100%] ' : '');
  if (s.running) {
    updateBtn.disabled = true;
    updateLine.textContent = '正在更新：' + bar + (s.step || '准备中') +
      ((s.msgs || []).length ? '\n' + (s.msgs || []).join('\n') : '');
    updateLine.style.whiteSpace = 'pre-line';
  } else if (s.error) {
    updateBtn.disabled = false;
    updateLine.textContent = '更新失败' + (pct ? '（停在 ' + pct + '%）' : '') + '：' + s.error;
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
    taskIndex = new Map(), prereqNames = new Map(), taskSecOpen = {ready: false, locked: false, done: false},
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
// taskNumber() 在 v1.2.41 取消数字角标后已无人调用，随之删除 —— 别再加回来，
// 任务面板里的序号是「这张图上第几个任务」，换一张图就变，不能当地图上的定位标识。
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
  if (MINI_MODE) return;
  // P0-7：首屏 /tasks-selected 还没回来（或回来了但不是 2xx）时，selectedTasks / doneTasks
  // 还是**空集合**。这时候发 POST 等于拿空集合覆盖磁盘上的进度 —— 用户攒了几百个勾选，
  // 开页面点一下别的按钮就全没了。进度没就绪就一个字节都不许写。
  // 回滚：删掉这两行（外面那处 + 定时器里那处）即可恢复旧行为。
  if (!taskStateReady) return;
  clearTimeout(saveTimer);
  saveTimer = setTimeout(() => {
    // 必须归零：这个变量留着上一次的定时器 id 就永远为真，
    // 轮询那边会一直以为「还有一次保存没发出去」，界面从此不再自动更新。
    saveTimer = 0;
    // 定时器 150ms 内也可能被别的路径关掉就绪状态，发之前再看一眼。
    if (!taskStateReady) { savingNow = false; return; }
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
  for (const name of ['tasksteps']) {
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
    const pad = 0.022;
    const u = Math.min(1 - pad, Math.max(pad, center[0]));
    const v = Math.min(1 - pad, Math.max(pad, center[1]));
    centerViewOn(u, v, 5);
    flashSpot(u, v);
  } catch (e) {
    statusLine.textContent = '定位失败：' + e;
  }
}
// 定位到合并库里的一个点（任务卡片缩略图、图上点位共用）。
// 和 gotoZone 的区别：点的坐标就是 u/v，没有 zone 那种 image 字段 —— 楼层按 f 找，
// 找不到就留在当前层（上层/下层点位在这张图上本来就能看见）。
async function gotoPoint(wantMap, point) {
  if (!point) return;
  const c = [point.u, point.v];
  if (wantMap === mapID) {
    applyPointFocus(c, point.f);
    return;
  }
  await gotoZone(wantMap, '', c, point.f || '');
}
// 已经在这张图上时的定位动作（gotoZone 里那段核心逻辑抽出来复用）。
function applyPointFocus(c, floor) {
  const idx = floorIndexFor(floor);
  if (idx >= 0) {
    const floors = currentMapObj.Floors;
    const nextKey = floorKeyOf(floors[idx]);
    if (nextKey !== floorKey) {
      // 同图跨楼层跳转（点某个二楼点位的缩略图）：只改 floorKey 是不够的 ——
      // 750ms 后的 refresh()/render() 会用服务端给的楼层把 floorKey 覆盖回去，
      // 表现为「跳过去一下又弹回原来那层」。所以两边一起走：
      //   1) POST manual-floor 让后端也切过去（下一拍 render 不会再翻回来）；
      //   2) 本地立刻切层 + 重画当前楼层相关图层，不等那 750ms。
      floorKey = nextKey;
      manualFloor = nextKey;
      renderedKey = undefined;
      fetch('manual-floor?id=' + encodeURIComponent(nextKey), {method: 'POST'}).catch(() => {});
      showBase(currentMapObj);      // 一层一个 svg 文件的图（实验室/迷宫）要换底图
      try { setSvgGroups(currentMapObj); } catch (_) {}
      renderExtracts();
      renderDoors();
      for (const name of Object.keys(poiFiles)) renderDots(name, true);
      updateFloorButtons(currentMapObj);
      updateCounts();
      applyView();
    }
  }
  const pad = 0.022;
  const u = Math.min(1 - pad, Math.max(pad, c[0]));
  const v = Math.min(1 - pad, Math.max(pad, c[1]));
  centerViewOn(u, v, 5);
  flashSpot(u, v);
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
  if (extracts && !extracts.hidden) {
    const sig = floorImage + '|' + view.z.toFixed(2);
    if (sig !== exitSig) {
      exitSig = sig;
      extracts.querySelectorAll('.exit').forEach(placeExitLabel);
    }
  }
  mapEl.append(dot);
  setTimeout(() => dot.remove(), 2400);
}
// eftarkov 中文 Wiki 用的是同一套 BSG 任务 id（/task/<id> 直接就是中文任务页），
// 少数太新的任务那边还没收录，点进去会落到任务列表页，自己按任务名搜一下即可。
function guideURL(task) {
  return 'https://www.eftarkov.com/task/' + task.id;
}
// P0-8：外链协议白名单。任务数据里的 wiki / 攻略图坐标链接来自第三方 JSON，
// 直接塞进 <a href> 就等于让数据决定跳转协议 —— `javascript:` / `data:` / `file:`
// 在 WebView2 里是能跑的。只放行 http(s)，其余一律当"没有这个链接"处理。
function safeHttpUrl(v) {
  const s = String(v || '').trim();
  return /^https?:\/\//i.test(s) ? s : '';
}
// 当前地图上、这个任务的所有点位（按目标顺序）。floor 用 zone.top 粗判，没有就空。
// 这个任务在当前图上的点位。**只读合并库**（poiData.tasksteps）：
//   - 我们自己 zones 的中心点（有区域框、没有楼层）
//   - 另一份现成数据补齐的点（有楼层、完全没有区域框）
// 两份在生成期按「同源去重 + 楼层借用」处理好，运行期只再做一件收尾：把「同任务同步骤、
// 挤在一处」的两个点并成一个圈（mergeNearSteps，见那里的注释）。别在这一层做跨任务合并。
function taskShotsOnMap(task) {
  const rows = mergeNearSteps(poiRowsOf('tasksteps', mapID));
  return rows.filter(p => p.t === task.id);
}
// 缩略图底下那行小字：楼层 + 这一步做什么。
// 楼层只认合并库的 f 字段（生成期从小地图的另一份数据借来的），不要拿 zone 的 top 当楼层 ——
// tasks.json 的 zone 没有 floor，top 是命中框顶点坐标（-1.69 / 17.41），会显示成「第 17.41 层」。
function zoneHint(z) {
  const f = z.f ? String(z.f) : '';
  const head = (z.d || '').slice(0, 16) || '地图点位';
  return (f ? '第 ' + f + ' 层 · ' : '') + head;
}
// 「要捡什么」段：任务涉及的物品。请求 /task-needs?id=，拿到后往卡片顶部插一段。
// 任务在本地没有物品类目标时整段不出现（不占地方）。
// hideoutLines：把 /task-needs 回来的 hideout（{设施: [{lv,qty}]}）拍成
// 「武器架 2 级 ×10」这种能念出来的行。藏身处需求是逐级累加的，同一设施多级各算一条。
function hideoutLines(it) {
  const out = [];
  const h = it && it.hideout;
  if (!h) return out;
  for (const st of Object.keys(h)) {
    for (const one of h[st] || []) {
      out.push(st + ' ' + one.lv + ' 级' + (one.qty > 1 ? ' ×' + one.qty : ''));
    }
  }
  return out;
}

function renderTaskNeeds(task) {
  if (!task) return;
  fetch('task-needs?id=' + encodeURIComponent(task.id))
    .then(r => r.json())
    .then(data => {
      if (cardTaskId !== task.id) return;    // 卡片已经切到别的任务了，别乱插
      const items = (data && data.items) || [];
      if (!items.length) return;
      const box = document.createElement('div');
      box.className = 'tc-needs';
      const title = document.createElement('b');
      title.textContent = '要捡 / 要带 · ' + items.length + ' 样';
      box.append(title);
      for (const it of items) {
        const chip = document.createElement('button');
        chip.className = 'tc-need' + (it.opt ? ' opt' : '');
        const house = hideoutLines(it);
        chip.title = [it.name, it.count > 1 ? '×' + it.count : '', it.where || '',
          it.fir ? '必须战局中找到（买来的不算）' : '',
          house.length ? '藏身处还要：' + house.join('、') : '']
          .filter(Boolean).join('\n');
        const nm = document.createElement('span');
        nm.textContent = it.name + (it.count > 1 ? ' ×' + it.count : '');
        chip.append(nm);
        if (it.fir) {
          // FIR：这件必须自己带出来才算数。买来的交不了任务，别让人白买一份。
          const fr = document.createElement('em');
          fr.className = 'tc-need-fir';
          fr.textContent = '战局中找到';
          chip.append(fr);
        }
        if (house.length) {
          // 藏身处那条线：交完任务别扔，盖房还要。只显示第一个设施 + 总数量，其余进 title。
          // 玩家设过藏身处等级时，这个数只算「已经建到的那几级」，标题要标明。
          const hs = document.createElement('em');
          hs.className = 'tc-need-h';
          hs.textContent = '藏身处 ' + it.hideoutQty + ' 件' + (data.hideoutFiltered ? '（已建等级）' : '');
          chip.append(hs);
        }
        if (it.where) {
          const sub = document.createElement('i');
          sub.textContent = it.where;
          chip.append(sub);
        }
        chip.onclick = () => openItemCard(it.id);
        box.append(chip);
      }
      const meta = taskCard.querySelector('.tc-meta');
      if (meta && meta.nextSibling) taskCard.insertBefore(box, meta.nextSibling);
      else taskCard.append(box);
    })
    .catch(() => {});
}
// 打开物价页并定位到某个物品。items-ui.js 导出的是 window.__itemsUI（open/close/openAt），
// 没有它就退到「点开物价按钮」——至少让人自己找到那一页。
function openItemCard(itemID) {
  if (!itemID) return;
  const ui = window.__itemsUI;
  if (ui && typeof ui.openAt === 'function') {
    try { ui.openAt(itemID); return; } catch (e) { /* 退到下面 */ }
  }
  const btn = [...document.querySelectorAll('button')]
    .find(b => (b.textContent || '').indexOf('物价') >= 0);
  if (btn) btn.click();
}

// reveal=true：用户主动点的（点任务名 / 点「攻略」），打开后把卡片滚进视野。
// 重渲染时的自动刷新不传 reveal —— 用户正看着别处，不该被强制拉走。
function openTaskCard(task, reveal) {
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

  // 「要捡什么」：这个任务需要拿到/带上/放置的东西（物品名 + 数量 + 在哪一步）。
  // 数据来自 items.json 的精确引用 + 目标描述 + 攻略文本三路合并，点物品名直接跳物价页。
  renderTaskNeeds(task);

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
        if (next) openTaskCard(next, true);   // 点前置任务也是用户主动的，同样滚进视野
      };
      box.append(chip);
    }
    taskCard.append(box);
  }

  // 任务点位缩略图：这个任务在这张图上标了几个点，就按顺序排一排 —— 点哪个就把视图切过去。
  // 点位来自合并库（task-points.json）：我们自己 zones 的中心点 + 另一份现成数据补齐的
  // 「我们完全没有标点的任务」，楼层也一并带上。没有任何点位的任务整段不出现。
  const shots = taskShotsOnMap(task);
  if (shots.length) {
    const sTitle = document.createElement('h3');
    sTitle.textContent = '这张图上的点位（' + shots.length + ' 个）';
    taskCard.append(sTitle);
    const strip = document.createElement('div');
    strip.className = 'tc-shots';
    shots.forEach((z, i) => {
      const box = document.createElement('button');
      box.className = 'tc-shot' + (i === 0 ? ' on' : '');
      box.title = '第 ' + (i + 1) + ' 个点位 · 点一下切过去';
      const idx = document.createElement('span');
      idx.className = 'tc-shot-idx';
      idx.textContent = i + 1;
      box.append(idx);
      const label = document.createElement('span');
      label.className = 'tc-shot-name';
      label.textContent = zoneHint(z);
      box.append(label);
      box.onclick = () => {
        for (const b of strip.children) b.classList.remove('on');
        box.classList.add('on');
        gotoPoint(mapID, z);
      };
      strip.append(box);
    });
    taskCard.append(strip);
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
      // 目标自带 zones：优先用它（有区域框，切过去能看到范围）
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
      // P0-8：g.map 来自 task-guides.json，只认 http(s)。不合法就整条链接不渲染。
      const jumpUrl = safeHttpUrl(g.map);
      if (jumpUrl) {
        const jump = document.createElement('a');
        jump.className = 'tc-guide-map';
        jump.href = jumpUrl;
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
  // P0-8：task.wiki 同样只认 http(s)，不合法就整条「Wiki（英文）」不渲染。
  const wikiUrl = safeHttpUrl(task.wiki);
  if (wikiUrl) {
    const wiki = document.createElement('a');
    wiki.href = wikiUrl;
    wiki.target = '_blank';
    wiki.rel = 'noreferrer';
    wiki.textContent = 'Wiki（英文）';
    links.append(wiki);
  }
  taskCard.append(links);
  taskCard.hidden = false;
  if (reveal) revealTaskCard();
}
// 卡片挂在 #tasks 的最下面（任务列表、本图要带什么都在它上面）。
// 点第一行任务的「攻略」时，卡片出现在几千像素之外 —— 用户看到的是「点了没反应」。
// 只滚 #side 这一个容器（整页唯一的滚动条），把卡片顶推到面板顶部；
// 已经在视野里就一点不动，免得重渲染时每次都跳。
function revealTaskCard() {
  const side = document.querySelector('#side');
  if (!side) return;
  stopTaskCardWatch();
  const align = () => {
    const s = side.getBoundingClientRect(), c = taskCard.getBoundingClientRect();
    if (c.top >= s.top && c.bottom <= s.bottom) return false;
    // 卡片比视口还高就对齐顶部（先看开头），装得下就对齐底部（整张都露出来）。
    side.scrollTop += (c.height > s.height) ? (c.top - s.top - 8) : (c.bottom - s.bottom + 8);
    return true;
  };
  align();
  // 卡片打开后高度还会变两次：`renderTaskNeeds()` 要等 /task-needs 回来才插物品 chip，
  // 攻略图 `<img>` 是懒加载 —— 只量一次会停在「刚打开时的高度」上。
  // 实测：第一帧量到的高度比最终**高**（物品 chip 还没来、段落先按单行占位），
  // 于是走了「对齐顶部」分支；等它缩短之后底部仍然超出 50px 被切掉，只靠一次测量定不下来。
  //
  // 放手条件只能是**用户真的动了**（滚轮 / 触摸 / 按键 / 指针按下），
  // 不能拿「scrollTop 和我要的值不一样」当判据：按钮 click 之后浏览器自己会把
  // 获得焦点的按钮滚进视野，那一跳会把我们的对齐值改掉 —— 拿它当「用户接管」
  // 就会在第一帧立刻退出，用户看到的还是没滚到位（v1.2.79 就是这么失败的）。
  const deadline = performance.now() + 1500;
  const tick = () => {
    taskCardAlignRaf = 0;
    align();
    if (performance.now() < deadline) taskCardAlignRaf = requestAnimationFrame(tick);
  };
  taskCardAlignRaf = requestAnimationFrame(tick);
  if (window.ResizeObserver) {
    taskCardWatch = new ResizeObserver(() => { if (taskCardWatch) align(); });
    taskCardWatch.observe(taskCard);
  }
  const abort = () => stopTaskCardWatch();
  // 只认「用户自己在滚动」这三种，**不挂 pointerdown**：点「攻略」按钮那次点的
  // pointerdown 会冒泡到 #side，一挂上就把自己刚刚做的对齐取消掉。
  // 再延后一拍挂，避开同一次点击事件链（这两条是契约，别动）。
  // 挂上去的监听器与这个延迟 timer 都要记账：早先每次开卡片都往 #side 上多叠 3 个
  // 从没触发过的 once 监听，timer 也没人清 —— 卡片开合几十次就攒一把僵尸回调。
  clearTimeout(taskCardBindTimer);
  taskCardBindTimer = setTimeout(() => {
    taskCardBindTimer = 0;
    if (!taskCardWatch) return;
    for (const ev of ['wheel', 'touchstart', 'keydown']) {
      const opts = {passive: true, once: true};
      side.addEventListener(ev, abort, opts);
      taskCardWatchEvents.push({el: side, ev, fn: abort, opts});
    }
  }, 0);
  clearTimeout(taskCardWatchTimer);
  taskCardWatchTimer = setTimeout(stopTaskCardWatch, 3000);   // 用户迟迟不动也不许一直抢滚动
}
let taskCardWatch = null, taskCardWatchTimer = 0, taskCardAlignRaf = 0;
let taskCardBindTimer = 0, taskCardWatchEvents = [];
function stopTaskCardWatch() {
  clearTimeout(taskCardWatchTimer);
  clearTimeout(taskCardBindTimer);
  taskCardBindTimer = 0;
  // 显式摘掉挂在 #side 上的「放手」监听（once 只在**触发过**时自动移除，
  // 没触发就一直是活的），否则卡片开合几次就攒下一把僵尸回调。
  for (const it of taskCardWatchEvents) {
    try { it.el.removeEventListener(it.ev, it.fn, it.opts); } catch (_) {}
  }
  taskCardWatchEvents = [];
  if (taskCardAlignRaf) { cancelAnimationFrame(taskCardAlignRaf); taskCardAlignRaf = 0; }
  if (!taskCardWatch) return;
  taskCardWatch.disconnect();
  taskCardWatch = null;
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
  name.onclick = e => { e.preventDefault(); openTaskCard(task, true); };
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
  acts.append(taskButton('info', '攻略', '展开这个任务的目标、前置和定位按钮', () => openTaskCard(task, true)));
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
function taskSection(title, tasks, key, forceOpen) {
  const box = document.createElement('details');
  box.className = 'tsec';
  box.open = forceOpen || !!taskSecOpen[key];
  // forceOpen（搜索时）只影响这一次渲染，不写回 taskSecOpen ——
  // 否则搜一次就把「默认收起」永久改成展开了。
  if (!forceOpen) box.addEventListener('toggle', () => { taskSecOpen[key] = box.open; });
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
  // 搜索框本身就在 #tasks 里：没有匹配时若把整块隐藏，输入框跟着消失 ——
  // 用户看到的就是「一搜索就消失」，而且连清空关键词的入口都没了（v1.2.72 修）。
  // 规矩：#tasks 只在「这张图根本没有任务、且没在搜索」时隐藏；搜索中永远留着框。
  const noMatch = !!q && !shown.length;
  tasksBox.hidden = !shown.length && !q;
  const keepScroll = taskList.scrollTop;
  taskList.textContent = '';
  updateTaskMeta();
  // 搜索没命中时给一句明确的话，而不是让列表空着（空列表 + 搜索框还在，容易被当成卡住）。
  if (noMatch) {
    const none = document.createElement('div');
    none.className = 'tnomatch';
    none.textContent = '这张图的任务里没有匹配「' + q + '」的。换个词，或者清空搜索看全部。';
    taskList.append(none);
    taskList.scrollTop = keepScroll;
    return;
  }
  const active = [], ready = [], locked = [], finished = [];
  for (const task of shown) {
    const status = taskStatus(task);
    if (status === 'done') finished.push(task);
    else if (status === 'locked') locked.push(task);
    else if (status === 'active') active.push(task);
    else ready.push(task);
  }
  // 只有「进行中」直接铺在列表上 —— 那是这一趟真正要做的。
  // 「可接但没勾」条数最多（海关一次能到 40+ 条），全铺出来会把下面的
  // 「本图要带什么」和任务卡片挤到几百行之外（用户报的「看攻略要拉到最下面太多了」）。
  // 所以和「未解锁 / 已完成」一样折进 <details>，默认收起，点开才铺。
  for (const task of active) taskList.append(taskRow(task));
  if (ready.some(task => expandedTasks.has(task.id))) taskSecOpen.ready = true;
  if (locked.some(task => expandedTasks.has(task.id))) taskSecOpen.locked = true;
  if (finished.some(task => expandedTasks.has(task.id))) taskSecOpen.done = true;
  // 搜索时强制展开「未接取」：否则搜到的全落在收起的段落里，用户会以为没搜到。
  const force = !!q;
  if (ready.length) taskList.append(taskSection('未接取 · 可接但还没勾进行中 (' + ready.length + ')', ready, 'ready', force));
  if (locked.length) taskList.append(taskSection('未解锁 · 先完成前置才会出现在上面 (' + locked.length + ')', locked, 'locked', force));
  if (finished.length) taskList.append(taskSection('已完成 (' + finished.length + ')', finished, 'done', force));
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
      // P0-8：只认 http(s)。中文攻略那条是常量前缀，不受影响；
      // 英文 wiki 这条来自任务数据，协议不合法就整条不输出。
      const enUrl = safeHttpUrl(task.wiki);
      if (enUrl) {
        const en = document.createElement('a');
        en.className = 'wiki-en';
        en.href = enUrl;
        en.target = '_blank';
        en.rel = 'noreferrer';
        en.textContent = '英文 Wiki ↗';
        en.style.marginLeft = '10px';
        detail.append(en);
      }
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

// 同一个目标在图上只留一种标记：汉字圆圈。数字角标已取消（v1.2.41）。
//
// 背景：历史上两层各自独立画过同一个目标 ——
//   #quests   图层：zone 中心一个 19px 的「编号」角标（编号 = 任务面板里的序号）+ 区域框；
//   #tasksteps 图层：同样是 zone 中心（坐标就是 zone.c），画「汉字」圆圈 + 路线 + 悬停卡片。
// 以前两份数据的坐标系不是同一个（见 tools/convert-yx-taskpoints.py 的说明），点位整体偏移，
// 两层碰巧错开，看起来像两处不同的地方；坐标系修好之后它们精确重合，同一处叠了
// 「数字圆 + 汉字圆」两个标记 —— 用户报的「数字点位」就是这个。
//
// v1.2.39 先让「离得够近」的角标让位给圆圈，v1.2.40 把挤在一处的圆圈合并，
// v1.2.41 用户明确要求「只留一种」：数字角标彻底不再绘制，`#questPins` 只做清空。
//   - 当前楼层的目标全部由圆圈标出（实测 597 个 zone 里 594 个有圆圈落点）；
//   - 圆圈只画当前楼层，所以 `#quests` 剩下的职责是「别的楼层还有目标」的虚线框提示，
//     以及极少数同层的大范围区域（任务卡片里点「定位」也仍然用 zone.c，不受影响）。
//
// 框也要设门槛：597 个 zone 里 52% 的框只有 2.5~9 屏幕像素宽，画出来就是一团脏点 ——
// 那等于又把「第二种点位」造回来了。这里与小圆圈共用 16 屏幕像素门槛。
const QUEST_AREA_MIN_PX = 16;
function stepPointsByTask() {
  const out = new Map();
  if (!layerOn('tasksteps')) return out;
  const rows = poiRowsOf('tasksteps', mapID);
  for (const p of rows) {
    if (!floorMatch(p)) continue;
    if (!out.has(p.t)) out.set(p.t, []);
    out.get(p.t).push(p);
  }
  return out;
}
function coveredByStep(steps, zone) {
  if (!steps || !steps.length) return false;
  const c = zone.c || [];
  if (c.length < 2) return false;
  for (const p of steps) {
    if (Math.abs(p.u - c[0]) <= QUEST_AREA_SAME && Math.abs(p.v - c[1]) <= QUEST_AREA_SAME) return true;
  }
  return false;
}
// 「这一处的点已被圆圈占住」的判定半径。只用来决定「框还要不要画」，与画点无关。
const QUEST_AREA_SAME = 0.012;
// zone 的框在屏幕上够不够大（宽或高任一超过 QUEST_AREA_MIN_PX）。
function zoneAreaBig(zone) {
  const poly = zone.poly || [];
  if (poly.length < 3) return false;
  const xs = poly.map(q => q[0] * poiW), ys = poly.map(q => q[1] * poiH);
  const per = poiPer();
  const bw = (Math.max.apply(null, xs) - Math.min.apply(null, xs)) / per;
  const bh = (Math.max.apply(null, ys) - Math.min.apply(null, ys)) / per;
  return bw > QUEST_AREA_MIN_PX || bh > QUEST_AREA_MIN_PX;
}
function zoneArea(zone) {
  const poly = zone.poly || [];
  if (poly.length < 3) return 0;
  const xs = poly.map(q => q[0]), ys = poly.map(q => q[1]);
  return (Math.max.apply(null, xs) - Math.min.apply(null, xs)) * (Math.max.apply(null, ys) - Math.min.apply(null, ys));
}

// 只画「区域框」，一个点状标记都不画（v1.2.41 起数字角标彻底取消）。
function renderQuestMarks() {
  questsSvg.replaceChildren();
  questPins.replaceChildren();
  if (!mapID || !layerOn('quests')) { updateCounts(); return; }
  const chosen = mapTaskList().filter(task => selectedTasks.has(task.id));
  const stepsByTask = stepPointsByTask();
  chosen.forEach(task => {
    const color = taskColor(task);
    const zones = taskZones(task);
    const here = zones.filter(zoneOnFloor);
    const there = zones.filter(z => !zoneOnFloor(z));
    const steps = stepsByTask.get(task.id);
    // 别的楼层：虚线空框，只表明「这个任务在这一带还有目标，但要换层」。
    // 每层最多一个框，取最大的那个 zone —— 工厂一张图有 4 层、每层挂十几个小 zone，
    // 逐个画就是一片虚线噪声，等于又造出第二种点位。
    const byFloor = new Map();
    for (const zone of there) {
      const fk = zoneFloorKey(zone);
      if (!zoneAreaBig(zone)) continue;
      const prev = byFloor.get(fk);
      if (!prev || zoneArea(zone) > zoneArea(prev)) byFloor.set(fk, zone);
    }
    for (const [fk, zone] of byFloor) {
      const polygon = document.createElementNS('http://www.w3.org/2000/svg', 'polygon');
      polygon.setAttribute('points', zone.poly.map(([u, v]) => (u * poiW).toFixed(1) + ',' + (v * poiH).toFixed(1)).join(' '));
      polygon.setAttribute('fill', 'none');
      polygon.setAttribute('stroke', color);
      polygon.setAttribute('stroke-opacity', '0.16');
      polygon.setAttribute('stroke-width', '1.1');
      polygon.setAttribute('stroke-dasharray', '3 3');
      polygon.setAttribute('vector-effect', 'non-scaling-stroke');
      const t = document.createElementNS('http://www.w3.org/2000/svg', 'title');
      t.textContent = task.name + '：目标在' + floorName(fk) + '，不在当前楼层（只是提示，别按它走）';
      polygon.append(t);
      questsSvg.append(polygon);
    }
    // 当前楼层：只有「范围够大」且「这一处没有圆圈落点」的才画框。
    for (const zone of here) {
      if (coveredByStep(steps, zone)) continue;
      if (!zoneAreaBig(zone)) continue;
      const polygon = document.createElementNS('http://www.w3.org/2000/svg', 'polygon');
      polygon.setAttribute('points', zone.poly.map(([u, v]) => (u * poiW).toFixed(1) + ',' + (v * poiH).toFixed(1)).join(' '));
      polygon.setAttribute('fill', color + '22');
      polygon.setAttribute('stroke', color);
      polygon.setAttribute('stroke-width', '1.8');
      const t = document.createElementNS('http://www.w3.org/2000/svg', 'title');
      t.textContent = task.name + '：' + (taskObjectives(task).map(o => o.desc).join(' / ') || '');
      polygon.append(t);
      questsSvg.append(polygon);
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
// 没对上的行：后端一直在返回（/scan-tasks 是整行原文、/scan-tasks-all 是行数），
// 但以前只塞进 tooltip，主界面看不见 —— 丢行等于没丢。这里把原文摊开，让人能判断
// 是噪声（筛选标签、等级、商人名）还是真丢了一条任务。
const scanLostBox = document.querySelector('#scanlost');
const scanLostBar = document.querySelector('#scanlostbar');
const scanLostMsg = document.querySelector('#scanlostmsg');
const scanLostList = document.querySelector('#scanlostlist');
let scanLostRows = [];
if (scanLostBar) {
  scanLostBar.onclick = () => {
    const open = scanLostBox.classList.toggle('open');
    scanLostBar.setAttribute('aria-expanded', open ? 'true' : 'false');
    scanLostBar.querySelector('i').textContent = open ? '收起' : '展开';
  };
}
// 只留像任务名的行：任务界面上的噪声（等级 4、商人名、筛选标签）太多，全铺出来没人看。
// 判断很粗：含汉字、不是纯数字、长度 >= 2、且没被认成任何任务。
function looksLikeTaskLine(s) {
  const t = String(s || '').trim();
  if (t.length < 2) return false;
  if (!/[\u4e00-\u9fff]/.test(t)) return false;
  if (/^[\d\s.\-–—]+$/.test(t)) return false;
  return true;
}
function setScanLost(rows) {
  if (!scanLostBox) return;
  const list = (rows || []).filter(looksLikeTaskLine);
  scanLostRows = list;
  if (!list.length) {
    scanLostBox.hidden = true;
    scanLostBox.classList.remove('open');
    scanLostBar.setAttribute('aria-expanded', 'false');
    scanLostBar.querySelector('i').textContent = '展开';
    scanLostList.textContent = '';
    return;
  }
  scanLostBox.hidden = false;
  scanLostMsg.textContent = list.length + ' 行没对上任务名（点开看原文）';
  scanLostList.textContent = '';
  list.slice(0, 60).forEach((text, i) => {
    const row = document.createElement('div');
    row.className = 'l';
    const n = document.createElement('b');
    n.textContent = String(i + 1);
    const s = document.createElement('span');
    s.textContent = text;
    row.append(n, s);
    scanLostList.append(row);
  });
  if (list.length > 60) {
    const more = document.createElement('div');
    more.className = 'l';
    more.textContent = '…还有 ' + (list.length - 60) + ' 行';
    scanLostList.append(more);
  }
}
// 把扫到的任务落成勾选：游戏里显示「已完成」的直接标完成，其余按「进行中」勾上。
// 这样下次接新任务、扫一遍，已经做完的会自动归位，不用一条条点。
// 同名任务只挑一个：截图里只有名字，而任务库里有同名不同段的情况
// （「新起点」是 25/30/35/40 四段，PVP/PVE 也有两版）。以前 find 永远命中第一条，
// 游戏里在做 30 段、界面勾住的却是 25 段，任务列表自然跟游戏对不上，
// 而且首次扫描会把 4 个同名 id 全部勾上，新增数量也跟着虚高。
// 规则：已勾选的优先 → 未完成的里等级最低那段 → 全都完成时等级最低那段。
function pickTaskByName(name, wantDone) {
  const cands = allTasks.filter(t => t.name === name);
  if (!cands.length) return null;
  const lowest = list => list.reduce((a, b) => ((b.level || 0) < (a.level || 0) ? b : a));
  const active = cands.filter(t => selectedTasks.has(t.id));
  if (active.length) return lowest(active);
  if (!wantDone) {
    const rest = cands.filter(t => !doneTasks.has(t.id));
    if (rest.length) return lowest(rest);
  }
  return lowest(cands);
}

// 全扫把整张列表翻过一遍后，这一轮没出现的任务就是游戏里已经不在「进行中」了。
// 以前只增不减：做完的、接不了的一直挂在界面上，越挂越多，跟游戏对不上。
// 只在扫描看起来确实扫全了的时候才动手（页数 >= 3、认出 >= 8、没有报错），
// 免得 OCR 掉了一页就把整页任务误删。
function pruneMissingTasks(list, meta) {
  const matches = list || [];
  const page = (meta && meta.page) || 0;
  if (page < 3 || matches.length < 8) return [];
  const seen = new Set(matches.map(m => m.name));
  const removed = [];
  for (const id of [...selectedTasks]) {
    if (doneTasks.has(id)) continue;
    const t = taskIndex.get(id);
    if (!t || seen.has(t.name)) continue;
    selectedTasks.delete(id);
    removed.push(t.name);
  }
  return removed;
}

function applyScannedTasks(list) {
  const added = [];
  const finished = [];
  for (const m of list || []) {
    const task = pickTaskByName(m.name, m.status === 'done');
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
    setScanLost(unknown);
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
// 防重入 + 连续失败计数（P1-D4）：全扫一次要跑十几秒，900ms 的定时器会在请求还没回来时
// 再发一个；失败时以前只是默默 return，按钮永远停在 disabled、用户只能重启页面。
let allScanBusy = false, allScanFails = 0;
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
  allScanFails = 0;
  allPoll = setInterval(pollAllScan, 900);
};

async function pollAllScan() {
  if (allScanBusy) return;   // 上一拍还没回来：别叠请求（全扫本身要十几秒）
  allScanBusy = true;
  let data;
  try {
    const res = await fetchT('scan-tasks-all', {}, 8000);
    data = await res.json();
    allScanFails = 0;
  } catch (e) {
    allScanBusy = false;
    allScanFails++;
    // 连续三次读不到状态：停表、把按钮放回可点、把原因写出来。
    // 以前这里只是 return，按钮和定时器永远卡在「扫描中」。
    if (allScanFails >= 3) {
      if (allPoll) { clearInterval(allPoll); allPoll = 0; }
      allScanBtn.disabled = false;
      scanBtn.disabled = false;
      scanMsg.textContent = '全扫状态读不到（连续 3 次）· 已停止轮询';
      scanMsg.title = String((e && e.message) || e || '');
    }
    return;
  }
  allScanBusy = false;
  if (!data) return;
  if (data.running) {
    const n = (data.matches || []).length;
    scanMsg.textContent = (data.phase || '扫描中') + ' · 已认出 ' + n;
    return;
  }
  if (allPoll) { clearInterval(allPoll); allPoll = 0; }
  allScanFails = 0;
  allScanBtn.disabled = false;
  scanBtn.disabled = false;
  if (data.error) {
    scanMsg.textContent = '全扫中断：' + data.error;
    return;
  }
  const applied = applyScannedTasks(data.matches);
  const added = applied.added;
  const finished = applied.finished;
  const removed = pruneMissingTasks(data.matches, data);
  scanMsg.textContent = '全扫完成 · ' + (data.page || 0) + ' 页 · 认出 ' + (data.matches || []).length + ' · 新勾 ' + added.length
    + (finished.length ? ' · 已完成 ' + finished.length : '')
    + (removed.length ? ' · 移除 ' + removed.length : '');
  const detail = [];
  if (added.length) detail.push('新勾：' + added.join('、'));
  if (finished.length) detail.push('自动标完成：' + finished.join('、'));
  if (removed.length) detail.push('这一轮没再出现，取消勾选：' + removed.join('、'));
  const fuzzy = (data.matches || []).filter(m => m.dist > 0).map(m => m.name + '（认错 ' + m.dist + ' 字）');
  if (fuzzy.length) detail.push('靠容错认出的：' + fuzzy.join('、'));
  if (data.unknown) detail.push('没对上的行：' + data.unknown + ' 行（任务界面上的筛选标签、主菜单文字等噪声）');
  setScanLost(data.unknowns || []);
  if (data.files && data.files.length) detail.push('用到的截图：' + data.files.length + ' 张');
  scanMsg.title = detail.join(String.fromCharCode(10));
  if (added.length || finished.length || removed.length) commitTasks();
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
  fetchT('tasks-selected', {cache: 'no-store'}, 8000)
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
// P0-7：非 2xx / 空回包**必须**当作"没读到"，不能落成空状态。
// 旧写法不管 r.ok 直接把 null 交给 applyTaskState → selectedTasks/doneTasks 被清成空集合，
// 紧接着任何一次 persistTasks 就把磁盘进度覆盖成 0。现在 !d 直接 return，
// taskStateReady 保持 false，persistTasks 那边也一并拒绝写盘（双保险）。
fetch('tasks-selected', {cache: 'no-store'}).then(r => r.ok ? r.json() : null).then(d => {
  if (!d) return;
  lastStateSig = stateSigOf(d);
  applyTaskState(d);
}).catch(() => {});
// mini 模式不挂这个定时器：小地图里没有任务面板，读回来只会白跑一遍 renderTasks。
if (!MINI_MODE) setInterval(pollTaskState, 3000);
// 任务日志同步：交完任务 / 任务失败会写进游戏日志（output_*.log 里的
// "<模板id> successMessageText <商人id>" 那行），后端解出来后这里轮询一遍，
// 自动把进度勾上，不用再截图 OCR。日志里认不出的任务 id 只报不改，交给截图那边。
let questSyncBusy = false, questSeenSig = '';
function pollQuestEvents() {
  // mini 模式不碰 quest-events：apply=1 是写操作（写 tasks-selected.json），只能有一个作者。
  if (MINI_MODE) return;
  // 与 pollTaskState 对齐：本地勾选正在存盘（savingNow / saveTimer 挂着）时不要读 apply=1，
  // 否则日志同步的落盘和手动勾选会互相覆盖 —— 表现为「刚勾的又被取消」。
  if (questSyncBusy || savingNow || saveTimer || document.hidden) return;
  questSyncBusy = true;
  fetchT('quest-events?apply=1', {cache: 'no-store'}, 10000)
    .then(r => r.ok ? r.json() : null)
    .then(d => {
      questSyncBusy = false;
      if (!d || d.error) return;
      const added = d.added || [], failed = d.failed || [];
      const accepted = d.accepted || [];
      // 旧代（转生之前 / 别的存档）的日志结论被跳过了：说一句，免得以为同步坏了。
      if (d.skippedOld > 0 && !d.changed) {
        const stamp = 'old' + d.skippedOld + ':' + new Date().toDateString();
        if (stamp !== window.__questOldStamp) {
          window.__questOldStamp = stamp;
          flashLog('📋 日志里有 ' + d.skippedOld + ' 条交任务记录属于上一代（转生/换档之前），已跳过', 12000);
        }
        return;
      }
      if (!d.changed || (!added.length && !failed.length && !accepted.length)) return;
      const sig = JSON.stringify({
        a: added.map(x => x.id), f: failed.map(x => x.id), c: accepted.map(x => x.id)
      });
      if (sig === questSeenSig) return;
      questSeenSig = sig;
      // 「接了什么」比「交了什么都略」更值得说：交完的已经不在列表里，接的还要去做。
      // 两类混在同一条 toast 里时先写交的（信息更硬），再接的。
      const parts = added.slice(-3).map(x => '完成 ' + (x.name || ('未知任务 ' + x.id.slice(0, 8))));
      failed.slice(-2).forEach(x => parts.push('失败 ' + (x.name || ('未知任务 ' + x.id.slice(0, 8)))));
      accepted.slice(-3).forEach(x => parts.push('接到 ' + (x.name || ('未知任务 ' + x.id.slice(0, 8)))));
      const extra = added.length > 3 ? ' 等 ' + added.length + ' 个' : '';
      flashLog('📋 日志同步：' + parts.join('、') + extra, 12000);
      pollTaskState();
      // 交任务之后「接下来能做什么」比「刚交了哪个」更有用：后端已经按前置算好
      // 这一交解锁了谁（`unlocks`），这里单独浮一条更久的提示，点一下能看详情。
      const unlocks = d.unlocks || [];
      if (unlocks.length) showUnlockNote(unlocks);
    })
    .catch(() => { questSyncBusy = false; });
}
setInterval(pollQuestEvents, 3000);
// 任务解锁提示：一条常驻的小面板（不是 toast），交完任务后不挡操作、几秒后自己淡出。
// 刻意不复用 logNote —— 那条是「战局中 12:34 · PVE · 海关」那行的注脚，几秒就被下一帧顶掉，
// 而「解锁了哪些任务」玩家要回头看。
function unlockNode(u) {
  const node = document.createElement('span');
  node.className = 'unlock';
  const lv = u.level ? ' · Lv' + u.level : '';
  const tl = u.traderL && u.traderL !== '0' ? ' · 忠诚' + u.traderL : '';
  node.textContent = u.name || u.id.slice(0, 8);
  node.title = (u.trader ? u.trader : '') + lv + tl + (u.after ? '（前置：' + u.after + '）' : '');
  return node;
}
let unlockEl = null, unlockTimer = 0;
function showUnlockNote(list) {
  if (!list || !list.length) return;
  if (!unlockEl) {
    unlockEl = document.createElement('div');
    unlockEl.id = 'unlocknote';
    unlockEl.setAttribute('role', 'status');
    document.body.append(unlockEl);
  }
  unlockEl.replaceChildren();
  const head = document.createElement('b');
  head.textContent = '🔓 解锁 ' + list.length + ' 个任务';
  unlockEl.append(head);
  list.forEach(u => unlockEl.append(unlockNode(u)));
  unlockEl.classList.add('on');
  unlockEl.style.pointerEvents = 'auto';
  clearTimeout(unlockTimer);
  unlockTimer = setTimeout(() => {
    unlockEl.classList.remove('on');
    unlockEl.style.pointerEvents = 'none';
  }, 16000);
}
document.addEventListener('visibilitychange', () => { if (!document.hidden) pollQuestEvents(); });
window.addEventListener('focus', pollQuestEvents);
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

// 底图缩略条：一眼认图，点一下切过去。
// 图名取自 MAP_NAMES（15 条，玩家实际会选的都在里面），缩略图取 maps.json 里同 id 的 Image。
// 别按 maps.json 的 30 个键去遍历：那里有一堆别名（the-lab / lab / labs / laboratorydark …），
// 按 Image+名去折又会把「工厂 / 夜间工厂」折成一个 —— 两张底图是同一张 Factory.svg，
// 但游戏里是两个图，折了就切不到夜间。
let mapStrip = null;
async function buildMapStrip() {
  const box = document.querySelector('#mapstrip');
  if (!box || mapStrip) return;
  let maps = null;
  try {
    const r = await fetch('maps.json', {cache: 'no-store'});
    if (r.ok) maps = await r.json();
  } catch { /* 拿不到就只出图名，没有缩略图 */ }
  for (const [id, name] of Object.entries(MAP_NAMES)) {
    const img = (maps && maps[id] && maps[id].Image) || '';
    const b = document.createElement('button');
    b.type = 'button';
    b.dataset.id = id;
    b.title = name + '（点一下切到这张图）';
    if (img) {
      const im = document.createElement('img');
      im.src = img;
      im.alt = '';
      im.loading = 'lazy';
      b.append(im);
    }
    const cap = document.createElement('span');
    cap.textContent = name;
    b.append(cap);
    b.onclick = () => {
      manual.value = id;
      manual.dispatchEvent(new Event('change'));
    };
    box.append(b);
  }
  box.hidden = false;
  mapStrip = box;
  syncMapStrip(mapID);
}
// 当前图高亮：手动切的那张亮；跟着截图自动切的时候亮自动认出来的那张。
function syncMapStrip(id) {
  if (!mapStrip) return;
  for (const b of mapStrip.querySelectorAll('button')) {
    b.classList.toggle('on', (b.dataset.id || '') === (id || ''));
  }
}
buildMapStrip();
let stopped = false;
let generation = 0;
let pending;
function render(position, message, folder = '', map = {}, id = '') {
  mapID = id;
  // 切图时才复位视口。小地图里用户自己缩放/拖动过（miniAutoFit=false）就不再复位 ——
  // 否则「换一张截图 → 地图 id 抖一下 → 视口跳回整图」，用户会以为缩放又被吃了。
  if (id !== lastViewMap) {
    lastViewMap = id;
    if (!(MINI_MODE && !miniAutoFit)) resetView();
  }
  lastPosition = position;
  currentMapObj = map;
  if (position) posAt = Date.now();
  renderSummary();
  renderKeys();
  updateFloorButtons(map);
  syncMapStrip(id);
  floorImage = map.Image || '';
  floorKey = floorKeyOf(map);
  if (floorKey !== lastFloorKey) {
    lastFloorKey = floorKey;
    measurePts = [];
    if (guideTo && guideTo.f && guideTo.f !== floorKey) guideTo = null;
  }
  renderExtracts();
  renderDoors();
  for (const name of Object.keys(poiFiles)) renderDots(name, true);
  applyView();   // 9 层合并成一帧（每层各调一次等于把全图重算 9 遍）
  renderTasks();
  updateCounts();
  title.textContent = map.Title ? '塔科夫 · ' + map.Title + (map.Name ? ' · ' + map.Name : '') : '塔科夫 · 自动切图';
  showBase(map);
  // 小地图（mini 模式）里 #screen 是撑满 iframe 的，宽度由 CSS 定死；
  // 这里那套「按 100vh 反推宽度」的公式会把地图压成一条，所以只在主页面生效。
  if (map.Image && !MINI_MODE) screenEl.style.width =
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
  visitTick(position);
  renderNearby();
  drawOverlay();
  routeTick();
  // 底图是异步换的（showBase 里 await fetch），尺寸要等它落地才量得准，所以这里一直跟着量。
  if (MINI_MODE && miniAutoFit) miniFit();
  miniFollowTick();
  miniPublish();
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
/* ===== 日志同步：战局阶段 / 时长 / 会话模式 ===== */
// 这几项完全来自游戏自己写的 application 日志（Go 那边增量读，只解析新追加的行）。
// Phase: menu / loading / raid；空串表示日志里判断不出（老版本或还没进过图）。
const logStateEl = document.querySelector('#logstate');
let logPhase = '';
let logSession = '';
let logStarted = 0;
let logEnded = 0;
let logSeen = '';
let logNote = '';
let logNoteUntil = 0;
function logDur(ms) {
  const total = Math.max(0, Math.round(ms / 1000));
  const h = Math.floor(total / 3600);
  const m = Math.floor(total / 60) % 60;
  const s = total % 60;
  const pad = n => String(n).padStart(2, '0');
  return (h ? h + ':' + pad(m) : m) + ':' + pad(s);
}
function flashLog(text, ms) {
  logNote = text;
  logNoteUntil = Date.now() + (ms || 9000);
  renderLogState();
}
function renderLogState() {
  if (!logStateEl) return;
  // P0-8：这里原来是 `logStateEl.innerHTML = parts.join(' · ') + …`。
  // parts 里既混着**固定样式外壳**（<b>战局中…</b>、<span class="note">），
  // 也混着外部数据：currentMapObj.Title（地图名）、sideName(raidSide)、logNote
  // （日志备注，直接来自游戏日志文本）。拼进 innerHTML 就是一条现成的注入面。
  // 现在静态外壳一模一样（同样的 <b> / <span class="note"> / ' · ' 分隔符，外观零变化），
  // 动态值一律只走 textContent。
  const frag = document.createDocumentFragment();
  let n = 0;
  const push = node => {
    if (n++) frag.append(document.createTextNode(' · '));
    frag.append(node);
  };
  if (logPhase === 'raid') {
    const b = document.createElement('b');
    b.textContent = '战局中 ' + (logStarted ? logDur(Date.now() - logStarted) : '—');
    const seg = document.createDocumentFragment();
    seg.append(document.createTextNode('⏱ '), b);
    push(seg);
  } else if (logPhase === 'loading') push(document.createTextNode('⏳ 进图中…'));
  else if (logPhase === 'menu' && logStarted && logEnded) push(document.createTextNode('上一局 ' + logDur(logEnded - logStarted)));
  if (logPhase === 'raid' && logSession) push(document.createTextNode(logSession === 'Pve' ? 'PVE' : 'PVP'));
  if (logPhase === 'raid') push(document.createTextNode(sideName(raidSide)));
  if (logPhase === 'raid' && currentMapObj && currentMapObj.Title) push(document.createTextNode(currentMapObj.Title));
  const showNote = !!(logNote && Date.now() < logNoteUntil);
  if (showNote) {
    // 备注前面是**一个空格** + '· '，不是 ' · ' —— 与旧输出逐字符对齐，别改成 push()。
    const sp = document.createElement('span');
    sp.className = 'note';
    sp.textContent = logNote;
    n++;
    frag.append(document.createTextNode(' '), document.createTextNode('· '), sp);
  }
  logStateEl.className = logPhase === 'raid' ? 'raid' : logPhase === 'loading' ? 'loading' : '';
  logStateEl.textContent = '';
  logStateEl.append(frag);
  logStateEl.hidden = !n;
}
function applyRaidState(data) {
  const phase = data.Phase || '';
  logSession = data.Session || '';
  logStarted = data.RaidStarted || 0;
  logEnded = data.RaidEnded || 0;
  if (phase !== logPhase) {
    if (logPhase === 'raid' && (phase === 'menu' || phase === '')) {
      // 本局结束（撤离/阵亡都走这里，日志里分不出来）：把小地图上的线收掉，
      // 别让下一局开局时还挂着上一局的路线和语音播报。
      if (routeOn) setRoute(false, true);
      if (VOICE.on) setVoice(false);
      const spent = logStarted && logEnded ? ' · 时长 ' + logDur(logEnded - logStarted) : '';
      flashLog('本局结束' + spent);
    } else if (phase === 'raid' && logSeen) {
      flashLog('已进入战局 · 自动切图');
    }
    logPhase = phase;
  }
  logSeen = logSeen || phase;
  renderLogState();
}
if (logStateEl) setInterval(() => { if (!document.hidden) renderLogState(); }, 1000);

async function refresh() {
  clearTimeout(pending);
  // 页面在后台（被游戏盖住/最小化）时不发请求，只挂一个 2s 的慢拍恢复轮询：
  // 750ms 一拍的主循环在后台照跑等于白喂服务端，而且 WebView2 会把后台定时器节流成
  // 一分钟一次，ring buffer 里堆一堆过期回调。回到前台由下面的 visibilitychange 立刻补一拍。
  if (document.hidden) { if (!stopped) pending = setTimeout(refresh, 2000); return; }
  const request = ++generation;
  try {
    const response = await fetchT('position', {cache:'no-store'}, 10000);
    if (!response.ok) throw new Error('HTTP ' + response.status);
    const data = await response.json();
    // 代次检查必须紧跟 await：晚一行就已经在改全局状态了（shotAt / raidKey / condOk.clear()），
    // 一个被新一轮取代的旧请求晚到，就会把这些值按旧数据覆盖回去，并且顺手清掉
    // 新请求刚算好的条件缓存 —— 表现为"切图后位置偶尔不更新/路线闪一下"。
    if (request !== generation) return;
    // 后端把那张截图的落盘时间带过来了：位置「是不是还新鲜」只看它，不看页面自己刷了几次。
    if (data.ShotAt) shotAt = data.ShotAt;
    raidKey = data.ID + '|' + (data.Raid || '');
    if (raidKey !== condRaid) { condRaid = raidKey; condOk.clear(); }
    applyDetectedSide(data.Side);
    applyRaidState(data);
    manualFloor = data.ManualFloor || '';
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
// 页面回到前台立刻补一拍：后台期间只挂了 2s 慢拍，不补的话用户切回来还看着几十秒前的箭头。
document.addEventListener('visibilitychange', () => { if (!document.hidden && !stopped) refresh(); });
// 把红色箭头挪到画面中央并放大到 zMin 倍。小地图（mini 模式）也调它，所以抽成函数。
// centerOnArrow 把视角挪到「箭头在正中」。
// zoomTo > 0 时才改缩放（点「定位」按钮走这条，默认 4 倍看清周围）；
// 跟随（miniFollowTick）传 0 —— **只平移不改缩放**，否则整图塞进小窗的状态下
// 跟随一次就把视图顶到 4 倍，小地图直接变成局部特写。
function centerOnArrow(zoomTo) {
  if (!lastPosition) {
    statusLine.textContent = '还没有本局截图位置，进战局后按截图键截一张再点（也可以在左边的「自动截图定位」里打开自动截图）。';
    return false;
  }
  // 不再把 u/v 夹到 [pad, 1-pad]：那样箭头贴边时会被当成「在 pad 处」摆，
  // 结果是真实箭头永远偏在一边（小地图靠墙走时最明显）。箭头坐标本身就在 [0,1] 内，
  // 越界的只在没有截图时的脏数据，用 isFinite 挡一下就够。边距靠 clampView 的半屏松弛给。
  const u = Number.isFinite(lastPosition.U) ? lastPosition.U : 0.5;
  const v = Number.isFinite(lastPosition.V) ? lastPosition.V : 0.5;
  centerViewOn(u, v, zoomTo > 0 ? zoomTo : 0);
  return true;
}
const locateBtn = document.querySelector('#locate');
if (locateBtn) locateBtn.onclick = () => {
  if (!centerOnArrow(4)) return;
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
// P1-D3：A* 的中间数组挂在 NAV 上复用。以前每次 navAstar 都 new 四个 TypedArray 再全量 .fill()
// —— 1600 宽的掩膜半分辨率后 800×H（海关 800×800）就是 64 万格，gScore(Float32) 2.5 MB、
// prev(Int32) 2.5 MB、closed/walls 各 0.6 MB，一趟路线要规划十几段，等于每 25 米重算一次就
// 分配/清零 ~6.4 MB。现在按 size 懒分配，用「递增 epoch + seenEpoch」代替 .fill()：
// 只有 seenEpoch[i] === 当前 epoch 的格子才算「这一轮访问过」，其余按未初始化处理
// （gScore=∞ / prev=-1 / closed=0 / walls=0）。
const NAV = {
  masks: new Map(), pending: new Map(), limit: 8, failed: new Map(),
  bufSize: 0, buf: null, epoch: 0
};
const NAV_FAIL_TTL = 30000;   // 掩膜构建失败后的负缓存时长：别每 750ms 重新序列化一遍 SVG
function navBuffers(size) {
  let b = NAV.buf;
  if (!b || NAV.bufSize !== size) {
    NAV.bufSize = size;
    b = NAV.buf = {
      gScore: new Float32Array(size),
      prev: new Int32Array(size),
      closed: new Uint8Array(size),
      walls: new Uint8Array(size),
      seen: new Uint32Array(size),
    };
    NAV.epoch = 0;
  }
  NAV.epoch = (NAV.epoch + 1) >>> 0;
  if (NAV.epoch === 0) {          // Uint32 溢出（42 亿次规划才会碰到）：整表清一次再从头数
    b.seen.fill(0);
    NAV.epoch = 1;
  }
  b.epoch = NAV.epoch;
  return b;
}
let routeOn = false, routeBusy = false, routeTimer = null, routeCalc = null;
// 规划代次：每次真正开算就 +1。await 回来先核对代次 —— 晚到的旧规划（切图/换层/关掉再打开）
// 不许把 routeCalc / 路线面板 / 小地图那份数据覆盖成上一张图的结果。
let planGen = 0;
// 小地图那边要的线（routeOnByWant）和用户自己关掉的时间（routeClosedByUserAt）：
// 以前只做「want 就打开」，用户/小地图关掉之后没人往后端说，轮询又把它开回来。
let routeOnByWant = false, routeClosedByUserAt = 0;

function navKey() { return mapID + '|' + floorKey; }

function navBuild() {
  const holder = document.querySelector('#mapsvg');
  const svgNode = holder && !holder.hidden ? holder.querySelector('svg') : null;
  const imgNode = document.querySelector('#map > img');
  // 这一趟掩膜是为哪张底图做的：await / img.onload 之后要核对还在不在同一张图上。
  // 切图瞬间（旧图还挂在 DOM 上、新图已在路上）不核对就会把旧掩膜写进新图的键里，
  // 路线在新图上按旧图的墙线绕，看起来「路线乱穿墙」而且怎么重算都不变。
  const wantBase = baseSrcOf(currentMapObj);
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
  // 矢量底图会给一个 blob URL：任何一条提前返回的分支都要把它撤销，否则每失败一次漏一块内存。
  const dropBlob = () => { if (vector && src.startsWith('blob:')) URL.revokeObjectURL(src); };
  const t0 = performance.now();
  const W = 1600, H = Math.max(1, Math.round(W * nh / nw));
  return new Promise(resolve => {
    const img = new Image();
    img.onload = () => {
      if (baseSrcOf(currentMapObj) !== wantBase) { dropBlob(); resolve(null); return; }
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
        dropBlob();
        resolve({ W: w2, H: h2, mask, vector, ms: Math.round(performance.now() - t0) });
      } catch (err) {
        dropBlob();
        resolve(null);
      }
    };
    img.onerror = () => { dropBlob(); resolve(null); };
    img.src = src;
  });
}

function navMaskLoad() {
  const key = navKey();
  const ready = NAV.masks.get(key);
  if (ready) return Promise.resolve(ready);
  if (NAV.pending.has(key)) return NAV.pending.get(key);
  // 负缓存：这张底图构建不出来（画布污染、图片没加载完、序列化失败）时别每拍都重试 ——
  // routeTick 每 750ms 就会问一次，重试等于每 750ms 序列化一遍整张 SVG。
  const failAt = NAV.failed.get(key);
  if (failAt && Date.now() - failAt < NAV_FAIL_TTL) return Promise.resolve(null);
  const job = navBuild().then(nav => {
    NAV.pending.delete(key);
    if (nav) {
      nav.key = key;
      NAV.failed.delete(key);
      NAV.masks.set(key, nav);
      while (NAV.masks.size > NAV.limit) {
        const oldest = NAV.masks.keys().next();
        if (oldest.done || oldest.value === key) break;
        NAV.masks.delete(oldest.value);
      }
    } else {
      NAV.failed.set(key, Date.now());
    }
    return nav;
  }).catch(() => { NAV.pending.delete(key); NAV.failed.set(key, Date.now()); return null; });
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
  // 复用 NAV 上的 TypedArray（见 navBuffers）：gScore / prev / closed / walls 都不再新分配、
  // 不再全量 .fill()，用 epoch 标记「这一轮访问过」。
  const B = navBuffers(size);
  const gScore = B.gScore, from = B.prev, closed = B.closed, walls = B.walls, seen = B.seen;
  const epoch = B.epoch;
  const visited = i => seen[i] === epoch;
  const scoreOf = i => (seen[i] === epoch ? gScore[i] : Infinity);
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
  seen[s] = epoch;
  gScore[s] = 0;
  from[s] = -1;
  walls[s] = 0;
  closed[s] = 0;
  push(heur(sx, sy), s);
  const dirs = [[1, 0, 1], [-1, 0, 1], [0, 1, 1], [0, -1, 1], [1, 1, Math.SQRT2], [1, -1, Math.SQRT2], [-1, 1, Math.SQRT2], [-1, -1, Math.SQRT2]];
  let guard = 0;
  const goalIdx = ty * W + tx;
  while (heapF.length) {
    const cur = pop()[1];
    if (closed[cur]) continue;   // 进过堆的格子一定是本轮访问过的，closed 值有效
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
      if (visited(ni) && closed[ni]) continue;
      const solid = !mask[ni];
      const extra = solid ? 1 : 0;
      if (solid && (!wallCost || walls[cur] + 1 > maxWalls)) continue;
      if (dx && dy && (!mask[cy * W + nx] || !mask[ny * W + cx])) {
        if (!wallCost) continue;
        if (walls[cur] + extra + 1 > maxWalls) continue;
      }
      const ng = scoreOf(cur) + dirs[k][2] * (solid ? wallCost : 1);
      if (ng < scoreOf(ni)) {
        if (!visited(ni)) {
          // 本轮第一次碰到这个格子：把上一轮的残留值清掉（等价于老的 .fill()）
          seen[ni] = epoch;
          from[ni] = -1;
          walls[ni] = 0;
          closed[ni] = 0;
        }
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

/* ===== 到点打卡：走到任务点就算「这局来过了」，从路线里剔掉，不再回头叫你 =====
   为什么需要：路线只认「勾选中的任务」，不看「有没有去过」。所以走完一个点再截一张图，
   25 米重算会把刚到的点又排成第 1 站，10 秒一次的续期一直往小地图推 —— 人就一直被叫回去。
   判定不写 done：走到点位不等于任务完成（很多任务是「找到再上交」），完成仍由日志链路认定。
   只记在内存里，换战局（raidKey 变）自动清空。 */
const VISIT_RADIUS_M = 12;     // 距点位中心多近算「到了」（点位带多边形时优先用多边形判定）
const VISIT_HOLD_MS = 2000;    // 要在里面待够这么久，路过穿过去不算
let visitDone = new Set();     // "taskId@u,v"
let visitRaidKey = null;       // 记住这批打卡属于哪一局
let visitHold = null;          // {key, since}
let visitRaidNote = 0;         // 本局已打卡数量（给面板备注用）

function visitKeyOf(taskId, u, v) {
  return taskId + '@' + u.toFixed(4) + ',' + v.toFixed(4);
}
function resetVisits() {
  if (visitDone.size || visitHold) {
    visitDone = new Set();
    visitHold = null;
    visitRaidNote = 0;
  }
}
// 射线法：点在多边形内。poly 是 [[u,v],…] 的归一化坐标（tasks.json 里每个 zone 都有）。
function inPoly(poly, u, v) {
  if (!poly || poly.length < 3) return false;
  let inside = false;
  for (let i = 0, j = poly.length - 1; i < poly.length; j = i++) {
    const ui = poly[i][0], vi = poly[i][1];
    const uj = poly[j][0], vj = poly[j][1];
    if ((vi > v) !== (vj > v) && u < (uj - ui) * (v - vi) / (vj - vi) + ui) inside = !inside;
  }
  return inside;
}
// 本楼层、本张图上「勾选中任务」的全部可判定点（带多边形和中心）。
function visitZones() {
  const out = [];
  for (const task of mapTaskList()) {
    if (!selectedTasks.has(task.id)) continue;
    for (const obj of task.objectives) {
      for (const z of obj.zones) {
        if (z.map !== mapID) continue;
        if (!zoneOnFloor(z)) continue;
        const c = z.c || (z.poly && z.poly.length ? z.poly[0] : null);
        if (!c) continue;
        out.push({ id: task.id, name: task.name, desc: obj.desc, u: c[0], v: c[1], poly: z.poly });
      }
    }
  }
  return out;
}
// 每帧（render 里 750ms 一次）调一次：判「现在站在哪个点位里」，够时间就打卡。
function visitTick(position) {
  if (visitRaidKey !== raidKey) {
    // 换了一局（换图或重新进图都算）：上一局的打卡作废。
    visitRaidKey = raidKey;
    resetVisits();
  }
  if (!position || posStale()) { visitHold = null; return; }
  let hot = null;
  for (const z of visitZones()) {
    const key = visitKeyOf(z.id, z.u, z.v);
    if (visitDone.has(key)) continue;
    const inside = inPoly(z.poly, position.U, position.V);
    const near = !inside && currentMapObj && metersBetween(currentMapObj, z, position) <= VISIT_RADIUS_M;
    if (inside || near) { hot = { key, zone: z }; break; }
  }
  if (!hot) { visitHold = null; return; }
  const now = Date.now();
  if (!visitHold || visitHold.key !== hot.key) { visitHold = { key: hot.key, since: now }; return; }
  if (now - visitHold.since < VISIT_HOLD_MS) return;
  visitDone.add(hot.key);
  visitHold = null;
  visitRaidNote = visitDone.size;
  flashLog('📌 到过「' + hot.zone.name + '」，本局不再带你回来（任务是否完成看交任务）。', 9000);
  // 立刻重排：刚到的点从这轮路线里拿掉，下一站直接指向还没去过的。
  if (routeOn) planRouteSoon(0);
}

// 调试钩子（只在带上 dbg=1 时挂上）：喂一个假坐标走一遍打卡判定，验证规则用。
if (/[?&]dbg=1/.test(location.search)) {
  window.__visitDump = () => ({ raid: raidKey, done: Array.from(visitDone), zones: visitZones().map(z => z.name + '@' + z.u.toFixed(3) + ',' + z.v.toFixed(3)) });
  window.__visitPick = (mid, tid) => {
    mapID = mid;
    floorKey = 'maps/Customs.svg';
    selectedTasks.add(tid);
    routeOn = true;
    return { zones: visitZones().map(z => z.name + '@' + z.u.toFixed(3) + ',' + z.v.toFixed(3)), targets: routeTargets().stops.length };
  };
  window.__visitSim = (u, v) => {
    lastPosition = {U: u, V: v, X: 0, Z: 0, Angle: 0};
    posAt = Date.now();
    shotAt = Date.now();   // posStale() 先看 shotAt，不刷新这里会被判「定位过期」直接清掉 hold
    visitTick(lastPosition);
    return { done: visitDone.size, hold: visitHold ? visitHold.key : null };
  };
}

function routeTargets() {
  const raw = [];
  const other = new Set();
  // 别层目标按楼层分开记：只报「有 N 个在别的楼层」等于没给信息 ——
  // 玩家不知道要上还是下、上几层，也就没法决定走哪个楼梯。这里带上楼层 key。
  const otherFloors = new Map();
  for (const task of mapTaskList()) {
    if (!selectedTasks.has(task.id)) continue;
    for (const obj of task.objectives) {
      for (const z of obj.zones) {
        if (z.map !== mapID) continue;
        if (!zoneOnFloor(z) || !z.c) {
          other.add(task.id);
          const fk = zoneFloorKey(z);
          if (fk) {
            const set = otherFloors.get(fk) || new Set();
            set.add(task.id);
            otherFloors.set(fk, set);
          }
          continue;
        }
        // 这一局已经到过的点位直接跳过，否则每次重算又把它排成第 1 站。
        if (visitDone.has(visitKeyOf(task.id, z.c[0], z.c[1]))) continue;
        raw.push({ u: z.c[0], v: z.c[1], kind: 'quest', name: task.name, desc: obj.desc, color: taskColor(task), id: task.id });
      }
    }
  }
  const stops = [];
  for (const s of raw) {
    if (stops.some(o => o.id === s.id && metersBetween(currentMapObj, o, s) < 8)) continue;
    stops.push(s);
  }
  return { stops, otherTasks: other.size, otherFloors };
}

// 本楼层上最近的转移点/楼梯（transits 图层，带 f 楼层号的那批）。
// factory / 实验室这种一层一个底板的多层图，转移点是唯一能上下的坐标；
// 没有数据的图（破冰船 16 层但没有转移点表）就返回 null，界面上明说算不出来。
function nearestTransitOnFloor(from) {
  const rows = poiRowsOf('transits', mapID) || [];
  const mine = rows.filter(p => {
    if (p.u < 0 || p.v < 0) return false;
    if (p.f) return p.f === floorKey;
    // 没有楼层号的转移点（海关、森林这种单层图）不该被当成楼梯用。
    return false;
  });
  if (!mine.length) return null;
  let best = null, bestD = Infinity;
  for (const p of mine) {
    const d = metersBetween(currentMapObj, from, p);
    if (d < bestD) { bestD = d; best = p; }
  }
  return { u: best.u, v: best.v, m: Math.round(bestD) };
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
  const gen = ++planGen;
  const key = navKey();
  routeBusy = true;
  if (routeMetaEl) routeMetaEl.textContent = '规划中…';
  try {
    const nav = await navMaskLoad();
    // 只有「最新那次」规划才准往下写全局状态（routeCalc / 面板 / 小地图）。
    if (gen !== planGen) return;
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
    // 本层目标全走完、但还有别层的任务：这一程的终点是「本层最近的转移点」，不是撤离点。
    // 以前只留一句「目标不在本层」，玩家还得自己在地图上找楼梯在哪；现在这条腿直接指到楼梯口。
    // 只在本层没有可走的任务点时才这么做 —— 有任务点时插一腿会把人往反方向带，
    // 而且用户中途不想走任务了，路线面板的「再算一次」还能改回撤离点。
    let transit = null;
    if (targets.otherTasks > 0 && !ordered.length) {
      const t = nearestTransitOnFloor(cur);
      if (t) {
        const leg = legFor(cur, { u: t.u, v: t.v });
        if (leg.ok) {
          legs.push(leg);
          total += leg.m;
          transit = { u: t.u, v: t.v, m: t.m };
          cur = { u: t.u, v: t.v };
        }
      }
    }
    let picked = null;
    if (!transit) {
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
    }
    const stopList = [{ ...start, kind: 'start', name: '当前位置' }].concat(ordered);
    if (transit) stopList.push({ u: transit.u, v: transit.v, kind: 'transit', name: '本层转移点（上楼/下楼）' });
    if (picked) stopList.push({ ...picked.ex, kind: 'exit', name: picked.ex.name, faction: picked.ex.faction });
    const thruLegs = legs.filter(lg => lg.ok && lg.thru).length;
    routeCalc = {
      key, sig: routeSig(), W, H, legs, stops: stopList, total, broken, thruLegs,
      vector: nav.vector, otherTasks: targets.otherTasks,
      transit: transit,
      // 别层目标的楼层名：语音要能说出「二层」，面板也要能列出是哪几层。
      otherFloorNames: Array.from(targets.otherFloors ? targets.otherFloors.keys() : []).map(k => floorName(k)),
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
  // mini 模式就是「画同一份数据」的那一端，往 /route 写只会和主页面互相覆盖。
  if (MINI_MODE) return;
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
setInterval(() => { if (routeOn && !MINI_MODE) publishRoute(); }, 10000);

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
  // 到站收线放在这里而不是语音里：语音关着的人也要收。
  // 判据和语音那条保持一致（最后一个能到的站 10 米内、且没有还没走的站）。
  if (routeArrived()) { autoStandDownRoute(); return; }
  const stale = !routeCalc || routeCalc.key !== navKey() || routeCalc.sig !== routeSig() ||
    metersBetween(currentMapObj, { u: routeCalc.u, v: routeCalc.v }, { u: lastPosition.U, v: lastPosition.V }) > 25;
  if (stale) {
    if (routeCalc && routeCalc.sig !== routeSig()) { routeCalc = null; drawRoute(); paintRoutePanel(); }
    planRouteSoon(300);
  }
}

// routeArrived：这条路线已经走到头了没有。routeCalc 里只留能走通（ok）的腿，
// 最后一条腿的终点就是这一程的最后一站（任务点、转移点或撤离点）。
// 只有在「本层真的没事了」时才算到站：还有别层任务时终点是楼梯，走到楼梯不代表活干完了，
// 这时候收线会让人刚上楼就得手动再算一次。
function routeArrived() {
  if (!routeCalc || !lastPosition || routeCalc.key !== navKey()) return false;
  if (posStale()) return false;   // 坐标过期时不算「到了」，否则站着不动会被判到站
  if (routeCalc.otherTasks > 0) return false;
  const ok = routeCalc.legs.filter(l => l.ok);
  if (!ok.length) return false;
  const last = ok[ok.length - 1].b;
  return metersBetween(currentMapObj, { u: lastPosition.U, v: lastPosition.V }, last) <= VOICE_ARRIVE_M;
}

function routeSig() {
  // 打卡集合也要进签名：走到一个点之后目标变了，routeTick 得认得出「这条算出来的已经过期」。
  return Array.from(selectedTasks).sort().join(',') + '|' + mapID + '|' + floorImage + '|' + raidSide +
    '|' + Array.from(visitDone).sort().join(',');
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
    const stair = s.kind === 'transit';
    pin.className = 'rpin' + (exit ? ' end' : '') + (stair ? ' stair' : '');
    pin.textContent = exit ? '出' : (stair ? '梯' : String(n));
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
  if (visitDone.size) notes.push('本局已经走到过 ' + visitDone.size + ' 个任务点，这些点不再排进路线（任务完成与否看交任务，不看脚下）。');
  if (!routeCalc.stops.some(s => s.kind === 'quest')) notes.push('没有勾选本楼层的任务目标，直接带你到最近的' + sideName(routeCalc.side || raidSide) + '撤离点。');
  if (!routeCalc.nExits && routeCalc.nExitsAll) notes.push('这一层 ' + routeCalc.nExitsAll + ' 个撤离点里没有 ' + sideName(routeCalc.side || raidSide) + ' 能用的，只能带到任务点为止。');
  if (routeCalc.prefUsed) notes.push('终点是你指定的撤离点：' + routeCalc.prefName + '。');
  else if (routeCalc.prefName) notes.push('你指定的撤离点 ' + routeCalc.prefName + ' 这次没走到（不在本楼层、本局阵营用不上，或底图上走不通），已按默认规则重新挑。');
  if (routeCalc.checkedName) notes.push('终点 ' + routeCalc.checkedName + ' 是你这一局勾过「条件已满足」的出口，进门条件请再确认一遍。');
  if (routeCalc.nFree) notes.push('默认只挑不花钱、不要纸条、不用按开关、也不用对方阵营配合的撤离点，共 ' + routeCalc.nFree + ' 个。想换就点地图上的出口图标指定。');
  else if (routeCalc.nExits) notes.push('这一层没有无条件的撤离点，只能带你去条件出口，进门前先看清要求；哪条的条件这局真满足了，在「最近的撤离点」里点「条件?」勾上，它就会优先按你勾的算。');
  if (routeCalc.otherTasks) {
    const where = (routeCalc.otherFloorNames || []).filter(Boolean).join(' / ');
    notes.push('另有 ' + routeCalc.otherTasks + ' 个任务的目标在别的楼层' + (where ? '（' + where + '）' : '') +
      (routeCalc.transit ? '，本层已经带你到最近的转移点，上去之后再点「再算一次」。' : '，这张图没有楼层转移点数据，得自己找楼梯。'));
  }
  if (routeCalc.thruLegs) notes.push('有 ' + routeCalc.thruLegs + ' 段要从底图上画成实线的门穿过去（标了「穿门」），按门对待，进楼前后看一眼。');
  if (routeCalc.broken) notes.push('有 ' + routeCalc.broken + ' 段在底图上走不通（橙色虚线），可能被墙线挡住或点位在墙里。');
  if (!routeCalc.vector) notes.push('这张底图是位图，路线只是粗估。');
  notes.push('路线按底图墙线自动避让，属于参考级：可能穿过装饰线或虚线的缝隙，进楼、过门前后自己看一眼。');
  routeNote(notes.join(' '));
}

/* ===== 导航语音播报 =====
   声音是 tools/gen_voice_pack.py 用本机大肥鱼音色离线合成的片段（voice/*.ogg，Opus），
   运行时只做「拼句子 + 排队播放」，不调任何 TTS 服务：大肥鱼的 IndexTTS 在游戏模式下
   会被主动停掉让显存，而且一次合成要 2~6 秒，播报等不起。
   播报规则参考同类工具的量产经验：每张新截图判断一次，同一句至少隔 3.5 秒，
   内容变了才播；优先级「到了 / 掉头 / 走不通」>「30 米内的拐弯」>「方向 + 剩余距离」。 */
const VOICE = {
  on: false,
  pack: null,          // id -> {text,dur}
  packRetryAt: 0,      // pack.json 加载失败后的下次重试时刻（失败不写缓存，允许后续重试）
  ctx: null,           // AudioContext
  buffers: {},         // id -> AudioBuffer
  fetching: {},        // id -> Promise
  sources: [],         // 正在播的节点
  text: '',
  playing: false,
  lastText: '',
  lastAt: 0,
  ready: false
};
const VOICE_GAP_MS = 55;
// 播报节奏（用户反馈「语音太频繁」，这三个数是关键）：
//   VOICE_MIN_GAP_MS    任意两句话之间的最小间隔 —— 8 秒，走两步就念叨一句很烦
//   VOICE_BUCKET_M      距离分档 —— 同一个方向词，剩余距离变了 20 米才换一句
//   VOICE_REPEAT_MS     同一条 key 的重播间隔（现在 voiceSpeak 里同 key 直接不重播，留着当兜底）
const VOICE_REPEAT_MS = 12000;
const VOICE_MIN_GAP_MS = 8000;
const VOICE_BUCKET_M = 20;
const VOICE_ARRIVE_M = 10;
const VOICE_TURN_M = 35;
const VOICE_WAYPOINT_M = 7;
const VOICE_NUM_BUCKETS = [100, 120, 150, 180, 200, 250, 300, 350, 400, 450, 500, 600, 700, 800, 900];
// 整句分段的距离档：和 tools/gen_voice_pack.py 的 SEG_METERS 必须一致，改一处要一起改。
const VOICE_PHRASE_M = [1, 5, 10, 15, 20, 25, 30, 35, 40, 45, 50, 60, 70, 80, 90, 100, 150, 200, 300];
const VOICE_PHRASE_DIR = {
  'd-front': 'front', 'd-frontleft': 'frontleft', 'd-left': 'left', 'd-backleft': 'backleft',
  'd-back': 'back', 'd-backright': 'backright', 'd-right': 'right', 'd-frontright': 'frontright'
};
const VOICE_PHRASE_TXT = {
  front: '正前方', frontleft: '左前方', left: '左边', backleft: '左后方',
  back: '身后', backright: '右后方', right: '右边', frontright: '右前方'
};

// 方向 + 距离能用整句就用整句（一段音频，没有拼接缝）；差太多就回退三段拼。
// 30 米以内允许 ±3 米误差（走两步就报下一档），更远按相对误差 12% 放。
function voicePhrase(dclip, m) {
  const dir = VOICE_PHRASE_DIR[dclip];
  if (!dir) return null;
  let best = 0;
  for (const v of VOICE_PHRASE_M) {
    if (Math.abs(v - m) < Math.abs(best - m)) best = v;
  }
  const tol = Math.max(3, m * 0.12);
  if (Math.abs(best - m) > tol) return null;
  return {
    id: 'p-' + dir + '-' + best,
    say: VOICE_PHRASE_TXT[dir] + '，还有' + best + '米。',
    meter: best
  };
}
// 片段 id → 中文，只在片段播不出来、退到系统语音时用
const VOICE_SAY = {
  'd-front': '正前方', 'd-frontleft': '左前方', 'd-left': '左边', 'd-backleft': '左后方',
  'd-back': '身后', 'd-backright': '右后方', 'd-right': '右边', 'd-frontright': '右前方'
};

function voicePackLoad() {
  if (VOICE.pack) return Promise.resolve(VOICE.pack);
  // 失败**不**写 VOICE.pack = {}：以前一失败就把空包永久缓存住，语音从此彻底不出声，
  // 只能重启页面。现在允许后续重试，但 30 秒内不再打（voiceTick 每 1.2 秒问一次）。
  if (VOICE.packRetryAt && Date.now() < VOICE.packRetryAt) return Promise.resolve(null);
  return fetch('voice/pack.json', { cache: 'no-cache' }).then(r => r.ok ? r.json() : null).then(list => {
    const pack = {};
    for (const it of (list || [])) pack[it.id] = it;
    VOICE.pack = pack;
    VOICE.ready = Object.keys(pack).length > 0;
    VOICE.packRetryAt = 0;
    return pack;
  }).catch(() => {
    VOICE.pack = null;
    VOICE.ready = false;
    VOICE.packRetryAt = Date.now() + 30000;
    return null;
  });
}

// 掉头有两种说法，每次随机挑一个：同一句反复播会腻，也能掩盖单版的句尾残余
const VOICE_UTURN = ['a-uturn', 'a-uturn2'];
function pickUturnClip() {
  return VOICE_UTURN[Math.floor(Math.random() * VOICE_UTURN.length)];
}

// 米数落到已有的片段上：99 以内取 5 的倍数，再大就挑最近的整百档
// v1.1.30：片段本身就是整句「十二米。」，不再拼 a-meter 后缀
function voiceNumId(m) {
  const n = Math.max(1, Math.round(m));
  if (n <= 10) return 'n' + n;
  if (n <= 99) return 'n' + Math.round(n / 5) * 5;
  let best = VOICE_NUM_BUCKETS[0];
  for (const b of VOICE_NUM_BUCKETS) if (Math.abs(b - n) < Math.abs(best - n)) best = b;
  return 'n' + best;
}

function voiceCtx() {
  if (!VOICE.ctx) {
    const AC = window.AudioContext || window.webkitAudioContext;
    if (!AC) return null;
    try { VOICE.ctx = new AC(); } catch (e) { return null; }
  }
  return VOICE.ctx;
}

// 片段解码缓存：同一段第二次播直接命中，不再走网络
function voiceBuffer(id) {
  if (VOICE.buffers[id]) return Promise.resolve(VOICE.buffers[id]);
  if (!VOICE.fetching[id]) {
    const ctx = voiceCtx();
    VOICE.fetching[id] = fetch('voice/' + id + '.ogg', { cache: 'force-cache' })
      .then(r => { if (!r.ok) throw new Error('clip ' + id); return r.arrayBuffer(); })
      .then(buf => new Promise((ok, no) => ctx.decodeAudioData(buf, ok, no)))
      .then(dec => { VOICE.buffers[id] = dec; return dec; })
      .catch(() => null)
      .then(dec => { delete VOICE.fetching[id]; return dec; });
  }
  return VOICE.fetching[id];
}

function voiceStopPlaying() {
  for (const node of VOICE.sources) { try { node.stop(); } catch (e) {} }
  VOICE.sources = [];
  VOICE.playing = false;
}

// 用 WebAudio 拼接播放：解码后按时间轴排开（间隙固定 VOICE_GAP_MS），比逐个等 onended 更连贯，
// 而且 AudioContext 只要被用户手势放行过一次，之后从 setInterval 里触发也能出声。
function voicePlay(clips) {
  const ctx = voiceCtx();
  if (!ctx) return Promise.reject(new Error('no audio context'));
  const live = ctx.state === 'running' ? Promise.resolve() : ctx.resume();
  return live.then(() => {
    if (ctx.state !== 'running') throw new Error('audio suspended');   // 还没拿到用户手势
    return Promise.all(clips.map(voiceBuffer)).then(bufs => {
      voiceStopPlaying();
      let at = ctx.currentTime + 0.03;
      for (const b of bufs) {
        if (!b) continue;
        const node = ctx.createBufferSource();
        node.buffer = b;
        node.connect(ctx.destination);
        node.start(at);
        VOICE.sources.push(node);
        at += b.duration + VOICE_GAP_MS / 1000;
      }
      VOICE.playing = VOICE.sources.length > 0;
      return VOICE.playing;
    });
  });
}

function voiceSpeak(key, clips, say, force) {
  if (!VOICE.on || !clips || !clips.length) return;
  const now = Date.now();
  // 「到了 / 掉头 / 不在这层」这三类靠当前坐标才成立，晚 10 秒说就没用了 ——
  // 只受「同一句不重播」约束，不受整体节奏间隔约束。
  const urgent = /^(arrive|uturn|otherfloor)/.test(key);
  if (!force) {
    // 同一句只说一次：站在原地说十遍「正前方 20 米」没有任何信息量。
    if (key === VOICE.lastText) return;
    if (!urgent && now - VOICE.lastAt < VOICE_MIN_GAP_MS) return;
  }
  VOICE.lastText = key;
  VOICE.lastAt = now;
  VOICE.text = say || '';
  if (!VOICE.ready) { voicePackLoad().then(() => { if (VOICE.ready) voicePlay(clips).catch(voiceFallback); }); return; }
  voicePlay(clips).catch(voiceFallback);
}

// 片段缺失或浏览器还没放行音频时退到系统语音（局域网/手机上一样能听到）
function voiceFallback() {
  if (!VOICE.on || !VOICE.text) return;
  try {
    if (!('speechSynthesis' in window)) return;
    speechSynthesis.cancel();
    const u = new SpeechSynthesisUtterance(VOICE.text);
    u.lang = 'zh-CN';
    u.rate = 1.12;
    u.pitch = 1;
    const zh = (speechSynthesis.getVoices() || []).filter(v => /^zh/i.test(v.lang));
    if (zh.length) u.voice = zh.find(v => /zh[-_]?CN/i.test(v.lang)) || zh[0];
    speechSynthesis.speak(u);
  } catch (e) { /* 播不出来就算了，不打断游戏 */ }
}

// 页面上任何一次点击/按键都顺手把 AudioContext 解冻（浏览器只认真实手势）
function voiceUnlock() {
  const ctx = voiceCtx();
  if (ctx && ctx.state !== 'running') { const p = ctx.resume(); if (p && p.catch) p.catch(() => {}); }
}

// 当前朝向（图像坐标系，y 向下）：优先用轨迹里最近一次「真走动」的方向，没走动就用截图里的 Angle
function voiceHeading() {
  for (let i = track.length - 1; i > 0; i--) {
    const a = track[i - 1], b = track[i];
    if (a.f !== floorKey || b.f !== floorKey) continue;
    const du = b.u - a.u, dv = b.v - a.v;
    const len = Math.hypot(du, dv);
    if (len > 1e-6) return { du: du / len, dv: dv / len, src: 'track' };
    break;
  }
  const ang = (lastPosition && typeof lastPosition.Angle === 'number') ? lastPosition.Angle : null;
  if (ang === null) return null;
  const rad = ang * Math.PI / 180;
  return { du: Math.sin(rad), dv: -Math.cos(rad), src: 'angle' };
}

// 相对朝向的方向词：rel > 0 表示目标在右手边（屏幕坐标 y 向下，顺时针为正）
function voiceDirClip(rel) {
  const a = ((rel % 360) + 540) % 360 - 180;
  if (Math.abs(a) > 157.5) return 'd-back';
  if (a >= -22.5 && a < 22.5) return 'd-front';
  if (a >= 22.5 && a < 67.5) return 'd-frontright';
  if (a >= 67.5 && a < 112.5) return 'd-right';
  if (a >= 112.5) return 'd-backright';
  if (a <= -22.5 && a > -67.5) return 'd-frontleft';
  if (a <= -67.5 && a > -112.5) return 'd-left';
  return 'd-backleft';
}

// 把当前 leg 的网格点换成图像坐标
function voiceLegPoints(leg) {
  const W = routeCalc.W, H = routeCalc.H;
  return leg.pts.map(p => ({ u: (p[0] + 0.5) / W, v: (p[1] + 0.5) / H }));
}

// 算这一拍该播什么；返回 null 表示这拍不用说话
// 别层目标的楼层片段。工厂是「地下 / 地面 / 二楼 / 三楼，实验室是「一层 / 二层 / 地下技术层」，
// 只有这两种楼层名有对应语音（f-b / f-1..f-4）。其余图（破冰船 16 层）说不出来就返回 null。
const FLOOR_CLIPS = [
  { re: /^地下/, clip: 'f-b' },
  { re: /^一层|^一楼/, clip: 'f-1' },
  { re: /^二层|^二楼/, clip: 'f-2' },
  { re: /^三层|^三楼/, clip: 'f-3' },
  { re: /^四层|^四楼/, clip: 'f-4' }
];
function floorVoiceClips() {
  const names = (routeCalc && routeCalc.otherFloorNames) || [];
  const hit = names.find(n => FLOOR_CLIPS.some(f => f.re.test(n)));
  if (!hit) return null;
  const f = FLOOR_CLIPS.find(x => x.re.test(hit));
  return { name: hit, clip: f.clip };
}

function voicePlan() {
  if (!routeCalc || !lastPosition || !mapID) return null;
  if (routeCalc.key !== navKey()) return null;
  if (routeOn && routeCalc.broken && routeCalc.legs.every(l => !l.ok)) {
    return { key: 'blocked', say: '这条路走不通，绕一下', clips: ['a-blocked'] };
  }
  const here = { u: lastPosition.U, v: lastPosition.V };
  const legIdx = routeCalc.legs.findIndex(l => l.ok && metersBetween(currentMapObj, here, l.b) > VOICE_ARRIVE_M);
  const leg = legIdx >= 0 ? routeCalc.legs[legIdx] : null;
  if (!leg) {
    const last = routeCalc.legs.filter(l => l.ok).pop();
    const nearEnd = !last || metersBetween(currentMapObj, here, last.b) <= VOICE_ARRIVE_M;
    // 这层的点走完了，但还有任务在别的楼层：提示换层，别让人在地图上找不存在的地方。
    // 说得越具体越好：能确定是哪一层就报层名（工厂 二层 / 实验室 地下技术层），
    // 说不清就退回原来的「先找楼梯」。
    if (nearEnd && routeCalc.otherTasks > 0) {
      const fc = floorVoiceClips();
      if (fc) return { key: 'otherfloor', say: '目标在' + fc.name + '，去那边的楼梯', clips: ['a-target-in', fc.clip, 'a-stairs'], prio: 3 };
      return { key: 'otherfloor', say: '目标不在这层，先找楼梯', clips: ['a-otherfloor'], prio: 3 };
    }
    if (nearEnd) return { key: 'arrive', say: '到了', clips: ['a-arrive'], prio: 3 };
    return null;
  }
  const pts = voiceLegPoints(leg);
  if (!pts.length) return null;
  // 投影到折线上，找最近点所在段
  let best = { seg: 0, t: 0, d: Infinity };
  for (let i = 1; i < pts.length; i++) {
    const a = pts[i - 1], b = pts[i];
    const vx = b.u - a.u, vy = b.v - a.v;
    const len2 = vx * vx + vy * vy;
    if (len2 < 1e-12) continue;
    let t = ((here.u - a.u) * vx + (here.v - a.v) * vy) / len2;
    t = Math.min(1, Math.max(0, t));
    const px = a.u + vx * t, py = a.v + vy * t;
    const d = Math.hypot(here.u - px, here.v - py);
    if (d < best.d) best = { seg: i, t, d };
  }
  const seg = pts[best.seg];
  // 沿折线往前的剩余米数（米来自世界坐标，和面板上的数字一致）
  let rest = metersBetween(currentMapObj, here, seg);
  for (let i = best.seg; i < pts.length - 1; i++) rest += metersBetween(currentMapObj, pts[i], pts[i + 1]);
  if (rest <= VOICE_ARRIVE_M) return { key: 'arrive', say: '到了', clips: ['a-arrive'], prio: 3 };
  // 走到「下一个拐点」：沿折线前进到 7 米以外那个顶点
  let acc = 0, next = pts.length - 1;
  for (let i = best.seg; i < pts.length; i++) {
    if (i > best.seg) acc += metersBetween(currentMapObj, pts[i - 1], pts[i]);
    if (acc >= VOICE_WAYPOINT_M) { next = i; break; }
  }
  const target = pts[next];
  const du = target.u - here.u, dv = target.v - here.v;
  const tlen = Math.hypot(du, dv);
  const head = voiceHeading();
  let rel = null;
  if (head && tlen > 1e-6) {
    const tu = du / tlen, tv = dv / tlen;
    const dot = head.du * tu + head.dv * tv;
    const cross = head.du * tv - head.dv * tu;
    rel = Math.atan2(cross, dot) * 180 / Math.PI;
    if (Math.abs(rel) > 140) return { key: 'uturn', say: '目标在身后，掉头', clips: [pickUturnClip()], prio: 3 };
  }
  const turnDist = metersBetween(currentMapObj, here, target);
  let turn = 0;
  if (next < pts.length - 1) {
    const inU = target.u - here.u, inV = target.v - here.v;
    const outU = pts[next + 1].u - target.u, outV = pts[next + 1].v - target.v;
    const inLen = Math.hypot(inU, inV), outLen = Math.hypot(outU, outV);
    if (inLen > 1e-6 && outLen > 1e-6) {
      const dot = (inU * outU + inV * outV) / (inLen * outLen);
      const cross = (inU * outV - inV * outU) / (inLen * outLen);
      const deg = Math.atan2(cross, dot) * 180 / Math.PI;
      if (Math.abs(deg) >= 35) turn = deg > 0 ? 1 : -1;   // 屏幕坐标顺时针为正 → 右手边
    }
  }
  if (turn && turnDist <= VOICE_TURN_M) {
    const side = turn > 0 ? 'a-right' : 'a-left';
    const word = turn > 0 ? '右转' : '左转';
    return {
      key: 'turn' + turn + '|' + Math.round(turnDist / VOICE_BUCKET_M),
      say: Math.round(turnDist) + '米后' + word,
      clips: [voiceNumId(turnDist), side], prio: 2
    };
  }
  if (rel !== null) {
    const dclip = voiceDirClip(rel);
    const seg = voicePhrase(dclip, rest);
    if (seg) {
      return {
        key: 'seg|' + seg.id + '|' + Math.round(rest / VOICE_BUCKET_M),
        say: seg.say,
        clips: [seg.id], prio: 1
      };
    }
    return {
      key: 'dir|' + dclip + '|' + Math.round(rest / VOICE_BUCKET_M),
      say: (VOICE_SAY[dclip] || '') + Math.round(rest) + '米',
      clips: [dclip, voiceNumId(rest)], prio: 1
    };
  }
  const segF = voicePhrase('d-front', rest);
  if (segF) {
    return { key: 'seg|' + segF.id + '|' + Math.round(rest / VOICE_BUCKET_M), say: segF.say, clips: [segF.id], prio: 1 };
  }
  return {
    key: 'rest|' + Math.round(rest / VOICE_BUCKET_M),
    say: Math.round(rest) + '米',
    clips: [voiceNumId(rest)], prio: 1
  };
}

let lastStaleHintAt = 0;
function voiceTick() {
  if (!VOICE.on || !routeOn) return;
  if (!lastPosition) return;
  if (!lastTrackKey) return;
  // 位置过期时不播「到了」/「掉头」这类必须靠当前坐标才成立的结论：
  // 玩家没按截图，他还站在原地，坐标却停在最后一张上 —— 硬播「到了」会把人往反方向带。
  // 方向和距离照旧给（那是有用的模糊提示），只把「到达」摘掉，并单独提醒一次去截图。
  const stale = posStale();
  if (stale && Date.now() - lastStaleHintAt > 60000) {
    lastStaleHintAt = Date.now();
    voiceSpeak('stale', ['a-nopos'], '先截一张图定位', true);
  }
  const plan = voicePlan();
  if (!plan) return;
  if (stale && (plan.key === 'arrive' || plan.key === 'turnback')) return;
  if (!VOICE.ready) {   // 包还没加载好：先拉一次，加载完下一拍就会用片段播
    voicePackLoad();
    return;
  }
  voiceSpeak(plan.key, plan.clips, plan.say);
  // 到了就把导航收掉：以前语音说「到了」，圈和线还挂在图上，10 秒一次的续期
  // 一直把小地图那份数据推着，人以为还没到、地图也一直亮着。
  // 只有真到（不是靠过期坐标推出来的）才收，并且顺手清掉小地图那边的「要连线」标记，
  // 否则 /route-want 轮询 3 分钟窗口内会把路线又开回来。
  if (plan.key === 'arrive' && routeOn) autoStandDownRoute();
}

// 到站后收线。标记成「不是用户关的」，所以不会触发 60 秒冷却，也不会写 routeClosedByUserAt。
let standDownAt = 0;
function autoStandDownRoute() {
  if (Date.now() - standDownAt < 5000) return;
  standDownAt = Date.now();
  flashLog('🎯 到站了，导航已收起（要接着走就在路线面板点「再算一次」）。', 8000);
  fetch('route-want?on=0', { method: 'POST' }).catch(() => {});
  setRoute(false, true);
}

function setVoice(on) {
  VOICE.on = !!on;
  try { localStorage.setItem('voice-nav-on', VOICE.on ? '1' : '0'); } catch (e) {}
  const btn = document.querySelector('#routevoice');
  if (btn) {
    btn.classList.toggle('on', VOICE.on);
    btn.textContent = VOICE.on ? '语音 · 开' : '语音';
  }
  if (VOICE.on) {
    voiceUnlock();
    voicePackLoad().then(() => {
      voiceSpeak('on', ['a-on'], '语音导航已打开', true);
    });
    if (!routeOn) setRoute(true);
  } else {
    voiceStopPlaying();
    try { if ('speechSynthesis' in window) speechSynthesis.cancel(); } catch (e) {}
  }
}

if (document.querySelector('#routevoice')) {
  try { VOICE.on = !MINI_MODE && localStorage.getItem('voice-nav-on') === '1'; } catch (e) {}
  document.querySelector('#routevoice').onclick = () => setVoice(!VOICE.on);
  if (VOICE.on) {
    const btn = document.querySelector('#routevoice');
    btn.classList.add('on');
    btn.textContent = '语音 · 开';
    voicePackLoad();
  }
  document.addEventListener('pointerdown', voiceUnlock, true);
  document.addEventListener('keydown', voiceUnlock, true);
  // 每 1.2 秒评估一次：位置只在截图时更新，但走路时同一张截图也要能连续提醒
  // 小地图（mini 模式）不播报：它和主页面放同一个声音就是双份回声。
  if (!MINI_MODE) setInterval(voiceTick, 1200);
// 摘要条上的「位置 N 秒未更新」得跟着走：那只在 refresh() 里画一次的话，
// 秒数会永远停在第一次渲染那一格，看着像卡住了。小地图没有这条摘要，不挂。
if (!MINI_MODE) setInterval(() => { if (lastPosition) renderSummary(); }, 1000);
  window.__voice = VOICE;   // 排查用：控制台看 __voice.ready / .playing / .el.currentTime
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
  const againBtn = document.querySelector('#routeagain');
  if (againBtn) againBtn.onclick = () => planRouteSoon(0);
  const offBtn = document.querySelector('#routeoff');
  if (offBtn) offBtn.onclick = () => setRoute(false);
}

// 小地图窗口和手机自己算不了路线：它们点「连线」会 POST /route-want，
// 这里轮询到 want 就替它们把路线打开并算一次（算好的折线由 publishRoute 推回去）。
// mini 模式本身就是被服务的那一端，不能既当作者又当消费者。
let wantPollBusy = false;
if (!MINI_MODE) setInterval(async () => {
  if (wantPollBusy) return;
  wantPollBusy = true;
  try {
    // 带超时：这个锁是单布尔量，连接半开时会永远 busy，手机/小地图点了「连线」就再没人接。
    const response = await fetchT('route-want', { cache: 'no-store' }, 8000);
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
      const panel = document.createElement('a');
      panel.href = url.replace(/\/+$/, '') + '/phone/';
      panel.textContent = '📱 开局面板：看要带什么 / 拿到的留不留 / 任务详情图';
      panel.style.display = 'block';
      panel.style.marginTop = '6px';
      item.append(panel);
      links.append(item);
      if (window.QRCode) new QRCode(qr, {text:url, width:144, height:144});
    }
    if (HostURLs?.length) {
      const alt = document.createElement('p');
      alt.textContent = '电脑 IP 换了也能打开（同一个 Wi-Fi）：' + HostURLs.join(' ');
      links.append(alt);
    }
    // 手机插着无线调试时可以一键推过去：亮屏 + 打开面板，不用在手机上点。
    const push = document.createElement('button');
    push.textContent = '📲 直接在手机上打开面板（要连无线调试）';
    const pushNote = document.createElement('p');
    push.onclick = async () => {
      push.disabled = true;
      pushNote.textContent = '正在推到手机…';
      try {
        const r = await fetch('phone/open', {method: 'POST'});
        const d = await r.json();
        pushNote.textContent = d.ok ? '已推开：' + d.url : (d.error || '推送失败');
      } catch (e) {
        pushNote.textContent = '推送失败：' + e.message;
      }
      push.disabled = false;
    };
    links.append(push, pushNote);
  }).catch(() => {});
}

// ===== 显示器伽马 =====
// 后端只改显示器查找表（gdi32 SetDeviceGammaRamp），这里只负责发参数和显示状态。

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

// ===== 显示器伽马 =====
(function () {
  const box = document.querySelector('#gpresets');
  const status = document.querySelector('#gstatus');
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
  // 拖滑块期间不许被轮询结果覆盖（P1-D4）：8 秒一次的 load() 会走 take() → showSliders()，
  // 手还按在滑块上时轮询回来就把 value 改回去 —— 用户看到的是「滑块自己弹回」。
  // 保护窗：pointerdown 起到 change/pointerup 之后 1.2 秒。
  let slideHeld = false, slideAt = 0;
  const sliderBusy = () => slideHeld || (slideAt > 0 && Date.now() - slideAt < 1200);

  function showLabels() {
    for (const key of Object.keys(labels)) {
      if (labels[key] && sliders[key]) labels[key].textContent = (Number(sliders[key].value) / 100).toFixed(2);
    }
  }

  function showSliders() {
    if (sliderBusy()) return;   // 正在拖：保留用户手上的值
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
    const el = sliders[key];
    if (!el) continue;
    el.oninput = showLabels;
    const hold = () => { slideHeld = true; };
    const release = () => { slideHeld = false; slideAt = Date.now(); };
    el.addEventListener('pointerdown', hold);
    el.addEventListener('pointerup', release);
    el.addEventListener('pointercancel', release);
    el.addEventListener('change', release);
    el.addEventListener('blur', release);
  }
  load();
  // 亮度（gamma）状态每 8 秒对一次盘：小地图不参与，它不是这份数据的主人。
  // 这条轮询以前挂在下面那个「万能 IIFE」的最末尾 —— 亮度面板 DOM 不在时整个 IIFE 提前
  // return，连它一起没了。现在已经拆成独立块，这里就地收尾。
  if (!MINI_MODE) setInterval(load, 8000);
})();
// ===== 全局快捷键面板 =====
// 动作表在 hotkeys.go（hotkeyActions），页面只负责渲染和提交。
// 「改键」用 keydown 抓一次组合键：按下时只看修饰键状态，主键取 event.key，
// 这样和 Go 那边的 keyCode() 名字能对上（字母/数字/F1~F12）。
(function () {
  const listEl = document.querySelector('#hkList');
  const statusEl = document.querySelector('#hkstatus');
  const resetEl = document.querySelector('#hkReset');
  const enableEl = document.querySelector('#hkEnable');
  if (!listEl) return;
  let data = null;
  let listening = '';   // 正在录制的动作 id

  function note(text, bad) {
    if (!statusEl) return;
    statusEl.textContent = text || '';
    statusEl.classList.toggle('bad', !!bad);
  }

  function keyName(e) {
    const k = e.key;
    if (!k) return '';
    if (k.length === 1) {
      const up = k.toUpperCase();
      if (/^[0-9A-Z]$/.test(up)) return up;
      return '';
    }
    if (/^F([1-9]|1[0-2])$/.test(k)) return k.toUpperCase();
    return '';
  }

  function render() {
    if (!data) return;
    if (enableEl) enableEl.checked = !!data.enabled;
    listEl.innerHTML = '';
    for (const a of data.actions || []) {
      const row = document.createElement('div');
      row.className = 'hkrow' + (listening === a.id ? ' listening' : '');
      const name = document.createElement('span');
      name.className = 'hkname';
      name.textContent = a.name;
      name.title = a.name;
      const key = document.createElement('span');
      key.className = 'hkk' + (a.key ? '' : ' none');
      key.textContent = listening === a.id ? '按下组合键…' : (a.label || '未设置');
      const rec = document.createElement('button');
      rec.type = 'button';
      rec.textContent = listening === a.id ? '取消' : '改键';
      rec.onclick = () => {
        listening = listening === a.id ? '' : a.id;
        if (listening) note('按下组合键（要字母/数字/F1~F12，可带 Ctrl/Alt/Shift）…');
        else note('');
        render();
      };
      const clr = document.createElement('button');
      clr.type = 'button';
      clr.textContent = '清除';
      clr.onclick = () => save(a.id, {ctrl: false, alt: false, shift: false, key: ''});
      const def = document.createElement('span');
      def.className = 'hkdef';
      def.textContent = a.changed ? '默认 ' + a.default : '';
      row.append(name, key, rec, clr, def);
      listEl.append(row);
    }
    if ((data.conflicts || []).length) {
      note('有重复绑定：' + data.conflicts.join('；') + '（重复时只有靠前的那条会触发）', true);
    } else if (!listening) {
      note('改完立刻生效，存在 ' + (data.file || 'hotkeys.json') + '。');
    }
  }

  async function save(id, combo) {
    try {
      const res = await fetch('hotkeys', {
        method: 'POST',
        headers: {'Content-Type': 'application/json'},
        body: JSON.stringify(Object.assign({id}, combo)),
      });
      const body = await res.json().catch(() => null);
      if (!res.ok) { note((body && body.error) || ('HTTP ' + res.status), true); return; }
      if (body) data = Object.assign(data || {}, body);
      listening = '';
      render();
    } catch (e) {
      note('保存失败：' + e.message, true);
    }
  }

  async function loadHotkeys() {
    try {
      const res = await fetch('hotkeys', {cache: 'no-store'});
      if (res.ok) { data = await res.json(); render(); }
    } catch (e) {}
  }

  // 总开关原来挂在「显示器提亮」那一节的 #gHotkey 上，靠 POST gamma/hotkey 写。
  // 那个接口和 /hotkeys 的 enable 分支写的是同一个值，两个入口保留一个就够。
  if (enableEl) enableEl.onchange = async () => {
    try {
      const res = await fetch('hotkeys', {
        method: 'POST',
        headers: {'Content-Type': 'application/json'},
        body: JSON.stringify({enable: enableEl.checked}),
      });
      const body = await res.json().catch(() => null);
      if (!res.ok) { note((body && body.error) || ('HTTP ' + res.status), true); return; }
      if (body) data = Object.assign(data || {}, body);
      render();
    } catch (e) {
      note('保存失败：' + e.message, true);
    }
  };

  document.addEventListener('keydown', ev => {
    if (!listening) return;
    const k = keyName(ev);
    if (!k) return;   // 只按修饰键时不动，等主键
    ev.preventDefault();
    ev.stopPropagation();
    save(listening, {ctrl: ev.ctrlKey, alt: ev.altKey, shift: ev.shiftKey, key: k});
  }, true);

  if (resetEl) resetEl.onclick = async () => {
    try {
      const res = await fetch('hotkeys', {
        method: 'POST',
        headers: {'Content-Type': 'application/json'},
        body: JSON.stringify({reset: true}),
      });
      const body = await res.json().catch(() => null);
      if (body) data = Object.assign(data || {}, body);
      listening = '';
      render();
      note('已恢复默认。');
    } catch (e) {
      note('恢复失败：' + e.message, true);
    }
  };

  loadHotkeys();
})();
  // 任务步骤的悬停卡片：这一步的文字 + 实拍攻略图（guide-images/，gen-task-steps.py 按文字匹配出的 g 字段）
stepTipEl = document.getElementById('stepTip');
// 攻略图的盒子高度：图全是 640x360（实测 2084 张里 2082 张是 16:9），
// 以前 `object-fit:cover` + 固定 max-height 会把左右裁掉一截 —— 这就是"图看不全"。
// 现在按窗口剩余空间算盒子高度，`object-fit:contain` 原样装进去：空间够就满宽 16:9，不够就等比缩小，绝不裁。
const STEP_IMG_RATIO = 9 / 16;   // 高 / 宽
const STEP_IMG_MIN = 54;         // 再矮就只剩一条缝，宁可少贴一张
const STEP_IMG_GAP = 8;
let lastTipEv = null;            // 最近一次悬停事件，图加载完要按同一个位置重排
function stepTipFit() {
  if (!stepTipEl) return;
  const imgs = Array.prototype.slice.call(stepTipEl.querySelectorAll('img'));
  if (!imgs.length) return;
  const maxH = Math.max(140, innerHeight - 20);
  const cs = getComputedStyle(stepTipEl);
  const padY = (parseFloat(cs.paddingTop) || 0) + (parseFloat(cs.paddingBottom) || 0);
  const padX = (parseFloat(cs.paddingLeft) || 0) + (parseFloat(cs.paddingRight) || 0);
  const boxW = Math.max(80, stepTipEl.clientWidth - padX);
  // 把图摘出布局量一次，剩下的就是纯文字高度（必须先把卡片显示出来，hidden 时量到的是 0）
  imgs.forEach(im => { im.style.display = 'none'; });
  const textH = Math.max(0, stepTipEl.offsetHeight - padY);
  imgs.forEach(im => { im.style.display = ''; });
  const avail = maxH - padY - textH - 2;
  const natural = Math.round(boxW * STEP_IMG_RATIO);
  let keep = imgs.length;
  let h = Math.min(natural, Math.floor((avail - STEP_IMG_GAP * keep) / keep));
  // 两张挤不下就先减到一张，而不是把两张都压成细条
  while (keep > 1 && h < STEP_IMG_MIN) {
    keep--;
    h = Math.min(natural, Math.floor((avail - STEP_IMG_GAP * keep) / keep));
  }
  if (keep < imgs.length) {
    for (let i = keep; i < imgs.length; i++) imgs[i].remove();
    // stepTipShow 在 pics>2 时已经写过「另有 N 张」，这里只在没写过时补一句，别叠两行
    if (!/攻略图|在图里看/.test(stepTipEl.textContent)) {
      const note = document.createElement('div');
      note.className = 'st-meta';
      note.textContent = '窗口太窄，另有 ' + (imgs.length - keep) + ' 张在图里看';
      stepTipEl.append(note);
    }
  }
  if (h < 60) {
    // 连一张都塞不下（小窗被压得很矮时）：干脆不贴图，留一句话，别给一条看不清的缝
    Array.prototype.slice.call(stepTipEl.querySelectorAll('img')).forEach(im => im.remove());
    const note = document.createElement('div');
    note.className = 'st-meta';
    note.textContent = '窗口太小，攻略图请在任务树里看';
    stepTipEl.append(note);
    return;
  }
  stepTipEl.style.setProperty('--st-img-h', Math.round(h) + 'px');
}
function stepTipPlace(ev) {
  if (!stepTipEl) return;
  if (ev) lastTipEv = ev;
  const src = ev || lastTipEv;
  if (!src) return;
  const w = stepTipEl.offsetWidth, h = stepTipEl.offsetHeight;
  let x = src.clientX + 18, y = src.clientY + 16;
  if (x + w > innerWidth - 10) x = src.clientX - w - 16;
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
      // 和 stepTip 同一口径（stepHeadText）：没有步骤号就不写「第 undefined 步」。
      body.textContent = (stepHeadText(p) || '（没有步骤文字）') + seq;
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
  stepTipFit();
  stepTipPlace(ev);
  // 图解码完再量一次：webp 还没拿到固有尺寸时盒子高度可能被算小
  Array.prototype.slice.call(stepTipEl.querySelectorAll('img')).forEach(im => {
    if (!im.complete) im.addEventListener('load', () => { stepTipFit(); stepTipPlace(lastTipEv || ev); }, { once: true });
  });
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
  // 窗口尺寸变了（小地图拖拽改尺寸、主界面缩放）要按新空间重排图高，否则图会顶出卡片
  window.addEventListener('resize', () => {
    if (!stepTipEl || stepTipEl.hidden) return;
    stepTipFit();
    stepTipPlace(null);
  });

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
