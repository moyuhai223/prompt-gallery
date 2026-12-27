'use strict';
// Pure text operations shared by the private editor, notebook and drawing tools.
// Candidate lists belong to the template. User selections live only in the dialog.
const promptTemplates = (() => {
  const limit = 24;
  const token = /\{\{\s*([^{}\n]{1,32}?)\s*\}\}/g;
  const builtins = [
    {name:'旅行摄影', body:'{{主体}}，{{光线}}，低机位，35mm 胶片摄影，自然色彩，细腻颗粒。',
      options:[['主体',['海边灯塔','雪山木屋','远航帆船']],['光线',['清晨侧光','落日逆光']]]},
    {name:'产品海报', body:'{{产品}}，{{背景}}，柔和的侧光，{{主色}}色调，画面上方留白，商业静物摄影。',
      options:[['产品',['磨砂香水瓶','陶瓷咖啡杯']],['背景',['细沙背景','大理石台面']],['主色',['雾蓝','杏黄','薄荷绿']]]},
    {name:'电影人像', body:'{{人物}}，{{场景}}，{{镜头}}，低饱和电影调色，保留自然的皮肤纹理。',
      options:[['人物',['乐队主唱','旅行作家']],['场景',['雨夜霓虹街道','午后车站']],['镜头',['50mm 半身构图','85mm 浅景深特写']]]},
    {name:'绘本插画', body:'{{主角}}在{{地点}}发现一封信，画面以{{主角}}为中心，{{画风}}，温暖柔和的配色。',
      options:[['主角',['小狐狸','白兔']],['地点',['云朵邮局','森林深处']],['画风',['透明水彩','彩铅手绘','剪纸拼贴']]]}
  ];
  function keys(body) {
    return [...new Set(Array.from(body.matchAll(token), m => m[1].trim()).filter(Boolean))];
  }
  function unique(values) {
    return [...new Set(values.filter(v => typeof v === 'string').map(v => v.trim()).filter(Boolean))];
  }
  // Read legacy {name, body} records and tolerate unknown or malformed preference data.
  function optionsFor(template) {
    const groups = new Map();
    if (Array.isArray(template?.options)) {
      for (const pair of template.options) {
        if (!Array.isArray(pair) || typeof pair[0] !== 'string' || !Array.isArray(pair[1])) continue;
        groups.set(pair[0], unique(pair[1]).filter(v => v.length <= 300 && !/[\n\r]/.test(v)).slice(0, 12));
      }
    }
    return groups;
  }
  function record(name, body, candidates) {
    const options = [];
    for (const key of keys(body)) {
      const values = unique(candidates.get(key) || []);
      if (values.length > 12 || values.some(v => v.length > 300 || /[\n\r]/.test(v))) {
        throw new Error(`「${key}」最多 12 个候选，每个不超过 300 字`);
      }
      if (values.length) options.push([key, values]);
    }
    return options.length ? {name, body, options} : {name, body};
  }
  function combine(body, selections) {
    const names = keys(body), missing = [], columns = new Map();
    let count = 1;
    for (const key of names) {
      const choices = unique(selections.get(key) || []);
      if (!choices.length) missing.push(key);
      columns.set(key, choices);
      // Check the product before building any combinations. Never silently truncate.
      count = Math.min(limit + 1, count * (choices.length || 1));
    }
    const render = row => body.replace(token, (match, key) => row.get(key.trim()) || match);
    const preview = render(new Map(names.map(key => [key, columns.get(key)[0]])));
    const overflow = count > limit;
    if (!body.trim() || overflow || missing.length) return {missing, overflow, preview, results:[]};
    const results = new Set();
    // Iterate rather than recurse: a long, single-choice template needs no deep stack.
    for (let index = 0; index < count; index++) {
      let n = index;
      const row = new Map();
      for (let i = names.length - 1; i >= 0; i--) {
        const key = names[i], choices = columns.get(key);
        row.set(key, choices[n % choices.length]);
        n = Math.floor(n / choices.length);
      }
      results.add(render(row));
    }
    return {missing, overflow, preview, results:[...results]};
  }
  return {builtins, keys, unique, optionsFor, record, combine, limit};
})();
if (typeof module !== 'undefined') module.exports = promptTemplates;
