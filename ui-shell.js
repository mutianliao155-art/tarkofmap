/* 侧栏页签：一页只显示一组内容，选择记在 localStorage。
   放在 app.js 之前加载，只碰 DOM 结构和 class，不依赖程序里其它模块。 */
(function () {
  'use strict';

  var STORE = 'tarkovmap.pane';
  var tabs = [].slice.call(document.querySelectorAll('#ptabs button'));
  var panes = [].slice.call(document.querySelectorAll('#side .pane'));
  if (!tabs.length || !panes.length) return;

  var names = panes.map(function (p) { return p.getAttribute('data-pane'); });

  function show(name) {
    if (names.indexOf(name) < 0) name = names[0];
    panes.forEach(function (p) {
      p.classList.toggle('on', p.getAttribute('data-pane') === name);
    });
    tabs.forEach(function (t) {
      var on = t.getAttribute('data-pane') === name;
      t.classList.toggle('on', on);
      t.setAttribute('aria-selected', on ? 'true' : 'false');
    });
    try { localStorage.setItem(STORE, name); } catch (e) { /* 隐私模式下忽略 */ }
    // 切页签后把侧栏滚回顶部，免得还停在上一组的滚动位置
    var side = document.getElementById('side');
    if (side) side.scrollTop = 0;
  }

  tabs.forEach(function (t) {
    t.addEventListener('click', function () { show(t.getAttribute('data-pane')); });
    t.addEventListener('keydown', function (e) {
      if (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight') return;
      var i = tabs.indexOf(t);
      var next = tabs[(i + (e.key === 'ArrowRight' ? 1 : tabs.length - 1)) % tabs.length];
      next.focus();
      show(next.getAttribute('data-pane'));
    });
  });

  var saved = 'map';
  try { saved = localStorage.getItem(STORE) || 'map'; } catch (e) { /* 忽略 */ }
  show(saved);

  // 任务列表为空（程序没读到进行中的任务）时 #tasks 是 hidden，占位提示由 CSS 显示。
  // 但占位只在「任务」页签有意义，这里不做额外处理。

  // 程序里从别处触发页签切换：window.tarkovPane('task')
  window.tarkovPane = show;
})();