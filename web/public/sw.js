// Offline shell: keeps the SPA and broadcast fonts working through venue Wi-Fi blips.
// API calls are never cached here; IndexedDB outbox owns NSO taps and public snapshots use CDN caching.
const CACHE = 'jamline-shell-v2';
const PRECACHE = ['/', '/index.html', '/manifest.webmanifest', '/icon.svg'];
const FONT_ORIGINS = new Set(['https://fonts.googleapis.com', 'https://fonts.gstatic.com']);

self.addEventListener('install', (event) => {
  event.waitUntil(caches.open(CACHE).then((c) => c.addAll(PRECACHE)).then(() => self.skipWaiting()));
});

self.addEventListener('activate', (event) => {
  event.waitUntil(
    caches.keys().then((keys) => Promise.all(keys.filter((k) => k !== CACHE).map((k) => caches.delete(k)))).then(() => self.clients.claim()),
  );
});

self.addEventListener('fetch', (event) => {
  if (event.request.method !== 'GET') return;
  const url = new URL(event.request.url);

  if (FONT_ORIGINS.has(url.origin)) {
    event.respondWith(
      caches.match(event.request).then(
        (hit) =>
          hit ||
          fetch(event.request).then((res) => {
            if (res.ok || res.type === 'opaque') {
              const copy = res.clone();
              void caches.open(CACHE).then((c) => c.put(event.request, copy)).catch(() => {});
            }
            return res;
          }),
      ),
    );
    return;
  }

  if (url.origin !== self.location.origin || url.pathname.startsWith('/api/') || url.pathname.startsWith('/_local/')) {
    return;
  }
  if (event.request.mode === 'navigate') {
    event.respondWith(fetch(event.request).catch(() => caches.match('/index.html')));
    return;
  }
  event.respondWith(
    caches.match(event.request).then(
      (hit) =>
        hit ||
        fetch(event.request).then((res) => {
          if (res.ok && (url.pathname.startsWith('/assets/') || PRECACHE.includes(url.pathname))) {
            const copy = res.clone();
            void caches.open(CACHE).then((c) => c.put(event.request, copy)).catch(() => {});
          }
          return res;
        }),
    ),
  );
});
