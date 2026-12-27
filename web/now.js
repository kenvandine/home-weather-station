import { h } from './dom.js';
import { fmt, num, unit, delta, compass } from './units.js';
import * as time from './time.js';
import { spark, sky, dial } from './chart.js';
import { api, label, state } from './app.js';

const BREEZE = [[0.5, 'Calm'], [1.6, 'Light air'], [3.4, 'Light breeze'], [5.5, 'Gentle breeze'], [8, 'Moderate breeze'], [10.8, 'Fresh breeze'], [13.9, 'Strong breeze'], [17.2, 'Near gale'], [20.8, 'Gale'], [24.5, 'Strong gale'], [28.5, 'Storm'], [Infinity, 'Violent storm']];
const FROM = { N: 'north', NE: 'northeast', E: 'east', SE: 'southeast', S: 'south', SW: 'southwest', W: 'west', NW: 'northwest' };
const breeze = (v) => BREEZE.find(([m]) => v < m)[1];
const from8 = (d) => FROM[['N', 'NE', 'E', 'SE', 'S', 'SW', 'W', 'NW'][Math.round(d / 45) % 8]];
const uvWord = (v) => (v < 3 ? 'low' : v < 6 ? 'moderate' : v < 8 ? 'high' : v < 11 ? 'very high' : 'extreme');

export const link = (key, q = '') => `#/chart/${key}${q}`;

function trend(change) {
  if (change === undefined) return null;
  const a = Math.abs(change);
  if (a < 0.7) return 'steady';
  return `${change > 0 ? 'rising' : 'falling'}${a > 3 ? ' fast' : ''}`;
}

const rows = (list) => h('ul', { class: 'rows' }, list.filter(Boolean).map(([k, v, key]) => h('li', {},
  key ? h('a', { href: link(key) }, h('span', { class: 'k' }, k), h('span', { class: 'v' }, v)) : h('span', { class: 'row' }, h('span', { class: 'k' }, k), h('span', { class: 'v' }, v)))));

function feature(key, kind, v) {
  const [u] = unit(kind);
  const tight = u === '%' || u.startsWith('°');
  return h('a', { class: 'feature', href: link(key), 'aria-label': `${label(key)}, ${fmt(kind, v)}. Open chart` }, num(kind, v), tight ? h('span', { class: 'unit', style: { 'margin-left': '.05em' } }, u) : h('span', { class: 'unit' }, u));
}

const FAMILIES = [
  ['th', ['temp', 'humidity']], ['probe', ['temp']], ['soil', ['moisture', 'temp', 'ec']], ['leaf', ['wetness']],
  ['leak', ['status']], ['pm25', ['now']], ['depth', ['depth', 'air']],
];
const HEADINGS = { th: 'Temperature & humidity', probe: 'Temperature probes', soil: 'Soil', leaf: 'Leaf wetness', leak: 'Water leaks', pm25: 'PM2.5', depth: 'Liquid level' };
const KINDS = { temp: 'temp', humidity: 'percent', moisture: 'percent', wetness: 'percent', ec: 'ec', now: 'pm', depth: 'depth', air: 'depth' };

