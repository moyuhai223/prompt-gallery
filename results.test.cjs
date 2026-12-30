'use strict';
const {test}=require('node:test');
const assert=require('node:assert/strict');
const {plan,visible,reconcile}=require('./results.cjs');
const pair=[0,1].map(i=>({b:{prompt:`prompt${i}`},j:{work:`work${i}`,model:`model${i}`},name:`name${i}`,cat:`cat${i}`,params:`params${i}`,url:`url${i}`}));
const opts={cat:'人像',tags:'A,B',name:'跨批次',id:'merged',cover:1};
test('result gallery filters private successes and expiring unsaved jobs',()=>{
  const group={created:500,prompt:'蓝色海湾',jobs:['done','done','done','failed','done'].map((state,id)=>({state,id,model:'Vista',available:id!==4,inLibrary:id===1,inTrash:id===2}))};
  const query=(scope,q='',offset=0)=>visible([group],q,scope,500000+6*86400000+offset,j=>!j.inLibrary&&!j.inTrash).map(x=>x.j.id);
  assert.deepEqual(query('all','vIsta'),[0,1,2]);assert.deepEqual(query('open','海湾'),[0]);assert.deepEqual(query('saved'),[1]);assert.deepEqual(query('trash'),[2]);
  assert.deepEqual(query('soon','',-1),[]);assert.deepEqual(query('soon'),[0]);assert.deepEqual(query('open','其他'),[]);
});
test('separate works preserve per-batch details with optional category override',()=>{
  const rows=plan('separate',pair,{...opts,cat:''},5);
  assert.equal(rows.length,2);assert.equal(rows[1].cat,'cat1');assert.equal(rows[0].id,'work0');assert.equal(rows[1].params,'params1');assert.equal(rows[1].tags,'A,B');
  assert.equal(plan('separate',pair,opts,5)[0].cat,'人像');
});
test('merge uses chosen cover and tracks every prompt in display order',()=>{
  const [row]=plan('merge',pair,opts,4);assert.deepEqual(row.images,['url1','url0']);assert.equal(row.id,'merged');assert.equal(row.prompt,'prompt1');assert.equal(row.engine,'model1');
  assert.match(row.memo,/图 1 · model1 · params1\nprompt1\n\n图 2 · model0 · params0\nprompt0/);
});
test('append preserves creative fields, incoming order and original object',()=>{
  const target={name:'保留',tags:'old',images:['a'],prompt:'old',star:true,memo:'notes'};
  const [row]=plan('append',pair,{target},4);assert.deepEqual(row.images,['a','url0','url1']);assert.equal(row.prompt,'old');assert.equal(row.tags,'old');assert(row.star);
  assert.match(row.memo,/^notes\n\n图 2/);assert.deepEqual(target.images,['a']);assert.equal(target.memo,'notes');
});
test('no truncation, duplicates, empty merges or demo writes',()=>{
  const group=Array.from({length:21},(_,i)=>({...pair[0],j:{work:`job${i}`},url:`image${i}`}));
  assert.equal(plan('merge',group.slice(0,20),opts,1)[0].images.length,20);
  for(const entries of [[],[pair[0]],group,[pair[0],pair[0]]])assert.throws(()=>plan('merge',entries,opts,1));
  for(const target of [null,{demo:true,images:['a']},{images:Array(19).fill('x')}])assert.throws(()=>plan('append',pair,{target},1));
});

const queue=[0,1,2,3].map(i=>({work:`image${i}`,attempt:1,state:'done',available:true}));
test('viewer keeps filtered order and current job when new results arrive',()=>{
  const list=[queue[2],queue[0],queue[3]];
  const current=reconcile(list,1,[...queue].reverse());
  assert.deepEqual(current,{jobs:list,at:1});
  assert.deepEqual(reconcile(list,1,[queue[0],queue[3]]),{jobs:[queue[0],queue[3]],at:0});
});
test('discard selects next, or previous at the end, and closes on empty',()=>{
  assert.deepEqual(reconcile(queue,1,[queue[0],queue[2],queue[3]]),{jobs:[queue[0],queue[2],queue[3]],at:1});
  assert.equal(reconcile(queue,3,queue.slice(0,3)).at,2);
  assert.deepEqual(reconcile(queue,1,[]),{jobs:[],at:-1});
});
test('viewer rejects changed attempts, failed and unavailable output',()=>{
  const live=[{...queue[0],attempt:2},{...queue[1],state:'failed'},{...queue[2],available:false},{...queue[3],inLibrary:true}];
  assert.deepEqual(reconcile(queue,2,live),{jobs:[live[3]],at:0});
});
