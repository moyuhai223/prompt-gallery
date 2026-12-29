'use strict';
const {test}=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');

// Exercise the actual studio code without a browser, storage or a provider.
function createStudio(){
  const elements=new Map();
  const $=name=>{
    if(!elements.has(name))elements.set(name,{
      value:'',dataset:{},options:[],parentElement:{},append(){},
      replaceChildren(...items){this.options=items;this.value=items[0]?.value||''}
    });
    return elements.get(name);
  };
  const context={$,val:name=>$(name).value,el:()=>$('label'),Option:function(label,value){this.value=value;this.text=label}};
  const source=fs.readFileSync(path.join(__dirname,'studio.js'),'utf8');
  return {$,tools:vm.runInNewContext(source+'\nstudioTools',context)};
}
function createOptions(){
  const {$,tools:{options}}=createStudio();
  return (capabilities,preference)=>{
    options(capabilities.map(c=>({capabilities:c})),preference);
    return {value:$('jobSize').value,choices:$('jobSize').options.map(o=>o.value)};
  };
}

test('new drawings and edits prefer auto, even for custom lists with auto last',()=>{
  const sizes=createOptions(),custom=Object.freeze(['1536x1024','1024x1024','auto']);
  for(const mode of ['generate','edit','both']){
    assert.equal(sizes([{mode}]).value,'auto');
    assert.deepEqual(sizes([{mode,sizes:custom}]),{value:'auto',choices:['auto','1536x1024','1024x1024']});
  }
});
test('restrict to the intersection and restore auto when supported again',()=>{
  const sizes=createOptions(),fixed={sizes:['1024x1536']};
  assert.deepEqual(sizes([{},fixed]),{value:'1024x1536',choices:['1024x1536']});
  assert.deepEqual(sizes([fixed,{sizes:['auto']}]),{value:'',choices:[]});
  assert.equal(sizes([{}]).value,'auto');
});
test('manual or saved dimensions override auto only while available',()=>{
  const sizes=createOptions();
  assert.equal(sizes([{}],'1536x1024').value,'1536x1024');
  assert.equal(sizes([{sizes:['1024x1024','auto']}],'1536x1024').value,'auto');
  assert.equal(sizes([{sizes:['1152x864','1024x1024']}],'auto').value,'1152x864');
});

const draftPolicy=()=>createStudio().tools.draftPolicy();
const batch=(id,...states)=>({id,jobs:states.map(state=>({state}))});
test('only a fully successful batch may release its unchanged draft, exactly once',()=>{
  const policy=draftPolicy();policy.submit(1,7,true);
  for(const state of ['queued','running','failed'])assert.equal(policy.completed([batch(1,'done',state)],7),false);
  const retry=[batch(1,'done','done')];
  assert.equal(policy.completed(retry,7),true);
  assert.equal(policy.completed(retry,7),false);
});
test('cancel, a new draft, a second submit and continuous editing protect the references',()=>{
  const policy=draftPolicy(),success=[batch(1,'done')];
  policy.submit(1,4,true);assert.equal(policy.completed([batch(1,'cancelled')],4),false);
  policy.submit(1,4,true);assert.equal(policy.completed(success,5),false);
  policy.submit(1,5,true);policy.submit(2,5,true);
  assert.equal(policy.completed([...success,batch(2,'running')],5),false);
  policy.keep();assert.equal(policy.completed([batch(2,'done')],5),false);
  policy.submit(1,5,false);assert.equal(policy.completed(success,5),false);
});


