import { h } from './dom.js';
import { fmt, unit } from './units.js';
import * as time from './time.js';
import { api, label, state } from './app.js';

// Everything the WS View Plus app shows for a device, to read rather than set.
const TABS = [['live', 'Live data'], ['sensors', 'Sensors'], ['rain', 'Rain totals'], ['calibration', 'Calibration'], ['uploads', 'Weather services'], ['device', 'Device'], ['card', 'SD card']];

// The gateway numbers its sensor slots; these are the slots behind each reading.
const CHANNEL_SLOT = { th: (n) => 5 + n, soil: (n) => (n > 8 ? 49 + n : 13 + n), pm25: (n) => 21 + n, leak: (n) => 26 + n, probe: (n) => 30 + n, leaf: (n) => 39 + n, depth: (n) => 65 + n };
const GROUP_SLOTS = { Indoor: [4], Pressure: [4], Outdoor: [48, 0, 2, 5, 49], Wind: [48, 49, 2, 1, 0], Sun: [48, 2, 1, 0], Rain: [3, 0], 'Rain (piezo gauge)': [48, 49], Lightning: [26], 'Air quality': [39] };

const PART = { temp: 'Temperature', humidity: 'Humidity', moisture: 'Moisture', ec: 'Conductivity', wetness: 'Wetness', status: 'State', now: 'PM2.5', avg_24h: 'PM2.5, 24-hour average', aqi: 'AQI', aqi_24h: 'AQI, 24-hour', depth: 'Depth', air: 'Air gap', heater: 'Heater count' };

export function bars(n, max = 4) {
  return h('span', { class: 'bars', 'aria-hidden': 'true' }, Array.from({ length: max }, (_, i) => h('i', { class: i < n && 'on', style: { height: `${4 + (10 * (i + 1)) / max}px` } })));
}

function battery(s) {
  if (!s.registered || s.batteryState === 'unknown') return h('span', { class: 'quiet' }, '–');
  if (s.batteryState === 'external') return 'Plugged in';
  const word = h('span', { class: `flag ${s.batteryState}` }, s.batteryState === 'low' ? 'Low' : 'OK');
  return s.batteryBars ? [word, ` ${s.battery} of 5`] : word;
}

const signal = (s) => (s.registered && s.signal !== null ? [bars(s.signal), ` ${s.signal} of 4${s.rssi ? `, ${s.rssi} dBm` : ''}`] : h('span', { class: 'quiet' }, '–'));

const row = (k, v, href) => h('li', {}, href ? h('a', { href }, h('span', { class: 'k' }, k), h('span', { class: 'v' }, v)) : h('span', { class: 'row' }, h('span', { class: 'k' }, k), h('span', { class: 'v', style: { 'white-space': 'normal', 'text-align': 'right', 'overflow-wrap': 'anywhere' } }, v)));
const list = (rows) => h('ul', { class: 'rows' }, rows.filter(Boolean));
const panel = (title, ...kids) => h('section', { class: 'panel' }, h('h2', {}, title), ...kids);
const known = (v) => v !== undefined && v !== null && v !== '';
const text = (v) => (v === true ? 'Yes' : v === false ? 'No' : known(v) ? String(v) : '–');
const onOff = (v) => (text(v) === '1' || v === true ? 'On' : 'Off');

// rest lists fields a panel did not name, so nothing the gateway says is lost.
const rest = (o, used) => Object.entries(o || {}).filter(([k, v]) => !used.includes(k) && typeof v !== 'object').map(([k, v]) => row(k, text(v)));

function table(heads, rows) {
  return h('div', { class: 'scroll' }, h('table', {}, h('thead', {}, h('tr', {}, heads.map((x, i) => h('th', { scope: 'col', class: i && 'l' }, x)))),
    h('tbody', {}, rows.map((r) => h('tr', {}, r.map((c, i) => h('td', { class: i && 'l' }, c)))))));
}

