// Service worker of the app, served at /service-worker.js for the scope of the whole site
// and registered by app.js as /service-worker.js?v=<web.Version>, so a new version installs
// a new worker.
// It keeps the pages the user loads to show them read-only while the server is out of
// reach: pages come from the network, falling back to the last copy saved, static files
// from the cache. Posts always go to the network, failing offline.
// The server puts the paths of the static files before it as const assets, see ui.Register.
const version = new URL(location.href).searchParams.get('v');
const staticCache = 'static-' + version;
// pages outlive versions, an old page finds the static files by path, see staticFirst
const pagesCache = 'pages';

// the pages the nav links to, saved as the app opens so they show offline unvisited,
// and the page shown offline for a page not saved
const navPages = ['/', '/operations', '/accounts', '/plans', '/offline'];

// the static files are saved without ?v=, which pages add, see staticFirst. Unversioned
// paths may sit in the HTTP cache from the worker before, for as long as their max-age,
// so they are fetched past it, else the new version would save the old files.
self.addEventListener('install', e => {
  e.waitUntil(caches.open(staticCache)
    .then(c => c.addAll(assets.map(a => new Request(a, { cache: 'reload' }))))
    .then(() => self.skipWaiting()));
});

self.addEventListener('activate', e => {
  e.waitUntil(caches.keys()
    .then(keys => Promise.all(keys.filter(k => k.startsWith('static-') && k !== staticCache).map(k => caches.delete(k))))
    .then(() => self.clients.claim()));
});

self.addEventListener('fetch', e => {
  const req = e.request;
  const url = new URL(req.url);
  if (url.origin !== location.origin) return;
  // the pages of the user signed out stay on no device
  if (req.method === 'POST' && url.pathname === '/logout') {
    e.respondWith(fetch(req).finally(() => caches.delete(pagesCache)));
    return;
  }
  if (req.method !== 'GET') return;
  if (url.pathname.startsWith('/static/')) {
    e.respondWith(staticFirst(req));
    return;
  }
  // settings hold keys and sessions, not worth keeping
  if (url.pathname.startsWith('/settings')) return;
  e.respondWith(networkFirst(req));
  if (req.mode === 'navigate') e.waitUntil(warm(url.pathname));
});

async function staticFirst(req) {
  const hit = await caches.match(req) ?? await caches.match(req, { ignoreSearch: true });
  if (hit) return hit;
  const res = await fetch(req);
  if (res.ok) {
    const c = await caches.open(staticCache);
    await c.put(req, res.clone());
  }
  return res;
}

// pageKey is the key a page is saved under. A boosted link gets the whole page, as a
// load in full does, but other htmx requests get fragments at the URLs of pages, such
// as the next rows of operations, so those are kept apart.
function pageKey(req) {
  if (req.headers.get('HX-Request') !== 'true' || req.headers.get('HX-Boosted') === 'true') return req.url;
  const url = new URL(req.url);
  url.searchParams.set('__hx', '1');
  return url.href;
}

async function networkFirst(req) {
  const key = pageKey(req);
  try {
    const res = await fetch(req);
    // a redirect, to sign in, or an error is not the page
    if (res.ok && !res.redirected && res.headers.get('Content-Type')?.startsWith('text/html')) {
      const c = await caches.open(pagesCache);
      await c.put(key, res.clone());
    }
    return res;
  } catch (err) {
    const hit = await caches.match(key, { cacheName: pagesCache });
    if (hit) return offline(hit, req.mode === 'navigate');
    // it says itself it is offline, so it is not marked
    const page = req.mode === 'navigate' && await caches.match('/offline', { cacheName: pagesCache });
    if (page) return page;
    throw err;
  }
}

// offline marks a saved page for app.js to tell the user it is not live: a page loaded
// in full on its <html>, a response to htmx, which swaps only main, in a header.
async function offline(res, full) {
  const headers = new Headers(res.headers);
  headers.set('X-Offline', '1');
  let body = res.body;
  if (full) body = (await res.text()).replace('<html', '<html data-offline');
  return new Response(body, { status: res.status, headers });
}

// warm saves the nav pages besides the one being opened, at most once in a while, as
// the app opens or is reloaded.
let warmed = 0;
async function warm(opened) {
  if (Date.now() - warmed < 10 * 60 * 1000) return;
  warmed = Date.now();
  await Promise.all(navPages.filter(p => p !== opened).map(p => networkFirst(new Request(p)).catch(() => {})));
}
