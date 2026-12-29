// Loaded only for signed-in administrators. The server returns identifiers,
// never arbitrary event descriptions, account names or request data.
(() => {
  const dialog=$('auditDialog'), list=$('auditList'), kind=$('auditKind'), outcome=$('auditResult');
  const titles={
    login:'账号登录', logout:'退出登录', second_step:'密码已验证，等待第二步', otp_login:'动态验证码验证', recovery_login:'使用恢复码登录',
    revoke:'退出指定设备', others:'退出其他设备', devices:'管理登录设备', login_policy:'更改登录安全设置', idle:'更改空闲时长', begin:'生成验证器二维码',
    enable:'开启双因素认证', disable:'关闭双因素认证', rotate:'重新生成恢复码', password:'修改密码', users:'管理账号',
    user_create:'创建账号', user_disable:'停用账号', user_enable:'启用账号', user_reset:'重置账号密码', local_reset:'本机重置管理员密码',
    privacy:'保存安全设置', private_on:'开启纯私人模式', private_off:'关闭纯私人模式', site:'保存站点设置', storage:'更新存储配置', ai:'更新 AI 配置',
    key_generated:'生成备份恢复密钥', key_enable:'开启备份加密', key_rotate:'更换备份公钥', key_disable:'关闭备份加密',
    compact_db:'回收数据库空间', upgrade_request:'申请稳定版升级', backup_request:'申请手动备份', manual_backup:'手动备份', scheduled_backup:'定时备份', cli_backup:'本机命令备份', restore_prepared:'准备恢复数据库'
  };
  const labels={ok:'成功',failed:'失败',limited:'已限流',pending:'待验证',partial:'部分失败'};
  let epoch=0, cursors=[0], next=0;
  function row(e) {
    const li=el('li','auditItem'), text=el('div','auditText');
    const actor=e.actor?`账号 #${e.actor}`:e.kind==='backup'?'系统':'未验证';
    const stamp=new Date(e.at*1000).toLocaleString('zh-CN',{year:'numeric',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',second:'2-digit',hour12:false});
    text.append(el('strong','',titles[e.event]||'安全事件'),el('span','auditMeta',`${stamp} · ${actor}`));
    const badge=el('span','auditBadge',labels[e.result]||'未知'); badge.dataset.outcome=e.result;
    li.append(text,badge);return li;
  }
  async function load(reset=false) {
    if(reset)cursors=[0];
    const ticket=++epoch, before=cursors[cursors.length-1]; next=0;
    const query=new URLSearchParams({kind:kind.value,result:outcome.value});
    if(before)query.set('before',String(before));
    $('auditOlder').disabled=$('auditNewer').disabled=$('auditRefresh').disabled=true;
    list.replaceChildren();$('auditNotice').textContent='读取中…';$('auditEmpty').hidden=true;
    try {
      const data=await api('admin/audit?'+query);
      if(ticket!==epoch||!dialog.open)return;
      next=data.next;for(const event of data.events)list.append(row(event));
      list.scrollTop=0;$('auditEmpty').hidden=!!data.events.length;
      $('auditNotice').textContent=`第 ${cursors.length} 页 · ${data.events.length} 条`;
    } catch(err) {if(ticket===epoch)$('auditNotice').textContent=err.message}
    finally {
      if(ticket===epoch){$('auditNewer').disabled=cursors.length===1;$('auditOlder').disabled=!next;$('auditRefresh').disabled=false}
    }
  }
  $('adminAudit').onclick=()=>{
    $('safetyPassword').value='';kind.value=outcome.value='';showDialog('auditDialog');load(true);
  };
  kind.onchange=outcome.onchange=$('auditRefresh').onclick=()=>load(true);
  $('auditOlder').onclick=()=>{if(next){cursors.push(next);load()}};
  $('auditNewer').onclick=()=>{if(cursors.length>1){cursors.pop();load()}};
  dialog.onclose=()=>{++epoch;list.replaceChildren();next=0;cursors=[0]};
})();
