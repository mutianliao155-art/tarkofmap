// ===== 任务域独立脚本（清单 09）：任务面板/集合/同步/总览/剧情/日志同步 =====
const tasksBox = document.querySelector('#tasks');
const taskList = document.querySelector('#tasklist');
const questsSvg = document.querySelector('#quests');
const questPins = document.querySelector('#questPins');
const TASK_COLORS = ['#63e6be','#ffd166','#ff8fab','#74c0fc','#c0eb75','#ffa94d','#e599f7','#66d9e8','#f783ac','#b197fc'];
let allTasks = [], selectedTasks = new Set(), doneTasks = new Set(), expandedTasks = new Set(),
    taskIndex = new Map(), prereqNames = new Map(), taskSecOpen = {ready: false, locked: false, done: false},
    tasksReady = false, taskSig = '', saveTimer, saveRetryTimer = 0, savingNow = false;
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
// taskSync() 取（必要时新建）任务进度的同步状态。清单 04 起多了三个东西：
//   version  —— 已确认落盘的版本号，随每次保存/轮询带回，发包时当 baseVersion；
//   resave   —— 「上一次 POST 还没回来，玩家又改了」：请求结束后立刻再存一轮，
//               **绝不并发发第二个 POST**（乱序返回会用旧包盖掉新包）；
//   saveError —— 上次保存失败的提示语，成功落盘后清空。
// baseIds/baseDone/baseStory/baseStoryDone 依旧是「最后一次与服务端对齐时的集合」，
// 也是按任务增量 delta 的基准。
function taskSync() {
  return applyTaskState._sync || (applyTaskState._sync = {
    dirty: false, version: 0, resave: false, saveError: '',
    baseIds: new Set(), baseDone: new Set(), baseStory: new Set(), baseStoryDone: new Set()});
}
// taskSetDiff(before, now) 返回「now 里有、before 里没有」的 id 数组（增量里的 add*）。
// JSON 里 id 是死数据，不用考虑顺序。
function taskSetDiff(now, before) {
  const out = [];
  for (const id of now) if (!before.has(id)) out.push(id);
  return out;
}
// taskDeltaOf() 按四个基准集合算出这一轮的按任务增量。服务端拿到它只动这几个 id，
// 不会把「防抖窗口里被日志同步 / 截图同步 / 手机端写进去的任务」整份盖掉。
function taskDeltaOf(sync) {
  return {
    addIds: taskSetDiff(selectedTasks, sync.baseIds),
    removeIds: taskSetDiff(sync.baseIds, selectedTasks),
    addDone: taskSetDiff(doneTasks, sync.baseDone),
    removeDone: taskSetDiff(sync.baseDone, doneTasks),
    addStory: taskSetDiff(storyActive, sync.baseStory),
    removeStory: taskSetDiff(sync.baseStory, storyActive),
    addStoryDone: taskSetDiff(storyDone, sync.baseStoryDone),
    removeStoryDone: taskSetDiff(sync.baseStoryDone, storyDone),
  };
}
// taskApplyServerState(d) 把服务端回包（GET /tasks-selected、POST 回包的权威状态段）
// 套成本地集合，并刷新基准与版本号。**不**画界面，调用方决定要不要 renderTasks。
// 回包对空集合走 omitempty，可能不带 story/storyDone —— 缺字段按空集合算
// （与 GET 的语义一致：那一段本来就是空）。
function taskApplyServerState(d) {
  const sync = taskSync();
  selectedTasks = new Set((d && d.ids) || []);
  doneTasks = new Set((d && d.done) || []);
  storyActive = new Set((d && d.story) || []);
  storyDone = new Set((d && d.storyDone) || []);
  for (const id of doneTasks) selectedTasks.delete(id);
  sync.baseIds = new Set(selectedTasks);
  sync.baseDone = new Set(doneTasks);
  sync.baseStory = new Set(storyActive);
  sync.baseStoryDone = new Set(storyDone);
  if (d && typeof d.version === 'number') sync.version = d.version;
  taskStateReady = true;
}
// taskSaveFailed() 保存失败的可见提示：写在 #logstate 那一行（flashLog），
// 不弹窗、不打断操作。8 秒够看清，重试成功后会被「已保存」的提示覆盖掉。
function taskSaveFailed(msg) {
  const sync = taskSync();
  sync.saveError = msg || '任务进度保存失败';
  flashLog('⚠️ ' + sync.saveError + '，正在重试…', 8000);
}
// 保存失败后的退避重试间隔（毫秒）。只重试、不并发：一轮回来才排下一轮。
const TASK_SAVE_RETRY_MS = 2000;
function persistTasks() {
  if (MINI_MODE) return;
  // P0-7：首屏 /tasks-selected 还没回来（或回来了但不是 2xx）时，selectedTasks / doneTasks
  // 还是**空集合**。这时候发 POST 等于拿空集合覆盖磁盘上的进度 —— 用户攒了几百个勾选，
  // 开页面点一下别的按钮就全没了。进度没就绪就一个字节都不许写。
  // 回滚：删掉这一行（外面那处 + 定时器里那处）即可恢复旧行为。
  if (!taskStateReady) return;
  // 本地有未落盘的勾选：打脏标记，并把「最后一次与服务端对齐时的集合」当三向合并的基准。
  // 晚到的任务轮询靠它认出「哪几项是玩家本地撤掉的、哪几项是本地新加的」，不再整份覆盖。
  const sync = taskSync();
  sync.dirty = true;
  clearTimeout(saveTimer);
  saveTimer = setTimeout(flushTaskSave, 150);
}
// flushTaskSave 是保存队列的**唯一**发包口。严格串行：同一个时刻最多一个 POST 在飞。
//
// 上一次还没回来时（savingNow）绝不并发发第二个：只置 sync.resave，等当前这一轮
// 的 then/catch 收尾时立刻补发。乱序返回是「旧包盖新包」的根因，不可能靠比较回包修。
function flushTaskSave() {
  saveTimer = 0;
  // 定时器 150ms 内 / 重试等待期间也可能被别的路径关掉就绪状态，发之前再看一眼。
  if (!taskStateReady) { savingNow = false; return; }
  if (savingNow) { taskSync().resave = true; return; }
  savingNow = true;
  const sync = taskSync();
  // 这一轮就要把玩家所有未落盘的改动发出去，所以「还欠一次保存」此刻清零；
  // 请求在途期间玩家再动，persistTasks / 下一个 flush 会把 resave 重新置上。
  sync.resave = false;
  // 手动排的那次退避重试作废：我们现在就在发。留着它会在本轮成功后再多发一个空包。
  if (saveRetryTimer) { clearTimeout(saveRetryTimer); saveRetryTimer = 0; }
  // 发包瞬间快照「这一次发出去的集合」。返回后靠它判断「返回期间玩家有没有又改」：
  // 有就保留本地集合、只把服务端权威结果当新基准（三向合并），没有就直接对齐。
  const sentIds = new Set(selectedTasks), sentDone = new Set(doneTasks);
  const sentStory = new Set(storyActive), sentStoryDone = new Set(storyDone);
  const delta = taskDeltaOf(sync);
  const payload = {
    // ids / done / story / storyDone 照旧全量带上：手机端与旧页面仍按整份语义读，
    // 服务端也只在没有冲突时才用它们（contract_check 第 4 条要求这里同时出现 ids 与 done）。
    ids: [...selectedTasks], done: [...doneTasks],
    story: [...storyActive], storyDone: [...storyDone],
    baseVersion: sync.version, delta,
  };
  fetch('tasks-selected', {method: 'POST', headers: {'Content-Type': 'application/json'},
    body: JSON.stringify(payload)})
    .then(r => {
      // 非 2xx 也走 catch：保存没成功，本地改动就还算「没落盘」，脏标记必须留着。
      if (!r.ok) throw new Error('HTTP ' + r.status);
      return r.json();
    })
    .then(res => {
      savingNow = false;
      // 服务端权威状态可能和发出去的不一样（别人并发写的、补前置加的、冲突合并的），
      // 一律以回包为准更新基准与版本号。回包不带 ids（老后端，没有权威状态字段）时
      // 退回用发出去的那份，并把它自己补前置的结果并进去 —— 老后端只回 added，
      // 不并进来下一次保存就会把那些完成又写回 ids。
      let authoritative;
      if (res && Array.isArray(res.ids)) {
        authoritative = res;
      } else {
        authoritative = {ids: [...sentIds], done: [...sentDone],
          story: [...sentStory], storyDone: [...sentStoryDone],
          version: typeof (res && res.version) === 'number' ? res.version : sync.version};
        for (const id of (res && res.added) || []) {
          authoritative.done.push(id);
          authoritative.ids = authoritative.ids.filter(x => x !== id);
        }
      }
      const pendingMore = Boolean(sync.resave || saveTimer);
      if (!pendingMore) {
        // 返回期间玩家没再动：直接对齐本地与基准，脏标记与失败提示一起清掉。
        // 回包里的 ids/done 已经是「补完前置链、做完冲突合并」的权威结果，
        // 所以这里不需要再并一次 res.added（并了也会被下一次整份替换盖掉）。
        taskApplyServerState(authoritative);
        sync.dirty = false;
        sync.resave = false;
        sync.saveError = '';
        // 指纹同步刷成刚落盘这一份：否则下一拍轮询会以为「服务端变了」又整份套一遍。
        lastStateSig = stateSigOf(authoritative);
        taskSig = '';
        renderTasks();
        // merged / added 说明落盘的东西和界面上看到的不一样（别人补的完成、冲突合并的
        // 结果、前置链补出来的），点位层也要跟着变。
        if ((res && res.merged) || (res && res.added && res.added.length)) {
          try { refreshPoiLayers(); } catch (_) {}
        }
        routeTickSoon();
        syncTarkovState();
        return;
      }
      // 返回期间玩家又点了新勾选：本地改动一个都不能丢，所以**不**用回包覆盖本地集合；
      // 只拿回包的权威状态当新基准（这样下一轮的 delta 只含玩家真正的新改动），
      // 版本号跟着走，脏标记保持为真。
      sync.resave = false;
      sync.baseIds = new Set((authoritative.ids) || []);
      sync.baseDone = new Set((authoritative.done) || []);
      sync.baseStory = new Set((authoritative.story) || []);
      sync.baseStoryDone = new Set((authoritative.storyDone) || []);
      if (typeof authoritative.version === 'number') sync.version = authoritative.version;
      sync.saveError = '';
      // 这里不能用回包整份替换本地集合（那会丢掉玩家刚点的），但服务端补出来的完成必须
      // 并进来 —— 否则界面上还挂着已完成的任务，下一轮 delta 又会把它写回 ids。
      applyServerPrereqs(res);
      // 下一轮保存要基于「这一份基准 + 本地新改动」算增量，所以指纹也得对齐，
      // 否则这一拍轮询会把 pending 状态误判成「服务端变了」。
      lastStateSig = stateSigOf(authoritative);
      if ((res && res.merged) || (res && res.added && res.added.length)) {
        try { refreshPoiLayers(); } catch (_) {}
      }
      // 立刻排下一轮串行保存：它基于刚更新的 base* 算出「玩家最后那几下」的增量。
      clearTimeout(saveTimer);
      saveTimer = setTimeout(flushTaskSave, 150);
      syncTarkovState();
    })
    .catch(e => {
      savingNow = false;
      // 本地改动绝不丢：脏标记留着、resave 也留着（回归后一次把两轮改动都发出去）。
      sync.dirty = true;
      taskSaveFailed('任务进度保存失败' + (e && e.message ? '（' + e.message + '）' : ''));
      // 退避重试：只排一轮，且不并发 —— 重试也走 flushTaskSave 这条唯一出口。
      // resave 一并置上：重试那一轮要把「这期间玩家所有未落盘的改动」都发出去。
      sync.resave = true;
      if (!saveRetryTimer) {
        saveRetryTimer = setTimeout(() => { saveRetryTimer = 0; flushTaskSave(); }, TASK_SAVE_RETRY_MS);
      }
      syncTarkovState();
    });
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
// stateSigOf 是轮询判「有没有变」的指纹。**必须覆盖 tasks-selected.json 里全部会被别人改的
// 字段**：只比 ids/done 的话，手机端推进剧情章节（story/storyDone）在这边看着就是「没变」，
// 每 3 秒读回来一次却永远不重画，主线页要手动刷新才动。空数组和缺字段都折成 ''，
// 因为后端回包对空集合走 `omitempty`，不会带这两个键。
// 版本号不进指纹：它每次保存都变，进了指纹就等于每 3 秒重画一次（见 pollTaskState 里
// 按 d.version 单独判新旧的那一段）。
function stateSigOf(d) {
  const list = v => ((v || []).slice().sort().join(','));
  return list(d && d.ids) + '|' + list(d && d.done) + '|' + list(d && d.story) + '|' + list(d && d.storyDone);
}
function applyTaskState(d) {
  const sync = taskSync();
  taskApplyServerState(d);
  // 整份套用服务端状态 = 本地和服务端已经对齐，脏标记与失败提示一起清零。
  sync.dirty = false;
  sync.resave = false;
  sync.saveError = '';
  taskSig = '';
  renderTasks();
  // 截图自动同步、手机端改的进度都从这里进来：点位层也要跟着撤掉已完成的任务。
  // 万一点位层还没就绪（数据没加载、DOM 还没铺完），这里失败也不能影响任务列表刷新。
  try { refreshPoiLayers(); } catch (_) {}
  syncTarkovState();
}
function pollTaskState() {
  // saveRetryTimer 也挡：保存失败正排着重试时本地有未落盘的改动，读回来的旧状态
  // 一旦整份套上就等于把它们丢了。
  if (statePollBusy || savingNow || saveTimer || saveRetryTimer) return;
  statePollBusy = true;
  const sync = taskSync();
  fetchT('tasks-selected', {cache: 'no-store'}, 8000)
    .then(r => r.ok ? r.json() : null)
    .then(d => {
      statePollBusy = false;
      if (!d) return;
      // 晚到的轮询：请求发出时版本还小，回来时本地已经存过更新的版本（或者别的写者
      // 刚推过），直接用会把玩家刚勾的撤回去。版本更旧就整份忽略。
      if (typeof d.version === 'number' && d.version < sync.version) return;
      const sig = stateSigOf(d);
      // 请求在途期间玩家可能又勾了任务（persistTasks 排着定时器）：这时候直接 applyTaskState
      // 会把本地集合整份盖掉，刚勾的 B 静默丢失。先看有没有待保存的本地修改。
      const pending = Boolean(saveTimer || savingNow || sync.dirty);
      if (sig === lastStateSig && !pending) return;
      if (!pending) {
        lastStateSig = sig;
        applyTaskState(d);
        return;
      }
      // 三向合并：以服务端最新列表为底，剔除「基准里有、本地已移除」的（撤销意图），
      // 再并进本地当前集合（未保存的勾选），所以晚到的 {ids:[A]} 吃不掉本地的 B，
      // 后台完成的 C 又能并进 doneTasks，下一次保存同时带上 B 与 C。
      const merge = (serverList, base, local) => {
        const out = new Set();
        for (const id of (serverList || [])) out.add(id);
        for (const id of base) if (!local.has(id)) out.delete(id);
        for (const id of local) out.add(id);
        return out;
      };
      selectedTasks = merge(d && d.ids, sync.baseIds, selectedTasks);
      doneTasks = merge(d && d.done, sync.baseDone, doneTasks);
      storyActive = merge(d && d.story, sync.baseStory, storyActive);
      storyDone = merge(d && d.storyDone, sync.baseStoryDone, storyDone);
      // 已完成的不能同时挂在进行中（服务端保存时也是这么规整的）。
      for (const id of doneTasks) selectedTasks.delete(id);
      sync.baseIds = new Set((d && d.ids) || []);
      sync.baseDone = new Set((d && d.done) || []);
      sync.baseStory = new Set((d && d.story) || []);
      sync.baseStoryDone = new Set((d && d.storyDone) || []);
      // 版本号跟到服务端这一份：下一轮保存的 baseVersion 才是「我基于哪个版本改的」，
      // 否则每存一次都会被判成冲突合并。
      if (typeof d.version === 'number') sync.version = d.version;
      lastStateSig = sig;
      taskStateReady = true;
      taskSig = '';
      renderTasks();
      try { refreshPoiLayers(); } catch (_) {}
      syncTarkovState();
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
// mini 模式也要轮询任务状态：主程序勾选/完成任务或自动同步后，小地图的任务点与 POI 层必须跟着刷新，
// 否则必须重开小地图才会同步。pollTaskState 只读不写，sig 没变就直接跳过，开销很小。
setInterval(pollTaskState, 3000);
// 任务日志同步：交完任务 / 任务失败会写进游戏日志（output_*.log 里的
// "<模板id> successMessageText <商人id>" 那行），后端解出来后这里轮询一遍，
// 自动把进度勾上，不用再截图 OCR。日志里认不出的任务 id 只报不改，交给截图那边。
let questSyncBusy = false, questSeenSig = '';
function pollQuestEvents() {
  // mini 模式不碰 quest-events：apply=1 是写操作（写 tasks-selected.json），只能有一个作者。
  if (MINI_MODE) return;
  // 与 pollTaskState 对齐：本地勾选正在存盘（savingNow / saveTimer 挂着）时不要读 apply=1，
  // 否则日志同步的落盘和手动勾选会互相覆盖 —— 表现为「刚勾的又被取消」。
  if (questSyncBusy || savingNow || saveTimer || saveRetryTimer || document.hidden) return;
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
// 小地图不挂这条定时器：pollQuestEvents 第一行就 return，挂着只是每 3 秒白醒一次。
if (!MINI_MODE) setInterval(pollQuestEvents, 3000);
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
// 战局状态那行文字挂在 #side 里；小地图没有这条，别每秒空跑一遍 renderLogState。
if (logStateEl && !MINI_MODE) setInterval(() => { if (!document.hidden) renderLogState(); }, 1000);
