// Admin-only. Release notes and worker fields are text, never HTML or commands.
(() => {
 const panel=$('updatePane'), form=$('upgradeConfirm'), notice=$('upgradeNotice');
 const phases={checking:[0,'核对目标版本'],download:[1,'下载安装脚本'],verify:[2,'核验发行签名'],package:[3,'下载并校验安装包'],backup:[4,'备份数据库'],restart:[5,'替换程序并重启'],health:[6,'检查服务健康'],done:[7,'升级完成'],rollback:[5,'正在恢复旧程序'],restored:[0,'升级失败，旧程序已恢复'],manual:[0,'请人工检查服务与备份'],failed:[0,'升级未完成，请核对终端日志'],interrupted:[0,'任务中断，请核对实际版本'],current:[0,'已是当前版本'],changed:[0,'版本已变更，需重新确认']};
 let release, status, channel='stable', chosen=null, checking=false, busy=false;
 let last=0, poll=0, epoch=0, reconnect=0, pending='', sentAt=0;
 const visible=()=>!panel.hidden&&$('userDialog').open;
 const active=()=>!!status?.history?.[0]?.active;
 const locked=()=>busy||!!pending||active();
 const secure=()=>window.isSecureContext&&location.protocol==='https:';
 const when=value=>new Date(value).toLocaleString('zh-CN',{hour12:false});
 const label=c=>c==='preview'?'测试版':'正式版';
 function reset(){
  form.reset();$('upgradePassword').value='';form.hidden=true;chosen=null;
  $('previewConsent').required=false;$('previewConsent').disabled=true;$('previewConsentRow').hidden=true;
 }
 function controls(){
  const testing=channel==='preview';
  press($('channelStable'),!testing);press($('channelPreview'),testing);$('channelWarning').hidden=!testing;
  $('channelStable').disabled=$('channelPreview').disabled=locked();
  $('checkUpdate').disabled=checking||locked();
 }
 function showEnvironment(){
  const env=status?.environment,b=status?.backup,worker=$('workerStatus');
  const socket=!!status?.enabled;
  worker.textContent=!status?'未能读取':socket?'已启用':'未就绪';worker.dataset.ready=socket?'yes':'no';
  $('workerHelp').hidden=!status||socket;
  const states={none:'暂无记录',failed:'备份失败',missing:'快照缺失或大小异常',present:'本地文件已生成',checked:'已校验',partial:'本地已校验，远端异常'};
  const info=b?.at?`${when(b.at*1000)} · ${b.source==='local'?'终端 / 升级':'后台'} · ${states[b.state]||'待核对'}${b.encrypted?' · 加密':''}`:b?'暂无记录':'未能读取';
  $('recentBackup').textContent=(b?.running?'备份中 · ':'')+info;
  const checks=[
   [secure(),'HTTPS 连接','请通过 HTTPS 访问管理后台'],
   [env?.systemd&&['linux/amd64','linux/arm64'].includes(env.platform),env?.platform+' · systemd','需要 Linux amd64 或 arm64 及 systemd'],
   [socket,'检测到本机升级套接字','未检测到可用套接字，请检查服务'],
   [env?.helper,'管理脚本已安装','请核对管理脚本及其权限'],
   [env?.backupDir,'本地备份目录存在','请检查本地备份目录'],
   [env?.missing?.length===0,'升级工具齐全',env?.missing?.length?'缺少工具：'+env.missing.join('、'):'工具状态未知']
  ];
  const passed=checks.filter(c=>c[0]).length;
  $('envSummary').textContent=`升级环境 · ${passed}/${checks.length} 项通过${passed===checks.length?'':'，查看处理建议'}`;
  $('envItems').replaceChildren(...checks.map(([ok,name,fix])=>el('li','',ok?'通过 · '+name:'待处理 · '+fix)));
  return passed===checks.length;
 }
 function begin(tag){
  if(locked()||checking||!visible()||!form.hidden||tag!==release?.[channel]||!showEnvironment()||status.backup?.running)return;
  reset();chosen={target:tag,channel};notice.textContent='';
  const rc=channel==='preview';$('previewConsentRow').hidden=!rc;$('previewConsent').disabled=!rc;$('previewConsent').required=rc;
  $('upgradeTitle').textContent=`确认从 ${status.current} 升级至${label(channel)} ${tag}？`;
  form.hidden=false;$('upgradeStart').disabled=true;form.scrollIntoView({block:'nearest'});$('upgradeConsent').focus({preventScroll:true});
 }
 const menuUpdate=$('menuUpdate');
 // The server supplies a URL only for a strictly newer, non-superseded
 // release. Do not advertise a release until all its assets are ready.
 function suggestedChannel(){
  if(!release||$('accounts').hidden||!release.current||status&&status.current!==release.current)return;
  return ['stable','preview'].find(c=>release[c]&&release[c]!==release.current&&release[c+'URL']&&
   release[c+'Ready']==='1'&&!(c==='preview'&&release.previewSuperseded));
 }
 function syncBadge(){
  const next=suggestedChannel();
  $('updateDot').hidden=menuUpdate.hidden=!next;
  menuUpdate.title=next?`查看${label(next)} ${release[next]}`:'';
  const current=status?.current||release?.current;
  if(current)$('menuVersion').textContent='Prompt · '+current.replace(/^v/,'');
 }
 // Only the admin bundle registers these handlers. Reuse the version page's
 // single in-flight request and cache, not a timer on every gallery visit.
 $('settings').addEventListener('click',()=>{
  if(!$('prefs').hidden&&!$('accounts').hidden)check();
 });
 menuUpdate.onclick=()=>{
  const next=suggestedChannel();if(!next)return;
  openAdmin('updateTab');choose(next);
 };
 function drawRelease(){
  controls();syncBadge();if(!release)return;
  const box=$('releaseResult'),rc=channel==='preview',tag=release[channel],current=status?.current||release.current;
  const available=!!release[channel+'URL']&&release.current===current&&tag!==current;
  $('runningVersion').textContent=current;
  if(release.checkedAt){$('releaseChecked').textContent=when(release.checkedAt);$('releaseChecked').dateTime=release.checkedAt}
  const card=el('div','releaseRow');box.replaceChildren(card);
  card.append(el('span','versionCaption',label(channel)+(tag?' · '+tag:'')));
  const title=available?'可升级至 '+tag:tag===current?(rc?'已是当前测试版':'已是最新正式版'):rc?'暂无可升级的测试版':tag?'暂无更高的正式版':'暂无正式版记录';
  card.append(el('b','',title));
  if(rc&&release.previewSuperseded)card.append(el('p','tiny','该测试版已有同版或更高的正式版，不再提供升级。'));
  if(!rc&&!available&&tag!==current&&current.includes('-rc.'))card.append(el('p','tiny','请等待同版或更高的正式版，不会自动降级。'));
  const notes=release[rc?'previewNotes':'notes'];
  if(notes){const d=el('details','upgradeNotes');d.append(el('summary','','更新日志'),el('p','',notes));card.append(d)}
  if(!available)return;
  const link=el('a','','查看'+label(channel)+'说明 ↗');link.href=release[channel+'URL'];link.target='_blank';link.rel='noopener noreferrer';card.append(link);
  if(release[channel+'Ready']!=='1'){card.append(el('p','tiny','发行附件尚未齐全，请稍后重新检查。'));return}
  if(status&&showEnvironment()){
   const btn=el('button','primary',rc?'升级至测试版':'一键升级');btn.id='upgradeStart';btn.type='button';
   btn.disabled=locked()||checking||!form.hidden||!!status.backup?.running;btn.onclick=()=>begin(tag);card.append(btn);
   if(status.backup?.running)card.append(el('p','tiny','正在备份，完成后可继续升级。'));
  }else if(status){card.append(el('p','tiny','升级环境未就绪，请展开上方检查项。'))}
  // Never copy a preview command that could silently install a different release.
  if(!rc){
   const cli=el('details','upgradeNotes'),code=el('code','','bash /opt/prompt/manage.sh --update stable');
   const copy=el('button','ghost','复制命令');copy.type='button';copy.onclick=async()=>{try{await navigator.clipboard.writeText(code.textContent);toast('已复制，请在可信终端执行')}catch{getSelection().selectAllChildren(code)}};
   cli.append(el('summary','','使用终端升级'),code,copy);card.append(cli);
  }
 }
 function choose(value){
  if(locked()||value===channel)return;
  reset();channel=value;notice.textContent='';drawRelease();
 }
 $('channelStable').onclick=()=>choose('stable');$('channelPreview').onclick=()=>choose('preview');
 async function check(force=false){
  if(checking||locked()||(!force&&Date.now()-last<300000))return;
  checking=true;reset();controls();$('releaseResult').textContent='正在检查 GitHub…';
  try{release=await api('admin/updates',{});last=Math.min(Date.now(),Date.parse(release.checkedAt)||0)}
  catch(e){release=null;last=0;$('releaseResult').textContent=e.message}
  finally{checking=false;drawRelease()}
 }
 function drawStatus(){
  const rows=status.history,head=rows[0];$('runningVersion').textContent=status.current;pwaSession.observeVersion(status.current);
  if(pending&&rows.some(j=>j.id===pending))pending='';
  if(pending&&Date.now()-sentAt>30000){pending='';notice.textContent='尚未读到本次任务，请先核对升级记录，勿重复提交。'}
  $('upgradeLog').hidden=!head;$('upgradeProgress').hidden=!head;
  $('upgradeHistory').replaceChildren(...rows.map(j=>el('li','',`${when(j.at*1000)} · ${j.from} → ${j.target} · ${phases[j.stage]?.[1]||'待核对'}`)));
  if(head){
   const [step,title]=phases[head.stage]||[0,'待核对'];$('upgradeStage').textContent=title+' · '+head.target;
   $('upgradeMeter').hidden=!head.active&&head.stage!=='done';$('upgradeMeter').value=step;
   $('upgradeAdvice').textContent=head.active?'可关闭窗口，任务会继续。重启时可能暂时断开。':head.stage==='done'?'当前运行 '+status.current+'，请刷新页面后核对作品。':head.stage==='restored'?'已恢复程序，数据库未自动还原。':'请先确认站点和备份状态，再决定是否重试。';
  }
  const ready=showEnvironment();
  if(active()||!ready||status.backup?.running||chosen?.target===status.current)reset();
  if(!checking)drawRelease();else controls();
 }
 async function refresh(){
  clearTimeout(poll);const turn=++epoch;if(!visible())return;
  try{
   const s=await api('admin/upgrade');if(turn!==epoch||!visible())return;
   if(reconnect||pending){notice.textContent='';reconnect=0}
   status=s;drawStatus();if(!locked()&&release&&s.current!==release.current){last=0;check()}
  }catch(e){
   if(turn!==epoch||!visible())return;
   status=null;reset();showEnvironment();drawRelease();
   if(e.status===403||e.status===409||e.status===404){notice.textContent=e.message;return}
   notice.textContent='暂时无法读取状态，正在重新连接。请勿重复提交。';reconnect++;
  }
  if(reconnect>=30){notice.textContent='暂时未能重新连接。请刷新页面并核对服务状态。';return}
  if(locked()||reconnect||status?.backup?.running)poll=setTimeout(refresh,reconnect?3500:2000);
 }
 form.onsubmit=async e=>{
  e.preventDefault();if(!chosen||locked()||!form.reportValidity()||!secure()||chosen.channel!==channel||chosen.target!==release?.[channel])return;
  busy=true;const payload={...chosen,password:$('upgradePassword').value,backedUp:$('upgradeConsent').checked,previewRisk:channel==='preview'&&$('previewConsent').checked};
  reset();drawRelease();notice.textContent='正在提交升级请求…';
  try{const result=await api('admin/upgrade',payload);pending=result.id;sentAt=Date.now();notice.textContent='';last=0}
  catch(e){notice.textContent=e.message;if(e.status===409){last=0;release=null;syncBadge();$('releaseResult').textContent='请重新检查更新'}}
  finally{payload.password='';busy=false;controls();refresh()}
 };
 function leave(){++epoch;clearTimeout(poll);reset();notice.textContent='';reconnect=0;channel='stable';status=null;controls()}
 $('upgradeCancel').onclick=()=>{reset();drawRelease()};$('checkUpdate').onclick=()=>{notice.textContent='';check(true);refresh()};
 $('userDialog').addEventListener('close',leave);
 document.addEventListener('adminsection',e=>{
  leave();if(e.detail==='updateTab'){drawRelease();refresh();check()}else if(e.detail==='usersTab')check();
 });
})();
