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
function commitTasks() {
  taskSig = '';
  persistTasks();
  renderTasks();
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
function taskRow(task) {
  const status = taskStatus(task);
  const row = document.createElement('div');
  row.className = 'trow ' + status;
  const box = document.createElement('input');
  box.type = 'checkbox';
  box.checked = selectedTasks.has(task.id);
  box.title = '勾选 = 进行中，地图上用彩色框和编号标出来';
  box.onchange = () => {
    if (box.checked) selectedTasks.add(task.id); else selectedTasks.delete(task.id);
    commitTasks();
  };
  const info = document.createElement('div');
  info.className = 'tinfo';
  const head = document.createElement('div');
  head.className = 'thead';
  const name = document.createElement('span');
  name.className = 'tname';
  name.textContent = task.name;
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
    line.className = 'tdesc' + (o.zones.some(z => z.image === floorImage) ? '' : ' off');
    line.textContent = o.desc + (o.zones.some(z => z.image === floorImage) ? '' : '（其他楼层）');
    info.append(line);
  }
  const acts = document.createElement('div');
  acts.className = 'tacts';
  if (status !== 'done') {
    const pending = pre.filter(p => !doneTasks.has(p.id)).length;
    acts.append(taskButton('go', pending ? '进行（补 ' + pending + ' 个前置）' : '进行', '把这局要做的任务设为进行中；会先把没完成的前置任务自动标为完成',
      () => {
        finishPrereqs(task);
        selectedTasks.add(task.id);
        commitTasks();
      }));
    acts.append(taskButton('fin', '完成', '标记已完成，解锁后续任务', () => {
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
function taskSection(title, tasks, open) {
  const box = document.createElement('details');
  box.className = 'tsec';
  if (open) box.open = true;
  const sum = document.createElement('summary');
  sum.textContent = title;
  box.append(sum);
  for (const t of tasks) box.append(taskRow(t));
  return box;
}
function renderTaskList() {
  const sig = mapID + '|' + floorImage + '|' + allTasks.length + '|' + doneTasks.size + '|' + selectedTasks.size + '|' + expandedTasks.size;
  if (sig === taskSig) return;
  taskSig = sig;
  indexTasks();
  const items = mapID ? mapTaskList() : [];
  tasksBox.hidden = !items.length;
  taskList.textContent = '';
  updateTaskMeta();
  const open = [], locked = [], finished = [];
  for (const task of items) {
    const status = taskStatus(task);
    if (status === 'done') finished.push(task);
    else if (status === 'locked') locked.push(task);
    else open.push(task);
  }
  open.sort((a, b) => (taskStatus(b) === 'active') - (taskStatus(a) === 'active'));
  for (const task of open) taskList.append(taskRow(task));
  if (locked.length) taskList.append(taskSection('未解锁 · 先完成前置才会出现在上面 (' + locked.length + ')', locked, false));
  if (finished.length) taskList.append(taskSection('已完成 (' + finished.length + ')', finished, false));
}
