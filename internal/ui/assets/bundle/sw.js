// Rex cockpit service worker, app shell cache only.
// The cache holds exactly the build-listed shell URLs, fetched at install. Nothing is ever
// written to it at runtime, so an API response, an SSE stream or an encoded spelling of an API
// path can never reach it. No push, no background sync. Versioned cache with cleanup on activate.
// The build sets CACHE to a version hashed from this source and every emitted shell file, and
// SHELL to that file list, so a new build installs a new cache and drops the old one. The
// development server keeps this short list.

const CACHE = 'cockpit-c6df068e83b5';
const SHELL = ["/","/apple-touch-icon.png","/assets/Geist-Variable-BNK-hTUD.woff2","/assets/index-611C8lEx.css","/assets/index-DKH4vw6o.js","/assets/jetbrains-mono-latin-ext-wght-normal-DBQx-q_a.woff2","/assets/jetbrains-mono-latin-wght-normal-B9CIFXIH.woff2","/favicon.svg","/icon-192.png","/icon-512.png","/icon.svg","/index.html","/manifest.webmanifest","/maskable-512.png","/theme.js"];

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
  );
});

self.addEventListener('fetch', (event) => {
  const request = event.request;
  if (request.method !== 'GET') return;
  const url = new URL(request.url);
  // Only an exact same-origin shell URL without a query is answered from the cache. Everything
  // else goes to the network untouched.
  if (url.origin !== self.location.origin || url.search !== '' || !SHELL.includes(url.pathname)) return;
  event.respondWith(
    caches.open(CACHE)
      .then((cache) => cache.match(url.pathname))
      .then((cached) => cached || fetch(request))
  );
});
