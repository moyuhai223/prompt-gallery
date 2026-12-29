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
