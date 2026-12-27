'use strict';
// No CacheStorage, IndexedDB, request logging or background sync. The only
// offline content ships in this worker; it has no account or site-specific data.
self.addEventListener('install', event => event.waitUntil(self.skipWaiting()));
self.addEventListener('activate', event => event.waitUntil(self.clients.claim()));
self.addEventListener('fetch', event => {
  const request = event.request;
  if (request.method !== 'GET' || request.mode !== 'navigate') return;
  const url = new URL(request.url);
  if (url.origin !== self.location.origin || url.pathname !== '/') return;
  // Preserve all HTTP responses, including authentication and server errors.
  event.respondWith(fetch(request).catch(offlinePage));
});

function offlinePage() {
  const nonce = crypto.getRandomValues(new Uint32Array(5)).join('-');
  const html = `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1"><meta name="theme-color" content="#087660">
<title>连接中断 · Prompt.</title><style>
*{box-sizing:border-box}body{margin:0;background:#f4f8f7;color:#142b2c;font:15px/1.7 system-ui,sans-serif;min-height:100vh;min-height:100dvh;display:grid;place-items:center}
main{padding:28px;text-align:center;width:min(100%,430px)}svg{width:74px;display:block;margin:0 auto 28px}h1{font-size:25px;letter-spacing:-.02em;margin:0}p{color:#536967;margin:10px auto 26px;max-width:20em}
a{display:inline-block;font-weight:600;text-decoration:none;color:white;background:#087660;min-width:162px;padding:11px 24px;border-radius:12px}a:focus-visible{outline:3px solid #21aa8e;outline-offset:4px}
@media(prefers-color-scheme:dark){body{color:#edf7f5;background:#121a1b}p{color:#a2b4b0}a{color:#082e25;background:#63d5b5}}
</style></head><body><main><svg viewBox="0 0 72 72" aria-hidden="true"><rect width="72" height="72" rx="20" fill="#087660"/><path fill="#a0edce" d="M12 42 36 54 60 42v8L36 62 12 50Z"/><path fill="#dcfaec" d="M12 30 36 42 60 30v8L36 50 12 38Z"/><path fill="white" d="M36 10 62 23 36 36 10 23Z"/></svg>
<h1>暂时无法连接作品库</h1><p>离线时不显示作品和提示词。网络恢复后，将重新验证你的登录状态。</p><a href="/" id="offlineRetry">重新连接</a></main>
<script nonce="${nonce}">window.addEventListener('online',()=>setTimeout(()=>{if(navigator.onLine)location.replace('/')},600))</script></body></html>`;
  return new Response(html, {headers: {
    'Content-Type':'text/html; charset=utf-8', 'Cache-Control':'private, no-store',
    'Content-Security-Policy':`default-src 'none'; style-src 'unsafe-inline'; script-src 'nonce-${nonce}'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'`,
    'Referrer-Policy':'no-referrer', 'X-Content-Type-Options':'nosniff', 'X-Frame-Options':'DENY'
  }});
}
