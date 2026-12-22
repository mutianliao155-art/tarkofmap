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
    if (window.TarkovState) window.TarkovState.patch('map', {gamma: state});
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
    const code = e.code || '';
    if (/^Numpad([0-9]|Add|Subtract|Multiply|Divide|Decimal|Enter)$/.test(code)) {
      return code.toUpperCase();
    }
    if (/^(Space|Tab|Home|End|Insert|Delete)$/.test(code)) {
      return code.toUpperCase();
    }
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
        if (listening) note('按下组合键（支持字母/数字/小键盘/F1~F12/Space/Tab/Home/End/Insert/Delete，可带 Ctrl/Alt/Shift）…');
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
// 当前卡片展示的任务 id：避让打分只躲「这一张卡自己那条路线」，
// 躲别的任务会把卡片挤到没人的角落。stepTipShow 每次换悬停目标时重写。
let lastTipTids = new Set();
// 上一次选中的卡片左上角（未取整）。同一悬停目标内移动鼠标时保留它，
// 给候选加 -120 滞回奖励，避免鼠标微晃时卡片在两个等价位置之间来回跳。
let lastTipPos = null;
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
      note.textContent = dollHover ? '放大窗口查看更多参考图' : '窗口太窄，另有 ' + (imgs.length - keep) + ' 张在图里看';
      stepTipEl.append(note);
    }
  }
  if (h < 60) {
    // 连一张都塞不下（小窗被压得很矮时）：干脆不贴图，留一句话，别给一条看不清的缝
    Array.prototype.slice.call(stepTipEl.querySelectorAll('img')).forEach(im => im.remove());
    const note = document.createElement('div');
    note.className = 'st-meta';
    note.textContent = dollHover ? '请放大窗口查看参考图' : '窗口太小，攻略图请在任务树里看';
    stepTipEl.append(note);
    return;
  }
  stepTipEl.style.setProperty('--st-img-h', Math.round(h) + 'px');
}
// 线段 (x1,y1)-(x2,y2) 落在矩形 [rx,rx+rw]×[ry,ry+rh] 内的精确像素长度。
// Liang-Barsky 参数裁剪：把线段写成 P(t) = P1 + t·d，分别对四条边求 t 的上下界，
// 最后 t1-t0 乘线段长度就是「压在矩形里那一截」有多长。退化点（长度为 0）
// 落在矩形内按 1 计，让「点正好压在卡片底下」也能被罚到，而不是恒等于 0。
function segRectOverlapLen(x1, y1, x2, y2, rx, ry, rw, rh) {
  const dx = x2 - x1, dy = y2 - y1;
  const len = Math.hypot(dx, dy);
  if (!(len > 0)) {
    return (x1 >= rx && x1 <= rx + rw && y1 >= ry && y1 <= ry + rh) ? 1 : 0;
  }
  let t0 = 0, t1 = 1;
  const p = [-dx, dx, -dy, dy];
  const q = [x1 - rx, rx + rw - x1, y1 - ry, ry + rh - y1];
  for (let i = 0; i < 4; i++) {
    if (p[i] === 0) {
      if (q[i] < 0) return 0;       // 与这条边平行且在界外：整段不可见
      continue;
    }
    const r = q[i] / p[i];
    if (p[i] < 0) {                 // 从外向内：抬下界
      if (r > t1) return 0;
      if (r > t0) t0 = r;
    } else {                        // 从内向外：压上界
      if (r < t0) return 0;
      if (r < t1) t1 = r;
    }
  }
  return Math.max(0, (t1 - t0) * len);
}

