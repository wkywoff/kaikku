const CACHE = 'kaikku-shell-__BUILD__';

self.addEventListener('install', () => self.skipWaiting());

self.addEventListener('activate', (event) => {
  event.waitUntil(
    caches
      .keys()
      .then((names) => Promise.all(names.filter((n) => n !== CACHE).map((n) => caches.delete(n))))
      .then(() => self.clients.claim()),
  );
});

self.addEventListener('fetch', (event) => {
  const req = event.request;
  if (req.method !== 'GET') return;
  const url = new URL(req.url);
  if (url.origin !== self.location.origin) return;

  if (req.mode === 'navigate') {
    event.respondWith(openPage(req));
    return;
  }

  if (url.pathname.startsWith('/assets/')) {
    event.respondWith(
      caches.match(req).then(
        (hit) =>
          hit ||
          fetch(req).then((res) => {
            if (res.ok) {
              const copy = res.clone();
              caches.open(CACHE).then((c) => c.put(req, copy));
            }
            return res;
          }),
      ),
    );
  }
});

const isPage = (res) => res.ok && (res.headers.get('Content-Type') || '').startsWith('text/html');

async function openPage(req) {
  const res = await fetch(req).catch(() => Response.error());
  if (isPage(res)) {
    const copy = res.clone();
    caches.open(CACHE).then((c) => c.put('/', copy));
  }
  const unavailable = res.type === 'error' || res.status >= 500;
  return (unavailable && (await caches.match('/'))) || res;
}
