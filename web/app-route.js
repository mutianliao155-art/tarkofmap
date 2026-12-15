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
    if (window.TarkovState) window.TarkovState.patch('route', {
      on: routeOn, busy: routeBusy, calc: routeCalc, guideTo, preferExit});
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
      if (window.TarkovState) window.TarkovState.patch('route', {
        on: routeOn, busy: routeBusy, calc: routeCalc, guideTo, preferExit});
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
    if (window.TarkovState) window.TarkovState.patch('route', {
      on: routeOn, busy: routeBusy, calc: routeCalc, guideTo, preferExit});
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
// 小地图不挂这条保鲜定时器：它是发布方（主页面），小地图只是读 route 的那一端，
// 挂上去只会每 10 秒空跑一次 `routeOn && false`。
// 定时器在 initRouteRuntime() 里统一启动。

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

// 语音导航、摘要条定时刷新、route-want 轮询、阵营切换、宿主置顶/手机链接与首次 refresh()
// 均收敛到 initRouteRuntime()，由 bootstrapApp() 在 DOMContentLoaded 后统一单次启动。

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
    if (window.TarkovState) window.TarkovState.patch('route', {
      on: routeOn, busy: routeBusy, calc: routeCalc, guideTo, preferExit});
    return;
  }
  if (!lastPosition) {
    paintRoutePanel('还没有本局截图位置。进战局后按截图键截一张，或在左侧打开「自动截图定位」。');
    publishRoute();
    if (window.TarkovState) window.TarkovState.patch('route', {
      on: routeOn, busy: routeBusy, calc: routeCalc, guideTo, preferExit});
    return;
  }
  planRouteSoon(0);
  if (window.TarkovState) window.TarkovState.patch('route', {
    on: routeOn, busy: routeBusy, calc: routeCalc, guideTo, preferExit});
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
// route-want 轮询随 initRouteRuntime() 一起启动
let wantPollBusy = false;
async function pollRouteWantTick() {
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
}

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
    syncTarkovState();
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
  if (next === raidSide) {
    syncSide();
    syncTarkovState();
    return;
  }
  raidSide = next;
  syncTarkovState();
  syncSide();
  try { localStorage.setItem(SIDE_KEY, next); } catch (e) {}
  renderedKey = undefined;
  renderExtracts();
  renderNearby();
  if (routeOn) { routeTickSoon(); planRouteSoon(120); }
}

let routeRuntimeInited = false;
function initRouteRuntime() {
  if (routeRuntimeInited) return;
  routeRuntimeInited = true;
  if (!MINI_MODE) {
    setInterval(() => { if (routeOn) publishRoute(); }, 10000);
    setInterval(pollRouteWantTick, 2500);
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
  if (sideSwitch) {
    for (const b of sideSwitch.querySelectorAll('button[data-side]')) b.onclick = () => setSide(b.dataset.side);
    syncSide();
  }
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
}
