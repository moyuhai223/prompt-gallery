'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const {builtins, keys, optionsFor, record, combine, limit} = require('./templates.cjs');

test('old templates and repeated names keep one value per variable', () => {
  const body = '{{ 主体 }}遇见{{主体}}，{{光线}}。';
  assert.deepEqual(keys(body), ['主体','光线']);
  assert.deepEqual(record('旧模板', body, new Map()), {name:'旧模板', body});
  const one = combine(body, new Map([['主体',['潮水']], ['光线',['逆光']]]));
  assert.deepEqual(one.results, ['潮水遇见潮水，逆光。']);
  assert.deepEqual(combine('无变量', new Map()).results, ['无变量']);
  assert.deepEqual(combine(' ', new Map()).results, []);
});

test('candidate order, whitespace, duplicate values and coincident outputs', () => {
  const both = new Map([['x',[' A ', 'B', 'A', '']], ['y',['1','2','3']]]);
  assert.deepEqual(combine('{{x}}:{{y}}:{{x}}', both).results, ['A:1:A','A:2:A','A:3:A','B:1:B','B:2:B','B:3:B']);
  const overlap = new Map([['x',['a','ab']],['y',['bc','c']]]);
  assert.deepEqual(combine('{{x}}{{y}}', overlap).results, ['abc','ac','abbc']);
});

test('unfilled variables remain visible but do not produce ready prompts', () => {
  const out = combine('{{x}} / {{y}}', new Map([['x',['red']],['y',[' ']]]));
  assert.deepEqual(out.missing, ['y']);assert.equal(out.preview, 'red / {{y}}');assert.deepEqual(out.results, []);
});

test('literal replacement and prototype-like keys are safe', () => {
  const body = '{{__proto__}}:{{constructor}}:{{x}}';
  const data = new Map([['__proto__',['$&']],['constructor',['{{x}}']],['x',['<b>文字</b>']]]);
  const saved = JSON.parse(JSON.stringify(record('x', body, data)));
  assert.deepEqual(combine(saved.body, optionsFor(saved)).results, ['$&:{{x}}:<b>文字</b>']);
});

test('exactly 24 combinations work, larger products stop before expansion', () => {
  const options = new Map([['x',['a','b','c','d']],['y',['a','b','c','d','e','f']]]);
  assert.equal(combine('{{x}} {{y}}', options).results.length, limit);
  options.get('x').push('e');const out = combine('{{x}} {{y}}', options);
  assert.equal(out.overflow, true);assert.deepEqual(out.results, []);
  const many = new Map(Array.from({length:300},(_,i)=>[String(i),['0','1']]));
  assert.equal(combine([...many.keys()].map(k=>'{{'+k+'}}').join(''),many).overflow,true);
});

test('save only explicit, valid candidates for active keys', () => {
  const m = new Map([['k',[' sea ','sea','sand']],['removed',['do not save']]]);
  assert.deepEqual(record('waves','{{k}}',m).options,[['k',['sea','sand']]]);
  assert.throws(()=>record('n','{{k}}',new Map([['k',Array.from({length:13},(_,i)=>String(i))]])),/12/);
  assert.throws(()=>record('n','{{k}}',new Map([['k',['x'.repeat(301)]]])),/300/);
  assert.deepEqual([...optionsFor({options:[null,{},['k',1],['a',[1,{},'ok']]]})],[['a',['ok']]]);
});

test('all built-in examples generate bounded, complete text without network calls', () => {
  assert.deepEqual(builtins.map(t=>combine(t.body,optionsFor(t)).results.length),[6,12,8,12]);
});
