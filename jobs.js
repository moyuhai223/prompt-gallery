// A paid request is possible only on explicit create/retry. Refresh never submits.
const drawingConsole=(()=>{
 const panel=$('jobDialog'),form=$('jobForm'),picker=$('drawPresets'),grid=$('jobCards');
 const money=cents=>'¥'+(cents/100).toFixed(2),source=j=>'/api/jobs/image?work='+encodeURIComponent(j.work);
 const selected=()=>models.filter(p=>p.check.checked),active=()=>batches.find(b=>b.id===currentID);
 const live=j=>j.state==='running'||j.state==='queued';
 const saved=j=>j.inLibrary??items.some(item=>item.id===j.work),trashed=j=>j.inTrash??bin.some(item=>item.id===j.work);
 const savable=j=>j.state==='done'&&j.available!==false&&!saved(j)&&!trashed(j);
 const state=j=>j.diagnostic?.unknown?'unknown':j.state;
 const labels={done:'成功',running:'生成中',queued:'排队中',failed:'失败',unknown:'结果未知',cancelled:'已取消'};
 const stamp=ms=>new Date(ms).toLocaleString('zh-CN',{month:'numeric',day:'numeric',hour:'2-digit',minute:'2-digit',second:'2-digit'});
 const seconds=ms=>Math.max(0,ms/1000).toFixed(1)+' 秒';
 const summary=jobs=>Object.entries(labels).map(([k,name])=>{const n=jobs.filter(j=>state(j)===k).length;return n?`${name} ${n}`:''}).filter(Boolean).join(' · ');
 const button=(text,fn,cls='jobLink')=>{const x=el('button',cls,text);x.type='button';x.onclick=fn;return x};
 const inputOptions=()=>({compression:$('compressionField').hidden||val('compression')===''?undefined:Number(val('compression')),quality:val('quality'),format:val('outputFormat'),complexity:val('complexity'),background:val('background')});
 const parameters=b=>[b.options?.quality&&'质量 '+b.options.quality,b.options?.format?.toUpperCase(),b.options?.compression!=null&&'压缩 '+b.options.compression,b.options?.complexity&&'规划 '+b.options.complexity,b.options?.background&&'背景 '+b.options.background,b.options?.masked?'局部重绘':b.refs?`${b.refs} 张参考图`:'文生图'].filter(Boolean).join(' · ');
 let models=[],batches=[],currentID=0,configRev=0,epoch=0,poll,serial=0,clock=0,skew=0,usage=null,loading=false;
 let submitting=false,changing=false,saving=false,editingHere=false,requestUnclear=false,textProfiles=[],lastPrompt='',lastTitle='';
 // Keep a deliberate choice separate from a temporary model-specific fallback.
 let preferredSize='auto';
 const watched=new Set(),titles=new Map();
 const refDraft=studioTools.draftPolicy();
 let expiryTimer,lastSubmitted='';
 $('autoClearRefs').onchange=()=>{
  if(!$('autoClearRefs').checked)refDraft.keep();
  $('refPolicyHint').textContent=$('autoClearRefs').checked?'取消勾选可保留参考图和蒙版，方便连续改图。':'连续改图已开启，当前页面会保留参考图和蒙版。';
 };
 const expired=b=>b.refs>0&&!!b.refsUntil&&b.refsUntil<=Date.now()+skew;
 function refNotice(b){
  if(!b.refs||!b.jobs.some(j=>j.state==='failed'))return '';
  if(expired(b))return '参考图已过期。请复用参数，重新添加参考图和所需的蒙版。';
  return b.refsUntil>0?`重试用的参考图${b.options?.masked?'和蒙版':''}保留至 ${stamp(b.refsUntil)} · 剩余 ${studioTools.remaining(b.refsUntil-Date.now()-skew)}。`:'';
 }
 function report(msg){const n=$('consoleAlert');n.hidden=!msg;n.textContent=msg;if(msg&&panel.open)n.scrollIntoView({block:'nearest'})}
 const references=studioTools.setupRefs(controls,report);
 function tab(view){
  const past=view==='past',gallery=view==='gallery';panel.dataset.results=String(view!=='form');
  for(const [id,key] of [['stepForm','form'],['stepResults','now'],['stepGallery','gallery'],['stepPast','past']])press($(id),view===key);
  press($('jobsNow'),!past&&!gallery);press($('jobsGallery'),gallery);press($('jobsPast'),past);
  $('jobQueue').hidden=past||gallery;$('jobHistory').hidden=!past;$('resultGallery').hidden=!gallery||!resultGallery;
  $('resultLoading').hidden=!gallery||!!resultGallery;
  if(gallery){pendingView=null;loadResults()}
  $('jobOutput').scrollTop=0;panel.scrollTop=0;
 }
 function preview(picks,refs){
  const o=inputOptions();
  $('wireExample').textContent=picks.map(p=>{
   const fields={model:p.drawing,prompt:'[已省略]',size:val('jobSize'),n:1};
   if(p.explicitBase64)fields.response_format='b64_json';
   if(o.quality)fields.quality=o.quality;if(o.format)fields.output_format=o.format;
   if(o.complexity)fields.complexity=o.complexity;if(o.background)fields.background=o.background;
   if(o.compression!=null)fields.output_compression=o.compression;
   if(!refs.length)return `POST …/images/generations · JSON\n${JSON.stringify(fields,null,2)}`;
   const form=Object.entries(fields).map(([k,v])=>`${k}=${v}`);
   form.push(`文件字段 ${refs.length>1?'image[]':'image'} × ${refs.length}`);if(references.mask)form.push('文件字段 mask × 1');
   return 'POST …/images/edits · multipart/form-data\n'+form.join('\n');
  }).join('\n\n')||'请先选择模型';
 }
 function controls(){
  const picks=selected(),count=Number(val('drawCount')),n=picks.length*count,caps=studioTools.options(picks,preferredSize),refs=references.refs;
  const unpriced=picks.some(p=>!p.price),estimate=picks.reduce((sum,p)=>sum+p.price*count,0);
  let block='';
  if(loading)block='正在读取模型配置…';
  else if(!n)block=models.length?'请至少选择一个模型，最多可对比 3 个。':'请在管理后台的 AI 接口中启用绘图模型。';
  else if(n>16)block='每批最多 16 张，请减少模型或张数。';
  else if(!val('jobSize'))block='所选模型没有共同画幅，请减少选择。';
  else if(caps.required&&!refs.length)block='当前模型需要参考图。';
  else if(refs.length&&!caps.limit)block='当前模型仅支持文生图，请更换模型或移除参考图。';
  else if(refs.length>caps.limit)block='参考图超过当前模型的限制，请移除或更换模型。';
  else if(references.mask&&!caps.mask)block='当前模型不支持蒙版，请移除或更换模型。';
  else if(val('background')==='transparent'&&!['png','webp'].includes(val('outputFormat')))block='透明背景请选择 PNG 或 WebP 格式。';
  else if(usage&&usage.budget>=0&&(unpriced||estimate+usage.spent>usage.budget))block=unpriced?'设置预算后只能使用已定价模型。':'本批预估费用超过本月剩余预算。';
  else if(usage&&usage.cap>=0&&usage.cap-usage.calls<n)block='剩余 AI 调用次数不足，请减少张数。';
  else if(references.busy)block='正在准备参考图…';
  $('jobConsent').textContent=block||`将描述${refs.length?`和 ${refs.length} 张参考图预览`:''}${references.mask?'及蒙版':''}发给所选服务商。失败或取消也可能计费。`;
  $('jobConsent').classList.toggle('jobWarn',!!block&&!loading);
  $('jobSubmit').lastChild.textContent=submitting?'正在提交…':n?`生成 ${n} 张 · ${unpriced?'含未定价模型':'预估 '+money(estimate)}`:'开始生成';
  $('jobSubmit').disabled=!!(submitting||changing||saving||block);$('addPreset').disabled=!n||n>16||!val('jobSize')||submitting;
  for(const m of models)m.check.disabled=submitting||(!m.check.checked&&picks.length>=3);
  references.controls(caps,submitting);preview(picks,refs);quickSizes();
  $('replacePreset').disabled=$('addPreset').disabled;
  if(panel.open){describeRange('history');saveControls()}
  if(storageRows)describeRange('storage');
  $('jobWallet').textContent=usage?`本月预估 ${money(usage.spent)}${usage.budget>=0?' / '+money(usage.budget):''}${usage.unpriced?' · 另有 '+usage.unpriced+' 次未定价':''}`:'';
 }
 function chooseModels(data,slots){
  configRev=data.rev;models=data.profiles.filter(p=>p.drawing);const list=$('drawCompare');list.replaceChildren();
  for(const p of models){
   const label=el('label',''),box=el('input',''),title=el('span','',p.drawing);
   title.append(el('small','',(p.label?p.label+' · ':'')+p.host));box.type='checkbox';box.value=p.slot;p.check=box;
   box.checked=slots?.length?slots.includes(p.slot):p===models[0];box.onchange=dirty;
   label.append(box,title,el('em','',p.price?money(p.price):'未定价'));list.append(label);
  }
  textProfiles=data.profiles.filter(p=>p.model);$('wordProfile').replaceChildren(...textProfiles.map((p,i)=>new Option(`${p.model} · ${p.host}`,i)));
  $('wordShortcuts').hidden=$('wordTools').hidden=!textProfiles.length;
 }
 // A shortcut still requires consent. Keep the draft until the user applies the answer.
 let originalText=null,assistantSource='',appliedText='',assistantBusy=false;
 const shortcutActions={fastPolish:'polish',fastTranslate:'en',fastEnglish:'polish_en'};
 function wordLock(locked){
  assistantBusy=locked;
  for(const id of ['wordRun','wordProfile','wordMode',...Object.keys(shortcutActions)])$(id).disabled=locked;
 }
 async function askAssistant(mode){
  if(assistantBusy||loading)return;
  const p=textProfiles[Number(val('wordProfile'))],text=val('jobPrompt'),ticket=epoch,rev=configRev;
  if(!p||!text)return report('请先填写画面描述并选择文字模型。');
  if(new Blob([text]).size>16000)return report('画面描述不得超过 16 KB。');
  const label=[...$('wordMode').options].find(x=>x.value===mode)?.textContent;
  if(!confirm(`${label}：发送描述到 ${p.host} · ${p.model}，消耗一次 AI 调用，不会自动生图。继续？`))return;
  $('wordMode').value=mode;$('wordTools').open=true;wordLock(true);$('wordUse').hidden=true;
  $('wordAnswer').textContent='正在处理…';report('');assistantSource=text;
  try{
   const a=await api('ai',{action:mode,text,rev,slot:p.slot});if(epoch!==ticket)return;
   if(rev!==configRev){$('wordAnswer').textContent='服务配置已变更，请再次确认模型。';return}
   if(!a?.text?.trim())throw Error('服务没有返回文字。');
   $('wordAnswer').textContent=a.text;$('wordUse').hidden=false;
  }catch(e){if(ticket===epoch)$('wordAnswer').textContent='助手调用失败：'+e.message}
  finally{wordLock(false)}
 }
 $('wordRun').onclick=()=>askAssistant(val('wordMode'));
 for(const [id,mode] of Object.entries(shortcutActions))$(id).onclick=()=>askAssistant(mode);
 $('wordUse').onclick=()=>{
  const text=$('wordAnswer').textContent;if(new Blob([text]).size>16000)return report('助手输出过长，请精简至 16 KB 以内。');
  if(val('jobPrompt')!==assistantSource&&!confirm('描述已修改，确定要用助手的结果覆盖当前描述？'))return;
  originalText=$('jobPrompt').value;appliedText=text;$('jobPrompt').value=text;$('wordUse').hidden=true;$('wordUndo').hidden=false;
  $('wordTools').open=false;$('jobPrompt').focus();
 };
 $('wordUndo').onclick=()=>{
  if(originalText===null)return;
  if($('jobPrompt').value!==appliedText&&!confirm('替换后又做了修改，仍要撤销替换？'))return;
  $('jobPrompt').value=originalText;originalText=null;appliedText='';$('wordUndo').hidden=true;$('jobPrompt').focus();
 };
 function frame(size){return size==='auto'?'自动（auto）':size}
 function sizeNote(requested,actual){return requested==='auto'?' · 自动画幅':requested===actual?'':' · 请求 '+requested}
 function quickSizes(){
  const box=$('quickSizes'),values=Array.from($('jobSize').options,o=>o.value),hint=$('jobSizeHint');
  const sizes=values.filter(v=>/^\d+x\d+$/.test(v)),automatic=values.includes('auto');
  const key=values.join(',');box.hidden=!automatic&&sizes.length<2;
  let text='';
  if(val('jobSize')==='auto')text=references.refs.length?'模型决定输出尺寸，不保证与参考图比例一致。':'模型会根据描述选择输出尺寸。';
  else if(!automatic&&values.length&&selected().length)text='所选模型未全部启用自动画幅。';
  hint.hidden=!text;if(hint.textContent!==text)hint.textContent=text;
  if(box.dataset.key!==key){
   box.dataset.key=key;box.replaceChildren();
   for(const v of sizes.slice(0,5)){
    const [w,h]=v.split('x').map(Number),gcd=(a,b)=>b?gcd(b,a%b):a,k=gcd(w,h);
    const x=button(`${w/k}:${h/k}`,()=>chooseSize(v),'');x.dataset.size=v;x.title=v;x.setAttribute('aria-label','切换为 '+v);
    if(sizes.filter(s=>{const [a,b]=s.split('x').map(Number);return a*h===b*w}).length>1)x.textContent=v;
    box.append(x);
   }
   // Keep auto reachable even when a custom list has more than five fixed sizes.
   if(automatic){
    const x=button('自动',()=>chooseSize('auto'),'');
    x.dataset.size='auto';x.title='自动画幅 · size=auto';x.setAttribute('aria-label','切换为自动画幅（auto）');box.prepend(x);
   }
  }
  for(const x of box.children){press(x,x.dataset.size===val('jobSize'));x.disabled=submitting}
 }
 function dirty(){
  $('replacePreset').hidden=picker.selectedIndex<1;
  if(picker.selectedIndex>0)$('deletePreset').hidden=true;
  controls();
 }
 function presetData(name){return {name,slots:selected().map(m=>m.slot),rev:configRev,size:val('jobSize'),count:val('drawCount'),...inputOptions()}}
 $('replacePreset').onclick=async()=>{
  const i=picker.selectedIndex-1,list=[...(prefs.drawPresets||[])];
  if(i<0||!list[i]||$('addPreset').disabled||!confirm(`用当前模型和参数更新「${list[i].name}」？不保存描述或图片。`))return;
  list[i]=presetData(list[i].name);if(await update({drawPresets:list})){presets(String(i));toast('已更新参数预设')}
 };
 function presets(value=''){
  picker.replaceChildren(new Option('选择参数预设',''),...(prefs.drawPresets||[]).map((p,i)=>new Option(p.name,i)));
  picker.value=value;$('deletePreset').hidden=value==='';$('replacePreset').hidden=true;
 }
 function applySettings(p){
  if(p.rev!==configRev||!p.slots.length||p.slots.length>3||!p.slots.every(s=>models.some(m=>m.slot===s))){
   for(const m of models)m.check.checked=false;controls();report('服务设置已变化，已保留描述，请重新选择模型和参数。');return false
  }
  preferredSize=p.size||'auto';
  for(const m of models)m.check.checked=p.slots.includes(m.slot);controls();
  for(const [id,v] of Object.entries({drawCount:p.count,quality:p.quality,outputFormat:p.format,complexity:p.complexity,background:p.background})){
   const sel=$(id);if([...sel.options].some(o=>o.value===String(v||'')))sel.value=v||'';
  }
  $('compression').value=p.compression??'';controls();return true;
 }
 $('addPreset').onclick=async()=>{
  const list=prefs.drawPresets||[];if(list.length>=20)return toast('最多 20 个预设，请先删除旧预设');
  const name=prompt('预设名称（仅保存参数，不含描述、图片或蒙版）','')?.trim();if(!name)return;
  if(name.length>32||list.some(p=>p.name===name))return toast('请使用不重复的名称，最多 32 字符');
  const p=presetData(name);
  if(await update({drawPresets:[...list,p]})){presets(String(list.length));toast('已保存参数预设')}
 };
 picker.onchange=()=>{const p=prefs.drawPresets?.[picker.selectedIndex-1];$('replacePreset').hidden=true;$('deletePreset').hidden=!p;if(p)applySettings(p)};
 $('deletePreset').onclick=async()=>{const at=picker.selectedIndex-1;if(at<0||!confirm('删除这个参数预设？'))return;if(await update({drawPresets:prefs.drawPresets.filter((_,i)=>i!==at)}))presets()};
 $('compression').oninput=dirty;
 function chooseSize(value){preferredSize=value;dirty()}
 $('jobSize').onchange=()=>chooseSize(val('jobSize'));
 for(const id of ['drawCount','quality','outputFormat','complexity','background'])$(id).onchange=dirty;
 function reuse(b){
  const slots=[...new Set(b.jobs.map(j=>j.slot))];if(references.refs.length&&!confirm('复用这批参数会清空当前参考图，继续？'))return;
  references.clear();report('');$('jobPrompt').value=b.prompt;tab('form');presets();dirty();
  if(!applySettings({slots,rev:b.rev,size:b.size,count:b.jobs.length/slots.length,...b.options}))return false;
  if(b.refs)report(`已复用文字与参数。请重新选择 ${b.refs} 张参考图${b.options?.masked?'并绘制蒙版':''}，没有自动提交。`);
  $('jobPrompt').focus();return true;
 }
 async function continueEdit(b,j){
  if(loading||submitting||changing||references.busy)return toast('正在准备，请稍后再试');
  if(references.refs.length&&!confirm('用这张结果替换当前参考图并移除旧蒙版？保留已写的描述，不会自动提交。'))return;
  const ticket=epoch;
  if(!await references.fromResult(source(j))||ticket!==epoch||!panel.open)return;
  if(!val('jobPrompt'))$('jobPrompt').value=b.prompt;
  // Do not forward an image to other comparison models or a reconfigured slot.
  const origin=b.rev===configRev&&models.find(p=>p.slot===j.slot&&p.drawing===j.model&&p.capabilities?.mode!=='generate');
  preferredSize='auto';
  presets();tab('form');
  if(origin){
   applySettings({...b.options,rev:b.rev,slots:[j.slot],count:1,size:'auto'});
   toast('已设为参考图，修改描述后再生成');
  }else{
   for(const m of models)m.check.checked=false;
   $('drawCount').value='1';controls();report('已设为参考图。原模型不可用或不支持改图，请选择支持改图的模型。');
  }
  $('jobPrompt').focus();if(val('jobPrompt')===b.prompt)$('jobPrompt').select();
 }
 function view(job){
  if(resultGallery){resultGallery.view(job,active()?.jobs||[]);return}
  pendingView=job;loadResults();
 }

 const destinations=new Map();
 function categoryFor(b){
  const choice=destinations.get(b.id)||'其他';return cats.slice(1).includes(choice)?choice:'其他';
 }
 function destination(b,done){
  const box=$('resultDestination'),pick=$('resultCategory');box.hidden=!done;if(!done)return;
  const list=cats.slice(1),key=JSON.stringify(list);
  if(pick.dataset.options!==key){pick.dataset.options=key;pick.replaceChildren(...list.map(s=>new Option(s,s)))}
  const choice=categoryFor(b);if(pick.value!==choice)pick.value=choice;
  pick.disabled=saving||!b.jobs.some(savable);pick.onchange=()=>destinations.set(b.id,pick.value);
 }
 const phases={preparing:'准备参数',provider:'等待模型响应',receiving:'接收图片',decoding:'校验图片',storing:'保存结果'};
 function batchClock(b){
  const attempts=b.jobs.flatMap(j=>j.attempts||[]);
  if(!attempts.length)return '';
  const first=Math.min(...attempts.map(a=>a.queued)),last=b.jobs.some(live)?Date.now()+skew:Math.max(...attempts.map(a=>a.ended||0));
  return last>=first?`批次用时 ${seconds(last-first)}`:'';
 }
 function showMetrics(b){
  const count=b.jobs.length,finished=b.jobs.filter(j=>!live(j)).length,lanes=new Map();
  for(const j of b.jobs){if(!lanes.has(j.slot))lanes.set(j.slot,[]);lanes.get(j.slot).push(j)}
  $('runMetrics').hidden=false;$('runElapsed').textContent=batchClock(b);
  $('runCount').textContent=`已结束 ${finished} / ${count} · ${Math.floor(finished*100/count)}%`;
  const box=$('runModels');box.hidden=lanes.size<2;
  if(box.hidden){box.replaceChildren();return}
  const metrics=[];
  for(const jobs of lanes.values()){
   const first=jobs[0],success=jobs.filter(j=>j.state==='done'),durations=success.map(j=>j.attempts?.at(-1)).filter(a=>a?.started&&a.ended>=a.started).map(a=>a.ended-a.started);
   const price=first.price?money(first.price)+' / 次':'未定价',average=durations.length?' · 均时 '+seconds(durations.reduce((sum,x)=>sum+x,0)/durations.length):'';
   const node=el('section','');node.append(el('b','',first.model),el('small','',`${first.label||'服务 '+(first.slot+1)} · ${price}`),el('span','',summary(jobs)+average));metrics.push(node);
  }
  box.replaceChildren(...metrics);
 }
 function drawLedger(){
  const body=$('costBody');body.replaceChildren();$('costPeriod').textContent=usage?.month?`${usage.month} · UTC 自然月`:'本月 · UTC';
  if(!usage){body.append(el('p','tiny','暂时无法获取费用，已提交的任务不会中断。'),button('重新读取',readUsage));return}
  const {spent=0,budget=-1,unpriced=0,draw=0,edit=0,models=[]}=usage;
  const top=el('div','costSummary'),budgetText=budget<0?'未设月预算':budget===0?'月预算为 0 · 已暂停绘图':`预算 ${money(budget)} · 剩余 ${money(Math.max(0,budget-spent))}`;
  top.append(el('span','','本月预估'),el('strong','',money(spent)),el('span','',budgetText));
  if(budget>0){const bar=el('progress','');bar.max=budget;bar.value=Math.min(budget,spent);bar.setAttribute('aria-label','预算使用进度');top.append(bar)}
  body.append(top,el('p','costCounts',`文生图 ${draw} 次　图生图 ${edit} 次　未定价 ${unpriced} 次`));
  const lines=el('div','costLines');let known=0,amount=0,unknown=0;
  function line(model,stats,price){const row=el('div','');row.append(el('b','',model),el('span','',stats),el('strong','',money(price)));lines.append(row)}
  for(const item of models){
   known+=item.calls;amount+=item.spent;unknown+=item.unpriced;
   line(item.model,`${item.calls} 次 · 成功 ${item.ok} 次`+(item.unpriced?` · 未定价 ${item.unpriced} 次`:''),item.spent);
  }
  if(known<draw+edit||spent>amount)line('未分项（含旧版）',`${Math.max(0,draw+edit-known)} 次 · 未定价 ${Math.max(0,unpriced-unknown)} 次`,Math.max(0,spent-amount));
  if(!lines.children.length)lines.append(el('p','tiny','本月暂无绘图请求。'));
  body.append(lines);
 }
 $('showCosts').onclick=()=>{drawLedger();showDialog('drawCosts');readUsage()};
 function fixHint(b,j,actions){
  const code=j.diagnostic?.reason;
  if(state(j)==='unknown')return;
  if(['local_budget','local_quota','provider_quota'].includes(code)){
   actions.append(button('查看用量',()=>$('showCosts').click()));return;
  }
  const hint={size:['调整画幅','jobSize'],output_format:['调整格式','outputFormat'],format:['调整格式','outputFormat'],advanced_options:['重置高级参数','quality'],parameters:['重置高级参数','quality'],content_policy:['修改描述','jobPrompt'],reference:['检查参考图','refArea'],capabilities:['检查模型','drawCompare']}[code];
  if(!hint)return;
  actions.append(button(hint[0],()=>{
   if(submitting||loading)return;
   if(val('jobPrompt')&&val('jobPrompt')!==b.prompt&&!confirm('切换到失败任务的描述和参数？不会提交。'))return;
   if(!reuse(b))return;
   if(hint[1]==='quality'){
    for(const id of ['quality','outputFormat','compression','complexity','background'])$(id).value='';
    dirty();report('高级参数已恢复为服务默认值。请核对画幅和参考图后再提交。');
   }
   const target=$(hint[1]),field=target.getClientRects().length?target:$('jobSize');
   field.scrollIntoView({block:'nearest'});field.focus();
  },'jobLink fixJob'));
 }
 const title=b=>titles.get(b.id)||Array.from(b.prompt).slice(0,25).join('');
 function imageParams(b,w,h){const actual=`${w}x${h}`;return `${actual}${sizeNote(b.size,actual)} · ${parameters(b)}`}
 // Freeze individual jobs, their attempts and each batch's own metadata before
 // any asynchronous work. No prompts or model calls are submitted by this path.
 function savePlan(picks){
  return picks.filter(({j})=>savable(j)).map(({b,j})=>{
   const name=title(b)+(b.jobs.length>1?' · '+(b.jobs.indexOf(j)+1):'');
   return {b,j,name,cat:categoryFor(b),work:j.work,attempt:j.attempt};
  });
 }
 // Keep the signed-in home bundle small. Fetch this private tool on first use only.
 let resultGallery=null,loadingResults=false,pendingView=null;
 function loadResults(){
  if(resultGallery){resultGallery.paint();return}
  if(loadingResults)return;
  loadingResults=true;const status=$('resultLoading'),script=document.createElement('script');
  status.textContent='正在打开结果图库…';
  const failed=()=>{loadingResults=false;if(pendingView){pendingView=null;toast('看图组件加载失败，请再试一次。')}status.textContent='结果图库加载失败，请再次点击「结果图库」重试。'};
  script.onload=()=>{
   if(typeof resultTools==='undefined'){failed();return}
   resultGallery=resultTools.mount({batches:()=>batches,now:()=>Date.now()+skew,savable,stamp,source,savePlan,title,changed:()=>{paint();refresh()},
    busy:()=>saving||changing||submitting||writing,save:importResults});
   loadingResults=false;
   if(panel.open&&pendingView){view(pendingView);pendingView=null}
   if(panel.open&&!status.hidden){status.hidden=true;$('resultGallery').hidden=false;resultGallery.paint()}
  };
  script.onerror=()=>{script.remove();failed()};script.src='/results.js';document.head.append(script);
 }
 async function importResults(session,selection,build,progress){
  const check=()=>{
   if(session.owner!==owner||session.rev!==rev||writing||!panel.open)throw Error('作品库已变化。');
  };
  if(saving||changing||submitting)throw Error('另一个操作尚未完成。');
  check();saving=true;const loaded=[];
  try{
   controls();
   for(const entry of selection){
    check();progress(`正在准备图片 ${loaded.length+1} / ${selection.length}…`);
    const {url,width,height}=await api('upload?fromJob=1',{work:entry.work,attempt:entry.attempt});
    check();loaded.push({...entry,url,width,height,params:imageParams(entry.b,width,height)});
   }
   const rows=build(loaded),sources=loaded.map(({work,attempt,url})=>({work,attempt,url}));
   for(const {url,width:w,height:h} of loaded){coverShapes[url]=w===h?'square':w>h?'wide':'tall';coverSizes[url]=[w,h]}
   progress('正在写入作品库…');let issue;
   if(!await commit(rows,[],null,e=>{issue=e},sources))throw issue||Error('保存未确认。');
   for(const {work,attempt} of loaded){
    const job=batches.flatMap(b=>b.jobs).find(j=>j.work===work&&j.attempt===attempt);
    if(job)job.inLibrary=true;
   }
  }finally{
   try{await refresh()}finally{saving=false;if(panel.open)paint();controls()}
  }
 }
 async function saveResults(b,jobs){
  return savePlanResults(savePlan(jobs.map(j=>({b,j}))),false);
 }
 async function savePlanResults(plan,bulk){
  if(saving||changing||submitting||!plan.length)return;
  const total=plan.length,account=owner,status=$('historyResult');
  if(bulk&&!confirm(`将当前筛选中的 ${total} 张未入库结果保存到作品库？\n每张单独保存，沿用各批次的标题和分类，未选分类时存到「其他」。不会重新生图或清理临时结果。`))return;
  saving=true;let kept=0,skipped=0,issue='';
  if(bulk)status.classList.remove('jobWarn');
  const progress=()=>{if(bulk)setLine(status,`正在入库 ${kept+skipped+1} / ${total} · 已保存 ${kept} 张`)};
  try{
   report('');paint();controls();
   for(const {b,j,name,cat,work,attempt} of plan){
    if(owner!==account)throw Error('账号已切换，请刷新页面核对。');
    progress();let media;
    try{media=await api('upload?fromJob=1',{work,attempt})}
    catch(e){if(e.status===404){skipped++;continue}throw e}
    if(owner!==account)throw Error('账号已切换，请刷新页面核对。');
    const {url,width:w,height:h}=media,now=Date.now();
    coverShapes[url]=w===h?'square':w>h?'wide':'tall';coverSizes[url]=[w,h];
    const row={id:work,name,prompt:b.prompt,cat,engine:j.model,params:imageParams(b,w,h),memo:'',negative:'',tags:'',images:[url],time:now,updated:now,star:false};
    // Commit separately: a later failed/expired image cannot lose earlier saves.
    if(!await commit([row],[],null,null,[{work,attempt,url}])){issue='作品写入未确认，请刷新页面核对后再试。';break}
    j.inLibrary=true;kept++;
   }
  }catch(e){issue=e.status?`入库中断：${e.message}`:'入库中断，请检查网络和存储空间，刷新页面核对。'}
  finally{
   const result=[`已保存 ${kept} / ${total} 张`,skipped?`跳过 ${skipped} 张已入库或不可用的结果`:'',issue].filter(Boolean).join(' · ');
   if(bulk){status.classList.toggle('jobWarn',!!(issue||skipped));setLine(status,result)}
   else if(issue||skipped)report(result);
   toast(bulk||issue||skipped?result:`已保存 ${kept} 张到「${plan[0].cat}」`);
   try{await refresh()}finally{saving=false;if(panel.open)paint();controls()}
  }
 }
 async function sendEditor(b,j){
  if(saving||submitting)return;const ticket=epoch;const name=title(b);
  if(editingHere&&draft.length>=20)return report('当前作品已有 20 张图片。');
  if(editingHere&&val('prompt')&&val('prompt')!==b.prompt&&!confirm('使用这张图的描述替换当前提示词？'))return;
  try{const src=await dataURL(source(j)),img=new Image();img.src=src;await img.decode();if(ticket!==epoch)return;
   panel.close();if(!editingHere){editor();$('name').value=name;$('cat').value=categoryFor(b)}draft.push(src);thumbs();$('prompt').value=b.prompt;
   if(!editingHere||!val('engine'))$('engine').value=j.model;if(!editingHere||!val('params'))$('params').value=imageParams(b,img.naturalWidth,img.naturalHeight);
  }catch{report('没有读到可编辑的图片，请刷新后检查结果。')}
 }
 async function change(data){
  if(changing||submitting||saving)return;changing=true;controls();report('');
  try{await api('jobs',data);if(data.action.startsWith('retry'))watched.add(currentID);await refresh()}
  catch(e){report(e.status&&!e.uncertain?e.message:'操作结果未知，请先刷新历史并核对任务，避免重复计费。');await refresh()}
  finally{changing=false;controls()}
 }
 function retry(b,jobs,bulk){
  if(expired(b)){paint();return report(refNotice(b))}
  if(changing||submitting||!jobs.length)return;
  const price=jobs.every(j=>j.price)?'预估 '+money(jobs.reduce((n,j)=>n+j.price,0)):'含未定价模型';
  const warning=jobs.some(j=>state(j)==='unknown')?'上次结果未知，可能已扣费。请先核对服务商账单。\n':'';
  if(!confirm(`${warning}重新发送 ${jobs.length} 张的描述及已有参考图，${price}，可能再次计费。确认重试？`))return;
  change(bulk?{action:'retryFailed',batch:b.id,rev:b.rev,retry:jobs.map(j=>({id:j.id,attempt:j.attempt}))}:{action:'retry',id:jobs[0].id,attempt:jobs[0].attempt});
 }
 const elapsed=a=>!a?'':a.started?`等待 ${seconds(a.started-a.queued)} · 耗时 ${seconds((a.ended||Date.now()+skew)-a.started)}`:`等待 ${seconds((a.ended||Date.now()+skew)-a.queued)}`;
 function tick(){const b=active();if(!b)return;$('runElapsed').textContent=batchClock(b);for(const j of b.jobs.filter(live)){const t=grid.querySelector(`[data-job="${j.id}"] time`);if(t)t.textContent=elapsed(j.attempts?.at(-1))}}
 function diagnostics(b,j){
  const d=j.diagnostic,details=el('details','jobDetails'),a=j.attempts?.at(-1);
  const lines=[`任务 ${j.id} · 第 ${j.attempt} 次`,stamp(a?.queued||b.created*1000),`${b.refs?'images/edits':'images/generations'} · ${b.size}`,`服务配置 #${j.slot+1} · ${j.model}`,j.label&&`服务：${j.label}`,elapsed(a),d?.upstream&&`上游 HTTP ${d.upstream}`,d?.reason&&`原因：${d.reason}`,d?.requestId&&`请求 ID：${d.requestId}`].filter(Boolean);
  const text=lines.join('\n').replace(/(?:sk-|bearer\s+)[\w.-]+/gi,'[已隐藏]');
  details.append(el('summary','',j.attempt>1?'查看详情与重试记录':'查看技术详情'),el('pre','',text));
  for(const prev of (j.attempts||[]).slice(0,-1))details.append(el('p','tiny',`第 ${prev.attempt} 次 · ${stamp(prev.queued)} · ${labels[state(prev)]} · ${prev.message||''} ${elapsed(prev)}`));
  details.append(button('复制脱敏信息',async()=>{try{await navigator.clipboard.writeText(text);toast('已复制诊断信息')}catch{toast('复制受限，请选中详情手动复制')}}));return details
 }
 // The thumbnail response describes the original. Never label the 420px
 // preview as the actual output or fetch the original just to measure it.
 const previews=new IntersectionObserver(entries=>{
  for(const {target,isIntersecting} of entries)if(isIntersecting){previews.unobserve(target);target.preview?.()}
 });
 function resultCard(b,j,node,caption){
  const hero=button('',()=>view(j),'jobPic'),img=el('img',''),actual=el('small','');
  img.alt=j.model+' 生成结果';img.decoding='async';hero.append(img);node.append(hero);caption.append(actual);
  async function load(){
   if(!hero.isConnected)return;
   delete hero.preview;hero.onclick=()=>view(j);hero.replaceChildren(img);actual.textContent='正在加载预览…';
   let url;
   try{
    const r=await fetch(source(j)+'&thumb=1',{cache:'no-store'});
    if(!r.ok)throw Error();
    const size=r.headers.get('X-Original-Size');
    url=URL.createObjectURL(await r.blob());img.src=url;await img.decode();
    actual.textContent=size?'实际 '+size+sizeNote(b.size,size):'缩略图';
    actual.classList.toggle('jobWarn',!!size&&b.size!=='auto'&&b.size!==size);
   }catch{
    actual.className='jobWarn';actual.textContent='预览加载失败，请检查网络或临时结果是否过期。无需重新生图。';
    hero.replaceChildren(el('b','','点击重新加载预览'));hero.onclick=load;
   }finally{if(url)URL.revokeObjectURL(url)}
  }
  hero.preview=load;
 }
 function card(b,j){
  const node=el('article','jobCard'),bar=el('div','between jobBar'),caption=el('span',''),actions=el('div','flow');
  node.dataset.available=String(j.available);node.dataset.stage=j.stage||'';node.dataset.state=state(j);node.dataset.job=j.id;node.dataset.attempt=j.attempt;node.dataset.message=j.message;
  caption.append(el('b','',j.model),el('small','',(j.label||'模型 '+(j.slot+1))+(j.attempt>1?` · 第 ${j.attempt} 次`:'')),el('time','',elapsed(j.attempts?.at(-1))));bar.append(caption,actions);
  if(j.state==='done'&&j.available===false){
   node.append(el('div','jobPic','临时图已删除'));
  }else if(j.state==='done'){
   resultCard(b,j,node,caption);
   actions.append(button(editingHere?'添加到当前作品':'带入编辑器',()=>sendEditor(b,j)),button('继续改图',()=>continueEdit(b,j)),button('存到作品库',()=>saveResults(b,[j]),'ghost keepJob'));
  }else{
   const surface=el('div','jobPic'),title=state(j)==='failed'?'生成失败':j.state==='running'?(phases[j.stage]||labels.running):labels[state(j)];surface.append(el('b','',title));
   if(j.message)surface.append(el('p','',j.message));if(j.diagnostic?.advice)surface.append(el('p','',j.diagnostic.advice));
   if(state(j)==='unknown')surface.append(el('p','jobWarn','可能已扣费，不会自动重试。'));node.append(surface);
   if(live(j))actions.append(button('取消',()=>{if(j.state!=='running'||confirm('本次请求可能已计费，取消后将不再接收结果。继续？'))change({action:'cancel',id:j.id})}));
   if(j.state==='failed'){
    if(!expired(b)&&configRev===b.rev&&j.attempt<32)actions.append(button(state(j)==='unknown'?'核对后重试':'重试这张',()=>retry(b,[j],false)));
    fixHint(b,j,actions);actions.append(button('修改参数',()=>reuse(b)));if(!$('accounts').hidden)actions.append(button('模型设置',()=>settings(j.slot,b.rev)));
   }
  }
  node.append(bar);if(j.state==='failed'||j.attempt>1)node.append(diagnostics(b,j));return node
 }
 // Both entry points share a snapshot; never ask the server to delete by
 // time alone. The server also checks owner, final state and attempt totals.
 function rangeFor(scope,now){
  return studioTools.cleanupRange(val(scope+'Range'),val(scope+'From'),val(scope+'To'),now);
 }
 let storageRows=null,storageMessage='',storageTimer;
 function storagePreview(snapshot,message){
  storageRows=snapshot?.batches??null;storageMessage=message;
  if(snapshot?.now)skew=snapshot.now-Date.now();
  describeRange('storage');
 }
 $('userDialog').addEventListener('close',()=>{storageRows=null;clearTimeout(storageTimer)});
 let quick='all',visiblePicks=[],urgentCount=0;
 const filtered=()=>!!(quick!=='all'||val('jobSearch')||val('jobFilter')||val('jobModel'));
 function estimate(bytes){return bytes===null?'暂无法估算空间':`预计释放 ${bytesLabel(bytes)}`}
 function describeRange(scope){
  const admin=scope==='storage',list=admin?storageRows:batches,now=Date.now()+skew;
  const range=rangeFor(scope,now),hint=$(scope+'Hint');
  $(scope+'Dates').hidden=val(scope+'Range')!=='dates';
  const {rows,unsaved,bytes}=studioTools.cleanupPreview(list||[],range,savable);
  $(admin?'clearMyJobs':'clearFinished').disabled=!range||!rows.length||changing||saving||submitting||(!admin&&filtered());
  const text=!range?'请选择有效的开始和结束日期（含首尾）。':!list?storageMessage:!rows.length?'该范围暂无可清理的已结束批次。':
   `${admin?'本人':'将清理'} ${rows.length} 个已结束批次 · ${unsaved} 张尚未入库 · ${estimate(bytes)}`;
  if(hint.textContent!==text)hint.textContent=text;
  if(admin){
   clearTimeout(storageTimer);
   const hours=Number(val('storageRange'));
   if(list&&hours&&$('userDialog').open){
    const next=Math.min(...list.map(b=>(b.created+hours*3600+1)*1000-now).filter(n=>n>0));
    if(Number.isFinite(next))storageTimer=setTimeout(()=>describeRange('storage'),next+35);
   }
  }
 }
 for(const scope of ['history','storage']){
  for(const name of ['Range','From','To']){
   const field=$(scope+name);field.oninput=field.onchange=()=>describeRange(scope);
  }
 }
 async function clearFinished(scope='history'){
  if(changing||submitting||saving||!['history','storage'].includes(scope)||scope==='history'&&filtered())return false;
  if(!rangeFor(scope,Date.now()+skew))return false;
  const fields=['Range','From','To'].map(k=>$(scope+k));
  changing=true;$('clearFinished').disabled=true;controls();fields.forEach(el=>el.disabled=true);
  try{
   const current=await api('jobs'),range=rangeFor(scope,current.now);
   if(!range){toast('请选择有效的清理时间范围');return false}
   if(scope==='history'?(!panel.open||$('jobHistory').hidden||filtered()):(!$('userDialog').open||!$('storageCleanup').getClientRects().length))return false;
   const {rows:closed,unsaved,bytes}=studioTools.cleanupPreview(current.batches,range,savable);
   if(!closed.length){toast('该范围没有可清理的已结束批次');return false}
   if(!confirm(`提交时间：${range.label}\n清理当前账号 ${closed.length} 个已结束批次？\n将永久删除这些记录、重试用参考图和临时结果，其中 ${unsaved} 张结果尚未入库。\n${estimate(bytes)}（临时数据，数据库文件不会立即缩小）。\n不会删除作品库图片，也不影响进行中的批次。此操作无法撤销。`))return false;
   const finished=closed.map(b=>({id:b.id,attempts:b.jobs.reduce((sum,j)=>sum+j.attempt,0)}));
   await api('jobs',{action:'clearFinished',finished,window:{from:range.from,until:range.until}});
   fields[0].value='24';fields[1].value=fields[2].value='';describeRange(scope);
   toast(`已清理 ${closed.length} 个批次`);return true;
  }catch(e){toast(e.status&&!e.uncertain?e.message:'清理结果未知，请刷新生成历史核对');return false}
  finally{changing=false;fields.forEach(el=>el.disabled=false);controls();await refresh()}
 }
 $('clearFinished').onclick=()=>clearFinished('history');
 function setLine(line,value){
  if(line.textContent!==value)line.textContent=value;
  line.hidden=!value;
 }
 function warning(b,matches=b.jobs){
  const t=studioTools.retention({created:b.created,jobs:matches},Date.now()+skew,savable);
  if(!t.urgent)return '';
  const time=t.left>0?`剩余 ${studioTools.remaining(t.left)}（${stamp(t.until)} 到期）`:
   b.jobs.some(live)?'已达保留上限，本批结束后清理':'已到保留期限，可能已被清理';
  return `${t.unsaved} 张临时结果尚未入库 · ${time}。请及时存到作品库。`;
 }
 function attention(){
  const now=Date.now()+skew;
  return batches.filter(b=>studioTools.retention(b,now,savable).urgent).sort((a,b)=>a.created-b.created);
 }
 function badges(urgent){
  const bad=batches.flatMap(b=>b.jobs).filter(j=>j.state==='failed').length;
  const count=urgent.flatMap(b=>b.jobs).filter(savable).length;
  const note=count?`到期提醒 ${count}`:bad?`待查 ${bad}`:'';
  setLine($('historyBadge'),note);
  setLine($('expiryJump'),count&&!filtered()?`${count} 张未入库结果即将或已到期，查看最早到期批次 →`:'');
 }
 $('expiryJump').onclick=()=>{const first=attention()[0];if(first){currentID=first.id;paint();tab('now')}};
 // Update text in place. A timer must not detach focused history rows or reload images.
 function deadlines(){
  clearTimeout(expiryTimer);
  const now=Date.now()+skew,b=active();let next=Infinity,minute=false;
  for(const row of batches){
   const t=studioTools.retention(row,now,savable);
   if(t.unsaved&&t.left>86400000)next=Math.min(next,t.left-86400000);
   if(t.urgent&&t.left>0){minute=true;next=Math.min(next,t.left)}
   if(row.refsUntil>now){minute=true;next=Math.min(next,row.refsUntil-now)}
  }
  badges(attention());
  if(panel.open){
   // Only rebuild on entry into the 24-hour window, never on every clock tick.
   const visible=selection(now);
   if(visible.urgent!==urgentCount){history();return}
   const byBatch=new Map(visible.rows.map(row=>[String(row.b.id),row]));
   if(b){setLine($('jobRefNotice'),refNotice(b));setLine($('jobExpiry'),warning(b))}
   for(const el of $('jobRows').querySelectorAll('[data-retention]')){
    const row=byBatch.get(el.dataset.retention);if(!row)continue;
    setLine(el.querySelector('.refDeadline'),row.matches.some(j=>j.state==='failed')?refNotice(row.b):'');
    setLine(el.querySelector('.expiryFlag'),warning(row.b,row.matches));
   }
   describeRange('history');
   if(minute)next=Math.min(next,30000);
   const hours=Number(val('historyRange'));
   if(hours)for(const row of batches){const delay=(row.created+hours*3600+1)*1000-now;if(delay>0)next=Math.min(next,delay)}
  }
  if(Number.isFinite(next))expiryTimer=setTimeout(()=>{
   const current=active();
   if(panel.open&&current&&grid.children[0]?.dataset.expired!==String(expired(current)))paint();else deadlines();
  },Math.max(50,next+35));
 }
 const quickModes={all:'showAllJobs',unsaved:'showUnsaved',urgent:'showExpiring'};
 function selection(now){
  const q=val('jobSearch').toLowerCase(),filter=val('jobFilter'),model=val('jobModel');
  return studioTools.historySelection(batches,now,quick,(b,j)=>b.prompt.toLowerCase().includes(q)&&
   (!filter||state(j)===filter)&&(!model||j.model===model),savable);
 }
 function saveControls(){
  const save=$('saveHistory'),n=visiblePicks.length;
  save.disabled=!n||changing||saving||submitting;
  save.textContent=saving?'入库中…':n?`批量入库 ${n} 张`:'批量入库';
  for(const id of [...Object.values(quickModes),'jobSearch','jobFilter','jobModel'])$(id).disabled=saving;
  for(const btn of $('jobRows').querySelectorAll('.clearJob'))btn.disabled=saving||changing||submitting;
 }
 function history(){
  const rows=$('jobRows'),model=val('jobModel'),list=[];rows.replaceChildren();
  const names=[...new Set(batches.flatMap(b=>b.jobs.map(j=>j.model)))];$('jobModel').replaceChildren(new Option('全部模型',''),...names.map(n=>new Option(n,n)));if(names.includes(model))$('jobModel').value=model;
  $('historyCleanup').hidden=filtered()||!batches.some(b=>!b.jobs.some(live));
  const view=selection(Date.now()+skew);visiblePicks=view.picks;urgentCount=view.urgent;
  for(const [mode,id] of Object.entries(quickModes))press($(id),mode===quick);
  $('showUnsaved').textContent=`未入库 ${view.unsaved}`;$('showExpiring').textContent=`即将到期 ${view.urgent}`;
  for(const {b,matches} of view.rows){
   list.push(...matches);const row=el('div','jobRow'),pick=button('',()=>{currentID=b.id;paint();tab('now')},'');pick.dataset.retention=b.id;
   const retained=matches.filter(saved).length,problem=matches.find(j=>j.state==='failed');
   pick.append(el('b','',b.prompt),el('span','tiny',`${stamp(b.created*1000)} · ${frame(b.size)} · ${summary(matches)}`),el('span','tiny',`${[...new Set(matches.map(j=>j.model))].join(' / ')} · 已保存 ${retained}/${matches.length} · ${stamp(b.created*1000+604800000)} 到期`));
   if(problem)pick.append(el('span','tiny jobWarn',problem.message));
   pick.append(el('span','tiny refDeadline'),el('span','expiryFlag'));row.append(pick);
   if(!filtered()&&!b.jobs.some(live))row.append(button('清理',()=>{if(confirm(`清理这批任务及临时图片？还有 ${b.jobs.filter(savable).length} 张未保存，已入库作品不受影响。`))change({action:'delete',batch:b.id})},'clearJob'));
   rows.append(row);
  }
  saveControls();deadlines();
  if(!list.length)rows.append(el('p','tiny',batches.length?'没有匹配的生成记录':'暂无生成记录'));
  const done=list.filter(j=>j.state==='done'),failed=list.filter(j=>state(j)==='failed'),count=done.length+failed.length;
  const durations=done.map(j=>j.attempts?.at(-1)).filter(a=>a?.started&&a.ended),average=durations.length?seconds(durations.reduce((n,a)=>n+a.ended-a.started,0)/durations.length):'—';
  $('jobStats').textContent=list.length?`${summary(list)} · 已知结果成功率 ${count?Math.round(done.length/count*100)+'%':'—'} / 失败率 ${count?Math.round(failed.length/count*100)+'%':'—'} · 成功平均耗时 ${average}（仅统计有计时的最后一次）`:'';
 }
 function applyFilter(){setLine($('historyResult'),'');history()}
 for(const id of ['jobSearch','jobModel','jobFilter'])$(id).oninput=applyFilter;
 for(const [mode,id] of Object.entries(quickModes))$(id).onclick=()=>{quick=mode;applyFilter()};
 $('saveHistory').onclick=()=>savePlanResults(savePlan(visiblePicks),true);
 function paint(){
  if(!panel.open)return;
  const b=active();$('jobBlank').hidden=!!b;$('jobBatch').hidden=!b;
  const pending=batches.flatMap(v=>v.jobs).filter(live).length;
  $('jobsNow').textContent=pending?`任务与结果 · ${pending}`:'任务与结果';$('jobsPast').textContent=`生成历史${batches.length?' · '+batches.length:''}`;
  if(b){
   const total=b.jobs.length,done=b.jobs.filter(j=>j.state==='done'&&j.available!==false).length,waiting=b.jobs.filter(live).length;
   $('jobCaption').textContent=`${stamp(b.created*1000)} · 请求 ${frame(b.size)} · ${parameters(b)}`;$('batchPrompt').textContent=b.prompt;
   $('jobStatus').textContent=summary(b.jobs);$('jobProgress').hidden=!waiting;$('jobProgress').max=total;$('jobProgress').value=total-waiting;
   $('jobSave').hidden=total===1||!done;$('jobSave').disabled=saving||!b.jobs.some(savable);$('jobSave').textContent=saving?'保存中…':'保存成功项';$('jobSave').onclick=()=>saveResults(b,b.jobs);
   $('useJob').onclick=()=>reuse(b);$('compareJobs').hidden=done<2;$('compareJobs').onclick=()=>studioTools.compare(b,source);
   const failed=b.jobs.filter(j=>j.state==='failed'&&j.diagnostic&&!j.diagnostic.unknown&&j.attempt<32);
   $('retryFailed').hidden=expired(b)||total===1||!failed.length||b.rev!==configRev;$('retryFailed').onclick=()=>retry(b,failed,true);$('retryFailed').textContent=`只重试失败 ${failed.length} 张`;
   showMetrics(b);destination(b,done);$('resultTitle').hidden=!done;grid.style.setProperty('--pairs',Math.min(2,total));
   if(grid.dataset.batch!==String(b.id)){grid.dataset.batch=b.id;grid.replaceChildren();$('resultTitle').value=titles.get(b.id)||''}
   b.jobs.forEach((j,i)=>{
    let node=grid.children[i];
    if(!node||(j.state==='failed'&&node.dataset.rev!==String(configRev))||node.dataset.available!==String(j.available)||node.dataset.job!==String(j.id)||node.dataset.state!==state(j)||node.dataset.stage!==(j.stage||'')||node.dataset.message!==j.message||node.dataset.attempt!==String(j.attempt)||node.dataset.expired!==String(expired(b))){
     const next=card(b,j);next.dataset.rev=String(configRev);next.dataset.expired=String(expired(b));if(node)node.replaceWith(next);else grid.append(next);node=next;
    }
    const btn=node.querySelector('.keepJob');if(btn){btn.disabled=saving||!savable(j);btn.textContent=saved(j)?'已保存':trashed(j)?'已在回收站':!savable(j)?'结果不可用':'存到作品库'}
   });
  }else{grid.replaceChildren();delete grid.dataset.batch}
  previews.disconnect();for(const hero of grid.querySelectorAll('button.jobPic'))if(hero.preview)previews.observe(hero);
  history();resultGallery?.paint();
  clearInterval(clock);if(pending)clock=setInterval(tick,1000);
 }
 $('resultTitle').oninput=()=>titles.set(currentID,val('resultTitle'));
 function monitor(){
  if(refDraft.completed(batches,references.revision)&&!references.busy&&$('autoClearRefs').checked)references.clear();
  const pending=batches.flatMap(b=>b.jobs).filter(live).length;
  $('drawBadge').hidden=!pending;$('drawBadge').textContent=`处理中 ${pending}`;if(!panel.open)deadlines();
  for(const b of batches){
   if(b.jobs.some(live)){watched.add(b.id);continue}
   if(!watched.delete(b.id))continue;
   const note=$('jobNotification');note.textContent=`生成结束 · ${summary(b.jobs)}　查看结果 →`;
   if(!panel.open||currentID!==b.id){note.hidden=false;note.onclick=()=>{note.hidden=true;if(panel.open){currentID=b.id;paint();tab('now')}else open({batch:b.id})}}
   else toast(`生成结束 · ${summary(b.jobs)}`);
  }
  return pending;
 }
 let usageSerial=0,usageRefreshed=0;
 async function readUsage(){
  const ticket=epoch,seq=++usageSerial;
  try{const stats=await api('usage');if(ticket!==epoch||seq!==usageSerial)return;if(!stats.users?.[0])throw Error('用量暂不可用');usage={...stats.users[0],models:stats.models||[],month:stats.month};$('usageError').textContent=''}
  catch{if(ticket!==epoch||seq!==usageSerial)return;usage=null;$('usageError').textContent='暂时无法获取用量，任务照常刷新。提交仍会检查本站预算。'}
  usageRefreshed=Date.now();if($('drawCosts').open)drawLedger();controls();
 }
 async function refresh(){
  if(!owner)return;const id=++serial;clearTimeout(poll);
  try{
   const data=await api('jobs');if(id!==serial)return;batches=data.batches;if(data.now)skew=data.now-Date.now();
   if(storageRows&&$('userDialog').open)storagePreview(data,'');
   if(!active())currentID=batches[0]?.id||0;
   for(const map of [destinations,titles])for(const id of map.keys())if(!batches.some(b=>b.id===id))map.delete(id);
   $('jobError').textContent='';const pending=monitor();paint();
   if(panel.open){controls();if(!pending||!usage||Date.now()-usageRefreshed>5000)readUsage()}
   if(pending)poll=setTimeout(refresh,panel.open?1800:4000);
  }catch(e){if(id!==serial)return;$('jobError').textContent='任务刷新失败，保留上次结果。7 秒后重新检查。';
   if(panel.open||watched.size){$('drawBadge').hidden=false;$('drawBadge').textContent='刷新失败';poll=setTimeout(refresh,7000)}}
 }
 async function modelsFor(ticket,slots){
  loading=true;controls();
  try{const data=await api('ai');if(ticket!==epoch)return;
   const changed=configRev&&configRev!==data.rev&&slots?.length;chooseModels(data,slots);
   if(changed){for(const p of models)p.check.checked=false;report('服务设置已变更，请确认并重新选择模型。')}}catch{if(ticket===epoch){models=[];$('drawCompare').replaceChildren();report('读取绘图配置失败，请重新打开控制台。')}}
  finally{if(ticket===epoch){loading=false;controls();paint()}}
 }
 let resumeSlot;
 async function settings(slot,rev){
  if($('accounts').hidden)return;resumeSlot=selected().map(m=>m.slot);await openAdmin('aiTab');
  if(rev===aiSettingsRev&&providers[slot]){$('providerPick').value=slot;loadProvider()}
 }
 $('userDialog').addEventListener('close',()=>{if(panel.open&&resumeSlot){const slots=resumeSlot;resumeSlot=null;modelsFor(epoch,slots);refresh()}});
 $('jobSettings').onclick=()=>settings(selected()[0]?.slot,configRev);
 form.onsubmit=async e=>{
  e.preventDefault();if(submitting||changing||$('jobSubmit').disabled)return;
  const text=val('jobPrompt');if(!text||new Blob([text]).size>16000)return report('请填写画面描述，最多 16 KB。');
  if(requestUnclear&&!confirm('上次提交结果尚未确认，请先查看生成历史与账单。仍要新建一批可能计费的任务？'))return;
  const token=uid(),ticket=epoch;requestUnclear=false;submitting=true;controls();report('');
  const revision=references.revision,autoClear=$('autoClearRefs').checked;
  const data={action:'create',token,rev:configRev,slots:selected().map(p=>p.slot),prompt:text,size:val('jobSize'),count:Number(val('drawCount')),refs:references.refs,mask:references.mask,options:inputOptions()};
  try{
   const result=await api('jobs',data);lastSubmitted=text;currentID=result.id;watched.add(result.id);usageRefreshed=0;
   refDraft.submit(result.id,revision,data.refs.length&&autoClear);
   const preferred=editingHere?val('cat'):category;if(cats.slice(1).includes(preferred))destinations.set(result.id,preferred);
   if(lastTitle&&text===lastPrompt)titles.set(result.id,lastTitle);
   if(panel.open&&ticket===epoch){tab('now');$('jobStatus').textContent=`已提交 ${result.count} 张，等待读取任务…`}
   await refresh();
  }catch(e){requestUnclear=!e.status||e.uncertain||e.status>=500;const message=requestUnclear?'提交结果未知，请先刷新生成历史，避免重复计费。':`未提交：${e.message}`;
   report(message);if(!panel.open)toast(message);if(requestUnclear)refresh();
  }finally{submitting=false;controls()}
 };
 async function open(opts={}){
  if((opts.editor||opts.prompt)&&hasDraft()&&!confirm('带入新描述将替换生图草稿并清空参考图和蒙版，继续吗？'))return;
  const ticket=++epoch;editingHere=!!opts.editor;
  if(opts.editor||opts.prompt){preferredSize='auto';references.clear();$('jobPrompt').value=opts.editor?val('prompt'):opts.prompt;lastPrompt=val('jobPrompt');lastTitle=opts.title||(opts.editor?val('name'):'')}
  if(opts.batch)currentID=opts.batch;
  const slots=selected().map(m=>m.slot);$('jobSettings').hidden=$('accounts').hidden;$('jobNotification').hidden=true;
  quick='all';if(!saving)setLine($('historyResult'),'');
  $('historyRange').value='24';$('historyFrom').value=$('historyTo').value='';
  $('jobForm').scrollTop=0;$('jobSearch').value='';$('jobFilter').value='';$('jobModel').value='';presets();grid.replaceChildren();delete grid.dataset.batch;usageRefreshed=0;
  if(!requestUnclear)report('');showDialog('jobDialog');tab(opts.history?'past':opts.batch?'now':'form');paint();
  modelsFor(ticket,slots.length?slots:undefined);await refresh();
 }
 $('jobsGallery').onclick=$('stepGallery').onclick=()=>tab('gallery');
 $('jobsNow').onclick=$('stepResults').onclick=()=>tab('now');$('jobsPast').onclick=$('stepPast').onclick=()=>tab('past');$('stepForm').onclick=()=>tab('form');$('jobRefresh').onclick=refresh;
 $('jobsOpen').onclick=()=>open({history:true});$('drawOpen').onclick=()=>open();$('useStudio').onclick=()=>open({editor:true});
 panel.addEventListener('close',()=>{previews.disconnect();pendingView=null;resultGallery?.reset();++epoch;references.cancelPending();deadlines();clearInterval(clock);grid.replaceChildren();$('jobRows').replaceChildren();$('wordAnswer').textContent='';$('wordUse').hidden=true;$('wordUndo').hidden=true;originalText=null;appliedText='';assistantSource='';
  const n=active()?.jobs.filter(savable).length;if(n)toast(`还有 ${n} 张未入库，临时图片自提交起保留 7 天`);else if(batches.some(b=>b.jobs.some(live)))toast('已在后台生成，可从生成历史查看进度。')});
 function hasDraft(){
  return $('resultImport').open||submitting||saving||assistantBusy||references.busy||!!references.refs.length||!!references.mask||
   (!!val('jobPrompt')&&val('jobPrompt')!==lastSubmitted)||!$('wordUse').hidden||
   batches.some(b=>titles.get(b.id)&&b.jobs.some(savable));
 }
 return {open,sync:refresh,clearFinished,storagePreview,hasDraft};
})();
