// Login secrets live only in this dialog. Never persist them with user preferences.
(() => {
  const dialog=$('loginDialog'), edit=$('loginEdit'), apply=$('loginApply');
  const password=$('factorPassword'), code=$('factorCode'), idle=$('idlePeriod');
  let state, action, epoch=0, expireTimer, busy=false;
  function message(text='',error=false) {
    $('loginStatus').textContent=text;
    $('loginStatus').classList.toggle('error',error);
  }
  function clear() {
    clearTimeout(expireTimer);
    edit.reset(); password.value=code.value='';
    $('factorSecret').textContent=$('recoveryList').textContent='';
    $('factorQR').removeAttribute('src'); $('manualEntry').open=false;
    $('factorSetup').hidden=true; action='';
  }
  function page(id) {
    for (const key of ['loginEdit','loginOverview','loginRecovery']) $(key).hidden=key!==id;
    dialog.scrollTop=0; message();
  }
  function badge(id,on,text) {
    $(id).classList.toggle('on',on); $(id).textContent=text;
  }
  function overview(note='') {
    clear(); page('loginOverview');
    idle.value=String(state.idle); $('idleSave').disabled=true;
    badge('idleState',!!state.idle,state.idle?idle.selectedOptions[0].textContent:'已关闭');
    badge('factorState',state.enabled,state.enabled?'已开启':'未开启');
    $('factorHint').textContent=state.enabled
      ? `登录时需要动态验证码。还可使用 ${state.remaining} 条恢复码。`
      : '登录时，除了账号和密码，还需输入验证器生成的 6 位动态验证码。';
    $('factorBegin').hidden=state.enabled;
    $('factorRotate').hidden=$('factorDisable').hidden=!state.enabled;
    message(state.rescued?'已用恢复码登录。如已遗失验证器，可在登录后 5 分钟内用当前密码关闭认证，再重新绑定。':note);
  }
  async function open() {
    const ticket=++epoch;
    $('safetyPassword').value=''; state=null; clear(); page(''); showDialog('loginDialog'); message('正在读取设置…');
    try {
      const result=await api('login-security');
      if(ticket!==epoch||!dialog.open)return;
      state=result; pwaSession.idle(state.idle); overview();
    } catch(err) {if(ticket===epoch)message(err.message,true)}
  }
  const choices={
    idle:['更改空闲时长','确认保存'],
    begin:['绑定验证器','生成二维码','先验证当前密码，再用支持 TOTP 的验证器扫描二维码。'],
    enable:['扫描二维码','确认开启','请在 5 分钟内扫码，输入当前验证码。请确保手机时间自动同步。'],
    disable:['关闭双因素认证','确认关闭','关闭后，原验证器和所有恢复码都将失效。'],
    rotate:['重新生成恢复码','确认重新生成','全部旧恢复码将立即失效，验证器不变。']
  };
  function change(next) {
    if(next!=='enable')clear();
    action=next; page('loginEdit');
    const [title,button,hint]=choices[next];
    $('loginAction').textContent=title; apply.textContent=button;
    $('loginHelp').textContent=hint||(idle.value==='0'?'将关闭空闲退出，最长登录时间仍为 7 天。':`连续 ${idle.selectedOptions[0].textContent} 无操作时自动退出。请及时保存编辑。`);
    const withCode=next==='enable'||next==='rotate'||(next==='disable'&&!state.rescued);
    $('factorPasswordLabel').hidden=next==='enable'; $('factorSetup').hidden=next!=='enable';
    $('factorCodeLabel').hidden=code.disabled=!withCode; code.required=withCode;
    $('factorCaption').textContent=next==='enable'?'6 位动态验证码':'新的动态验证码或恢复码';
    code.inputMode=next==='enable'?'numeric':'text'; code.maxLength=next==='enable'?6:40;
    (next==='enable'?code:password).focus();
  }
  function setBusy(value) {
    busy=value; apply.disabled=$('loginCancel').disabled=$('loginClose').disabled=value;
    password.readOnly=code.readOnly=value;
  }
  edit.onsubmit=async event=>{
    event.preventDefault(); if(busy||!action)return;
    const ticket=epoch, body={action,password:password.value};
    if(!code.disabled)body.code=code.value.trim();
    if(action==='idle')body.idle=Number(idle.value);
    setBusy(true); message('正在验证…');
    try {
      const result=await api('login-security',body);
      if(ticket!==epoch||!dialog.open)return;
      if(action==='begin') {
        $('factorSecret').textContent=result.secret; $('factorQR').src=result.qr;
        change('enable');
        expireTimer=setTimeout(()=>{ if(dialog.open&&ticket===epoch&&action==='enable')overview('二维码已过期，请重新绑定。') },300000);
        return;
      }
      const {codes,...settings}=result; state=settings; pwaSession.idle(state.idle);
      clear();
      if(codes?.length) {
        page('loginRecovery'); $('recoveryList').textContent=codes.join('\n'); $('recoveryDownload').focus();
      } else overview('已保存，其他设备已退出登录。');
    } catch(err) {
      if(ticket!==epoch)return;
      if(err.status===409) {clear();page('');}
      code.value='';message(err.message,true);
      if(action==='enable')code.focus(); else if(action==='disable'&&state.rescued){state.rescued=false;change('disable');message(err.message+'，请重新输入密码和验证码。',true)} else password.select();
    } finally {if(ticket===epoch)setBusy(false)}
  };
  $('recoveryDownload').onclick=()=>{
    const a=document.createElement('a');a.download='Prompt-Gallery-恢复码.txt';
    a.href=URL.createObjectURL(new Blob(['Prompt Gallery · 每条恢复码仅可使用一次，请离线保存。\n\n',$('recoveryList').textContent,'\n'],{type:'text/plain;charset=utf-8'}));
    a.click(); setTimeout(()=>URL.revokeObjectURL(a.href),1000);
  };
  $('recoveryDone').onclick=()=>overview('恢复码已更新，请妥善保管。');
  $('openLoginSecurity').onclick=$('adminLoginSecurity').onclick=open;
  $('loginDevices').onclick=()=>{dialog.close();$('openDevices').click()};
  idle.onchange=()=>{$('idleSave').disabled=Number(idle.value)===state.idle};
  $('idleSave').onclick=()=>change('idle'); $('factorBegin').onclick=()=>change('begin');
  $('factorRotate').onclick=()=>change('rotate'); $('factorDisable').onclick=()=>change('disable');
  $('loginCancel').onclick=()=>overview();
  function close() {
    if(busy)return;
    if(!$('loginRecovery').hidden&&!confirm('恢复码关闭后无法再次查看，确定已保存吗？'))return;
    dialog.close();
  }
  $('loginClose').onclick=close; dialog.onclick=e=>{if(e.target===dialog)close()};
  dialog.oncancel=e=>{e.preventDefault();close()};
  dialog.onclose=()=>{++epoch; clear();state=null;setBusy(false);page('')};
  if(location.search==='?recover=1') {
    history.replaceState(null,'','/');
    const observer=new MutationObserver(()=>{if(document.body.dataset.ready){observer.disconnect();open()}});
    observer.observe(document.body,{attributes:true,attributeFilter:['data-ready']});
  }
})();
