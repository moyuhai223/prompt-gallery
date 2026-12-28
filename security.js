// Only sent with the authenticated application bundle. The recovery file never
// goes into form data or browser storage. Retain only its digest and public key.
const securityPanel = (() => {
  let saved, pending, ticket=0;
  const message=(s,bad=false)=>{
    $('safetyMessage').textContent=s;
    $('safetyMessage').toggleAttribute('data-error',bad);
  };
  function clearFile(){
    pending=null;
    $('verifyKeyFile').value='';
    $('verifyRecovery').hidden=true;
    $('keyStatus').textContent='';
    $('keyStatus').removeAttribute('data-error');
  }
  function update(){
    if(!saved)return;
    const privacy=$('privateOnly').checked, encrypt=$('encryptCopies').checked;
    const recipient=encrypt?(pending?.recipient||saved.recipient):'';
    message(privacy!==saved.private||encrypt!==!!saved.recipient||pending?'这些更改尚未保存。请输入当前管理员密码后保存。':'仅管理员可更改。保存时需要验证当前密码。');
    $('privateHelp').textContent=privacy?(saved.private?'仅登录后可访问作品库。广场、投稿和外部分享均已关闭，私人专辑可正常使用。':'保存后撤回全站投稿并清除关联互动，撤销作品与专辑分享。再次关闭此模式不会恢复旧链接。私人作品和专辑不变。'):'允许主动分享和提交审核。作品默认私密，不开放注册。';
    $('encryptHelp').textContent=encrypt?'新建的手动、定时、命令行与升级备份均使用 age 加密，再按设置上传。现有备份不变。':'新备份将保存为未加密的 .db 文件，包含全部原图及账号密码哈希。';
    $('keyActions').hidden=$('keyWarning').hidden=!encrypt;
    $('createRecovery').textContent=pending?'重新生成并下载':saved.recipient?'更换恢复密钥':'下载恢复密钥';
    if(!pending)$('keyStatus').textContent=saved.recipient?'当前公钥尾号 · '+saved.recipient.slice(-10):'下载后，选择刚保存的文件核对。文件仅在本机读取。';
    $('verifyRecovery').hidden=!pending||pending.verified;
    $('safetySubmit').disabled=(privacy===saved.private&&recipient===saved.recipient)||(encrypt&&(!recipient||(pending&&!pending.verified)));
  }
  function reset(){
    clearFile();$('safetyPassword').value='';
    if(!saved)return;
    $('privateOnly').checked=saved.private;
    $('encryptCopies').checked=!!saved.recipient;
    message('仅管理员可更改。保存时需要验证当前密码。');update();
  }
  async function select(active){
    const my=++ticket;saved=null;reset();$('safetyFields').disabled=true;
    if(!active)return;
    message('正在读取安全设置…');
    try{
      const p=await api('admin/security');if(my!==ticket)return;
      saved=p;reset();$('safetyFields').disabled=false;
    }catch(e){if(my===ticket)message(e.message,true)}
  }
  const digest=bytes=>crypto.subtle.digest('SHA-256',bytes).then(x=>new Uint8Array(x).join(':'));
  $('userDialog').addEventListener('close',()=>select(false));
  $('goSafety').onclick=()=>{if(!storageDirty||confirm('离开后将丢弃尚未保存的存储设置。继续吗？'))adminTab('safetyTab')};
  $('safetyCancel').onclick=reset;
  $('privateOnly').onchange=update;
  $('encryptCopies').onchange=()=>{clearFile();update()};
  $('createRecovery').onclick=async()=>{
    if(!crypto.subtle)return message('请使用 HTTPS 以便在本机核对密钥。',true);
    if((pending||saved.recipient)&&!confirm('将生成新密钥。保存设置前，原密钥仍然有效。请保留旧密钥用于恢复旧备份。继续吗？'))return;
    const my=ticket;$('safetyFields').disabled=true;
    try{
      const key=await api('admin/backup-key',{});
      const bytes=new TextEncoder().encode(key.file),hash=await digest(bytes);
      if(my!==ticket)return;
      const url=URL.createObjectURL(new Blob([bytes],{type:'text/plain'}));
      const link=document.createElement('a');link.href=url;
      link.download='prompt-recovery-'+key.recipient.slice(-10)+'.txt';
      clearFile();pending={recipient:key.recipient,hash,verified:false};
      link.click();setTimeout(()=>URL.revokeObjectURL(url),30000);
      $('keyStatus').textContent='请选择刚下载的文件进行核对，不会上传密钥。';
      update();
    }catch(e){if(my===ticket)message(e.message,true)}
    finally{if(my===ticket)$('safetyFields').disabled=false}
  };
  $('verifyKeyFile').onchange=async e=>{
    const current=pending,file=e.target.files[0];e.target.value='';
    if(!current||!file)return;
    let ok=false;
    try{ok=file.size<=4096&&await digest(await file.arrayBuffer())===current.hash}catch{}
    if(current!==pending)return;
    current.verified=ok;
    $('keyStatus').toggleAttribute('data-error',!ok);
    $('keyStatus').textContent=ok?'已在本机核对 · 公钥尾号 '+current.recipient.slice(-10)+'。保存设置后生效。':'文件不匹配。请选择本次下载的原始密钥文件。';
    update();
  };
  $('safetyPane').onsubmit=async e=>{
    e.preventDefault();if(!saved||$('safetySubmit').disabled||$('safetyFields').disabled)return;
    const privacy=$('privateOnly').checked,encrypt=$('encryptCopies').checked;
    const revoke=privacy&&!saved.private,plain=!encrypt&&!!saved.recipient;
    if(revoke&&!confirm('开启后将撤回所有投稿、清除关联互动并永久撤销现有分享链接。私人作品和专辑会保留。确认开启？'))return;
    if(plain&&!confirm('关闭后新备份及其远程副本不再加密。确认继续？'))return;
    const password=$('safetyPassword').value;$('safetyPassword').value='';
    const my=ticket;$('safetyFields').disabled=true;message('正在保存…');
    try{
      const p=await api('admin/security',{private:privacy,recipient:encrypt?(pending?.recipient||saved.recipient):'',password,rev:saved.rev,revoke,plain});
      privateOnly=p.private;document.documentElement.toggleAttribute('data-private',privateOnly);
      if(my!==ticket)return;
      saved=p;reset();message('已保存 · '+(p.private?'纯私人模式':'允许主动分享')+' · '+(p.recipient?'新备份已加密':'新备份未加密'));
      toast('安全设置已保存');
    }catch(err){if(my===ticket)message(err.message,true)}
    finally{if(my===ticket)$('safetyFields').disabled=false}
  };
  return {select};
})();
