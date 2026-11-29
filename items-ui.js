/* ===== 物品库：4993 件物品的跳蚤价、每格价值、商人报价、兑换、制造、藏身处产出 =====
   数据来自 items.json（tools/convert-yx-items.py 从滢汐助手转出），图标走 /item-icons/。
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
  let data = null, loading = null, visible = false;
  let rows = [], shown = 0, cur = '';
  const barterIdx = new Map(), craftIdx = new Map();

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
    const cat = catEl.value, sort = sortEl.value;
    const out = [];
    for (const id in data.items) {
      const it = data.items[id];
      if (cat && it.c !== cat) continue;
      if (q) {
        const hay = ((it.n || '') + ' ' + (it.e || '') + ' ' + (it.s || '')).toLowerCase();
        if (hay.indexOf(q) < 0) continue;
      }
      out.push([id, it]);
    }
    const cmp = {
      flea: (a, b) => priceOf(b[1]) - priceOf(a[1]),
      slot: (a, b) => perSlot(b[1]) - perSlot(a[1]),
      sell: (a, b) => bestSell(b[1]) - bestSell(a[1]),
      weight: (a, b) => (a[1].w || 0) - (b[1].w || 0),
      name: (a, b) => String(a[1].n || '').localeCompare(String(b[1].n || ''), 'zh-CN')
    }[sort] || ((a, b) => priceOf(b[1]) - priceOf(a[1]));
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
    row.append(numEl);
    row.onclick = () => { cur = id; renderDetail(id); markOn(); };
    return row;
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

    if (it.q && it.q.length) {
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

  // -------- 开关 --------
  function open() {
    visible = true;
    el.hidden = false;
    load().then(() => {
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
    if (btn) btn.focus();
  }

  if (btn) btn.onclick = open;
  document.querySelector('#io-close').onclick = close;
  el.addEventListener('mousedown', e => { if (e.target === el) close(); });
  searchEl.addEventListener('input', compute);
  catEl.addEventListener('change', compute);
  sortEl.addEventListener('change', compute);
  pveEl.addEventListener('change', () => { compute(); if (cur) renderDetail(cur); });
  searchEl.addEventListener('keydown', e => {
    if (e.key === 'Enter') { e.preventDefault(); compute(); }
  });
  listEl.addEventListener('scroll', () => {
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