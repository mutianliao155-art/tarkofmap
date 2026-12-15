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
// 把当前全局状态同步进受控分域容器 window.TarkovState（引用实时绑定，值随最新状态走）。
// app-state.js 在 app.js 之前加载；这里只做同步，不改变任何既有逻辑。
function syncTarkovState() {
  const st = window.TarkovState;
  if (!st || typeof st.patch !== 'function') return;
  st.patch('map', {
    id: mapID, obj: currentMapObj, floorImage, floorKey, raidKey, raidSide,
    extractData, switchNeed, view,
  });
  st.patch('position', {last: lastPosition, posAt, shotAt});
  st.patch('layers', {state: layerState, poiData});
  st.patch('tasks', {
    selected: selectedTasks, done: doneTasks, storyActive, storyDone,
    ready: taskStateReady, sync: taskSync(),
  });
  st.patch('route', {guideTo, preferExit});
  st.patch('mini', {mode: MINI_MODE, follow: miniFollow, autoFit: miniAutoFit});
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
// 撤离点 / 转移点文字摆放：现在只有一种标签形态 —— `.exit.pin`（17px 圆角胶囊，全名走 title）。
// 点位直接压在坐标上：不往左/往右出、不做贴边夹取、也不参与去冲突 ——
// 原来那套「按 -u/(-u-宽度) 决定左右出 + 贴边 dx 夹取」是给全名字符串标签用的，
// 对 17px 的圆点只会让点位系统性地偏到锚点一侧，那就不是「点位」了。
function placeExitLabel(label) {
  if (!label.classList.contains('pin')) return;
  label.dataset.side = 'c';
  label.style.setProperty('transform', 'translate(-50%, -50%) scale(var(--inv,1))', 'important');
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
    placeExitLabel(label);
    return label;
  }));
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
  // 新数据（update.go 的 pickFloorKey / pickFloorKeyAt 生成）里 `f` 就是楼层标识本身，
  // 与 floorKeyOf 同构。app-route.js 的 nearestTransitOnFloor 早就是按 `p.f === floorKey`
  // 比的，说明这才是图层的正式形状 —— 只认数字楼层号会让工厂（f = "maps/Factory.svg#Ground_Floor"）
  // 的钥门、资源、刷怪整层静默消失。所以先按标识精确比，对不上再退回老的楼层号。
  if (floors.some(f => floorKeyOf(f) === p.f)) return p.f === floorKey;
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
// 楼层标识必须与后端 raid.go 的 floorKey(p) 逐字符同构，三段拼法：
//   Image                  一层一个文件的图（实验室、破冰船）
//   Image#key=<Key>        储备站、街区：6 层共用一张底图，只有楼层号能分开
//   Image#<Group>          工厂：同一张 SVG 里按分组切层
// 少了 #key= 那一段，储备站/街区的 6 个楼层按钮 dataset.key 全是同一个底图路径，
// POST manual-floor 永远命中第一层（地下），后端回包的 FloorKey 也对不上任何按钮。
function floorKeyOf(f) {
  if (!f) return '';
  let key = f.Image || '';
  if (f.Key) key += '#key=' + f.Key;
  if (f.Group) key += '#' + f.Group;
  return key;
}
// 任务区块自带的楼层号（数据更新时按点位高度算好）；老数据没有 floor 就退回按底图文件判断。
function zoneFloorKey(z) { return z.floor || z.image; }
// 「这张图是不是多层共用同一张底图」——只有储备站、街区是这样（Floors 全部指向同一个 Image）。
//
// 这条判据不能放宽成「区域底图 == 地图底图」：实验室的 map.Image 恰好就是第一层
// （maps/floor-18.png），放宽之后站在二层会把一层的 4 个区域框画出来。
function floorImagesShared(map) {
  const floors = (map && map.Floors) || [];
  if (floors.length < 2) return false;
  const first = floors[0].Image || '';
  return !!first && floors.every(f => (f.Image || '') === first);
}
// 「这块区域是不是在当前层」。
//
// 判据一：楼层标识逐字符相等（新数据，update.go 的 pickFloorKey 生成的就是同构串）。
// 判据二（兼容）：多层共用底图的老数据只写了底图路径、没有楼层号 —— 储备站 47 个、
// 街区 85 个 zone 全是这种（floor 为 null、image 是 maps/Reserve.svg）。楼层标识加了
// #key= 之后它们一条都对不上，整张图的区域框会静默消失（不报错，只是图上什么都没有）。
// 这条兜底只对「共用底图」的图生效，且等价于加 #key= 之前的行为。
function zoneOnFloor(z) {
  const fk = zoneFloorKey(z);
  if (!fk) return false;
  if (fk === floorKey) return true;
  return fk === floorImage && floorImagesShared(currentMapObj);
}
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
// 自动截图状态只服务左侧 #side 那块面板；小地图（MINI_MODE）里没有这块 UI，
// 回调里的守卫是在每 2 秒空跑一次之后才 return —— 定时器本身就不该挂。
if (!MINI_MODE) setInterval(() => { if (!document.hidden) asLoad(); }, 2000);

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
// 截图清理状态同上：只喂 #side 里的那一块，小地图不参与、也不该每 4 秒空跑。
if (!MINI_MODE) setInterval(() => { if (!document.hidden) scLoad(); }, 4000);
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
// 一键运行诊断（清单 56）：GET /diagnose 只给本机桌面，返回 6 项检查与脱敏报告文本。
const diagBtn = document.querySelector('#diagrun');
const diagCopy = document.querySelector('#diagcopy');
const diagStatus = document.querySelector('#diagstatus');
const diagList = document.querySelector('#diaglist');
let diagReportText = '';
function paintDiagnose(report) {
  if (!diagList) return;
  diagList.replaceChildren();
  const checks = (report && report.checks) || [];
  for (const c of checks) {
    const row = document.createElement('div');
    row.className = 'diagrow ' + (c.status || 'warn');
    const head = document.createElement('b');
    head.textContent = (c.status === 'ok' ? '✓ ' : c.status === 'error' ? '✗ ' : '! ') + (c.name || c.id);
    const sum = document.createElement('span');
    sum.textContent = '：' + (c.summary || '');
    row.append(head, sum);
    if (c.detail) {
      const det = document.createElement('div');
      det.className = 'duhint';
      det.textContent = c.detail;
      row.append(det);
    }
    if (c.hint) {
      const hint = document.createElement('div');
      hint.className = 'duhint';
      hint.textContent = '建议：' + c.hint;
      row.append(hint);
    }
    diagList.append(row);
  }
  diagReportText = (report && report.reportText) || '';
  if (diagStatus) diagStatus.textContent = '诊断完成：' + checks.length + ' 项检查';
}
async function runDiagnose() {
  if (diagStatus) diagStatus.textContent = '正在诊断…';
  try {
    const r = await fetch('diagnose', {cache:'no-store'});
    if (!r.ok) throw new Error('HTTP ' + r.status);
    paintDiagnose(await r.json());
  } catch (e) {
    if (diagStatus) diagStatus.textContent = '诊断失败：' + e.message;
  }
}
if (diagBtn) diagBtn.onclick = runDiagnose;
if (diagCopy) diagCopy.onclick = async () => {
  if (!diagReportText) { if (diagStatus) diagStatus.textContent = '请先点「一键诊断」生成报告。'; return; }
  try {
    await navigator.clipboard.writeText(diagReportText);
    if (diagStatus) diagStatus.textContent = '已复制脱敏报告到剪贴板。';
  } catch (e) {
    if (diagStatus) diagStatus.textContent = '复制失败：' + e.message + '（报告内容见下方诊断列表）';
  }
};

