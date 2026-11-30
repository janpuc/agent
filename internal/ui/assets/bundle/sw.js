// Rex cockpit service worker, app shell cache only.
// The cache holds exactly the build-listed shell URLs, fetched at install. Nothing is ever
// written to it at runtime, so an API response, an SSE stream or an encoded spelling of an API
// path can never reach it. No push, no background sync. Versioned cache with cleanup on activate.
// The build sets CACHE to a version hashed from this source and every emitted shell file, and
// SHELL to that file list, so a new build installs a new cache and drops the old one. The
// development server keeps this short list.

const CACHE = 'cockpit-3dc060c2fbce';
const SHELL = ["/","/apple-touch-icon.png","/assets/Geist-Variable-BNK-hTUD.woff2","/assets/index-5n8io-m5.css","/assets/index-D49nmh_I.js","/assets/jetbrains-mono-latin-ext-wght-normal-DBQx-q_a.woff2","/assets/jetbrains-mono-latin-wght-normal-B9CIFXIH.woff2","/favicon.svg","/icon-192.png","/icon-512.png","/icon.svg","/index.html","/manifest.webmanifest","/maskable-512.png","/theme.js"];

self.addEventListener('install', (event) => {
  event.waitUntil(
    caches.open(CACHE).then((cache) =>
      Promise.allSettled(SHELL.map((url) =>
        cache.add(new Request(url, { credentials: 'omit', cache: 'reload' })).catch(() => {})))
    ).then(() => self.skipWaiting())
  );
});

// Activation deletes every other cache, whatever wrote it. An older worker cached responses at
// runtime, so its cache is never reused. If this cache somehow holds anything beyond the exact
// shell URLs, those entries are deleted too.
self.addEventListener('activate', (event) => {
  event.waitUntil(
    caches.keys()
      .then((keys) => Promise.all(keys.filter((k) => k !== CACHE).map((k) => caches.delete(k))))
      .then(() => caches.open(CACHE))
      .then((cache) => cache.keys().then((requests) => Promise.all(requests
        .filter((request) => {
          const url = new URL(request.url);
          return url.origin !== self.location.origin || url.search !== '' || !SHELL.includes(url.pathname);
        })
        .map((request) => cache.delete(request)))))
      .then(() => self.clients.claim())
      .then(() => self.clients.matchAll({ type: 'window' }))
      .then((clients) => clients.forEach((client) => client.postMessage({ type: 'cockpit-sw-active', shell: SHELL })))
  );
});

self.addEventListener('fetch', (event) => {
  const request = event.request;
  if (request.method !== 'GET') return;
  const url = new URL(request.url);
  // Only an exact same-origin shell URL without a query is handled here. Everything else
  // (including every API route, SSE stream and encoded path) goes to the network untouched.
  if (url.origin !== self.location.origin || url.search !== '' || !SHELL.includes(url.pathname)) return;
  // Navigations to / and /index.html go network-first with the precached shell as offline
  // fallback, so the first reload after a deploy immediately loads the new build without
  // writing anything to the cache at runtime.
  if (request.mode === 'navigate' || url.pathname === '/' || url.pathname === '/index.html') {
    event.respondWith(
      fetch(request, { cache: 'no-store' })
        .then((response) => {
          if (response && response.ok) return response;
          return caches.open(CACHE).then((cache) => cache.match(url.pathname, { ignoreVary: true })).then((cached) => cached || response);
        })
        .catch(() => caches.open(CACHE).then((cache) => cache.match(url.pathname, { ignoreVary: true })))
    );
    return;
  }
  event.respondWith(
    caches.open(CACHE)
      .then((cache) => cache.match(url.pathname, { ignoreVary: true }))
      .then((cached) => cached || fetch(request))
  );
});
