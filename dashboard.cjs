'use strict';
// This module consumes the signed-in account's state. No extra fetches, storage or AI calls.
const dashboard = (() => {
  // Use local calendar days (not 24-hour offsets) for both charts and gallery filters.
  function series(rows, days, now = new Date()) {
    const bins = new Map();
    for (let offset = days - 1; offset >= 0; offset--) {
      const start = new Date(now.getFullYear(), now.getMonth(), now.getDate() - offset);
      const end = new Date(start);
      end.setDate(end.getDate() + 1);
      bins.set(+start, {from: +start, to: +end, count: 0});
    }
    for (const work of rows) {
      const day = bins.get(new Date(work.time).setHours(0, 0, 0, 0));
      if (day) day.count++;
    }
    return [...bins.values()];
  }

  function overview(rows) {
    const models = new Map(), recent = [], stars = [];
    let images = 0, favorites = 0;
    // Track four covers per section without sorting or modifying the gallery itself.
    function keep(list, work) {
      const i = list.findIndex(v => work.time > v.time || (work.time === v.time && work.id < v.id));
      if (i < 0 && list.length === 4) return;
      list.splice(i < 0 ? list.length : i, 0, work);
      if (list.length > 4) list.pop();
    }
    for (const work of rows) {
      const model = (work.engine || '').trim();
      if (model) models.set(model, (models.get(model) || 0) + 1);
      images += work.images.length;
      keep(recent, work);
      if (work.star) {
        favorites++;
        keep(stars, work);
      }
    }
    const ranking = [...models].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0], 'zh-CN'));
    return {total: rows.length, images, favorites, modelCount: models.size, ranking, recent, stars};
  }

  function metric(label, n, symbol) {
    const block = el('div', 'dashMetric'), dt = el('dt', ''), dd = el('dd', '');
    const mark = el('span', 'dashMark');
    mark.innerHTML = icon(symbol);
    dt.append(mark, el('span', '', label));
    dd.append(el('b', '', n.toLocaleString()));
    block.append(dt, dd);
    return block;
  }

  function tile(work, favorite) {
    const card = el('article', favorite ? 'dashStar' : 'dashWork');
    const open = libraryBtn('', () => openDetail(work), 'dashOpen');
    const cover = el('span', ''), label = el('span', 'dashLabel');
    cover.append(smallCover(work));
    if (!favorite && work.images.length > 1) {
      const badge = el('span', 'dashMulti');
      badge.innerHTML = icon('copy');
      badge.append(String(work.images.length));
      cover.append(badge);
    }
    open.title = work.name;
    const model = (work.engine || '').trim();
    label.append(el('b', '', work.name), el('small', '', favorite ? (model || work.cat) : date(work.time)));
    open.append(cover, label);
    card.append(open);
    if (favorite) {
      card.append(copyFromCard(work));
    } else {
      const heart = libraryBtn('', async () => {
        await like(work);
        // A save replaces the card; retain keyboard focus at the same position.
        if (!heart.isConnected && atHome && !document.querySelector('dialog[open]')) {
          for (const b of $('dashRecent').querySelectorAll('.heart')) {
            if (b.dataset.work === work.id) b.focus({preventScroll: true});
          }
        }
      }, 'heart ico');
      heart.dataset.work = work.id;
      heart.innerHTML = icon('heart');
      heart.setAttribute('aria-label', (work.star ? '取消收藏：' : '收藏：') + work.name);
      press(heart, work.star);
      card.append(heart);
    }
    return card;
  }

  function modelRow([name, count], total) {
    const button = libraryBtn('', () => switchPage(false, {model: name}), 'dashModel');
    button.title = '查看使用 ' + name + ' 的作品';
    const track = el('i', ''), fill = el('span', '');
    fill.style.width = (100 * count / total) + '%';
    track.append(fill);
    button.append(el('span', 'dashModelName', name), el('span', '', count + ' 件'), track);
    return button;
  }

  let period = 7;
  function drawTrend(rows) {
    const data = series(rows, period);
    const peak = Math.max(1, ...data.map(d => d.count));
    const total = data.reduce((sum, d) => sum + d.count, 0);
    const active = data.filter(d => d.count).length;
    const bars = $('dashTrend');
    bars.classList.toggle('dense', period === 30);
    bars.replaceChildren();
    $('dashSummary').replaceChildren('新增 ', el('b', '', total), ' 件作品 · 创作 ', el('b', '', active), ' 天');
    for (const b of $('dashPeriods').children) press(b, Number(b.dataset.days) === period);
    data.forEach(({from, to, count}, i) => {
      const t = new Date(from), key = date(from).replaceAll('.', '-');
      const button = libraryBtn('', () => switchPage(false, {start: key, end: key, from, to}), 'dashDay');
      button.disabled = !count;
      button.title = `${key} · ${count} 件作品`;
      button.setAttribute('aria-label', button.title);
      const column = el('i', '');
      column.style.height = (96 * count / peak) + 'px';
      if (period === 7 && count) column.append(el('b', '', count));
      const day = i === period - 1 ? '今天' : `${t.getMonth() + 1}/${t.getDate()}`;
      button.append(column, el('small', '', period === 7 || i === 29 || i % 6 === 0 ? day : ''));
      bars.append(button);
    });
  }

  function renderHome() {
    // items excludes sample cards, the recycle bin and historical revisions.
    const data = overview(items);
    $('dashMetrics').replaceChildren(
      metric('个人作品', data.total, 'library'), metric('效果图片', data.images, 'picture'),
      metric('我的收藏', data.favorites, 'heart'), metric('使用模型', data.modelCount, 'box')
    );
    $('dashEmpty').hidden = !!data.total;
    $('dashContent').hidden = !data.total;
    $('dashRecent').replaceChildren(...data.recent.map(w => tile(w, false)));
    $('dashStars').replaceChildren(...data.stars.map(w => tile(w, true)));
    $('dashModels').replaceChildren(...data.ranking.slice(0, 4).map(pair => modelRow(pair, data.total)));
    if (!data.stars.length) $('dashStars').append(el('p', 'dashHint', '点击作品旁的爱心，就能在这里快速找到它的提示词。'));
    if (!data.ranking.length) $('dashModels').append(el('p', 'dashHint', '在作品中填写模型名称后，这里会显示使用次数。'));
    drawTrend(items);
  }

  function bind() {
    for (const b of $('dashboardHome').querySelectorAll('[data-target]')) {
      b.onclick = () => $(b.dataset.target).click();
    }
    for (const b of $('dashPeriods').children) {
      b.onclick = () => { period = Number(b.dataset.days); drawTrend(items); };
    }
  }
  function clear() {
    // Release stale covers and references to works when browsing the library.
    for (const id of ['dashMetrics', 'dashRecent', 'dashStars', 'dashModels', 'dashTrend', 'dashSummary']) {
      $(id).replaceChildren();
    }
  }
  return {bind, renderHome, overview, series, clear};
})();
if (typeof module !== 'undefined') module.exports = dashboard;
