import { s, showTip, hideTip, sized } from './dom.js';
import { unit, num, fmt, compass } from './units.js';
import * as time from './time.js';

const SECONDS = { minute: 60, '5min': 300, hour: 3600, day: 86400, week: 604800, month: 2678400 };

// nice returns round tick values covering [lo, hi].
function nice(lo, hi, n) {
  const raw = (hi - lo) / n || 1;
  const mag = 10 ** Math.floor(Math.log10(raw));
  const step = [1, 2, 2.5, 5, 10].map((m) => m * mag).find((x) => x >= raw * 0.999);
  const out = [];
  for (let i = Math.floor(lo / step + 1e-9); i <= Math.ceil(hi / step - 1e-9); i++) out.push(+(i * step).toPrecision(12));
  return out;
}

// runs splits points wherever data is missing, so lines do not bridge gaps.
function runs(points, step) {
  const out = [];
  let last = -Infinity;
  for (const p of points) {
    if (p.t - last > step * 2.6) out.push([]);
    out[out.length - 1].push(p);
    last = p.t;
  }
  return out;
}

const path = (pts) => pts.map(([x, y], i) => `${i ? 'L' : 'M'}${x.toFixed(1)} ${y.toFixed(1)}`).join('');

// chart draws one or more series that share a unit.
//   list: [{label, color, kind, agg, points}]   res: bucket size
//   onZoom(from, to): the reader dragged across a span
//   onPick(point): the reader chose one bucket
export function chart(el, { list, from, to, res, onZoom, onPick }) {
  const kind = list[0].kind;
  const [u, f] = unit(kind);
  const bars = list.length === 1 && list[0].agg === 'sum';
  const dots = kind === 'direction';
  const banded = list.length === 1 && list[0].agg === 'mean' && !dots && SECONDS[res] >= 3600;
  const step = SECONDS[res];

  sized(el, (w, hgt) => {
    const all = list.flatMap((l) => l.points);
    let lo; let hi; let ys;
    if (dots) {
      lo = 0; hi = 360; ys = [0, 90, 180, 270, 360];
    } else {
      lo = Infinity; hi = -Infinity;
      for (const p of all) {
        lo = Math.min(lo, f(banded ? p.min : p.v));
        hi = Math.max(hi, f(banded ? p.max : p.v));
      }
      if (list[0].agg !== 'mean' || ['irradiance', 'index', 'speed', 'level', 'bool'].includes(kind)) lo = Math.min(0, lo);
      if (kind === 'percent') { lo = Math.max(0, lo); hi = Math.min(100, hi); }
      const least = { pressure: f(4) - f(0), temp: f(2) - f(0), rain: f(2), rainrate: f(2), index: 3, level: 5, bool: 1 }[kind] || 0;
      if (hi - lo < least) { if (lo === 0) hi = least; else { const m = (lo + hi) / 2; lo = m - least / 2; hi = m + least / 2; } }
      if (hi === lo) { hi += 1; if (lo !== 0) lo -= 1; }
      ys = nice(lo, hi, Math.max(3, Math.round(hgt / 75)));
      if (kind === 'level' || kind === 'bool') ys = ys.filter(Number.isInteger);
      lo = Math.min(lo, ys[0]); hi = Math.max(hi, ys[ys.length - 1]);
    }
    const places = Math.min(3, Math.max(...ys.map((y) => (String(y).split('.')[1] || '').length)));
    const yText = (y) => (dots ? (y === 360 ? 'N' : compass(y)) : y.toLocaleString(undefined, { minimumFractionDigits: places, maximumFractionDigits: places }));
    const left = Math.max(...ys.map((y) => yText(y).length)) * 7.4 + 12;
    const box = { l: left, r: w - 14, t: u && !dots ? 24 : 10, b: hgt - 26 };
    const X = (t) => box.l + ((t - from) / (to - from)) * (box.r - box.l);
    const Y = (v) => box.b - ((v - lo) / (hi - lo)) * (box.b - box.t);
    // Lines sit at the middle of their bucket; a bucket is not an instant.
    const mid = (p) => p.t + (step >= 3600 ? Math.min(step, to - p.t) / 2 : 0);

    const svg = s('svg', { viewBox: `0 0 ${w} ${hgt}`, tabindex: 0, role: 'application', 'aria-label': `${list.map((l) => l.label).join(', ')}. Use the arrow keys to read values; a table follows.` });
    for (const y of ys) {
      svg.append(s('line', { x1: box.l, x2: box.r, y1: Y(y), y2: Y(y), stroke: y === 0 && !dots ? 'var(--axis)' : 'var(--line)' }),
        s('text', { x: box.l - 8, y: Y(y), 'text-anchor': 'end', 'dominant-baseline': 'central' }, yText(y)));
    }
    if (u && !dots) svg.append(s('text', { x: 0, y: 9 }, u));
    let edge = -Infinity;
    for (const [t, label] of time.ticks(from, to, Math.max(2, w / 95))) {
      const half = label.length * 3.6;
      const x = Math.min(Math.max(X(t), half), w - half);
      if (x - half < edge + 10) continue;
      edge = x + half;
      svg.append(s('line', { x1: X(t), x2: X(t), y1: box.b, y2: box.b + 4, stroke: 'var(--axis)' }),
        s('text', { x, y: hgt - 5, 'text-anchor': 'middle' }, label));
    }

    const marks = [];
    for (const l of list) {
      if (bars) {
        for (const p of l.points) {
          const x0 = Math.max(box.l, X(p.t)); const x1 = Math.min(box.r, X(p.t + step));
          const bw = Math.min(24, Math.max(1, x1 - x0 - 2));
          const x = (x0 + x1) / 2 - bw / 2; const y = Y(f(p.v)); const r = Math.min(4, bw / 2, box.b - y);
          if (p.v <= 0) { marks.push(null); continue; }
          const b = s('path', { d: `M${x} ${box.b}V${y + r}Q${x} ${y} ${x + r} ${y}H${x + bw - r}Q${x + bw} ${y} ${x + bw} ${y + r}V${box.b}Z`, fill: l.color });
          marks.push(b);
          svg.append(b);
        }
        continue;
      }
      if (dots) {
        for (const p of l.points) svg.append(s('circle', { cx: X(mid(p)), cy: Y(p.v), r: l.points.length > 200 ? 2 : 3.5, fill: l.color }));
        continue;
      }
      for (const run of runs(l.points, step)) {
        if (banded) {
          const up = run.map((p) => [X(mid(p)), Y(f(p.max))]);
          const down = run.map((p) => [X(mid(p)), Y(f(p.min))]).reverse();
          svg.append(s('path', { d: `${path([...up, ...down])}Z`, fill: l.color, 'fill-opacity': 0.18 }));
        }
        if (run.length === 1) svg.append(s('circle', { cx: X(mid(run[0])), cy: Y(f(run[0].v)), r: 4, fill: l.color }));
        svg.append(s('path', { d: path(run.map((p) => [X(mid(p)), Y(f(p.v))])), fill: 'none', stroke: l.color, 'stroke-width': 2, 'stroke-linejoin': 'round', 'stroke-linecap': 'round' }));
      }
    }

    // Hover, keyboard and drag-to-zoom share one cursor over bucket times.
    const times = [...new Set(all.map((p) => p.t))].sort((a, b) => a - b);
    const lookup = list.map((l) => new Map(l.points.map((p) => [p.t, p])));
    const hair = s('line', { y1: box.t, y2: box.b, stroke: 'var(--ink-2)', visibility: 'hidden' });
    const rings = list.map((l) => s('circle', { r: 4.5, fill: l.color, stroke: 'var(--surface)', 'stroke-width': 2, visibility: 'hidden' }));
    const zoom = s('rect', { y: box.t, height: box.b - box.t, fill: 'var(--ink)', 'fill-opacity': 0.1, visibility: 'hidden' });
    svg.append(zoom, hair, ...rings);
    let at = -1; let start = null;

    const show = (i) => {
      at = i;
      const t = times[i];
      const x = X(mid({ t }));
      hair.setAttribute('x1', x); hair.setAttribute('x2', x);
      hair.setAttribute('visibility', bars ? 'hidden' : 'visible');
      marks.forEach((m, j) => m && m.setAttribute('opacity', j === i ? 1 : 0.55));
      const rows = [];
      let top = box.b;
      list.forEach((l, j) => {
        const p = lookup[j].get(t);
        rings[j].setAttribute('visibility', p && !bars ? 'visible' : 'hidden');
        if (!p) return;
        const y = Y(f(p.v));
        top = Math.min(top, y);
        rings[j].setAttribute('cx', x); rings[j].setAttribute('cy', y);
        rows.push({ color: list.length > 1 ? l.color : null, value: fmt(l.kind, p.v), name: list.length > 1 ? l.label : null });
        if (banded) rows.push({ value: `${num(l.kind, p.min)} to ${num(l.kind, p.max)}`, name: 'low to high' });
      });
      const r = svg.getBoundingClientRect();
      showTip(r.left + x, r.top + top, time.bucketName(t, res), rows);
    };
    const clear = () => {
      at = -1;
      hideTip();
      for (const e of [hair, ...rings]) e.setAttribute('visibility', 'hidden');
      marks.forEach((m) => m && m.removeAttribute('opacity'));
    };
    const local = (e) => Math.min(box.r, Math.max(box.l, e.clientX - svg.getBoundingClientRect().left));
    const T = (x) => from + ((x - box.l) / (box.r - box.l)) * (to - from);
    const nearest = (x) => {
      let best = 0;
      for (let i = 1; i < times.length; i++) if (Math.abs(X(mid({ t: times[i] })) - x) < Math.abs(X(mid({ t: times[best] })) - x)) best = i;
      return best;
    };
    svg.addEventListener('pointermove', (e) => {
      const x = local(e);
      if (start !== null && Math.abs(x - start) > 4) {
        zoom.setAttribute('visibility', 'visible');
        zoom.setAttribute('x', Math.min(start, x)); zoom.setAttribute('width', Math.abs(x - start));
        const r = svg.getBoundingClientRect();
        showTip(r.left + x, r.top + 30, 'Zoom to', [{ value: `${time.moment(T(Math.min(start, x)))} – ${time.moment(T(Math.max(start, x)))}` }]);
      } else if (times.length) show(nearest(x));
    });
    svg.addEventListener('pointerdown', (e) => {
      if (!onZoom || e.pointerType === 'touch' || e.button) return;
      start = local(e);
      svg.setPointerCapture(e.pointerId);
    });
    svg.addEventListener('pointerup', (e) => {
      if (start === null) return;
      const x = local(e); const a = T(Math.min(start, x)); const b = T(Math.max(start, x));
      const dragged = Math.abs(x - start) > 8;
      start = null;
      zoom.setAttribute('visibility', 'hidden');
      if (dragged) { clear(); onZoom(a, b); } else if (onPick && at >= 0) { const t = times[at]; clear(); onPick(t); }
    });
    svg.addEventListener('pointercancel', () => { start = null; zoom.setAttribute('visibility', 'hidden'); clear(); });
    svg.addEventListener('pointerleave', () => { if (start === null) clear(); });
    svg.addEventListener('blur', clear);
    svg.addEventListener('keydown', (e) => {
      if (!times.length) return;
      const n = times.length - 1;
      const to = { ArrowLeft: Math.max(0, (at < 0 ? n + 1 : at) - 1), ArrowRight: Math.min(n, at + 1), Home: 0, End: n }[e.key];
      if (to !== undefined) { e.preventDefault(); show(to); }
      if (e.key === 'Escape') clear();
      if (e.key === 'Enter' && at >= 0 && onPick) { const t = times[at]; clear(); onPick(t); }
    });
    el.replaceChildren(svg);
  });
}

