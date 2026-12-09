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
