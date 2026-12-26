'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const {overview, series} = require('./dashboard.cjs');
const work = (id, time, engine, star = false) => ({id, time, engine, star, images: ['cover']});

test('empty personal state has no demo totals or phantom models', () => {
  assert.deepEqual(overview([]), {total: 0, images: 0, favorites: 0, modelCount: 0, ranking: [], recent: [], stars: []});
  assert.equal(series([], 30).length, 30);
  assert.ok(series([], 7).every(day => day.count === 0));
});

test('model labels, multi-image works and favorites are counted separately', () => {
  const rows = [work('a', 1, ' Model ', true), work('b', 3, 'Model'), work('c', 2, '__proto__'), work('d', 4, ' ')];
  rows[0].images.push('second');
  const result = overview(rows);
  assert.deepEqual([result.total, result.images, result.favorites, result.modelCount], [4, 5, 1, 2]);
  assert.deepEqual(result.ranking, [['Model', 2], ['__proto__', 1]]);
  assert.deepEqual(result.stars.map(v => v.id), ['a']);
});

test('four newest by creation time, stable ties, not by edit order, input untouched', () => {
  const rows = Array.from({length: 20}, (_, i) => work(String(i).padStart(2,'0'), i, 'X', i % 2 === 0));
  rows[0].updated = 1000;
  rows.push(work('00a', 19, 'X', true));
  const original = structuredClone(rows);
  const result = overview(rows);
  assert.deepEqual(result.recent.map(v => v.id), ['00a', '19', '18', '17']);
  assert.deepEqual(result.stars.map(v => v.id), ['00a', '18', '16', '14']);
  assert.equal(result.favorites, 11);
  assert.deepEqual(rows, original);
});

test('local midnight boundaries, leap day, selected range and next-day exclusion', () => {
  const today = new Date(2024, 2, 1, 20);
  const times = [new Date(2024, 1, 23, 23, 59), new Date(2024, 1, 24), new Date(2024, 1, 29, 23, 59, 59, 999), new Date(2024, 2, 1), new Date(2024, 2, 2)];
  const rows = times.map(time => ({time: +time}));
  const days = series(rows, 7, today);
  assert.deepEqual(days.map(d => d.count), [1, 0, 0, 0, 0, 1, 1]);
  assert.equal(series(rows, 30, today).reduce((n, d) => n+d.count, 0), 4);
  for (const day of days) assert.equal(day.count, rows.filter(r => r.time >= day.from && r.time < day.to).length);
});

test('calendar steps stay continuous over daylight-saving time changes', () => {
  for (const month of [2, 10]) {
    const today = new Date(2025, month, 12, 1);
    const rows = Array.from({length: 14}, (_, i) => ({time: +new Date(2025, month, 12-i, 23, 59)}));
    const days = series(rows, 14, today);
    assert.ok(days.every((d, i) => d.count === 1 && (!i || d.from === days[i-1].to)));
  }
});
