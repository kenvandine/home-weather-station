import { h } from './dom.js';
import { fmt, num, unit } from './units.js';
import * as time from './time.js';
import { chart, rose } from './chart.js';
import { api, label, state } from './app.js';

const DAY = 86400;
const PRESETS = [['24h', '24 hours', DAY], ['7d', '7 days', 7 * DAY], ['30d', '30 days', 30 * DAY], ['90d', '90 days', 90 * DAY], ['1y', '1 year', 365 * DAY], ['all', 'All', 0]];
const RES = [['auto', 'Automatic'], ['5min', 'Every 5 minutes'], ['hour', 'Hourly'], ['day', 'Daily'], ['week', 'Weekly'], ['month', 'Monthly']];
const EVERY = { minute: 'Minute-by-minute', '5min': 'Five-minute', hour: 'Hourly', day: 'Daily', week: 'Weekly', month: 'Monthly' };
const LIMIT = 6000;
const SIZE = { '5min': 300, hour: 3600, day: DAY, week: 7 * DAY, month: 30 * DAY };

function own(key, kind) {
  if (kind === 'temp') return 'var(--temp)';
  if (kind === 'percent') return 'var(--hum)';
  if (kind === 'speed' || kind === 'direction') return 'var(--wind)';
  if (kind === 'pressure') return 'var(--press)';
  if (kind === 'irradiance' || key.startsWith('uv')) return 'var(--sun)';
  return 'var(--rain)';
}
const OTHERS = ['var(--rain)', 'var(--temp)', 'var(--hum)', 'var(--wind)'];

