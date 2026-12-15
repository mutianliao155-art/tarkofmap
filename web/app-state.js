// ===== 前端分域状态容器（清单 10）=====
// 受控的六个分域：map / position / layers / tasks / route / mini。
// 只提供 patch(domain, partial) 与 snapshot()；各脚本仍可逐步迁移到读写这里。
// 重复执行本脚本是幂等的：已有分域保留当前值，只补缺失的键。
(function () {
  'use strict';
  const DEFAULTS = {
    map: {
      id: '', obj: {}, floorImage: '', floorKey: '', raidKey: '',
      raidSide: 'pmc', extractData: {}, switchNeed: {},
      view: { x: 0, y: 0, z: 1 }
    },
    position: { last: null, posAt: 0, shotAt: 0 },
    layers: { state: {}, poiData: {} },
    tasks: {
      selected: null, done: null, storyActive: null, storyDone: null,
      ready: false, sync: null
    },
    route: { on: false, busy: false, calc: null, guideTo: null, preferExit: null },
    mini: { mode: false, follow: true, autoFit: true }
  };

  function cloneDefault(value) {
    if (Array.isArray(value)) return value.slice();
    if (value && typeof value === 'object') {
      const out = {};
      for (const k of Object.keys(value)) out[k] = cloneDefault(value[k]);
      return out;
    }
    return value;
  }

  function fillMissing(target, defaults) {
    for (const key of Object.keys(defaults)) {
      const def = defaults[key];
      if (!Object.prototype.hasOwnProperty.call(target, key) || target[key] === undefined) {
        target[key] = cloneDefault(def);
      } else if (def && typeof def === 'object' && !Array.isArray(def) &&
                 Object.keys(def).length && target[key] &&
                 typeof target[key] === 'object' && !Array.isArray(target[key])) {
        fillMissing(target[key], def);
      }
    }
  }

  const state = (window.TarkovState && typeof window.TarkovState === 'object')
    ? window.TarkovState : {};
  for (const domain of Object.keys(DEFAULTS)) {
    if (!state[domain] || typeof state[domain] !== 'object' || Array.isArray(state[domain])) {
      state[domain] = {};
    }
    fillMissing(state[domain], DEFAULTS[domain]);
  }

  state.patch = function (domain, partial) {
    if (!domain || typeof domain !== 'string') return undefined;
    if (!state[domain] || typeof state[domain] !== 'object' || Array.isArray(state[domain])) {
      state[domain] = {};
    }
    if (partial && typeof partial === 'object') {
      for (const key of Object.keys(partial)) state[domain][key] = partial[key];
    }
    return state[domain];
  };

  state.snapshot = function () {
    const out = {};
    for (const domain of Object.keys(DEFAULTS)) {
      out[domain] = Object.assign({}, state[domain]);
    }
    return out;
  };

  window.TarkovState = state;
})();