// spark is a bare trend for a tile: a line, or bars for amounts.
export function spark(el, points, { color, kind, bars, zero }) {
  sized(el, (w, hgt) => {
    const now = Date.now() / 1000; const from = now - 86400;
    const X = (t) => ((t - from) / 86400) * (w - 5);
    let lo = Math.min(...points.map((p) => p.v)); let hi = Math.max(...points.map((p) => p.v));
    const least = { temp: 2, pressure: 3, percent: 8, rain: 2, irradiance: 50, speed: 2 }[kind] || 1;
    if (zero || bars) lo = 0;
    if (hi - lo < least) hi = lo + least;
    const Y = (v) => hgt - 2 - ((v - lo) / (hi - lo)) * (hgt - 8);
    const svg = s('svg', { viewBox: `0 0 ${w} ${hgt}`, 'aria-hidden': 'true' });
    if (bars) {
      const bw = Math.max(2, (w / 24) - 2);
      svg.append(s('line', { x1: 0, x2: w, y1: hgt - 1.5, y2: hgt - 1.5, stroke: 'var(--axis)' }));
      for (const p of points) if (p.v > 0) svg.append(s('rect', { x: Math.max(0, X(p.t)), y: Y(p.v), width: bw, height: hgt - 2 - Y(p.v), rx: Math.min(2, bw / 2), fill: color }));
    } else {
      for (const run of runs(points, 300)) {
        const d = path(run.map((p) => [X(p.t), Y(p.v)]));
        if (zero) svg.append(s('path', { d: `${d}L${X(run[run.length - 1].t)} ${hgt - 2}L${X(run[0].t)} ${hgt - 2}Z`, fill: color, 'fill-opacity': 0.14 }));
        svg.append(s('path', { d, fill: 'none', stroke: color, 'stroke-width': 2, 'stroke-linejoin': 'round' }));
      }
      const p = points[points.length - 1];
      if (p) svg.append(s('circle', { cx: X(p.t), cy: Y(p.v), r: 4, fill: color, stroke: 'var(--surface)', 'stroke-width': 2 }));
    }
    el.replaceChildren(svg);
  });
}