export function charts(main, key, q) {
  const meta = state.metrics.find((m) => m.key === key);
  if (!meta) {
    main.replaceChildren(h('div', { class: 'panel' }, h('div', { class: 'empty' }, h('p', {}, state.metrics.length ? 'Nothing has been recorded for this reading yet.' : 'History starts once the gateway has been read for the first time.'), h('p', {}, h('a', { href: '#/' }, 'Back to current conditions')))));
    return { title: 'Charts' };
  }
  const now = Math.floor(Date.now() / 1000);
  const preset = q.get('from') ? null : PRESETS.find(([r]) => r === q.get('r')) || PRESETS[1];
  let from; let to;
  if (preset) {
    to = now;
    from = preset[2] ? now - preset[2] : meta.first;
    if (now - from < 3600) from = now - 3600;
  } else {
    from = Number(q.get('from')) || now - DAY;
    to = Number(q.get('to')) || now;
  }
  const res = q.get('res') || 'auto';
  const withKeys = (q.get('with') || '').split(',').filter((k) => k !== key && state.metrics.some((m) => m.key === k && m.kind === meta.kind)).slice(0, 3);

  const go = (over, k = key) => {
    const p = { r: preset?.[0], from: preset ? null : from, to: preset ? null : to, res: res === 'auto' ? null : res, with: withKeys.join(','), ...over };
    if (p.from) p.r = null;
    const s = new URLSearchParams(Object.entries(p).filter(([, v]) => v)).toString().replaceAll('%2C', ',');
    location.hash = `#/chart/${k}${s ? `?${s}` : ''}`;
  };
  const zoom = (a, b) => {
    let [x, y] = [Math.floor(a), Math.ceil(b)];
    if (y - x < 1800) { const m = (x + y) / 2; x = Math.floor(m - 900); y = Math.floor(m + 900); }
    go({ from: x, to: Math.min(y, now), res: null });
  };
  const slide = (dir) => {
    const span = to - from;
    let b = to + dir * span;
    if (b > now) b = now;
    go({ from: b - span, to: b });
  };

  const groups = new Map();
  for (const m of state.metrics) {
    if (!groups.has(m.group)) groups.set(m.group, []);
    groups.get(m.group).push(m);
  }
  const pick = h('select', { class: 'pick', 'aria-label': 'Reading', onchange: (e) => go({ with: null }, e.target.value) },
    [...groups].map(([g, list]) => h('optgroup', { label: g }, list.map((m) => h('option', { value: m.key, selected: m.key === key }, label(m.key))))));

  const live = state.live?.values[key];
  const customDates = h('span', { class: 'dates' },
    h('input', { type: 'date', 'aria-label': 'From date', value: time.iso(from), max: time.iso(now), onchange: (e) => { const t = e.target.value && time.fromIso(e.target.value); if (t) go({ from: t, to: Math.min(now, Math.max(to, t + DAY)) }); } }),
    h('span', {}, 'to'),
    h('input', { type: 'date', 'aria-label': 'To date', value: time.iso(to - 1), max: time.iso(now), onchange: (e) => {
      if (!e.target.value) return;
      const [y, m, d] = e.target.value.split('-').map(Number);
      const t = Math.min(now, time.at(y, m, d + 1));
      go({ from: from < t ? from : time.at(y, m, d), to: t });
    } }));
  const same = state.metrics.filter((m) => m.kind === meta.kind && m.agg === meta.agg && m.key !== key && !withKeys.includes(m.key) && m.agg !== 'sum');

  const legend = h('div', { class: 'legend' });
  const plot = h('div', { class: 'plot' });
  const stats = h('dl', { class: 'stats' });
  const said = h('p', { class: 'quiet', 'aria-live': 'polite' });
  const panel = h('section', { class: 'panel', 'aria-busy': 'true', 'aria-label': 'Chart' }, legend, plot, stats);
  const side = h('section', { class: 'panel rose' }, h('h2', {}, 'Where it blew from'));
  const table = h('div', { class: 'scroll' });
  const windy = key.startsWith('wind.');

  main.replaceChildren(
    h('div', { class: 'head' }, h('div', {}, h('h1', { class: 'hidden' }, label(key)), pick, said),
      live !== undefined && h('p', { class: 'feature', style: { 'font-size': '2rem' } }, fmt(meta.kind, live), h('span', { class: 'unit' }, 'now'))),
    h('div', { class: 'controls' },
      h('div', { class: 'seg', role: 'group', 'aria-label': 'Range' }, PRESETS.map(([r, name]) => h('button', { type: 'button', 'aria-pressed': String(preset?.[0] === r), onclick: () => go({ r, from: null, to: null, res: null }) }, name))),
      customDates,
      h('span', { class: 'dates' },
        h('button', { class: 'btn', type: 'button', 'aria-label': 'Earlier', disabled: from <= meta.first, onclick: () => slide(-1) }, '←'),
        h('button', { class: 'btn', type: 'button', 'aria-label': 'Later', disabled: to >= now - 60, onclick: () => slide(1) }, '→')),
      h('label', { class: 'dates' }, 'Detail ', h('select', { onchange: (e) => go({ res: e.target.value === 'auto' ? null : e.target.value }) },
        RES.map(([r, name]) => h('option', { value: r, selected: r === res, disabled: r !== 'auto' && (to - from) / SIZE[r] > LIMIT }, name)))),
      same.length > 0 && withKeys.length < 3 && h('select', { 'aria-label': 'Compare with', onchange: (e) => go({ with: [...withKeys, e.target.value].join(',') }) },
        h('option', { value: '' }, 'Compare with…'), same.map((m) => h('option', { value: m.key }, label(m.key))))),
    windy ? h('div', { class: 'two' }, panel, side) : panel,
    h('section', { class: 'panel' }, h('details', {}, h('summary', {}, 'Show as a table'), table),
      h('p', { style: { 'margin-top': '.6rem' } }, h('a', { href: `api/export.csv?${new URLSearchParams({ key: [key, ...withKeys].join(','), from, to, res })}`, download: '' }, 'Download as CSV'), h('span', { class: 'quiet' }, ' (metric units)'))));

  let closed = false;
  async function load() {
    let d;
    try {
      d = await api(`series?${new URLSearchParams({ key: [key, ...withKeys].join(','), from, to, res })}`);
    } catch (e) {
      if (!closed) { panel.removeAttribute('aria-busy'); plot.replaceChildren(h('div', { class: 'empty' }, `Could not load this chart: ${e.message}`)); }
      return;
    }
    if (closed) return;
    panel.removeAttribute('aria-busy');
    const mine = own(key, meta.kind);
    const others = OTHERS.filter((c) => c !== mine);
    const list = d.series.map((x, i) => ({ ...x, label: label(x.key), color: i ? others[i - 1] : mine }));
    const points = list[0].points;
    said.textContent = `${EVERY[d.res]} ${{ sum: 'totals', max: 'peaks' }[meta.agg] || 'averages'}, ${time.dateName(from)}${time.iso(from) === time.iso(to - 1) ? '' : ` to ${time.dateName(to - 1)}`}`;
    legend.hidden = list.length < 2;
    legend.replaceChildren(...list.map((l, i) => h('span', { style: { '--c': l.color } }, h('i'), l.label,
      i > 0 && h('button', { type: 'button', 'aria-label': `Remove ${l.label}`, onclick: () => go({ with: withKeys.filter((k) => k !== l.key).join(',') }) }, '×'))));
    if (!list.some((l) => l.points.length)) {
      plot.replaceChildren(h('div', { class: 'empty' }, 'Nothing was recorded in this range.'));
      stats.hidden = true;
      return;
    }
    const x0 = Math.min(from, ...list.flatMap((l) => l.points.slice(0, 1).map((p) => p.t)));
    chart(plot, { list, from: x0, to, res: d.res, onZoom: zoom,
      onPick: ['day', 'week', 'month'].includes(d.res) ? (t) => {
        const p = time.parts(t);
        go({ from: t, to: Math.min(now, { day: time.at(p.y, p.m, p.d + 1), week: time.at(p.y, p.m, p.d + 7), month: time.at(p.y, p.m + 1, 1) }[d.res]), res: null });
      } : null });

    const stat = (k, v, t) => h('div', {}, h('dt', {}, k), h('dd', {}, v, t && h('small', {}, t)));
    const at = (t) => (d.res === 'minute' || d.res === '5min' || d.res === 'hour' ? time.moment(t) : time.bucketName(t, d.res));
    const out = [];
    const vs = points.map((p) => p.v);
    if (points.length && meta.kind !== 'direction') {
      const top = points.reduce((a, p) => (p.max > a.max ? p : a));
      if (meta.agg === 'sum') {
        out.push(stat('Total', fmt(meta.kind, vs.reduce((a, b) => a + b, 0))));
        if (top.v > 0) out.push(stat({ hour: 'Most in an hour', day: 'Most in a day', week: 'Most in a week', month: 'Most in a month' }[d.res] || 'Most at once', fmt(meta.kind, top.v), at(top.t)));
        if (d.res === 'day') out.push(stat(meta.kind === 'rain' ? 'Days with rain' : 'Days with any', String(vs.filter((x) => x > 0.05).length)));
      } else {
        out.push(stat('Highest', fmt(meta.kind, top.max), at(top.t)));
        if (meta.agg === 'mean') {
          const low = points.reduce((a, p) => (p.min < a.min ? p : a));
          out.push(stat('Lowest', fmt(meta.kind, low.min), at(low.t)), stat('Average', fmt(meta.kind, vs.reduce((a, b) => a + b, 0) / vs.length)));
        }
      }
    }
    stats.hidden = !out.length;
    stats.replaceChildren(...out);

    const times = [...new Set(list.flatMap((l) => l.points.map((p) => p.t)))].sort((a, b) => b - a).slice(0, 1000);
    const maps = list.map((l) => new Map(l.points.map((p) => [p.t, p])));
    const wide = meta.agg === 'mean' && list.length === 1 && meta.kind !== 'direction';
    const [u] = unit(meta.kind);
    table.replaceChildren(h('table', {}, h('thead', {}, h('tr', {}, h('th', { scope: 'col' }, 'When'), list.map((l) => h('th', { scope: 'col' }, `${l.label}${u ? `, ${u}` : ''}`)), wide && [h('th', { scope: 'col' }, 'Low'), h('th', { scope: 'col' }, 'High')])),
      h('tbody', {}, times.map((t) => h('tr', {}, h('td', {}, time.bucketName(t, d.res)), maps.map((m) => h('td', {}, num(meta.kind, m.get(t)?.v))), wide && [h('td', {}, num(meta.kind, maps[0].get(t)?.min)), h('td', {}, num(meta.kind, maps[0].get(t)?.max))])))));
  }
  load();
  if (windy) {
    api(`windrose?${new URLSearchParams({ from, to })}`).then((d) => {
      if (closed) return;
      const any = d.share.some((b) => b.some((x) => x > 0));
      side.append(any ? rose(d) : h('p', { class: 'quiet' }, 'No wind recorded in this range.'), any && h('p', { class: 'quiet' }, `Longer means more often; darker means stronger. Calm ${(d.calm * 100).toFixed(0)}% of the time.`));
    }).catch((e) => console.warn(e));
  }
  // A range that ends now keeps up with the clock.
  const timer = preset && setInterval(() => { if (!document.hidden && !main.querySelector('details[open]') && !main.contains(document.activeElement)) charts(main, key, q); }, 300000);
  return { title: label(key), close() { closed = true; clearInterval(timer); } };
}
