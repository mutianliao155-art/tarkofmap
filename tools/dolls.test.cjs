const test = require('node:test');
const assert = require('node:assert/strict');
const dolls = require('../dolls.json');
const maps = require('../maps.json');

test('doll layer has unique in-bounds coordinates and supported floors', () => {
  const counts = {sandbox:37, factory:30, bigmap:48, woods:73, lighthouse:52,
    shoreline:25, interchange:34, rezervbase:55, tarkovstreets:30, labyrinth:15};
  for (const [id, n] of Object.entries(counts)) {
    const rows = dolls[id];
    assert.equal(rows.length, n, id);
    assert.equal(new Set(rows.map(p => [p.u,p.v,p.f].join(':'))).size, n, id);
    for (const p of rows) {
      for (const x of [p.u,p.v]) assert.ok(Number.isFinite(x) && x >= 0 && x <= 1, id);
      assert.ok(p.pics.length);
      for (const pic of p.pics) assert.match(pic, /^guide-images\/doll-\d+\.webp$/);
      assert.match(p.t, /玩偶/);
      const floors = maps[id].Floors || [];
      if (floors.length > 1) assert.ok(/^(?:-1|[1-5])$/.test(p.f) && Number(p.f) < floors.length, id);
    }
  }
});