function liveData(st) {
  const l = state.live;
  const slot = (nums) => nums.map((n) => st.sensors.find((s) => s.type === n && s.registered)).find(Boolean);
  const groups = new Map();
  const put = (id, title, slots, r) => { if (!groups.has(id)) groups.set(id, { title, slots, rows: [] }); groups.get(id).rows.push(r); };
  for (const m of state.metrics) {
    const v = l.values[m.key];
    if (v === undefined) continue;
    const c = m.key.match(/^([a-z0-9]+)\.ch(\d+)\./);
    const value = m.key.endsWith('.status') ? (v ? 'Leaking' : 'Dry') : fmt(m.kind, v);
    if (c) {
      const id = `${c[1]}.ch${c[2]}`;
      const own = l.names[id];
      const what = PART[m.key.split('.')[2]] || m.label;
      put(id, own ? `${own} (${m.group.toLowerCase()} ${c[2]})` : `${m.group} ${c[2]}`, [CHANNEL_SLOT[c[1]]?.(+c[2])], row(what, value, `#/chart/${m.key}`));
    } else put(m.group, m.group, GROUP_SLOTS[m.group] || [], row(m.label, value, `#/chart/${m.key}`));
  }
  if (l.lastStrike && groups.has('Lightning')) groups.get('Lightning').rows.push(row('Last strike', l.lastStrike.replace('T', ' ')));
  if (l.unknown.length) groups.set('?', { title: 'Not recognized by this app', slots: [], rows: l.unknown.map((u) => row(`${u.block} ${u.id}`, u.value)) });
  if (!groups.size) return h('div', { class: 'panel' }, h('div', { class: 'empty' }, 'No live readings yet.'));
  return h('div', { class: 'blocks' }, [...groups.values()].map((g) => {
    const s = slot(g.slots);
    return panel(g.title, s && h('p', { class: 'meta' }, h('span', {}, `${s.model.toUpperCase()} ID ${s.id}`), h('span', {}, 'Battery ', battery(s)), h('span', {}, 'Signal ', signal(s))), list(g.rows));
  }));
}

function sensors(st, _, redraw, all) {
  const shown = st.sensors.filter((s) => all || s.registered);
  const why = (s) => (s.registered ? (s.enabled ? 'Receiving' : 'Off') : s.enabled ? 'Searching' : 'Off');
  const chart = (s, what, text) => { const k = `sensor.${s.id.toLowerCase()}.${what}`; return state.metrics.some((m) => m.key === k) ? h('a', { href: `#/chart/${k}` }, text) : text; };
  return h('section', { class: 'panel' },
    h('label', { style: { display: 'block', 'margin-bottom': '.5rem' } }, h('input', { type: 'checkbox', checked: all, onchange: (e) => redraw(e.target.checked) }), ' Show empty slots too'),
    shown.length ? table(['Sensor', 'Model', 'ID', 'State', 'Battery', 'Signal', 'Firmware'], shown.map((s) => [s.name, s.model.toUpperCase(), s.registered ? s.id : '–', why(s), battery(s), s.registered ? chart(s, 'signal', signal(s)) : signal(s), s.firmware || '–'])) : h('div', { class: 'empty' }, 'The gateway has not listed any sensors yet.'));
}

const HOURS = (v) => (known(v) ? `${v}:00` : '–');

function rainTab(st) {
  const r = st.settings.rain; const p = st.settings.piezo; const l = state.live.values;
  const total = (g) => ['rate', 'event', 'hour', 'day', '24h', 'week', 'month', 'year', 'total'].map((k) => {
    const m = state.metrics.find((x) => x.key === `${g}.${k}`);
    return m && l[m.key] !== undefined && row(m.label, fmt(m.kind, l[m.key]), `#/chart/${m.key}`);
  });
  const gauge = r?.list?.find?.((x) => x.value === r.rainFallPriority)?.gauge;
  return h('div', { class: 'blocks' },
    l['rain.day'] !== undefined && panel('Traditional gauge', list(total('rain'))),
    l['piezo.day'] !== undefined && panel('Piezo gauge', list(total('piezo'))),
    r && panel('Settings', list([row('Gauge in use', gauge || '–'), row('Rain gain', text(r.rainGain)), row('Day resets at', HOURS(r.rstRainDay)),
      row('Week starts on', { 0: 'Sunday', 1: 'Monday' }[r.rstRainWeek] || text(r.rstRainWeek)), row('Rain year starts in', known(r.rstRainYear) ? new Date(2000, +r.rstRainYear, 1).toLocaleDateString(undefined, { month: 'long' }) : '–')])),
    p && panel('Piezo gain', list([1, 2, 3, 4, 5].map((n) => known(p[`rain${n}_gain`]) && row(`Rain ${n}`, p[`rain${n}_gain`])))),
    !r && !p && panel('Settings', h('p', { class: 'quiet' }, 'The gateway did not share its rain settings.')));
}

