// Shared by the login and library bundles. No credentials, works or drafts
// are written to browser storage; a suspended tab must revalidate its owner.
const pwaSession = (() => {
  const byID = id => document.getElementById(id);
  const library = document.body.dataset.page === 'library';
  const panel = byID('pwaPanel'), open = byID('pwaOpen'), install = byID('pwaInstall');
  const guide = byID('pwaGuide'), result = byID('pwaResult'), reload = byID('pwaReload');
  const mode = matchMedia('(display-mode: standalone)');
  const apple = /iPad|iPhone|iPod/.test(navigator.userAgent) ||
    (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1);
  const supported = isSecureContext && 'serviceWorker' in navigator;
  let offered, installed = false, registration, workerError = false;

  function describe() {
    const standalone = installed || mode.matches || navigator.standalone === true;
    (open.querySelector('span') || open).textContent = standalone ? '应用信息' : '安装到设备';
    byID('pwaTitle').textContent = standalone ? '作品库应用' : '把作品库放到桌面';
    byID('pwaIntro').textContent = standalone ? '从应用图标打开，使用原有账号和作品库。' :
      '从应用图标直接打开，使用原有账号登录。';
    install.hidden = standalone || !offered;
    guide.hidden = standalone || !!offered;
    let steps;
    if (!supported || workerError) {
      steps = ['暂时无法启用离线提示', '请用支持安装应用的浏览器访问 HTTPS 站点。', '你仍可在浏览器中联网使用作品库。'];
      guide.hidden = false;
    } else if (apple) {
      steps = ['在 iPhone 或 iPad 上安装', '用 Safari 打开本站，轻点「分享」。', '选择「添加到主屏幕」，如有「作为网页 App 打开」选项，请打开后轻点「添加」。'];
    } else if (/Android/i.test(navigator.userAgent)) {
      steps = ['在 Android 上安装', '用 Chrome 打开本站，轻点右上角的菜单。', '选择「安装应用」或「添加到主屏幕」，再确认安装。'];
    } else {
      steps = ['通过浏览器安装', '在地址栏右侧或浏览器菜单里找「安装应用」。', '确认安装。若没有此选项，可用书签继续访问。'];
    }
    ['pwaPlatform', 'pwaStepOne', 'pwaStepTwo'].forEach((id, i) => byID(id).textContent = steps[i]);
  }
  window.addEventListener('beforeinstallprompt', event => {
    event.preventDefault(); offered = event; describe();
  });
  window.addEventListener('appinstalled', () => {
    installed = true; offered = null; describe(); result.textContent = '安装完成，可从应用图标打开。';
  });
  mode.addEventListener('change', describe);
  open.onclick = () => {
    if (library) drawer(false);
    if (reload.hidden) result.textContent = '';
    describe(); panel.showModal();
  };
  byID('pwaClose').onclick = () => panel.close();
  panel.onclick = e => { if (e.target === panel) panel.close(); };
  install.onclick = async () => {
    if (!offered) return;
    const choice = offered; offered = null; install.disabled = true;
    try {
      await choice.prompt();
      const {outcome} = await choice.userChoice;
      result.textContent = outcome === 'accepted' ? '已确认安装，请查看设备上的应用图标。' : '已取消安装，仍可在浏览器中使用。';
    } catch { result.textContent = '请使用浏览器菜单安装。'; }
    finally { install.disabled = false; describe(); }
  };
  describe();
  if (supported) {
    registration = navigator.serviceWorker.register('/sw.js', {scope:'/', updateViaCache:'none'})
      .catch(() => { workerError = true; describe(); });
  }
  // Compare this page with the running server, not with GitHub's latest tag.
  // Never auto-reload a draft, move focus, or suppress a session revocation.
  const notice = byID('siteUpdate');
  let dismissed = '', deployed = '', leaving = false;
  function placeNotice() {
    if (!notice || notice.hidden) return;
    const host = byID('jobDialog').open ? byID('jobDialog') : byID('editor').open ? byID('form') : document.body;
    if (notice.parentElement === host) return;
    if (host === document.body) host.append(notice); else host.firstElementChild.after(notice);
  }
  function observeVersion(version) {
    if (!library || !notice || !/^v\d+\.\d+\.\d+(?:-rc\.\d+)?$/.test(version || '')) return;
    if (version === byID('pwaVersion').textContent) {
      deployed = dismissed = ''; notice.hidden = true; return;
    }
    if (deployed === version || dismissed === version) return;
    deployed = version;
    byID('siteVersionNote').textContent = `服务器已切换至 ${version}`;
    notice.hidden = false;
    placeNotice();
  }
  function refreshPage() {
    if (library && pageHasDraft() && !confirm('有未保存的编辑或生图草稿。刷新会丢失本页尚未保存的内容，仍要刷新吗？')) return;
    leaving = true;
    location.reload();
  }
  if (library && notice) {
    const watcher = new MutationObserver(placeNotice);
    for (const id of ['editor','jobDialog']) watcher.observe(byID(id), {attributes:true, attributeFilter:['open']});
    byID('siteLater').onclick = () => { dismissed = deployed; notice.hidden = true; };
    byID('siteRefresh').onclick = refreshPage;
    window.addEventListener('beforeunload', event => {
      if (leaving || !expected || !pageHasDraft()) return;
      event.preventDefault(); event.returnValue = true;
    });
  }
  // This checks the already deployed site. It never upgrades the VPS or
  // automatically reloads an editor when a new worker takes control.
  const check = byID('pwaCheck');
  check.onclick = async () => {
    check.disabled = true; result.textContent = '正在检查…'; reload.hidden = true;
    try {
      const response = await fetch('/healthz', {cache:'no-store', credentials:'omit'});
      const version = response.headers.get('X-Prompt-Version');
      if (!response.ok || !version || await response.text() !== 'prompt-ready') throw Error();
      const reg = await registration;
      if (reg) await reg.update();
      observeVersion(version);
      reload.hidden = version === byID('pwaVersion').textContent;
      result.textContent = reload.hidden ? '已与服务器版本同步。' : `服务器已更新至 ${version}，请先保存编辑，再刷新应用。`;
    } catch { result.textContent = '无法检查版本，请确认网络和站点状态后重试。'; }
    finally { check.disabled = false; }
  };
  reload.onclick = refreshPage;

  const lock = byID('pwaLock'), retry = byID('pwaRetry');
  let expected = 0, epoch = 0, channel;
  function conceal() {
    ++epoch;
    document.body.dataset.pwaLocked = '';
  }
  function offline() {
    conceal();
    byID('pwaLockTitle').textContent = '连接已中断';
    byID('pwaLockInfo').textContent = '内容已隐藏，重新联网并验证登录后即可继续。';
    retry.disabled = false;
    if (!lock.open) lock.showModal();
  }
  function restart() {
    leaving = true;
    conceal();
    location.replace('/');
  }
  async function resume() {
    if (!document.body.hasAttribute('data-pwa-locked')) return;
    if (!navigator.onLine) return offline();
    if (!expected) return restart();
    const ticket = ++epoch, controller = new AbortController();
    const timeout = setTimeout(() => controller.abort(), 8000);
    const waiting = setTimeout(() => {
      if (ticket !== epoch || lock.open) return;
      byID('pwaLockTitle').textContent = '正在重新连接';
      lock.showModal();
    }, 400);
    retry.disabled = true;
    byID('pwaLockInfo').textContent = '正在验证登录状态…';
    try {
      const r = await fetch('/api/session', {headers:{'X-Owner':String(expected)},
        cache:'no-store', redirect:'error', signal:controller.signal});
      if (ticket !== epoch) return;
      if (r.status === 401 || r.status === 409) return restart();
      if (r.status !== 204) return offline();
      idle(r.headers.get('X-Idle-Seconds'));
      observeVersion(r.headers.get('X-Prompt-Version'));
      delete document.body.dataset.pwaLocked;
      if (lock.open) lock.close();
    } catch { if (ticket === epoch) offline(); }
    finally { clearTimeout(timeout); clearTimeout(waiting); }
  }
  let idleSeconds = 0, lastSignal = 0, trailing = 0;
  function idle(value) {
    idleSeconds = Number(value) || 0;
    if (!idleSeconds) { clearTimeout(trailing); trailing = lastSignal = 0; }
  }
  function signal() {
    trailing = 0;
    if (!idleSeconds || !expected || document.hidden || !navigator.onLine || document.body.hasAttribute('data-pwa-locked')) return;
    lastSignal = performance.now();
    fetch('/api/activity', {method:'POST', headers:{'X-Prompt':'1','X-Owner':String(expected)},
      cache:'no-store', redirect:'error'}).then(r => {
        if (r.status === 401 || r.status === 409) restart();
      }).catch(() => {}); // Never extend the server clock on an unconfirmed event.
  }
  if (library) {
    // Only real input in a visible, unlocked tab. Send the last interaction too;
    // gallery refreshes, media requests and automatic checks are not input.
    for (const type of ['keydown','pointerdown','touchstart','wheel','input']) {
      document.addEventListener(type, event => {
        if (!event.isTrusted || !expected || !idleSeconds || document.hidden || document.body.hasAttribute('data-pwa-locked')) return;
        const left = 10000 - (performance.now() - lastSignal);
        if (!lastSignal || left <= 0) { clearTimeout(trailing); signal(); }
        else if (!trailing) trailing = setTimeout(signal, left);
      }, {capture:true, passive:true});
    }
    // A revoked session in a visible, otherwise idle tab must also leave the
    // library. This read-only check never counts as activity on the server.
    let checking = false, lastCheck = 0;
    async function checkSession() {
      if (!expected || checking || document.hidden || !navigator.onLine || document.body.hasAttribute('data-pwa-locked')) return;
      const ticket = epoch, controller = new AbortController();
      const timer = setTimeout(() => controller.abort(), 8000);
      checking = true; lastCheck = Date.now();
      try {
        const r = await fetch('/api/session', {headers:{'X-Owner':String(expected)},
          cache:'no-store', redirect:'error', signal:controller.signal});
        if (ticket !== epoch) return;
        if (r.status === 401 || r.status === 409) return restart();
        if (r.status !== 204) return offline();
        idle(r.headers.get('X-Idle-Seconds'));
        observeVersion(r.headers.get('X-Prompt-Version'));
      } catch { if (ticket === epoch) offline(); }
      finally { clearTimeout(timer); checking = false; }
    }
    setInterval(checkSession, 30000);
    window.addEventListener('focus', () => { if (Date.now() - lastCheck > 5000) checkSession(); });
    lock.onclick = null;
    lock.oncancel = event => event.preventDefault();
    retry.onclick = resume;
    window.addEventListener('offline', offline);
    window.addEventListener('online', resume);
    window.addEventListener('pagehide', conceal);
    document.addEventListener('visibilitychange', () => {
      if (document.hidden) conceal(); else resume();
    });
    if (!navigator.onLine) offline();
  }
  window.addEventListener('pageshow', event => { if (event.persisted) restart(); });
  // Notify sibling windows without broadcasting identities or tokens. Hidden
  // tabs also check with the server on return if BroadcastChannel is absent.
  try {
    channel = new BroadcastChannel('prompt-session');
    channel.onmessage = event => { if (event.data === 'changed') restart(); };
  } catch { /* unavailable in some private browser contexts */ }
  return {
    idle, observeVersion, restart,
    bind(id) {
      if (expected && id !== expected) { restart(); return false; }
      expected = id; return true;
    },
    changed() { leaving = true; conceal(); channel?.postMessage('changed'); }
  };
})();
