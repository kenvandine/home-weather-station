// Calendar arithmetic in the station's time zone, which may not be the
// viewer's. All times are Unix seconds.

let zone;
let cache = {};

export function setZone(z) {
  if (z === zone) return;
  zone = z || undefined;
  cache = {};
}

function f(name, opts) {
  return cache[name] ||= new Intl.DateTimeFormat(name === 'parts' ? 'en-US' : undefined, { timeZone: zone, ...opts });
}

export function parts(t) {
  const o = {};
  const p = f('parts', { hourCycle: 'h23', year: 'numeric', month: 'numeric', day: 'numeric', hour: 'numeric', minute: 'numeric', weekday: 'short' });
  for (const { type, value } of p.formatToParts(t * 1000)) o[type] = value;
  return { y: +o.year, m: +o.month, d: +o.day, h: +o.hour, min: +o.minute, wd: o.weekday };
}

// at returns the time of a wall-clock moment. Out-of-range days and months
// roll over, as they do in Date.UTC.
export function at(y, m, d, h = 0) {
  const want = Date.UTC(y, m - 1, d, h) / 1000;
  let t = want;
  for (let i = 0; i < 2; i++) {
    const p = parts(t);
    t += want - Date.UTC(p.y, p.m - 1, p.d, p.h, p.min) / 1000;
  }
  return t;
}

export const dayStart = (t) => { const p = parts(t); return at(p.y, p.m, p.d); };
export const iso = (t) => { const p = parts(t); return `${p.y}-${String(p.m).padStart(2, '0')}-${String(p.d).padStart(2, '0')}`; };
export const fromIso = (s) => { const [y, m, d] = s.split('-').map(Number); return at(y, m, d); };

export const clock = (t) => f('clock', { hour: 'numeric', minute: '2-digit' }).format(t * 1000);
export const hourName = (t) => f('hour', { hour: 'numeric' }).format(t * 1000);
export const dayName = (t) => f('day', { month: 'short', day: 'numeric' }).format(t * 1000);
export const weekday = (t) => f('wd', { weekday: 'short', day: 'numeric' }).format(t * 1000);
export const longDay = (t) => f('long', { weekday: 'short', month: 'short', day: 'numeric' }).format(t * 1000);
export const dateName = (t) => f('date', { month: 'short', day: 'numeric', year: 'numeric' }).format(t * 1000);
export const monthName = (t) => f('month', { month: 'long', year: 'numeric' }).format(t * 1000);
export const monthShort = (t) => f('mon', { month: 'short' }).format(t * 1000);

// moment says when, as briefly as is still clear.
export function moment(t) {
  const now = Date.now() / 1000;
  if (dayStart(t) === dayStart(now)) return clock(t);
  return `${parts(t).y === parts(now).y ? dayName(t) : dateName(t)}, ${clock(t)}`;
}

// bucketName names the slice of time a chart point covers.
export function bucketName(t, res) {
  switch (res) {
    case 'minute': case '5min': case 'hour': return `${longDay(t)}, ${clock(t)}`;
    case 'day': return `${longDay(t)}, ${parts(t).y}`;
    case 'week': return `Week of ${dateName(t)}`;
  }
  return monthName(t);
}

// ticks returns [time, label] pairs across a span, about n of them.
export function ticks(from, to, n) {
  const out = [];
  const span = to - from;
  const p = parts(from);
  const push = (t, s) => { if (t >= from && t <= to) out.push([t, s]); };
  if (span / n < 86400 * 0.8) {
    const step = [5, 10, 15, 30, 60, 120, 180, 360, 720].map((m) => m * 60).find((s) => s >= span / n) || 43200;
    if (step < 3600) {
      for (let t = Math.ceil(from / step) * step; t <= to; t += step) push(t, clock(t));
    } else {
      for (let d = 0; at(p.y, p.m, p.d + d) <= to; d++) {
        for (let h = 0; h < 24; h += step / 3600) {
          const t = at(p.y, p.m, p.d + d, h);
          push(t, h ? hourName(t) : weekday(t));
        }
      }
    }
  } else if (span / n < 86400 * 24) {
    const step = [1, 2, 3, 7, 14].find((s) => s * 86400 >= span / n) || 28;
    for (let d = 0; at(p.y, p.m, p.d + d) <= to; d += step) {
      const t = at(p.y, p.m, p.d + d);
      push(t, dayName(t));
    }
  } else {
    const step = [1, 2, 3, 6].find((s) => s * 30.4 * 86400 >= span / n);
    if (step) {
      for (let m = 1; at(p.y, m, 1) <= to; m += step) {
        const t = at(p.y, m, 1);
        push(t, parts(t).m === 1 ? String(parts(t).y) : monthShort(t));
      }
    } else {
      const by = Math.ceil(span / n / 86400 / 365);
      for (let y = p.y; at(y, 1, 1) <= to; y += by) push(at(y, 1, 1), String(y));
    }
  }
  return out;
}
