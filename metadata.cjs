'use strict';
// Read only recognized PNG text chunks. No metadata is evaluated or sent to a third party.
const readPromptPNG = (() => {
  const limit = 512 * 1024;
  const decode = bytes => {
    try { return new TextDecoder('utf-8', {fatal:true}).decode(bytes); }
    catch { return new TextDecoder('windows-1252').decode(bytes); }
  };
  async function inflate(bytes) {
    const reader = new Blob([bytes]).stream().pipeThrough(new DecompressionStream('deflate')).getReader();
    const buffer = new Uint8Array(limit);
    let size = 0;
    try {
      while (true) {
        const {value, done} = await reader.read();
        if (done) return buffer.subarray(0, size);
        if (size + value.length > limit) throw Error('metadata too large');
        buffer.set(value, size);
        size += value.length;
      }
    } finally { await reader.cancel(); }
  }
  function automatic(text) {
    const lines = text.replace(/\r\n?/g, '\n').trim().split('\n');
    const params = /^Steps:\s*\d+/i.test(lines.at(-1)) ? lines.pop() : '';
    const [prompt, ...negative] = lines.join('\n').split(/^Negative prompt:\s*/im);
    const engine = params.match(/(?:^|,\s*)Model:\s*([^,]+)/i)?.[1] || '';
    return {source:'WebUI', prompt:prompt.trim(), negative:negative.join('\n').trim(), engine, params};
  }
  function comfy(text) {
    // Keep 64-bit seeds exact, even in browsers without JSON.parse source context.
    const normalized = text.replace(/"(?:[^"\\]|\\.)*"|-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?/g,
      token => /^-?\d{16,}$/.test(token) ? `"${token}"` : token);
    const graph = JSON.parse(normalized);
    const node = edge => Array.isArray(edge) && Object.hasOwn(graph, edge[0]) ? graph[edge[0]]?.inputs : null;
    const string = v => typeof v === 'string' ? v : '';
    for (const entry of Object.values(graph)) {
      if (!['KSampler','KSamplerAdvanced'].includes(entry?.class_type)) continue;
      const s = entry.inputs;
      const prompt = string(node(s?.positive)?.text);
      if (!prompt) continue;
      const size = node(s.latent_image);
      const params = [['Steps',s.steps],['Sampler',s.sampler_name],['CFG',s.cfg],['Seed',s.seed ?? s.noise_seed],['Scheduler',s.scheduler],['Denoise',s.denoise]]
        .filter(([,v])=>typeof v==='string'||typeof v==='number').map(([k,v])=>`${k}: ${v}`);
      if (Number.isInteger(size?.width) && Number.isInteger(size.height)) params.push(`Size: ${size.width}x${size.height}`);
      return {source:'ComfyUI', prompt, negative:string(node(s.negative)?.text), engine:string(node(s.model)?.ckpt_name), params:params.join(', ')};
    }
  }
  return async function read(file) {
    if (file.type !== 'image/png' || file.size > 30*1024*1024) return null;
    const bytes = new Uint8Array(await file.arrayBuffer()), view = new DataView(bytes.buffer);
    if (bytes.length<8 || view.getUint32(0)!==0x89504e47 || view.getUint32(4)!==0x0d0a1a0a) return null;
    let attempts = 0, count = 0;
    for (let pos=8; pos+12<=bytes.length && ++count<=8192;) {
      const length = view.getUint32(pos), type = view.getUint32(pos+4);
      pos += length+12;
      if (pos>bytes.length || type===0x49454e44) break;
      if (length>limit || ![0x74455874,0x7a545874,0x69545874].includes(type)) continue;
      const data = bytes.subarray(pos-length-4, pos-4);
      let at = data.indexOf(0);
      if (at<0 || at>80) continue;
      const key = decode(data.subarray(0,at++));
      if (key!=='parameters' && key!=='prompt') continue;
      if (++attempts>4) break;
      try {
        let compressed = false;
        if (type===0x7a545874) {
          if (data[at++]!==0) continue;
          compressed=true;
        } else if (type===0x69545874) {
          const flag=data[at++];
          if (flag>1 || data[at++]!==0) continue;
          compressed=flag===1;
          at=data.indexOf(0,at)+1; if(!at) continue;
          at=data.indexOf(0,at)+1; if(!at) continue;
        }
        const payload=data.subarray(at);
        const text=decode(compressed ? await inflate(payload) : payload);
        const result=key==='parameters' ? automatic(text) : comfy(text);
        if (result?.prompt?.trim() && result.prompt.length<=64000) return result;
      } catch { /* Unrecognized chunks must not block image upload. */ }
    }
    return null;
  };
})();
if (typeof module!=='undefined') module.exports=readPromptPNG;
