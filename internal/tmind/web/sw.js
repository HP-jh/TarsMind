/* TarsMind 离线壳：仅缓存静态外壳，不拦截 /api 与文件保存请求。 */
const CACHE = 'tarsmind-shell-v7';
const SHELL = ['/', '/app.css', '/app.js', '/manifest.webmanifest', '/org.html', '/org.css', '/org.js', '/agent.html', '/agent.css', '/agent.js', '/theme.js', '/editor.css', '/editor.js'];
self.addEventListener('install', e => { e.waitUntil(caches.open(CACHE).then(c => c.addAll(SHELL)).then(() => self.skipWaiting())); });
self.addEventListener('activate', e => { e.waitUntil(self.clients.claim()); });
self.addEventListener('fetch', e => {
  const url = new URL(e.request.url);
  if (e.request.method !== 'GET' || url.pathname.startsWith('/api/')) return;
  e.respondWith(fetch(e.request).catch(() => caches.match(e.request)));
});
