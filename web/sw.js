// Lets the installed app open when its server is out of reach. Pages come from
// the network when it answers and from the last copy when it does not. Weather
// readings are never kept here.
const CACHE = 'app';
const FILES = [
  './', 'style.css', 'theme.js', 'app.js', 'chart.js', 'charts.js', 'dom.js', 'history.js', 'now.js', 'station.js',
  'time.js', 'units.js', 'icon.svg', 'barlow-400.woff2', 'barlow-500.woff2', 'barlow-600.woff2',
];
const PATIENCE = 2500; // an address off the tailnet can hang rather than fail

self.addEventListener('install', (e) => {
  self.skipWaiting();
  e.waitUntil(caches.open(CACHE).then((c) => c.addAll(FILES)));
});

self.addEventListener('activate', (e) => e.waitUntil(self.clients.claim()));

const known = new Set(FILES.map((f) => new URL(f, self.registration.scope).href));

self.addEventListener('fetch', (e) => {
  const url = e.request.url.split(/[?#]/)[0];
  if (e.request.method === 'GET' && known.has(url)) e.respondWith(serve(e, url));
});

let slowUntil = 0; // after one slow answer, do not wait again for each file

async function serve(e, url) {
  const cache = await caches.open(CACHE);
  const network = fetch(e.request).then(async (r) => {
    slowUntil = 0;
    if (r.ok) await cache.put(url, r.clone());
    return r;
  });
  e.waitUntil(network.catch(() => {}));
  const saved = await cache.match(url);
  if (!saved) return network;
  const late = new Promise((done) => {
    const wait = Date.now() < slowUntil ? 0 : PATIENCE;
    const timer = setTimeout(() => { slowUntil = Date.now() + 30000; done(saved); }, wait);
    network.catch(() => {}).then(() => clearTimeout(timer));
  });
  const answer = network.then((r) => (r.ok ? r : saved), () => saved);
  return Promise.race([answer, late]);
}