function calibration(st) {
  const c = st.settings.calibration; const set = st.settings; const u = state.live.units;
  const names = { inTempOffset: `Indoor temperature, °${u.temp}`, inHumiOffset: 'Indoor humidity, %', outTempOffset: `Outdoor temperature, °${u.temp}`, outHumiOffset: 'Outdoor humidity, %', absOffset: `Absolute pressure, ${u.pressure}`, relOffset: `Relative pressure, ${u.pressure}`, windDirOffset: 'Wind direction, °', windGain: 'Wind speed gain', solarRadGain: 'Solar gain', uvGain: 'UV gain', SolarRadWave: 'Lux per W/m²' };
  const rows = (x) => (Array.isArray(x) ? x : []);
  const who = (x) => x.name || `Channel ${x.channel || x.ch}`;
  const blocks = [
    c && panel('Offsets and gains', list([...Object.entries(names).map(([k, n]) => known(c[k]) && row(n, c[k])), ...rest(c, [...Object.keys(names), 'th_cli', 'wh34_cli', 'pm25_cli', 'soil_cli', 'co2_cli', 'lds_cli'])])),
    rows(set.channels).length > 0 && panel('Temperature & humidity', table(['Sensor', `Temp °${u.temp}`, 'Humidity %'], rows(set.channels).map((x) => [who(x), text(x.temp), text(x.humi)]))),
    rows(set.probes).length > 0 && panel('Temperature probes', table(['Sensor', `Temp °${u.temp}`], rows(set.probes).map((x) => [who(x), text(x.temp)]))),
    rows(set.soil).length > 0 && panel('Soil moisture', table(['Sensor', 'Now', 'Raw', '0% at', '100% at'], rows(set.soil).map((x) => [`${who(x)}${x.checked === true ? ' (custom)' : ''}`, `${text(x.soilVal)}%`, text(x.nowAd), text(x.minVal), text(x.maxVal)]))),
    rows(set.pm25).length > 0 && panel('PM2.5', table(['Sensor', 'Offset µg/m³'], rows(set.pm25).map((x) => [who(x), text(x.val)]))),
    set.co2 && Object.keys(set.co2).length > 0 && panel('CO₂ and particles', list(rest(set.co2, []))),
    rows(set.levels).length > 0 && panel('Liquid level', table(['Sensor', 'Offset', 'Total height', 'Heater count'], rows(set.levels).map((x) => [who(x), `${text(x.offset)} ${x.unit || ''}`, `${text(x.total_height)} ${x.unit || ''}`, text(x.total_heat)]))),
  ].filter(Boolean);
  return blocks.length ? h('div', { class: 'blocks' }, blocks) : panel('Calibration', h('p', { class: 'quiet' }, 'The gateway did not share its calibration.'));
}

function uploads(st) {
  const w = st.settings.services;
  if (!w) return panel('Weather services', h('p', { class: 'quiet' }, 'The gateway did not share its upload settings.'));
  const every = (m) => (text(m) === '0' || !known(m) ? 'Off' : `Every ${m} min`);
  const custom = text(w.Customized) === 'enable';
  const used = ['platform', 'ost_interval', 'sta_mac', 'wu_interval', 'wu_id', 'wu_key', 'wcl_interval', 'wcl_id', 'wcl_key', 'wow_interval', 'wow_id', 'wow_key', 'Customized', 'Protocol', 'ecowitt_ip', 'ecowitt_path', 'ecowitt_port', 'ecowitt_upload'];
  return h('div', {}, h('div', { class: 'blocks' },
    panel('Ecowitt', list([row('Upload', every(w.ost_interval)), row('MAC address', text(w.sta_mac))])),
    panel('Weather Underground', list([row('Upload', known(w.wu_id) ? every(w.wu_interval) : 'Off'), row('Station ID', text(w.wu_id)), row('Station key', text(w.wu_key))])),
    panel('Weathercloud', list([row('Upload', known(w.wcl_id) ? every(w.wcl_interval) : 'Off'), row('ID', text(w.wcl_id)), row('Key', text(w.wcl_key))])),
    panel('Met Office WOW', list([row('Upload', known(w.wow_id) ? every(w.wow_interval) : 'Off'), row('Station ID', text(w.wow_id)), row('Station key', text(w.wow_key))])),
    panel('Customized server', list([row('Upload', custom ? `Every ${text(w.ecowitt_upload)} s` : 'Off'), row('Protocol', text(w.Protocol)), row('Server', text(w.ecowitt_ip)), row('Path', text(w.ecowitt_path)), row('Port', text(w.ecowitt_port))])),
    panel('Other upload settings', list(rest(w, used)))),
  h('p', { class: 'quiet' }, 'Passwords and keys are hidden here, though the gateway’s own page shows them.'));
}

