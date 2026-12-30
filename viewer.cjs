'use strict';
// Private lightbox: the fitted picture, not the letterboxed <img>, bounds panning.
const pictureViewer = (() => {
  const clamp = (n, low, high) => Math.max(low, Math.min(high, n));
  const fit = () => ({scale: 1, x: 0, y: 0});
  function project(view, next, from, to, box) {
    const scale = clamp(next, 1, 5);
    if (scale === 1) return fit();
    const {w, h, iw, ih} = box;
    const ratio = iw && ih ? Math.min(w / iw, h / ih) : 0;
    function axis(key, edge, pixels) {
      const limit = Math.max(0, (pixels * ratio * scale - edge) / 2);
      if (limit === 0) return 0;
      return clamp(to[key] - (from[key] - view[key]) * scale / view.scale, -limit, limit);
    }
    return {scale, x: axis('x', w, iw), y: axis('y', h, ih)};
  }
  const center = {x: 0, y: 0};
  const distance = (a, b) => Math.hypot(a.x - b.x, a.y - b.y);
  function pair(a, b) {
    return {x: (a.x + b.x) / 2, y: (a.y + b.y) / 2, span: Math.max(1, distance(a, b))};
  }
  function mount($, page) {
    const dialog = $('zoom'), image = $('big'), reset = $('lightReset');
    const status = $('lightStatus'), progress = $('lightProgress'), load = $('lightFetch');
    const points = new Map();
    let view = fit(), start, pinch, lastTap, frame, task, objectURL;
    function paint() {
      const {scale, x, y} = view;
      image.style.transform = `translate3d(${x}px,${y}px,0) scale(${scale})`;
      image.style.cursor = scale > 1 ? (points.size ? 'grabbing' : 'grab') : 'zoom-in';
      reset.textContent = Math.round(scale * 100) + '%';
    }
    function transform(scale, from = center, to = from) {
      view = project(view, scale, from, to, {w: image.clientWidth, h: image.clientHeight,
        iw: image.naturalWidth, ih: image.naturalHeight});
      paint();
    }
    function notice(text, action = '', busy = false) {
      $('lightState').hidden = !text;
      status.textContent = text;
      // Hiding a focused action sends keyboard events to the document body.
      if (!action && document.activeElement === load) reset.focus({preventScroll: true});
      load.hidden = !action;
      load.textContent = action;
      progress.hidden = !busy;
      progress.removeAttribute('value');
      image.setAttribute('aria-busy', String(busy));
    }
    function cancel() {
      task?.abort();
      task = null;
      if (objectURL) URL.revokeObjectURL(objectURL);
      objectURL = null;
    }
    // One cancellable download. Keep the thumbnail visible until decoding succeeds.
    // No originals in CacheStorage, no second image request, no fabricated percentages.
    async function requestOriginal() {
      if (!frame || frame.src === frame.thumb || task || objectURL) return;
      const job = task = new AbortController();
      const {signal} = job;
      let candidate, timer;
      function watchdog() {
        clearTimeout(timer);
        timer = setTimeout(() => job.abort(), 45000);
      }
      notice('正在加载原图', '', true);
      watchdog();
      try {
        const response = await fetch(frame.src, {signal, mode: 'same-origin', cache: 'no-store'});
        if (task !== job) return;
        if (response.status === 401) { location.replace('/'); return; }
        const type = response.headers.get('Content-Type') || '';
        if (!response.ok || !type.startsWith('image/')) throw Error('image unavailable');
        const total = response.headers.has('Content-Encoding') ? 0 : Number(response.headers.get('Content-Length'));
        let blob;
        if (response.body) {
          const reader = response.body.getReader(), chunks = [];
          let bytes = 0, last = -1;
          for (;;) {
            const {value, done} = await reader.read();
            if (task !== job) return;
            if (done) break;
            watchdog();
            bytes += value.byteLength;
            chunks.push(value);
            if (total > 0) {
              const percent = Math.min(100, Math.floor(bytes * 100 / total));
              if (percent !== last) {
                progress.value = last = percent;
                status.textContent = `原图加载中 ${percent}%`;
              }
            } else status.textContent = `已接收 ${(bytes / 1048576).toFixed(1)} MB`;
          }
          blob = new Blob(chunks, {type});
        } else blob = await response.blob();
        if (task !== job) return;
        candidate = URL.createObjectURL(blob);
        const full = new Image();
        full.src = candidate;
        await full.decode();
        if (task !== job || signal.aborted) throw Error('stale image');
        image.src = objectURL = candidate;
        candidate = null;
        notice('');
      } catch {
        if (task === job) {
          job.abort();
          notice('原图加载失败', '重试');
        }
      } finally {
        clearTimeout(timer);
        if (candidate) URL.revokeObjectURL(candidate);
        if (task === job) task = null;
      }
    }
    function zoom(scale, from = center, to = from) {
      if (scale > 1) requestOriginal();
      transform(scale, from, to);
    }
    function clearGesture() {
      for (const id of points.keys()) {
        if (image.hasPointerCapture(id)) image.releasePointerCapture(id);
      }
      points.clear();
      start = pinch = lastTap = null;
    }
    function show(next, original = false) {
      clearGesture();
      cancel();
      frame = next;
      const {src, thumb, title, number, count} = frame;
      // Don't render the previous, zoomed-in original at fit while a new thumbnail loads.
      image.style.opacity = '0';
      image.src = thumb;
      if (image.complete && image.naturalWidth) image.style.opacity = '1';
      view = fit();
      paint();
      $('lightTitle').textContent = title;
      $('lightPage').textContent = `${number} / ${count}`;
      $('lightPrev').hidden = $('lightNext').hidden = count < 2;
      if (src === thumb) notice('');
      else if (original) requestOriginal();
      else notice('预览', '查看原图');
    }
    image.onload = () => {
      if (!frame) return;
      image.style.opacity = '1';
      transform(view.scale);
    };
    image.onerror = () => {
      if (!frame || task || !dialog.open) return;
      if (objectURL) {
        cancel();
        image.src = frame.thumb;
        notice('原图加载失败', '重试');
      } else notice('预览不可用', frame.thumb === frame.src ? '' : '查看原图');
    };
    load.onclick = requestOriginal;
    $('lightPrev').onclick = () => page(-1);
    $('lightNext').onclick = () => page(1);
    $('lightPlus').onclick = () => zoom(view.scale + .5);
    $('lightMinus').onclick = () => zoom(view.scale - .5);
    reset.onclick = () => zoom(1);
    dialog.onkeydown = e => {
      if (e.altKey || e.ctrlKey || e.metaKey || !['+', '=', '-', '0'].includes(e.key)) return;
      e.preventDefault();
      zoom(e.key === '0' ? 1 : view.scale + (e.key === '-' ? -.5 : .5));
    };
    function point(e) {
      const r = dialog.getBoundingClientRect();
      return {x: e.clientX - r.left - r.width / 2, y: e.clientY - r.top - r.height / 2};
    }
    image.addEventListener('wheel', e => {
      e.preventDefault();
      const delta = e.deltaY * (e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? image.clientHeight : 1);
      if (delta) zoom(view.scale * Math.exp(-clamp(delta, -180, 180) / 420), point(e));
    }, {passive: false});
    image.ondragstart = () => false;
    image.onpointerdown = e => {
      if (e.button !== 0 || points.size >= 2) return;
      const p = point(e);
      points.set(e.pointerId, p);
      image.setPointerCapture(e.pointerId);
      if (points.size === 2) {
        pinch = pair(...points.values());
        start = lastTap = null;
      } else start = {...p, moved: false, fitted: view.scale === 1};
    };
    image.onpointermove = e => {
      const prev = points.get(e.pointerId);
      if (!prev) return;
      const p = point(e);
      points.set(e.pointerId, p);
      if (pinch) {
        const next = pair(...points.values());
        zoom(view.scale * next.span / pinch.span, pinch, next);
        pinch = next;
      } else {
        if (start && distance(start, p) > 9) start.moved = true;
        if (view.scale > 1) transform(view.scale, prev, p);
      }
    };
    function end(e) {
      if (!points.delete(e.pointerId)) return;
      const down = start, p = point(e);
      // The last finger after a pinch may pan, but never counts as a tap or swipe.
      start = pinch = null;
      paint();
      if (!down || e.type !== 'pointerup') { lastTap = null; return; }
      const dx = p.x - down.x, dy = p.y - down.y;
      if (down.moved || distance(p, down) > 9) {
        lastTap = null;
        if (down.fitted && view.scale === 1 && Math.abs(dx) > 45 && Math.abs(dx) > 1.3 * Math.abs(dy)) page(dx < 0 ? 1 : -1);
        return;
      }
      // Make a single click immediate; coalesce a double click/tap into the same action.
      if (lastTap && e.timeStamp - lastTap.time < 360 && distance(p, lastTap) < 28) {
        lastTap = null;
        return;
      }
      lastTap = {...p, time: e.timeStamp};
      zoom(view.scale > 1 ? 1 : 2, p);
    }
    image.onpointerup = image.onpointercancel = image.onlostpointercapture = end;
    function resize() {
      if (!dialog.open) return;
      clearGesture();
      transform(view.scale);
    }
    window.addEventListener('resize', resize);
    dialog.addEventListener('close', () => {
      if (dialog.open) return;
      clearGesture();
      cancel();
      frame = null;
      image.removeAttribute('src');
      notice('');
    });
    return {show};
  }
  return {mount, project, pair};
})();
if (typeof module !== 'undefined') module.exports = pictureViewer;
