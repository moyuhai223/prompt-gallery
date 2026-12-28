'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const {project, pair} = require('./viewer.cjs');
const center = {x: 0, y: 0}, fit = {scale: 1, ...center};
const portrait = {w: 1200, h: 800, iw: 600, ih: 1200};

test('wheel zoom preserves the selected pixel, not the viewport center', () => {
  const p = {x: 25, y: -80};
  const square = {w: 800, h: 800, iw: 1600, ih: 1600};
  const next = project(fit, 2, p, p, square);
  assert.deepEqual(next, {scale: 2, x: -25, y: 80});
  assert.deepEqual(project(next, 1, p, p, square), fit);
});
test('portrait and landscape drags cannot reveal space beyond the fitted edge', () => {
  const far = {x: 8000, y: -9000};
  assert.deepEqual(project(fit, 2, center, far, portrait), {scale: 2, x: 0, y: -400});
  assert.deepEqual(project(fit, 5, center, far, portrait), {scale: 5, x: 400, y: -1600});
  assert.deepEqual(project(fit, 2, center, far, {w: 800, h: 1200, iw: 1200, ih: 600}), {scale: 2, x: 400, y: 0});
});
test('pinch follows a moving midpoint, and coincident fingers stay finite', () => {
  const p = pair({x: -45, y: -60}, {x: 45, y: 60});
  const q = pair({x: -90, y: -80}, {x: 90, y: 160});
  assert.deepEqual(project(fit, q.span / p.span, p, q, portrait), {scale: 2, x: 0, y: 40});
  assert.equal(pair(p,p).span, 1);
});
test('resize re-clamps, reset removes pan and missing dimensions are safe', () => {
  const pan = {scale: 4, x: 600, y: -500};
  assert.deepEqual(project(pan, 4, center, center, portrait), {scale: 4, x: 200, y: -500});
  assert.deepEqual(project(pan, .4, center, center, portrait), fit);
  assert.deepEqual(project(pan, 9, center, center, {...portrait, ih: 0}), {scale: 5, ...center});
});