test('relative windows use the server clock and invalid choices never become all',()=>{
  const {cleanupRange:range}=createStudio().tools,now=1798544800123;
  for(const h of [24,72,120]){
    const r=range(String(h),'','',now);
    assert.equal(r.from,0);assert.equal(r.until,Math.floor(now/1000)-h*3600);
  }
  assert.equal(range('all','','',now).until,Math.floor(now/1000)+1);
  for(const key of ['', '0', 'undefined','25','dates'])assert.equal(range(key,'','',now),null);
  assert.equal(range('all','','',NaN),null);
});
test('custom cleanup dates use inclusive local calendar days, never invalid rollovers',()=>{
  const {cleanupRange:range}=createStudio().tools,now=Date.now();
  for(const [start,end] of [['2026-12-29','2026-12-28'],['','2026-12-29'],['2026-02-29','2026-03-01'],['2026-12-28','']])assert.equal(range('dates',start,end,now),null);
  const today=range('dates','2026-03-08','2026-03-08',now);
  assert.equal(today.from,new Date(2026,2,8).getTime()/1000);assert.equal(today.until,new Date(2026,2,9).getTime()/1000);
  const leap=range('dates','2028-02-29','2028-03-01',now);
  assert.equal(leap.until,new Date(2028,2,2).getTime()/1000);
});
test('countdown never reports time left after expiry or rounds a minute up to an hour',()=>{
  const {remaining}=createStudio().tools;
  assert.equal(remaining(-1),'已到期');assert.equal(remaining(0),'已到期');
  assert.equal(remaining(59999),'不足 1 分钟');assert.equal(remaining(60000),'1 分钟');
  assert.equal(remaining(3599999),'59 分钟');assert.equal(remaining(3600000),'1 小时');assert.equal(remaining(3660000),'1 小时 1 分钟');
});
test('expiry warning counts only successful unsaved output starting exactly 24h before removal',()=>{
  const {retention}=createStudio().tools,created=1798544800,now=created*1000+6*86400000;
  const group={created,jobs:[{state:'done',saved:true},{state:'failed'},{state:'done'}]};
  const check=at=>retention(group,at,j=>j.state==='done'&&!j.saved);
  assert.equal(check(now-1).urgent,false);assert.equal(check(now).urgent,true);assert.equal(check(now).unsaved,1);
  assert.equal(check(now+86400000).left,0);group.jobs[2].saved=true;assert.equal(check(now).urgent,false);
});

test('cleanup preview excludes partial, unexpected and out-of-window batches, counts bytes once',()=>{
  const {cleanupPreview}=createStudio().tools,canSave=j=>j.state==='done'&&!j.saved;
  const row=(created,extra,cleanupBytes)=>({created,cleanupBytes,jobs:[{state:'done'},{state:'done',saved:true},{state:extra}]});
  const all=[row(1,'failed',7),row(2,'cancelled',211),row(3,'failed',89),row(4,'running',90),row(4,'queued',90),row(4,'other',7),row(5,'failed',33)];
  const result=cleanupPreview(all,{from:2,until:5},canSave);
  assert.equal(result.rows.length,2);assert.equal(result.unsaved,2);assert.equal(result.bytes,300);
  assert.equal(cleanupPreview(all,null,canSave).rows.length,0);
  assert.equal(cleanupPreview([row(2,'failed')],{from:1,until:3},canSave).bytes,null);
});
test('quick filters narrow the exact individual jobs eligible for saving across batches',()=>{
  const {historySelection}=createStudio().tools,now=1798544800000;
  const done=(model,extra)=>({model,state:'done',...extra});
  const old={created:now/1000-6*86400,jobs:[done('A'),done('B'),done('A',{saved:true}),{model:'A',state:'failed'}]};
  const recent={created:old.created+1,jobs:[done('A'),{model:'A',state:'running'}]};
  const select=(mode,time=now)=>historySelection([old,recent],time,mode,(b,j)=>j.model==='A',j=>j.state==='done'&&!j.saved);
  assert.equal(select('all').rows[0].matches.length,3);assert.equal(select('all').picks.length,2);
  assert.equal(select('unsaved').rows.length,2);assert.equal(select('unsaved').rows[1].matches.length,1);
  const due=select('urgent');assert.equal(due.rows.length,1);assert.equal(due.unsaved,2);assert.equal(due.urgent,1);
  assert.equal(due.picks.length,1);assert.equal(due.picks[0].j,old.jobs[0]);assert.equal(select('urgent',now-1).rows.length,0);
  old.jobs[0].saved=true;assert.equal(select('urgent').picks.length,0);assert.equal(select('unsaved').picks[0].b,recent);
});
