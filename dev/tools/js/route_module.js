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

function navAstar(nav, start, goal) {
  const W = nav.W, H = nav.H, mask = nav.mask;
  const sx = start[0], sy = start[1], tx = goal[0], ty = goal[1];
  const size = W * H;
  const gScore = new Float32Array(size).fill(Infinity);
  const from = new Int32Array(size).fill(-1);
  const closed = new Uint8Array(size);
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
      const dx = dirs[k][0], dy = dirs[k][1], cost = dirs[k][2];
      const nx = cx + dx, ny = cy + dy;
      if (nx < 0 || ny < 0 || nx >= W || ny >= H) continue;
      const ni = ny * W + nx;
      if (!mask[ni] || closed[ni]) continue;
      if (dx && dy && (!mask[cy * W + nx] || !mask[ny * W + cx])) continue;
      const ng = gScore[cur] + cost;
      if (ng < gScore[ni]) {
        gScore[ni] = ng;
        from[ni] = cur;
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
        if (z.image !== floorImage || !z.c) { other.add(task.id); continue; }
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
    let broken = 0;
    function legFor(a, b) {
      const sa = navNearFree(nav, toCell(a)[0], toCell(a)[1], 10);
      const gb = navNearFree(nav, toCell(b)[0], toCell(b)[1], 10);
      if (!sa || !gb) return { ok: false, a, b };
      const grid = navAstar(nav, sa, gb);
      if (!grid) return { ok: false, a, b };
      const pts = navSimplify(grid, 0.6);
      let m = 0;
      for (let i = 1; i < pts.length; i++) {
        const p = toWorld(currentMapObj, (pts[i - 1][0] + 0.5) / W, (pts[i - 1][1] + 0.5) / H);
        const q = toWorld(currentMapObj, (pts[i][0] + 0.5) / W, (pts[i][1] + 0.5) / H);
        m += Math.hypot(q.x - p.x, q.z - p.z);
      }
      return { ok: true, m: Math.round(m), a, b, pts };
    }
    const legs = [];
    let total = 0, cur = start;
    for (const stop of ordered) {
      const leg = legFor(cur, stop);
      legs.push(leg);
      if (leg.ok) total += leg.m; else broken++;
      cur = stop;
    }
    const nearExits = exits.slice().sort((p, q) =>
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
    routeCalc = {
      key, W, H, legs, stops: stopList, total, broken,
      vector: nav.vector, otherTasks: targets.otherTasks,
      u: lastPosition.U, v: lastPosition.V, nExits: nearExits.length,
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
  const stale = !routeCalc || routeCalc.key !== navKey() ||
    metersBetween(currentMapObj, { u: routeCalc.u, v: routeCalc.v }, { u: lastPosition.U, v: lastPosition.V }) > 25;
  if (stale) planRouteSoon(300);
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
  routeMetaEl.textContent = '合计 ' + fmtM(routeCalc.total) + ' · 约 ' + fmtEta(routeCalc.total);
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
    li.append(num, nm);
    if (!isStart) {
      const leg = routeCalc.legs[idx - 1];
      const mt = document.createElement('span');
      mt.className = 'mt';
      mt.textContent = leg && leg.ok ? fmtM(leg.m) : '走不通';
      li.append(mt);
      if (s.desc) li.title = s.desc;
    } else {
      li.title = '截图里的位置';
    }
    rows.push(li);
  });
  routeListEl.replaceChildren(...rows);
  const notes = [];
  if (!routeCalc.stops.some(s => s.kind === 'quest')) notes.push('没有勾选本楼层的任务目标，直接带你到最近的撤离点。');
  if (routeCalc.otherTasks) notes.push('另有 ' + routeCalc.otherTasks + ' 个任务的目标在别的楼层，没有算进这条路线。');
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