const mix = (a, b, k) => a.map((x, i) => Math.round(x + (b[i] - x) * k));
const NIGHT = [20, 32, 57]; const DUSK = [79, 90, 142]; const DAY = [44, 120, 176];

// skyColor turns measured sunlight into a sky: night, twilight, then daylight.
function skyColor(solar) {
  if (solar < 40) return mix(NIGHT, DUSK, Math.sqrt(Math.max(0, solar) / 40));
  return mix(DUSK, DAY, Math.min(1, Math.sqrt((solar - 40) / 380)));
}

// sky draws the last 24 hours: the sky as bright as the light sensor saw it,
// rain falling in it, and the temperature across it.
export function sky(el, { temp, solar, rain }) {
  sized(el, (w, hgt) => {
    const now = Date.now() / 1000; const from = now - 86400;
    const X = (t) => ((t - from) / 86400) * (w - 14);
    const svg = s('svg', { viewBox: `0 0 ${w} ${hgt}`, 'aria-hidden': 'true' });
    const stops = [];
    for (let i = 0; i <= 96; i++) {
      const t = from + (i / 96) * 86400;
      const near = solar.filter((p) => Math.abs(p.t - t) < 900);
      const c = near.length ? skyColor(near.reduce((a, p) => a + p.v, 0) / near.length) : (stops.length ? null : DUSK);
      if (c) stops.push(s('stop', { offset: (i / 96) * (w - 14) / w, 'stop-color': `rgb(${c})` }));
    }
    svg.append(s('defs', {}, s('linearGradient', { id: 'sky' }, stops)), s('rect', { width: w, height: hgt, fill: 'url(#sky)' }));
    const base = hgt - 28;
    const most = Math.max(2, ...rain.map((p) => p.v));
    const bw = Math.max(3, (w - 14) / 24 - 2);
    for (const p of rain) {
      if (p.v <= 0) continue;
      const tall = 8 + (p.v / most) * (hgt * 0.42);
      svg.append(s('rect', { x: Math.max(0, X(p.t)), y: base - tall, width: bw, height: tall, rx: 2, fill: '#fff', 'fill-opacity': 0.24 }));
    }
    svg.append(s('line', { x1: 0, x2: w, y1: base + 0.5, y2: base + 0.5, stroke: '#fff', 'stroke-opacity': 0.35 }));
    let edge = 4;
    for (const [t, label] of time.ticks(from, now, Math.max(3, w / 110))) {
      const half = label.length * 3.8;
      if (X(t) - half < edge || X(t) + half > w - 54) continue;
      edge = X(t) + half + 10;
      svg.append(s('text', { x: X(t), y: hgt - 9, 'text-anchor': 'middle' }, label));
    }
    svg.append(s('text', { x: w - 12, y: hgt - 9, 'text-anchor': 'end' }, 'Now'));
    if (temp.length > 1) {
      const lo = temp.reduce((a, p) => (p.v < a.v ? p : a)); const hi = temp.reduce((a, p) => (p.v > a.v ? p : a));
      const range = Math.max(4, hi.v - lo.v);
      const Y = (v) => base - 34 - ((v - lo.v) / range) * (base - 72);
      for (const run of runs(temp, 300)) svg.append(s('path', { d: path(run.map((p) => [X(p.t), Y(p.v)])), fill: 'none', stroke: '#fff', 'stroke-width': 2.5, 'stroke-linejoin': 'round' }));
      const tag = (p, dy) => svg.append(s('text', { class: 'strong', x: Math.min(w - 34, Math.max(26, X(p.t))), y: Y(p.v) + dy, 'text-anchor': 'middle' }, fmt('temp', p.v)));
      tag(hi, -12);
      if (hi.v - lo.v > 0.5) tag(lo, 23);
      const last = temp[temp.length - 1];
      svg.append(s('circle', { cx: X(last.t), cy: Y(last.v), r: 5.5, fill: '#ff9a5c', stroke: '#fff', 'stroke-width': 2 }));
    }
    el.replaceChildren(svg);
  });
}

