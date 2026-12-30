// Advanced controls are opt-in. A public model name is not proof of API capabilities.
const studioTools=(()=>{
 const labels={auto:'自动',transparent:'透明',opaque:'不透明',xhigh:'超高',max:'最高',low:'低',medium:'中',high:'高',standard:'标准',hd:'高清',jpeg:'JPEG',webp:'WebP',png:'PNG'};
 const defaults=['auto','1024x1024','1536x1024','1024x1536'];
 const timeouts={drawTimeout:300,textTimeout:75,visionTimeout:120};
 const checks=id=>[...$(id).querySelectorAll('input:checked')].map(n=>n.value);
 function group(id,values){for(const v of values){const field=el('label','check'),box=el('input','');box.type='checkbox';box.value=v;field.append(box,labels[v]);$(id).append(field)}}
 group('capQuality',['low','medium','high','xhigh','max','auto','standard','hd']);group('capFormats',['png','jpeg','webp']);
 function settings(){
  const sizes=[...new Set(val('capSizes').toLowerCase().replaceAll('×','x').split(/[,，\s]+/).filter(Boolean))];
  return {...Object.fromEntries(Object.keys(timeouts).map(id=>[id,Number(val(id))])),capabilities:{mode:val('capMode'),maxRefs:Number(val('capMax')),sizes,qualities:checks('capQuality'),formats:checks('capFormats'),mask:$('capMask').checked,compression:$('capCompression').checked,complexity:$('capComplexity').checked,background:$('capBackground').checked}};
 }
 let diagnostic=0;
 function load(c){
  const caps=c?.capabilities||{};
  for(const [id,fallback] of Object.entries(timeouts))$(id).value=c?.[id]||fallback;
  $('capMode').value=caps.mode||'both';$('capMax').value=caps.maxRefs||4;$('capSizes').value=(caps.sizes||[]).join(',');$('capMask').checked=!!caps.mask;$('capCompression').checked=!!caps.compression;$('capComplexity').checked=!!caps.complexity;$('capBackground').checked=!!caps.background;syncFormat();
  for(const [id,values] of [['capQuality',caps.qualities],['capFormats',caps.formats]]) for(const input of $(id).querySelectorAll('input'))input.checked=!!values?.includes(input.value);
  ++diagnostic;$('checkModelResult').textContent='';$('checkModel').disabled=!c?.drawing;
 }
 function syncFormat(){const special=['gpt-image-2.6-sunburst','gpt-image-2.6-flare'].includes(val('drawingModel'));$('wantBase64').disabled=special;if(special)$('wantBase64').checked=false}
 $('drawingModel').oninput=syncFormat;
 $('sunburstSettings').onclick=()=>{
  $('drawingModel').value='gpt-image-2.6-sunburst';syncFormat();$('capSizes').value=[...defaults,'1152x864','864x1152','1536x864','864x1536'].join(',');$('capMode').value='both';$('capMax').value=4;
  for(const id of ['capComplexity','capBackground','capMask','capCompression'])$(id).checked=true;
  for(const input of document.querySelectorAll('#capQuality input,#capFormats input'))input.checked=!['hd','standard'].includes(input.value);
 };
 $('addAutoSize').onclick=()=>{
  const sizes=settings().capabilities.sizes;
  if(!sizes.length||sizes.includes('auto'))return toast('当前画幅已包含自动（auto）');
  const value=[...sizes,'auto'].join(',');
  if(sizes.length>=24||value.length>$('capSizes').maxLength)return toast('请先删减自定义画幅');
  $('capSizes').value=value;$('capSizes').focus();
 };
 $('checkModel').onclick=async()=>{
  const at=++diagnostic,btn=$('checkModel'),status=$('checkModelResult');btn.disabled=true;status.textContent='正在读取模型列表，不提交生图…';
  try{const slot=Number(val('providerPick')),r=await api('admin/ai/check',{slot,rev:aiSettingsRev});if(at!==diagnostic)return;
   status.textContent=`HTTP ${r.status} · `+(r.message||`已连接，列表中${r.found?'包含':'未找到'} ${providers[slot].drawing}。仅检测已保存的配置，不代表能够出图。`);
  }catch(e){if(at===diagnostic)status.textContent=e.message}finally{if(at===diagnostic)btn.disabled=false}
 };
 function options(models,preferredSize='auto'){
  const common=(field,fallback=[])=>{
   const sets=models.map(p=>p.capabilities?.[field]?.length?p.capabilities[field]:fallback);
   return [...new Set(sets[0]||fallback)].filter(s=>sets.every(set=>set.includes(s)));
  };
  const sizeLabel=s=>{if(s==='auto')return '自动（auto）';const [w,h]=s.split('x').map(Number),gcd=(a,b)=>b?gcd(b,a%b):a,d=gcd(w,h);return `${w/d}:${h/d} · ${w}×${h}`};
  // Reorder only the intersection. A custom list must never acquire an unsupported size.
  const sizes=common('sizes',defaults);
  const ordered=sizes.includes('auto')?['auto',...sizes.filter(s=>s!=='auto')]:sizes;
  for(const [id,values] of [['jobSize',ordered],['quality',['',...common('qualities')]],['outputFormat',['',...common('formats')]],['complexity',models.length&&models.every(m=>m.capabilities?.complexity)?['','low','medium','high']:['']],['background',models.length&&models.every(m=>m.capabilities?.background)?['','auto','opaque','transparent']:['']]]){
   const select=$(id),before=select.value,old=Array.from(select.options,x=>x.value);
   if(JSON.stringify(old)!==JSON.stringify(values)||!select.dataset.ready){select.dataset.ready='1';select.replaceChildren(...values.map(v=>new Option(id==='jobSize'?sizeLabel(v):labels[v]||'服务默认',v)));if(values.includes(before))select.value=before}
   if(id==='jobSize'){
    const size=values.includes(preferredSize)?preferredSize:(values[0]||'');
    if(select.value!==size)select.value=size;
   }else select.parentElement.hidden=values.length<2;
  }
  $('compressionField').hidden=!(['webp','jpeg'].includes(val('outputFormat'))&&models.length&&models.every(m=>m.capabilities?.compression));
  $('jobAdvanced').hidden=['quality','outputFormat','complexity','background'].every(id=>$(id).parentElement.hidden);
  return {limit:Math.min(4,...models.map(p=>p.capabilities?.mode==='generate'?0:p.capabilities?.maxRefs||4)),
   required:models.some(p=>p.capabilities?.mode==='edit'),mask:models.length>0&&models.every(p=>p.capabilities?.mask)};
 }
 // Keep only a submission ID and a draft revision, never another image copy.
 // A later submission supersedes the earlier one, even with identical inputs.
 function draftPolicy(){
  let pending=null;
  return {
   submit(id,revision,enabled){pending=enabled?{id,revision}:null},
   keep(){pending=null},
   completed(batches,revision){
    if(!pending)return false;
    const batch=batches.find(b=>b.id===pending.id);
    if(!batch||revision!==pending.revision||batch.jobs.some(j=>j.state==='cancelled')){pending=null;return false}
    if(!batch.jobs.length||!batch.jobs.every(j=>j.state==='done'))return false;
    pending=null;return true;
   }
  };
 }
 function setupRefs(change,report){
  let refs=[],mask='',busy=false,ticket=0,limit=4,active=false,revision=0;
  function cancelPending(){++ticket;busy=false}
  function clear(){cancelPending();refs=[];mask='';paint()}
  function paint(){
   ++revision;const host=$('jobRefs');host.replaceChildren();
   refs.forEach((raw,i)=>{
    const item=el('div','refItem'),remove=el('button',''),img=el('img','');remove.type='button';remove.setAttribute('aria-label',`移除参考图 ${i+1}`);img.src='data:image/jpeg;base64,'+raw;img.alt=`参考图 ${i+1}`;remove.append(img,el('span','','×'));
    remove.onclick=()=>{if(busy||active)return;refs.splice(i,1);mask='';paint()};item.append(remove);
    if(i){const move=el('button','jobLink','前移');move.type='button';move.onclick=()=>{if(busy||active)return;[refs[i],refs[i-1]]=[refs[i-1],refs[i]];mask='';paint()};item.append(move)}host.append(item)
   });change();
  }
  function controls(caps,lock){
   $('clearRefs').hidden=$('refPolicyBox').hidden=!refs.length;
   $('clearRefs').disabled=busy||lock;$('autoClearRefs').disabled=lock;
   active=lock;limit=caps.limit;const full=busy||lock||refs.length>=limit;
   $('chooseRefs').disabled=$('refLibrary').disabled=full;$('maskEdit').hidden=refs.length!==1||(!caps.mask&&!mask);$('maskEdit').disabled=busy||lock;
   $('maskEdit').textContent=mask?'移除蒙版':'局部重绘';$('refState').textContent=!limit?'所选模型仅支持文生图':`${refs.length} / ${limit} 张 · 仅发送压缩预览${mask?' · 已应用蒙版':''}`;
  }
  async function add(files,replace=false){
   if(busy||active||!files.length)return;
   if(!replace&&refs.length+files.length>limit)return report(`当前最多支持 ${limit} 张参考图。`);
   const at=++ticket;busy=true;change();const added=[];
   try{
    for(const file of files){
     const local=typeof file!=='string';if(local&&(!['image/jpeg','image/png','image/webp'].includes(file.type)||file.size>30*1024*1024))throw Error();
     const src=local?URL.createObjectURL(file):file;
     try{const raw=await compressedPreview(src);if(at!==ticket)return;if(raw.length>2700000)throw Error();added.push(raw)}finally{if(local)URL.revokeObjectURL(src)}
    }
    // Only replace the draft after the new result has decoded successfully.
    refs=replace?added:refs.concat(added);mask='';report('');return true;
   }catch{if(at===ticket)report(replace?'无法读取这张结果图，请检查图片是否过期。原草稿已保留。':'无法读取参考图，请使用 30 MB 以内的 JPEG、PNG 或 WebP。')}
   finally{if(at===ticket){busy=false;paint()}}
  }
  $('clearRefs').onclick=()=>{if(!busy&&!active){clear();report('')}};
  $('chooseRefs').onclick=()=>$('multiRefs').click();$('multiRefs').onchange=e=>{const files=[...e.target.files];e.target.value='';add(files)};
  const form=$('jobForm');form.addEventListener('paste',e=>{if(e.clipboardData.files.length){e.preventDefault();add([...e.clipboardData.files])}});
  for(const type of ['dragover','dragleave','drop'])form.addEventListener(type,e=>{if(!e.dataTransfer.types.includes('Files'))return;e.preventDefault();$('refArea').classList.toggle('refHover',type==='dragover');if(type==='drop')add([...e.dataTransfer.files])});
  function library(){
   const list=$('refGrid'),q=val('refSearch').toLowerCase();list.replaceChildren();let count=0;
   for(const work of items){if(work.demo||!work.name.toLowerCase().includes(q))continue;
    for(const src of work.images){if(!src.startsWith('/media/'))continue;const button=el('button',''),img=el('img','');img.alt=work.name;img.loading='lazy';img.src=previewSrc(src);button.append(img,el('small','',work.name));
     button.onclick=()=>{$('refDialog').close();add([src])};list.append(button);if(++count>=100)return}
   }if(!count)list.append(el('p','tiny','暂无匹配的作品'));
  }
  $('refLibrary').onclick=()=>{$('refSearch').value='';library();showDialog('refDialog')};$('refSearch').oninput=library;$('refDialog').onclose=()=>$('refGrid').replaceChildren();
  const canvas=$('maskCanvas'),ctx=canvas.getContext('2d',{willReadFrequently:true});let last=null;
  $('maskEdit').onclick=async()=>{
   if(mask){mask='';++revision;change();return}const at=++revision,img=new Image(),raw=refs[0];img.src='data:image/jpeg;base64,'+raw;
   try{await img.decode();if(at!==revision||refs[0]!==raw||!$('jobDialog').open||refs.length!==1)return;canvas.width=img.naturalWidth;canvas.height=img.naturalHeight;canvas.style.backgroundImage=`url(${img.src})`;showDialog('maskDialog')}catch{report('无法加载参考图。')}
  };
  function stroke(e){
   const box=canvas.getBoundingClientRect(),x=(e.clientX-box.left)*canvas.width/box.width,y=(e.clientY-box.top)*canvas.height/box.height;
   ctx.strokeStyle='#ff6536';ctx.fillStyle=ctx.strokeStyle;ctx.lineWidth=Number(val('brushSize'));ctx.lineCap='round';ctx.beginPath();
   if(last){ctx.moveTo(...last);ctx.lineTo(x,y);ctx.stroke()}else{ctx.arc(x,y,ctx.lineWidth/2,0,Math.PI*2);ctx.fill()}last=[x,y];
  }
  canvas.onpointerdown=e=>{if(!e.isPrimary)return;canvas.setPointerCapture(e.pointerId);last=null;stroke(e)};
  canvas.onpointermove=e=>{if(last&&canvas.hasPointerCapture(e.pointerId))stroke(e)};canvas.onlostpointercapture=()=>last=null;
  $('maskClear').onclick=()=>ctx.clearRect(0,0,canvas.width,canvas.height);
  $('maskConfirm').onclick=()=>{
   const out=el('canvas','');out.width=canvas.width;out.height=canvas.height;const c=out.getContext('2d'),im=ctx.getImageData(0,0,out.width,out.height);let selected=0;
   for(let i=0;i<im.data.length;i+=4){const marked=im.data[i+3]>127;im.data[i]=im.data[i+1]=im.data[i+2]=0;im.data[i+3]=marked?0:255;if(marked)selected++}
   if(!selected)return toast('请先涂抹需要修改的位置');c.putImageData(im,0,0);mask=out.toDataURL('image/png').split(',')[1];$('maskDialog').close();++revision;change();
  };
  $('maskDialog').onclose=()=>{canvas.width=canvas.height=1;canvas.style.backgroundImage='';last=null};
  return {clear,controls,cancelPending,get revision(){return revision},fromResult:src=>add([src],true),get refs(){return refs.slice()},get mask(){return mask},get busy(){return busy}};
 }
 function compare(batch,source){
  const jobs=batch.jobs.filter(j=>j.state==='done'&&j.available!==false),stage=$('compareStage');stage.classList.remove('slide');$('compareSplit').hidden=true;$('compareMode').textContent='滑动对比';$('compareZoom').value=100;$('compareSplit').value=50;
  for(const [i,id] of ['A','B'].entries()){
   const select=$('compare'+id),alternate=jobs.findIndex(j=>j.slot!==jobs[0].slot||j.model!==jobs[0].model);
   select.replaceChildren(...jobs.map((j,k)=>new Option(`${k+1} · ${j.model}${j.label?' · '+j.label:''}`,k)));
   select.selectedIndex=i===0?0:alternate>0?alternate:1;
   select.onchange=()=>{
    const job=jobs[select.selectedIndex],img=$('image'+id),info=$('stat'+id),a=job.attempts?.at(-1);
    const prefix=[a?.started&&a.ended?((a.ended-a.started)/1000).toFixed(1)+' 秒':'',job.price?'¥'+(job.price/100).toFixed(2)+' / 次':'未定价'].filter(Boolean).join(' · ');
    info.textContent=prefix;img.alt=id+' · '+job.model;
    img.onload=()=>{info.textContent=`${img.naturalWidth}×${img.naturalHeight} · ${prefix}`};img.src=source(job);
   };select.onchange();
  }
  stage.style.setProperty('--zoom','1');stage.style.setProperty('--split','50%');stage.style.setProperty('--focus','50% 50%');showDialog('studioCompare');
 }
 const stage=$('compareStage');$('compareMode').onclick=()=>{const slide=stage.classList.toggle('slide');$('compareSplit').hidden=!slide;$('compareMode').textContent=slide?'并排对比':'滑动对比'};
 $('compareZoom').oninput=e=>stage.style.setProperty('--zoom',e.target.value/100);$('compareSplit').oninput=e=>stage.style.setProperty('--split',e.target.value+'%');
 stage.onpointermove=e=>{const r=e.target.getBoundingClientRect();if(!r.width||!r.height)return;const box=stage.getBoundingClientRect(),w=box.width/(stage.classList.contains('slide')?1:2);stage.style.setProperty('--focus',`${(e.clientX-box.left)%w/w*100}% ${(e.clientY-box.top)/box.height*100}%`)};
 $('studioCompare').onclose=()=>{for(const id of ['imageA','imageB'])$(id).removeAttribute('src')};
 // Submission windows are half-open UNIX seconds. Calendar dates use local
 // midnights (including on daylight-saving transitions), not UTC dates.
 function cleanupRange(value,start,end,now){
  if(!Number.isFinite(now)||now<=0)return null;
  const time=Math.floor(now/1000);
  if(value==='all')return {from:0,until:time+1,label:'全部时间'};
  if(['24','72','120'].includes(value))return {from:0,until:time-Number(value)*3600,label:value==='24'?'24 小时前':Number(value)/24+' 天前'};
  if(value!=='dates'||!/^\d{4}-\d\d-\d\d$/.test(start)||!/^\d{4}-\d\d-\d\d$/.test(end)||end<start)return null;
  const local=day=>{const d=new Date(day+'T00:00:00');return d.getFullYear()===+day.slice(0,4)&&d.getMonth()+1===+day.slice(5,7)&&d.getDate()===+day.slice(8)?d:null};
  const first=local(start),last=local(end);if(!first||!last||first.getTime()<0)return null;
  last.setDate(last.getDate()+1);
  return {from:first.getTime()/1000,until:last.getTime()/1000,label:`${start} 至 ${end}（含首尾，本地日期）`};
 }
 function remaining(ms){
  if(ms<=0)return '已到期';
  if(ms<60000)return '不足 1 分钟';
  const mins=Math.floor(ms/60000),h=Math.floor(mins/60);
  return (h?h+' 小时':'')+(mins%60?(h?' ':'')+mins%60+' 分钟':'');
 }
 function retention(batch,now,canSave){
  const until=batch.created*1000+7*86400000,left=until-now;
  const unsaved=batch.jobs.filter(canSave).length;
  return {until,left,unsaved,urgent:unsaved>0&&left<=86400000};
 }
 // Preview and confirmation use the same terminal batches. A missing estimate
 // (e.g. an older server) is unknown, not zero.
 function cleanupPreview(batches,range,canSave){
  const rows=range?batches.filter(b=>b.created>=range.from&&b.created<range.until&&b.jobs.length&&
   b.jobs.every(j=>['done','failed','cancelled'].includes(j.state))):[];
  const bytes=rows.every(b=>Number.isSafeInteger(b.cleanupBytes)&&b.cleanupBytes>=0)?rows.reduce((n,b)=>n+b.cleanupBytes,0):null;
  return {rows,bytes,unsaved:rows.flatMap(b=>b.jobs).filter(canSave).length};
 }
 // Match individual results, not whole batches: a model/status filter must not
 // silently add other pictures from the same batch to a bulk save.
 function historySelection(batches,now,mode,match,canSave){
  const rows=[],picks=[];let unsaved=0,urgent=0;
  for(const b of batches){
   const due=retention(b,now,canSave).urgent,matches=[];
   for(const j of b.jobs){
    if(!match(b,j))continue;
    const ready=canSave(j);
    if(ready){unsaved++;if(due)urgent++}
    if(mode==='unsaved'&&!ready||mode==='urgent'&&(!ready||!due))continue;
    matches.push(j);if(ready)picks.push({b,j});
   }
   if(matches.length)rows.push({b,matches});
  }
  return {rows,picks,unsaved,urgent};
 }
 return {settings,load,options,setupRefs,draftPolicy,compare,cleanupRange,remaining,retention,cleanupPreview,historySelection};
})();
