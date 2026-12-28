// Only available in the authenticated bundle. Session references stay in this
// dialog's memory, not in the URL, DOM attributes, storage, or cookies.
(() => {
  const dialog = $('devicesDialog'), others = $('otherDevices'), here = $('currentDevice');
  const status = $('devicesStatus'), reload = $('devicesRefresh'), all = $('devicesRevokeOthers');
  const question = $('devicesQuestion'), accept = $('devicesAccept'), cancel = $('devicesCancel');
  let epoch = 0, current = '', pending, trigger;
  function message(text, bad = false) {
    status.textContent = text;
    status.toggleAttribute('data-error',bad);
  }
  function reset() {
    pending = null; current = ''; trigger = null;
    here.replaceChildren(); others.replaceChildren(); $('devicesCount').textContent = '';
    $('devicesBody').hidden = $('devicesPrompt').hidden = question.hidden = true;
    message('');
  }
  function stamp(value) {
    const d = new Date(value*1000), z = n => String(n).padStart(2,'0');
    return `${d.getFullYear()}-${z(d.getMonth()+1)}-${z(d.getDate())} ${z(d.getHours())}:${z(d.getMinutes())}:${z(d.getSeconds())}`;
  }
  function activity(seen) {
    if (!seen) return '暂无活动记录';
    const minutes = Math.floor((Date.now()/1000-seen)/60);
    if (minutes < 1) return '刚刚活跃';
    if (minutes < 60) return `${minutes} 分钟前活跃`;
    return `最近活动 ${stamp(seen)}`;
  }
  function confirmExit(target, button) {
    if (!current || pending) return;
    trigger = button;
    pending = {current,action:target?'revoke':'others',id:target?.id||''};
    $('devicesPrompt').textContent = target?`退出 ${target.label} 的这次登录？`:'退出当前登录以外的所有设备？';
    $('devicesBody').inert = true; reload.disabled = true;
    $('devicesPrompt').hidden = false; message('当前设备保持登录，退出的设备需重新登录。');
    question.hidden = false; accept.disabled = cancel.disabled = false;
    cancel.focus();
  }
  function row(item) {
    const card = el('li','deviceCard'), badge = el('span','deviceGlyph'), info = el('div','deviceInfo');
    const glyph = {phone:'devicePhone',tablet:'deviceTablet',desktop:'deviceDesktop'}[item.kind] || 'person';
    badge.innerHTML = icon(glyph);
    const name = el('div','deviceName');
    name.append(el('b','',item.label));
    if (item.current) name.append(el('span','deviceHere','当前设备'));
    const last = el('span','deviceSeen',activity(item.seen));
    if (item.seen) last.title = '最近活动 '+stamp(item.seen);
    const detail = el('div','deviceMeta');
    detail.append(last,el('span','',item.loggedIn?'登录于 '+stamp(item.loggedIn):'升级前登录，时间未知'));
    info.append(name,detail);
    if (item.current) info.append(el('div','deviceExpiry','登录有效至 '+stamp(item.expires)));
    card.append(badge,info);
    if (!item.current) {
      const end = el('button','deviceExit','退出');
      end.type = 'button'; end.setAttribute('aria-label',`退出 ${item.label} ${item.loggedIn?stamp(item.loggedIn):'升级前的登录'}`);
      end.onclick = () => confirmExit(item,end); card.append(end);
    }
    return card;
  }
  async function refresh(success = '') {
    const ticket = ++epoch; reset(); reload.disabled = true;
    $('devicesBody').inert = false; message('正在读取登录设备…');
    try {
      const {sessions} = await api('sessions');
      if (!dialog.open || ticket !== epoch) return;
      for (const item of sessions) {
        if (item.current) current = item.id;
        (item.current?here:others).append(row(item));
      }
      const count = others.childElementCount;
      $('devicesCount').textContent = `其他设备 · ${count}`;
      all.hidden = !count; $('devicesEmpty').hidden = !!count;
      $('devicesBody').hidden = false;
      message(success || '按浏览器登录记录显示，同一设备可能出现多次。');
    } catch (e) {
      if (ticket === epoch) message((success ? success+' ' : '')+e.message+'，请刷新列表。',true);
    } finally { if (ticket === epoch) reload.disabled = false; }
  }
  function open() { $('safetyPassword').value = ''; showDialog('devicesDialog'); refresh(); }
  $('openDevices').onclick = $('adminDevices').onclick = open;
  reload.onclick = () => refresh();
  all.onclick = () => confirmExit(null,all);
  cancel.onclick = () => {
    pending = null; $('devicesPrompt').hidden = question.hidden = true; $('devicesBody').inert = false; reload.disabled = false;
    message('已取消，所有登录保持不变。'); trigger?.focus(); trigger = null;
  };
  accept.onclick = async () => {
    if (!pending || accept.disabled) return;
    const ticket = epoch;
    cancel.disabled = accept.disabled = true; message('正在退出…');
    try {
      const {revoked} = await api('sessions',pending);
      if (ticket !== epoch || !dialog.open) return;
      await refresh(revoked ? `已退出 ${revoked} 个会话，当前设备保持登录。` : '没有其他有效登录。');
      if (dialog.open) reload.focus();
    } catch (e) {
      if (ticket !== epoch) return;
      reset(); reload.disabled = false; message(e.message+'，请刷新列表确认当前状态。',true); reload.focus();
    }
  };
  dialog.addEventListener('cancel',e => {
    if (pending) { e.preventDefault(); if (!cancel.disabled) cancel.click(); }
  });
  dialog.addEventListener('close',() => { ++epoch; reset(); });
})();
