// Offline shell: keeps the SPA and broadcast fonts working through venue Wi-Fi blips.
// API calls are never cached here; IndexedDB outbox owns NSO taps and public snapshots use CDN caching.
const CACHE = 'jamline-shell-v6';
// The homepage is cached as / only (index.html is deliberately absent): CloudFront 301s it to '/', and browsers refuse to serve a redirected response to a navigation.
const PRECACHE_ASSETS = /*__PRECACHE_ASSETS__*/ [];
const PRECACHE = ['/', '/app.html', '/manifest.webmanifest', '/icon.svg', ...PRECACHE_ASSETS];
const FONT_ORIGINS = new Set(['https://fonts.googleapis.com', 'https://fonts.gstatic.com']);
const SHELL_TIMEOUT_MS = 3000;

self.addEventListener('install', (event) => {
  event.waitUntil(caches.open(CACHE).then((c) => c.addAll(PRECACHE)).then(() => self.skipWaiting()));
});

self.addEventListener('activate', (event) => {
  event.waitUntil(
    caches.keys().then((keys) => Promise.all(keys.filter((k) => k !== CACHE).map((k) => caches.delete(k)))).then(() => self.clients.claim()),
  );
});

async function cacheFirstFont(request) {
  const hit = await caches.match(request);
  if (hit) return hit;
  const res = await fetch(request);
  if (res.ok || res.type === 'opaque') {
    const cache = await caches.open(CACHE);
    await cache.put(request, res.clone()).catch(() => {});
  }
  return res;
}

async function cacheFirstAsset(request, url) {
  const hit = await caches.match(request);
  if (hit) return hit;
  const res = await fetch(request);
  if (res.ok && (url.pathname.startsWith('/assets/') || PRECACHE.includes(url.pathname))) {
    const cache = await caches.open(CACHE);
    await cache.put(request, res.clone()).catch(() => {});
  }
  return res;
}

function shellSignal(ms) {
  if (typeof AbortSignal !== 'undefined' && typeof AbortSignal.timeout === 'function') {
    return { signal: AbortSignal.timeout(ms), clear: () => {} };
  }
  // Safari 15.4 / Chromium 100 lack AbortSignal.timeout; fall back to AbortController.
  const ac = new AbortController();
  const id = setTimeout(ac.abort.bind(ac), ms);
  return { signal: ac.signal, clear: () => clearTimeout(id) };
}

async function refreshShell(request, url) {
  // Venue Wi-Fi often holds sockets open when upstream dies; abort quickly so navigations fall back to cache.
  const { signal, clear } = shellSignal(SHELL_TIMEOUT_MS);
  try {
    const response = await fetch(request, { signal });
    const contentType = response.headers.get('Content-Type') ?? '';
    if (response.status === 200 && response.type === 'basic' && !response.redirected && /^text\/html\b/i.test(contentType)) {
      // Help pages and gateway HTML must never replace the offline app shell.
      if ((await response.clone().text()).includes('<div id="app"')) {
        await caches.open(CACHE)
          .then((cache) => cache.put(url.pathname === '/' ? '/' : '/app.html', response.clone()))
          .catch(() => {});
      }
    }
    return response;
  } finally {
    clear();
  }
}

self.addEventListener('fetch', (event) => {
  if (event.request.method !== 'GET') return;
  const url = new URL(event.request.url);

  if (FONT_ORIGINS.has(url.origin)) {
    event.respondWith(cacheFirstFont(event.request));
    return;
  }

  if (url.origin !== self.location.origin || url.pathname.startsWith('/api/') || url.pathname.startsWith('/_local/')) {
    return;
  }
  if (event.request.mode === 'navigate') {
    event.respondWith(refreshShell(event.request, url).catch(() => caches.match(url.pathname === '/' ? '/' : '/app.html')));
    return;
  }
  event.respondWith(cacheFirstAsset(event.request, url));
});
