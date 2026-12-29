'use strict';
// Private works only. Keep the original media references; never fetch originals or
// upload them again. The existing revision-checked /api/save transaction owns all writes.
const workMerge = (() => {
  function plan(group, mainID, cover) {
    if (group.length < 2 || group.length > 20 || new Set(group.map(r => r.id)).size !== group.length ||
        group.some(r => !r.id || r.demo || !r.images?.length || r.images.some(url => !/^\/media\/[a-f0-9]{32}$/.test(url)))) {
      throw Error('请选择 2–20 件已入库的不同作品。');
    }
    const main = group.find(r => r.id === mainID);
    if (!main) throw Error('请重新选择主作品。');
    const others = group.filter(r => r !== main);
    const ordered = [main, ...others];
    const refs = ordered.flatMap(r => r.images);
    const images = [...new Set(refs)];
    if (images.length > 20) throw Error(`共有 ${images.length} 张图片，每件最多 20 张。请减少选择后再合并。`);
    const pos = images.indexOf(cover);
    if (pos > 0) images.unshift(...images.splice(pos, 1));
    const tags = [...new Set(ordered.flatMap(r => (r.tags || '').split(/[,，]/)).map(t => t.trim()).filter(Boolean))].join('，');
    // These are private notes, not extra instructions appended to the active prompt.
    const notes = others.map(r => {
      const numbers = [...new Set(r.images.map(src => images.indexOf(src) + 1))].join('、');
      const lines = [`【合并时 · 图 ${numbers}】${r.name}`, `分类：${r.cat}`, `提示词：${r.prompt}`];
      for (const [key, label] of [['negative','反向提示词'],['engine','模型'],['params','生成参数'],
                                 ['tags','标签'],['rating','评分'],['colorName','标记'],['memo','备注']]) {
        if (r[key]) lines.push(`${label}：${r[key]}`);
      }
      return lines.join('\n');
    });
    const memo = [main.memo, ...notes].filter(Boolean).join('\n\n');
    return {row:{...main, images, tags, memo, star:group.some(r => r.star)},
            remove:others.map(r => r.id), duplicates:refs.length - images.length};
  }

  function mount() {
    const dialog = $('mergeDialog'), sources = $('mergeSources'), strip = $('mergeImages');
    const name = $('mergeName'), tags = $('mergeTags'), keep = $('mergeKeep');
    const submit = $('mergeConfirm'), status = $('mergeStatus');
    let group = [], preview, revision, account, pending = false, fatal = '', editedName = false, editedTags = false;
    function notice(message, error = false) {
      status.textContent = message;
      status.toggleAttribute('data-error', error);
    }
    function validate() {
      const problem = fatal || (!name.value.trim() ? '请填写作品名称。' : name.value.length > 90 ? '名称最多 90 字。' :
        tags.value.trim().length > 180 ? '标签超过 180 字，请精简后再合并。' : '');
      submit.disabled = !!problem || pending;
      notice(problem || (pending ? '正在合并…' : `${preview.row.images.length} 张图片 · 1 件作品`), !!problem);
    }
    function impact() {
      const count = group.length - 1;
      $('mergeImpact').textContent = keep.checked ?
        `只更新主作品，原有分享和广场投稿会失效。其余 ${count} 件作品保持不变。` :
        `其余 ${count} 件将退出专辑并移入回收站，30 天内可恢复。所选作品的分享和广场投稿将失效。`;
    }
    function thumbnail(url) {
      const image = el('img','');
      image.alt = ''; image.src = previewSrc(url); image.draggable = false;
      return image;
    }
    function refresh(mainID, cover) {
      preview = plan(group, mainID, cover);
      const {row, duplicates} = preview;
      if (!editedName) name.value = row.name;
      if (!editedTags) tags.value = row.tags;
      for (const [i, button] of [...sources.children].entries()) press(button, group[i].id === mainID);
      $('mergePrompt').textContent = row.prompt;
      $('mergeMemo').textContent = row.memo;
      $('mergeDedup').hidden = !duplicates;
      $('mergeDedup').textContent = duplicates ? `已合并 ${duplicates} 个重复的图片引用。` : '';
      strip.replaceChildren();
      row.images.forEach((src, i) => {
        const button = el('button','');
        button.append(thumbnail(src), el('span','',i ? i + 1 : '封面'));
        const label = i ? `将第 ${i+1} 张设为封面` : '当前封面';
        press(button, i === 0); button.title = label; button.setAttribute('aria-label',label);
        button.onclick = () => {
          if (!i || pending) return;
          refresh(mainID, src);
          strip.firstElementChild.focus({preventScroll:true});
        };
        strip.append(button);
      });
      strip.scrollLeft = 0;
      validate();
    }
    $('batchMerge').onclick = () => {
      if (pending || dialog.open || writing) return;
      // The selection set preserves click order, including items outside the virtual window.
      const eligible = new Map(visibleWorks.map(r => [r.id, r]));
      group = [...picked].map(id => eligible.get(id)).filter(Boolean);
      if (group.length !== picked.size || group.length < 2) return toast('请重新选择至少两件作品。');
      revision = rev; account = owner; fatal = ''; editedName = editedTags = false;
      keep.checked = false; $('mergeNotes').open = false;
      try { refresh(group[0].id); }
      catch (err) { group = []; return toast(err.message); }
      $('mergeCount').textContent = `${group.length} 件作品`;
      sources.replaceChildren();
      group.forEach(r => {
        const button = el('button',''), text = el('span','');
        text.append(el('b','',r.name),el('small','',`${r.cat} · ${r.images.length} 张`));
        button.append(thumbnail(r.images[0]),text);
        button.title = r.name; button.setAttribute('aria-label', `设为主作品：${r.name}`);
        press(button, r.id === group[0].id);
        button.onclick = () => {
          if (pending || preview.row.id === r.id) return;
          refresh(r.id);
          $('mergePrompt').scrollTop = $('mergeMemo').scrollTop = 0;
        };
        sources.append(button);
      });
      impact(); showDialog('mergeDialog');
      $('mergePrompt').scrollTop = $('mergeMemo').scrollTop = 0;
      $('mergeBody').scrollTop = sources.scrollTop = sources.scrollLeft = 0;
    };
    name.oninput = () => { editedName = true; validate(); };
    tags.oninput = () => { editedTags = true; validate(); };
    keep.onchange = impact;
    function close() { if (!pending) dialog.close(); }
    $('mergeClose').onclick = $('mergeCancel').onclick = close;
    dialog.onclick = e => { if (e.target === dialog) close(); };
    dialog.oncancel = e => { if (pending) e.preventDefault(); };
    dialog.onclose = () => {
      if (dialog.open) return;
      group = []; preview = null; sources.replaceChildren(); strip.replaceChildren();
      name.value = tags.value = $('mergePrompt').textContent = $('mergeMemo').textContent = '';
    };
    submit.onclick = async () => {
      if (pending || !dialog.open) return;
      if (account !== owner || rev !== revision) fatal = '作品库有变化，请取消并重新选择。';
      validate(); if (submit.disabled) return;
      if (writing) return notice('正在保存其他修改，请稍后再试。',true);
      const row = {...preview.row, name:name.value.trim(), tags:tags.value.trim(), updated:Date.now()};
      const remove = keep.checked ? [] : preview.remove;
      pending = true; $('mergeBody').inert = true;
      $('mergeCancel').disabled = $('mergeClose').disabled = true; validate();
      let ok = false, error = '';
      try {
        ok = await commit([row], remove, null, err => {
          // A lost response is not proof that the server did not save. Never replay it.
          if (!err.status || err.status >= 500) fatal = '合并结果未确认，请刷新作品库核对，不要重复提交。';
          else if (err.status === 409) fatal = err.message;
          else error = err.message;
        });
      } finally {
        pending = false; $('mergeBody').inert = false;
        $('mergeCancel').disabled = $('mergeClose').disabled = false; validate();
      }
      if (!ok) { if (error) notice(error,true); return; }
      dialog.close(); selectionMode(false);
      openDetail(items.find(r => r.id === row.id));
      toast(remove.length ? `合并成功，${remove.length} 件原作已移入回收站` : '合并成功，其他原作已保留');
    };
  }
  return {plan, mount};
})();
if (typeof module !== 'undefined') module.exports = workMerge;
else workMerge.mount();
