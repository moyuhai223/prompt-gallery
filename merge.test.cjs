'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const {plan} = require('./merge.cjs');
const url = n => '/media/' + n.toString(16).padStart(32,'0');
const row = n => ({id:`work${n}`,name:`作品${n}`,cat:'自然',prompt:`描述${n}`,engine:`模型${n}`,
  time:n,images:[url(n)],memo:`备注${n}`,star:false,tags:'旅行，海岸',rating:n});

test('merge: primary identity, prompt and input order survive without mutating the originals', () => {
  const sources = [row(3),row(2),row(1)];
  sources[0].star = true;
  sources[0].tags = '海岸, 云， 云 ';
  sources[1].images.push(url(7));
  const original = structuredClone(sources);
  const result = plan(sources,'work2');
  assert.deepEqual(sources,original);
  const {row:r,remove} = result;
  assert.deepEqual(remove,['work3','work1']);
  for (const k of ['id','time','name','cat','prompt','engine','rating']) assert.equal(r[k],sources[1][k]);
  assert.deepEqual(r.images,[2,7,3,1].map(url));
  assert.equal(r.tags,'旅行，海岸，云');assert.equal(r.star,true);
  assert.match(r.memo,/^备注2\n\n【合并时 · 图 3】作品3/);
  for (const s of [sources[0],sources[2]]) for (const k of ['name','prompt','engine','memo']) assert(r.memo.includes(s[k]));
});
test('merge: cover promotion and exact reference deduplication keep source numbers aligned', () => {
  const a = row(1), b = {...row(2),images:[url(2),url(1),url(2),url(3)],negative:'眩光',params:'16:9'};
  const {row:r,duplicates} = plan([a,b],a.id,url(3));
  assert.deepEqual(r.images,[3,1,2].map(url));assert.equal(duplicates,2);
  assert.match(r.memo,/图 3、2、1/);assert.match(r.memo,/反向提示词：眩光/);assert.match(r.memo,/生成参数：16:9/);
  assert.deepEqual(plan([a,b],a.id,url(4)).row.images,[1,2,3].map(url));
  assert.equal(plan([a,{...b,images:[url(1)]}],a.id).row.images.length,1);
});
test('merge: do not silently truncate a selection or accept an invalid main, demo or external URL', () => {
  const a = row(1), b = row(2);
  for (const group of [[],[a],[a,a],[a,{...b,demo:true}],[a,{...b,images:[]}],[a,{...b,images:['https://invalid.test/a.png']}],Array.from({length:21},(_,i)=>row(i+1))]) {
    assert.throws(()=>plan(group,a.id));
  }
  assert.throws(()=>plan([a,b],'unselected'));
  a.images=Array.from({length:20},(_,i)=>url(100+i));
  assert.throws(()=>plan([a,b],a.id),/21 张/);
  b.images=[a.images[0]];assert.equal(plan([a,b],a.id).row.images.length,20);
});
