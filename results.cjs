'use strict';
// A result is identified by a private job UUID AND its attempt, not a position.
const resultTools = (() => {
  const limit = 20;
  const identity = j => `${j.work}:${j.attempt}`;
  const key = ({j}) => identity(j);
  const modes = {separate:'分别入库', merge:'合并入库', append:'追加到作品'};
  const fold = s => s.toLocaleLowerCase();
  function visible(batches, term, scope, now, savable) {
    const match = fold(term.trim());
    return batches.flatMap(b => b.jobs.map(j => ({b,j}))).filter(({b,j}) => {
      if (j.state !== 'done' || j.available === false) return false;
      if (match && !fold([b.prompt,j.model,j.label].join(' ')).includes(match)) return false;
      if (scope === 'open') return savable(j);
      if (scope === 'soon') return savable(j) && b.created*1000 + 6*86400000 <= now;
      if (scope === 'saved') return j.inLibrary;
      if (scope === 'trash') return j.inTrash && !j.inLibrary;
      return scope === 'all';
    });
  }
  function plan(mode, entries, {name,cat,tags,cover,target,id}, now) {
    if (!Object.hasOwn(modes,mode) || !entries.length || entries.length>limit ||
        entries.some(e => !e.url || !e.j.work) || new Set(entries.map(e=>e.j.work)).size!==entries.length)
      throw Error('请选择 1–20 张不同的生成结果。');
    const single = e => ({id:e.j.work, name:e.name, cat:cat||e.cat, prompt:e.b.prompt,
      engine:e.j.model, params:e.params, tags, memo:'', negative:'', images:[e.url], time:now, updated:now, star:false});
    if (mode==='separate') return entries.map(single);
    let base, ordered;
    if (mode==='append') {
      if (!target || target.demo || !target.images?.length || target.images.length+entries.length>limit)
        throw Error('请选择现有作品，追加后总数不能超过 20 张。');
      base=target;ordered=entries;
    } else {
      if (entries.length<2 || !entries[cover] || !name?.trim() || !cat || !id) throw Error('请确认标题、分类和封面。');
      ordered=[entries[cover],...entries.filter((_,i)=>i!==cover)];
      base={...single(ordered[0]), id, name:name.trim(), images:[]};
    }
    const notes=ordered.map(({b,j,params},i)=>`图 ${base.images.length+i+1} · ${j.model} · ${params}\n${b.prompt}`);
    return [{...base, updated:now, images:base.images.concat(ordered.map(e=>e.url)),
      memo:[base.memo,...notes].filter(Boolean).join('\n\n')}];
  }
  const available=j=>j.state==='done'&&j.available!==false;
  const ref=({work,attempt})=>({work,attempt});
  // Keep the order seen on opening. Polls can remove unavailable results,
  // but a freshly finished job must never move the user's current picture.
  function reconcile(queue,at,live){
    const index=new Map(live.filter(available).map(j=>[identity(j),j]));
    const matched=queue.map(j=>index.get(identity(j)));
    const before=matched.slice(0,at).filter(Boolean).length;
    const jobs=matched.filter(Boolean);
    return {jobs,at:Math.min(before,jobs.length-1)};
  }
  function mountViewer({batches,source,busy,changed}){
    const light=$('jobLight'),confirm=$('discardResult'),remove=$('jobRemove');
    const ids={zoom:'jobLight',big:'jobFull',lightTitle:'jobFullName',lightStatus:'jobStatusText',lightProgress:'jobLoadProgress'};
    const viewer=pictureViewer.mount(id=>$(ids[id]||id.replace(/^light/,'job')),step);
    let jobs=[],at=0,removing=false,chosen=null;
    const live=()=>batches().flatMap(b=>b.jobs);
    function position(j){
      $('jobPosition').textContent=`任务 ${j.id} · ${j.inLibrary?'已入库':j.inTrash?'回收站':'未入库'}`;
    }
    function display(original){
      const j=jobs[at],src=source(j);
      $('jobDownload').href=src;position(j);
      viewer.show({src,thumb:src+'&thumb=1',title:j.model,number:at+1,count:jobs.length},original);
    }
    function open(j,list){
      if(removing||light.open)return;
      jobs=reconcile(list,0,live()).jobs;
      at=jobs.findIndex(x=>identity(x)===identity(j));
      if(at<0){toast('临时图已清理，请刷新核对。');return}
      showDialog('jobLight');display(true);
    }
    function step(by){
      if(jobs.length<2||confirm.open||removing)return;
      at=(at+by+jobs.length)%jobs.length;display(false);
    }
    function update(){
      if(!light.open||removing)return;
      const before=jobs[at],current=reconcile(jobs,at,live());
      jobs=current.jobs;at=current.at;
      if(!jobs.length||identity(before)!==identity(jobs[at])){
        if(confirm.open)confirm.close();
        if(!jobs.length){light.close();return}
        display(false);return;
      }
      position(jobs[at]);
      $('jobPage').textContent=`${at+1} / ${jobs.length}`;
      $('jobPrev').hidden=$('jobNext').hidden=jobs.length<2;
    }
    light.addEventListener('keydown',e=>{
      if(e.ctrlKey||e.metaKey||e.altKey||!['ArrowLeft','ArrowRight'].includes(e.key))return;
      e.preventDefault();step(e.key==='ArrowRight'?1:-1);
    });
    light.addEventListener('close',()=>{if(!light.open){jobs=[];$('jobDownload').removeAttribute('href')}});
    remove.onclick=()=>{
      if(removing||busy()||!jobs[at])return;
      chosen=jobs[at];$('discardThumb').src=source(chosen)+'&thumb=1';
      $('discardModel').textContent=`${chosen.model} · 任务 ${chosen.id}`;
      $('discardStatus').textContent=chosen.inLibrary?'已入库，作品中的图片会保留。':chosen.inTrash?'回收站中的作品会保留。':'尚未入库，请先下载需要保留的原图。';
      $('discardError').hidden=true;showDialog('discardResult');
    };
    $('discardCancel').onclick=()=>confirm.close();
    confirm.addEventListener('cancel',e=>{if(removing)e.preventDefault()});
    confirm.addEventListener('click',e=>{if(removing&&e.target===confirm)e.stopImmediatePropagation()},true);
    confirm.addEventListener('close',()=>{if(!confirm.open){chosen=null;$('discardThumb').removeAttribute('src')}});
    $('discardConfirm').onclick=async()=>{
      const j=chosen;if(removing||!j||busy()||!confirm.open)return;
      removing=true;$('discardConfirm').disabled=$('discardCancel').disabled=true;
      $('discardConfirm').textContent='删除中…';
      try{
        await api('jobs/discard',ref(j));
        for(const item of live())if(identity(item)===identity(j))item.available=false;
        confirm.close();
      }catch(e){
        $('discardError').hidden=false;
        $('discardError').textContent=e.status&&!e.uncertain?e.message:'删除未确认，请关闭后刷新核对。';
      }finally{
        removing=false;$('discardConfirm').disabled=$('discardCancel').disabled=false;
        $('discardConfirm').textContent='确认删除';changed();
      }
    };
    function reset(){if(confirm.open)confirm.close();if(light.open)light.close();jobs=[]}
    return {open,update,reset};
  }
  function mount({batches,now,savable,stamp,source,savePlan,title,busy,save,changed}) {
    const viewer=mountViewer({batches,source,busy,changed});
    let zipOnly=false,transfer=null;
    const canSelect=j=>zipOnly?available(j):savable(j);
    const box=$('resultGallery'),groups=$('resultGroups'),dialog=$('resultImport');
    const picked=new Set(),choices=new Map(),previews=new Map();
    let shown=[],lastRender='',mode='',cover=0,selection=[],pending=false,blocked=false,session=null;
    const targets=()=>items.filter(r=>!r.demo && r.images?.length);
    const note=text=>{const n=$('resultInfo');n.textContent=text;n.hidden=!text};
    const progress=(text,warn=false)=>{const n=$('importProgress');n.textContent=text;n.classList.toggle('jobWarn',warn)};
    const thumb=({j})=>{
      const img=el('img','');img.loading='lazy';img.decoding='async';img.alt='';
      img.onerror=()=>{img.alt='预览不可用';img.classList.add('rgBroken')};
      img.src=source(j)+'&thumb=1';return img;
    };
    function zipStatus(text,warn=false){
      const status=$('resultZipStatus');status.hidden=!text;status.textContent=text;status.classList.toggle('jobWarn',warn);
    }
    function purpose(download){
      if(transfer||pending)return;
      zipOnly=download;zipStatus('');note('');paint();
    }
    $('resultImportMode').onclick=()=>purpose(false);
    $('resultZipMode').onclick=()=>purpose(true);
    $('resultZip').onclick=async()=>{
      if(transfer||busy()||!picked.size||pending)return;
      const index=new Map(shown.map(e=>[key(e),e.j]));
      const selected=[...picked].map(id=>index.get(id));
      if(selected.some(j=>!j||!available(j))){paint();return}
      const task=transfer=new AbortController(),account=owner;
      sync();zipStatus(`正在打包 ${selected.length} 张原图…`);
      try{
        const response=await fetch('/api/jobs/export',{method:'POST',signal:task.signal,
          headers:{'Content-Type':'application/json','X-Owner':String(account),'X-Prompt':'1'},
          body:JSON.stringify({results:selected.map(ref)})});
        if(response.status===401){pwaSession.restart();return}
        const type=response.headers.get('Content-Type')||'';
        if(!response.ok||!type.startsWith('application/zip')){
          const msg=type.startsWith('text/plain')?(await response.text()).trim().slice(0,160):'';
          throw Error(msg||'原图打包失败，请刷新重试。');
        }
        const blob=await response.blob(),size=Number(response.headers.get('Content-Length'));
        if(!blob.size||(size&&!response.headers.has('Content-Encoding')&&size!==blob.size))throw Error('压缩包不完整，请重试。');
        if(transfer!==task||account!==owner)return;
        saveBlob(blob,'prompt-results.zip');zipStatus(`已请求下载 ${selected.length} 张原图，请在浏览器下载列表中查看。`);
      }catch(e){if(transfer===task)zipStatus(e instanceof TypeError?'网络中断，请刷新后重新下载。':e.message,true)}
      finally{if(transfer===task){transfer=null;sync()}}
    };
    function sync(){
      const n=picked.size,order=new Map([...picked].map((id,i)=>[id,i+1]));
      let canPick=0;
      for(const [id,{pick,j}] of choices){
        const rank=order.get(id),can=canSelect(j);
        if(can)canPick++;
        press(pick,!!rank);pick.disabled=!can||(!rank&&n===limit);
        pick.textContent=rank||(!can?(j.inLibrary?'已入库':'回收站'):'');
        pick.setAttribute('aria-label',`${can?'选择':j.inLibrary?'已入库':'回收站'} · 任务 ${j.id} · ${j.model}`);
        pick.title=rank?'取消选择':!can?pick.textContent:n===limit?'每次最多 20 张':'选择图片';
        pick.parentElement.classList.toggle('rgSelected',!!rank);
      }
      box.dataset.download=String(zipOnly);
      press($('resultZipMode'),zipOnly);press($('resultImportMode'),!zipOnly);
      $('resultZipMode').disabled=$('resultImportMode').disabled=!!transfer;
      box.querySelector('.rgActions').hidden=zipOnly;
      $('resultZip').disabled=!n||!!transfer||busy();
      $('resultZip').textContent=transfer?'打包中…':'下载 ZIP';
      $('resultChosen').textContent=`已选 ${n} / ${limit}`;
      $('resultCount').textContent=`${shown.length} 张结果 · ${canPick} 张可选`;
      $('resultAll').textContent=canPick>limit?'选满 20 张':zipOnly?'全选可下载':'全选可入库';
      $('resultAll').disabled=!canPick||n===Math.min(limit,canPick);
      $('resultClear').disabled=!n;
      $('resultSeparate').disabled=!n||busy();$('resultMerge').disabled=n<2||busy();
      $('resultMerge').title=n<2?'至少选择 2 张图片':'合并为一件新作品';
      const hasTarget=items.some(r=>!r.demo&&r.images?.length);
      $('resultAppend').disabled=!n||busy()||!hasTarget;
      $('resultAppend').title=hasTarget?'保留原作品封面和内容':'作品库暂无可追加的作品';
    }
    function card(entry,i){
      const {j}=entry,id=key(entry),tile=el('article','rgTile');
      const zoom=el('button','rgPicture');zoom.type='button';zoom.setAttribute('aria-label',`查看原图 ${i} · ${j.model}`);
      zoom.onclick=()=>viewer.open(j,shown.map(e=>e.j));
      if(!previews.has(id))previews.set(id,thumb(entry));
      zoom.append(previews.get(id));
      const pick=el('button','rgPick');pick.type='button';pick.dataset.pick=j.id;
      pick.onclick=()=>{if(picked.has(id))picked.delete(id);else if(picked.size<limit&&canSelect(j))picked.add(id);note('');sync()};
      const model=el('span','rgModel',j.model);model.title=j.model;
      tile.append(zoom,pick,model);choices.set(id,{j,pick});return tile;
    }
    function paint(){
      viewer.update();
      if(box.hidden)return;
      const clock=now();shown=visible(batches(),val('resultSearch'),val('resultScope'),clock,savable);
      const available=new Set(shown.filter(e=>canSelect(e.j)).map(key));
      for(const id of picked)if(!available.has(id)){picked.delete(id);if(!pending)note('已移除不可用或不在当前筛选中的选择。')}
      const sign=JSON.stringify(shown.map(e=>[key(e),e.j.inLibrary,e.j.inTrash,Math.floor(clock/60000)]));
      if(sign!==lastRender || !groups.childElementCount){
        lastRender=sign;choices.clear();const list=document.createDocumentFragment();
        const live=new Set(batches().flatMap(b=>b.jobs.filter(j=>j.state==='done'&&j.available!==false).map(j=>identity(j))));
        for(const [id,img] of previews)if(!live.has(id)||img.classList.contains('rgBroken'))previews.delete(id);let group,grid;
        if(!shown.length)list.append(el('p','rgEmpty',val('resultSearch')||val('resultScope')!=='all'?'没有匹配的结果，请调整筛选条件。':'暂无成功的生成结果。生成完成后，可在这里跨批次选图。'));
        shown.forEach((e,i)=>{
          if(group!==e.b){
            group=e.b;const head=el('div','rgHead'),caption=el('strong','',group.prompt);caption.title=group.prompt;
            const ttl=studioTools.retention(group,clock,savable);
            const when=el('span',ttl.urgent?'jobWarn':'',ttl.urgent?(ttl.left<=0?'待清理':'剩余 '+studioTools.remaining(ttl.left)):stamp(group.created*1000));
            when.title=`提交于 ${stamp(group.created*1000)} · 保留至 ${stamp(ttl.until)}`;
            head.append(caption,when);grid=el('div','rgGrid');list.append(head,grid);
          }
          grid.append(card(e,i+1));
        });
        groups.replaceChildren(list);
      }
      sync();
    }
    function reset(){
      viewer.reset();transfer?.abort();transfer=null;zipOnly=false;zipStatus('');
      picked.clear();choices.clear();previews.clear();shown=[];lastRender='';groups.replaceChildren();note('');
      $('resultSearch').value='';$('resultScope').value='all';
    }
    function validate(){
      const target=targets().find(r=>r.id===val('importTarget'));
      const count=selection.length,total=(target?.images.length||0)+count;
      let valid=true;
      if(mode==='append'){
        valid=!!target&&total<=limit;
        $('importCapacity').textContent=target?`原有 ${target.images.length} 张 + 新增 ${count} 张 = ${total} 张${valid?'':'，超过 20 张上限'}`:'请选择一件作品。';
        $('importCapacity').classList.toggle('jobWarn',!!target&&!valid);
      }else if(mode==='merge')valid=!!val('importName');
      $('importConfirm').disabled=!valid||pending||blocked;
      return valid;
    }
    function listTargets(){
      const select=$('importTarget'),q=fold(val('importQuery'));
      const found=targets().filter(r=>fold([r.name,r.cat,r.tags].join(' ')).includes(q)).sort((a,b)=>b.updated-a.updated);
      select.replaceChildren(new Option(found.length?'请选择作品':'没有匹配的作品',''));
      for(const r of found)select.add(new Option(`${r.name} · ${r.cat} · ${r.images.length} 张`,r.id));
      validate();
    }
    function chooseCover(n){
      cover=n;
      [...$('importStrip').children].forEach((btn,i)=>{press(btn,i===cover);btn.lastChild.textContent=i===cover?'封面':i+1});
    }
    function open(next){
      if(zipOnly||busy()||pending||dialog.open)return;
      const index=new Map(shown.map(e=>[key(e),e]));
      selection=savePlan([...picked].map(id=>index.get(id)).filter(Boolean));
      if(!selection.length||selection.length!==picked.size||selection.length>limit||(next==='merge'&&selection.length<2)){paint();return}
      mode=next;cover=0;blocked=false;session={owner,rev};progress('');
      const merge=mode==='merge',append=mode==='append',n=selection.length;
      $('importTitle').textContent=modes[mode];
      $('importIntro').textContent=merge?`将 ${n} 张图片合成一件作品。点击缩略图选择封面。`:append?`将 ${n} 张图片按选择顺序添到已有作品末尾。`:`将新建 ${n} 件作品，分别保留各自的标题、提示词和参数。`;
      $('importHint').textContent=append?'原封面和提示词不变，新图片的来源写入备注。保存后会保留旧版本，并撤销这件作品的分享链接和广场投稿。':merge?'封面图的提示词和模型用于新作品，每张图的提示词、模型和参数都保存在备注中。':'分类和标签可统一设置。入库不会重新生图，也不会清理临时结果。';
      $('importNew').hidden=append;$('importExisting').hidden=!append;$('importNameField').hidden=!merge;
      $('importName').value=Array.from(title(selection[0].b)).slice(0,96).join('');$('importTags').value='';
      const cat=$('importCategory');cat.replaceChildren();if(!merge)cat.add(new Option('沿用各批次分类',''));
      for(const c of cats.slice(1))cat.add(new Option(c,c));if(merge)cat.value=selection[0].cat;
      $('importQuery').value='';if(append)listTargets();else $('importTarget').replaceChildren();
      const strip=$('importStrip');strip.replaceChildren();selection.forEach((e,i)=>{
        const item=el(merge?'button':'div','rgPreview');item.title=e.j.model+' · '+e.b.prompt;
        if(merge){item.type='button';item.setAttribute('aria-label',`用第 ${i+1} 张作封面`);item.onclick=()=>chooseCover(i)}
        item.append(thumb(e),el('span','',i+1));strip.append(item);
      });
      if(merge)chooseCover(0);
      $('importConfirm').textContent=append?'确认追加':'确认入库';validate();showDialog('resultImport');dialog.scrollTop=0;strip.scrollLeft=0;
    }
    function lock(value){
      pending=value;for(const ctrl of dialog.querySelectorAll('button,select,input'))ctrl.disabled=value;
      validate();
    }
    async function confirmImport(){
      if(pending||blocked||busy()||!dialog.open||!validate())return;
      const options={cover,name:val('importName'),cat:val('importCategory'),tags:val('importTags'),
        target:targets().find(r=>r.id===val('importTarget')),id:mode==='merge'?uid():null};
      const count=selection.length;lock(true);
      try{
        await save(session,selection,loaded=>plan(mode,loaded,options,Date.now()),progress);
        picked.clear();dialog.close();
        note(mode==='append'?`已追加 ${count} 张到「${options.target.name}」`:`已入库 ${count} 张 · 新建 ${mode==='merge'?1:count} 件作品`);
        $('jobOutput').scrollTop=0;
      }catch(e){blocked=true;progress((e.message||'未能确认入库结果')+' 请关闭确认框，刷新核对后再试。',true)}
      finally{lock(false);paint()}
    }
    $('resultScope').onchange=$('resultSearch').oninput=()=>{note('');paint()};
    $('resultAll').onclick=()=>{for(const e of shown)if(canSelect(e.j)&&picked.size<limit)picked.add(key(e));note('');sync()};
    $('resultClear').onclick=()=>{picked.clear();note('');sync()};
    $('resultSeparate').onclick=()=>open('separate');$('resultMerge').onclick=()=>open('merge');$('resultAppend').onclick=()=>open('append');
    $('importName').oninput=$('importTarget').onchange=validate;$('importQuery').oninput=listTargets;
    $('importConfirm').onclick=confirmImport;
    $('importClose').onclick=$('importCancel').onclick=()=>{if(!pending)dialog.close()};
    dialog.addEventListener('cancel',e=>{if(pending)e.preventDefault()});
    dialog.addEventListener('click',e=>{if(e.target===dialog&&pending)e.stopImmediatePropagation()},true);
    dialog.addEventListener('close',()=>{selection=[];session=null;$('importStrip').replaceChildren();$('importTarget').replaceChildren()});
    return {paint,reset,view:viewer.open};
  }
  return {mount,visible,plan,reconcile};
})();
if(typeof module!=='undefined')module.exports=resultTools;