export function now(main) {
  let sum = {};
  let loaded = 0;
  let closed = false;

  async function load() {
    const v = state.live?.values || {};
    const g = state.live?.rainGauge || 'rain';
    const want = ['temp.outdoor', 'humidity.outdoor', 'pressure.rel', 'solar', 'wind.speed', 'wind.gust', 'temp.indoor', `${g}.amount`]
      .filter((k) => k.endsWith('.amount') || k in v);
    try { sum = await api(`summary?key=${want.join(',')}`); loaded = Date.now(); } catch (e) { console.warn(e); }
    if (!closed) draw();
  }

  function draw() {
    const live = state.live;
    if (!live) { main.replaceChildren(h('div', { class: 'empty' }, 'Waiting for the server.')); return; }
    const v = live.values;
    const has = (k) => v[k] !== undefined;
    if (!Object.keys(v).length) {
      main.replaceChildren(h('div', { class: 'panel' }, h('div', { class: 'empty' }, live.configured ? 'No readings yet. They appear here as soon as the gateway answers.' : 'Readings appear here once a gateway is set. Past readings stay available under Charts and History.')));
      return;
    }
    const g = live.rainGauge;
    const day = (k) => sum[k]?.day || [];
    const today = (k) => sum[k]?.today;
    const press = trend(sum['pressure.rel']?.change);
    const raining = v[`${g}.raining`] || v[`${g}.rate`] > 0;

    const say = [];
    if (raining) say.push(`Raining at ${fmt('rainrate', v[`${g}.rate`])}, ${fmt('rain', v[`${g}.day`])} so far today.`);
    else if (has(`${g}.day`)) say.push(v[`${g}.day`] > 0 ? `${fmt('rain', v[`${g}.day`])} of rain today.` : 'No rain today.');
    if (has('wind.speed')) say.push(v['wind.speed'] < 0.5 || !has('wind.dir') ? `${breeze(v['wind.speed'])}.` : `${breeze(v['wind.speed'])} from the ${from8(v['wind.dir'])}.`);
    if (press && press !== 'steady') say.push(`Pressure ${press}.`);

    const t = today('temp.outdoor');
    const parts = [];
    if (has('temp.outdoor')) {
      const [u] = unit('temp');
      parts.push(h('section', { class: 'hero', 'aria-label': 'Outdoors now' },
        h('a', { class: 'big', href: link('temp.outdoor', '?r=24h'), 'aria-label': `Outdoor temperature ${fmt('temp', v['temp.outdoor'])}. Open chart` }, num('temp', v['temp.outdoor']), h('sup', {}, u)),
        h('div', {}, h('p', { class: 'say' }, say.join(' ')),
          h('div', { class: 'facts' },
            has('feels_like') && h('a', { href: link('feels_like', '?r=24h') }, 'Feels like ', h('b', {}, fmt('temp', v.feels_like))),
            t && h('span', {}, 'High ', h('b', {}, fmt('temp', t.max)), ` at ${time.clock(t.maxAt)}`),
            t && h('span', {}, 'Low ', h('b', {}, fmt('temp', t.min)), ` at ${time.clock(t.minAt)}`)))));
      if (day('temp.outdoor').length > 1) {
        const strip = h('a', { class: 'sky', href: link('temp.outdoor', '?r=24h'), 'aria-label': 'Temperature, daylight and rain over the last 24 hours. Open chart' });
        parts.push(strip);
        sky(strip, { temp: day('temp.outdoor'), solar: day('solar'), rain: day(`${g}.amount`) });
      }
    }

    const tiles = [];
    const tile = (title, cls, ...kids) => tiles.push(h('section', { class: `tile ${cls}` }, h('h2', {}, title), ...kids));
    const line = (key, opts) => {
      const p = day(key);
      if (p.length < 2) return null;
      const el = h('div', { class: 'spark' });
      spark(el, p, opts);
      return el;
    };

    if (has('wind.speed')) {
      tile('Wind', '', h('div', { class: 'windbox' }, dial(v['wind.dir'], 'var(--wind)'), h('div', {}, feature('wind.speed', 'speed', v['wind.speed']),
        h('p', { class: 'quiet' }, has('wind.dir') ? `from ${compass(v['wind.dir'])}, ${num('direction', v['wind.dir'])}°` : ''))),
      rows([has('wind.gust') && ['Gust', fmt('speed', v['wind.gust']), 'wind.gust'], has('wind.day_max') && ['Strongest today', fmt('speed', v['wind.day_max']), 'wind.gust'], has('wind.dir_avg') && ['Direction, 10 min', fmt('direction', v['wind.dir_avg']), 'wind.dir']]));
    }
    if (has(`${g}.day`)) {
      tile('Rain today', '', feature(`${g}.amount`, 'rain', v[`${g}.day`]),
        rows([['Rate', fmt('rainrate', v[`${g}.rate`]), `${g}.rate`], has(`${g}.month`) && ['This month', fmt('rain', v[`${g}.month`]), `${g}.month`], has(`${g}.year`) && ['This year', fmt('rain', v[`${g}.year`]), `${g}.year`]]),
        line(`${g}.amount`, { color: 'var(--rain)', kind: 'rain', bars: true }));
    }
    if (has('pressure.rel')) {
      const c = sum['pressure.rel']?.change;
      tile('Pressure', '', feature('pressure.rel', 'pressure', v['pressure.rel']),
        rows([press && ['Last 3 hours', `${press[0].toUpperCase()}${press.slice(1)}, ${delta('pressure', c)}`, 'pressure.rel'], has('pressure.abs') && ['Absolute', fmt('pressure', v['pressure.abs']), 'pressure.abs']]),
        line('pressure.rel', { color: 'var(--press)', kind: 'pressure' }));
    }
    if (has('humidity.outdoor')) {
      tile('Humidity', '', feature('humidity.outdoor', 'percent', v['humidity.outdoor']),
        rows([has('dewpoint') && ['Dew point', fmt('temp', v.dewpoint), 'dewpoint'], has('vpd') && ['Vapor pressure deficit', fmt('vpd', v.vpd), 'vpd']]),
        line('humidity.outdoor', { color: 'var(--hum)', kind: 'percent' }));
    }
    if (has('solar')) {
      tile('Sun', '', feature('solar', 'irradiance', v.solar),
        rows([has('uv.index') && ['UV index', `${num('index', v['uv.index'])}, ${uvWord(v['uv.index'])}`, 'uv.index'], today('solar') && ['Peak today', fmt('irradiance', today('solar').max), 'solar']]),
        line('solar', { color: 'var(--sun)', kind: 'irradiance', zero: true }));
    }
    if (has('temp.indoor')) {
      tile('Indoors', '', feature('temp.indoor', 'temp', v['temp.indoor']),
        rows([has('humidity.indoor') && ['Humidity', fmt('percent', v['humidity.indoor']), 'humidity.indoor'], has('co2.indoor') && ['CO₂', fmt('ppm', v['co2.indoor']), 'co2.indoor']]),
        line('temp.indoor', { color: 'var(--temp)', kind: 'temp' }));
    }
    const half = has('lightning.count') && has('air.co2') ? 'half' : 'sensors';
    if (has('lightning.count')) {
      const at = live.lastStrike && new Date(live.lastStrike);
      tile('Lightning', half, rows([['Strikes today', num('count', v['lightning.count']), 'lightning.strikes'],
        has('lightning.distance') && ['Last strike', `${fmt('distance', v['lightning.distance'])} away${at && !Number.isNaN(+at) ? `, ${at.toLocaleDateString(undefined, { month: 'short', day: 'numeric' })} at ${at.toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' })}` : ''}`, 'lightning.distance']]));
    }
    if (has('air.co2')) {
      tile('Air quality', half, rows([['CO₂', fmt('ppm', v['air.co2']), 'air.co2'], ...['pm25', 'pm10'].map((p) => has(`air.${p}`) && [label(`air.${p}`), `${fmt('pm', v[`air.${p}`])}${has(`air.${p}_aqi`) ? `, AQI ${num('aqi', v[`air.${p}_aqi`])}` : ''}`, `air.${p}`])]));
    }

    const cols = [];
    for (const [fam, whats] of FAMILIES) {
      const chans = [...new Set(Object.keys(v).map((k) => k.match(new RegExp(`^${fam}\\.ch(\\d+)\\.`))?.[1]).filter(Boolean))].map(Number).sort((a, b) => a - b);
      if (!chans.length) continue;
      cols.push(h('div', {}, h('h3', {}, HEADINGS[fam]), h('ul', { class: 'rows' }, chans.map((n) => {
        const id = `${fam}.ch${n}`;
        const have = whats.filter((w) => has(`${id}.${w}`));
        const text = have.map((w) => (w === 'status' ? (v[`${id}.status`] ? h('span', { class: 'flag low' }, 'Leaking') : 'Dry') : fmt(KINDS[w], v[`${id}.${w}`])));
        return have.length ? h('li', {}, h('a', { href: link(`${id}.${have[0]}`) }, h('span', { class: 'k' }, live.names[id] || `Channel ${n}`), h('span', { class: 'v' }, text.flatMap((x, i) => (i ? [' · ', x] : [x]))))) : null;
      }))));
    }
    if (cols.length) tile('Other sensors', 'sensors', h('div', { class: 'cols' }, cols));

    const focus = document.activeElement?.getAttribute?.('href');
    main.replaceChildren(h('h1', { class: 'hidden' }, 'Current conditions'), ...parts, h('div', { class: 'tiles' }, tiles));
    if (focus && document.activeElement === document.body) main.querySelector(`a[href="${CSS.escape(focus)}"]`)?.focus({ preventScroll: true });
  }

  draw();
  load();
  let seen = state.live?.ts;
  return {
    update() {
      if (state.live.ts === seen && loaded) return;
      seen = state.live.ts;
      if (Date.now() - loaded > 60000) load(); else draw();
    },
    close() { closed = true; },
  };
}
