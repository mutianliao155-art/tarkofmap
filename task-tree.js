/*
 * 任务树 + 任务详情（数据由 tools/convert-yx-tasks.py 转成 yx-tree.json / yx-tasks.json）
 *
 * 树：848 张任务卡的绝对坐标 + 117 条依赖连线 + 商人区块框，画布可拖拽缩放。
 * 详情：点卡片在右侧看目标、上交需求、攻略步骤（含配图）、前置链、对白。
 */
(function () {
  'use strict';

  var CARD_W = 260;
  var CARD_H = 150;

  var tree = null;
  var tasks = null;
  var stories = null;
  // 商人好感 / 声望解锁门槛：task-unlock.json（tools/gen-task-unlock.py 从 json.tarkov.dev
  // 的 traderRequirements 生成）。yx-tasks.json 里 "uc" 只有 1 条，游戏里那 100 多条
  // 「医生 好感 >= 2 级」全靠这个文件补 —— 没它就等于不显示。
  var unlock = {};
  var built = false;
  var loading = null;

  var scale = 0.1;
  var tx = 0;
  var ty = 0;
  var selId = null;
  var opened = false;
  var filter = { q: '', trader: '', map: '', dim: false };

  // OPEN_SCALE 是打开时卡片刚好能读的倍率（260px 卡片按 0.95 显示约 247px 宽，
  // 标题 12px 缩成 11.4px）。MIN_READABLE 是「正常手段能缩到的最小」：全图 fit 只在
  // 点「全图」时出现，滚轮/按钮/键盘都缩不到那一步，免得一不留神掉进一片色块。
  var OPEN_SCALE = 0.95;
  var MIN_READABLE = 0.32;

  var over = document.getElementById('treeover');
  var view = document.getElementById('tr-view');
  var canvas = document.getElementById('tr-canvas');
  var svg = document.getElementById('tr-links');
  var nodes = document.getElementById('tr-nodes');
  var detail = document.getElementById('tr-detail');
  var stat = document.getElementById('tr-stat');
  var search = document.getElementById('tr-search');
  var traderSel = document.getElementById('tr-trader');
  var mapSel = document.getElementById('tr-map');
  var dimBox = document.getElementById('tr-dim');
  var edgeEls = [];
  // 848 张卡片在 build() 之后就固定不变了（筛选只改 class，不重建节点），
  // 所以节点数组和视口尺寸都缓存下来：否则每次按键筛选都 querySelectorAll 扫一遍 848 个节点，
  // 每格滚轮都 getBoundingClientRect 强制一次同步布局。
  var cardEls = [];
  var viewRect = null;
  var transformRaf = 0;

  if (!over) return;

  function esc(s) {
    return String(s == null ? '' : s)
      .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;').replace(/'/g, '&#39;');
  }

  // 外链协议白名单：t.vid 来自 yx-tasks.json（第三方抓来的数据），
  // 直接拼进 <a href> 等于让数据决定跳转协议 —— javascript: / data: 在 WebView2 里能跑。
  // 只放行 http(s)，其余返回空串，调用处据此不输出这个 <a>。
  function safeHttpUrl(v) {
    var s = String(v == null ? '' : v).trim();
    return /^https?:\/\//i.test(s) ? s : '';
  }

  function ensure() {
    if (loading) return loading;
    loading = Promise.all([
      fetch('yx-tree.json').then(function (r) { return r.json(); }),
      fetch('yx-tasks.json').then(function (r) { return r.json(); }),
      // 门槛数据缺了不能连累整棵树：catch 成空对象，只是少一段「解锁门槛」。
      fetch('task-unlock.json').then(function (r) { return r.json(); }).catch(function () { return null; })
    ]).then(function (res) {
      tree = res[0];
      tasks = (res[1] && res[1].tasks) || {};
      stories = (res[1] && res[1].stories) || [];
      unlock = (res[2] && res[2].tasks) || {};
      fillSelects();
      build();
      fit();
    }).catch(function (err) {
      detail.innerHTML = '<div class="tr-empty">数据加载失败：' + esc(err && err.message) + '</div>';
    });
    return loading;
  }

  function fillSelects() {
    var traders = {};
    var maps = {};
    Object.keys(tree.cards).forEach(function (id) {
      var c = tree.cards[id];
      if (c.tr) traders[c.tr] = 1;
      if (c.m) c.m.split(/[、/]/).forEach(function (m) { if (m.trim()) maps[m.trim()] = 1; });
    });
    var html = '<option value="">全部商人</option>';
    Object.keys(traders).sort().forEach(function (t) {
      html += '<option value="' + esc(t) + '">' + esc(t) + '</option>';
    });
    traderSel.innerHTML = html;

    html = '<option value="">全部地图</option>';
    Object.keys(maps).sort().forEach(function (m) {
      html += '<option value="' + esc(m) + '">' + esc(m) + '</option>';
    });
    mapSel.innerHTML = html;
  }

  function cardHtml(id) {
    var c = tree.cards[id];
    var t = tasks[id] || {};
    var obj = (t.ob && t.ob[0]) || '';
    var cls = 'tr-card';
    if (selId === id) cls += ' sel';
    var h = '<div class="' + cls + '" data-id="' + esc(id) + '" style="left:' + c.x + 'px;top:' + c.y + 'px">';
    h += '<div class="tr-t">' + esc(c.t) + '</div>';
    if (obj) h += '<div class="tr-o">' + esc(obj) + '</div>';
    h += '<div class="tr-b">';
    if (c.tr) h += '<span class="tr-tr">' + esc(c.tr) + '</span>';
    if (c.lv) h += '<span class="tr-lv">' + esc(c.lv) + '</span>';
    if (t.daily) h += '<span class="tr-k">每日</span>';
    h += '</div></div>';
    return h;
  }

  function anchor(id, side) {
    var c = tree.cards[id];
    if (c) {
      if (side === 'bottom') return { x: c.x + CARD_W / 2, y: c.y + CARD_H, edge: 'top' };
      if (side === 'left') return { x: c.x, y: c.y + CARD_H / 2, edge: 'right' };
      return { x: c.x + CARD_W, y: c.y + CARD_H / 2, edge: 'left' };
    }
    var j = tree.junctions[id];
    if (j) return { x: j[0], y: j[1], edge: side === 'bottom' ? 'top' : (side === 'left' ? 'right' : 'left') };
    return null;
  }

  function edgePath(a, b, side) {
    var dx = b.x - a.x;
    var dy = b.y - a.y;
    var k;
    var c1;
    var c2;
    if (side === 'bottom') {
      k = Math.max(26, Math.abs(dy) * 0.5);
      c1 = { x: a.x, y: a.y + k };
      c2 = { x: b.x, y: b.y - k };
    } else if (side === 'left') {
      k = Math.max(26, Math.abs(dx) * 0.5);
      c1 = { x: a.x - k, y: a.y };
      c2 = { x: b.x + k, y: b.y };
    } else {
      k = Math.max(26, Math.abs(dx) * 0.5);
      c1 = { x: a.x + k, y: a.y };
      c2 = { x: b.x - k, y: b.y };
    }
    return 'M' + a.x + ' ' + a.y + ' C' + c1.x + ' ' + c1.y + ' ' + c2.x + ' ' + c2.y + ' ' + b.x + ' ' + b.y;
  }

  function build() {
    if (built) return;
    built = true;
    var b = tree.bounds;
    var w = b[2] - b[0];
    var h = b[3] - b[1];

    canvas.style.width = w + 'px';
    canvas.style.height = h + 'px';
    nodes.style.width = w + 'px';
    nodes.style.height = h + 'px';

    svg.setAttribute('viewBox', b[0] + ' ' + b[1] + ' ' + w + ' ' + h);
    svg.setAttribute('width', w);
    svg.setAttribute('height', h);
    svg.style.left = b[0] + 'px';
    svg.style.top = b[1] + 'px';

    var hiddenJ = {};
    (tree.hiddenJunctions || []).forEach(function (id) { hiddenJ[id] = 1; });
    var hiddenL = {};
    (tree.hiddenLines || []).forEach(function (l) {
      if (Array.isArray(l)) hiddenL[l[0] + '|' + l[1]] = 1;
      else if (typeof l === 'string') hiddenL[l] = 1;
    });

    var parts = [];
    Object.keys(tree.frames).forEach(function (k) {
      var r = tree.frames[k];
      parts.push('<div class="tr-frame" style="left:' + r[0] + 'px;top:' + r[1] + 'px;width:' + r[2] + 'px;height:' + r[3] + 'px">' +
        '<div class="tr-fh">' + esc(k) + '</div></div>');
    });
    Object.keys(tree.headers).forEach(function (k) {
      var p = tree.headers[k];
      parts.push('<div class="tr-head-label" style="left:' + p[0] + 'px;top:' + p[1] + 'px">' + esc(k) + '</div>');
    });
    Object.keys(tree.sections).forEach(function (k) {
      var r = tree.sections[k];
      var label = k.indexOf('|') >= 0 ? k.split('|')[1] : k;
      parts.push('<div class="tr-section" style="left:' + r[0] + 'px;top:' + r[1] + 'px;width:' + r[2] + 'px;height:' + r[3] + 'px">' + esc(label) + '</div>');
    });
    (tree.notes || []).forEach(function (n) {
      parts.push('<div class="tr-note" style="left:' + n.x + 'px;top:' + n.y + 'px;width:' + n.w + 'px;height:' + n.h + 'px">' + esc(n.title) + '</div>');
    });
    Object.keys(tree.cards).forEach(function (id) { parts.push(cardHtml(id)); });
    nodes.innerHTML = parts.join('');

    var paths = [];
    tree.links.forEach(function (l, i) {
      var from = l[0];
      var to = l[1];
      var side = l[2] || 'right';
      if (hiddenL[from + '|' + to] || hiddenJ[from] || hiddenJ[to]) return;
      var a = anchor(from, side);
      if (!a) return;
      var backEdge = a.edge === 'right' ? 'left' : (a.edge === 'top' ? 'bottom' : 'right');
      var zb = tree.cards[to];
      var bside = backEdge === 'left' ? 'right' : (backEdge === 'right' ? 'left' : 'bottom');
      var bb = zb ? anchor(to, bside === 'right' ? 'right' : (bside === 'left' ? 'left' : 'bottom')) : anchor(to, side);
      if (!bb) return;
      paths.push('<path class="tr-edge" data-i="' + i + '" data-from="' + esc(from) + '" data-to="' + esc(to) + '" d="' + edgePath(a, bb, side) + '"></path>');
    });
    svg.innerHTML = paths.join('');
    edgeEls = Array.prototype.slice.call(svg.querySelectorAll('.tr-edge'));
    cardEls = Array.prototype.slice.call(nodes.querySelectorAll('.tr-card'));

    nodes.addEventListener('click', function (e) {
      var card = e.target.closest ? e.target.closest('.tr-card') : null;
      if (!card) return;
      if (dragged) return;
      select(card.getAttribute('data-id'));
    });

    applyTransform();
    updateStat();
  }

  function select(id, scroll) {
    selId = id;
    cardEls.forEach(function (el) {
      if (el.getAttribute('data-id') === id) el.classList.add('sel');
      else el.classList.remove('sel');
    });
    edgeEls.forEach(function (el) {
      var on = el.getAttribute('data-from') === id || el.getAttribute('data-to') === id;
      el.classList.toggle('hi', on);
    });
    renderDetail(id);
    if (scroll) centerOn(id);
  }

  // 视口尺寸缓存：只在打开面板与 window.resize 时刷新。
  // 滚动缩放以前每次 wheel 都 getBoundingClientRect —— 上一帧刚改过 transform，
  // 浏览器必须先把 848 张卡片的布局重算一遍才能返回 rect，等于每格滚轮一次强制同步布局。
  function refreshViewRect() {
    viewRect = view.getBoundingClientRect();
    return viewRect;
  }

  function viewSize() {
    if (!viewRect || !viewRect.width || !viewRect.height) refreshViewRect();
    return viewRect;
  }

  // 合帧：一次滚轮手势会连发十几条 wheel，tx/ty/scale 同步累加，画面一帧只写一次 transform。
  function paintTransform() {
    if (transformRaf) return;
    transformRaf = requestAnimationFrame(function () {
      transformRaf = 0;
      applyTransform();
    });
  }

  function centerOn(id) {
    var c = tree.cards[id];
    if (!c) return;
    var rect = viewSize();
    var cx = c.x + CARD_W / 2;
    var cy = c.y + CARD_H / 2;
    tx = rect.width / 2 - cx * scale;
    ty = rect.height / 2 - cy * scale;
    applyTransform();
  }

  function applyTransform() {
    nodes.style.transform = 'translate(' + tx + 'px,' + ty + 'px) scale(' + scale + ')';
    nodes.style.transformOrigin = '0 0';
    svg.style.transform = 'translate(' + tx + 'px,' + ty + 'px) scale(' + scale + ')';
    svg.style.transformOrigin = '0 0';
    canvas.classList.toggle('zoom-out', scale < 0.14);
  }

  function fit() {
    if (!tree) return;
    var b = tree.bounds;
    var w = b[2] - b[0];
    var h = b[3] - b[1];
    var rect = viewSize();
    if (!rect.width || !rect.height) return;
    scale = Math.min(rect.width / w, rect.height / h) * 0.97;
    if (scale > 1) scale = 1;
    tx = (rect.width - w * scale) / 2 - b[0] * scale;
    ty = (rect.height - h * scale) / 2 - b[1] * scale;
    applyTransform();
  }

  function oneToOne() {
    var rect = viewSize();
    var c = selId ? tree.cards[selId] : null;
    scale = 1.05;
    if (c) {
      tx = rect.width / 2 - (c.x + CARD_W / 2) * scale;
      ty = rect.height / 2 - (c.y + CARD_H / 2) * scale;
    }
    applyTransform();
  }

  function matches(id) {
    var c = tree.cards[id];
    var t = tasks[id] || {};
    if (filter.trader && c.tr !== filter.trader) return false;
    if (filter.map && (c.m || '').indexOf(filter.map) < 0) return false;
    if (filter.q) {
      var q = filter.q;
      var hay = (c.t + ' ' + (t.e || '')).toLowerCase();
      if (hay.indexOf(q) < 0) return false;
    }
    return true;
  }

  function updateStat() {
    var total = Object.keys(tree.cards).length;
    var n = 0;
    var list = cardEls;
    for (var i = 0; i < list.length; i++) {
      var id = list[i].getAttribute('data-id');
      var ok = matches(id);
      if (ok) n++;
      if (filter.dim || filter.q || filter.trader || filter.map) {
        list[i].classList.toggle('dim', !ok);
      } else {
        list[i].classList.remove('dim');
      }
    }
    stat.textContent = n + ' / ' + total + ' 条任务';
  }

  function comma(n) {
    return String(Math.round(n || 0)).replace(/\B(?=(\d{3})+(?!\d))/g, ',');
  }

  function imgSrc(name, dir) {
    return (dir || 'guide-images/') + encodeURIComponent(name);
  }

  function rowHtml(r, cls, iconDir) {
    var h = '<div class="tr-row' + (cls ? ' ' + cls : '') + '">';
    if (r.ic) h += '<img src="' + esc(imgSrc(r.ic, iconDir || 'item-icons/')) + '" alt="" loading="lazy">';
    h += '<div><div class="n">' + esc(r.n || r.t) + '</div>';
    if (r.s && r.s !== r.n) h += '<div class="s">' + esc(r.s) + '</div>';
    else if (r.ct && r.ct !== r.n) h += '<div class="s">' + esc(r.ct) + '</div>';
    h += '</div>';
    if (r.c) h += '<span class="c">×' + esc(r.c) + '</span>';
    h += '</div>';
    return h;
  }

  function renderDetail(id) {
    var t = tasks[id];
    var c = tree.cards[id] || {};
    if (!t) {
      detail.innerHTML = '<div class="tr-empty">这张卡在任务库里没有对应条目：' + esc(id) + '</div>';
      return;
    }
    var h = [];
    h.push('<div class="tr-h">' + esc(t.n) + '</div>');
    if (t.e) h.push('<div class="tr-en">' + esc(t.e) + '</div>');

    h.push('<div class="tr-tags">');
    if (t.tr) h.push('<span class="tr-tag">' + esc(t.tr) + '</span>');
    if (t.m) h.push('<span class="tr-tag">' + esc(t.m) + '</span>');
    if (t.lv) h.push('<span class="tr-tag">' + esc(t.lv) + '</span>');
    if (t.c) h.push('<span class="tr-tag">' + esc(t.c === 'merchant' ? '商人任务' : t.c) + '</span>');
    if (t.daily) h.push('<span class="tr-tag daily">每日</span>');
    if (t.mm) h.push('<span class="tr-tag multi">多图</span>');
    (t.sp || []).forEach(function (s) {
      h.push('<span class="tr-tag story">' + esc(s.l || s.k) + '</span>');
    });
    h.push('</div>');

    if (t.sp && t.sp.length) {
      h.push('<div class="tr-sec"><h5>剧情</h5>');
      t.sp.forEach(function (s) {
        h.push('<div class="tr-p">' + esc(s.l || '') + (s.d ? ' · ' + esc(s.d) : '') + '</div>');
      });
      h.push('</div>');
    }

    if (t.att && t.att.length) {
      h.push('<div class="tr-sec"><h5>注意</h5>');
      t.att.forEach(function (a) {
        h.push('<div class="tr-warn">' + esc(typeof a === 'string' ? a : (a.text || '')) + '</div>');
      });
      h.push('</div>');
    }

    if (t.d) h.push('<div class="tr-sec"><h5>说明</h5><p class="tr-p">' + esc(t.d) + '</p></div>');
    if (t.rt && t.rt.length) {
      h.push('<div class="tr-sec"><h5>任务物品' + (t.rt.length > 1 ? '<span>' + t.rt.length + ' 段</span>' : '') + '</h5>');
      t.rt.forEach(function (seg) {
        var line = '<div class="tr-rt">';
        (seg.p || []).forEach(function (x) {
          if (x.k === 'i') {
            line += '<span class="tr-item" data-item="' + esc(x.id) + '" title="' + esc(x.n) + '">'
              + (x.ic ? '<img src="' + esc(imgSrc(x.ic, 'item-icons/')) + '" alt="" loading="lazy">' : '')
              + '<b>' + esc(x.n) + '</b>' + (x.c > 1 ? ' <i>&times;' + x.c + '</i>' : '') + '</span>';
          } else {
            line += '<span>' + esc(x.v) + '</span>';
          }
        });
        line += '</div>';
        if (seg.cy && seg.cy.length) {
          line += '<div class="tr-carry">需要携带：' + seg.cy.map(function (c) { return esc(c); }).join('、') + '</div>';
        }
        h.push(line);
      });
      h.push('</div>');
    }


    if (t.ob && t.ob.length) {
      h.push('<div class="tr-sec"><h5>目标<span>' + t.ob.length + ' 条</span></h5><ul class="tr-ul">');
      t.ob.forEach(function (o) { h.push('<li>' + esc(o) + '</li>'); });
      h.push('</ul></div>');
    }

    if (t.fl && t.fl.length) {
      h.push('<div class="tr-sec"><h5>其他条件</h5>');
      t.fl.forEach(function (f) {
        h.push('<div class="tr-row"><div><div class="n">' + esc(f.l) + '</div><div class="s">' + esc(f.v) + '</div></div></div>');
      });
      h.push('</div>');
    }

    if (t.need && t.need.length) {
      h.push('<div class="tr-sec"><h5>上交需求<span>' + t.need.length + ' 项</span></h5>');
      t.need.forEach(function (r) {
        var line = (r.pre ? r.pre : '') + (r.post ? ' ' + r.post : '');
        h.push(rowHtml(r, 'need'));
        if (line.trim()) h.push('<div class="tr-p" style="font-size:11.5px;color:#7f979c;margin:0 0 4px 38px">' + esc(line.trim()) + '</div>');
      });
      h.push('</div>');
    }

    if (t.rw) {
      var rw = t.rw, bits = [];
      if (rw.exp) bits.push('经验 ' + comma(rw.exp));
      if (rw.mn) bits.push(comma(rw.mn) + ' ' + (rw.cur || 'RUB'));
      if (rw.rp && rw.rp.length) bits.push('声望 ' + rw.rp.join(' / '));
      h.push('<div class="tr-sec"><h5>奖励</h5>');
      if (bits.length) h.push('<p class="tr-p">' + esc(bits.join(' · ')) + '</p>');
      (rw.it || []).forEach(function (it) {
        h.push('<div class="tr-row"><div><div class="n">' + esc(it.n) + '</div></div><span class="c">&times;' + esc(it.c || 1) + '</span></div>');
      });
      (rw.ot || []).forEach(function (x) {
        if (typeof x === 'string' && x) h.push('<p class="tr-p">' + esc(x) + '</p>');
      });
      h.push('</div>');
    }

    // 解锁条件 = yx-tasks 的 uc（滢汐那边只有 1 条）+ task-unlock 的商人好感/声望门槛。
    // 后者是游戏里真正卡人的那一句「该商人 XX 级好感才能接」，所以单独标出来、放前面。
    var lk = unlock[id] || [];
    if (lk.length || (t.uc && t.uc.length)) {
      h.push('<div class="tr-sec"><h5>解锁条件</h5>');
      lk.forEach(function (u) {
        h.push('<p class="tr-p tr-lock">◆ ' + esc(u.txt || '') +
          (u.t === 'reputation' ? '<i>声望门槛</i>' : '<i>商人好感门槛</i>') + '</p>');
      });
      (t.uc || []).forEach(function (u) {
        var txt = u.d || (u.t ? u.t + (u.k === 'loyalty' ? ' 忠诚度' : '') : u.k);
        h.push('<p class="tr-p">' + esc(txt) + '</p>');
      });
      h.push('</div>');
    }

    if (t.kill && t.kill.length) {
      h.push('<div class="tr-sec"><h5>击杀目标</h5>');
      t.kill.forEach(function (r) { h.push('<div class="tr-row"><div class="n">' + esc(r.n) + '</div><span class="c">×' + esc(r.c) + '</span></div>'); });
      h.push('</div>');
    }

    if (t.loc && t.loc.length) {
      h.push('<div class="tr-sec"><h5>地点</h5>');
      t.loc.forEach(function (r) {
        h.push('<div class="tr-row"><div><div class="n">' + esc(r.n) + '</div>' + (r.d ? '<div class="s">' + esc(r.d) + '</div>' : '') + '</div></div>');
      });
      h.push('</div>');
    }

    if (t.rel && t.rel.length) {
      h.push('<div class="tr-sec"><h5>相关物品<span>' + t.rel.length + ' 件</span></h5>');
      t.rel.forEach(function (r) { h.push(rowHtml(r)); });
      h.push('</div>');
    }

    if (t.go && t.go.length) {
      h.push('<div class="tr-sec"><h5>攻略<span>' + t.go.length + ' 步</span></h5>');
      t.go.forEach(function (s, i) {
        h.push('<div class="tr-step"><div class="t">' + (i + 1) + '. ' + esc(s.t) + (s.m ? ' <span class="tr-tag">' + esc(s.m) + '</span>' : '') + '</div>');
        if (s.d) h.push('<div class="d">' + esc(s.d) + '</div>');
        (s.i || []).forEach(function (im) {
          h.push('<img src="' + esc(imgSrc(im)) + '" alt="" loading="lazy">');
        });
        h.push('</div>');
      });
      h.push('</div>');
    }

    if (t.og && t.og.length) {
      h.push('<div class="tr-sec"><h5>补充攻略<span>' + t.og.length + ' 步</span></h5>');
      t.og.forEach(function (s, i) {
        h.push('<div class="tr-step"><div class="t">' + (i + 1) + '. ' + esc(s.t) + '</div>');
        if (s.d) h.push('<div class="d">' + esc(s.d) + '</div>');
        (s.i || []).forEach(function (im) { h.push('<img src="' + esc(imgSrc(im)) + '" alt="" loading="lazy">'); });
        h.push('</div>');
      });
      h.push('</div>');
    }

    if (t.poster) {
      h.push('<div class="tr-sec"><h5>任务图</h5><img class="tr-poster" src="' + esc(imgSrc(t.poster)) + '" alt="" loading="lazy" title="点一下看大图">');
      h.push('</div>');
    }

    if (t.keys && t.keys.length) {
      h.push('<div class="tr-sec"><h5>需要的钥匙</h5><ul class="tr-ul">');
      t.keys.forEach(function (k) { h.push('<li>' + esc(k) + '</li>'); });
      h.push('</ul></div>');
    }

    if (t.dlg) h.push('<div class="tr-sec"><h5>交任务对白</h5><div class="tr-dlg">' + esc(t.dlg) + '</div></div>');
    if (t.h) h.push('<div class="tr-sec"><h5>提示</h5><p class="tr-p">' + esc(t.h) + '</p></div>');

    // 协议不过白名单就整条不输出（标题还在，只是没有可点的链接）。
    var vidUrl = safeHttpUrl(t.vid);
    if (vidUrl) {
      h.push('<div class="tr-sec"><h5>视频</h5><div class="tr-row"><a class="tr-link" href="' + esc(vidUrl) + '" target="_blank" rel="noopener">' + esc(vidUrl) + '</a></div></div>');
    }

    if (t.pre && t.pre.length) {
      h.push('<div class="tr-sec"><h5>前置任务<span>' + t.pre.length + ' 个</span></h5><div>');
      t.pre.forEach(function (p) {
        var pt = tasks[p];
        h.push('<span class="tr-pre" data-id="' + esc(p) + '">' + esc(pt ? pt.n : p) + '</span>');
      });
      h.push('</div></div>');
    }

    detail.innerHTML = h.join('');
    detail.scrollTop = 0;
    // 任务图 / 攻略配图：点开看大图。原来只是一张压成 100% 宽的小图，
    // 任务图里的手写标注根本认不出，等于没有。
    Array.prototype.forEach.call(detail.querySelectorAll('.tr-poster, .tr-step img'), function (el) {
      el.addEventListener('click', function () { lightbox(el.getAttribute('src')); });
    });
    Array.prototype.forEach.call(detail.querySelectorAll('.tr-item'), function (el) {
      el.addEventListener('click', function () {
        var iid = el.getAttribute('data-item') || '';
        if (iid && window.__itemsUI && window.__itemsUI.openAt) window.__itemsUI.openAt(iid);
      });
    });
    Array.prototype.forEach.call(detail.querySelectorAll('.tr-pre'), function (el) {
      el.addEventListener('click', function () { select(el.getAttribute('data-id'), true); });
    });
  }

  var dragging = false;
  var dragged = false;
  var downX = 0;
  var downY = 0;
  var startTx = 0;
  var startTy = 0;

  view.addEventListener('mousedown', function (e) {
    if (e.button !== 0) return;
    dragging = true;
    dragged = false;
    downX = e.clientX;
    downY = e.clientY;
    startTx = tx;
    startTy = ty;
    view.classList.add('drag');
  });

  window.addEventListener('mousemove', function (e) {
    if (!dragging) return;
    var dx = e.clientX - downX;
    var dy = e.clientY - downY;
    if (Math.abs(dx) > 4 || Math.abs(dy) > 4) dragged = true;
    tx = startTx + dx;
    ty = startTy + dy;
    applyTransform();
  });

  window.addEventListener('mouseup', function () {
    if (!dragging) return;
    dragging = false;
    view.classList.remove('drag');
    setTimeout(function () { dragged = false; }, 0);
  });

  view.addEventListener('wheel', function (e) {
    if (!tree) return;
    e.preventDefault();
    var rect = viewSize();
    var mx = e.clientX - rect.left;
    var my = e.clientY - rect.top;
    var old = scale;
    var f = e.deltaY < 0 ? 1.14 : 1 / 1.14;
    // 下限只拦「继续缩小」，不拦从全图放大：已经比底线还小的时候允许往回滚。
    var floor = Math.min(scale, MIN_READABLE);
    scale = Math.min(2.4, Math.max(floor, scale * f));
    tx = mx - (mx - tx) * (scale / old);
    ty = my - (my - ty) * (scale / old);
    paintTransform();
  }, { passive: false });
  window.addEventListener('resize', refreshViewRect);

  // 搜索：120ms 防抖 + 中文输入法避让。组词过程中不筛（拼音串在框里，筛出来全是 0 条），
  // compositionend 立刻筛一次。updateStat 要遍历 848 张卡，所以错过一拍就少扫 848 个节点。
  var FILTER_DEBOUNCE = 120;
  var filterT = 0;
  var imeOn = false;
  var lastQ = '';

  function applyFilter() {
    filter.q = search.value.trim().toLowerCase();
    lastQ = filter.q;
    updateStat();
  }

  search.addEventListener('input', function (e) {
    if (imeOn || (e && e.isComposing)) return;
    clearTimeout(filterT);
    filterT = setTimeout(function () {
      // 组词结束那一次已经用同样的值扫过，这里再扫一遍纯属白跑。
      if (search.value.trim().toLowerCase() === lastQ) return;
      applyFilter();
    }, FILTER_DEBOUNCE);
  });
  search.addEventListener('compositionstart', function () { imeOn = true; });
  search.addEventListener('compositionend', function () {
    imeOn = false;
    clearTimeout(filterT);
    applyFilter();
  });
  traderSel.addEventListener('change', function () {
    filter.trader = traderSel.value;
    updateStat();
  });
  mapSel.addEventListener('change', function () {
    filter.map = mapSel.value;
    updateStat();
  });
  dimBox.addEventListener('change', function () {
    filter.dim = dimBox.checked;
    updateStat();
  });

  function open() {
    over.hidden = false;
    refreshViewRect();       // 面板刚显示出来，量一次给滚轮/居中/全图复用
    ensure().then(function () {
      setTimeout(function () {
        if (!tree) return;
        refreshViewRect();     // 首帧布局落定后再校一次（字体/滚动条可能改高度）
        // 第一次打开、或者上次被缩成了「看不清」的倍率（点过全图、滚轮缩到底），
        // 都重新按可读倍率落到商人区；上次留在可读范围里就保持原样。
        if (!opened || scale < MIN_READABLE) {
          opened = true;
          focusArea(tree.frames.Prapor ? 'Prapor' : Object.keys(tree.frames)[0]);
        }
      }, 60);
    });
  }

  // focusArea 把某个商人区最左上那张卡摆到左上角，按能看清卡片的倍率。
  function focusArea(name) {
    var box = tree.frames[name];
    if (!box) { fit(); return; }
    var best = null;
    Object.keys(tree.cards).forEach(function (id) {
      var c = tree.cards[id];
      if (c.x < box[0] - 40 || c.x > box[0] + box[2]) return;
      if (c.y < box[1] - 40 || c.y > box[1] + box[3]) return;
      if (!best || c.y < best.y - 1 || (Math.abs(c.y - best.y) <= 1 && c.x < best.x)) best = c;
    });
    scale = OPEN_SCALE;
    var ax = best ? best.x : box[0];
    var ay = best ? best.y : box[1];
    tx = 26 - ax * scale;
    ty = 26 - ay * scale;
    applyTransform();
  }

  function close() {
    lightClose();
    over.hidden = true;
  }

  // 任务图灯箱：点图看大图，点空白 / 点 ✕ / 按 Esc 关。
  // 它盖在任务树上面（z-index 360 > 330），所以 Esc 必须先关它 —— 见下面的 keydown。
  var light = document.getElementById('trlight');
  var lightImg = document.getElementById('trlightimg');

  function lightOpen(src) {
    if (!light || !lightImg || !src) return;
    lightImg.src = src;
    light.hidden = false;
  }

  function lightClose() {
    if (!light) return;
    light.hidden = true;
    if (lightImg) lightImg.removeAttribute('src');
  }

  function lightbox(src) { lightOpen(src); }

  if (light) {
    light.addEventListener('click', function (e) {
      if (e.target === light || e.target === lightImg || (e.target && e.target.id === 'trlightclose')) lightClose();
    });
    if (lightImg) lightImg.addEventListener('click', lightClose);
    var lc = document.getElementById('trlightclose');
    if (lc) lc.addEventListener('click', lightClose);
  }

  document.getElementById('tr-close').addEventListener('click', close);
  document.getElementById('tr-fit').addEventListener('click', fit);
  document.getElementById('tr-reset').addEventListener('click', oneToOne);
  var btn = document.getElementById('treebtn');
  if (btn) btn.addEventListener('click', open);
  over.addEventListener('click', function (e) {
    if (e.target === over) close();
  });

  document.addEventListener('keydown', function (e) {
    if (e.key === 'Escape' && light && !light.hidden) {
      e.stopPropagation();
      lightClose();
      return;
    }
    if (over.hidden) return;
    if (e.key === 'Escape') {
      e.stopPropagation();
      close();
      return;
    }
    if (e.key === '+' || e.key === '=') {
      scale = Math.min(2.4, scale * 1.2);
      applyTransform();
    } else if (e.key === '-') {
      scale = Math.max(Math.min(scale, MIN_READABLE), scale / 1.2);
      applyTransform();
    }
  }, true);

  document.addEventListener('keydown', function (e) {
    if (e.key !== 't' && e.key !== 'T') return;
    if (e.ctrlKey || e.altKey || e.metaKey) return;
    var tag = (e.target && e.target.tagName) || '';
    if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return;
    if (!over.hidden) { close(); return; }
    e.preventDefault();
    open();
  });

  window.__taskTree = { open: open, close: close, select: select, ready: ensure };
})();