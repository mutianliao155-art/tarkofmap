/* ===== 物品库：4993 件物品的跳蚤价、每格价值、商人报价、兑换、制造、藏身处产出 =====
   数据来自 items.json（由 tools/convert-yx-items.py 转出），图标走 /item-icons/。
   这块单独一个文件，不改 app.js 那 3600 行。 */
(() => {
  const el = document.querySelector('#itemover');
  if (!el) return;
  const statEl = document.querySelector('#io-stat');
  const searchEl = document.querySelector('#io-search');
  const catEl = document.querySelector('#io-cat');
  const sortEl = document.querySelector('#io-sort');
  const pveEl = document.querySelector('#io-pve');
  const listEl = document.querySelector('#io-list');
  const detailEl = document.querySelector('#io-detail');
  const btn = document.querySelector('#itembtn');

  const PAGE = 60;
  // 搜索防抖：49xx 件物品每敲一个键就整份 compute 一次，中文输入法组词期间更是一串 input。
  // 150ms 内只算最后一次；compositionend 立刻算一次（组词过程中不查）。
  const SEARCH_DEBOUNCE = 150;
  // 名称排序统一走同一个 Collator：Intl.Collator 构造一次比每次 localeCompare 建实例便宜得多。
  const zhCollator = new Intl.Collator('zh-CN');
  let data = null, loading = null, visible = false;
  let rows = [], shown = 0, cur = '';
  let searchT = 0, imeOn = false, lastQuery = null;
  const barterIdx = new Map(), craftIdx = new Map();
  // needs：物品 id → 需求画像（来自 /item-needs，启动时程序已经在后台建好索引）。
  let needs = null, needsLoading = null;

const num = n => (n === 0 || n == null) ? '—' : Number(n).toLocaleString('zh-CN');
  const mode = () => (pveEl.checked ? 'pve' : 'pv');
  const pvOf = it => it[mode()] || it.pv || it.pve || {};
  const priceOf = it => { const p = pvOf(it); return p.f || p.av || p.b || 0; };
  const slotArea = it => { const m = /(\d+)\s*x\s*(\d+)/i.exec(it.sl || ''); return m ? (+m[1]) * (+m[2]) : 0; };
  const perSlot = it => {
    const a = slotArea(it), p = priceOf(it);
    if (a > 0 && p > 0) return Math.round(p / a);
    return pvOf(it).sv || 0;
  };
  const bestSell = it => {
    const s = pvOf(it).sell || [];
    return s.length ? Math.max.apply(null, s.map(x => x.p || 0)) : 0;
  };
  const iconOf = id => (data && data.items[id] && data.items[id].ic) ? '/item-icons/' + data.items[id].ic : '';
  // -------- 需求画像 --------
  // 一边整理背包一边看「这东西还有没有人要」：任务要不要、能不能换/造、是不是材料。
  // 索引是贪心的：某个物品一旦有精确的任务引用（items.json 的 q），就不再叠加模糊匹配，
  // 所以这里只管展示，不再二次判断。
  function needOf(id) { return (needs && needs[id]) || null; }
  function needScore(id) {
    const n = needOf(id);
    if (!n) return 0;
    return (n.task ? n.task.length * 2 : 0) + (n.barter ? n.barter.length : 0) +
      (n.craft ? n.craft.length : 0) + (n.usedIn ? n.usedIn.length : 0);
  }
  // keepScore：「交完任务也别扔」——任务要、藏身处也要，交完就扔等于白捡。
  // 只按藏身处要的总件数排，件数多的（电线 124 件）排最前。
  // 注意：/item-needs 回来的 hideout 是**字符串数组**（"武器架 2 级 ×10"），
  // 只有 /task-needs 那份才是 {设施:[{st,lv,qty}]}。这里只管前者，别混。
  function houseQty(id) {
    const n = needOf(id);
    let q = 0;
    for (const line of (n && n.hideout) || []) {
      const m = /×\s*(\d+)/.exec(line);
      if (m) q += +m[1];
    }
    return q;
  }
  function keepScore(id) {
    const n = needOf(id);
    if (!n || !n.houseTask || !n.houseTask.length) return -1;
    return houseQty(id);
  }
  function houseTaskOf(id) {
    const n = needOf(id);
    return (n && n.houseTask) || null;
  }

  function loadNeeds() {
    if (needs) return Promise.resolve(needs);
    if (needsLoading) return needsLoading;
    needsLoading = fetch('item-needs', {cache: 'no-store'}).then(r => {
      if (!r.ok) throw new Error('HTTP ' + r.status);
      return r.json();
    }).then(d => {
      const map = Object.create(null);
      (d.items || []).forEach(x => { map[x.id] = x; });
      needs = map;
      return needs;
    }).catch(() => { needs = Object.create(null); return needs; });
    return needsLoading;
  }

  function node(tag, cls, text) {
    const n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text != null) n.textContent = text;
    return n;
  }

  // -------- 数据 --------
  function load() {
    if (data) return Promise.resolve(data);
    if (loading) return loading;
    statEl.textContent = '读取物品库…';
    loading = fetch('items.json', {cache: 'no-store'}).then(r => {
      if (!r.ok) throw new Error('HTTP ' + r.status);
      return r.json();
    }).then(d => {
      data = d;
      (d.barters || []).forEach(b => {
        if (!barterIdx.has(b.r)) barterIdx.set(b.r, []);
        barterIdx.get(b.r).push(b);
      });
      (d.crafts || []).forEach(c => {
        if (!craftIdx.has(c.r)) craftIdx.set(c.r, []);
        craftIdx.get(c.r).push(c);
      });
      catEl.textContent = '';
      catEl.add(new Option('所有分类', ''));
      (d.cats || []).forEach(c => catEl.add(new Option(c, c)));
      return d;
    }).catch(e => {
      loading = null;
      statEl.textContent = '物品库读取失败：' + e.message;
      throw e;
    });
    return loading;
  }

  // -------- 列表 --------
  function compute() {
    if (!data) return;
    const q = searchEl.value.trim().toLowerCase();
    lastQuery = searchEl.value.trim();
    const cat = catEl.value, sort = sortEl.value;
    const out = [];
    // 排序前一次性把比较要用的数算好：排序比较器会被调用 O(n log n) 次（约 6 万次），
    // 每次进去跑一遍 slotArea 的正则和 keepScore 的藏身处遍历，等于把 4993 件物品算几十遍。
    const metrics = new Map();
    for (const id in data.items) {
      const it = data.items[id];
      if (cat && it.c !== cat) continue;
      if (q) {
        const hay = ((it.n || '') + ' ' + (it.e || '') + ' ' + (it.s || '')).toLowerCase();
        if (hay.indexOf(q) < 0) continue;
      }
      metrics.set(id, {
        price: priceOf(it),
        ps: perSlot(it),
        sell: bestSell(it),
        weight: it.w || 0,
        need: needScore(id),
        keep: keepScore(id),
        name: String(it.n || '')
      });
      out.push([id, it]);
    }
    const m = id => metrics.get(id);
    const cmp = {
      flea: (a, b) => m(b[0]).price - m(a[0]).price,
      slot: (a, b) => m(b[0]).ps - m(a[0]).ps,
      sell: (a, b) => m(b[0]).sell - m(a[0]).sell,
      weight: (a, b) => m(a[0]).weight - m(b[0]).weight,
      need: (a, b) => m(b[0]).need - m(a[0]).need,
      keep: (a, b) => m(b[0]).keep - m(a[0]).keep,
      name: (a, b) => zhCollator.compare(m(a[0]).name, m(b[0]).name)
    }[sort] || ((a, b) => m(b[0]).price - m(a[0]).price);
    out.sort(cmp);
    rows = out;
    shown = 0;
    listEl.textContent = '';
    appendRows();
    statEl.textContent = out.length + ' / ' + Object.keys(data.items).length + ' 件 · ' +
      (mode() === 'pve' ? 'PVE' : 'PVP') + ' 价格 · ' + (data.updated || '');
  }

  function rowOf(id, it) {
    const row = node('div', 'io-row' + (id === cur ? ' on' : ''));
    row.dataset.id = id;
    row.setAttribute('role', 'listitem');
    if (it.ic) {
      const img = node('img');
      img.src = '/item-icons/' + it.ic;
      img.alt = '';
      img.loading = 'lazy';
      row.append(img);
    }
    const txt = node('div', 'io-txt');
    txt.append(node('div', 'io-name', it.n || id));
    const bits = [it.c || ''];
    if (it.w) bits.push(it.w + ' kg');
    if (it.sl) bits.push(it.sl);
    txt.append(node('div', 'io-sub', bits.filter(Boolean).join(' · ')));
    row.append(txt);
    const price = priceOf(it);
    const numEl = node('div', 'io-num', price ? num(price) + ' ₽' : '无价');
    const ps = perSlot(it);
    numEl.append(node('small', '', ps ? '每格 ' + num(ps) : (slotArea(it) ? '' : '不可堆')));
    const need = needOf(id);
    if (need) {
      const tasks = (need.task || []).length;
      numEl.append(node('small', 'io-need', tasks ? '要 ' + tasks + ' 个任务' : '还有用'));
    }
    const keepQty = keepScore(id);
    if (keepQty > 0) {
      const tag = node('small', 'io-keep', '别扔 · 藏身处还要 ' + keepQty + '');
      tag.title = (houseTaskOf(id) || []).join('\n');
      numEl.append(tag);
    }
    row.append(numEl);
    // 行级监听器一律不挂：滚动加载到上万行时，每行 3 个监听器就是几万个常驻闭包。
    // 点击 / 悬停统一走 #io-list 上的事件委托（见文件末尾），靠 data-id + closest 找回是哪一件。
    return row;
  }

  // -------- 悬停小卡 --------
  // 只说「用什么换/造 + 成本」，完整明细还是点进详情看。
  // 数据全都已经索引好了（barterIdx / craftIdx），hover 不发请求。
  const hoverEl = document.querySelector('#io-hover');
  let hoverT = 0;
  // 事件委托时要知道「当前悬停的是哪一行」：mouseover 会在子元素之间连续触发，
  // 不记住上一行就会给同一行反复重画悬浮卡。
  let hoverRowEl = null;

  function hideHover() {
    clearTimeout(hoverT);
    hoverRowEl = null;
    if (hoverEl) hoverEl.hidden = true;
  }

  function hoverRow(box, left, right, cls) {
    const r = node('div', 'io-hv-row' + (cls ? ' ' + cls : ''));
    r.append(node('span', 'l', left));
    if (right != null) r.append(node('span', 'r', right));
    box.append(r);
  }

  function showHover(id, it, row) {
    if (!hoverEl || visible === false) return;
    const bar = barterIdx.get(id) || [];
    const cr = craftIdx.get(id) || [];
    const need = needOf(id);
    const hide = data && data.hideout && data.hideout[id];
    const needTask = (need && need.task) || [];
    const keepQty = keepScore(id);
    if (!bar.length && !cr.length && !needTask.length && !(hide && hide.src && hide.src.length) && !(keepQty > 0)) {
      hideHover();
      return;
    }
    clearTimeout(hoverT);
    const box = document.createDocumentFragment();
    const title = node('div', 'io-hv-sec');

    if (bar.length) {
      const h = node('div', 'io-hv-sec');
      h.append(node('h6', '', '兑换 · ' + bar.length + ' 条配方'));
      bar.slice(0, 3).forEach(b => {
        const mats = (b.m || []).map(m => m.n + ' ×' + m.c).join(' + ');
        hoverRow(h, (b.t || '商人') + '：' + (mats || '—'), b.cost ? num(b.cost) + ' ₽' : '');
      });
      if (bar.length > 3) h.append(node('div', 'io-hv-more', '还有 ' + (bar.length - 3) + ' 条，点开看'));
      title.append(h);
    }

    if (cr.length) {
      const h = node('div', 'io-hv-sec');
      h.append(node('h6', '', '制造 · ' + cr.length + ' 条配方'));
      cr.slice(0, 3).forEach(c => {
        const mats = (c.m || []).map(m => m.n + ' ×' + m.c).join(' + ');
        hoverRow(h, (c.st || '工作站') + (c.lv ? ' ' + c.lv : '') + '：' + (mats || '—'),
          c.cost ? num(c.cost) + ' ₽' : '');
      });
      if (cr.length > 3) h.append(node('div', 'io-hv-more', '还有 ' + (cr.length - 3) + ' 条，点开看'));
      title.append(h);
    }

    if (hide && hide.src && hide.src.length) {
      const h = node('div', 'io-hv-sec');
      h.append(node('h6', '', '藏身处产出 · 每小时 ' + num(hide.tot)));
      hide.src.slice(0, 3).forEach(x => hoverRow(h, x.st + ' ' + x.lv + ' 级', x.c + ' /时'));
      title.append(h);
    }

    if (needTask.length || keepQty > 0) {
      const h = node('div', 'io-hv-sec');
      h.append(node('h6', '', '还有用'));
      if (needTask.length) hoverRow(h, needTask.length + ' 个任务要这件', '');
      if (keepQty > 0) hoverRow(h, '交完任务也别扔（藏身处还要 ' + keepQty + '）', '');
      title.append(h);
    }

    box.append(title);
    hoverEl.textContent = '';
    hoverEl.append(box);
    hoverEl.hidden = false;

    // 贴着行右侧显示；右边放不下就翻到左边，上下夹回视口。
    const rect = row.getBoundingClientRect();
    const bw = hoverEl.offsetWidth, bh = hoverEl.offsetHeight;
    let left = rect.right + 10;
    if (left + bw > window.innerWidth - 8) left = Math.max(8, rect.left - bw - 10);
    let top = rect.top;
    if (top + bh > window.innerHeight - 8) top = Math.max(8, window.innerHeight - bh - 8);
    hoverEl.style.left = left + 'px';
    hoverEl.style.top = top + 'px';
  }

  function appendRows() {
    if (shown >= rows.length) return;
    const frag = document.createDocumentFragment();
    const end = Math.min(shown + PAGE, rows.length);
    for (let i = shown; i < end; i++) frag.append(rowOf(rows[i][0], rows[i][1]));
    shown = end;
    listEl.append(frag);
    if (shown < rows.length) {
      const more = node('button', 'io-more', '继续加载（还有 ' + (rows.length - shown) + ' 件）');
      more.type = 'button';
      more.onclick = () => { more.remove(); appendRows(); };
      listEl.append(more);
    }
  }

  function markOn() {
    listEl.querySelectorAll('.io-row.on').forEach(n => n.classList.remove('on'));
    const hit = listEl.querySelector('.io-row[data-id="' + cur + '"]');
    if (hit) { hit.classList.add('on'); hit.scrollIntoView({block: 'nearest'}); }
  }

  // -------- 详情 --------
  function sec(title, note) {
    const s = node('div', 'io-sec');
    const h = node('h5', '', title);
    if (note) h.append(node('span', '', note));
    s.append(h);
    return s;
  }

  function itemLine(idOrName, name, right, sub) {
    const line = node('div', 'io-line');
    const ico = iconOf(idOrName);
    if (ico) {
      const img = node('img');
      img.src = ico; img.alt = ''; img.loading = 'lazy';
      line.append(img);
    }
    const nm = node('span', '', name || idOrName || '');
    line.append(nm);
    if (sub) line.append(node('span', 'll', sub));
    if (right != null) line.append(node('span', 'price', right));
    return line;
  }

  function renderDetail(id) {
    const it = data.items[id];
    if (!it) return;
    detailEl.textContent = '';

    const head = node('div', 'io-head');
    if (it.ic) {
      const img = node('img');
      img.src = '/item-icons/' + it.ic; img.alt = '';
      head.append(img);
    }
    const info = node('div');
    info.append(node('div', 'io-title', it.n || id));
    if (it.e) info.append(node('div', 'io-en', it.e));
    const tags = node('div', 'io-tags');
    if (it.c) tags.append(node('span', 'io-tag cat', it.c));
    if (it.w) tags.append(node('span', 'io-tag', it.w + ' kg'));
    if (it.sl) tags.append(node('span', 'io-tag', it.sl + ' 格'));
    if (it.s && it.s !== it.n) tags.append(node('span', 'io-tag', it.s));
    if (tags.children.length) info.append(tags);
    head.append(info);
    detailEl.append(head);

    if (it.d) detailEl.append(node('p', 'io-desc', it.d));

    const p = pvOf(it);
    const grid = node('div', 'io-grid');
    const cells = [
      ['跳蚤最低', p.f], ['24h 均价', p.av], ['24h 最低', p.lo], ['24h 最高', p.hi],
      ['基础价', p.b], ['每格价值', perSlot(it)], ['挂单数', p.fc]
    ];
    cells.forEach(([label, val]) => {
      const c = node('div', 'io-cell');
      const shown = label === '挂单数' ? (val ? String(val) : '—') : (val ? num(val) + ' ₽' : '—');
      c.append(node('b', '', shown));
      c.append(node('span', '', label));
      grid.append(c);
    });
    const ps = sec('价格', mode() === 'pve' ? 'PVE 存档' : 'PVP 存档');
    ps.append(grid);
    detailEl.append(ps);

    const sell = (p.sell || []).slice().sort((a, b) => (b.p || 0) - (a.p || 0));
    if (sell.length) {
      const s = sec('商人收购', '卖给谁最划算');
      sell.forEach(x => s.append(itemLine('', x.t, num(x.p) + ' ₽')));
      detailEl.append(s);
    }

    const buy = (p.buy || []).slice().sort((a, b) => (a.p || 0) - (b.p || 0));
    if (buy.length) {
      const s = sec('商人出售', '买它要多少');
      buy.forEach(x => {
        const line = itemLine('', x.t, num(x.p) + ' ₽', x.ll || '');
        if (x.s) line.append(node('span', 'll', '库存 ' + x.s));
        s.append(line);
      });
      detailEl.append(s);
    }

    const bar = barterIdx.get(id) || [];
    if (bar.length) {
      const s = sec('兑换', '用材料换这件');
      bar.forEach(b => {
        const head = node('div', 'io-line');
        head.append(node('span', 'trader', b.t + (b.q > 1 ? ' ×' + b.q : '')));
        head.append(node('span', 'll', b.ll || ''));
        head.append(node('span', 'price', b.cost ? '成本 ' + num(b.cost) + ' ₽' : '成本未知'));
        s.append(head);
        (b.m || []).forEach(m => s.append(itemLine(m.i, m.n, num(m.u * m.c) + ' ₽', '×' + m.c)));
        if (b.sell && b.cost) {
          const profit = b.sell - b.cost;
          s.append(itemLine('', '卖回给商人（' + (profit >= 0 ? '+' : '') + num(profit) + '）', num(b.sell) + ' ₽'));
        }
      });
      detailEl.append(s);
    }

    const cr = craftIdx.get(id) || [];
    if (cr.length) {
      const s = sec('制造', '藏身处生产');
      cr.forEach(c => {
        const head = node('div', 'io-line');
        head.append(node('span', 'trader', (c.st || '工作站') + (c.q > 1 ? ' ×' + c.q : '')));
        head.append(node('span', 'll', (c.lv || '') + ' · ' + (c.tm || '')));
        head.append(node('span', 'price', c.cost ? '成本 ' + num(c.cost) + ' ₽' : '成本未知'));
        s.append(head);
        (c.m || []).forEach(m => s.append(itemLine(m.i, m.n, num(m.u * m.c) + ' ₽', '×' + m.c)));
        if (c.sell && c.cost) {
          const profit = c.sell - c.cost;
          s.append(itemLine('', '卖回给商人（' + (profit >= 0 ? '+' : '') + num(profit) + '）', num(c.sell) + ' ₽'));
        }
      });
      detailEl.append(s);
    }

    const hide = data.hideout && data.hideout[id];
    if (hide && hide.src && hide.src.length) {
      const s = sec('藏身处产出', '每小时合计 ' + hide.tot);
      hide.src.forEach(x => {
        const line = node('div', 'io-line');
        line.append(node('span', 'trader', x.st));
        line.append(node('span', 'll', '等级 ' + x.lv));
        line.append(node('span', 'price', x.c + ' /时'));
        s.append(line);
      });
      detailEl.append(s);
    }

    const need = needOf(id);
    if (need) {
      // 交完任务也别扔：任务和藏身处同时要的东西，先说这一条 —— 它比「还能换/造」更容易吃亏。
      const kq = keepScore(id);
      if (kq > 0) {
        const k = sec('交完任务也别扔', '藏身处还要 ' + kq + ' 件');
        (houseTaskOf(id) || []).forEach(x => k.append(itemLine('', x)));
        const hs = (need.hideout || []).slice();
        if (hs.length) k.append(node('div', 'io-note', '藏身处需求：' + hs.join('、')));
        detailEl.append(k);
      }
      const s = sec('还有没有用', '别扔错了');
      if (need.task && need.task.length) {
        s.append(node('div', 'io-note', '有 ' + need.task.length + ' 处任务点名要它（×N 是数量）'));
        need.task.forEach(x => s.append(itemLine('', x)));
      }
      if (need.barter && need.barter.length) {
        s.append(node('div', 'io-note', '能换到手 ' + need.barter.length + ' 种'));
        need.barter.forEach(x => s.append(itemLine('', x)));
      }
      if (need.craft && need.craft.length) {
        s.append(node('div', 'io-note', '藏身处能造'));
        need.craft.forEach(x => s.append(itemLine('', x)));
      }
      if (need.usedIn && need.usedIn.length) {
        s.append(node('div', 'io-note', '当材料用掉'));
        need.usedIn.forEach(x => s.append(itemLine('', x)));
      }
      detailEl.append(s);
    }

    if (!need && it.q && it.q.length) {
      const s = sec('需要它的任务', it.q.length + ' 个');
      it.q.forEach(x => {
        const line = node('div', 'io-line');
        line.append(node('span', '', x.n || x.t));
        if (x.o) line.append(node('span', 'll io-bad', '可选'));
        line.append(node('span', 'price', '×' + (x.c || 1)));
        s.append(line);
      });
      detailEl.append(s);
    }

    if (it.ct && it.ct.length) {
      const s = sec('可能刷在', it.ct.length + ' 种容器');
      s.append(node('div', 'io-note', it.ct.join('、')));
      detailEl.append(s);
    }
  }

  // -------- 藏身处等级 --------
  // 为什么要这一块：items.json 的 hideout 需求是逐级累加的，全量算出来是「全建满要多少」
  // （电线 124 件）。玩家通常只建到 2~3 级，那个数对他没意义 —— 他要「我这一级还差几件」。
  //
  // 语义（和后端 hideoutlevels.go 对齐）：一项都不填 = 不过滤，照旧全量；
  // 填了就只算「级 <= 已建」的需求，没列出来的设施当 0 级（还没盖）。
  let houseLevels = Object.create(null);   // {设施名: 等级}
  let houseStations = [];
  let houseFiltering = false;

  function houseSum() {
    const n = Object.keys(houseLevels).filter(k => houseLevels[k] > 0).length;
    if (!n) return '藏身处等级';
    return '藏身处等级 · 已填 ' + n;
  }

  function syncHouseSum() {
    const sum = document.querySelector('#io-house-sum');
    if (sum) sum.textContent = houseSum();
  }

  function renderHouseList() {
    const body = document.querySelector('#io-house-list');
    if (!body) return;
    body.textContent = '';
    for (const st of houseStations) {
      const row = node('label', 'io-house-row');
      const name = node('span', 'io-house-name', st);
      const sel = document.createElement('select');
      sel.dataset.station = st;
      for (let lv = 0; lv <= 6; lv++) {
        sel.add(new Option(lv ? lv + ' 级' : '—', String(lv)));
      }
      sel.value = String(houseLevels[st] || 0);
      sel.addEventListener('change', () => {
        const v = +sel.value || 0;
        if (v > 0) houseLevels[st] = v; else delete houseLevels[st];
        syncHouseSum();
      });
      row.append(name, sel);
      body.append(row);
    }
  }

  // 拉一次设置（藏身处等级 + 设施清单）。失败就当没设过。
  function loadHouse() {
    if (houseLoaded) return Promise.resolve();
    if (housePending) return housePending;
    housePending = fetch('hideout-levels', {cache: 'no-store'}).then(r => {
      if (!r.ok) throw new Error('HTTP ' + r.status);
      return r.json();
    }).then(d => {
      houseStations = (d && d.stations) || [];
      houseLevels = Object.create(null);
      const lv = (d && d.levels) || {};
      for (const k in lv) if (lv[k] > 0) houseLevels[k] = lv[k];
      houseFiltering = !!(d && d.filtering);
      houseLoaded = true;
      renderHouseList();
      syncHouseSum();
    }).catch(() => {
      houseLoaded = true;          // 别每次开面板都重试一遍
      houseStations = [];
      renderHouseList();
      syncHouseSum();
    });
    return housePending;
  }

  let houseLoaded = false;
  let housePending = null;

  function saveHouse() {
    const note = document.querySelector('#io-house-note');
    const body = {levels: {}};
    for (const st of houseStations) {
      const v = houseLevels[st] || 0;
      if (v > 0) body.levels[st] = v;
    }
    fetch('hideout-levels', {
      method: 'POST',
      headers: {'Content-Type': 'application/json'},
      body: JSON.stringify(body),
    }).then(r => r.json()).then(d => {
      if (d && d.error) throw new Error(d.error);
      houseLevels = Object.create(null);
      const lv = (d && d.levels) || {};
      for (const k in lv) if (lv[k] > 0) houseLevels[k] = lv[k];
      houseFiltering = !!(d && d.filtering);
      // 需求画像要重取：后端已经按新等级过滤过 /item-needs 了。
      needs = null; needsLoading = null;
      if (note) note.textContent = houseFiltering
        ? '已保存 · 只算已建等级' : '已保存 · 全量';
      syncHouseSum();
      return loadNeeds();
    }).then(() => {
      compute();
      if (cur) renderDetail(cur);
    }).catch(e => { if (note) note.textContent = '保存失败：' + e.message; });
  }

  function clearHouse() {
    for (const st of Object.keys(houseLevels)) delete houseLevels[st];
    renderHouseList();
    saveHouse();
  }

  // -------- 开关 --------
  function open() {
    visible = true;
    el.hidden = false;
    loadHouse();
    Promise.all([load(), loadNeeds()]).then(() => {
      if (!data) return;
      compute();
      if (!cur || !data.items[cur]) {
        cur = rows.length ? rows[0][0] : '';
      }
      if (cur) { renderDetail(cur); markOn(); }
    }).catch(() => {});
    searchEl.focus();
  }
  // 从别处（任务树/任务详情里的物品）直接跳到某件物品
  function openAt(id) {
    visible = true;
    el.hidden = false;
    load().then(() => {
      if (!data) return;
      if (id && data.items[id]) {
        searchEl.value = data.items[id].n || '';
        catEl.value = '';
        sortEl.value = 'name';
        compute();
        cur = id;
        renderDetail(id);
        markOn();
        const hit = listEl.querySelector('.io-row[data-id="' + cur + '"]');
        if (hit) hit.scrollIntoView({ block: 'center' });
      } else {
        compute();
        if (!cur || !data.items[cur]) cur = rows.length ? rows[0][0] : '';
        if (cur) { renderDetail(cur); markOn(); }
      }
    }).catch(() => {});
  }

  function close() {
    if (!visible) return;
    visible = false;
    el.hidden = true;
    hideHover();
    if (btn) btn.focus();
  }

  if (btn) btn.onclick = open;
  document.querySelector('#io-close').onclick = close;
  el.addEventListener('mousedown', e => { if (e.target === el) close(); });
  // 搜索：150ms 防抖 + 中文输入法避让。组词过程中的 input 不查（拼音串在框里，查了全是 0 条），
  // compositionend 立刻查一次，不用再等防抖。
  function runSearch() {
    clearTimeout(searchT);
    searchT = setTimeout(() => {
      // 组词结束那一拍已经用同样的值算过，这里再算一遍纯属白跑 4993 件。
      if (searchEl.value.trim() === lastQuery) return;
      compute();
    }, SEARCH_DEBOUNCE);
  }
  searchEl.addEventListener('input', () => { if (!imeOn) runSearch(); });
  searchEl.addEventListener('compositionstart', () => { imeOn = true; });
  searchEl.addEventListener('compositionend', () => {
    imeOn = false;
    clearTimeout(searchT);
    compute();
  });
  catEl.addEventListener('change', compute);
  sortEl.addEventListener('change', compute);
  pveEl.addEventListener('change', () => { compute(); if (cur) renderDetail(cur); });
  const houseSaveEl = document.querySelector('#io-house-save');
  const houseClearEl = document.querySelector('#io-house-clear');
  const houseEl = document.querySelector('#io-house');
  if (houseEl) houseEl.addEventListener('toggle', () => { if (houseEl.open) loadHouse(); });
  if (houseSaveEl) houseSaveEl.addEventListener('click', saveHouse);
  if (houseClearEl) houseClearEl.addEventListener('click', clearHouse);
  searchEl.addEventListener('keydown', e => {
    // 组词时的回车是「上屏」，不是「立刻搜」。
    if (e.key === 'Enter' && !e.isComposing) { e.preventDefault(); compute(); }
  });
  // 列表的两条事件委托：行是动态追加的（每次 60 行、可至上万行），
  // 只在父容器上挂一次，靠 closest('.io-row') 找回行、data-id 找回物品。
  listEl.addEventListener('click', e => {
    const row = e.target.closest ? e.target.closest('.io-row') : null;
    if (!row || !listEl.contains(row)) return;
    const id = row.dataset.id;
    if (!id || !data || !data.items[id]) return;
    cur = id;
    renderDetail(id);
    markOn();
  });
  listEl.addEventListener('mouseover', e => {
    const row = e.target.closest ? e.target.closest('.io-row') : null;
    if (!row || row === hoverRowEl) return;
    const id = row.dataset.id;
    const it = id && data && data.items[id];
    if (!it) return;
    hoverRowEl = row;
    // 悬停看配方：兑换/制造在详情里要点进去才看得见，这里在列表上直接给一眼。
    showHover(id, it, row);
  });
  listEl.addEventListener('mouseout', e => {
    const row = e.target.closest ? e.target.closest('.io-row') : null;
    if (!row || row !== hoverRowEl) return;
    // 在行内部（图片 / 文字）之间移动不算离开，否则悬浮卡会一闪一闪。
    if (e.relatedTarget && row.contains(e.relatedTarget)) return;
    hideHover();
  });
  listEl.addEventListener('scroll', () => {
    hideHover();
    if (listEl.scrollTop + listEl.clientHeight > listEl.scrollHeight - 240 && shown < rows.length) {
      const more = listEl.querySelector('.io-more');
      if (more) { more.remove(); appendRows(); }
    }
  });

  document.addEventListener('keydown', e => {
    if (visible && e.key === 'Escape') {
      e.stopPropagation();
      e.preventDefault();
      close();
      return;
    }
    if (visible || e.ctrlKey || e.altKey || e.metaKey) return;
    const t = e.target;
    if (t && (t.tagName === 'INPUT' || t.tagName === 'TEXTAREA' || t.tagName === 'SELECT' || t.isContentEditable)) return;
    if (e.key === 'i' || e.key === 'I') {
      e.preventDefault();
      open();
    }
  }, true);

  // 让外部（不需要，但保留）能拿到状态
  window.__itemsUI = {open, close, openAt, get visible() { return visible; }};
})();
