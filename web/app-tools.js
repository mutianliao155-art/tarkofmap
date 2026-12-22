// ===== 侧栏运维工具域独立脚本：自动截图 / 截图清理 / 数据更新 / 一键诊断 =====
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
const scPurgeBtn = document.querySelector('#scPurgeTrash');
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
  if (scPurgeBtn) {
    scPurgeBtn.disabled = !(s.stagedCount > 0);
    scPurgeBtn.textContent = s.stagedCount > 0 ? ('清空暂存区 (' + s.stagedCount + ')') : '清空暂存区';
  }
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
  if (s.stagedCount) bits.push('暂存区 ' + s.stagedCount + ' 张' + (s.stagedBytes ? ' / ' + fmtBytes(s.stagedBytes) : ''));
  if (s.deleted) bits.push('已彻底删 ' + s.deleted + ' 张 / ' + fmtBytes(s.freed));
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
if (scPurgeBtn) {
  scPurgeBtn.onclick = async () => {
    try {
      const r = await fetch('shotclean/purge-trash', {method: 'POST'});
      if (!r.ok) {
        scNoteSet('清空暂存区失败：HTTP ' + r.status);
        return;
      }
      const d = await r.json();
      scNoteSet(scRunNote(d), 12000);
      scPaint(d);
    } catch (e) {
      scNoteSet('清空暂存区失败：' + e);
    }
  };
}
// scRunNote 把一次清理的结果说成人话。删不动时必须给出下一步动作——
// 以前这里对 deleted:0 一律回「没有可删的」，把 HIPS 拦截或收进暂存区伪装成了「本来就没东西删」。
function scRunNote(d) {
  if (d.blocked && d.pendingCount) {
    return '删不动 ' + d.pendingCount + ' 张（' + fmtBytes(d.pendingBytes) + '）：安全软件拦住了本程序的删除操作。' +
           '已生成 ' + d.pendingBat + '，双击运行一次即可清掉。';
  }
  if (d.last) {
    const extra = d.stagedCount ? ('（暂存区现有 ' + d.stagedCount + ' 张' + (d.stagedBytes ? ' / ' + fmtBytes(d.stagedBytes) : '') + '）') : '';
    return d.last + extra;
  }
  if (d.deleted) return '已彻底删 ' + d.deleted + ' 张，释放 ' + fmtBytes(d.freed);
  return '没有可清理的（自动截图未超过保留张数）';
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
