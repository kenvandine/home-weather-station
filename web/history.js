import { h } from './dom.js';
import { fmt, num, unit, compass } from './units.js';
import * as time from './time.js';
import { api, state } from './app.js';

// The history table: a month of days, a year of weeks, or everything by month.
const MODES = [['day', 'Days'], ['week', 'Weeks'], ['month', 'Months']];

export function history(main, arg) {
  const [mode, when] = arg.split('/');
  const res = MODES.some(([m]) => m === mode) ? mode : 'day';
  const now = Date.now() / 1000;
  const first = Math.min(...state.metrics.map((m) => m.first), now);
  const p = time.parts(now);
  let [y, m] = (when || '').split('-').map(Number);
  y ||= p.y; m ||= p.m;
  let from; let to; let title; let prev; let next;
  if (res === 'day') {
    from = time.at(y, m, 1); to = time.at(y, m + 1, 1); title = time.monthName(from);
    prev = time.iso(time.at(y, m - 1, 1)).slice(0, 7); next = time.iso(to).slice(0, 7);
  } else if (res === 'week') {
    from = time.at(y, 1, 1); to = time.at(y + 1, 1, 1); title = String(y); prev = y - 1; next = y + 1;
  } else {
    from = first; to = now; title = 'Every month';
  }

  const g = state.live?.rainGauge || 'rain';
  const known = new Set(state.metrics.map((x) => x.key));
  const amount = [`${g}.amount`, 'piezo.amount', 'rain.amount'].find((k) => known.has(k));
  const keys = ['temp.outdoor', 'humidity.outdoor', amount, 'wind.speed', 'wind.gust', 'wind.dir', 'pressure.rel', 'solar'].filter((k) => k && known.has(k));
  const body = h('div', { class: 'scroll' }, h('p', { class: 'quiet' }, 'Loading'));
  main.replaceChildren(
    h('div', { class: 'head' }, h('div', {}, h('h1', {}, title), h('p', { class: 'quiet' }, first < now - 60 ? `Records begin ${time.dateName(first)}` : 'No records yet')),
      h('div', { class: 'seg', role: 'group', 'aria-label': 'Group by' }, MODES.map(([k, name]) => h('button', { type: 'button', 'aria-pressed': String(k === res), onclick: () => { location.hash = `#/history/${k}`; } }, name))),
      prev !== undefined && h('span', { class: 'dates' },
        h('button', { class: 'btn', type: 'button', disabled: from <= first, onclick: () => { location.hash = `#/history/${res}/${prev}`; } }, '← Earlier'),
        h('button', { class: 'btn', type: 'button', disabled: to > now, onclick: () => { location.hash = `#/history/${res}/${next}`; } }, 'Later →'))),
    h('section', { class: 'panel hist' }, body));
  if (!keys.length) { body.replaceChildren(h('div', { class: 'empty' }, 'Days appear here once readings are recorded.')); return { title: 'History' }; }

  let closed = false;
  api(`series?${new URLSearchParams({ key: keys.join(','), from: Math.floor(from), to: Math.floor(Math.min(to, now)), res })}`).then((d) => {
    if (closed) return;
    const col = Object.fromEntries(d.series.map((x) => [x.key, new Map(x.points.map((q) => [q.t, q]))]));
    const times = [...new Set(d.series.flatMap((x) => x.points.map((q) => q.t)))].sort((a, b) => b - a);
    if (!times.length) { body.replaceChildren(h('div', { class: 'empty' }, 'Nothing was recorded in this period.')); return; }
    const temps = [...(col['temp.outdoor']?.values() || [])];
    const lo = Math.min(...temps.map((q) => q.min)); const hi = Math.max(...temps.map((q) => q.max));
    const wet = Math.max(0, ...[...(col[amount]?.values() || [])].map((q) => q.v));
    const blow = Math.max(0, ...[...(col['wind.gust']?.values() || [])].map((q) => q.max));
    const end = (t) => { const q = time.parts(t); return Math.floor(Math.min(now, { day: time.at(q.y, q.m, q.d + 1), week: time.at(q.y, q.m, q.d + 7), month: time.at(q.y, q.m + 1, 1) }[res])); };
    const th = (name, kind, l) => { const u = kind ? unit(kind)[0] : ''; return h('th', { scope: 'col', class: l && 'l' }, name, u && h('br'), u); };
    const has = (k) => k && col[k];
    const peak = (is, tag, text) => (is ? h('span', { class: 'peak', 'data-tag': tag }, text) : text);
    body.replaceChildren(h('table', {},
      h('thead', {}, h('tr', {}, th({ day: 'Day', week: 'Week of', month: 'Month' }[res]),
        has('temp.outdoor') && [th('Low', 'temp'), h('th', { scope: 'col', class: 'l' }, h('span', { class: 'hidden' }, 'Temperature range')), th('High', 'temp', true)],
        has(amount) && th('Rain', 'rain'), has('wind.gust') && th('Top gust', 'speed'), has('wind.speed') && th('Wind', 'speed'), has('wind.dir') && th('From'),
        has('humidity.outdoor') && th('Humidity', 'percent'), has('pressure.rel') && th('Pressure', 'pressure'), has('solar') && th('Peak sun', 'irradiance'))),
      h('tbody', {}, times.map((t) => {
        const c = (k) => col[k]?.get(t);
        const T = c('temp.outdoor'); const R = c(amount); const G = c('wind.gust');
        const link = (k) => `#/chart/${k}?from=${t}&to=${end(t)}`;
        const cell = (k, v) => h('td', {}, v === undefined ? '–' : h('a', { href: link(k) }, v));
        return h('tr', {}, h('td', {}, h('a', { href: link(keys[0]) }, { day: () => time.longDay(t), week: () => time.dayName(t), month: () => time.monthName(t) }[res]())),
          has('temp.outdoor') && [cell('temp.outdoor', T && peak(T.min === lo, 'lowest', num('temp', T.min))),
            h('td', { class: 'l' }, T && h('span', { class: 'span', title: `Average ${fmt('temp', T.v)}` }, h('i', { style: { left: `${((T.min - lo) / (hi - lo || 1)) * 100}%`, right: `${((hi - T.max) / (hi - lo || 1)) * 100}%` } }))),
            h('td', { class: 'l' }, T ? h('a', { href: link('temp.outdoor') }, peak(T.max === hi, 'highest', num('temp', T.max))) : '–')],
          has(amount) && h('td', {}, R ? h('a', { href: link(amount) }, R.v > 0.05 ? num('rain', R.v) : h('span', { class: 'quiet' }, '0')) : '–', h('span', { class: 'fall' }, R && R.v > 0.05 && h('i', { style: { width: `${(R.v / (wet || 1)) * 100}%` } }))),
          has('wind.gust') && cell('wind.gust', G && peak(G.max === blow, 'peak', num('speed', G.max))),
          has('wind.speed') && cell('wind.speed', c('wind.speed') && num('speed', c('wind.speed').v)),
          has('wind.dir') && cell('wind.dir', c('wind.dir') && compass(c('wind.dir').v)),
          has('humidity.outdoor') && cell('humidity.outdoor', c('humidity.outdoor') && num('percent', c('humidity.outdoor').v)),
          has('pressure.rel') && cell('pressure.rel', c('pressure.rel') && num('pressure', c('pressure.rel').v)),
          has('solar') && cell('solar', c('solar') && num('irradiance', c('solar').max)));
      }))));
  }).catch((e) => { if (!closed) body.replaceChildren(h('div', { class: 'empty' }, `Could not load history: ${e.message}`)); });
  return { title: `History, ${title}`, close() { closed = true; } };
}