function device(st) {
  const d = st.settings.device || {}; const n = st.settings.network || {}; const v = st.settings.version || {}; const u = state.live.units;
  const mode = (x) => ({ 0: 'Static', 1: 'DHCP' }[x] || text(x));
  const set = (x) => (x && x !== '0.0.0.0' ? x : '–');
  const debug = ['sensorType', 'AFC', 'tz_index', 'time', 'curr_msg'];
  return h('div', { class: 'blocks' },
    panel('Gateway', list([row('Model', st.model || '–'), row('Firmware', st.firmware || '–'), row('Update available', text(v.newVersion) === '1' ? 'Yes' : 'No'), row('Automatic updates', onOff(d.upgrade)),
      row('Radio frequency', ['433 MHz', '868 MHz', '915 MHz', '920 MHz'][d.rf_freq] || text(d.rf_freq)), row('Solar shield compensation', onOff(d.radcompensation))])),
    panel('Clock', list([row('Gateway time', text(d.date).replace('T', ' ')), row('Time zone', text(d.tz_name)), row('Automatic time zone', onOff(d.tz_auto)), row('Daylight saving', onOff(d.dst_stat))])),
    panel('Ethernet', list([row('MAC address', text(n.mac)), row('Address from', mode(n.ethIpType)), row('IP address', set(n.ethIP)), row('Mask', set(n.ethMask)), row('Router', set(n.ethGateway)), row('DNS', set(n.ethDNS))])),
    panel('Wi-Fi', list([row('Network', text(n.ssid)), row('Address from', mode(n.staIpType)), row('IP address', set(n.wifi_ip)), row('Mask', set(n.wifi_mask)), row('Router', set(n.wifi_gateway)), row('DNS', set(n.wifi_DNS))])),
    panel('Setup hotspot', list([row('Name', text(d.apName)), row('Turns itself off', onOff(d.apAuto))])),
    panel('Units on the gateway', list([row('Temperature', `°${u.temp}`), row('Pressure', u.pressure), row('Wind', u.wind), row('Rain', u.rain), row('Light', u.light)])),
    panel('This app', list([row('Version', state.live.version), row('Days start in', state.live.timezone || 'the server’s time zone')])),
    d.curr_msg && panel('Firmware notes', h('p', { style: { 'white-space': 'pre-line' } }, d.curr_msg)),
    panel('More', list(rest(d, ['date', 'tz_name', 'tz_auto', 'dst_stat', 'rf_freq', 'upgrade', 'radcompensation', 'apName', 'apAuto', 'newVersion', ...debug.slice(4)]))));
}

function card(st) {
  const c = st.card; const i = state.live.import;
  const copied = i.finished ? `${i.added.toLocaleString()} readings copied ${time.moment(i.finished)}` : i.running ? 'Copying now' : 'Not copied since this app started';
  if (!c) return panel('SD card', h('p', { class: 'quiet' }, 'No SD card history was found. With a card in the gateway, this app can fill in readings from times it was off.'));
  return h('div', { class: 'blocks' },
    panel('Card', list([row('Name', text(c.info?.Name)), row('Type', text(c.info?.Type)), row('Speed', text(c.info?.Speed)), row('Size', text(c.info?.Size)), row('Saves every', `${text(c.info?.Interval)} min`), row('This app', copied), i.error && row('Last problem', i.error)])),
    panel('Files', c.files.length ? table(['File', 'Size'], [...c.files].reverse().map((f) => [f.name, f.size])) : h('p', { class: 'quiet' }, 'The card is empty.')));
}

const DRAW = { live: liveData, sensors, rain: rainTab, calibration, uploads, device, card };

export function station(main, arg) {
  const tab = DRAW[arg] ? arg : 'live';
  const body = h('div', {});
  const sub = h('p', { class: 'quiet' });
  let st = null; let closed = false; let all = false;
  const again = h('button', { class: 'btn', type: 'button', onclick: async () => { again.disabled = true; await load(true); again.disabled = false; } }, 'Refresh');
  main.replaceChildren(h('div', { class: 'head' }, h('div', {}, h('h1', {}, 'Station'), sub), again),
    h('nav', { class: 'tabs', 'aria-label': 'Station details' }, TABS.map(([k, name]) => h('a', { href: `#/station/${k}`, 'aria-current': k === tab && 'page' }, name))), body);
  const draw = () => {
    if (!st || !state.live || closed) return;
    sub.textContent = st.updated ? `${st.model} ${st.firmware}, details read ${time.moment(st.updated)}` : 'Waiting for the gateway';
    body.replaceChildren(st.updated || tab === 'live' ? DRAW[tab](st, null, (x) => { all = x; draw(); body.querySelector('input')?.focus(); }, all) : h('div', { class: 'panel' }, h('div', { class: 'empty' }, 'The gateway has not answered yet.')));
  };
  async function load(refresh) {
    try { st = await api(`station${refresh ? '?refresh=1' : ''}`); draw(); } catch (e) { if (!closed) body.replaceChildren(h('div', { class: 'panel' }, h('div', { class: 'empty' }, `Could not read station details: ${e.message}`))); }
  }
  load(false);
  return { title: `Station, ${TABS.find(([k]) => k === tab)[1]}`, update() { if (tab === 'live' && !body.contains(document.activeElement)) draw(); }, close() { closed = true; } };
}
