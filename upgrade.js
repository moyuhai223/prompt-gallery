// Admin-only. Release notes and worker fields are text, never HTML or commands.
(() => {
 const panel=$('updatePane'), form=$('upgradeConfirm'), notice=$('upgradeNotice');
 const phases={checking:[0,'核对正式版本'],download:[1,'下载安装脚本'],verify:[2,'核验发行签名'],package:[3,'下载并校验安装包'],backup:[4,'备份数据库'],restart:[5,'替换程序并重启'],health:[6,'检查服务健康'],done:[7,'升级完成'],rollback:[5,'正在恢复旧程序'],restored:[0,'升级失败，旧程序已恢复'],manual:[0,'请人工检查服务与备份'],failed:[0,'升级未完成，请核对终端日志'],interrupted:[0,'任务中断，请核对实际版本'],current:[0,'已是当前版本'],changed:[0,'版本已变更，需重新确认']};
 let release, status, last=0, checking=false, chosen='', busy=false, poll=0, epoch=0, reconnect=0;
 const visible=()=>!panel.hidden&&$('userDialog').open;
 const active=()=>!!status?.history?.[0]?.active;
 function reset(){form.reset();$('upgradePassword').value='';form.hidden=true;chosen=''}
 function drawRelease(){
  const box=$('releaseResult');if(!release)return;
  const tag=release.stable,current=status?.current||release.current;
  const update=!!release.stableURL&&current===release.current&&tag!==current;
  $('updateDot').hidden=!update; $('runningVersion').textContent=current;
  const card=el('div','releaseRow');box.replaceChildren(card);
  card.append(el('b','',update?'可升级至 '+tag:tag===current?'已是最新稳定版':tag?'稳定版 · '+tag:'暂无稳定版记录'));
  if(release.notes){const d=el('details','upgradeNotes');d.append(el('summary','','更新日志'),el('p','',release.notes));card.append(d)}
  if(update){
   const link=el('a','','查看正式版说明 ↗');link.href=release.stableURL;link.target='_blank';link.rel='noopener noreferrer';card.append(link);
   if(status?.enabled&&window.isSecureContext){
    const btn=el('button','primary','一键升级');btn.id='upgradeStart';btn.type='button';btn.disabled=active()||busy||!form.hidden;
    btn.onclick=()=>{reset();chosen=tag;notice.textContent='';$('upgradeTitle').textContent=`确认从 ${current} 升级至 ${chosen}？`;form.hidden=false;btn.disabled=true;$('upgradeConsent').focus()};card.append(btn);
   }else if(status){card.append(el('p','tiny',window.isSecureContext?'未启用本机升级服务，请使用终端。':'请通过 HTTPS 进行升级。'))}
   const cli=el('details','upgradeNotes'),code=el('code','','bash /opt/prompt/manage.sh --update stable');
   const copy=el('button','ghost','复制命令');copy.type='button';copy.onclick=async()=>{try{await navigator.clipboard.writeText(code.textContent);toast('已复制，请在可信终端执行')}catch{getSelection().selectAllChildren(code)}};
   cli.append(el('summary','','使用终端升级'),code,copy);card.append(cli);
  }
  if(release.preview){const preview=el('p','tiny','预览版 · '+release.preview+'（不参与一键升级）');if(release.previewURL){const a=el('a','',' 查看说明 ↗');a.href=release.previewURL;a.target='_blank';a.rel='noopener noreferrer';preview.append(a)}box.append(preview)}
 }
 async function check(force=false){
  if(checking||busy||active()||(!force&&Date.now()-last<300000))return;
  checking=true;reset();$('checkUpdate').disabled=true;$('releaseResult').textContent='正在检查 GitHub…';
  try{release=await api('admin/updates',{});last=Date.now();drawRelease()}
  catch(e){release=null;$('updateDot').hidden=true;$('releaseResult').textContent=e.message}
  finally{checking=false;$('checkUpdate').disabled=active()||busy}
 }
 function drawStatus(){
  const rows=status.history,head=rows[0];$('runningVersion').textContent=status.current;
  $('upgradeLog').hidden=!head;$('upgradeProgress').hidden=!head;
  $('upgradeHistory').replaceChildren(...rows.map(j=>el('li','',`${new Date(j.at*1000).toLocaleString('zh-CN',{hour12:false})} · ${j.from} → ${j.target} · ${phases[j.stage]?.[1]||'待核对'}`)));
  if(head){
   const [step,title]=phases[head.stage]||[0,'待核对'];$('upgradeStage').textContent=title+' · '+head.target;
   $('upgradeMeter').hidden=!head.active&&head.stage!=='done';$('upgradeMeter').value=step;
   $('upgradeAdvice').textContent=head.active?'可关闭窗口，任务会继续。重启时可能暂时断开。':head.stage==='done'?'当前运行 '+status.current+'，请刷新页面后核对作品。':head.stage==='restored'?'已恢复程序，数据库未自动还原。':'请先确认站点和备份状态，再决定是否重试。';
  }
  if(active()||chosen===status.current) reset();
  $('checkUpdate').disabled=active()||busy||checking;
  if(!checking)drawRelease();
 }
 async function refresh(){
  clearTimeout(poll);const turn=++epoch; if(!visible())return;
  try{
   const s=await api('admin/upgrade');if(turn!==epoch||!visible())return;
   if(reconnect){notice.textContent='';reconnect=0}
   status=s;drawStatus();if(!active()&&release&&s.current!==release.current){last=0;check()}
  }catch(e){
   if(turn!==epoch||!visible())return;
   if(e.status===403||e.status===409||e.status===404){reset();notice.textContent=e.message;return}
   notice.textContent='暂时无法读取状态，正在重新连接。请勿重复提交。';reconnect++;
  }
  if(reconnect>=30){notice.textContent='暂时未能重新连接。请刷新页面并核对服务状态。';return}
  if(active()||reconnect||busy)poll=setTimeout(refresh,reconnect?3500:1800);
 }
 form.onsubmit=async e=>{
  e.preventDefault();if(!chosen||busy||active()||!form.reportValidity()||!window.isSecureContext)return;
  busy=true;const payload={target:chosen,password:$('upgradePassword').value,backedUp:$('upgradeConsent').checked};
  reset();drawRelease();$('checkUpdate').disabled=true;notice.textContent='正在提交升级请求…';
  try{await api('admin/upgrade',payload);notice.textContent='';last=0}
  catch(e){notice.textContent=e.message;if(e.status===409){last=0;release=null;$('releaseResult').textContent='请重新检查更新'}}
  finally{payload.password='';busy=false;$('checkUpdate').disabled=false;refresh()}
 };
 function leave(){++epoch;clearTimeout(poll);reset();notice.textContent='';reconnect=0}
 $('upgradeCancel').onclick=()=>{reset();drawRelease()};$('checkUpdate').onclick=()=>{notice.textContent='';check(true);refresh()};
 $('userDialog').addEventListener('close',leave);
 document.addEventListener('adminsection',e=>{
  leave();if(e.detail==='updateTab'){drawRelease();refresh();check()}else if(e.detail==='usersTab')check();
 });
})();
