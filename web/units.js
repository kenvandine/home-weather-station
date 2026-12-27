// Turns stored metric values into the units on screen.

const id = (v) => v;
const T = { C: ['°C', id, 1], F: ['°F', (v) => v * 1.8 + 32, 1] };
const P = { hPa: ['hPa', id, 1], inHg: ['inHg', (v) => v / 33.86389, 2], mmHg: ['mmHg', (v) => v / 1.333224, 1] };
const W = {
  'm/s': ['m/s', id, 1], 'km/h': ['km/h', (v) => v * 3.6, 1], mph: ['mph', (v) => v / 0.44704, 1],
  knots: ['kn', (v) => v / 0.514444, 1], 'ft/s': ['ft/s', (v) => v / 0.3048, 1],
};
const R = { mm: ['mm', id, 1], in: ['in', (v) => v / 25.4, 2] };
const SETS = {
  metric: { temp: 'C', pressure: 'hPa', wind: 'km/h', rain: 'mm' },
  us: { temp: 'F', pressure: 'inHg', wind: 'mph', rain: 'in' },
};

let set = SETS.metric;
export let choice = 'gateway';

export function choose(name, gateway) {
  choice = name;
  set = SETS[name] || { ...SETS.metric, ...gateway };
  if (!W[set.wind]) set = { ...set, wind: 'm/s' }; // Beaufort forces do not chart
}

const FIXED = {
  percent: ['%', id, 0], direction: ['°', id, 0], irradiance: ['W/m²', id, 0], uvrad: ['µW/m²', id, 0],
  index: ['', id, 0], count: ['', id, 0], ppm: ['ppm', id, 0], pm: ['µg/m³', id, 1], aqi: ['', id, 0],
  ec: ['µS/cm', id, 0], volt: ['V', id, 2], level: ['', id, 0], bool: ['', id, 0],
};

// unit returns [label, convert, decimals] for a kind of measurement.
export function unit(kind) {
  switch (kind) {
    case 'temp': return T[set.temp] || T.C;
    case 'pressure': return P[set.pressure] || P.hPa;
    case 'speed': return W[set.wind];
    case 'rain': return R[set.rain] || R.mm;
    case 'rainrate': { const r = R[set.rain] || R.mm; return [r[0] + '/h', r[1], r[2]]; }
    case 'vpd': return set.pressure === 'inHg' ? ['inHg', (v) => v / 3.386389, 3] : ['kPa', id, 2];
    case 'distance': return set.wind === 'mph' ? ['mi', (v) => v / 1.609344, 1] : ['km', id, 1];
    case 'depth': return set.rain === 'in' ? ['in', (v) => v / 25.4, 1] : ['mm', id, 0];
  }
  return FIXED[kind] || ['', id, 1];
}

const POINTS = ['N', 'NNE', 'NE', 'ENE', 'E', 'ESE', 'SE', 'SSE', 'S', 'SSW', 'SW', 'WSW', 'W', 'WNW', 'NW', 'NNW'];
export const compass = (deg) => POINTS[Math.round(deg / 22.5) % 16];

// num formats a stored value without its unit.
export function num(kind, v, extra = 0) {
  if (v === undefined || v === null || Number.isNaN(v)) return '–';
  if (kind === 'bool') return v ? 'Yes' : 'No';
  const [, f, d] = unit(kind);
  const n = f(v);
  return (Object.is(n, -0) || Math.abs(n) < 0.5 * 10 ** -(d + extra) ? 0 : n)
    .toLocaleString(undefined, { minimumFractionDigits: d + extra, maximumFractionDigits: d + extra });
}

// fmt formats a stored value with its unit.
export function fmt(kind, v) {
  const s = num(kind, v);
  if (s === '–') return s;
  if (kind === 'direction') return `${compass(v)} ${s}°`;
  const [u] = unit(kind);
  if (!u) return s;
  return u === '%' || u.startsWith('°') ? s + u : `${s} ${u}`;
}

// delta formats a difference, where offsets such as the 32 in °F cancel out.
export function delta(kind, d) {
  const [u, f, p] = unit(kind);
  const n = f(d) - f(0);
  const s = Math.abs(n).toLocaleString(undefined, { minimumFractionDigits: p, maximumFractionDigits: p });
  return `${n < 0 ? '−' : '+'}${s} ${u}`;
}
