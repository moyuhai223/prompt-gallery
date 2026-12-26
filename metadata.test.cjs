'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const {deflateSync} = require('node:zlib');
const read = require('./metadata.cjs');
// Isolated text chunk reader tests; the gallery separately decodes image pixels.
function chunk(type, data) {
  const head = Buffer.alloc(8);
  head.writeUInt32BE(data.length);
  head.write(type,4);
  return new File([Buffer.from('89504e470d0a1a0a','hex'), head, data, Buffer.alloc(4)], 'input.png', {type:'image/png'});
}
test('WebUI text and compressed PNG chunks',async()=>{
  const text = Buffer.from('a lake\nsoft light\nNegative prompt: blur\nSteps: 20, Seed: 123, Model: Dream');
  for(const [type,prefix,body] of [['tEXt','parameters\0',text],['zTXt','parameters\0\0',deflateSync(text)],['iTXt','parameters\0\x01\0zh\0\0',deflateSync(text)]]){
    const result=await read(chunk(type,Buffer.concat([Buffer.from(prefix),body])));
    assert.equal(result.prompt,'a lake\nsoft light');assert.equal(result.engine,'Dream');assert.equal(result.negative,'blur');
  }
});
test('ComfyUI follows sampler links without rounding seeds or rewriting quoted prompts',async()=>{
  const json='{"8":{"class_type":"KSamplerAdvanced","inputs":{"positive":["7",0],"noise_seed":18446744073709551615}},"7":{"inputs":{"text":"海浪 18446744073709551616"}}}';
  const result=await read(chunk('tEXt',Buffer.from('prompt\0'+json)));
  assert.equal(result.prompt,'海浪 18446744073709551616');assert.equal(result.params,'Seed: 18446744073709551615');
});
test('absent, corrupt and over-limit metadata is ignored',async()=>{
  assert.equal(await read(chunk('tEXt',Buffer.from('note\0unrelated'))),null);
  assert.equal(await read(chunk('iTXt',Buffer.from('prompt\0\0\0\0\0{'))),null);
  assert.equal(await read(chunk('zTXt',Buffer.from('parameters\0\0bad'))),null);
  const tooLarge=deflateSync(Buffer.from('test\nSteps: 20, '+'x'.repeat(524288)));
  assert.equal(await read(chunk('zTXt',Buffer.concat([Buffer.from('parameters\0\0'),tooLarge]))),null);
});
