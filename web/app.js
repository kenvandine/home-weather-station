import { h, hideTip } from './dom.js';
import * as units from './units.js';
import * as time from './time.js';
import { now } from './now.js';
import { charts } from './charts.js';
import { history } from './history.js';
import { station } from './station.js';

const main = document.getElementById('main');
const views = { '': now, chart: charts, history, station };
const names = { '': 'now' };

export const state = { live: null, metrics: [] };
let shown = '';
let routed = false;
let current = {};
let failures = 0;

function recall(k) { try { return localStorage.getItem(k) || ''; } catch { return ''; } }
function remember(k, v) { try { localStorage.setItem(k, v); } catch { /* storage is off */ } }

export async function api(path, options) {
  const r = await fetch(`api/${path}`, options);
  if (!r.ok) throw new Error((await r.text()).trim() || `HTTP ${r.status}`);
  return r.json();
}

// label names a metric, using the name the owner gave its sensor.
export function label(key) {
  const m = key.match(/^([a-z0-9]+\.ch\d+)\.(\w+)$/);
  const own = m && state.live?.names[m[1]];
  if (own) {
    const what = { temp: 'temperature', humidity: 'humidity', moisture: 'moisture', wetness: 'wetness', status: 'leak', now: 'PM2.5', ec: 'conductivity', depth: 'depth', air: 'air gap' }[m[2]];
    return `${own} ${what || m[2].replaceAll('_', ' ')}`;
  }
  return state.metrics.find((x) => x.key === key)?.label || key;
}

function ago(sec) {
  if (sec < 5) return 'just now';
  if (sec < 90) return `${Math.round(sec)} s ago`;
  if (sec < 5400) return `${Math.round(sec / 60)} min ago`;
  return time.moment(Date.now() / 1000 - sec);
}

function status() {
  const el = document.getElementById('status');
  const l = state.live;
  let on = 'off'; let text = 'Connecting';
  if (failures > 1 || (failures && !l)) text = 'Lost touch with this app’s server';
  else if (l && !l.configured) text = 'No gateway set';
  else if (l?.online) { on = 'on'; text = `Updated ${ago(l.now - l.ts)}`; } else if (l?.error) text = l.ts ? `Gateway quiet since ${ago(l.now - l.ts)}` : 'Gateway not answering';
  el.dataset.state = on;
  if (el.textContent !== text) el.textContent = text;
}

let noticed = '';
function notice() {
  const l = state.live; const out = [];
  if (!l && failures) {
    out.push(h('div', { class: 'banner' }, h('p', {}, h('b', {}, 'Can’t reach your weather station. ')),
      h('p', {}, 'Check that this device is on your home network or tailnet. The page fills in once it connects.')));
  } else if (l && !l.configured) {
    out.push(h('div', { class: 'banner' }, h('p', {}, h('b', {}, 'Tell the app where your weather gateway is. ')),
      h('p', {}, 'Find its IP address in the WS View Plus app or your router, then run: ', h('code', {}, 'sudo snap set home-weather-station gateway=192.168.1.50'))));
  } else if (l?.error) {
    out.push(h('div', { class: 'banner' }, h('p', {}, h('b', {}, 'The gateway is not answering. '), l.ts ? `These are the readings from ${time.moment(l.ts)}. ` : '', 'The app keeps trying, and fills the gap from the gateway’s SD card when it returns.'),
      h('p', { class: 'quiet' }, l.error)));
  }
  if (l?.import.running) out.push(h('div', { class: 'banner', style: { 'border-left-color': 'var(--rain)' } }, `Copying past readings from the gateway’s SD card: file ${l.import.done + 1} of ${l.import.total}.`));
  const key = out.map((e) => e.textContent).join();
  if (key !== noticed) { noticed = key; document.getElementById('notice').replaceChildren(...out); }
}

async function poll() {
  try {
    const was = state.live;
    state.live = await api('live', { signal: AbortSignal.timeout(8000) });
    failures = 0;
    time.setZone(state.live.timezone);
    units.choose(units.choice, gatewayUnits());
    document.getElementById('name').textContent = state.live.name;
    const finished = was?.import.running && !state.live.import.running;
    if (!state.metrics.length || finished || Date.now() - metricsAt > 300000) await loadMetrics();
    if (finished || (!was && routed)) route();
    else current.update?.();
  } catch (e) {
    failures++;
    console.warn(e);
  }
  status();
  notice();
}

let metricsAt = 0;
async function loadMetrics() {
  state.metrics = await api('metrics');
  metricsAt = Date.now();
}

const gatewayUnits = () => {
  const u = state.live?.units;
  return u && { temp: u.temp, pressure: u.pressure, wind: u.wind, rain: u.rain };
};

export function route() {
  const [path, query = ''] = location.hash.replace(/^#\/?/, '').split('?');
  const [name, ...rest] = path.split('/');
  const view = views[name] || now;
  hideTip();
  current.close?.();
  const page = `${name}/${name === 'chart' ? '' : rest.join('/')}`;
  document.querySelectorAll('[data-nav]').forEach((a) => {
    if (a.dataset.nav === (names[name] || name)) a.setAttribute('aria-current', 'page'); else a.removeAttribute('aria-current');
  });
  routed = true;
  current = (state.live && view(main, rest.join('/'), new URLSearchParams(query))) || {};
  const title = state.live?.name || 'Home weather';
  document.title = current.title ? `${current.title} · ${title}` : title;
  if (shown && page !== shown) { scrollTo(0, 0); main.focus({ preventScroll: true }); }
  shown = page;
}

const u = document.getElementById('units');
u.value = recall('units') || 'gateway';
units.choose(u.value);
u.addEventListener('change', () => { remember('units', u.value); units.choose(u.value, gatewayUnits()); route(); });
const t = document.getElementById('theme');
t.value = recall('theme');
t.addEventListener('change', () => {
  remember('theme', t.value);
  globalThis.showTheme(t.value);
});

addEventListener('hashchange', route);
await poll();
route();
status();
setInterval(() => { if (!document.hidden) poll(); }, 10000);
document.addEventListener('visibilitychange', () => { if (!document.hidden) poll(); });

// Browsers offer this only over HTTPS or on localhost.
navigator.serviceWorker?.register('sw.js').catch((e) => console.warn('not available offline:', e));
