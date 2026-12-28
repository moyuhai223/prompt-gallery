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

test('work navigation follows the full filtered order beyond the mounted batch', () => {
  const {cursor} = require('./gallery-window.cjs');
  const rows = Array.from({length: 121}, (_, i) => ({id: 'work'+(120-i)})).filter((_, i) => i % 2);
  const mark = {index: 35, id: rows[35].id};
  const pos = cursor(rows, mark, mark.id);
  assert.equal(rows[pos.prev].id, 'work51');
  assert.equal(rows[pos.next].id, 'work47');
  assert.equal(cursor(rows, mark, rows[0].id).prev, -1);
  assert.equal(cursor(rows, mark, rows.at(-1).id).next, rows.length);
  assert.equal(cursor(rows.reverse(), mark, mark.id).index, 24);
  assert.equal(cursor(rows, null, mark.id), null);
  assert.equal(cursor(rows, mark, 'outside-filter'), null);
});

test('a removed favorite never skips its successor or wraps at either end', () => {
  const {cursor} = require('./gallery-window.cjs');
  const rows = [{id:'a'}, {id:'c'}];
  for (const index of [0,1,2]) {
    assert.deepEqual(cursor(rows, {index, id:'b'}, 'b'), {index:-1, prev:index-1, next:index});
  }
  assert.deepEqual(cursor([], {index:0,id:'a'}, 'a'), {index:-1, prev:-1, next:0});
});

for (const value of [null, undefined, 1, {}, {density: 'wide', pure: 'true', fields: 'title'}]) {
  test(`gallery display: safe defaults for ${JSON.stringify(value)}`, () => {
    const {displayOptions} = require('./gallery-window.cjs');
    const expected = {density: 'normal', pure: false,
      fields: ['title', 'category', 'date', 'tags', 'rating', 'model', 'excerpt']};
    assert.deepEqual(displayOptions(value), expected);
    displayOptions(value).fields.pop();
    assert.deepEqual(displayOptions(), expected);
  });
}

test('gallery display: keep hidden preferences in pure mode; ignore duplicate or unknown fields', () => {
  const {displayOptions} = require('./gallery-window.cjs');
  const pure = displayOptions({density: 'dense', pure: true, fields: ['date', 'date', 'title', '__proto__', null]});
  assert.deepEqual(pure, {density: 'dense', pure: true, fields: ['title', 'date']});
  assert.deepEqual(displayOptions({...pure, pure: false}).fields, pure.fields);
  assert.deepEqual(displayOptions({density: 'airy', fields: []}), {density: 'airy', pure: false, fields: []});
});