// dial is a compass showing where the wind comes from.
export function dial(deg, color) {
  const svg = s('svg', { class: 'dial', viewBox: '0 0 148 148', 'aria-hidden': 'true' });
  for (let i = 0; i < 72; i++) {
    if ([0, 1, 2, 16, 17].includes(i % 18)) continue; // room for the letters
    svg.append(s('line', { x1: 74, x2: 74, y1: 5, y2: i % 9 === 0 ? 14 : 10, stroke: 'var(--axis)', transform: `rotate(${i * 5} 74 74)` }));
  }
  [['N', 74, 11], ['E', 137, 74], ['S', 74, 137], ['W', 11, 74]].forEach(([t, x, y]) => svg.append(s('text', { x, y }, t)));
  if (deg !== undefined) {
    // The pointer sits on the rim where the wind comes from and points in.
    svg.append(s('g', { transform: `rotate(${deg} 74 74)` },
      s('line', { x1: 74, x2: 74, y1: 24, y2: 118, stroke: color, 'stroke-width': 3, 'stroke-linecap': 'round' }),
      s('path', { d: 'M74 124L63 100L74 106L85 100Z', fill: color }),
      s('circle', { cx: 74, cy: 26, r: 5, fill: color })));
  }
  return svg;
}

// rose draws how often the wind blew from each direction, by speed.
export function rose(data) {
  const R = 104; const c = 130;
  const svg = s('svg', { viewBox: '0 0 260 260', role: 'img', 'aria-label': 'Wind rose: how often the wind came from each direction' });
  const total = data.share.map((b) => b.reduce((x, y) => x + y, 0));
  const top = Math.max(0.05, ...total);
  const rings = nice(0, top * 100, 3).filter((x) => x > 0 && x <= top * 100 * 1.05);
  for (const p of rings) svg.append(s('circle', { cx: c, cy: c, r: (p / 100 / top) * R, fill: 'none', stroke: 'var(--line)' }));
  const steps = ['0.28', '0.46', '0.64', '0.82', '1'];
  data.share.forEach((bands, i) => {
    let sum = 0;
    bands.forEach((v, b) => {
      if (v <= 0) return;
      const r0 = (sum / top) * R; sum += v;
      const r1 = (sum / top) * R; const a0 = ((i * 22.5 - 9.5) * Math.PI) / 180; const a1 = ((i * 22.5 + 9.5) * Math.PI) / 180;
      const pt = (r, a) => `${(c + r * Math.sin(a)).toFixed(1)} ${(c - r * Math.cos(a)).toFixed(1)}`;
      const seg = s('path', { d: `M${pt(r0, a0)}L${pt(r1, a0)}A${r1} ${r1} 0 0 1 ${pt(r1, a1)}L${pt(r0, a1)}${r0 ? `A${r0} ${r0} 0 0 0 ${pt(r0, a0)}` : ''}Z`, fill: 'var(--wind)', 'fill-opacity': steps[b], stroke: 'var(--surface)', 'stroke-width': 1 });
      const name = data.bands[b + 1] ? `${num('speed', data.bands[b])} to ${fmt('speed', data.bands[b + 1])}` : `over ${fmt('speed', data.bands[b])}`;
      seg.addEventListener('pointermove', (e) => showTip(e.clientX, e.clientY, `From ${compass(i * 22.5)}, ${name}`, [{ value: `${(v * 100).toFixed(1)}%`, name: 'of the time' }, { value: `${(total[i] * 100).toFixed(1)}%`, name: 'at any speed' }]));
      seg.addEventListener('pointerleave', hideTip);
      svg.append(seg);
    });
  });
  [['N', c, 14], ['E', 248, c + 4], ['S', c, 256], ['W', 12, c + 4]].forEach(([t, x, y]) => svg.append(s('text', { x, y, 'text-anchor': 'middle' }, t)));
  const far = rings[rings.length - 1];
  if (far) svg.append(s('text', { x: c + ((far / 100 / top) * R + 2) * 0.72, y: c - ((far / 100 / top) * R + 2) * 0.72, 'font-size': 12 }, `${far}%`));
  return svg;
}
