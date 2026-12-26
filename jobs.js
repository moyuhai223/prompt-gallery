// Only the create and retry actions enqueue paid work. Polls read private metadata;
// thumbnails are fetched separately, and references never go into user presets.
(() => {
 const panel=$('jobDialog'),form=$('jobForm'),picker=$('drawPresets'),grid=$('jobCards');
 const money=cents=>'¥'+(cents/100).toFixed(2), source=job=>'/api/jobs/image?work='+encodeURIComponent(job.work);
 const live=job=>job.state==='running'||job.state==='queued';
 const saved=job=>items.some(item=>item.id===job.work),savable=job=>job.state==='done'&&!saved(job);
 const selected=()=>models.filter(p=>p.check.checked),active=()=>batches.find(b=>b.id===currentID);
 const dateLabel=b=>new Date(b.created*1000).toLocaleString('zh-CN',{month:'numeric',day:'numeric',hour:'2-digit',minute:'2-digit'});
 let models=[],batches=[],refs=[],currentID=0,configRev=0,epoch=0,poll,serial=0;
 let uploading=false,submitting=false,saving=false,usage=null;
 const report=e=>{$('jobError').textContent=e.message||String(e)};
 function tab(past,scroll=true){
  press($('jobsNow'),!past);press($('jobsPast'),past);
  $('jobQueue').hidden=past;$('jobHistory').hidden=!past;
  if(scroll){$('jobOutput').scrollTop=0;mobilePage(true)}
 }
 function mobilePage(results){
  panel.dataset.results=String(results);$('jobMobile').textContent=results?'改参数':'看结果';
  if(matchMedia('(max-width:760px)').matches)panel.scrollTop=0;
 }
 $('jobMobile').onclick=()=>mobilePage(panel.dataset.results!=='true');
 function controls(){
  const picks=selected(),count=Number(val('drawCount')),n=picks.length*count;
  const unpriced=picks.some(p=>!p.price),estimate=picks.reduce((sum,p)=>sum+p.price*count,0);
  const blocked=usage&&usage.budget>=0&&(unpriced||estimate+usage.spent>usage.budget);
  const remaining=usage&&usage.cap>=0?usage.cap-usage.calls:Infinity;
  let msg='将提示词'+(refs.length?'和 '+refs.length+' 张参考图预览':'')+'发给所选服务商。失败或取消也可能计费。';
  if(!n)msg=models.length?'请至少选择一个模型。':'请在管理后台的 AI 接口中启用并授权绘图模型。';
  else if(n>16)msg='每批最多 16 张，请减少模型或张数。';
  else if(blocked)msg=unpriced?'设置预算后，只能使用已定价模型。':'本批预估费用超过本月剩余预算。';
  else if(remaining<n)msg='剩余 AI 调用次数不足，请减少张数或联系管理员。';
  $('jobConsent').textContent=msg;
  $('jobSubmit').lastChild.textContent=submitting?'正在提交…':n?`生成 ${n} 张 · ${unpriced?'含未定价模型':'预估 '+money(estimate)}`:'加入队列';
  $('jobSubmit').disabled=!!(submitting||uploading||!n||n>16||blocked||remaining<n);
  $('chooseRefs').disabled=uploading||submitting||refs.length===4;
  $('addPreset').disabled=!picks.length||n>16;
  for(const p of models)p.check.disabled=submitting||(!p.check.checked&&picks.length>=3);
  $('jobWallet').textContent=usage?`本月预估 ${money(usage.spent)}${usage.budget>=0?' / '+money(usage.budget):''}${usage.unpriced?' · 另有 '+usage.unpriced+' 次未定价':''}`:'';
 }
 function chooseModels(data,slot){
  configRev=data.rev;models=data.profiles.filter(p=>p.drawing);const list=$('drawCompare');list.replaceChildren();
  for(const p of models){
   const label=el('label',''),box=el('input',''),title=el('span','',p.drawing);
   title.append(el('small','',(p.label?p.label+' · ':'')+p.host));box.type='checkbox';box.value=p.slot;p.check=box;
   box.checked=p.slot===(slot??models[0].slot);box.onchange=dirty;
   label.append(box,title,el('em','',p.price?money(p.price):'未定价'));list.append(label);
  }
  controls();
 }
 function dirty(){picker.value='';$('deletePreset').hidden=true;controls()}
 function presets(value=''){
  picker.replaceChildren(new Option('选择参数预设',''),...(prefs.drawPresets||[]).map((p,i)=>new Option(p.name,i)));
  picker.value=value;$('deletePreset').hidden=value==='';
 }
 $('addPreset').onclick=async()=>{
  const list=prefs.drawPresets||[];if(list.length>=20)return toast('最多 20 个预设，请先删除旧预设');
  const name=prompt('预设名称（保存模型、画幅与张数，不含提示词或图片）','')?.trim();if(!name)return;
  if(name.length>32||list.some(p=>p.name===name))return toast('请使用不重复的名称，最多 32 字符');
  const p={name,slots:selected().map(m=>m.slot),rev:configRev,size:val('jobSize'),count:val('drawCount')};
  if(await update({drawPresets:[...list,p]})){presets(String(list.length));toast('已保存参数预设')}
 };
 picker.onchange=()=>{
  const p=prefs.drawPresets?.[picker.selectedIndex-1];$('deletePreset').hidden=!p;if(!p)return;
  if(p.rev!==configRev||!p.slots.every(s=>models.some(m=>m.slot===s))){
   for(const m of models)m.check.checked=false;controls();return toast('服务设置已变化，请重新选择模型')
  }
  for(const m of models)m.check.checked=p.slots.includes(m.slot);
  $('jobSize').value=p.size;$('drawCount').value=p.count;controls();
 };
 $('deletePreset').onclick=async()=>{
  const at=picker.selectedIndex-1;if(at<0||!confirm('删除这个参数预设？'))return;
  if(await update({drawPresets:prefs.drawPresets.filter((_,i)=>i!==at)}))presets();
 };
 $('jobSize').onchange=$('drawCount').onchange=dirty;
 function thumbnails(){
  $('jobRefs').replaceChildren(...refs.map((raw,i)=>{
   const btn=el('button',''),img=el('img','');btn.type='button';btn.setAttribute('aria-label',`移除参考图 ${i+1}`);
   img.alt='';img.src='data:image/jpeg;base64,'+raw;btn.append(img,el('span','','×'));
   btn.onclick=()=>{if(uploading||submitting)return;refs.splice(i,1);thumbnails()};return btn
  }));controls();
 }
 $('chooseRefs').onclick=()=>$('multiRefs').click();
 $('multiRefs').onchange=async e=>{
  const files=[...e.target.files],ticket=epoch;e.target.value='';
  if(files.length+refs.length>4)return toast('最多添加 4 张参考图');
  uploading=true;controls();
  try{
   for(const f of files){
    if(!['image/jpeg','image/png','image/webp'].includes(f.type)||f.size>30*1024*1024)throw Error();
    const url=URL.createObjectURL(f);
    try{const raw=await compressedPreview(url);if(ticket!==epoch)return;if(raw.length>2700000)throw Error();refs.push(raw)}finally{URL.revokeObjectURL(url)}
   }
  }catch{if(ticket===epoch)toast('请选择 30 MB 以内的 JPEG、PNG 或 WebP 图片')}
  finally{if(ticket===epoch){uploading=false;thumbnails()}}
 };
 function view(job){
  $('jobFull').src=source(job);$('jobDownload').href=source(job);$('jobFullName').textContent=job.model;showDialog('jobLight');
 }
 $('jobLight').addEventListener('close',()=>$('jobFull').removeAttribute('src'));
 async function saveResults(batch,jobs){
  if(saving)return;saving=true;paint();
  try{
   const rows=[];
   for(const job of jobs.filter(savable)){
    const r=await fetch(source(job));if(!r.ok)throw Error('结果无效或已清理');
    const blob=await r.blob(),url=await api('upload',blob),now=Date.now();
    try{const im=await createImageBitmap(blob);coverShapes[url]=im.width===im.height?'square':im.width>im.height?'wide':'tall';im.close()}catch{}
    rows.push({id:job.work,name:Array.from(batch.prompt).slice(0,25).join('')+' · '+(batch.jobs.indexOf(job)+1),prompt:batch.prompt,cat:'其他',
     engine:job.model,params:batch.size+(batch.refs?` · ${batch.refs} 张参考图`:''),memo:'',negative:'',tags:'',images:[url],time:now,updated:now,star:false});
   }
   if(rows.length&&await commit(rows))toast(`已保存 ${rows.length} 张到私人作品库`);
  }catch(e){toast(e.message)}finally{saving=false;if(panel.open)paint()}
 }
 async function change(data,button){
  const ticket=epoch;button.disabled=true;
  try{await api('jobs',data);if(ticket===epoch)await refresh()}
  catch(e){if(ticket===epoch){button.disabled=false;toast(e.message)}}
 }
 function card(b,j){
  const node=el('article','jobCard'),bar=el('div','between jobBar'),caption=el('span',''),action=el('button','jobLink');
  node.dataset.state=j.state;node.dataset.job=j.id;node.dataset.attempt=j.attempt;node.dataset.message=j.message;
  caption.append(el('b','',j.model),el('small','',(j.label||'模型 '+(j.slot+1))+(j.attempt>1?` · 第 ${j.attempt} 次`:'')));bar.append(caption);
  if(j.state==='done'){
   const hero=el('button','jobPic'),img=el('img','');img.alt=j.model+' 生成结果';img.loading='lazy';img.src=source(j);
   hero.append(img);hero.onclick=()=>view(j);node.append(hero);
   action.className='ghost keepJob';action.onclick=()=>saveResults(b,[j]);bar.append(action);
  }else{
   const surface=el('div','jobPic');surface.append(el('b','',({queued:'等待中',running:'生成中…',failed:'生成失败',cancelled:'已取消'})[j.state]));
   if(j.message)surface.append(el('p','',j.message));node.append(surface);
   if(live(j)){action.textContent='取消';action.onclick=()=>change({action:'cancel',id:j.id},action);bar.append(action)}
   if(j.state==='failed'&&configRev===b.rev){action.textContent='重试';action.onclick=()=>{if(confirm(`重试会重新发送提示词和参考图，可能再次计费（${j.price?money(j.price):'未定价'}）。确认已核对上次请求？`))change({action:'retry',id:j.id},action)};bar.append(action)}
  }
  node.append(bar);return node;
 }
 function paint(){
  const b=active();$('jobBlank').hidden=!!b;$('jobBatch').hidden=!b;
  const pending=batches.flatMap(v=>v.jobs).filter(live).length;
  $('jobsNow').textContent=pending?`任务与结果 · ${pending}`:'任务与结果';$('jobsPast').textContent=`生成历史${batches.length?' · '+batches.length:''}`;
  if(b){
   const total=b.jobs.length,done=b.jobs.filter(j=>j.state==='done').length,waiting=b.jobs.filter(live).length;
   $('jobCaption').textContent=`${dateLabel(b)} · ${b.size} · ${b.refs?b.refs+' 张参考图':'文生图'}`;
   $('batchPrompt').textContent=b.prompt;
   $('jobStatus').textContent=`已结束 ${total-waiting}/${total} · 成功 ${done} 张`;
   $('jobProgress').max=total;$('jobProgress').value=total-waiting;
   $('jobSave').disabled=saving||!b.jobs.some(savable);$('jobSave').textContent=saving?'保存中…':'保存全部';
   $('jobSave').onclick=()=>saveResults(b,b.jobs);
   $('useJob').onclick=()=>{$('jobPrompt').value=b.prompt;mobilePage(false);$('jobPrompt').focus()};
   grid.style.setProperty('--pairs',new Set(b.jobs.map(j=>j.slot)).size===3?3:Math.min(2,total));
   // Reuse finished images and focused controls while other jobs are running.
   if(grid.dataset.batch!==String(b.id)){grid.dataset.batch=b.id;grid.replaceChildren()}
   b.jobs.forEach((j,i)=>{
    let node=grid.children[i];
    if(!node||node.dataset.state!==j.state||node.dataset.message!==j.message||node.dataset.attempt!==String(j.attempt)){
     const next=card(b,j);if(node)node.replaceWith(next);else grid.append(next);node=next;
    }
    const btn=node.querySelector('.keepJob');if(btn){btn.disabled=saving||saved(j);btn.textContent=saved(j)?'已保存':'存到作品库'}
   });
  }else grid.replaceChildren();
  const rows=$('jobRows');rows.replaceChildren();
  if(!batches.length)rows.append(el('p','tiny','暂无生成记录'));
  for(const group of batches){
   const row=el('div','jobRow'),open=el('button',''),running=group.jobs.filter(live).length;
   const amount=group.jobs.length,ok=group.jobs.filter(j=>j.state==='done').length;
   open.append(el('b','',group.prompt),el('span','tiny',`${dateLabel(group)} · ${group.size} · 成功 ${ok}/${amount}${running?' · 处理中 '+running:''}`));
   open.onclick=()=>{currentID=group.id;paint();tab(false)};row.append(open);
   if(!running){const del=el('button','clearJob','清理');del.onclick=()=>{if(confirm('清理整批记录和临时图片？已存入作品库的作品不受影响。'))change({action:'delete',batch:group.id},del)};row.append(del)}
   rows.append(row);
  }
 }
 async function refresh(){
  const id=++serial,ticket=epoch;clearTimeout(poll);
  try{
   const [data,stats]=await Promise.all([api('jobs'),api('usage')]);if(ticket!==epoch||id!==serial)return;
   batches=data.batches;usage=stats.users[0];if(!active())currentID=batches[0]?.id||0;
   $('jobError').textContent='';paint();controls();
   if(batches.some(b=>b.jobs.some(live)))poll=setTimeout(refresh,1800);
  }catch(e){if(ticket===epoch&&id===serial){report(e);poll=setTimeout(refresh,7000)}}
 }
 form.onsubmit=async e=>{
  e.preventDefault();if($('jobSubmit').disabled)return;
  const text=val('jobPrompt'),ticket=epoch;if(!text)return toast('请填写画面描述');
  submitting=true;controls();
  try{
   const result=await api('jobs',{action:'create',rev:configRev,slots:selected().map(p=>p.slot),prompt:text,size:val('jobSize'),count:Number(val('drawCount')),refs});
   if(ticket!==epoch)return;currentID=result.id;await refresh();if(ticket===epoch)tab(false);
  }catch(e){if(ticket===epoch)toast(e.status?e.message:'提交结果未知，请先刷新生成历史，避免重复计费')}
  finally{if(ticket===epoch){submitting=false;controls()}}
 };
 async function open(fromStudio){
  const ticket=++epoch;form.reset();models=[];batches=[];currentID=0;usage=null;uploading=submitting=false;
  $('jobPrompt').value=fromStudio?val('drawPrompt'):'';$('jobSize').value=fromStudio?drawSize:'1024x1024';
  refs=fromStudio&&referenceJPEG?[referenceJPEG]:[];const slot=fromStudio?drawChoices[Number(val('drawProfile'))]?.slot:undefined;
  $('drawCompare').replaceChildren();$('jobError').textContent='';grid.replaceChildren();presets();thumbnails();paint();tab(false,false);
  mobilePage(false);showDialog('jobDialog');panel.scrollTop=$('jobOutput').scrollTop=0;
  configRev=0;
  try{const data=await api('ai');if(ticket!==epoch)return;chooseModels(data,slot)}catch(e){if(ticket===epoch)toast(e.message)}
  if(ticket!==epoch)return;
  await refresh();if(ticket===epoch&&!fromStudio&&batches.length)tab(false);
 }
 $('jobsNow').onclick=()=>tab(false);$('jobsPast').onclick=()=>tab(true);$('jobRefresh').onclick=refresh;
 $('jobsOpen').onclick=()=>open(false);$('openBatch').onclick=()=>open(true);
 panel.addEventListener('close',()=>{++epoch;clearTimeout(poll);refs=[];batches=[];models=[];$('jobRefs').replaceChildren();grid.replaceChildren();$('jobRows').replaceChildren();form.reset()});
})();