// 把「卡片要避开的几何」投影到当前窗口的客户端像素坐标。
// 只取当前卡片展示的那几个任务（lastTipTids；空时退回 applyStepLight 的 litTasks），
// 别的任务的线和点不该影响这张卡片的位置。
function stepTipAvoidTargets() {
  const segs = [], pts = [];
  let tids = lastTipTids;
  if (!tids || !tids.size) {
    tids = new Set(String(litTasks || '').split(',').map(s => s.trim()).filter(Boolean));
  }
  const svg = poiSvg.tasksteps;
  if (!tids.size || !svg || !svg.getScreenCTM || !svg.createSVGPoint) return {segs, pts};
  const ctm = svg.getScreenCTM();   // 地图被拖动/缩放后会变，每次现取，不能缓存
  if (!ctm) return {segs, pts};
  const pt = svg.createSVGPoint();
  const toClient = (u, v) => {
    pt.x = u * poiW;
    pt.y = v * poiH;
    const p = pt.matrixTransform(ctm);
    return [p.x, p.y];
  };
  for (const r of stepRoutes) {
    if (!tids.has(r.t)) continue;
    const a = toClient(r.a[0], r.a[1]);
    const b = toClient(r.b[0], r.b[1]);
    segs.push([a[0], a[1], b[0], b[1]]);
  }
  for (const m of stepMarkers) {
    if (!(m.steps || []).some(s => tids.has(s.t))) continue;
    const p = toClient(m.u, m.v);
    pts.push([p[0], p[1]]);
  }
  return {segs, pts};
}

// 摆位：不再「先右后左」试两个位置，而是给出 12 个候选逐一下分，取最低分的那个。
// 打分（越低越好）：
//   压住鼠标本身     +50000   （卡片盖住指针 = 看不见鼠标下的点位，最不能再点下一处）
//   压住高亮路线     +12/像素 （按落在矩形里的精确长度累加，短交叉几乎不罚）
//   压住关联步骤点   +1800/个
//   离鼠标越远       +0.15/像素（同等条件下优先靠近，只做微调不做主导）
// 上一次的位置额外 -120 滞回：鼠标在同一个点附近抖 1~2px 时不会换到另一个等价角。
function stepTipPlace(ev) {
  if (!stepTipEl) return;
  if (ev) lastTipEv = ev;
  const src = ev || lastTipEv;
  if (!src) return;
  const w = stepTipEl.offsetWidth, h = stepTipEl.offsetHeight;
  if (!(w > 0) || !(h > 0)) return;
  const pad = 8;
  const gap = 18;
  const maxX = Math.max(pad, innerWidth - w - pad);
  const maxY = Math.max(pad, innerHeight - h - pad);
  const mx = src.clientX, my = src.clientY;
  const clampX = x => Math.max(pad, Math.min(Math.round(x), maxX));
  const clampY = y => Math.max(pad, Math.min(Math.round(y), maxY));
  // 12 个候选：四象限、四正方向、视口四角。全部 clamp 住，小窗里也不会有一截出界。
  const raw = [
    [mx + gap, my + gap],
    [mx + gap, my - h - gap],
    [mx - w - gap, my + gap],
    [mx - w - gap, my - h - gap],
    [mx + gap, my - h / 2],
    [mx - w - gap, my - h / 2],
    [mx - w / 2, my + gap],
    [mx - w / 2, my - h - gap],
    [maxX, pad],
    [pad, maxY],
    [maxX, maxY],
    [pad, pad],
  ];
  const cands = [];
  const seen = new Set();
  for (const c of raw) {
    const x = clampX(c[0]), y = clampY(c[1]);
    const k = x + ',' + y;
    if (seen.has(k)) continue;      // clamp 之后可能有两个候选落到同一个像素
    seen.add(k);
    cands.push({x, y, bonus: 0});
  }
  if (lastTipPos) {
    // 上次的位置也参与竞争：不加这一条，鼠标每动 1px 都可能翻到另一侧，卡片看起来在「抽」
    const x = clampX(lastTipPos.x), y = clampY(lastTipPos.y);
    const k = x + ',' + y;
    const same = cands.find(c => c.x + ',' + c.y === k);
    if (same) same.bonus = -120;
    else cands.push({x, y, bonus: -120});
  }
  const targets = stepTipAvoidTargets();
  let best = null;
  for (const c of cands) {
    let score = c.bonus;
    // 1) 外扩 10px 后盖住鼠标点
    if (mx >= c.x - 10 && mx <= c.x + w + 10 && my >= c.y - 10 && my <= c.y + h + 10) score += 50000;
    // 2) 外扩 6px 后压住高亮任务连线：按压住的像素长度计
    for (const s of targets.segs) {
      score += segRectOverlapLen(s[0], s[1], s[2], s[3], c.x - 6, c.y - 6, w + 12, h + 12) * 12;
    }
    // 3) 外扩 12px 后压住关联步骤点：每个命中点一个固定罚分
    for (const p of targets.pts) {
      if (p[0] >= c.x - 12 && p[0] <= c.x + w + 12 && p[1] >= c.y - 12 && p[1] <= c.y + h + 12) score += 1800;
    }
    // 4) 卡片中心到鼠标的距离：只做「同等安全时更靠近」的微调
    score += Math.hypot(c.x + w / 2 - mx, c.y + h / 2 - my) * 0.15;
    if (!best || score < best.score) best = {x: c.x, y: c.y, score};
  }
  if (!best) return;
  lastTipPos = {x: best.x, y: best.y};
  stepTipEl.style.left = Math.round(best.x) + 'px';
  stepTipEl.style.top = Math.round(best.y) + 'px';
}
// 楼层提示：把点位数据里的 `f` 翻成玩家看得懂的中文。
// 数据里是 "1" / "-1" / "1,2" / "-1,1" 这种，负数表示地下层。
// 单层平面图（街区）上同一个圈可能同时属于两层 —— v1.3.9 起这种点合并成一个、
// `f` 写成 "1,2"，所以必须能显示多值，否则玩家以为只在 1 层。
// 空串返回 ""，调用方据此决定要不要往 meta 里塞这一项（不能塞空串，会多出一个 " · "）。
function formatStepFloor(f) {
  const s = String(f == null ? '' : f).trim();
  if (!s) return '';
  const parts = [];
  for (const raw of s.split(',')) {
    const t = raw.trim();
    if (!t) continue;
    const n = Number(t);
    if (!isFinite(n)) {              // 非数字楼层（"roof" 之类）原样显示，别猜
      if (parts.indexOf(t) < 0) parts.push(t);
      continue;
    }
    const txt = n < 0 ? '地下' + Math.abs(n) + '层' : n + '层';
    if (parts.indexOf(txt) < 0) parts.push(txt);
  }
  return parts.join('/');
}