// ===== 外部链接：窗口模式下改用系统默认浏览器打开，别把地图界面本身导航走 =====
document.addEventListener('click', (ev) => {
  if (ev.defaultPrevented || ev.button !== 0 || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return;
  const a = ev.target instanceof Element ? ev.target.closest('a[href]') : null;
  if (!a) return;
  const href = a.getAttribute('href') || '';
  if (!/^https?:\/\//i.test(href)) return;
  ev.preventDefault();
  // POST：/open-external 现在只收 POST（GET 会被 mux 直接 405）。参数仍走 query 的 u=。
  fetch('/open-external?u=' + encodeURIComponent(a.href), { method: 'POST' }).catch(() => {
    try { window.open(a.href, '_blank'); } catch (_) {}
  });
});

// ===== 下张图推荐：按勾选的「进行中」任务算，哪张图上的活最多 =====
const MAP_NAMES = {sandbox:'中心区', sandbox_high:'中心区 21+', interchange:'立交桥', bigmap:'海关', woods:'森林', shoreline:'海岸线', rezervbase:'储备站', lighthouse:'灯塔', tarkovstreets:'塔科夫街区', factory4_day:'工厂', factory4_night:'夜间工厂', laboratory:'实验室', labyrinth:'迷宫', icebreaker:'破冰船', terminal:'终点站'};
function mapLabel(id) { return MAP_NAMES[id] || id; }

const manual = document.querySelector('#manual');
const floorBar = document.querySelector('#floorbar');
let floorSig = '', manualFloor = '', floorBusy = false;
function floorButtons() { return [...floorBar.querySelectorAll('button')]; }
// 储备站 / 街区：多层共用同一张底图（maps/Reserve.svg、maps/StreetsOfTarkov.svg）。
// 切层只过滤点位与徽章、底图不变，是预期行为 —— 那两张图本来就没有按楼层拆组的 <g>。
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
  if (off && !String(message).startsWith('截图异常：')) {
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
  syncTarkovState();
}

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
    else {
      let msg;
      if (data.ShotIssue) msg = '截图异常：' + data.ShotIssue + (data.ShotHint ? '（' + data.ShotHint + '）' : '');
      else if (data.Error) msg = '无法读取截图文件夹，请检查路径。';
      else if (data.Position) msg = data.Manual ? '手动选图 · 最新截图位置（请确认截图属于此地图）' : '当前战局 · 最新截图位置';
      else msg = '已切图，等待本局截图…';
      render(data.Position, msg, data.Folder, data.Map, data.ID);
    }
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
