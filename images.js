// Private image tools. A query uses a transient JPEG preview, never an AI provider.
const photoTools=(()=>{
 const visual=$('visualDialog'),results=$('visRows');
 let reviewedRev=-1,cachedRev=-1,indexing=null,visualTicket=0,nearTicket=0,nearTimer,reference='',pairs=false;
 async function lookup(params,active){
  const start=rev;
  while(cachedRev!==start){
   if(!active())return null;
   if(rev!==start)throw Error('作品库已变化，请重新检索');
   if(!indexing){
    indexing=api('visual',{rev:start,action:'index'}).then(r=>{if(!r.more)cachedRev=start}).finally(()=>{indexing=null});
   }
   await indexing;
  }
  if(!active())return null;
  const response=await api('visual',{rev:start,...params});
  if(!active())return null;
  if(rev!==start)throw Error('作品库已变化，请重新检索');
  return response;
 }
 function thumb(src){const img=el('img','');img.alt='';img.loading='lazy';img.src=src+'?thumb=1';return img}
 function hit(v,small=false){
  const r=items.find(w=>w.id===v.work),btn=el('button',small?'':'visHit'),label=el('span','');
  const score=(v.score||0)+'%';btn.title=r.name;btn.setAttribute('aria-label','查看 '+r.name);
  if(small)label.textContent=score;
  else{label.append(el('b','',r.name));if(!pairs)label.append(el('em','',score))}
  btn.append(thumb(v.src),label);
  btn.onclick=()=>{
   if(!small&&!pairs)visual.close();
   // Opening a candidate should not discard the other side of the comparison.
   const live=items.find(row=>row.id===r.id);if(!live)return scan();
   openDetail(live,live.images.indexOf(v.src))};return btn;
 }
 function related(){
  const ticket=++nearTicket,work=current.id,src=current.images[index];clearTimeout(nearTimer);
  $('relatedWorks').hidden=true;$('nearPics').replaceChildren();
  if(current.demo||items.length<2)return;
  const active=()=>nearTicket===ticket&&$('detail').open&&current.id===work&&current.images[index]===src;
  nearTimer=setTimeout(async()=>{
   if(!active())return;
   try{
    const data=await lookup({action:'related',work,src},active);
    if(!data?.hits.length||!active())return;
    $('nearHint').textContent=data.partial?'部分匹配':'按当前图片匹配';
    $('nearPics').replaceChildren(...data.hits.map(v=>hit(v,true)));$('relatedWorks').hidden=false;
   }catch{/* Optional recommendations must not interrupt reading. */}
  },350);
 }
 $('detail').addEventListener('close',()=>{if(!$('detail').open){nearTicket++;clearTimeout(nearTimer)}});
 function member(v){
  const r=items.find(w=>w.id===v.work),box=el('div',''),line=el('div','tiny'),remove=el('button','visRemove','移入回收站');
  line.append(el('span','',`${r.images.length} 张 · ${date(r.time)}`),remove);box.append(hit(v),line);
  remove.setAttribute('aria-label',`将「${r.name}」移入回收站`);
  remove.onclick=async()=>{
   if(writing||!confirm(`将「${r.name}」整件作品移入回收站？包含 ${r.images.length} 张图片和提示词。\n相似不代表重复。分享与广场发布将撤销，作品在 30 天内可恢复。`))return;
   remove.disabled=true;
   if(await commit([],[r.id])){toast('已移入回收站');if(visual.open)scan()}
   else remove.disabled=false;
  };return box;
 }
 function pairRow(pair){
  const row=el('div','visPair'),label=el('div','visScore',pair.score+'%');label.append(el('small','','相似度'));
  row.append(member(pair.left),label,member(pair.right));return row;
 }
 function clearResults(message){
  results.replaceChildren();results.classList.toggle('pairs',pairs);$('visCount').textContent=message;$('visCoverage').textContent='';
 }
 async function scan(){
  const ticket=++visualTicket,active=()=>ticket===visualTicket&&visual.open;
  if(!items.length)return clearResults('作品库还没有图片，先保存一件作品吧。');
  if(!pairs&&!reference)return clearResults('选择图片后，这里会显示最相似的作品。');
  clearResults(cachedRev===rev?'正在匹配…':'正在建立私人索引，首次检索可能需要一点时间…');
  try{
   const query=pairs?{action:'pairs',threshold:Number(val('visThreshold'))}:{action:'search',image:await compressedPreview(reference)};
   if(!active())return;
   const data=await lookup(query,active);if(!data||!active())return;
   reviewedRev=rev;const rows=pairs?data.pairs:data.hits;
   $('visCount').textContent=pairs?(rows.length?`${rows.length} 组待核对`:'当前阈值下没有发现相似作品'):`最相似的 ${rows.length} 件作品`;
   $('visCoverage').textContent=`已检索 ${data.scanned} 张`+(data.skipped?` · 跳过 ${data.skipped} 张`:'')+(data.partial?' · 仅展示部分结果':'');
   results.replaceChildren(...rows.map(v=>pairs?pairRow(v):hit(v)));
  }catch(e){if(active())clearResults(e.message||'检索失败，请换一张图片再试')}
 }
 function tab(review){
  pairs=review;press($('visSearch'),!pairs);press($('visPairs'),pairs);
  $('visualTitle').textContent=pairs?'相似查重':'以图搜图';$('visQuery').hidden=pairs;$('visDedupe').hidden=!pairs;
  $('visSource').hidden=!reference;$('visDrop').hidden=!!reference;
  if(!visual.open)showDialog('visualDialog');visual.scrollTop=0;scan();
 }
 function resetQuery(){
  ++visualTicket;if(reference)URL.revokeObjectURL(reference);reference='';$('visPreview').removeAttribute('src');$('visName').textContent='';results.replaceChildren();
 }
 function queryFile(file){
  if(!file||pairs)return;
  if(!/^image\/(jpeg|webp|gif|png)$/.test(file.type)||!file.size||file.size>30*1024*1024)return toast('请选择 30 MB 以内的 PNG、JPEG、WebP 或 GIF');
  resetQuery();reference=URL.createObjectURL(file);$('visName').textContent=file.name;$('visPreview').src=reference;tab(false);
 }
 $('imageSearch').onclick=$('visSearch').onclick=()=>tab(false);$('similarReview').onclick=$('visPairs').onclick=()=>tab(true);
 $('visThreshold').onchange=$('visRescan').onclick=scan;
 $('visDrop').onclick=$('visReplace').onclick=()=>$('queryPic').click();
 $('queryPic').onchange=e=>{queryFile(e.target.files[0]);e.target.value=''};
 visual.onclose=resetQuery;
 for(const id of ['detail','editor'])$(id).addEventListener('close',()=>{
  if(visual.open&&pairs&&reviewedRev!==rev&&!$('detail').open&&!$('editor').open)scan();
 });
 visual.ondragover=e=>{e.preventDefault();$('visDrop').classList.add('over')};visual.ondragleave=()=>$('visDrop').classList.remove('over');
 visual.ondrop=e=>{e.preventDefault();visual.ondragleave();queryFile(e.dataTransfer.files[0])};
 visual.onpaste=e=>{if(e.clipboardData.files.length){e.preventDefault();queryFile(e.clipboardData.files[0])}};

 // Keep rating and color independent in a mixed batch. These are private fields.
 function badge(r){
  const box=el('div','ivBadge');if(r.rating)box.append(el('b','','★ '+r.rating));
  if(r.color){const dot=el('i','');dot.style.backgroundColor=r.color;box.append(dot,el('span','',r.colorName||r.color))}
  return box;
 }
 function showMark(){$('markBar').hidden=!!current.demo;$('markStatus').replaceChildren(badge(current))}
 const selected=()=>visibleWorks.filter(r=>picked.has(r.id));
 let group=[],batch=false,rating=0,color='',rateChanged=false,colorChanged=false;
 function syncMark(){
  [...$('workRating').children].forEach((b,i)=>{b.classList.toggle('active',i<rating);press(b,i+1===rating)});
  for(const b of $('colorPicks').children)press(b,b.dataset.color===color);
  $('markApply').disabled=!(rateChanged||colorChanged);
 }
 function chooseRating(n){rating=n;rateChanged=true;syncMark()}
 for(let i=1;i<=5;i++){
  const b=el('button','','★');b.setAttribute('aria-label',`${i} 星`);b.onclick=()=>chooseRating(i);$('workRating').append(b);
 }
 $('unsetRating').onclick=()=>chooseRating(0);
 function chooseColor(hex,name){
  color=hex;colorChanged=true;$('colorLabel').value=hex||'#6355ca';$('colorName').value=name;syncMark();
 }
 $('unsetColor').onclick=()=>chooseColor('','');
 $('colorLabel').oninput=$('colorName').oninput=()=>{color=val('colorLabel');colorChanged=true;syncMark()};
 function mark(multiple){
  batch=multiple;group=batch?selected():[current];if(!group.length)return;
  const first=group[0];rating=group.every(r=>r.rating===first.rating)?first.rating||0:0;
  const same=group.every(r=>r.color===first.color&&r.colorName===first.colorName);
  color=same?first.color||'':'';$('colorLabel').value=color||'#6355ca';$('colorName').value=same?first.colorName||'':'';
  rateChanged=colorChanged=false;$('colorPicks').replaceChildren();
  const colors=new Map(['#ee625a','#ed9226','#e6bf32','#37ad78','#409cea','#6355ca','#d15bab','#79818e'].map(v=>[v,'']));
  for(const r of items)if(r.color&&colors.size<24)colors.set(r.color,r.colorName||'');
  for(const [hex,name] of colors){
   const b=el('button','ivDot');b.title=name||hex;b.setAttribute('aria-label',b.title);b.style.backgroundColor=hex;b.dataset.color=hex;
   b.onclick=()=>chooseColor(hex,name);$('colorPicks').append(b);
  }
  $('markTitle').textContent=batch?`标记 ${group.length} 件作品`:'评分与颜色标记';
  $('markNote').textContent=batch?'只更新你调整的项目，不改变其余标记。':'评分和颜色仅自己可见，不影响原有分享。';
  syncMark();showDialog('markDialog');
 }
 $('markOpen').onclick=()=>mark(false);$('batchMark').onclick=()=>mark(true);
 $('markApply').onclick=async()=>{
  const rows=group.map(r=>({...r,...(rateChanged?{rating}:{}),...(colorChanged?{color,colorName:color?val('colorName'):''}:{})}));
  $('markApply').disabled=true;
  if(!await commit(rows))return syncMark();
  $('markDialog').close();if(batch)selectionMode(false);else{current=rows[0];showMark()}
  toast('已保存评分与标记');
 };

 // Preview names in the same order as the selection. Never rename media on disk.
 let renamed=[];
 for(const key of ['日期','模型','序号','原名','分类']){
  const b=el('button','','{'+key+'}');b.type='button';
  b.onclick=()=>{const field=$('renamePattern');field.setRangeText(b.textContent,field.selectionStart,field.selectionEnd,'end');field.focus();previewNames()};
  $('renameTokens').append(b);
 }
 function previewNames(){
  const start=Number(val('renameStart')),width=Number(val('renameWidth')),pattern=val('renamePattern'),seen=new Set();
  const outside=new Set(items.filter(r=>!picked.has(r.id)).map(r=>r.name));let error='',conflict=false;
  renamed=[];$('renamePreview').replaceChildren();
  group.forEach((r,i)=>{
   const fields={日期:date(r.time).replaceAll('.','-'),模型:r.engine||'未标注',序号:String(start+i).padStart(width,'0'),原名:r.name,分类:r.cat};
   const name=pattern.replace(/\{(日期|模型|序号|原名|分类)\}/g,(_,k)=>fields[k]).trim();
   if(!name||Array.from(name).length>90)error='名称不能为空，也不能超过 90 个字符。';
   if(seen.has(name))error='新名称有重复，请加上 {序号} 区分。';seen.add(name);
   if(outside.has(name)&&r.name!==name)conflict=true;
   if(r.name!==name)renamed.push({...r,name});
   const row=el('div','ivRow');row.append(thumb(r.images[0]),el('span','',r.name),el('i','','→'),el('b','',name));row.title=r.name+' → '+name;$('renamePreview').append(row);
  });
  if(!$('renameStart').validity.valid)error='请填写有效的起始序号。';
  $('renameSummary').textContent=`将修改 ${renamed.length} / ${group.length} 件作品`;
  $('renameHint').textContent=error||(conflict?'部分名称与其他作品同名。':'')+'仅修改作品标题，原图文件名不变。';
  $('renameHint').classList.toggle('warn',!!error||conflict);$('renameApply').disabled=!!error||!renamed.length;
 }
 $('renameBatch').onclick=()=>{group=selected();if(group.length){previewNames();showDialog('renameDialog')}};
 $('renameForm').oninput=previewNames;
 $('renameForm').onsubmit=async e=>{
  e.preventDefault();previewNames();if($('renameApply').disabled||!confirm(`确认修改 ${renamed.length} 件作品标题？将保留历史版本，并撤销对应的分享和广场投稿。`))return;
  $('renameApply').disabled=true;
  if(await commit(renamed.map(r=>({...r,updated:Date.now()})))){$('renameDialog').close();selectionMode(false);toast('已批量重命名')}
  else previewNames();
 };

 // All coordinates are pixels after rotating. Only the final render uses the
 // requested resolution. The original is never rewritten or deleted.
 const tool=$('picDialog'),canvas=$('picPreview'),ratios=$('cropRatios').querySelectorAll('button');
 let bitmap=null,turn=0,picTicket=0,drag=null,saving=false,fetchImage;
 const num=id=>Math.round(Number(val(id)))||0,clamp=(v,lo,hi)=>Math.min(hi,Math.max(lo,v));
 const bounds=()=>turn%2?[bitmap.height,bitmap.width]:[bitmap.width,bitmap.height];
 function rect(){
  const [width,height]=bounds(),w=clamp(num('picW'),1,width),h=clamp(num('picH'),1,height);
  return {w,h,x:clamp(num('picX'),0,width-w),y:clamp(num('picY'),0,height-h)};
 }
 function syncRect(){
  const a=rect(),[w,h]=bounds();
  for(const [k,max] of Object.entries({W:w,H:h,X:w-a.w,Y:h-a.h})){
   const field=$('pic'+k);field.max=max;field.value=a[k.toLowerCase()];
  }
 }
 function output(a){
  const w=num('picOutput'),h=Math.max(1,Math.round(w*a.h/a.w));
  return {w,h,valid:w>0&&$('picOutput').validity.valid&&h<=16384&&w*h<=24000000};
 }
 function renderImage(target,a,w,h){
  target.width=w;target.height=h;const ctx=target.getContext('2d');
  if(val('picFormat')==='image/jpeg'){ctx.fillStyle='#fff';ctx.fillRect(0,0,w,h)}
  ctx.save();ctx.imageSmoothingQuality='high';ctx.scale(w/a.w,h/a.h);ctx.translate(-a.x,-a.y);
  const offset=[[0,0],[bitmap.height,0],[bitmap.width,bitmap.height],[0,bitmap.width]][turn];
  ctx.translate(...offset);ctx.rotate(turn*Math.PI/2);ctx.drawImage(bitmap,0,0);ctx.restore();
  const text=val('watermarkText');if(!text)return;
  const side=Math.min(w,h),size=side*num('picFont')/100,pad=.05*side,pos=val('watermarkPos');
  ctx.font=`600 ${size}px system-ui,sans-serif`;ctx.fillStyle=val('picInk');ctx.globalAlpha=num('picOpacity')/100;
  ctx.shadowColor='rgba(0,0,0,.5)';ctx.shadowBlur=size*.13;ctx.shadowOffsetY=size*.045;
  ctx.textAlign=pos==='c'?'center':pos[1]==='r'?'right':'left';ctx.textBaseline='middle';
  ctx.fillText(text,pos==='c'?w/2:pos[1]==='r'?w-pad:pad,pos==='c'?h/2:pos[0]==='b'?h-pad-size/2:pad+size/2,w-2*pad);
 }
 function redraw(){
  if(!bitmap)return;
  const a=rect(),[w,h]=bounds(),ratio=Math.min(1,1100/Math.max(a.w,a.h)),out=output(a);
  canvas.classList.toggle('movable',a.w<w||a.h<h);
  renderImage(canvas,a,Math.max(1,Math.round(a.w*ratio)),Math.max(1,Math.round(a.h*ratio)));
  $('picOpacityValue').value=num('picOpacity')+'%';$('picFontValue').value=num('picFont')+'%';
  $('picOutputH').value=out.valid?out.h:'';
  $('picSize').textContent=out.valid?`导出 ${out.w} × ${out.h} px · ${turn*90}°`:'请将长边控制在 16384 px、总像素 2400 万以内';
  $('picExport').disabled=$('picKeep').disabled=!out.valid||saving;
 }
 function center(ratio){
  if(!bitmap)return;
  const [w,h]=bounds();
  const cw=ratio?Math.max(1,Math.round(Math.min(w,h*ratio))):w,ch=ratio?Math.max(1,Math.round(Math.min(h,w/ratio))):h;
  $('picW').value=$('picOutput').value=cw;$('picH').value=ch;
  $('picX').value=Math.floor((w-cw)/2);$('picY').value=Math.floor((h-ch)/2);
  for(const b of ratios)press(b,Number(b.dataset.ratio)===ratio);syncRect();redraw();
 }
 for(const b of ratios)b.onclick=()=>center(Number(b.dataset.ratio));
 $('picRight').onclick=()=>{turn=(turn+1)%4;center(0)};$('picLeft').onclick=()=>{turn=(turn+3)%4;center(0)};
 $('picEdits').oninput=e=>{
  if(!bitmap)return;
  if(['picW','picH'].includes(e.target.id)){for(const b of ratios)press(b,false);$('picOutput').value=rect().w}
  redraw();
 };
 $('picEdits').onchange=()=>{if(bitmap){syncRect();redraw()}};
 canvas.onpointerdown=e=>{
  if(!bitmap||!canvas.classList.contains('movable')||e.button!==0)return;
  const a=rect(),box=canvas.getBoundingClientRect();drag={...a,left:e.clientX,top:e.clientY,k:Math.max(a.w/box.width,a.h/box.height)};
  canvas.setPointerCapture(e.pointerId);
 };
 canvas.onpointermove=e=>{
  if(!drag||!bitmap||!canvas.hasPointerCapture(e.pointerId))return;
  $('picX').value=Math.round(drag.x+(drag.left-e.clientX)*drag.k);$('picY').value=Math.round(drag.y+(drag.top-e.clientY)*drag.k);syncRect();redraw();
 };
 canvas.onlostpointercapture=()=>drag=null;
 function reset(){
  turn=0;drag=null;$('watermarkText').value='';$('picInk').value='#ffffff';$('watermarkPos').value='br';
  $('picFont').value=6;$('picOpacity').value=75;$('picFormat').value='image/jpeg';center(0);
 }
 $('picReset').onclick=reset;
 function infoTab(info){
  press($('picInfoTab'),info);press($('picEditTab'),!info);$('picData').hidden= !info;$('picEdits').hidden=info;$('picReset').hidden=info;
  tool.querySelector('.ivSide').scrollTop=0;
 }
 $('picInfoTab').onclick=()=>infoTab(true);$('picEditTab').onclick=()=>infoTab(false);
 function describe(r,blob,meta){
  const panel=$('picData');panel.replaceChildren();
  const format=blob.type.split('/').at(-1).toUpperCase();
  for(const [k,v] of [['分辨率',`${bitmap.width} × ${bitmap.height} px`],['原图大小',bytesLabel(blob.size)],['文件格式',format],['创建日期',date(r.time)],['记录模型',r.engine||'未标注']]){
   const row=el('div','between');row.append(el('span','',k),el('b','',v));panel.append(row);
  }
  panel.append(el('h3','','作品生成参数'),el('pre','',r.params||'这件作品未记录生成参数'));
  if(meta){
   panel.append(el('h3','',`原图内嵌信息 · ${meta.source}`));
   for(const [key,text] of [['模型',meta.engine],['提示词',meta.prompt],['反向提示词',meta.negative],['参数',meta.params]])if(text)panel.append(el('span','tiny',key),el('pre','',text));
  }else panel.append(el('p','tiny','未读取到可识别的 WebUI / ComfyUI PNG 参数。'));
 }
 function cleanupImage(){
  ++picTicket;fetchImage?.abort();bitmap?.close();bitmap=null;drag=null;canvas.width=canvas.height=1;
 }
 tool.onclose=()=>{if(!tool.open)cleanupImage()};
 async function openImage(info){
  if(saving)return;
  cleanupImage();const ticket=picTicket,r=current,src=r.images[index];fetchImage=new AbortController();
  canvas.hidden=true;$('picData').replaceChildren();$('picSize').textContent='';$('picWait').hidden=false;$('picWait').textContent='正在读取原图…';
  $('picExport').disabled=$('picKeep').disabled=true;$('picIndex').textContent=`${index+1} / ${r.images.length}`;
  infoTab(info);showDialog('picDialog');tool.scrollTop=0;
  try{
   const res=await fetch(src,{signal:fetchImage.signal});if(!res.ok)throw Error('原图读取失败，请稍后重试。');
   const blob=await res.blob(),meta=await readPromptPNG(blob).catch(()=>null),image=await createImageBitmap(blob);
   if(ticket!==picTicket||!tool.open){image.close();return}
   bitmap=image;describe(r,blob,meta);$('picWait').hidden=true;canvas.hidden=false;reset();
  }catch(e){if(ticket===picTicket)$('picWait').textContent=e.message}
 }
 $('imageInfo').onclick=()=>openImage(true);$('cropTool').onclick=()=>openImage(false);
 async function exportImage(save){
  if(!bitmap||saving)return;
  const a=rect(),out=output(a),r=current,format=val('picFormat'),ticket=picTicket;
  if(!out.valid)return;
  saving=true;$('picExport').disabled=$('picKeep').disabled=true;
  const target=el('canvas','');
  try{
   renderImage(target,a,out.w,out.h);
   const blob=await new Promise(res=>target.toBlob(res,format,.94));
   if(ticket!==picTicket)return;
   if(!blob)throw Error('图片编码失败，请缩小尺寸。');
   if(!save){saveBlob(blob,r.name+'-编辑.'+(format==='image/png'?'png':'jpg'));return}
   if(blob.size>30*1024*1024)throw Error('图片超过 30 MB，请缩小尺寸或使用 JPEG。');
   const url=await api('upload',blob);if(ticket!==picTicket)return;
   coverShapes[url]=out.w===out.h?'square':out.w>out.h?'wide':'tall';
   const now=Date.now(),copy={...r,name:Array.from(r.name).slice(0,85).join('')+' · 副本',images:[url],id:uid(),time:now,updated:now,star:false,rating:0,color:'',colorName:''};
   if(await commit([copy])&&tool.open&&ticket===picTicket){tool.close();openDetail(copy);toast('已另存为新作品，原图未改动')}
  }catch(e){if(ticket===picTicket)toast(e.message)}finally{target.width=target.height=1;saving=false;if(tool.open)redraw()}
 }
 $('picExport').onclick=()=>exportImage(false);$('picKeep').onclick=()=>exportImage(true);
 return {showMark,badge,related};
})();
