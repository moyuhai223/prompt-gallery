'use strict';
const {test} = require('node:test');
const assert = require('node:assert/strict');
const {create} = require('./gallery-window.cjs');

for (const mode of ['masonry', 'compact', 'list']) {
  test(`${mode}: incremental batches, partial last row and backward jumps`, () => {
    let calls = 0;
    const options = {mode, width: 901, columns: 4, gap: 17, rowGap: mode === 'list' ? 0 : 22,
      measure: i => { calls++; return {height: i === 2 ? 5200 : 123 + i % 9 * 31}; }};
    const layout = create(options);
    assert.equal(layout.height, 0);
    assert.deepEqual(layout.between(-100, 800), []);
    layout.extend(36);
    const first = layout.boxes.slice();
    for (let n = 72; n < 1013; n += 36) layout.extend(n);
    layout.extend(1013);
    layout.extend(1013);
    assert.equal(calls, 1013);
    assert.equal(layout.boxes[35], first[35]);
    assert.equal(layout.height, Math.max(...layout.boxes.map(b => b.bottom)));
    const ends = new Map();
    for (const box of layout.boxes) {
      assert.ok(box.top >= (ends.get(box.left) || 0));
      ends.set(box.left, box.bottom + options.rowGap);
      if (mode === 'list') assert.equal(box.left, 0);
      if (mode === 'compact') assert.equal(box.top, layout.boxes[box.index - box.index % 4].top);
    }
    for (let y = layout.height; y > -800; y -= 379) {
      const found = layout.between(y, y + 844);
      assert.deepEqual(found, layout.boxes.filter(b => b.bottom > y && b.top < y + 844).map(b => b.index));
    }
    assert.equal(calls, 1013);
    const direct = create(options);
    direct.extend(1013);
    assert.deepEqual(layout.boxes, direct.boxes);
  });
}
test('masonry: tall previous cover stays in view, ties fill left to right', () => {
  const g = create({mode:'masonry', width:610, columns:2, gap:10, rowGap:10,
    measure: i => ({height: i === 0 ? 2000 : 100})});
  g.extend(20);
  assert.deepEqual(g.between(1650, 1710), [0,16]);
  assert.deepEqual(g.between(2000, 2010), [19]);
  assert.equal(g.boxes[0].left, 0);
  assert.equal(g.boxes[1].left, 310);
});