function hideDollTip() {
  if (!dollHover) return;
  dollHover = null;
  stepTipEl.hidden = true;
  stepTipEl.replaceChildren();
}

function showDollTip(dot, ev) {
  if (dot === dollHover) { stepTipPlace(ev); return; }
  dollHover = dot;
  lastTipPos = null;
  lastTipTids = null;
  const p = dot.__doll;
  const head = document.createElement('div');
  head.className = 'st-head';
  const key = document.createElement('i');
  key.className = 'doll-key';
  head.append(key, p.t);
  stepTipEl.replaceChildren(head);
  const pics = Array.isArray(p.pics) ? [...new Set(p.pics.filter(Boolean))] : [];
  const note = document.createElement('div');
  note.className = 'st-meta';
  note.textContent = pics.length ? '可能刷新 · 非必刷' : '该点暂无参考图';
  stepTipEl.append(note);
  for (const src of pics.slice(0, 2)) {
    const img = document.createElement('img');
    img.alt = p.t;
    img.decoding = 'async';
    img.onload = img.onerror = e => {
      if (!stepTipEl.contains(img)) return;
      if (e.type === 'error') {
        img.remove();
        if (!stepTipEl.querySelector('img')) note.textContent = '参考图暂时无法加载';
      }
      stepTipFit();
      stepTipPlace(null);
    };
    img.src = src;
    stepTipEl.append(img);
  }
  stepTipEl.hidden = false;
  stepTipFit();
  stepTipPlace(ev);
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
  // 换了悬停目标：记下这张卡代表哪些任务（避让只躲它们自己的线），
  // 并清掉上一次的位置记忆 —— 同一目标内移动鼠标走 onMove 的 stepTipPlace(ev)，
  // 不会重进这里，滞回奖励才留得住。
  lastTipTids = new Set(byTask.keys());
  lastTipPos = null;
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
      // 楼层放在类型之后：玩家先认「这是什么目标」，再确认「去哪一层」。
      // 多层图上这条尤其要紧（1 层的圈和 2 层的圈画在不同底图上，认错就白跑一趟）。
      const fl = formatStepFloor(p.f);
      if (fl) meta.push(fl);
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
    const vz = (window.TarkovState && window.TarkovState.map && window.TarkovState.map.view)
      ? window.TarkovState.map.view.z : view.z;
    const ru = HOVER_PX * per / Math.max(vz, 0.0001) / poiW;
    const rv = HOVER_PX * per / Math.max(vz, 0.0001) / poiH;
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
    if (ev.target?.__doll && ev.target.isConnected) {
      clearTimeout(hideTimer);
      if (stepHoverSig) {
        stepHoverSig = '';
        hoverTasks = [];
        refreshLight();
      }
      showDollTip(ev.target, ev);
      return;
    }
    hideDollTip();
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
  function resetTip() {
    lastEv = null;
    hideDollTip();
    stepHoverSig = '';
    hoverTasks = [];
    refreshLight();
    stepTipEl.hidden = true;
  }
  document.addEventListener('pointerleave', resetTip);
  window.addEventListener('blur', resetTip);
  document.addEventListener('wheel', () => { lastEv = null; hideDollTip(); }, {passive: true});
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

// ===== 健身房自动点击（模拟鼠标） =====
(function () {
  const leadEl = document.querySelector('#gymLead');
  const startBtn = document.querySelector('#gymStart');
  const stopBtn = document.querySelector('#gymStop');
  const statusEl = document.querySelector('#gymStatus');
  if (!startBtn || !stopBtn || !statusEl) return;
  let timer = null;

  function render(state) {
    if (!state) return;
    if (leadEl && document.activeElement !== leadEl && typeof state.leadMs === 'number') {
      leadEl.value = String(state.leadMs);
    }
    statusEl.textContent = state.message || (state.running ? '等待中…' : '未启动');
    startBtn.disabled = !!state.running;
    stopBtn.disabled = !state.running;
    if (state.running && !timer) {
      timer = setInterval(load, 1500);
    } else if (!state.running && timer) {
      clearInterval(timer);
      timer = null;
    }
  }

  async function load() {
    try {
      const res = await fetch('gym/status', {cache: 'no-store'});
      if (res.ok) render(await res.json());
    } catch (e) {}
  }

  startBtn.onclick = async () => {
    const raw = leadEl ? Number(leadEl.value) : 15;
    const leadMs = Number.isFinite(raw) ? Math.max(0, Math.min(500, Math.round(raw))) : 15;
    if (leadEl) leadEl.value = String(leadMs);
    try {
      const res = await fetch('gym/start', {
        method: 'POST',
        headers: {'Content-Type': 'application/json'},
        body: JSON.stringify({leadMs, dump: false}),
      });
      const data = await res.json();
      if (data && data.state) render(data.state);
      if (data && data.message) statusEl.textContent = data.message;
    } catch (e) {
      statusEl.textContent = '启动请求失败';
    }
  };

  stopBtn.onclick = async () => {
    try {
      const res = await fetch('gym/stop', {method: 'POST'});
      const data = await res.json();
      if (data && data.state) render(data.state);
    } catch (e) {
      statusEl.textContent = '停止请求失败';
    }
  };

  if (!MINI_MODE) load();
})();
