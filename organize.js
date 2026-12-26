// Smart organizer. Drafts live in this dialog, never in localStorage. The only
// paths to a provider are explicit actions, and only save() uploads originals.
(() => {
 const dialog=$('organizer'),list=$('organizeList'),pick=$('orgProvider'),meter=$('orgMeter');
 const fields={name:'orgName',cat:'orgCategory',tags:'orgTags',prompt:'orgPrompt'};
 let folderBatch=[],queue=[],active=0,options=[],epoch=0,mode='',stopping=false,existing=false,starts=[];
 const chosen=()=>queue.filter(v=>v.checked),service=()=>options[pick.selectedIndex];
 const currentRow=()=>queue[active];
 const changed=v=>Object.keys(fields).some(k=>v[k]!==v.initial[k]);
 const ready=v=>v.name.trim() && v.cat && v.prompt.trim();
 const summary=v=>[v.name,v.cat,v.tags,v.prompt].filter(Boolean).join('\n');
 function say(text,warn=false){$('orgStatus').textContent=text;$('orgStatus').classList.toggle('warn',warn)}
 function progress(n,total){meter.hidden=!total;meter.firstElementChild.style.width=total?`${100*n/total}%`:'0%'}
 function create(source,initial,props){return {...props,src:source,initial,checked:true,done:false,issue:'',style:'',translation:'',...initial}}
 function cleanup(){
  ++epoch;folderBatch=[];$('folderFiles').value='';$('folderPages').replaceChildren();$('folderPages').hidden=$('folderRead').hidden=true;
  for(const v of queue)if(v.file)URL.revokeObjectURL(v.src);
  queue=[];active=0;options=[];mode='';stopping=false;list.replaceChildren();
  $('orgPreview').removeAttribute('src');$('organizeFiles').value='';
  for(const k of Object.values(fields))$(k).value='';
  for(const k of ['orgFile','orgBefore','orgTranslated','orgIssue','orgDuplicate','orgStyle'])$(k).textContent='';
  progress(0,0);
 }
 function leave(){
  if(mode)return say(mode==='run'?'请先停止后续任务，等待当前请求结束。':'请等待当前操作完成。',true);
  if(queue.some(v=>v.done||changed(v)||v.translation)&&!confirm('关闭后会丢弃尚未保存的整理结果。确定关闭吗？'))return;
  dialog.close();cleanup();
 }
 dialog.onclick=e=>{if(e.target===dialog)leave()};
 dialog.oncancel=e=>{e.preventDefault();leave()};$('orgClose').onclick=leave;
 window.addEventListener('beforeunload',e=>{if(dialog.open&&(mode||queue.some(v=>v.done||changed(v)))){e.preventDefault();e.returnValue=''}});
 function rowState(v){
  if(v.running)return ['active','正在整理…'];
  if(v.issue)return ['warn','整理失败'];
  if(v.done)return ['done','已整理 · '+v.cat];
  if(v.duplicate)return ['warn',v.checked?'重复 · 已选中':'重复 · 已跳过'];
  if(changed(v))return ['done','已编辑 · '+v.cat];
  return ['',v.checked?'待整理':'已跳过'];
 }
 function sync(){
  const selected=chosen(),pending=selected.filter(v=>!v.done),others=queue.filter(v=>!v.duplicate),provider=service();
  $('orgStart').hidden=!!queue.length;$('orgDesk').hidden=!queue.length;
  dialog.querySelector('.orgButtons').hidden=!queue.length;
  $('orgCount').textContent=`已选 ${selected.length} / ${queue.length}`;
  $('organizeDuplicates').textContent=others.length===queue.length?'':`${queue.length-others.length} 张重复`;
  $('orgAll').checked=!!others.length&&others.every(v=>v.checked);
  $('orgAll').indeterminate=!$('orgAll').checked&&others.some(v=>v.checked);
  $('orgAll').disabled=!!mode||!others.length;$('orgMore').hidden=existing||queue.length>=50;
  $('folderImport').disabled=$('folderRead').disabled=$('folderPages').disabled=$('orgMore').disabled=$('orgDrop').disabled=$('orgClose').disabled=!!mode;
  pick.disabled=!!mode||!options.length;
  $('orgStop').hidden=mode!=='run';$('orgStop').disabled=stopping;$('orgStop').textContent=stopping?'正在停止…':'停止后续任务';
  $('organizeRun').hidden=mode==='run';$('organizeRun').disabled=!!mode||!pending.length||!provider;
  $('organizeRun').textContent=!pending.length&&selected.length?'整理完成':(pending.some(v=>v.issue)?'重试未完成':'开始整理')+(pending.length?` · ${pending.length}`:'');
  $('organizeSave').disabled=!!mode||!selected.length;$('organizeSave').textContent=mode==='save'?'保存中…':`确认保存${selected.length?' · '+selected.length:''}`;
  $('orgPrivacy').textContent=provider?`整理只发送预览图至 ${provider.host}，每张 1 次请求，可能收费。`:'未启用 AI：可手动填写，或请管理员配置文本及视觉模型。';
  for(const k of [...Object.values(fields),'orgLanguage','orgRestore','orgAdopt','orgDiscard'])$(k).disabled=!!mode;
  $('translatePrompt').disabled=!!mode||!provider||!currentRow()?.prompt.trim();
  $('translatePrompt').textContent=mode==='translate'?'翻译中…':'翻译提示词';
  for(let i=0;i<queue.length;i++){
   const v=queue[i],node=list.children[i];if(!node)continue;
   const [state,label]=rowState(v);node.dataset.state=state;node.classList.toggle('focus',i===active);
   const check=node.querySelector('input');check.checked=v.checked;check.disabled=!!mode;
   const name=v.name||v.label;check.setAttribute('aria-label','选中 '+name);
   node.querySelector('b').textContent=name;node.querySelector('small').textContent=label;
   node.querySelector('button').setAttribute('aria-current',i===active?'true':'false');
  }
 }
 function rows(){
  list.replaceChildren(...queue.map((v,i)=>{
   const row=el('div','orgItem'),check=el('input',''),button=el('button',''),img=el('img',''),note=el('span','');
   check.type='checkbox';check.onchange=()=>{v.checked=check.checked;sync()};button.onclick=()=>focusRow(i);
   img.alt='';img.src=v.thumb||v.src;img.loading='lazy';note.append(el('b',''),el('small',''));
   button.append(img,note);row.append(check,button);return row;
  }));
 }
 function showNotes(v){
  $('orgCompare').hidden=!changed(v)&&!v.done;$('orgBefore').textContent=summary(v.initial);
  for(const [id,text] of [['orgDuplicate',v.duplicate],['orgIssue',v.issue],['orgStyle',v.style?'风格 · '+v.style:'']]){
   $(id).hidden=!text;$(id).textContent=text||'';
  }
  $('orgTranslation').hidden=!v.translation;$('orgTranslated').textContent=v.translation;
 }
 function focusRow(i,scroll=true){
  active=i;const v=currentRow();if(!v){sync();return}
  $('orgPosition').textContent=`第 ${i+1} 张 / 共 ${queue.length} 张`;
  $('orgPrev').disabled=!i;$('orgNext').disabled=i===queue.length-1;
  $('orgPreview').src=v.src;$('orgFile').textContent=v.label;$('orgDim').textContent=v.dim;
  for(const [field,id] of Object.entries(fields))$(id).value=v[field];
  $('orgCompare').open=false;showNotes(v);sync();
  if(scroll){$('organizeReview').scrollTop=0;$('orgDesk').scrollTop=0;list.children[i].scrollIntoView({block:'nearest',inline:'nearest'})}
 }
 $('orgPrev').onclick=()=>{if(active)focusRow(active-1)};
 $('orgNext').onclick=()=>{if(active+1<queue.length)focusRow(active+1)};
 $('orgAll').onchange=()=>{for(const v of queue)v.checked=!v.duplicate&&$('orgAll').checked;sync()};
 for(const [field,id] of Object.entries(fields))$(id).oninput=()=>{
  const v=currentRow();v[field]=$(id).value;
  if(field==='prompt')v.translation='';showNotes(v);sync();
 };
 $('orgRestore').onclick=()=>{
  const v=currentRow();if(!confirm('还原这一项的原始内容？'))return;
  Object.assign(v,v.initial,{done:false,issue:'',style:'',translation:''});focusRow(active,false);
 };
 async function quota(ticket){
  try{const {users:[v]}=await api('usage');if(ticket===epoch)$('orgQuota').textContent=v.cap<0?`本月 ${v.calls} 次`:`剩余 ${Math.max(0,v.cap-v.calls)} 次`}catch{/* Server enforces quota independently. */}
 }
 async function open(group=[]){
  if(!owner||dialog.open||writing)return;
  if(group.length>50)return toast('一次最多整理 50 件作品，请减少选择数量');
  cleanup();existing=!!group.length;const ticket=epoch;
  $('orgIntro').textContent=existing?'根据封面整理已选作品':'每张图片生成一件作品';
  $('orgCategory').replaceChildren(...cats.slice(1).map(c=>new Option(c,c)));
  pick.replaceChildren(new Option('读取服务配置…',''));$('orgQuota').textContent='';
  queue=group.map(old=>create(old.images[0]+'?thumb=1',{name:old.name,cat:old.cat,prompt:old.prompt,tags:old.tags||''},{old,label:old.name,dim:`封面预览 · 保留全部 ${old.images.length} 张原图`}));
  rows();sync();showDialog('organizer');focusRow(0);
  say(existing?'先预览建议，再决定是否更新原作品。':'选择图片不会调用 AI 或保存作品。');
  quota(ticket);
  try{
   const data=await api('ai');if(ticket!==epoch)return;
   options=data.profiles.filter(p=>p.model);
   pick.replaceChildren(...options.map((p,i)=>new Option(`${providerName(p,i)} · ${p.vision||p.model}`,i)));
   if(!options.length)pick.add(new Option('手动整理 · AI 未启用',''));
  }catch(e){if(ticket!==epoch)return;pick.replaceChildren(new Option('无法读取 AI 配置',''));say(e.message,true)}
  sync();
 }
 $('organizeOpen').onclick=()=>open();
 $('batchOrganize').onclick=()=>{const group=visibleWorks.filter(v=>picked.has(v.id));if(group.length)open(group)};
 pick.onchange=sync;
 async function prepare(file,folder){
  if(!/^image\/(png|jpeg|webp|gif)$/.test(file.type)||!file.size||file.size>30*1024*1024)throw Error('图片格式或大小不符');
  const src=URL.createObjectURL(file);
  try{
   const image=new Image();image.src=src;await image.decode();const w=image.naturalWidth,h=image.naturalHeight;
   if(!w||!h||Math.max(w,h)>16384||w*h>24000000)throw Error('图片尺寸超过限制');
   const canvas=el('canvas','');canvas.width=canvas.height=104;const side=Math.min(w,h);
   canvas.getContext('2d').drawImage(image,(w-side)/2,(h-side)/2,side,side,0,0,104,104);
   const hash=await crypto.subtle.digest('SHA-256',await file.arrayBuffer());
   const sha256=Array.from(new Uint8Array(hash),b=>b.toString(16).padStart(2,'0')).join('');
   const name=(file.name.replace(/\.[^.]+$/,'').trim()||'未命名').slice(0,90).replace(/[\uD800-\uDBFF]$/,'');
   const fileMeta=folder?await readPromptPNG(file).catch(()=>null):null;
   return create(src,{name,cat:'其他',tags:'',prompt:folder?(fileMeta?.prompt?.trim()||name):''},{file,fileMeta,label:file.name,thumb:canvas.toDataURL('image/jpeg',.8),
    dim:`${w} × ${h} · ${bytesLabel(file.size)}`,shape:w===h?'square':w>h?'wide':'tall',sha256});
  }catch(e){URL.revokeObjectURL(src);throw e}
 }
 async function addFiles(files,folder=false){
  if(existing||mode||!files.length||!dialog.open)return;
  const free=50-queue.length;if(files.length>free)return say(`一次最多 50 张，本次还能添加 ${free} 张。`,true);
  if(!crypto.subtle)return say('查重需要安全连接，请通过 HTTPS 访问。',true);
  mode='check';sync();const next=[];let skipped=0;
  try{
   for(const [i,file] of files.entries()){
    say(`本地读取 ${i+1} / ${files.length} · 原图尚未上传`);
    try{next.push(await prepare(file,folder))}catch{skipped++}
   }
   if(!next.length)throw Error('无法读取所选图片，请检查格式、文件大小和像素数量。');
   say('正在与本人作品库比对文件指纹…');
   const {matches}=await api('duplicates',{rev,files:next.map(v=>({sha256:v.sha256,bytes:v.file.size}))});
   const seen=new Map();queue.forEach((v,i)=>{if(!seen.has(v.sha256))seen.set(v.sha256,i+1)});
   next.forEach((v,i)=>{
    const match=matches[i];
    if(match)v.duplicate='作品库已有相同图片：'+(items.find(r=>r.id===match)?.name||'已有作品');
    else if(seen.has(v.sha256))v.duplicate=`与本批第 ${seen.get(v.sha256)} 张完全相同`;
    v.checked=!v.duplicate;
    if(!seen.has(v.sha256))seen.set(v.sha256,queue.length+i+1);
   });
   const first=queue.length;queue.push(...next);rows();focusRow(first+Math.max(0,next.findIndex(v=>v.checked)));
   const n=queue.filter(v=>v.duplicate).length;
   say(`${queue.length} 张图片${n?' · '+n+' 张重复（默认跳过）':''}${skipped?' · '+skipped+' 张无效，已跳过':''} · 尚未上传原图`,!!skipped);
  }catch(e){for(const v of next)if(!queue.includes(v))URL.revokeObjectURL(v.src);say(e.message,true)}
  finally{mode='';sync()}
 }
 // Only send fingerprints until explicit save. Never upload relative paths.
 $('folderOpen').onclick=()=>{open();if(dialog.open&&!existing)$('folderImport').focus()};
 $('folderImport').onclick=()=>$('folderFiles').click();
 $('folderFiles').onchange=e=>{
  const paths=[...e.target.files];e.target.value='';
  folderBatch=paths.filter(f=>/^image\/(png|jpeg|webp|gif)$/.test(f.type)&&f.size&&f.size<=30*1024*1024)
   .sort((a,b)=>a.webkitRelativePath.localeCompare(b.webkitRelativePath,'zh-CN',{numeric:true}));
  const n=folderBatch.length,menu=$('folderPages');menu.replaceChildren();menu.hidden=$('folderRead').hidden=n<=50;
  if(!n)return say('目录中没有支持的图片（PNG / JPEG / WebP / GIF，每张 30 MB 以内）。',true);
  if(n<=50)return addFiles(folderBatch,true);
  for(let i=0;i<n;i+=50)menu.add(new Option(`第 ${i+1}–${Math.min(i+50,n)} 张`,i));
  say(`共 ${n} 张可选图片。请按批次读取，保存后重新选择文件夹导入下一批。`);
 };
 $('folderRead').onclick=()=>{const first=Number(val('folderPages'));addFiles(folderBatch.slice(first,first+50),true)};
 $('orgDrop').onclick=$('orgMore').onclick=()=>$('organizeFiles').click();
 $('organizeFiles').onchange=e=>{const files=[...e.target.files];e.target.value='';addFiles(files)};
 dialog.ondragover=e=>{e.preventDefault();if(!existing&&!mode)dialog.classList.add('drag')};
 dialog.ondragleave=()=>dialog.classList.remove('drag');
 dialog.ondrop=e=>{e.preventDefault();dialog.classList.remove('drag');addFiles([...e.dataTransfer.files])};
 dialog.addEventListener('paste',e=>{if(e.clipboardData.files.length){e.preventDefault();addFiles([...e.clipboardData.files])}});

 // Stay under the server's rolling ten-per-minute limit. Never automatically
 // replay a failed or ambiguous request. Stop affects future requests only.
 async function waitForSlot(){
  while(!stopping){
   starts=starts.filter(t=>Date.now()-t<61000);
   if(starts.length<10)return;
   say(`达到每分钟 10 次上限，${Math.ceil((starts[0]+61000-Date.now())/1000)} 秒后继续…`);
   await new Promise(resolve=>setTimeout(resolve,400));
  }
 }
 $('orgStop').onclick=()=>{stopping=true;sync();say('正在停止，已发出的请求仍可能计费。')};
 $('organizeRun').onclick=async()=>{
  const tasks=chosen().filter(v=>!v.done),p=service();if(mode||!tasks.length||!p)return;
  const message=`将 ${tasks.length} 张 JPEG 预览逐张发送到 ${p.host}（${p.vision||p.model}）。每张 1 次请求，可能收费。\n\n将更新本窗口中的名称、分类、标签与提示词草稿，不会自动保存。${tasks.some(v=>v.duplicate)?'包含已手动勾选的重复图片。':''}\n是否开始？`;
  if(!confirm(message))return;
  mode='run';stopping=false;sync();let done=0,failed=0,reason='';progress(0,tasks.length);
  try{
   for(const [i,v] of tasks.entries()){
    if(stopping)break;
    await waitForSlot();if(stopping)break;
    v.running=true;v.issue='';say(`正在整理 ${i+1} / ${tasks.length} · ${v.label}`);sync();
    try{
     const image=await compressedPreview(v.src);if(stopping)break;
     starts.push(Date.now());
     const result=await api('ai',{action:'organize',slot:p.slot,rev:p.rev,image});
     Object.assign(v,{done:true,name:result.name,cat:result.category,tags:result.tags.join('，'),style:result.style,prompt:result.prompt,translation:''});done++;
    }catch(e){
     v.issue=e.message;failed++;
     if([403,409,429,503].includes(e.status)||e instanceof TypeError){reason=e.message;break}
    }finally{
     v.running=false;progress(done+failed,tasks.length);
     if(v===currentRow())focusRow(active,false);else sync();
    }
   }
  }finally{
   mode='';progress(0,0);sync();quota(epoch);
   const left=tasks.length-done-failed;
   say(`${stopping||reason?'已停止 · ':''}${chosen().filter(v=>v.done).length} 张已整理${failed?' · '+failed+' 张失败':''}${left?' · '+left+' 张待处理':''}。${reason||'请核对后保存。'}`,!!failed);
   stopping=false;
  }
 };
 $('translatePrompt').onclick=async()=>{
  const v=currentRow(),p=service(),action=val('orgLanguage');if(mode||!p||!v?.prompt.trim())return;
  if(!confirm(`仅将当前提示词发送至 ${p.host}（${p.model}）${action==='zh'?'翻译成中文':'翻译成英文'}，使用 1 次请求，可能收费。继续吗？`))return;
  mode='translate';sync();say('正在翻译当前提示词…');
  try{
   starts.push(Date.now());const {text}=await api('ai',{rev:p.rev,slot:p.slot,action,text:v.prompt.trim()});
   v.translation=text;say('译文已生成，点击「采用译文」后才会替换原文。');
   focusRow(queue.indexOf(v),false);$('orgTranslation').scrollIntoView({block:'nearest'});
  }catch(e){say(e.message,true)}finally{mode='';sync();quota(epoch)}
 };
 $('orgAdopt').onclick=()=>{const v=currentRow();v.prompt=v.translation;v.translation='';focusRow(active,false);say('已采用译文，尚未保存。')};
 $('orgDiscard').onclick=()=>{const v=currentRow();v.translation='';showNotes(v);say('已保留原文。')};
 $('organizeSave').onclick=async()=>{
  if(mode||writing)return;
  const selected=chosen(),missing=selected.find(v=>!ready(v));
  if(missing){focusRow(queue.indexOf(missing));say('请补齐选中项的名称、分类和提示词，或取消勾选。',true);return}
  const targets=selected.filter(v=>!v.old||changed(v));
  if(!targets.length)return say('没有需要保存的改动。');
  const msg=existing?`更新 ${targets.length} 件作品？改稿会保留历史版本，并撤销对应的分享和广场投稿。`:`上传 ${targets.length} 张原图并保存为 ${targets.length} 件私密作品？`;
  if(!confirm(msg+(targets.some(v=>v.duplicate)?'\n将保存手动选中的重复项。':'')+'\n只保存选中项的当前内容，未采用的译文与未选草稿将丢弃。'))return;
  mode='save';sync();
  try{
   const records=[],now=Date.now();
   for(const [i,v] of targets.entries()){
    say(`正在保存 ${i+1} / ${targets.length}…`);
    if(v.file&&!v.uploaded)v.uploaded=await api('upload',v.file);
    const record=v.old?{...v.old}:{id:v.id||(v.id=uid()),time:now-i,images:[v.uploaded],engine:v.fileMeta?.engine||'',negative:v.fileMeta?.negative||'',params:v.fileMeta?.params||'',memo:'',star:false};
    for(const k of Object.keys(fields))record[k]=v[k].trim();record.updated=now;records.push(record);
   }
   if(!await commit(records))return say('保存未确认，草稿仍保留。请检查错误提示。',true);
   for(const v of targets)if(v.uploaded)coverShapes[v.uploaded]=v.shape;
   dialog.close();cleanup();if(selecting)selectionMode(false);
   if(!existing){sort=0;$('sortName').textContent='最新创建';switchPage(false)}
   toast(`已${existing?'更新':'保存'} ${records.length} 件作品`);
  }catch(e){say('保存失败：'+e.message,true)}finally{mode='';if(dialog.open)sync()}
 };
})();
