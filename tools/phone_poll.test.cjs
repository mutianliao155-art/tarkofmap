const { test } = require('node:test');
const assert = require('node:assert/strict');
const html = require('node:fs').readFileSync(__dirname + '/../web/phone.html', 'utf8').replaceAll('\r\n', '\n');
const start = html.indexOf('let boardFlight');
const source = html.slice(start, html.indexOf('\nloadBoard();', start));

function panel(delay) {
  const requests = [], renders = [];
  const state = { board: {} };
  const load = require('node:vm').runInNewContext(source + '\nsyncLinkBar = () => {}; loadBoard', {
    state, document: { hidden: false }, AbortController, setTimeout, clearTimeout,
    renderBoard() { renders.push(state.board.map); },
    // Ignore abort to exercise stale response handling.
    fetch: (url, options) => new Promise(resolve => {
      const reply = map => resolve({ status: 200, ok: true,
        headers: { get: () => map }, json: async () => ({ map }) });
      const id = requests.push({ url, options, reply });
      if (delay) setTimeout(() => reply(String(id)), delay);
    })
  });
  return { load, state, requests, renders };
}

test('3s polling keeps rendering 4s responses', async t => {
  t.mock.timers.enable({ apis: ['setTimeout', 'setInterval'] });
  const p = panel(4000);
  p.load(false);
  setInterval(() => p.load(false), 3000);
  for (let second = 1; second <= 16; second++) {
    t.mock.timers.tick(1000);
    await new Promise(resolve => setImmediate(resolve));
  }
  assert.deepEqual(p.renders, ['1', '2', '3']);
  assert.equal(p.requests.length, 3);
  assert.equal(p.requests[1].options.headers['If-None-Match'], '1');
});

test('late old map cannot replace forced map', async () => {
  const p = panel();
  const old = p.load(false);
  p.state.board.map = 'new';
  const fresh = p.load(true);
  assert.equal(p.requests[1].url, 'board?map=new');
  p.requests[1].reply('new');
  await fresh;
  p.requests[0].reply('old');
  await old;
  assert.deepEqual(p.renders, ['new']);
  assert.equal(p.state.board.map, 'new');
});
