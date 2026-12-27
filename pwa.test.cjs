'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const crypto = require('node:crypto').webcrypto;
const origin = 'https://gallery.example';

function worker(fetch) {
  const handlers = {};
  const self = {location:{origin}, addEventListener(name, fn) { handlers[name] = fn; }};
  // No CacheStorage or IndexedDB available, even when the connection fails.
  vm.runInNewContext(fs.readFileSync(__dirname + '/pwa/worker.js', 'utf8'),
    {self, fetch, URL, Response, crypto});
  return (url, mode = 'navigate', method = 'GET') => {
    let response;
    handlers.fetch({request:{url:new URL(url, origin).href, method, mode},
      respondWith(value) { response = value; }});
    return response;
  };
}

test('only own root GET navigations enter the fallback', () => {
  const route = worker(() => assert.fail('unexpected interception'));
  for (const url of ['/api/state','/api/admin','/media/private?thumb=1','/media/private',
    '/explore/','/share/?secret=example','/app.js','/sw.js','https://elsewhere.example/']) {
    assert.equal(route(url), undefined);
  }
  assert.equal(route('/', 'navigate', 'POST'), undefined);
  assert.equal(route('/', 'cors'), undefined);
});

test('HTTP responses including errors pass through unmodified once', async () => {
  for (const status of [200, 401, 403, 500, 503]) {
    const response = new Response('online', {status});
    let calls = 0;
    const route = worker(async () => { calls++; return response; });
    assert.equal(await route('/'), response);
    assert.equal(calls, 1);
  }
});

test('network failure returns an isolated document, not the request URL or a previous response', async () => {
  const route = worker(async () => {throw Error('network-down');});
  const nonces = new Set();
  for (let i = 0; i < 2; i++) {
    const response = await route('/?private=example');
    assert.equal(response.headers.get('cache-control'), 'private, no-store');
    const html = await response.text();
    assert.match(html, /id="offlineRetry"/);
    assert.doesNotMatch(html, /example|network-down|<input|\/media\/|\/api\/|localStorage|indexedDB/);
    const nonce = html.match(/<script nonce="([0-9-]+)"/)[1];
    nonces.add(nonce);
    const policy = response.headers.get('content-security-policy');
    assert.ok(policy.includes(`script-src 'nonce-${nonce}'`));
    assert.ok(policy.includes("frame-ancestors 'none'"));
  }
  assert.equal(nonces.size, 2);
});
