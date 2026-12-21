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
    layers: { tasks: layerOn('tasksteps') || layerOn('quests'), loot: layerOn('loot'), dolls: layerOn('dolls') },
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
// 由统一启动入口 bootstrapApp() 在 DOMContentLoaded 后调用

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
// 合并库的楼层号 → 这张图的楼层分组。两份数据都用「1 / 2 / -1」这种数字，
// 而 maps.json 的层名是中文（一层/二楼/地下）。工厂有 Group 字段（Basement/Ground_Floor/
// Second_Floor/Third_Floor），实验室这几张没有 Group，只能按中文名对。对不上就留在当前层。
const FLOOR_ALIAS = {
  '1': ['一层', '地面', 'ground', 'ground_floor', '1'],
  '0': ['地面', '一层', 'ground', 'ground_floor'],
  '2': ['二层', '二楼', 'second', 'second_floor', '2'],
  '3': ['三层', '三楼', 'third', 'third_floor', '3'],
  '5': ['五层', '五楼', 'fifth'],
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
}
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
  for (const c of document.querySelectorAll('#loot circle, #dolls circle, #caches circle, #spawns circle, #switches circle, #weapons circle, #transits circle, #yxpoi circle, #tasksteps circle')) {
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
let mapObserversBound = false;
function bindMapObservers() {
  if (mapObserversBound) return;
  mapObserversBound = true;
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
  window.addEventListener('resize', () => poiPerReset());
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
function loadKeysData() {
  fetch('keys.json')
    .then(r => (r.ok ? r.json() : null))
    .catch(err => {
      console.error('[keys] fetch keys.json failed:', err);
      return null;
    })
    .then(d => {
      if (!d) return;
      allKeys = d;
      renderKeys();
      renderGear();
    });
}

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
// 由统一启动入口 bootstrapApp() 在 DOMContentLoaded 后调用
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
  let data = null;
  try {
    const response = await fetchT('position', {cache:'no-store'}, 10000);
    if (!response.ok) throw new Error('HTTP ' + response.status);
    data = await response.json();
  } catch (err) {
    if (request === generation) {
      try {
        render(null, '连接中断，请检查程序窗口是否仍在运行。');
      } catch (renderErr) {
        console.error('[refresh] render disconnect notice failed:', renderErr);
      }
    }
    if (request === generation && !stopped) pending = setTimeout(refresh, 750);
    return;
  }
  // 代次检查必须紧跟 await：晚一行就已经在改全局状态了（shotAt / raidKey / condOk.clear()），
  // 一个被新一轮取代的旧请求晚到，就会把这些值按旧数据覆盖回去，并且顺手清掉
  // 新请求刚算好的条件缓存 —— 表现为"切图后位置偶尔不更新/路线闪一下"。
  if (request !== generation) return;
  try {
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
  } catch (renderErr) {
    // 绘制/渲染异常不伪装成"连接中断"，仅记录错误并保证下一拍轮询继续调度。
    console.error('[refresh] render failed:', renderErr);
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

// ===== 统一前端启动入口（DOMContentLoaded 后单次启动）=====
let appBootstrapped = false;
function bootstrapApp() {
  if (appBootstrapped) return;
  appBootstrapped = true;
  if (typeof syncTarkovState === 'function') syncTarkovState();
  loadVersion();
  bindMapObservers();
  loadKeysData();
  buildMapStrip();
  if (typeof initExtracts === 'function') initExtracts();
  if (typeof initLayers === 'function') initLayers();
  if (typeof initMapInfo === 'function') initMapInfo();
  if (typeof initRouteRuntime === 'function') initRouteRuntime();
  if (typeof bindMiniHost === 'function') bindMiniHost();
  if (typeof refresh === 'function') refresh();
  if (typeof syncTarkovState === 'function') syncTarkovState();
}
if (document.readyState === 'loading') {
  document.addEventListener('DOMContentLoaded', bootstrapApp, { once: true });
} else {
  bootstrapApp();
}
